package api

// The two directions between Rizamo and Libredesk. Inbound, Rizamo's webhook is
// stored and forwarded as a Messenger or Instagram webhook. Outbound, Libredesk
// calls the Graph API stand-in under /meta (LIBREDESK_META__API_URL) and its
// replies go to the Rizamo thread.

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/InkaNode/kuraka/internal/auth"
	"github.com/InkaNode/kuraka/internal/rizamo"
	"github.com/InkaNode/kuraka/internal/store"
)

const metaPrefix = "/meta"

const (
	maxHookBody = 256 << 10
	// How long a message waits for its helpdesk before it is dropped.
	deliveryWindow = 24 * time.Hour
	// How long ids are kept to skip repeats; Rizamo retries for about 18 hours.
	eventMemory = 7 * 24 * time.Hour
)

// Rizamo gives no attachment of an incoming message, only an empty text when the
// message is nothing else.
const attachmentNotice = "[Attachment: open the conversation in Instagram or Facebook to see it]"

func deskChannel(network string) string {
	if network == "facebook" {
		return "messenger"
	}
	return network
}

// rizamoWebhook verifies and stores a delivery, and answers at once: Rizamo
// waits 15 seconds, and delivery to Libredesk is retried by Kuraka.
func (s *Server) rizamoWebhook(w http.ResponseWriter, r *http.Request) {
	body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, maxHookBody))
	if err != nil {
		writeError(w, 413, "too_large", "Body too large or unreadable")
		return
	}
	secret, err := s.sealedSetting(r.Context(), rizamoSecretSetting)
	if err != nil {
		s.fail(w, err)
		return
	}
	if secret == "" || !rizamo.Verify(secret, r.Header, body, s.now()) {
		writeError(w, 401, "invalid_signature", "Invalid webhook signature")
		return
	}
	var event rizamo.Event
	if err := json.Unmarshal(body, &event); err != nil {
		writeError(w, 400, "invalid_input", "Invalid JSON body")
		return
	}
	// Only what will be forwarded is kept, so unlinked accounts leave no text.
	payload := ""
	wanted, err := s.rizamoEventWanted(r.Context(), event)
	if err != nil {
		s.fail(w, err)
		return
	}
	if wanted {
		payload = string(body)
	}
	if err := s.st.AddRizamoEvent(r.Context(), r.Header.Get("webhook-id"), payload, s.now()); err != nil {
		s.fail(w, err)
		return
	}
	if payload != "" {
		select {
		case s.rizamoWake <- struct{}{}:
		default:
		}
	}
	w.WriteHeader(http.StatusNoContent)
}

// rizamoEventWanted tells an event of a linked inbox: a social inbox of the
// account and kind, or the Instagram or Messenger inbox of a message.
func (s *Server) rizamoEventWanted(ctx context.Context, event rizamo.Event) (bool, error) {
	d := event.Data
	if d.AccountID == "" || d.ThreadID == "" || d.MessageID == "" {
		return false, nil
	}
	if slices.Contains(rizamoEvents, event.Type) && event.Kind() != "" {
		row, err := s.st.GetRizamoInboxByAccountKind(ctx, d.AccountID, event.Kind())
		if err == nil {
			return row.Status != "disabled", nil
		}
		if !errors.Is(err, store.ErrNotFound) {
			return false, err
		}
	}
	if event.Type != "message.received" || d.Kind != "dm" {
		return false, nil
	}
	_, err := s.st.GetRizamoChannelByAccount(ctx, d.AccountID)
	if errors.Is(err, store.ErrNotFound) {
		return false, nil
	}
	return err == nil, err
}

// StartRizamoDelivery forwards stored Rizamo messages to their helpdesks until
// ctx is cancelled.
func (s *Server) StartRizamoDelivery(ctx context.Context) <-chan struct{} {
	done := make(chan struct{})
	go func() {
		defer close(done)
		s.upgradeRizamoWebhook(ctx)
		ticker := time.NewTicker(10 * time.Second)
		defer ticker.Stop()
		var recovered time.Time
		for {
			if s.now().Sub(recovered) >= recoverEvery {
				s.recoverRizamoEvents(ctx)
				recovered = s.now()
			}
			s.deliverRizamo(ctx)
			select {
			case <-ctx.Done():
				return
			case <-s.rizamoWake:
			case <-ticker.C:
			}
		}
	}()
	return done
}

// deliverRizamo forwards the messages that are due, one at a time.
// frugal: serial, so a hanging helpdesk delays the others by its 20 s timeout
// per message; use a queue per helpdesk if that shows.
func (s *Server) deliverRizamo(ctx context.Context) {
	now := s.now()
	if err := s.st.PruneRizamoEvents(ctx, now.Add(-eventMemory)); err != nil && ctx.Err() == nil {
		s.log.Warn("rizamo event cleanup failed", "error", err)
	}
	events, err := s.st.DueRizamoEvents(ctx, now, 100)
	if err != nil {
		if ctx.Err() == nil {
			s.log.Error("rizamo event list failed", "error", err)
		}
		return
	}
	for _, e := range events {
		err := s.forwardRizamo(ctx, e)
		if ctx.Err() != nil {
			return
		}
		if err != nil && s.now().Sub(e.CreatedAt) < deliveryWindow {
			wait := min(time.Hour, 5*time.Second<<min(e.Attempts, 10))
			s.log.Warn("rizamo message not delivered, retrying", "event_id", e.ID, "retry_in", wait, "error", err)
			err = s.st.RetryRizamoEvent(ctx, e.ID, s.now().Add(wait))
		} else {
			if err != nil {
				s.log.Error("rizamo message dropped, the helpdesk did not take it", "event_id", e.ID, "error", err)
			}
			err = s.st.FinishRizamoEvent(ctx, e.ID)
		}
		if err != nil {
			s.log.Error("rizamo event update failed", "event_id", e.ID, "error", err)
		}
	}
}

// metaWebhook is the Messenger or Instagram webhook Libredesk expects. The
// sender id (PSID or IGSID) is the Rizamo thread id.
func metaWebhook(ch store.RizamoChannel, event rizamo.Event, now time.Time) ([]byte, error) {
	at, err := time.Parse(time.RFC3339, event.At)
	if err != nil {
		at = now
	}
	text := event.Data.Text
	if strings.TrimSpace(text) == "" {
		text = attachmentNotice
	}
	object := "page"
	if ch.Network == "instagram" {
		object = "instagram"
	}
	return json.Marshal(map[string]any{"object": object, "entry": []any{map[string]any{
		"id": ch.PageID, "time": at.UnixMilli(),
		"messaging": []any{map[string]any{
			"sender": map[string]string{"id": event.Data.ThreadID}, "recipient": map[string]string{"id": ch.PageID},
			"timestamp": at.UnixMilli(),
			"message":   map[string]string{"mid": event.Data.MessageID, "text": text},
		}},
	}}})
}

// forwardRizamo posts a stored message to its inbox. A nil result means there
// is nothing left to deliver.
func (s *Server) forwardRizamo(ctx context.Context, e store.RizamoEvent) error {
	var event rizamo.Event
	if err := json.Unmarshal([]byte(e.Payload), &event); err != nil {
		return nil // verified and parsed on arrival
	}
	if kind := event.Kind(); kind != "" {
		row, err := s.st.GetRizamoInboxByAccountKind(ctx, event.Data.AccountID, kind)
		if err == nil {
			return s.forwardSocial(ctx, e.ID, event, row)
		}
		if !errors.Is(err, store.ErrNotFound) {
			return err
		}
	}
	if event.Type != "message.received" || event.Data.Kind != "dm" {
		return nil // its social inbox is gone
	}
	ch, err := s.st.GetRizamoChannelByAccount(ctx, event.Data.AccountID)
	if errors.Is(err, store.ErrNotFound) {
		return nil // unlinked since
	}
	if err != nil {
		return err
	}
	if ch.InboxID == 0 {
		return errors.New("inbox is still being created")
	}
	h, err := s.st.GetHelpdesk(ctx, ch.HelpdeskID)
	if err != nil {
		return err
	}
	secret, err := s.box.Open(ch.AppSecretEnc)
	if err != nil {
		return err
	}
	// Libredesk asks the stand-in for the sender's name while it takes the message.
	name := event.Data.Author.Name
	if name == "" {
		name = event.Data.Author.Handle
	}
	if err := s.st.SaveRizamoThread(ctx, ch.ID, event.Data.ThreadID, name); err != nil {
		return err
	}
	body, err := metaWebhook(ch, event, s.now())
	if err != nil {
		return err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost,
		strings.TrimRight(h.URL, "/")+"/webhooks/meta/"+strconv.FormatInt(ch.InboxID, 10), bytes.NewReader(body))
	if err != nil {
		return err
	}
	mac := hmac.New(sha256.New, secret)
	mac.Write(body)
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-Hub-Signature-256", "sha256="+hex.EncodeToString(mac.Sum(nil)))
	resp, err := s.deskHooks.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 64<<10))
	if resp.StatusCode/100 != 2 {
		return fmt.Errorf("helpdesk answered %d", resp.StatusCode)
	}
	return nil
}

// graphError answers as Meta does; Libredesk shows the message on the reply.
func graphError(w http.ResponseWriter, status int, message string) {
	writeJSON(w, status, map[string]any{"error": map[string]any{"message": message, "type": "OAuthException", "code": status}})
}

const textOnly = "Attachments cannot be sent: Instagram and Messenger replies through Rizamo are text only"

// metaStandIn serves the Graph API calls of Libredesk's Messenger and Instagram
// inboxes: /meta/{version}/me/messages, /meta/{version}/{page}/subscribed_apps
// and /meta/{version}/{user}. Like /wa it is for the private network only.
func (s *Server) metaStandIn(w http.ResponseWriter, r *http.Request) {
	for _, header := range []string{"X-Forwarded-For", "X-Forwarded-Host", "X-Forwarded-Proto", "Forwarded"} {
		if r.Header.Get(header) != "" {
			writeError(w, 404, "not_found", "Resource not found")
			return
		}
	}
	// Large enough for Libredesk to finish an upload and read the refusal.
	r.Body = http.MaxBytesReader(w, r.Body, 101<<20)
	token, ok := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer ")
	if !ok || token == "" {
		graphError(w, 401, "Invalid access token")
		return
	}
	// Looked up by hash, so timing tells nothing about the token.
	ch, err := s.st.GetRizamoChannelByToken(r.Context(), auth.HashToken(token))
	if errors.Is(err, store.ErrNotFound) {
		graphError(w, 401, "Invalid access token: link the account in Kuraka to use this inbox")
		return
	}
	if err != nil {
		s.log.Error("meta stand-in channel lookup failed", "error", err)
		graphError(w, 500, "Kuraka could not read the inbox")
		return
	}
	parts := strings.Split(strings.TrimPrefix(r.URL.Path, metaPrefix+"/"), "/")
	switch {
	case r.Method == http.MethodPost && len(parts) == 3 && parts[1] == "me" && parts[2] == "messages":
		s.metaSend(w, r, ch)
	case r.Method == http.MethodPost && len(parts) == 3 && parts[1] == ch.PageID && parts[2] == "subscribed_apps":
		writeJSON(w, 200, map[string]bool{"success": true})
	case r.Method == http.MethodGet && len(parts) == 2:
		name, err := s.st.RizamoThreadName(r.Context(), ch.ID, parts[1])
		if err != nil {
			graphError(w, 404, "Unknown user")
			return
		}
		writeJSON(w, 200, map[string]string{"id": parts[1], "name": name})
	default:
		graphError(w, 404, "Unsupported request")
	}
}

func (s *Server) metaSend(w http.ResponseWriter, r *http.Request, ch store.RizamoChannel) {
	if kind, _, _ := mime.ParseMediaType(r.Header.Get("Content-Type")); kind != "application/json" {
		_, _ = io.Copy(io.Discard, r.Body)
		graphError(w, 400, textOnly)
		return
	}
	var in struct {
		Recipient struct {
			ID string `json:"id"`
		} `json:"recipient"`
		Message struct {
			Text       string          `json:"text"`
			Attachment json.RawMessage `json:"attachment"`
		} `json:"message"`
	}
	if err := json.NewDecoder(io.LimitReader(r.Body, 64<<10)).Decode(&in); err != nil {
		graphError(w, 400, "Invalid JSON body")
		return
	}
	if len(in.Message.Attachment) > 0 {
		graphError(w, 400, textOnly)
		return
	}
	if n := utf8.RuneCountInString(in.Message.Text); strings.TrimSpace(in.Message.Text) == "" || n > 2000 {
		graphError(w, 400, "A reply needs 1 to 2000 characters of text")
		return
	}
	if _, err := s.st.RizamoThreadName(r.Context(), ch.ID, in.Recipient.ID); err != nil {
		graphError(w, 400, "This person has not written to this inbox")
		return
	}
	c, err := s.rizamoClient(r.Context())
	if err != nil {
		graphError(w, 502, "Rizamo is not set up in Kuraka")
		return
	}
	sent, err := c.Reply(r.Context(), in.Recipient.ID, in.Message.Text)
	if err != nil {
		s.log.Warn("rizamo reply failed", "channel_id", ch.ID, "error", err)
		if ae, ok := errors.AsType[*rizamo.APIError](err); ok && ae.Message != "" {
			graphError(w, 400, "Rizamo: "+ae.Message)
			return
		}
		graphError(w, 502, "Rizamo did not answer; check the conversation before sending again")
		return
	}
	if sent.Delivery == "failed" {
		graphError(w, 400, "Rizamo: "+sent.DeliveryError)
		return
	}
	writeJSON(w, 200, map[string]string{"recipient_id": in.Recipient.ID, "message_id": sent.ID})
}
