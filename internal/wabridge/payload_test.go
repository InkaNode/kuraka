package wabridge

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"strings"
	"testing"
	"time"
)

// libredeskVerify is Libredesk's whatsapp.VerifySignature.
func libredeskVerify(body []byte, header, secret string) bool {
	parts := strings.SplitN(header, "=", 2)
	if secret == "" || len(parts) != 2 || parts[0] != "sha256" {
		return false
	}
	mac := hmac.New(sha256.New, []byte(secret))
	mac.Write(body)
	return hmac.Equal([]byte(hex.EncodeToString(mac.Sum(nil))), []byte(parts[1]))
}

func TestSignature(t *testing.T) {
	body := []byte(`{"object":"whatsapp_business_account"}`)
	sig := signature("app-secret", body)
	if !strings.HasPrefix(sig, "sha256=") || !libredeskVerify(body, sig, "app-secret") {
		t.Fatalf("signature %q", sig)
	}
	if libredeskVerify(body, sig, "other") || libredeskVerify(append(body, ' '), sig, "app-secret") {
		t.Fatal("signature accepted for another secret or body")
	}
}

type webhook struct {
	Object string `json:"object"`
	Entry  []struct {
		ID      string `json:"id"`
		Changes []struct {
			Field string `json:"field"`
			Value struct {
				Product  string `json:"messaging_product"`
				Metadata struct {
					Display string `json:"display_phone_number"`
					PhoneID string `json:"phone_number_id"`
				} `json:"metadata"`
				Contacts []struct {
					Profile struct{ Name string } `json:"profile"`
					WAID    string                `json:"wa_id"`
				} `json:"contacts"`
				Messages []map[string]any `json:"messages"`
				Statuses []map[string]any `json:"statuses"`
			} `json:"value"`
		} `json:"changes"`
	} `json:"entry"`
}

func parseWebhook(t *testing.T, raw []byte) (webhook, map[string]any) {
	t.Helper()
	var w webhook
	if err := json.Unmarshal(raw, &w); err != nil {
		t.Fatal(err)
	}
	if w.Object != "whatsapp_business_account" || len(w.Entry) != 1 || w.Entry[0].ID != "WABA" || len(w.Entry[0].Changes) != 1 {
		t.Fatalf("envelope: %s", raw)
	}
	c := w.Entry[0].Changes[0]
	v := c.Value
	if c.Field != "messages" || v.Product != "whatsapp" || v.Metadata.PhoneID != "PHONE" || v.Metadata.Display != "573001112233" {
		t.Fatalf("value: %s", raw)
	}
	var msg map[string]any
	if len(v.Messages) == 1 {
		msg = v.Messages[0]
	}
	return w, msg
}

func TestMessagePayload(t *testing.T) {
	at := time.Unix(1700000000, 0)
	base := inbound{ID: "wamid.A", From: "573001234567", Name: "Ana", At: at}
	for name, tc := range map[string]struct {
		in    func(inbound) inbound
		check func(map[string]any) bool
	}{
		"text": {func(m inbound) inbound { m.Type, m.Text = "text", "hola"; return m },
			func(g map[string]any) bool { return g["text"].(map[string]any)["body"] == "hola" }},
		"reply": {func(m inbound) inbound { m.Type, m.Text, m.Reply = "text", "ok", "wamid.Q"; return m },
			func(g map[string]any) bool { return g["context"].(map[string]any)["id"] == "wamid.Q" }},
		"image": {func(m inbound) inbound {
			m.Type, m.Media = "image", &inboundMedia{ID: "m1", Mime: "image/jpeg", SHA256: "ab", Caption: "mira"}
			return m
		}, func(g map[string]any) bool {
			x := g["image"].(map[string]any)
			return x["id"] == "m1" && x["mime_type"] == "image/jpeg" && x["caption"] == "mira" && x["sha256"] == "ab"
		}},
		"audio": {func(m inbound) inbound {
			m.Type, m.Media = "audio", &inboundMedia{ID: "m2", Mime: "audio/ogg", Voice: true}
			return m
		}, func(g map[string]any) bool { return g["audio"].(map[string]any)["voice"] == true }},
		"document": {func(m inbound) inbound {
			m.Type, m.Media = "document", &inboundMedia{ID: "m3", Mime: "application/pdf", Filename: "a.pdf"}
			return m
		}, func(g map[string]any) bool { return g["document"].(map[string]any)["filename"] == "a.pdf" }},
		"video": {func(m inbound) inbound {
			m.Type, m.Media = "video", &inboundMedia{ID: "m4", Mime: "video/mp4"}
			return m
		}, func(g map[string]any) bool { return g["video"].(map[string]any)["id"] == "m4" }},
		"sticker": {func(m inbound) inbound {
			m.Type, m.Media = "sticker", &inboundMedia{ID: "m5", Mime: "image/webp"}
			return m
		}, func(g map[string]any) bool { return g["sticker"].(map[string]any)["id"] == "m5" }},
		"location": {func(m inbound) inbound {
			m.Type, m.Lat, m.Lng, m.Place, m.Address = "location", 4.711, -74.0721, "Plaza", "Calle 1"
			return m
		}, func(g map[string]any) bool {
			l := g["location"].(map[string]any)
			return l["latitude"] == 4.711 && l["longitude"] == -74.0721 && l["name"] == "Plaza" && l["address"] == "Calle 1"
		}},
	} {
		raw, err := messagePayload("WABA", "PHONE", "573001112233", tc.in(base))
		if err != nil {
			t.Fatal(name, err)
		}
		w, msg := parseWebhook(t, raw)
		v := w.Entry[0].Changes[0].Value
		if msg == nil || msg["from"] != base.From || msg["id"] != base.ID || msg["timestamp"] != "1700000000" || msg["type"] != name && name != "reply" ||
			!tc.check(msg) {
			t.Errorf("%s: %s", name, raw)
		}
		if len(v.Contacts) != 1 || v.Contacts[0].WAID != base.From || v.Contacts[0].Profile.Name != "Ana" || len(v.Statuses) != 0 {
			t.Errorf("%s contacts: %s", name, raw)
		}
		// The delivery Libredesk verifies is the exact body that is sent.
		if !libredeskVerify(raw, signature("secret", raw), "secret") {
			t.Errorf("%s signature", name)
		}
	}
}

func TestStatusPayload(t *testing.T) {
	raw, err := statusPayload("WABA", "PHONE", "573001112233", "wamid.S", "delivered", "573001234567", time.Unix(1700000005, 0))
	if err != nil {
		t.Fatal(err)
	}
	w, msg := parseWebhook(t, raw)
	st := w.Entry[0].Changes[0].Value.Statuses
	if msg != nil || len(st) != 1 || st[0]["id"] != "wamid.S" || st[0]["status"] != "delivered" ||
		st[0]["timestamp"] != "1700000005" || st[0]["recipient_id"] != "573001234567" {
		t.Fatalf("status: %s", raw)
	}
}

func TestMediaStoreBounds(t *testing.T) {
	now := time.Unix(1000, 0)
	m := newMediaStore()
	m.now, m.max, m.ttl = func() time.Time { return now }, 10, time.Minute
	a, _ := m.put(1, []byte("aaaaaa"), "x/y", "a")
	b, _ := m.put(1, []byte("bbbbbb"), "x/y", "b") // evicts a: 6+6 > 10
	if _, ok := m.get(a); ok {
		t.Fatal("oldest media kept past the total cap")
	}
	if _, ok := m.get(b); !ok {
		t.Fatal("newest media lost")
	}
	if _, err := m.put(1, make([]byte, 11), "x/y", "c"); err == nil {
		t.Fatal("media over the cap accepted")
	}
	now = now.Add(2 * time.Minute)
	if _, ok := m.get(b); ok || m.total != 0 || len(m.order) != 0 {
		t.Fatalf("expired media kept: total %d", m.total)
	}
}
