// Package rizamo is the small part of the Rizamo API (https://docs.rizamo.com)
// that Instagram and Facebook Messenger need.
package rizamo

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"
)

// BaseURL is the Rizamo API root.
const BaseURL = "https://api.rizamo.com/v1"

type Client struct {
	base, key string
	http      *http.Client
}

// New calls the API at base with an rz_live_ key. The timeout stays under the
// 30 seconds Libredesk waits for a reply to be sent.
func New(base, key string) *Client {
	return &Client{base: base, key: key, http: &http.Client{Timeout: 25 * time.Second,
		// A redirect is never part of the API and must not carry the key along.
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}}
}

// APIError is Rizamo's error answer. Its message is meant to be shown to a person.
type APIError struct {
	Status        int
	Code, Message string
	RetryAfter    time.Duration
}

func (e *APIError) Error() string {
	return fmt.Sprintf("rizamo: status %d %s: %s", e.Status, e.Code, e.Message)
}

type Profile struct {
	ID   string `json:"id"`
	Name string `json:"name"`
}

type Account struct {
	ID           string   `json:"id"`
	ProfileID    string   `json:"profileId"`
	Network      string   `json:"network"`
	Handle       string   `json:"handle"`
	Name         string   `json:"name"`
	Status       string   `json:"status"`
	Billing      string   `json:"billing"`
	Capabilities []string `json:"capabilities"`
	// Login is the network the account logged in through, and ConnectionID that
	// login: one reconnect renews every account it brought.
	Login        string `json:"login"`
	ConnectionID string `json:"connectionId"`
	ReconnectBy  string `json:"reconnectBy"` // RFC 3339, "" when access does not run out
	MessagesOff  bool   `json:"messagesOff"` // Instagram's "Allow access to messages" is off
}

type ConnectLink struct {
	URL       string `json:"url"`
	ExpiresAt string `json:"expiresAt"`
}

type Contact struct {
	Name      string `json:"name"`
	Handle    string `json:"handle"`
	Initials  string `json:"initials"`
	Color     string `json:"color"`
	AvatarURL string `json:"avatarUrl"`
}

type ActorBehalfOf struct {
	UserID string `json:"userId"`
	Name   string `json:"name"`
}

type Actor struct {
	Type         string         `json:"type"`
	Agent        string         `json:"agent,omitempty"`
	Name         string         `json:"name"`
	AgentID      string         `json:"agentId,omitempty"`
	UserID       string         `json:"userId,omitempty"`
	Initials     string         `json:"initials,omitempty"`
	KeyID        string         `json:"keyId,omitempty"`
	AutomationID string         `json:"automationId,omitempty"`
	OnBehalfOf   *ActorBehalfOf `json:"onBehalfOf,omitempty"`
}

type ReviewReply struct {
	State string `json:"state"`
	Issue string `json:"issue"`
}

type ReviewMedia struct {
	Type string `json:"type"`
	URL  string `json:"url"`
}

type Review struct {
	Rating *int          `json:"rating"`
	Media  []ReviewMedia `json:"media"`
	Reply  *ReviewReply  `json:"reply"`
}

// ThreadMention is where another account's post mentions the account.
type ThreadMention struct {
	In  string `json:"in"`  // caption or comment
	URL string `json:"url"` // the post on the network, "" when unknown
}

// ThreadPrivateReply says a comment got its one private reply, and in which dm thread.
type ThreadPrivateReply struct {
	At       string `json:"at"`
	ThreadID string `json:"threadId"`
}

type Thread struct {
	ID                string   `json:"id"`
	ProfileID         string   `json:"profileId"`
	AccountID         string   `json:"accountId"`
	Network           string   `json:"network"`
	Kind              string   `json:"kind"`
	Review            *Review  `json:"review"`
	Contact           *Contact `json:"contact"`
	PostID            string   `json:"postId"`
	NetworkPostID     string   `json:"networkPostId"`
	Preview           string   `json:"preview"`
	LastMessageAt     string   `json:"lastMessageAt"`
	Unread            bool     `json:"unread"`
	Status            string   `json:"status"`
	Assignee          *Actor   `json:"assignee"`
	Sentiment         string   `json:"sentiment"`
	ReplyWindowEndsAt string   `json:"replyWindowEndsAt"`

	Mention      *ThreadMention      `json:"mention"`
	PrivateReply *ThreadPrivateReply `json:"privateReply"`
}

type Attachment struct {
	Type       string `json:"type"`
	URL        string `json:"url"`
	PreviewURL string `json:"previewUrl"`
}

type Message struct {
	ID            string       `json:"id"`
	ThreadID      string       `json:"threadId"`
	Direction     string       `json:"direction"`
	Text          string       `json:"text"`
	Attachments   []Attachment `json:"attachments"`
	At            string       `json:"at"`
	SentBy        *Actor       `json:"sentBy"`
	Author        *Contact     `json:"author"`
	Delivery      string       `json:"delivery"`
	DeliveryError string       `json:"deliveryError"`
	Hidden        bool         `json:"hidden"`
	Liked         *bool        `json:"liked"`
	First         bool         `json:"first"`
}

type NetworkPost struct {
	ID                 string            `json:"id"`
	ProfileID          string            `json:"profileId"`
	AccountID          string            `json:"accountId"`
	Network            string            `json:"network"`
	NetworkID          string            `json:"networkId"`
	Origin             string            `json:"origin"`
	PostID             string            `json:"postId"`
	Format             string            `json:"format"`
	Caption            string            `json:"caption"`
	URL                string            `json:"url"`
	ThumbnailURL       string            `json:"thumbnailUrl"`
	PublishedAt        string            `json:"publishedAt"`
	DeletedAt          string            `json:"deletedAt"`
	Metrics            map[string]*int64 `json:"metrics"`
	MetricsAt          string            `json:"metricsAt"`
	Details            json.RawMessage   `json:"details"`
	DetailsAt          string            `json:"detailsAt"`
	MetricsUnavailable string            `json:"metricsUnavailable"`
	Promoted           *bool             `json:"promoted"`
	MetricsFinal       *bool             `json:"metricsFinal"`
}

type InboxPost struct {
	Post          NetworkPost `json:"post"`
	Threads       int         `json:"threads"`
	Open          int         `json:"open"`
	Unread        int         `json:"unread"`
	LastMessageAt string      `json:"lastMessageAt"`
}

type EventResource struct {
	Type string `json:"type"`
	ID   string `json:"id"`
}

type ActivityEvent struct {
	ID       string          `json:"id"`
	Type     string          `json:"type"`
	At       string          `json:"at"`
	Actor    *Actor          `json:"actor"`
	Summary  string          `json:"summary"`
	Resource EventResource   `json:"resource"`
	Data     json.RawMessage `json:"data"`
}

type ThreadListOptions struct {
	Status        string
	Kind          string
	ProfileID     string
	AssigneeID    string
	NetworkPostID string
	Limit         int
	Cursor        string
}

type ThreadDetail struct {
	Thread     Thread    `json:"thread"`
	Messages   []Message `json:"messages"`
	NextCursor string    `json:"nextCursor"`
}

type EventListOptions struct {
	Type       string
	ResourceID string
	Since      string
	Until      string
	Limit      int
	Cursor     string
}

type DeleteMessageResult struct {
	ID            string `json:"id"`
	ThreadDeleted bool   `json:"threadDeleted"`
}

type Webhook struct {
	ID     string   `json:"id"`
	URL    string   `json:"url"`
	Events []string `json:"events"` // nil: every event
}

func (c *Client) Profiles(ctx context.Context) ([]Profile, error) {
	var out struct {
		Items []Profile `json:"items"`
	}
	err := c.do(ctx, http.MethodGet, "/profiles", nil, &out)
	return out.Items, err
}

func (c *Client) CreateProfile(ctx context.Context, name string) (Profile, error) {
	var out Profile
	err := c.do(ctx, http.MethodPost, "/profiles", map[string]string{"name": name}, &out)
	if err == nil && out.ID == "" {
		err = fmt.Errorf("rizamo: profile create returned no id")
	}
	return out, err
}

// Accounts lists every connected account, of one profile when profileID is set.
func (c *Client) Accounts(ctx context.Context, profileID string) ([]Account, error) {
	path := "/accounts"
	if profileID != "" {
		path += "?profileId=" + url.QueryEscape(profileID)
	}
	var out struct {
		Items []Account `json:"items"`
	}
	err := c.do(ctx, http.MethodGet, path, nil, &out)
	return out.Items, err
}

func (c *Client) Account(ctx context.Context, id string) (Account, error) {
	var out Account
	err := c.do(ctx, http.MethodGet, "/accounts/"+url.PathEscape(id), nil, &out)
	return out, err
}

// ConnectLink returns a link that connects network accounts to the profile.
func (c *Client) ConnectLink(ctx context.Context, network, profileID, redirectURL string) (ConnectLink, error) {
	q := url.Values{"profileId": {profileID}, "redirectUrl": {redirectURL}}
	var out ConnectLink
	err := c.do(ctx, http.MethodGet, "/connect/"+url.PathEscape(network)+"?"+q.Encode(), nil, &out)
	if err == nil && out.URL == "" {
		err = fmt.Errorf("rizamo: connect returned no url")
	}
	return out, err
}

// ReconnectLink returns a link where a person logs in again for a login
// (Account.ConnectionID), renewing its accounts in their profiles.
func (c *Client) ReconnectLink(ctx context.Context, network, connectionID, redirectURL string) (ConnectLink, error) {
	q := url.Values{"connectionId": {connectionID}, "redirectUrl": {redirectURL}}
	var out ConnectLink
	err := c.do(ctx, http.MethodGet, "/connect/"+url.PathEscape(network)+"?"+q.Encode(), nil, &out)
	if err == nil && out.URL == "" {
		err = fmt.Errorf("rizamo: connect returned no url")
	}
	return out, err
}

// ListThreads returns inbox threads ordered by newest message, with nextCursor.
func (c *Client) ListThreads(ctx context.Context, opts ThreadListOptions) ([]Thread, string, error) {
	q := url.Values{}
	addQuery(q, "status", opts.Status)
	addQuery(q, "kind", opts.Kind)
	addQuery(q, "profileId", opts.ProfileID)
	addQuery(q, "assigneeId", opts.AssigneeID)
	addQuery(q, "networkPostId", opts.NetworkPostID)
	if opts.Limit > 0 {
		q.Set("limit", strconv.Itoa(opts.Limit))
	}
	addQuery(q, "cursor", opts.Cursor)
	var out struct {
		Items      []Thread `json:"items"`
		NextCursor string   `json:"nextCursor"`
	}
	err := c.do(ctx, http.MethodGet, withQuery("/inbox/threads", q), nil, &out)
	return out.Items, out.NextCursor, err
}

// GetThread returns thread metadata and a page of messages (oldest first in page),
// with nextCursor passed back as before for older messages.
func (c *Client) GetThread(ctx context.Context, id string, limit int, before string) (ThreadDetail, error) {
	q := url.Values{}
	if limit > 0 {
		q.Set("limit", strconv.Itoa(limit))
	}
	addQuery(q, "before", before)
	var out ThreadDetail
	err := c.do(ctx, http.MethodGet, withQuery("/inbox/threads/"+url.PathEscape(id), q), nil, &out)
	return out, err
}

// ListInboxPosts returns commented posts, with nextCursor.
func (c *Client) ListInboxPosts(ctx context.Context, profileID string, limit int, cursor string) ([]InboxPost, string, error) {
	q := url.Values{}
	addQuery(q, "profileId", profileID)
	if limit > 0 {
		q.Set("limit", strconv.Itoa(limit))
	}
	addQuery(q, "cursor", cursor)
	var out struct {
		Items      []InboxPost `json:"items"`
		NextCursor string      `json:"nextCursor"`
	}
	err := c.do(ctx, http.MethodGet, withQuery("/inbox/posts", q), nil, &out)
	return out.Items, out.NextCursor, err
}

func (c *Client) GetNetworkPost(ctx context.Context, id string) (NetworkPost, error) {
	var out NetworkPost
	err := c.do(ctx, http.MethodGet, "/network-posts/"+url.PathEscape(id), nil, &out)
	return out, err
}

func (c *Client) ListEvents(ctx context.Context, opts EventListOptions) ([]ActivityEvent, string, error) {
	q := url.Values{}
	addQuery(q, "type", opts.Type)
	addQuery(q, "resourceId", opts.ResourceID)
	addQuery(q, "since", opts.Since)
	addQuery(q, "until", opts.Until)
	if opts.Limit > 0 {
		q.Set("limit", strconv.Itoa(opts.Limit))
	}
	addQuery(q, "cursor", opts.Cursor)
	var out struct {
		Items      []ActivityEvent `json:"items"`
		NextCursor string          `json:"nextCursor"`
	}
	err := c.do(ctx, http.MethodGet, withQuery("/events", q), nil, &out)
	return out.Items, out.NextCursor, err
}

// Reply sends a text of up to 2000 characters in an inbox thread.
func (c *Client) Reply(ctx context.Context, threadID, text string) (Message, error) {
	return c.ReplyWithOptions(ctx, threadID, text, "", "")
}

// ReplyWithOptions sends a reply with optional retryOf message id and Idempotency-Key.
func (c *Client) ReplyWithOptions(ctx context.Context, threadID, text, retryOf, idempotencyKey string) (Message, error) {
	body := map[string]string{"text": text}
	if retryOf != "" {
		body["retryOf"] = retryOf
	}
	var out Message
	err := c.doWithHeaders(ctx, http.MethodPost, "/inbox/threads/"+url.PathEscape(threadID)+"/messages", idempotencyHeaders(idempotencyKey), body, &out)
	return out, err
}

// PrivateReply answers a comment thread's first comment with a direct message.
// The message it returns is in the dm thread.
func (c *Client) PrivateReply(ctx context.Context, threadID, text, idempotencyKey string) (Message, error) {
	var out Message
	path := "/inbox/threads/" + url.PathEscape(threadID) + "/private-reply"
	err := c.doWithHeaders(ctx, http.MethodPost, path, idempotencyHeaders(idempotencyKey), map[string]string{"text": text}, &out)
	return out, err
}

func (c *Client) SetMessageHidden(ctx context.Context, threadID, messageID string, hidden bool) (Message, error) {
	var out Message
	path := "/inbox/threads/" + url.PathEscape(threadID) + "/messages/" + url.PathEscape(messageID)
	err := c.do(ctx, http.MethodPatch, path, map[string]bool{"hidden": hidden}, &out)
	return out, err
}

func (c *Client) DeleteMessage(ctx context.Context, threadID, messageID string) (DeleteMessageResult, error) {
	var out DeleteMessageResult
	path := "/inbox/threads/" + url.PathEscape(threadID) + "/messages/" + url.PathEscape(messageID)
	err := c.do(ctx, http.MethodDelete, path, nil, &out)
	return out, err
}

func (c *Client) SetMessageLiked(ctx context.Context, threadID, messageID string, liked bool, idempotencyKey string) (Message, error) {
	var out Message
	path := "/inbox/threads/" + url.PathEscape(threadID) + "/messages/" + url.PathEscape(messageID) + "/like"
	err := c.doWithHeaders(ctx, http.MethodPost, path, idempotencyHeaders(idempotencyKey), map[string]bool{"liked": liked}, &out)
	return out, err
}

func (c *Client) Webhooks(ctx context.Context) ([]Webhook, error) {
	var out struct {
		Items []Webhook `json:"items"`
	}
	err := c.do(ctx, http.MethodGet, "/webhooks", nil, &out)
	return out.Items, err
}

// CreateWebhook sends the events of every profile to target. The secret is
// shown only in this answer.
func (c *Client) CreateWebhook(ctx context.Context, target string, events []string) (Webhook, string, error) {
	var out struct {
		Endpoint Webhook `json:"endpoint"`
		Secret   string  `json:"secret"`
	}
	err := c.do(ctx, http.MethodPost, "/webhooks", map[string]any{"url": target, "description": "Kuraka", "events": events}, &out)
	if err == nil && (out.Endpoint.ID == "" || out.Secret == "") {
		err = fmt.Errorf("rizamo: webhook create returned no id or secret")
	}
	return out.Endpoint, out.Secret, err
}

func (c *Client) DeleteWebhook(ctx context.Context, id string) error {
	return c.do(ctx, http.MethodDelete, "/webhooks/"+url.PathEscape(id), nil, nil)
}

func addQuery(q url.Values, k, v string) {
	if v != "" {
		q.Set(k, v)
	}
}

func withQuery(path string, q url.Values) string {
	if len(q) == 0 {
		return path
	}
	return path + "?" + q.Encode()
}

func idempotencyHeaders(key string) map[string]string {
	if key == "" {
		return nil
	}
	return map[string]string{"Idempotency-Key": key}
}

func parseRetryAfter(v string, now time.Time) time.Duration {
	v = strings.TrimSpace(v)
	if v == "" {
		return 0
	}
	if secs, err := strconv.Atoi(v); err == nil {
		if secs < 0 {
			return 0
		}
		return time.Duration(secs) * time.Second
	}
	if t, err := http.ParseTime(v); err == nil {
		d := t.Sub(now)
		if d < 0 {
			return 0
		}
		return d
	}
	return 0
}

func (c *Client) do(ctx context.Context, method, path string, in, out any) error {
	return c.doWithHeaders(ctx, method, path, nil, in, out)
}

func (c *Client) doWithHeaders(ctx context.Context, method, path string, headers map[string]string, in, out any) error {
	var body io.Reader
	if in != nil {
		data, err := json.Marshal(in)
		if err != nil {
			return err
		}
		body = bytes.NewReader(data)
	}
	req, err := http.NewRequestWithContext(ctx, method, c.base+path, body)
	if err != nil {
		return err
	}
	req.Header.Set("Authorization", "Bearer "+c.key)
	if in != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	resp, err := c.http.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	data, err := io.ReadAll(io.LimitReader(resp.Body, 8<<20))
	if err != nil {
		return err
	}
	if resp.StatusCode/100 != 2 {
		var e struct {
			Error struct {
				Code    string `json:"code"`
				Message string `json:"message"`
			} `json:"error"`
		}
		_ = json.Unmarshal(data, &e)
		ae := &APIError{Status: resp.StatusCode, Code: e.Error.Code, Message: e.Error.Message}
		if resp.StatusCode == http.StatusTooManyRequests {
			ae.RetryAfter = parseRetryAfter(resp.Header.Get("Retry-After"), time.Now())
		}
		return ae
	}
	if out == nil {
		return nil
	}
	if err := json.Unmarshal(data, out); err != nil {
		return fmt.Errorf("rizamo: decoding answer: %w", err)
	}
	return nil
}
