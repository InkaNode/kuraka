package wabridge

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"strconv"
	"time"
)

// inbound is a message received on WhatsApp, ready to become a Cloud API
// webhook message.
type inbound struct {
	ID, From, Name string
	At             time.Time
	Type           string // text, image, audio, document, video, sticker, location
	Text           string
	Reply          string // id of the message this one answers
	Media          *inboundMedia
	Lat, Lng       float64
	Place, Address string
}

type inboundMedia struct {
	ID, Mime, SHA256, Caption, Filename string
	Voice                               bool
}

// signature is the X-Hub-Signature-256 header value Libredesk expects.
func signature(secret string, body []byte) string {
	mac := hmac.New(sha256.New, []byte(secret))
	mac.Write(body)
	return "sha256=" + hex.EncodeToString(mac.Sum(nil))
}

func webhookEnvelope(wabaID, phoneID, display string, value map[string]any) ([]byte, error) {
	value["messaging_product"] = "whatsapp"
	value["metadata"] = map[string]string{"display_phone_number": display, "phone_number_id": phoneID}
	return json.Marshal(map[string]any{
		"object": "whatsapp_business_account",
		"entry":  []any{map[string]any{"id": wabaID, "changes": []any{map[string]any{"field": "messages", "value": value}}}},
	})
}

func unix(t time.Time) string { return strconv.FormatInt(t.Unix(), 10) }

func messagePayload(wabaID, phoneID, display string, m inbound) ([]byte, error) {
	msg := map[string]any{"from": m.From, "id": m.ID, "timestamp": unix(m.At), "type": m.Type}
	switch m.Type {
	case "text":
		msg["text"] = map[string]string{"body": m.Text}
	case "location":
		loc := map[string]any{"latitude": m.Lat, "longitude": m.Lng}
		if m.Place != "" {
			loc["name"] = m.Place
		}
		if m.Address != "" {
			loc["address"] = m.Address
		}
		msg["location"] = loc
	default:
		media := map[string]any{"id": m.Media.ID, "mime_type": m.Media.Mime, "sha256": m.Media.SHA256}
		if m.Media.Caption != "" {
			media["caption"] = m.Media.Caption
		}
		if m.Media.Filename != "" {
			media["filename"] = m.Media.Filename
		}
		if m.Media.Voice {
			media["voice"] = true
		}
		msg[m.Type] = media
	}
	if m.Reply != "" {
		msg["context"] = map[string]string{"id": m.Reply}
	}
	contact := map[string]any{"profile": map[string]string{"name": m.Name}, "wa_id": m.From}
	return webhookEnvelope(wabaID, phoneID, display, map[string]any{"contacts": []any{contact}, "messages": []any{msg}})
}

// statusPayload reports sent, delivered or read for a message the bridge sent.
func statusPayload(wabaID, phoneID, display, msgID, status, recipient string, at time.Time) ([]byte, error) {
	st := map[string]string{"id": msgID, "status": status, "timestamp": unix(at), "recipient_id": recipient}
	return webhookEnvelope(wabaID, phoneID, display, map[string]any{"statuses": []any{st}})
}
