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
}

type ConnectLink struct {
	URL       string `json:"url"`
	ExpiresAt string `json:"expiresAt"`
}

type Message struct {
	ID            string `json:"id"`
	Delivery      string `json:"delivery"`
	DeliveryError string `json:"deliveryError"`
}

type Webhook struct {
	ID  string `json:"id"`
	URL string `json:"url"`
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

// Reply sends a text of up to 2000 characters in an inbox thread.
func (c *Client) Reply(ctx context.Context, threadID, text string) (Message, error) {
	var out Message
	err := c.do(ctx, http.MethodPost, "/inbox/threads/"+url.PathEscape(threadID)+"/messages", map[string]string{"text": text}, &out)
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

func (c *Client) do(ctx context.Context, method, path string, in, out any) error {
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
		return &APIError{Status: resp.StatusCode, Code: e.Error.Code, Message: e.Error.Message}
	}
	if out == nil {
		return nil
	}
	if err := json.Unmarshal(data, out); err != nil {
		return fmt.Errorf("rizamo: decoding answer: %w", err)
	}
	return nil
}
