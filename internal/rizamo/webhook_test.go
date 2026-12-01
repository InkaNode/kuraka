package rizamo

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"net/http"
	"strconv"
	"testing"
	"time"
)

func TestVerify(t *testing.T) {
	now := time.Unix(1_800_000_000, 0)
	secret := "whsec_" + base64.StdEncoding.EncodeToString([]byte("0123456789abcdef0123456789abcdef"))
	other := "whsec_" + base64.StdEncoding.EncodeToString([]byte("another-key-another-key-another!"))
	body := []byte(`{"id":"ev_1"}`)
	sign := func(secret string, at time.Time) string {
		key, _ := base64.StdEncoding.DecodeString(secret[len("whsec_"):])
		mac := hmac.New(sha256.New, key)
		mac.Write([]byte("ev_1." + strconv.FormatInt(at.Unix(), 10) + "." + string(body)))
		return "v1," + base64.StdEncoding.EncodeToString(mac.Sum(nil))
	}
	header := func(at time.Time, signature string) http.Header {
		h := http.Header{}
		h.Set("webhook-id", "ev_1")
		h.Set("webhook-timestamp", strconv.FormatInt(at.Unix(), 10))
		h.Set("webhook-signature", signature)
		return h
	}
	for _, tc := range []struct {
		name   string
		header http.Header
		body   []byte
		want   bool
	}{
		{"valid", header(now, sign(secret, now)), body, true},
		{"wrong secret", header(now, sign(other, now)), body, false},
		{"changed body", header(now, sign(secret, now)), []byte(`{"id":"ev_2"}`), false},
		{"just in time", header(now.Add(-5*time.Minute), sign(secret, now.Add(-5*time.Minute))), body, true},
		{"stale", header(now.Add(-301*time.Second), sign(secret, now.Add(-301*time.Second))), body, false},
		{"future", header(now.Add(301*time.Second), sign(secret, now.Add(301*time.Second))), body, false},
		{"second signature after a rotation", header(now, sign(other, now)+" "+sign(secret, now)), body, true},
		{"first of two", header(now, sign(secret, now)+" "+sign(other, now)), body, true},
		{"two wrong", header(now, sign(other, now)+" v1,AAAA"), body, false},
		{"other version", header(now, "v2,"+sign(secret, now)[3:]), body, false},
		{"unsigned", header(now, ""), body, false},
		{"no headers", http.Header{}, body, false},
	} {
		if got := Verify(secret, tc.header, tc.body, now); got != tc.want {
			t.Errorf("%s: got %v", tc.name, got)
		}
	}
	if Verify("", header(now, sign(secret, now)), body, now) {
		t.Error("empty secret accepted")
	}
}
