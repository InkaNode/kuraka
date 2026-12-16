package api

// Rizamo's comments, reviews and Bluesky messages into Libredesk's social
// inboxes: each webhook event is a signal to read the thread again and send
// Libredesk its current state, signed with the inbox's secret.

import (
	"bytes"
	"cmp"
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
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

// A delivery reads up to socialMaxPages pages of a thread, newest first, until
// it has the message it is about and the comment that started the thread.
const socialPageSize, socialMaxPages = 100, 5

// errForeignThread is a thread that is not of the inbox's account and kind.
var errForeignThread = errors.New("thread of another account or kind")

func nullable(v string) any {
	if v == "" {
		return nil
	}
	return v
}

func socialPerson(c *rizamo.Contact) map[string]any {
	if c == nil {
		return map[string]any{"name": "", "handle": "", "avatar_url": ""}
	}
	return map[string]any{"name": c.Name, "handle": c.Handle, "avatar_url": c.AvatarURL}
}

// socialMessage is a message as the contract has it. A message with no author
// is the thread's contact's when it came in, the account's when it went out.
func socialMessage(m rizamo.Message, contact *rizamo.Contact) map[string]any {
	author := socialPerson(m.Author)
	switch {
	case m.Author != nil:
	case m.Direction == "in":
		author = socialPerson(contact)
	case m.SentBy != nil:
		author["name"] = m.SentBy.Name
	}
	attachments := make([]any, 0)
	for _, a := range m.Attachments {
		if a.URL != "" {
			attachments = append(attachments, map[string]string{"type": a.Type, "url": a.URL})
		}
	}
	var liked any
	if m.Liked != nil {
		liked = *m.Liked
	}
	return map[string]any{"id": m.ID, "direction": m.Direction, "author": author, "text": m.Text, "at": m.At,
		"first": m.First, "hidden": m.Hidden, "liked": liked, "status": cmp.Or(m.Delivery, "sent"),
		"delivery_error": m.DeliveryError, "deleted": false, "attachments": attachments}
}

// socialEnvelope reads the thread and builds what Libredesk takes. A thread
// Rizamo no longer has is sent as deleted.
func (s *Server) socialEnvelope(ctx context.Context, c *rizamo.Client, acc store.RizamoAccount, kind, threadID, messageID string) (map[string]any, error) {
	env := map[string]any{"provider": "rizamo", "account_id": acc.AccountID, "network": acc.Network, "kind": kind}
	var thread rizamo.Thread
	var messages []rizamo.Message
	before, complete := "", false
	for page := range socialMaxPages {
		detail, err := c.GetThread(ctx, threadID, socialPageSize, before)
		if ae, ok := errors.AsType[*rizamo.APIError](err); ok && ae.Status == http.StatusNotFound && page == 0 {
			env["thread"] = map[string]any{"id": threadID, "root_message_id": "", "post_id": nil, "network_post_id": nil,
				"reply_window_ends_at": nil, "contact": nil, "post": nil, "review": nil, "mention": nil, "private_reply": nil,
				"deleted": true}
			env["messages"] = []any{}
			return env, nil
		}
		if err != nil {
			return nil, err
		}
		if page == 0 {
			thread = detail.Thread
		}
		messages = append(detail.Messages, messages...)
		if before = detail.NextCursor; before == "" {
			complete = true
			break
		}
		found := slices.ContainsFunc(messages, func(m rizamo.Message) bool { return m.ID == messageID })
		if found && (kind != "comment" && kind != "mention" || slices.ContainsFunc(messages, func(m rizamo.Message) bool { return m.First })) {
			break
		}
	}
	// The event names the account, but only the thread Rizamo gives says
	// whose it is now: a thread of another account or profile goes nowhere.
	if thread.ID != threadID || thread.AccountID != acc.AccountID || thread.Network != acc.Network ||
		thread.ProfileID != acc.ProfileID || thread.Kind != kind {
		return nil, errForeignThread
	}
	root := ""
	if i := slices.IndexFunc(messages, func(m rizamo.Message) bool { return m.First }); i >= 0 {
		root = messages[i].ID
	} else if complete && len(messages) > 0 && kind != "dm" {
		root = messages[0].ID
	}
	var post, review any
	if thread.NetworkPostID != "" {
		// Without the post the comments still go; a later delivery fills it.
		if np, err := c.GetNetworkPost(ctx, thread.NetworkPostID); err == nil {
			post = map[string]any{"caption": np.Caption, "url": np.URL, "thumbnail_url": np.ThumbnailURL}
		} else {
			s.log.Warn("rizamo post not read", "network_post_id", thread.NetworkPostID, "error", err)
		}
	}
	if r := thread.Review; r != nil {
		state := ""
		if r.Reply != nil {
			state = r.Reply.State
		}
		var rating any
		if r.Rating != nil {
			rating = *r.Rating
		}
		review = map[string]any{"rating": rating, "location": acc.Name, "state": state, "updated_at": thread.LastMessageAt}
	}
	var mention, privateReply any
	if m := thread.Mention; m != nil {
		mention = map[string]any{"in": m.In, "url": nullable(m.URL)}
	}
	if p := thread.PrivateReply; p != nil {
		privateReply = map[string]any{"at": p.At, "thread_id": nullable(p.ThreadID)}
	}
	var contact any
	if thread.Contact != nil {
		contact = socialPerson(thread.Contact)
	}
	env["thread"] = map[string]any{"id": thread.ID, "root_message_id": root, "post_id": nullable(thread.PostID),
		"network_post_id": nullable(thread.NetworkPostID), "reply_window_ends_at": nullable(thread.ReplyWindowEndsAt),
		"contact": contact, "post": post, "review": review, "mention": mention, "private_reply": privateReply, "deleted": false}
	list := make([]any, 0, len(messages))
	for _, m := range messages {
		list = append(list, socialMessage(m, thread.Contact))
	}
	env["messages"] = list
	return env, nil
}

// forwardSocial sends the thread of an event to its social inbox. A nil result
// means there is nothing left to deliver.
func (s *Server) forwardSocial(ctx context.Context, delivery string, event rizamo.Event, row store.RizamoInbox) error {
	switch row.Status {
	case "disabled":
		return nil
	case "provisioning":
		return errors.New("inbox is still being created")
	}
	acc, err := s.st.GetRizamoAccount(ctx, row.AccountID)
	if err != nil {
		return err
	}
	h, err := s.st.GetHelpdesk(ctx, row.HelpdeskID)
	if err != nil {
		return err
	}
	secret, err := s.box.Open(row.WebhookSecretEnc)
	if err != nil {
		return err
	}
	c, err := s.rizamoClient(ctx)
	if err != nil {
		return err
	}
	env, err := s.socialEnvelope(ctx, c, acc, row.Kind, event.Data.ThreadID, event.Data.MessageID)
	if errors.Is(err, errForeignThread) {
		s.log.Warn("rizamo thread not of its inbox, dropped", "event_id", delivery, "thread_id", event.Data.ThreadID)
		return nil
	}
	if err != nil {
		return err
	}
	body, err := json.Marshal(env)
	if err != nil {
		return err
	}
	stamp := strconv.FormatInt(s.now().Unix(), 10)
	mac := hmac.New(sha256.New, secret)
	mac.Write([]byte(stamp + "." + delivery + "."))
	mac.Write(body)
	req, err := http.NewRequestWithContext(ctx, http.MethodPost,
		strings.TrimRight(h.URL, "/")+"/webhooks/social/"+strconv.FormatInt(row.InboxID, 10), bytes.NewReader(body))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-Kuraka-Delivery", delivery)
	req.Header.Set("X-Kuraka-Timestamp", stamp)
	req.Header.Set("X-Kuraka-Signature", "v1="+hex.EncodeToString(mac.Sum(nil)))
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

const rizamoSinceSetting = "rizamo.events_since"

// Recovery reads Rizamo's event list every recoverEvery, from where the last
// read ended less recoverOverlap, for events the webhook did not bring.
const (
	recoverEvery   = 15 * time.Minute
	recoverOverlap = 10 * time.Minute
	recoverPages   = 20
)

// rizamoEventPage is how many events a read asks for; tests make it small.
var rizamoEventPage = 200

// recoverRizamoEvents stores the events of the webhook's types since the last
// read. Events keep their ids, so one the webhook brought is not stored twice.
// The first read only marks where the next starts.
func (s *Server) recoverRizamoEvents(ctx context.Context) {
	hook, err := s.st.GetSetting(ctx, rizamoWebhookIDSetting)
	if err != nil || hook == "" {
		return
	}
	c, err := s.rizamoClient(ctx)
	if err != nil {
		return
	}
	until := s.now().UTC()
	since, err := s.st.GetSetting(ctx, rizamoSinceSetting)
	if err != nil {
		return
	}
	from, err := time.Parse(time.RFC3339, since)
	if err == nil {
		from = from.Add(-recoverOverlap)
		woke := false
		for _, kind := range rizamoEvents {
			cursor := ""
			for range recoverPages {
				items, next, err := c.ListEvents(ctx, rizamo.EventListOptions{Type: kind, Since: from.Format(time.RFC3339),
					Until: until.Format(time.RFC3339), Limit: rizamoEventPage, Cursor: cursor})
				if err != nil {
					s.log.Warn("rizamo events not read", "type", kind, "error", err)
					return // read again from the same point
				}
				for _, item := range items {
					body, err := json.Marshal(item)
					if err != nil {
						continue
					}
					var event rizamo.Event
					if json.Unmarshal(body, &event) != nil {
						continue
					}
					wanted, err := s.rizamoEventWanted(ctx, event)
					if err != nil {
						return
					}
					payload := ""
					if wanted {
						payload, woke = string(body), true
					}
					if err := s.st.AddRizamoEvent(ctx, item.ID, payload, s.now()); err != nil {
						return
					}
				}
				if cursor = next; cursor == "" {
					break
				}
			}
			if cursor != "" {
				s.log.Warn("rizamo events left unread", "type", kind, "pages", recoverPages)
			}
		}
		if woke {
			select {
			case s.rizamoWake <- struct{}{}:
			default:
			}
		}
	}
	if err := s.st.SetSetting(ctx, rizamoSinceSetting, until.Format(time.RFC3339)); err != nil {
		s.log.Warn("rizamo event progress not stored", "error", err)
	}
}

const socialRelayPrefix = "/social-relay"

// socialTextLimits are the replies' lengths, in characters, per network.
var socialTextLimits = map[string]int{"instagram": 2000, "facebook": 2000, "youtube": 2000, "google": 2000,
	"telegram": 2000, "tiktok": 1200, "linkedin": 1248, "threads": 500, "bluesky": 300}

// The relay's error codes Rizamo may give that pass on as they are.
var socialRelayCodes = []string{"capability_missing", "window_closed", "text_too_long"}

func relayError(w http.ResponseWriter, status int, code, message string) {
	writeJSON(w, status, map[string]any{"error": map[string]string{"code": code, "message": message}})
}

// relayRizamoError answers for a failed Rizamo call. An unclear outcome is
// rizamo_error, which Libredesk does not retry: the next delivery settles it.
func relayRizamoError(w http.ResponseWriter, err error) {
	ae, ok := errors.AsType[*rizamo.APIError](err)
	switch {
	case !ok || ae.Status >= 500 || ae.Status == http.StatusUnauthorized || ae.Status == http.StatusForbidden:
		relayError(w, 502, "rizamo_error", "Rizamo did not take it; check the conversation before trying again")
	case ae.Status == http.StatusNotFound:
		relayError(w, 404, "not_found", "Not found in this inbox")
	case ae.Status == http.StatusConflict:
		relayError(w, 409, "conflict", cmp.Or(ae.Message, "Rizamo refused it"))
	case ae.Status == http.StatusTooManyRequests:
		w.Header().Set("Retry-After", strconv.Itoa(max(1, int(ae.RetryAfter.Seconds()))))
		relayError(w, 429, "rate_limited", "Too many requests to Rizamo")
	case slices.Contains(socialRelayCodes, ae.Code):
		relayError(w, 422, ae.Code, cmp.Or(ae.Message, ae.Code))
	default:
		relayError(w, 422, "invalid_input", cmp.Or(ae.Message, "Rizamo refused it"))
	}
}

// socialRelay serves the replies and moderation of Libredesk's social inboxes,
// each with its inbox's bearer, and does them through Rizamo:
// /social-relay/threads/{thread}/messages[/{message}[/like]] and
// /social-relay/threads/{thread}/private-reply. Like /meta it is
// for the private network only.
func (s *Server) socialRelay(w http.ResponseWriter, r *http.Request) {
	for _, header := range []string{"X-Forwarded-For", "X-Forwarded-Host", "X-Forwarded-Proto", "Forwarded"} {
		if r.Header.Get(header) != "" {
			relayError(w, 404, "not_found", "Resource not found")
			return
		}
	}
	ctx := r.Context()
	token, ok := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer ")
	if !ok || token == "" {
		relayError(w, 401, "invalid_token", "Invalid token")
		return
	}
	// Looked up by hash, so timing tells nothing about the token.
	row, err := s.st.GetRizamoInboxByBearer(ctx, auth.HashToken(token))
	if errors.Is(err, store.ErrNotFound) || err == nil && row.Status != "active" {
		relayError(w, 401, "invalid_token", "Invalid token: the inbox is not linked in Kuraka")
		return
	}
	if err != nil {
		s.log.Error("social relay inbox lookup failed", "error", err)
		relayError(w, 500, "internal_error", "Kuraka could not read the inbox")
		return
	}
	parts := strings.Split(strings.TrimPrefix(r.URL.Path, socialRelayPrefix+"/"), "/")
	private := len(parts) == 3 && parts[2] == "private-reply" && r.Method == http.MethodPost
	if len(parts) < 3 || len(parts) > 5 || parts[0] != "threads" || parts[1] == "" || parts[2] != "messages" && !private ||
		len(parts) >= 4 && parts[3] == "" || len(parts) == 5 && parts[4] != "like" {
		relayError(w, 404, "not_found", "Unsupported request")
		return
	}
	threadID, messageID := parts[1], ""
	if len(parts) >= 4 {
		messageID = parts[3]
	}
	var in struct {
		Text           string `json:"text"`
		IdempotencyKey string `json:"idempotency_key"`
		RetryOf        string `json:"retry_of"`
		Hidden         *bool  `json:"hidden"`
		Liked          *bool  `json:"liked"`
	}
	if r.Method == http.MethodPost || r.Method == http.MethodPatch {
		if err := json.NewDecoder(io.LimitReader(r.Body, 64<<10)).Decode(&in); err != nil {
			relayError(w, 422, "invalid_input", "Invalid JSON body")
			return
		}
	}
	acc, err := s.st.GetRizamoAccount(ctx, row.AccountID)
	if err != nil {
		relayError(w, 500, "internal_error", "Kuraka could not read the inbox")
		return
	}
	c, err := s.rizamoClient(ctx)
	if err != nil {
		relayError(w, 502, "rizamo_error", "Rizamo is not set up in Kuraka")
		return
	}
	// The thread must be of this inbox's account and kind, as it is now.
	detail, err := c.GetThread(ctx, threadID, 1, "")
	if err != nil {
		relayRizamoError(w, err)
		return
	}
	thread := detail.Thread
	if thread.ID != threadID || thread.AccountID != acc.AccountID || thread.ProfileID != acc.ProfileID || thread.Kind != row.Kind {
		relayError(w, 404, "not_found", "Not found in this inbox")
		return
	}
	if private {
		s.socialPrivateReply(w, r, c, acc, row, thread, in.Text, in.IdempotencyKey)
		return
	}
	if thread.Kind == "mention" && len(parts) != 3 {
		relayError(w, 422, "invalid_input", "A mention is on another account's post: it can only be answered")
		return
	}
	var m rizamo.Message
	switch {
	case r.Method == http.MethodPost && len(parts) == 3:
		limit := socialTextLimits[acc.Network]
		switch {
		case strings.TrimSpace(in.Text) == "" || in.IdempotencyKey == "" || len(in.IdempotencyKey) > 200 || len(in.RetryOf) > 200:
			relayError(w, 422, "invalid_input", "A reply needs text and an idempotency key")
			return
		case utf8.RuneCountInString(in.Text) > limit:
			relayError(w, 422, "text_too_long", fmt.Sprintf("A reply on %s has at most %d characters", acc.Network, limit))
			return
		}
		if end, err := time.Parse(time.RFC3339, thread.ReplyWindowEndsAt); err == nil && !s.now().Before(end) {
			relayError(w, 422, "window_closed", "The time to reply to this conversation has ended")
			return
		}
		m, err = c.ReplyWithOptions(ctx, threadID, in.Text, in.RetryOf, in.IdempotencyKey)
	case r.Method == http.MethodPatch && len(parts) == 4:
		if in.Hidden == nil {
			relayError(w, 422, "invalid_input", "hidden is required")
			return
		}
		m, err = c.SetMessageHidden(ctx, threadID, messageID, *in.Hidden)
	case r.Method == http.MethodDelete && len(parts) == 4:
		var res rizamo.DeleteMessageResult
		if res, err = c.DeleteMessage(ctx, threadID, messageID); err != nil {
			relayRizamoError(w, err)
			return
		}
		writeJSON(w, 200, map[string]bool{"deleted": true, "thread_deleted": res.ThreadDeleted})
		return
	case r.Method == http.MethodPost && len(parts) == 5:
		if in.Liked == nil || in.IdempotencyKey == "" || len(in.IdempotencyKey) > 200 {
			relayError(w, 422, "invalid_input", "liked and an idempotency key are required")
			return
		}
		m, err = c.SetMessageLiked(ctx, threadID, messageID, *in.Liked, in.IdempotencyKey)
	default:
		relayError(w, 404, "not_found", "Unsupported request")
		return
	}
	if err != nil {
		s.log.Warn("social relay call failed", "inbox_id", row.ID, "thread_id", threadID, "error", err)
		relayRizamoError(w, err)
		return
	}
	writeJSON(w, 200, map[string]any{"message": socialMessage(m, thread.Contact)})
}

// privateReplyWindow is how long after a comment Meta takes its private reply.
const privateReplyWindow = 7 * 24 * time.Hour

// socialPrivateReply sends a comment's one private reply. Rizamo's error codes
// do not tell its refusals apart, so a refused one is explained from the
// thread, the account and the comment as they are.
func (s *Server) socialPrivateReply(w http.ResponseWriter, r *http.Request, c *rizamo.Client, acc store.RizamoAccount,
	row store.RizamoInbox, thread rizamo.Thread, text, key string) {
	ctx := r.Context()
	sent := func() { relayError(w, 409, "private_reply_sent", "This comment already got its private reply") }
	switch {
	case thread.Kind != "comment" || acc.Network != "instagram" && acc.Network != "facebook":
		relayError(w, 422, "private_reply_unsupported", "Only Instagram and Facebook comments can be answered privately")
		return
	case thread.PrivateReply != nil:
		sent()
		return
	case strings.TrimSpace(text) == "" || key == "" || len(key) > 200:
		relayError(w, 422, "invalid_input", "A private reply needs text and an idempotency key")
		return
	case len(text) > 1000:
		relayError(w, 422, "text_too_long", "A private reply has at most 1000 bytes")
		return
	}
	m, err := c.PrivateReply(ctx, thread.ID, text, key)
	if err == nil {
		writeJSON(w, 200, map[string]any{"private_reply": map[string]any{
			"at": cmp.Or(m.At, s.now().UTC().Format(time.RFC3339)), "thread_id": nullable(m.ThreadID)}})
		return
	}
	s.log.Warn("social private reply failed", "inbox_id", row.ID, "thread_id", thread.ID, "error", err)
	if ae, ok := errors.AsType[*rizamo.APIError](err); ok && slices.Contains([]int{400, 403, 409, 422}, ae.Status) {
		detail, readErr := c.GetThread(ctx, thread.ID, socialPageSize, "")
		if readErr == nil && detail.Thread.PrivateReply != nil {
			sent()
			return
		}
		if a, err := c.Account(ctx, acc.AccountID); err == nil && (a.MessagesOff || !slices.Contains(a.Capabilities, "messages")) {
			relayError(w, 422, "messages_off", "The account cannot send messages")
			return
		}
		for page := 1; readErr == nil; page++ {
			if i := slices.IndexFunc(detail.Messages, func(m rizamo.Message) bool { return m.First }); i >= 0 {
				if at, err := time.Parse(time.RFC3339, detail.Messages[i].At); err == nil && s.now().Sub(at) > privateReplyWindow {
					relayError(w, 422, "private_reply_expired", "The comment is more than 7 days old")
					return
				}
				break
			}
			if detail.NextCursor == "" || page == socialMaxPages {
				break
			}
			detail, readErr = c.GetThread(ctx, thread.ID, socialPageSize, detail.NextCursor)
		}
	}
	relayRizamoError(w, err)
}
