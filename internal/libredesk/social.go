package libredesk

import (
	"context"
	"errors"
	"net/http"
)

// SocialInbox is a comments, reviews or messages inbox of one Rizamo account, a
// "social" channel of Kuraka's Libredesk patch.
type SocialInbox struct {
	Name, ProvisionID, AccountID, Network, Kind, AccountName, AccountHandle, RelayToken, WebhookSecret string
}

// CreateSocialInbox creates an enabled social inbox and returns its id. Libredesk
// answers a repeated ProvisionID with the inbox it already made, unchanged.
func (c *Client) CreateSocialInbox(ctx context.Context, in SocialInbox) (int64, error) {
	body := map[string]any{"name": in.Name, "channel": "social", "enabled": true, "csat_enabled": false,
		"config": map[string]string{"provider": "rizamo", "provision_id": in.ProvisionID, "account_id": in.AccountID,
			"network": in.Network, "kind": in.Kind, "account_name": in.AccountName, "account_handle": in.AccountHandle,
			"relay_token": in.RelayToken, "webhook_secret": in.WebhookSecret}}
	var out Inbox
	if err := c.do(ctx, http.MethodPost, "/api/v1/inboxes", body, &out); err != nil {
		return 0, err
	}
	if out.ID == 0 {
		return 0, errors.New("libredesk: social create returned no id")
	}
	return out.ID, nil
}
