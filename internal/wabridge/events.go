package wabridge

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"go.mau.fi/whatsmeow"
	"go.mau.fi/whatsmeow/proto/waE2E"
	"go.mau.fi/whatsmeow/types"
	"go.mau.fi/whatsmeow/types/events"
)

// directChat reports whether jid is a one-to-one chat. Groups, status
// broadcasts and channels never reach Libredesk.
func directChat(jid types.JID) bool {
	return jid.Server == types.DefaultUserServer || jid.Server == types.HiddenUserServer
}

// waID is the phone number (the Cloud API wa_id) of a chat or sender. WhatsApp
// may only give a LID; the bridge then uses that and remembers it, so a reply
// to it goes back to the same chat.
func (b *Bridge) waID(ctx context.Context, s *session, cli *whatsmeow.Client, jid, alt types.JID) string {
	if jid.Server == types.HiddenUserServer {
		if alt.Server == types.DefaultUserServer {
			return alt.User
		}
		if pn, err := cli.Store.LIDs.GetPNForLID(ctx, jid); err == nil && !pn.IsEmpty() {
			return pn.User
		}
		b.rememberLID(ctx, s, jid.User)
	}
	return jid.User
}

func (b *Bridge) rememberLID(ctx context.Context, s *session, lid string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.lids[lid] {
		return
	}
	if err := b.st.SaveWALID(ctx, s.id, lid); err != nil {
		b.log.Warn("whatsapp lid not saved", "channel", s.id, "error", err)
		return
	}
	s.lids[lid] = true
}

// recipient is the chat to send to for a Cloud API "to" number.
func (b *Bridge) recipient(ctx context.Context, s *session, cli *whatsmeow.Client, to string) (types.JID, error) {
	lid := types.NewJID(to, types.HiddenUserServer)
	s.mu.Lock()
	known := s.lids[to]
	s.mu.Unlock()
	if known {
		return lid, nil
	}
	known, err := b.st.HasWALID(ctx, s.id, to)
	if err != nil {
		return types.EmptyJID, err
	}
	if known {
		s.mu.Lock()
		s.lids[to] = true
		s.mu.Unlock()
		return lid, nil
	}
	pn, err := cli.Store.LIDs.GetPNForLID(ctx, lid)
	if err != nil || !pn.IsEmpty() {
		return pn, err
	}
	contact, err := cli.Store.Contacts.GetContact(ctx, lid)
	if err != nil {
		return types.EmptyJID, err
	}
	if contact.Found {
		b.rememberLID(ctx, s, to)
		return lid, nil
	}
	return types.NewJID(to, types.DefaultUserServer), nil
}

func preview(text string) string {
	if utf8.RuneCountInString(text) <= 120 {
		return text
	}
	return string([]rune(text)[:120])
}

// receive turns a WhatsApp message into a Cloud API webhook for Libredesk.
// Message kinds the Cloud API cannot carry here (reactions, polls, contact
// cards) are skipped.
func (b *Bridge) receive(s *session, cli *whatsmeow.Client, e *events.Message) {
	info := e.Info
	if info.IsFromMe || info.IsGroup || !directChat(info.Chat) || e.Message == nil {
		return
	}
	ctx, cancel := context.WithTimeout(b.ctx, 5*time.Minute)
	defer cancel()
	m := inbound{ID: info.ID, From: b.waID(ctx, s, cli, info.Chat, info.SenderAlt), Name: info.PushName, At: info.Timestamp}
	msg := e.Message
	var dl whatsmeow.DownloadableMessage
	var size uint64
	var ctxInfo *waE2E.ContextInfo
	switch {
	case msg.GetConversation() != "":
		m.Type, m.Text = "text", msg.GetConversation()
	case msg.GetExtendedTextMessage() != nil:
		x := msg.GetExtendedTextMessage()
		m.Type, m.Text, ctxInfo = "text", x.GetText(), x.GetContextInfo()
	case msg.GetImageMessage() != nil:
		x := msg.GetImageMessage()
		m.Type, dl, size, ctxInfo = "image", x, x.GetFileLength(), x.GetContextInfo()
		m.Media = &inboundMedia{Mime: x.GetMimetype(), Caption: x.GetCaption()}
	case msg.GetVideoMessage() != nil:
		x := msg.GetVideoMessage()
		m.Type, dl, size, ctxInfo = "video", x, x.GetFileLength(), x.GetContextInfo()
		m.Media = &inboundMedia{Mime: x.GetMimetype(), Caption: x.GetCaption()}
	case msg.GetAudioMessage() != nil:
		x := msg.GetAudioMessage()
		m.Type, dl, size, ctxInfo = "audio", x, x.GetFileLength(), x.GetContextInfo()
		m.Media = &inboundMedia{Mime: x.GetMimetype(), Voice: x.GetPTT()}
	case msg.GetDocumentMessage() != nil:
		x := msg.GetDocumentMessage()
		m.Type, dl, size, ctxInfo = "document", x, x.GetFileLength(), x.GetContextInfo()
		m.Media = &inboundMedia{Mime: x.GetMimetype(), Caption: x.GetCaption(), Filename: x.GetFileName()}
	case msg.GetStickerMessage() != nil:
		x := msg.GetStickerMessage()
		m.Type, dl, size, ctxInfo = "sticker", x, x.GetFileLength(), x.GetContextInfo()
		m.Media = &inboundMedia{Mime: x.GetMimetype()}
	case msg.GetLocationMessage() != nil:
		x := msg.GetLocationMessage()
		m.Type, m.Lat, m.Lng, m.Place, m.Address, ctxInfo = "location", x.GetDegreesLatitude(), x.GetDegreesLongitude(), x.GetName(), x.GetAddress(), x.GetContextInfo()
	default:
		return
	}
	m.Reply = ctxInfo.GetStanzaID()
	text := m.Text
	if m.Media != nil {
		text = m.Media.Caption
		if size > maxMediaBytes {
			b.log.Warn("whatsapp media too large, message dropped", "channel", s.id, "size", size)
			return
		}
		data, err := cli.Download(ctx, dl)
		if err != nil {
			b.log.Warn("whatsapp media download failed, message dropped", "channel", s.id, "error", err)
			return
		}
		sum := sha256.Sum256(data)
		m.Media.SHA256 = hex.EncodeToString(sum[:])
		if m.Media.Mime == "" {
			m.Media.Mime = "application/octet-stream"
		}
		if m.Media.ID, err = b.media.put(s.id, data, m.Media.Mime, m.Media.Filename); err != nil {
			b.log.Warn("whatsapp media not kept, message dropped", "channel", s.id, "error", err)
			return
		}
	}
	s.refs.put(info.ID, msgRef{chat: info.Chat, sender: info.Sender, text: preview(text)})
	body, err := messagePayload(s.ch.WABAID, s.ch.PhoneNumberID, s.display(), m)
	if err == nil {
		err = b.deliver(ctx, s, body)
	}
	if err != nil {
		b.log.Error("whatsapp message not delivered to the helpdesk", "channel", s.id, "error", err)
		if m.Media != nil {
			b.media.delete(m.Media.ID)
		}
	}
}

// receipt reports delivered and read for messages the bridge sent.
func (b *Bridge) receipt(s *session, e *events.Receipt) {
	status := ""
	switch e.Type {
	case types.ReceiptTypeDelivered:
		status = "delivered"
	case types.ReceiptTypeRead, types.ReceiptTypePlayed:
		status = "read"
	}
	if status == "" || e.IsGroup || !directChat(e.Chat) {
		return
	}
	ctx, cancel := context.WithTimeout(b.ctx, time.Minute)
	defer cancel()
	for _, id := range e.MessageIDs {
		if ref, ok := s.refs.get(id); ok && ref.to != "" {
			b.status(ctx, s, id, status, ref.to, e.Timestamp)
		}
	}
}

// status tells Libredesk about a sent, delivered or read message.
func (b *Bridge) status(ctx context.Context, s *session, id, status, to string, at time.Time) {
	body, err := statusPayload(s.ch.WABAID, s.ch.PhoneNumberID, s.display(), id, status, to, at)
	if err == nil {
		err = b.deliver(ctx, s, body)
	}
	if err != nil {
		b.log.Warn("whatsapp status not delivered to the helpdesk", "channel", s.id, "status", status, "error", err)
	}
}

// deliver posts a signed Cloud API webhook to the channel's inbox in its
// helpdesk, retrying briefly while Libredesk is busy.
func (b *Bridge) deliver(ctx context.Context, s *session, body []byte) error {
	h, err := b.st.GetHelpdesk(ctx, s.ch.HelpdeskID)
	if err != nil {
		return err
	}
	endpoint := strings.TrimRight(h.URL, "/") + "/webhooks/whatsapp/" + strconv.FormatInt(s.inboxID(), 10)
	var last error
	for _, wait := range []time.Duration{0, 2 * time.Second, 10 * time.Second} {
		select {
		case <-time.After(wait):
		case <-ctx.Done():
			return ctx.Err()
		}
		req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(body))
		if err != nil {
			return err
		}
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("X-Hub-Signature-256", signature(s.secret, body))
		resp, err := b.hc.Do(req)
		if err != nil {
			last = err
			continue
		}
		_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 64<<10))
		resp.Body.Close()
		switch {
		case resp.StatusCode/100 == 2:
			return nil
		case resp.StatusCode/100 == 4 && resp.StatusCode != http.StatusRequestTimeout && resp.StatusCode != http.StatusTooManyRequests:
			return fmt.Errorf("helpdesk answered %d", resp.StatusCode)
		}
		last = fmt.Errorf("helpdesk answered %d", resp.StatusCode)
	}
	return last
}
