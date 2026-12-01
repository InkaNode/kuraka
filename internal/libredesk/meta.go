package libredesk

import (
	"context"
	"errors"
	"net/http"
)

// MetaInbox is a Messenger or Instagram inbox, a channel of Kuraka's Libredesk
// patch. Channel is "messenger" or "instagram".
type MetaInbox struct {
	Name, Channel, PageID, AccessToken, AppSecret, VerifyToken string
}

// CreateMetaInbox creates an enabled Messenger or Instagram inbox and returns its id.
func (c *Client) CreateMetaInbox(ctx context.Context, in MetaInbox) (int64, error) {
	body := map[string]any{"name": in.Name, "channel": in.Channel, "enabled": true, "csat_enabled": false,
		"config": map[string]string{"page_id": in.PageID, "access_token": in.AccessToken, "app_secret": in.AppSecret,
			"webhook_verify_token": in.VerifyToken}}
	var out Inbox
	if err := c.do(ctx, http.MethodPost, "/api/v1/inboxes", body, &out); err != nil {
		return 0, err
	}
	if out.ID == 0 {
		return 0, errors.New("libredesk: " + in.Channel + " create returned no id")
	}
	return out.ID, nil
}
