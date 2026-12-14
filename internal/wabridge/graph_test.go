package wabridge

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"net/textproto"
	"net/url"
	"path/filepath"
	"strings"
	"testing"

	"go.mau.fi/whatsmeow"
	"go.mau.fi/whatsmeow/store"
	"go.mau.fi/whatsmeow/types"

	kstore "github.com/InkaNode/kuraka/internal/store"
)

func testBridge(t *testing.T, upstream string) *Bridge {
	t.Helper()
	u, err := url.Parse(upstream)
	if err != nil {
		t.Fatal(err)
	}
	b := &Bridge{sessions: map[int64]*session{}, media: newMediaStore(), upstream: newUpstream(u)}
	for _, s := range []*session{
		{id: 1, token: "token-one", ch: kstore.WAChannel{ID: 1, Name: "One", PhoneNumberID: "111", WABAID: "112"}},
		{id: 2, token: "token-two", ch: kstore.WAChannel{ID: 2, Name: "Two", PhoneNumberID: "211", WABAID: "212"}},
	} {
		b.sessions[s.id] = s
	}
	return b
}

func TestParseRoute(t *testing.T) {
	for path, want := range map[string]route{
		"/v26.0/111":               {version: "v26.0", id: "111"},
		"/v26.0/111/messages":      {version: "v26.0", id: "111", sub: "messages"},
		"/v21.0/112/phone_numbers": {version: "v21.0", id: "112", sub: "phone_numbers"},
		"/dl/abc123":               {id: "abc123", download: true},
	} {
		if got, ok := parseRoute(path); !ok || got != want {
			t.Errorf("%s: got %+v %v, want %+v", path, got, ok, want)
		}
	}
	for _, path := range []string{"", "/", "/111", "/26.0/111", "/v26/111", "/v26.0/", "/v26.0/111/a/b", "/dl", "/dl/a/b",
		"/v26.0/../etc", "/v26.0/11 1", "/dl/a%2Fb"} {
		if got, ok := parseRoute(path); ok {
			t.Errorf("%q parsed as %+v", path, got)
		}
	}
}

func TestClassify(t *testing.T) {
	b := testBridge(t, "https://graph.test")
	id, err := b.media.put(2, []byte("x"), "text/plain", "x.txt")
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		id    string
		want  targetKind
		owner int64
	}{
		{"111", toPhone, 1}, {"112", toWABA, 1}, {"211", toPhone, 2}, {"212", toWABA, 2},
		{id, toMedia, 2},
		{"999", toMeta, 0}, {"1111", toMeta, 0}, {"", toMeta, 0},
	} {
		kind, s, _ := b.classify(tc.id)
		if kind != tc.want || (s != nil && s.id != tc.owner) || (s == nil && tc.owner != 0) {
			t.Errorf("%q: kind %v channel %v, want %v %d", tc.id, kind, s, tc.want, tc.owner)
		}
	}
	// Media of a channel that no longer exists is not served or claimed.
	delete(b.sessions, 2)
	if kind, _, _ := b.classify(id); kind != toMeta {
		t.Errorf("orphan media kind %v", kind)
	}
}

func TestAuthorized(t *testing.T) {
	for _, tc := range []struct {
		header, token string
		want          bool
	}{
		{"Bearer secret", "secret", true},
		{"bearer secret", "secret", true},
		{"Bearer  secret ", "secret", true},
		{"Bearer secre", "secret", false},
		{"Bearer secrets", "secret", false},
		{"Bearer ", "secret", false},
		{"Basic secret", "secret", false},
		{"secret", "secret", false},
		{"", "secret", false},
		{"Bearer ", "", false},
		{"Bearer x", "", false},
	} {
		if got := authorized(tc.header, tc.token); got != tc.want {
			t.Errorf("authorized(%q, %q) = %v", tc.header, tc.token, got)
		}
	}
}

func call(h http.Handler, method, target, token, body string, header ...string) *httptest.ResponseRecorder {
	r := httptest.NewRequest(method, target, strings.NewReader(body))
	if token != "" {
		r.Header.Set("Authorization", "Bearer "+token)
	}
	for i := 0; i+1 < len(header); i += 2 {
		r.Header.Set(header[i], header[i+1])
	}
	w := httptest.NewRecorder()
	h.ServeHTTP(w, r)
	return w
}

func TestGraphTokenAuth(t *testing.T) {
	b := testBridge(t, "https://graph.test")
	for _, target := range []string{"/wa/v26.0/111", "/wa/v26.0/112/phone_numbers", "/wa/v26.0/112/subscribed_apps"} {
		method := http.MethodGet
		if strings.HasSuffix(target, "subscribed_apps") {
			method = http.MethodPost
		}
		for name, token := range map[string]string{"none": "", "wrong": "nope", "other channel": "token-two"} {
			w := call(b, method, target, token, "")
			var e struct{ Error struct{ Code int } }
			if w.Code != 401 || json.Unmarshal(w.Body.Bytes(), &e) != nil || e.Error.Code != 190 {
				t.Errorf("%s %s: %d %s", name, target, w.Code, w.Body)
			}
		}
		if w := call(b, method, target, "token-one", ""); w.Code != 200 {
			t.Errorf("%s: %d %s", target, w.Code, w.Body)
		}
	}
	// Requests that came through the public proxy are refused, token or not.
	for _, h := range []string{"X-Forwarded-For", "X-Forwarded-Host", "Forwarded"} {
		if w := call(b, "GET", "/wa/v26.0/111", "token-one", "", h, "203.0.113.9"); w.Code != 404 {
			t.Errorf("%s: %d", h, w.Code)
		}
	}
}

func TestGraphShapes(t *testing.T) {
	b := testBridge(t, "https://graph.test")
	var phone struct {
		ID           string `json:"id"`
		VerifiedName string `json:"verified_name"`
	}
	if err := json.Unmarshal(call(b, "GET", "/wa/v26.0/111", "token-one", "").Body.Bytes(), &phone); err != nil || phone.ID != "111" || phone.VerifiedName != "One" {
		t.Errorf("phone: %+v %v", phone, err)
	}
	// What Libredesk's credential check reads: the list holds the phone id and has no next page.
	var list struct {
		Data   []struct{ ID string }
		Paging struct{ Next string }
	}
	if err := json.Unmarshal(call(b, "GET", "/wa/v26.0/112/phone_numbers?limit=100", "token-one", "").Body.Bytes(), &list); err != nil ||
		len(list.Data) != 1 || list.Data[0].ID != "111" || list.Paging.Next != "" {
		t.Errorf("phone_numbers: %+v %v", list, err)
	}
	var ok struct{ Success bool }
	if err := json.Unmarshal(call(b, "POST", "/wa/v26.0/112/subscribed_apps", "token-one", `{"override_callback_uri":"x"}`).Body.Bytes(), &ok); err != nil || !ok.Success {
		t.Errorf("subscribed_apps: %+v %v", ok, err)
	}
	// Templates are not part of QR numbers and cannot be created.
	if w := call(b, "POST", "/wa/v26.0/112/message_templates", "token-one", "{}"); w.Code != 400 {
		t.Errorf("template create: %d", w.Code)
	}
	if w := call(b, "GET", "/wa/v26.0/111/messages", "token-one", ""); w.Code != 400 {
		t.Errorf("GET messages: %d", w.Code)
	}
	if w := call(b, "GET", "/wa/not-a-route", "token-one", ""); w.Code != 404 {
		t.Errorf("unknown path: %d", w.Code)
	}
}

func TestGraphProxiesOfficialNumbers(t *testing.T) {
	var got struct {
		method, path, query, auth, body, host string
	}
	meta := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, _ := io.ReadAll(r.Body)
		got.method, got.path, got.query, got.auth, got.body = r.Method, r.URL.Path, r.URL.RawQuery, r.Header.Get("Authorization"), string(raw)
		w.Header().Set("X-From", "meta")
		w.WriteHeader(201)
		_, _ = w.Write([]byte(`{"messages":[{"id":"wamid.1"}]}`))
	}))
	defer meta.Close()
	b := testBridge(t, meta.URL)

	// Not a QR number, whatever the token: passed on unchanged.
	w := call(b, "POST", "/wa/v26.0/555000111/messages?access_token=q&x=1", "EAAofficial", `{"to":"57300"}`)
	if w.Code != 201 || w.Header().Get("X-From") != "meta" || !strings.Contains(w.Body.String(), "wamid.1") {
		t.Fatalf("response: %d %v %s", w.Code, w.Header(), w.Body)
	}
	if got.method != "POST" || got.path != "/v26.0/555000111/messages" || got.query != "access_token=q&x=1" ||
		got.auth != "Bearer EAAofficial" || got.body != `{"to":"57300"}` {
		t.Fatalf("meta got %+v", got)
	}
	// Media ids Meta issued are not ours either.
	call(b, "GET", "/wa/v26.0/9988776655", "EAAofficial", "")
	if got.path != "/v26.0/9988776655" {
		t.Fatalf("media info went to %q", got.path)
	}
	// A QR number is never passed on, even with a bad token.
	got.path = ""
	if w := call(b, "GET", "/wa/v26.0/111", "EAAofficial", ""); w.Code != 401 || got.path != "" {
		t.Fatalf("QR number: %d, meta saw %q", w.Code, got.path)
	}
}

func TestMediaRoundTrip(t *testing.T) {
	b := testBridge(t, "https://graph.test")
	var buf bytes.Buffer
	mw := multipart.NewWriter(&buf)
	_ = mw.WriteField("messaging_product", "whatsapp")
	_ = mw.WriteField("type", "image/png")
	hdr := textproto.MIMEHeader{}
	hdr.Set("Content-Disposition", `form-data; name="file"; filename="a.png"`)
	hdr.Set("Content-Type", "image/png")
	part, _ := mw.CreatePart(hdr)
	_, _ = part.Write([]byte("PNGDATA"))
	_ = mw.Close()

	r := httptest.NewRequest("POST", "/wa/v26.0/111/media", &buf)
	r.Header.Set("Authorization", "Bearer token-one")
	r.Header.Set("Content-Type", mw.FormDataContentType())
	w := httptest.NewRecorder()
	b.ServeHTTP(w, r)
	var up struct{ ID string }
	if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &up) != nil || up.ID == "" {
		t.Fatalf("upload: %d %s", w.Code, w.Body)
	}

	w = call(b, "GET", "http://kuraka:8080/wa/v26.0/"+up.ID, "token-one", "")
	var raw map[string]any
	if err := json.Unmarshal(w.Body.Bytes(), &raw); err != nil || w.Code != 200 {
		t.Fatalf("info: %d %s", w.Code, w.Body)
	}
	// Libredesk only sends its token to the API host, so the address keeps the host it used.
	if raw["url"] != "http://kuraka:8080/wa/dl/"+up.ID || raw["mime_type"] != "image/png" || raw["file_size"] != float64(7) {
		t.Fatalf("info: %v", raw)
	}
	dl := "/wa/dl/" + up.ID
	if w := call(b, "GET", dl, "", ""); w.Code != 401 {
		t.Fatalf("download without token: %d", w.Code)
	}
	if w := call(b, "GET", dl, "token-two", ""); w.Code != 401 {
		t.Fatalf("download with another channel's token: %d", w.Code)
	}
	if w := call(b, "GET", "/wa/v26.0/"+up.ID, "token-two", ""); w.Code != 401 {
		t.Fatalf("info with another channel's token: %d", w.Code)
	}
	w = call(b, "GET", dl, "token-one", "")
	if w.Code != 200 || w.Body.String() != "PNGDATA" || w.Header().Get("Content-Type") != "image/png" {
		t.Fatalf("download: %d %q %v", w.Code, w.Body, w.Header())
	}
	if w := call(b, "DELETE", "/wa/v26.0/"+up.ID, "token-one", ""); w.Code != 200 {
		t.Fatalf("delete: %d", w.Code)
	}
	if w := call(b, "GET", dl, "token-one", ""); w.Code != 404 {
		t.Fatalf("download after delete: %d", w.Code)
	}
}

type recipientStore struct {
	store.LIDStore
	store.ContactStore
}

func (recipientStore) GetPNForLID(_ context.Context, lid types.JID) (types.JID, error) {
	if lid.String() == "777@lid" {
		return types.NewJID("593991234568", types.DefaultUserServer), nil
	}
	return types.EmptyJID, nil
}

func (recipientStore) GetContact(_ context.Context, jid types.JID) (types.ContactInfo, error) {
	return types.ContactInfo{Found: jid.String() == "666@lid"}, nil
}

func TestRecipientAfterRestart(t *testing.T) {
	ctx := t.Context()
	st, err := kstore.Open(filepath.Join(t.TempDir(), "kuraka.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	tenant, err := st.CreateTenant(ctx, "Tenant")
	if err != nil {
		t.Fatal(err)
	}
	domain, err := st.CreateDomain(ctx, tenant.ID, "example.com", "sid")
	if err != nil {
		t.Fatal(err)
	}
	desk, err := st.CreateHelpdesk(ctx, kstore.Helpdesk{TenantID: tenant.ID, Kind: "libredesk", Name: "Desk", URL: "https://desk.example.com"})
	if err != nil {
		t.Fatal(err)
	}
	channel, err := st.CreateWAChannel(ctx, kstore.WAChannel{DomainID: domain.ID, HelpdeskID: desk.ID, PhoneNumberID: "1", WABAID: "2"})
	if err != nil {
		t.Fatal(err)
	}
	b := &Bridge{st: st, log: slog.Default()}
	cli := &whatsmeow.Client{Store: &store.Device{LIDs: recipientStore{}, Contacts: recipientStore{}}}
	s := &session{id: channel.ID, lids: map[string]bool{}}
	if got := b.waID(ctx, s, cli, types.NewJID("555", types.HiddenUserServer), types.EmptyJID); got != "555" {
		t.Fatalf("inbound wa_id = %q, want 555", got)
	}

	s = &session{id: channel.ID, lids: map[string]bool{}}
	for _, tc := range []struct{ to, want string }{
		{"555", "555@lid"},
		{"666", "666@lid"},
		{"777", "593991234568@s.whatsapp.net"},
		{"593991234567", "593991234567@s.whatsapp.net"},
	} {
		got, err := b.recipient(ctx, s, cli, tc.to)
		if err != nil || got.String() != tc.want {
			t.Errorf("recipient(%q) = %s, %v, want %s", tc.to, got, err, tc.want)
		}
	}
	if found, err := st.HasWALID(ctx, channel.ID, "666"); err != nil || !found {
		t.Errorf("recovered LID saved = %v, %v", found, err)
	}
}

// A text to an unknown number is not rejected as bad input. The numbers here are offline, so it reaches the connection check.
func TestGraphTextToNewNumber(t *testing.T) {
	b := testBridge(t, "https://graph.test")
	body := `{"messaging_product":"whatsapp","to":"593991234567","type":"text","text":{"body":"Hola"}}`
	if w := call(b, "POST", "/wa/v26.0/111/messages", "token-one", body); w.Code != 503 {
		t.Errorf("text to new number: %d %s", w.Code, w.Body.String())
	}
}
