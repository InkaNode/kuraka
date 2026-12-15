package rizamo

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"net/http"
	"strconv"
	"strings"
	"time"
)

// tolerance is how far webhook-timestamp may be from now, either way.
const tolerance = 5 * time.Minute

// Event is a webhook body. Data holds the fields of message.received, which
// message.sent, review.received and review.updated share.
type Event struct {
	Type string `json:"type"`
	At   string `json:"at"`
	Data struct {
		ThreadID  string `json:"threadId"`
		MessageID string `json:"messageId"`
		Kind      string `json:"kind"`
		Network   string `json:"network"`
		AccountID string `json:"accountId"`
		Text      string `json:"text"`
		Author    struct {
			Name   string `json:"name"`
			Handle string `json:"handle"`
		} `json:"author"`
	} `json:"data"`
}

// Kind is the kind of thread the event is about: review events carry none.
func (e Event) Kind() string {
	if strings.HasPrefix(e.Type, "review.") {
		return "review"
	}
	return e.Data.Kind
}

// Verify checks a delivery signed as Standard Webhooks: webhook-signature holds
// space-separated "v1,<base64>" values (two for a day after a rotation), each an
// HMAC-SHA256 of "<webhook-id>.<webhook-timestamp>.<body>" keyed with the base64
// after whsec_.
func Verify(secret string, header http.Header, body []byte, now time.Time) bool {
	key, err := base64.StdEncoding.DecodeString(strings.TrimPrefix(secret, "whsec_"))
	if err != nil || len(key) == 0 {
		return false
	}
	id, stamp := header.Get("webhook-id"), header.Get("webhook-timestamp")
	seconds, err := strconv.ParseInt(stamp, 10, 64)
	if err != nil || id == "" || len(id) > 200 {
		return false
	}
	if age := now.Sub(time.Unix(seconds, 0)); age > tolerance || age < -tolerance {
		return false
	}
	mac := hmac.New(sha256.New, key)
	mac.Write([]byte(id + "." + stamp + "."))
	mac.Write(body)
	want := mac.Sum(nil)
	valid := false
	for _, part := range strings.Fields(header.Get("webhook-signature")) {
		encoded, ok := strings.CutPrefix(part, "v1,")
		if !ok {
			continue
		}
		if got, err := base64.StdEncoding.DecodeString(encoded); err == nil && hmac.Equal(got, want) {
			valid = true
		}
	}
	return valid
}
