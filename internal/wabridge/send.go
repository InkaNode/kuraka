package wabridge

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strings"
	"time"

	"go.mau.fi/whatsmeow"
	"go.mau.fi/whatsmeow/proto/waE2E"
	"go.mau.fi/whatsmeow/types"
	"google.golang.org/protobuf/proto"
)

type graphMedia struct {
	ID       string `json:"id"`
	Caption  string `json:"caption"`
	Filename string `json:"filename"`
}

// graphMessage is the body of POST /{phone_id}/messages.
type graphMessage struct {
	To        string `json:"to"`
	Type      string `json:"type"`
	Status    string `json:"status"`
	MessageID string `json:"message_id"`
	Context   *struct {
		MessageID string `json:"message_id"`
	} `json:"context"`
	Text *struct {
		Body string `json:"body"`
	} `json:"text"`
	Image    *graphMedia `json:"image"`
	Audio    *graphMedia `json:"audio"`
	Video    *graphMedia `json:"video"`
	Document *graphMedia `json:"document"`
	Sticker  *graphMedia `json:"sticker"`
	Location *struct {
		Latitude  float64 `json:"latitude"`
		Longitude float64 `json:"longitude"`
		Name      string  `json:"name"`
		Address   string  `json:"address"`
	} `json:"location"`
}

type sendError struct {
	status, code int
	message      string
}

func (e *sendError) Error() string { return e.message }

func badMessage(msg string) error { return &sendError{http.StatusBadRequest, 100, msg} }

var errOffline = &sendError{http.StatusServiceUnavailable, 2, "The WhatsApp number is not connected"}

func (b *Bridge) postMessage(w http.ResponseWriter, r *http.Request, s *session) {
	raw, err := io.ReadAll(io.LimitReader(r.Body, 1<<20))
	var req graphMessage
	if err != nil || json.Unmarshal(raw, &req) != nil {
		graphError(w, http.StatusBadRequest, 100, "Invalid JSON body")
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 2*time.Minute)
	defer cancel()
	if req.Status == "read" {
		b.markRead(ctx, s, req.MessageID)
		writeGraph(w, 200, map[string]bool{"success": true})
		return
	}
	id, to, err := b.send(ctx, s, req)
	if se, ok := errors.AsType[*sendError](err); ok {
		graphError(w, se.status, se.code, se.message)
		return
	} else if err != nil {
		b.log.Warn("whatsapp send failed", "channel", s.id, "error", err)
		graphError(w, http.StatusBadGateway, 2, "WhatsApp did not accept the message")
		return
	}
	writeGraph(w, 200, map[string]any{"messaging_product": "whatsapp",
		"contacts": []any{map[string]string{"input": to, "wa_id": to}},
		"messages": []any{map[string]string{"id": id}}})
	// Libredesk stores the id from this reply; the status follows once it has.
	time.AfterFunc(3*time.Second, func() {
		s.enqueue(func() { b.status(b.ctx, s, id, "sent", to, time.Now()) })
	})
}

func (b *Bridge) markRead(ctx context.Context, s *session, id string) {
	cli, ref := s.client(), msgRef{}
	var ok bool
	if ref, ok = s.refs.get(id); ok && cli != nil && !ref.chat.IsEmpty() {
		_ = cli.MarkRead(ctx, []types.MessageID{id}, time.Now(), ref.chat, ref.sender)
	}
}

// send sends a Cloud API message from the channel's number and returns the
// WhatsApp message id, which is the Cloud API message id too.
func (b *Bridge) send(ctx context.Context, s *session, req graphMessage) (id, to string, err error) {
	to = strings.TrimPrefix(strings.TrimSpace(req.To), "+")
	if to == "" || strings.IndexFunc(to, func(r rune) bool { return r < '0' || r > '9' }) >= 0 {
		return "", "", badMessage("Invalid recipient")
	}
	cli := s.client()
	if cli == nil || !cli.IsConnected() || !cli.IsLoggedIn() || cli.Store.ID == nil {
		return "", "", errOffline
	}
	var ci *waE2E.ContextInfo
	if req.Context != nil {
		ci = s.quote(req.Context.MessageID)
	}
	msg, text, err := b.compose(ctx, s, cli, req, ci)
	if err != nil {
		return "", "", err
	}
	chat, err := b.recipient(ctx, s, cli, to)
	if err != nil {
		return "", "", err
	}
	resp, err := cli.SendMessage(ctx, chat, msg)
	if err != nil {
		return "", "", err
	}
	s.refs.put(resp.ID, msgRef{chat: chat, sender: cli.Store.ID.ToNonAD(), text: preview(text), to: to})
	return resp.ID, to, nil
}

// quote makes the reply context WhatsApp shows above a reply, when the
// replied message is one the bridge still remembers.
func (s *session) quote(id string) *waE2E.ContextInfo {
	ref, ok := s.refs.get(id)
	if !ok {
		return nil
	}
	return &waE2E.ContextInfo{StanzaID: proto.String(id), Participant: proto.String(ref.sender.String()),
		QuotedMessage: &waE2E.Message{Conversation: proto.String(ref.text)}}
}

// compose builds the WhatsApp message and returns the text it carries, for
// quoting later.
func (b *Bridge) compose(ctx context.Context, s *session, cli *whatsmeow.Client, req graphMessage, ci *waE2E.ContextInfo) (*waE2E.Message, string, error) {
	switch req.Type {
	case "text":
		if req.Text == nil || req.Text.Body == "" {
			return nil, "", badMessage("Missing text.body")
		}
		if ci == nil {
			return &waE2E.Message{Conversation: proto.String(req.Text.Body)}, req.Text.Body, nil
		}
		return &waE2E.Message{ExtendedTextMessage: &waE2E.ExtendedTextMessage{Text: proto.String(req.Text.Body), ContextInfo: ci}}, req.Text.Body, nil
	case "location":
		l := req.Location
		if l == nil {
			return nil, "", badMessage("Missing location")
		}
		return &waE2E.Message{LocationMessage: &waE2E.LocationMessage{DegreesLatitude: proto.Float64(l.Latitude),
			DegreesLongitude: proto.Float64(l.Longitude), Name: proto.String(l.Name), Address: proto.String(l.Address), ContextInfo: ci}}, l.Name, nil
	case "image", "audio", "video", "document", "sticker":
	default:
		return nil, "", badMessage("Message type " + req.Type + " is not available on numbers connected by QR code")
	}
	m := map[string]*graphMedia{"image": req.Image, "audio": req.Audio, "video": req.Video, "document": req.Document, "sticker": req.Sticker}[req.Type]
	if m == nil || m.ID == "" {
		return nil, "", badMessage("Missing " + req.Type + ".id")
	}
	it, ok := b.media.get(m.ID)
	if !ok || it.channel != s.id {
		return nil, "", badMessage("Unknown media id")
	}
	kind := whatsmeow.MediaDocument
	switch req.Type {
	case "image", "sticker":
		kind = whatsmeow.MediaImage
	case "audio":
		kind = whatsmeow.MediaAudio
	case "video":
		kind = whatsmeow.MediaVideo
	}
	up, err := cli.Upload(ctx, it.data, kind)
	if err != nil {
		return nil, "", err
	}
	common := func() (*string, *string, []byte, []byte, []byte, *uint64) {
		return proto.String(up.URL), proto.String(up.DirectPath), up.MediaKey, up.FileEncSHA256, up.FileSHA256, proto.Uint64(up.FileLength)
	}
	url, path, key, enc, sha, length := common()
	mime := proto.String(it.mime)
	out := &waE2E.Message{}
	switch req.Type {
	case "image":
		out.ImageMessage = &waE2E.ImageMessage{URL: url, DirectPath: path, MediaKey: key, FileEncSHA256: enc, FileSHA256: sha,
			FileLength: length, Mimetype: mime, Caption: proto.String(m.Caption), ContextInfo: ci}
	case "video":
		out.VideoMessage = &waE2E.VideoMessage{URL: url, DirectPath: path, MediaKey: key, FileEncSHA256: enc, FileSHA256: sha,
			FileLength: length, Mimetype: mime, Caption: proto.String(m.Caption), ContextInfo: ci}
	case "audio":
		out.AudioMessage = &waE2E.AudioMessage{URL: url, DirectPath: path, MediaKey: key, FileEncSHA256: enc, FileSHA256: sha,
			FileLength: length, Mimetype: mime, ContextInfo: ci}
	case "sticker":
		out.StickerMessage = &waE2E.StickerMessage{URL: url, DirectPath: path, MediaKey: key, FileEncSHA256: enc, FileSHA256: sha,
			FileLength: length, Mimetype: mime, ContextInfo: ci}
	default:
		name := m.Filename
		if name == "" {
			name = it.name
		}
		out.DocumentMessage = &waE2E.DocumentMessage{URL: url, DirectPath: path, MediaKey: key, FileEncSHA256: enc, FileSHA256: sha,
			FileLength: length, Mimetype: mime, Caption: proto.String(m.Caption), FileName: proto.String(name), ContextInfo: ci}
	}
	return out, m.Caption, nil
}
