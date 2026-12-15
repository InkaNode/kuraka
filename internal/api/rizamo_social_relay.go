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
				"reply_window_ends_at": nil, "contact": nil, "post": nil, "review": nil, "deleted": true}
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
		if found && (kind != "comment" || slices.ContainsFunc(messages, func(m rizamo.Message) bool { return m.First })) {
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
	var contact any
	if thread.Contact != nil {
		contact = socialPerson(thread.Contact)
	}
	env["thread"] = map[string]any{"id": thread.ID, "root_message_id": root, "post_id": nullable(thread.PostID),
		"network_post_id": nullable(thread.NetworkPostID), "reply_window_ends_at": nullable(thread.ReplyWindowEndsAt),
		"contact": contact, "post": post, "review": review, "deleted": false}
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
