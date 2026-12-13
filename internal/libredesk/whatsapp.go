package libredesk

import (
	"context"
	"errors"
	"net/http"
	"strconv"
)

// WhatsApp is a WhatsApp Cloud API inbox. The access token and app secret are
// write-only: GetWhatsApp leaves them empty, and UpdateWhatsApp keeps the
// stored ones when they are empty, as Libredesk does.
type WhatsApp struct {
	Name          string `json:"name"`
	PhoneNumberID string `json:"phone_number_id"`
	WABAID        string `json:"waba_id"`
	AccessToken   string `json:"access_token,omitempty"`
	AppSecret     string `json:"app_secret,omitempty"`
	// ConnectedByQR marks a number linked by QR code (Kuraka's bridge): Libredesk
	// then skips Meta's 24 hour reply window and the templates.
	ConnectedByQR bool `json:"connected_by_qr,omitempty"`
}

// configConnectedByQR is the inbox config key Libredesk reads for QR inboxes.
const configConnectedByQR = "connected_by_qr"

func applyWhatsApp(config map[string]any, w WhatsApp, verifyToken string) {
	config["phone_number_id"], config["waba_id"] = w.PhoneNumberID, w.WABAID
	config["access_token"], config["app_secret"] = w.AccessToken, w.AppSecret
	config["webhook_verify_token"] = verifyToken
	if w.ConnectedByQR {
		config[configConnectedByQR] = true
	}
}

// CreateWhatsApp creates an enabled WhatsApp inbox and returns its id.
// Libredesk checks the credentials with Meta first.
func (c *Client) CreateWhatsApp(ctx context.Context, w WhatsApp, verifyToken string) (int64, error) {
	config := map[string]any{}
	applyWhatsApp(config, w, verifyToken)
	body := map[string]any{"name": w.Name, "channel": "whatsapp", "enabled": true, "csat_enabled": false, "config": config}
	var out Inbox
	if err := c.do(ctx, http.MethodPost, "/api/v1/inboxes", body, &out); err != nil {
		return 0, err
	}
	if out.ID == 0 {
		return 0, errors.New("libredesk: whatsapp create returned no id")
	}
	return out.ID, nil
}

// GetWhatsApp returns a WhatsApp inbox without its secrets. A missing inbox
// yields ErrNotFound.
func (c *Client) GetWhatsApp(ctx context.Context, id int64) (WhatsApp, error) {
	inbox, config, err := c.channelInbox(ctx, id, "whatsapp")
	if err != nil {
		return WhatsApp{}, err
	}
	name, _ := inbox["name"].(string)
	phone, _ := config["phone_number_id"].(string)
	waba, _ := config["waba_id"].(string)
	qr, _ := config[configConnectedByQR].(bool)
	return WhatsApp{Name: name, PhoneNumberID: phone, WABAID: waba, ConnectedByQR: qr}, nil
}

// UpdateWhatsApp writes w into a WhatsApp inbox, keeping its other settings.
// A missing inbox yields ErrNotFound.
func (c *Client) UpdateWhatsApp(ctx context.Context, id int64, w WhatsApp, verifyToken string) error {
	inbox, config, err := c.channelInbox(ctx, id, "whatsapp")
	if err != nil {
		return err
	}
	inbox["name"] = w.Name
	applyWhatsApp(config, w, verifyToken)
	return c.do(ctx, http.MethodPut, "/api/v1/inboxes/"+strconv.FormatInt(id, 10), inbox, nil)
}

// MarkWhatsAppQR sets connected_by_qr on a WhatsApp inbox that lacks it, keeping
// the rest of its config. The secrets Libredesk masks on read come back masked
// and Libredesk restores the stored ones, as in UpdateWhatsApp. An inbox that
// already has the flag is not written. A missing inbox yields ErrNotFound.
func (c *Client) MarkWhatsAppQR(ctx context.Context, id int64) error {
	inbox, config, err := c.channelInbox(ctx, id, "whatsapp")
	if err != nil {
		return err
	}
	if on, _ := config[configConnectedByQR].(bool); on {
		return nil
	}
	config[configConnectedByQR] = true
	return c.do(ctx, http.MethodPut, "/api/v1/inboxes/"+strconv.FormatInt(id, 10), inbox, nil)
}
