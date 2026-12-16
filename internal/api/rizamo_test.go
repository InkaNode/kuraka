package api

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/InkaNode/kuraka/internal/libredesk"
	"github.com/InkaNode/kuraka/internal/rizamo"
	"github.com/InkaNode/kuraka/internal/store"
)

// metaInboxes records what each fake helpdesk was asked to create.
var metaInboxes sync.Map // *fakeHelpdesk -> []libredesk.MetaInbox

func (f *fakeHelpdesk) CreateMetaInbox(_ context.Context, in libredesk.MetaInbox) (int64, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	old, _ := metaInboxes.Load(f)
	list, _ := old.([]libredesk.MetaInbox)
	metaInboxes.Store(f, append(list, in))
	return int64(300 + len(list)), nil
}

type fakeRizamo struct {
	mu         sync.Mutex
	accounts   []rizamo.Account
	profiles   []rizamo.Profile
	webhooks   []rizamo.Webhook
	events     []string
	replies    []string // "thread: text"
	redirect   string
	network    string
	connection string
	threads    map[string]rizamo.ThreadDetail
	posts      map[string]rizamo.NetworkPost
	activity   []rizamo.ActivityEvent // newest first
	reads      []string               // "type since until"
	moderated  []string               // "METHOD path key"
}

const rizamoSecret = "whsec_c2VjcmV0LXNlY3JldC1zZWNyZXQtc2VjcmV0IQ=="

func (f *fakeRizamo) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	defer f.mu.Unlock()
	fail := func(status int, message string) {
		writeJSON(w, status, map[string]any{"error": map[string]string{"code": "x", "message": message}})
	}
	if r.Header.Get("Authorization") != "Bearer rz_live_good" {
		fail(401, "Bad key")
		return
	}
	var in map[string]any
	_ = json.NewDecoder(r.Body).Decode(&in)
	path := strings.TrimPrefix(r.URL.Path, "/v1")
	switch {
	case r.Method == "GET" && path == "/profiles":
		writeJSON(w, 200, map[string]any{"items": f.profiles})
	case r.Method == "POST" && path == "/profiles":
		p := rizamo.Profile{ID: fmt.Sprintf("prof_%d", len(f.profiles)), Name: in["name"].(string)}
		f.profiles = append(f.profiles, p)
		writeJSON(w, 201, p)
	case r.Method == "GET" && path == "/accounts":
		items := []rizamo.Account{}
		for _, a := range f.accounts {
			if id := r.URL.Query().Get("profileId"); id == "" || id == a.ProfileID {
				items = append(items, a)
			}
		}
		writeJSON(w, 200, map[string]any{"items": items, "nextCursor": nil})
	case r.Method == "GET" && strings.HasPrefix(path, "/accounts/"):
		for _, a := range f.accounts {
			if a.ID == strings.TrimPrefix(path, "/accounts/") {
				writeJSON(w, 200, a)
				return
			}
		}
		fail(404, "No account")
	case r.Method == "GET" && strings.HasPrefix(path, "/connect/"):
		f.network, f.redirect, f.connection = strings.TrimPrefix(path, "/connect/"), r.URL.Query().Get("redirectUrl"), r.URL.Query().Get("connectionId")
		writeJSON(w, 200, map[string]string{"url": "https://app.rizamo.test/link/" + r.URL.Query().Get("profileId"), "expiresAt": "2026-12-01T00:00:00Z"})
	case r.Method == "GET" && path == "/webhooks":
		writeJSON(w, 200, map[string]any{"items": f.webhooks})
	case r.Method == "POST" && path == "/webhooks":
		hook := rizamo.Webhook{ID: fmt.Sprintf("wh_%d", len(f.events)), URL: in["url"].(string)}
		for _, e := range in["events"].([]any) {
			f.events, hook.Events = append(f.events, e.(string)), append(hook.Events, e.(string))
		}
		f.webhooks = append(f.webhooks, hook)
		writeJSON(w, 201, map[string]any{"endpoint": hook, "secret": rizamoSecret})
	case r.Method == "DELETE" && strings.HasPrefix(path, "/webhooks/"):
		f.webhooks = slices.DeleteFunc(f.webhooks, func(h rizamo.Webhook) bool { return h.ID == strings.TrimPrefix(path, "/webhooks/") })
		writeJSON(w, 200, map[string]string{})
	case r.Method == "GET" && strings.HasPrefix(path, "/inbox/threads/"):
		detail, ok := f.threads[strings.TrimPrefix(path, "/inbox/threads/")]
		if !ok {
			fail(404, "No thread")
			return
		}
		writeJSON(w, 200, detail)
	case r.Method == "GET" && path == "/events":
		q := r.URL.Query()
		f.reads = append(f.reads, q.Get("type")+" "+q.Get("since")+" "+q.Get("until"))
		var items []rizamo.ActivityEvent
		for _, e := range f.activity {
			if e.Type == q.Get("type") && e.At >= q.Get("since") && e.At < q.Get("until") {
				items = append(items, e)
			}
		}
		start, _ := strconv.Atoi(q.Get("cursor"))
		limit, _ := strconv.Atoi(q.Get("limit"))
		end, next := min(start+limit, len(items)), any(nil)
		if end < len(items) {
			next = strconv.Itoa(end)
		}
		writeJSON(w, 200, map[string]any{"items": items[start:end], "nextCursor": next})
	case r.Method == "GET" && strings.HasPrefix(path, "/network-posts/"):
		post, ok := f.posts[strings.TrimPrefix(path, "/network-posts/")]
		if !ok {
			fail(404, "No post")
			return
		}
		writeJSON(w, 200, post)
	case strings.HasPrefix(path, "/inbox/threads/") && strings.Contains(path, "/messages/"):
		f.moderated = append(f.moderated, r.Method+" "+path+" "+r.Header.Get("Idempotency-Key"))
		id := strings.Split(path, "/")[5]
		switch {
		case id == "msg_foreign":
			fail(404, "No message")
		case r.Method == "DELETE":
			writeJSON(w, 200, map[string]any{"id": id, "threadDeleted": id == "msg_root"})
		default:
			writeJSON(w, 200, map[string]any{"id": id, "direction": "in", "hidden": in["hidden"] == true, "liked": in["liked"]})
		}
	case r.Method == "POST" && strings.HasPrefix(path, "/inbox/threads/") && strings.HasSuffix(path, "/private-reply"):
		f.moderated = append(f.moderated, r.Method+" "+path+" "+r.Header.Get("Idempotency-Key"))
		if in["text"] == "refuse" {
			fail(409, "Refused")
			return
		}
		writeJSON(w, 201, map[string]any{"id": "msg_dm", "threadId": "thr_dm", "at": "2026-12-16T10:00:00Z"})
	case r.Method == "POST" && strings.HasPrefix(path, "/inbox/threads/"):
		f.moderated = append(f.moderated, r.Method+" "+path+" "+r.Header.Get("Idempotency-Key"))
		text := in["text"].(string)
		if text == "late" {
			fail(409, "The reply window has closed")
			return
		}
		f.replies = append(f.replies, strings.Split(path, "/")[3]+": "+text)
		writeJSON(w, 201, map[string]any{"id": "msg_out", "delivery": "sent"})
	default:
		fail(404, "No route")
	}
}

func signedHook(t *testing.T, url, id string, body []byte, at time.Time, secret string) int {
	t.Helper()
	key, _ := base64.StdEncoding.DecodeString(strings.TrimPrefix(secret, "whsec_"))
	stamp := strconv.FormatInt(at.Unix(), 10)
	mac := hmac.New(sha256.New, key)
	mac.Write([]byte(id + "." + stamp + "." + string(body)))
	req, _ := http.NewRequest("POST", url+"/hooks/rizamo", bytes.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("webhook-id", id)
	req.Header.Set("webhook-timestamp", stamp)
	req.Header.Set("webhook-signature", "v1,"+base64.StdEncoding.EncodeToString(mac.Sum(nil)))
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	return resp.StatusCode
}

func TestRizamoSocial(t *testing.T) {
	h, _, hd := integrations(t)
	now := time.Now()
	h.s.now = func() time.Time { return now }
	rz := &fakeRizamo{profiles: []rizamo.Profile{{ID: "prof_default", Name: "Default"}},
		webhooks: []rizamo.Webhook{{ID: "wh_stale", URL: "http://kuraka.test/hooks/rizamo"}, {ID: "wh_foreign", URL: "https://elsewhere.test/hook"}},
		accounts: []rizamo.Account{{ID: "acc_default", ProfileID: "prof_default", Network: "instagram", Handle: "@main", Name: "Main", Status: "connected", Capabilities: []string{"messages"}},
			{ID: "acc_video", ProfileID: "prof_default", Network: "tiktok", Handle: "@video", Status: "connected"}}}
	rzServer := httptest.NewServer(rz)
	t.Cleanup(rzServer.Close)
	h.s.rizamoURL = rzServer.URL + "/v1"

	var deskCalls []*http.Request
	var deskBodies [][]byte
	deskStatus := 500
	desk := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		deskCalls, deskBodies = append(deskCalls, r), append(deskBodies, body)
		w.WriteHeader(deskStatus)
	}))
	t.Cleanup(desk.Close)

	a, b := h.tenant("A"), h.tenant("B")
	da, db := h.domain(a, "a.test"), h.domain(b, "b.test")
	ca, cb := h.admin(a, "a@admin.test"), h.admin(b, "b@admin.test")
	ha := int64(object(t, ca.do("POST", "/helpdesks", map[string]any{"tenant_id": a, "name": "Support", "url": desk.URL, "api_key": "k", "api_secret": "s"}, 201))["id"].(float64))
	hb := helpdesk(t, cb, b)
	base, baseB := fmt.Sprintf("/domains/%d/social", da), fmt.Sprintf("/domains/%d/social", db)

	// Only a superadmin manages the integration.
	for _, call := range [][2]string{{"GET", "/rizamo"}, {"PUT", "/rizamo"}, {"DELETE", "/rizamo"}, {"POST", "/rizamo/test"}, {"POST", "/rizamo/webhook"}} {
		ca.do(call[0], call[1], nil, 403)
		h.newClient().do(call[0], call[1], nil, 401)
	}
	assertCode(t, ca.do("GET", base+"/accounts", nil, 409), "rizamo_not_configured")
	h.root.do("PUT", "/rizamo", map[string]string{"api_key": "rz_live_bad"}, 422)
	saved := h.root.do("PUT", "/rizamo", map[string]string{"api_key": " rz_live_good "}, 200)
	if s := string(saved); strings.Contains(s, "rz_live") || strings.Contains(s, "whsec") || !strings.Contains(s, `"registered":true`) {
		t.Fatalf("saved: %s", s)
	}
	for _, key := range []string{rizamoKeySetting, rizamoSecretSetting} {
		if v, _ := h.st.GetSetting(context.Background(), key); v == "" || strings.Contains(v, "rz_live") || strings.Contains(v, "whsec") {
			t.Fatalf("%s not sealed: %q", key, v)
		}
	}
	h.root.do("POST", "/rizamo/test", nil, 200)
	h.root.do("POST", "/rizamo/webhook", nil, 200)
	if len(rz.webhooks) != 2 || rz.webhooks[0].ID != "wh_foreign" || rz.webhooks[1].URL != "http://kuraka.test/hooks/rizamo" || rz.events[0] != "message.received" {
		t.Fatalf("webhooks: %v %v", rz.webhooks, rz.events)
	}

	// Another tenant's domain is not found, and anonymous calls are refused.
	link := map[string]any{"account_id": "acc_default", "helpdesk_id": ha, "name": "Instagram"}
	for _, call := range []struct {
		method, path string
		body         any
	}{{"GET", base, nil}, {"GET", base + "/accounts", nil}, {"POST", base + "/connect", map[string]string{"network": "instagram"}}, {"POST", base, link}, {"DELETE", base + "/1", nil}} {
		cb.do(call.method, call.path, call.body, 404)
		h.newClient().do(call.method, call.path, call.body, 401)
	}

	// Without a profile a tenant admin sees nothing, never everyone's accounts.
	if list := array(t, ca.do("GET", base+"/accounts", nil, 200)); len(list) != 0 {
		t.Fatalf("no profile: %v", list)
	}
	ca.do("POST", base+"/connect", map[string]string{"network": "x"}, 422)
	h.root.do("PUT", fmt.Sprintf("/rizamo/tenants/%d", a), map[string]bool{"connect": true}, 200)
	got := object(t, ca.do("POST", base+"/connect", map[string]string{"network": "instagram"}, 200))
	ca.do("POST", base+"/connect", map[string]string{"network": "facebook"}, 200)
	if got["url"] != "https://app.rizamo.test/link/prof_1" || len(rz.profiles) != 2 || !strings.HasPrefix(rz.profiles[1].Name, "A (") ||
		rz.network != "facebook" || rz.redirect != fmt.Sprintf("http://kuraka.test/#/domains/%d?social=return", da) {
		t.Fatalf("connect: %v %v %q %q", got, rz.profiles, rz.network, rz.redirect)
	}
	rz.accounts = append(rz.accounts,
		rizamo.Account{ID: "acc_a", ProfileID: "prof_1", Network: "facebook", Handle: "@pagina", Name: "Página A", Status: "connected", Capabilities: []string{"messages"}},
		rizamo.Account{ID: "acc_quiet", ProfileID: "prof_1", Network: "instagram", Status: "connected"})
	if list := array(t, ca.do("GET", base+"/accounts", nil, 200)); len(list) != 2 || list[0]["id"] != "acc_a" || list[0]["profile_id"] != nil || list[1]["can_message"] != false {
		t.Fatalf("own accounts: %v", list)
	}
	if list := array(t, h.root.do("GET", base+"/accounts", nil, 200)); len(list) != 3 || list[0]["profile_name"] != "Default" {
		t.Fatalf("all accounts: %v", list)
	}
	ca.do("POST", base, link, 404) // the Default profile is not the tenant's
	cb.do("POST", baseB, map[string]any{"account_id": "acc_a", "helpdesk_id": hb, "name": "x"}, 404)
	ca.do("POST", base, map[string]any{"account_id": "acc_a", "helpdesk_id": hb, "name": "x"}, 404)
	ca.do("POST", base, map[string]any{"account_id": "../profiles", "helpdesk_id": ha, "name": "x"}, 422)
	assertCode(t, ca.do("POST", base, map[string]any{"account_id": "acc_quiet", "helpdesk_id": ha, "name": "x"}, 422), "rizamo_no_messages")
	created := object(t, ca.do("POST", base, map[string]any{"account_id": "acc_a", "helpdesk_id": ha, "name": " Messenger "}, 201))
	h.root.do("POST", base, link, 201)
	h.root.do("POST", base, link, 409)
	inboxes, _ := metaInboxes.Load(hd)
	inbox := inboxes.([]libredesk.MetaInbox)[0]
	if inbox.Channel != "messenger" || inbox.Name != "Messenger" || inbox.PageID == "" || len(inbox.AccessToken) < 40 || created["inbox_id"] != 300.0 {
		t.Fatalf("inbox: %+v %v", inbox, created)
	}
	list := array(t, ca.do("GET", base, nil, 200))
	if len(list) != 2 || list[0]["username"] != "@pagina" || list[0]["status"] != "connected" || list[0]["network"] != "facebook" {
		t.Fatalf("list: %v", list)
	}
	if s := fmt.Sprint(list, created); strings.Contains(s, inbox.AccessToken) || strings.Contains(s, inbox.AppSecret) {
		t.Fatal("inbox credentials echoed")
	}

	// Webhook in: refused unsigned, stored once, retried until Libredesk takes it.
	event := []byte(`{"id":"ev_1","type":"message.received","at":"2026-11-03T10:15:02.118Z","data":{"threadId":"thr_9","messageId":"msg_9","kind":"dm","network":"facebook","accountId":"acc_a","author":{"name":"Joana Mendes","handle":""},"text":"Hola"}}`)
	if code := signedHook(t, h.http.URL, "ev_1", event, now, "whsec_d3Jvbmc="); code != 401 {
		t.Fatalf("wrong secret: %d", code)
	}
	if code := signedHook(t, h.http.URL, "ev_1", event, now.Add(-time.Hour), rizamoSecret); code != 401 {
		t.Fatalf("stale: %d", code)
	}
	if code := signedHook(t, h.http.URL, "ev_big", bytes.Repeat([]byte("a"), maxHookBody+1), now, rizamoSecret); code != 413 {
		t.Fatalf("big: %d", code)
	}
	for _, other := range []string{
		strings.Replace(string(event), "message.received", "message.sent", 1),
		strings.Replace(string(event), `"kind":"dm"`, `"kind":"comment"`, 1),
		strings.Replace(string(event), "acc_a", "acc_unlinked", 1),
	} {
		if code := signedHook(t, h.http.URL, fmt.Sprintf("ev_other_%d", len(other)), []byte(other), now, rizamoSecret); code != 204 {
			t.Fatalf("ignored event: %d", code)
		}
	}
	for range 2 {
		if code := signedHook(t, h.http.URL, "ev_1", event, now, rizamoSecret); code != 204 {
			t.Fatalf("hook: %d", code)
		}
	}
	h.s.deliverRizamo(context.Background())
	h.s.deliverRizamo(context.Background()) // not due again yet
	deskStatus, now = 200, now.Add(time.Minute)
	h.s.deliverRizamo(context.Background())
	now = now.Add(time.Hour)
	if code := signedHook(t, h.http.URL, "ev_1", event, now, rizamoSecret); code != 204 {
		t.Fatalf("repeat: %d", code)
	}
	h.s.deliverRizamo(context.Background())
	if len(deskCalls) != 2 || deskCalls[1].URL.Path != "/webhooks/meta/300" {
		t.Fatalf("deliveries: %d", len(deskCalls))
	}
	mac := hmac.New(sha256.New, []byte(inbox.AppSecret))
	mac.Write(deskBodies[1])
	if deskCalls[1].Header.Get("X-Hub-Signature-256") != "sha256="+hex.EncodeToString(mac.Sum(nil)) {
		t.Fatal("bad Libredesk signature")
	}
	want := fmt.Sprintf(`{"entry":[{"id":%q,"messaging":[{"message":{"mid":"msg_9","text":"Hola"},"recipient":{"id":%q},"sender":{"id":"thr_9"},"timestamp":1793700902118}],"time":1793700902118}],"object":"page"}`, inbox.PageID, inbox.PageID)
	if string(deskBodies[1]) != want {
		t.Fatalf("payload:\n%s\n%s", deskBodies[1], want)
	}

	// Libredesk's calls to the stand-in.
	graph := func(method, path, token, contentType, body string, header ...string) (int, string) {
		t.Helper()
		req, _ := http.NewRequest(method, h.http.URL+"/meta/v26.0/"+path, strings.NewReader(body))
		req.Header.Set("Authorization", "Bearer "+token)
		req.Header.Set("Content-Type", contentType)
		for _, name := range header {
			req.Header.Set(name, "203.0.113.1")
		}
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		out, _ := io.ReadAll(resp.Body)
		return resp.StatusCode, string(out)
	}
	send := func(to, message string) (int, string) {
		return graph("POST", "me/messages", inbox.AccessToken, "application/json", `{"recipient":{"id":"`+to+`"},"messaging_type":"RESPONSE","message":`+message+`}`)
	}
	if code, out := graph("GET", "thr_9?fields=first_name,last_name", inbox.AccessToken, "", ""); code != 200 || !strings.Contains(out, "Joana Mendes") {
		t.Fatalf("profile: %d %s", code, out)
	}
	if code, _ := graph("POST", inbox.PageID+"/subscribed_apps", inbox.AccessToken, "application/x-www-form-urlencoded", "subscribed_fields=messages"); code != 200 {
		t.Fatalf("subscribe: %d", code)
	}
	if code, out := send("thr_9", `{"text":"Buenas"}`); code != 200 || !strings.Contains(out, "msg_out") || !slices.Equal(rz.replies, []string{"thr_9: Buenas"}) {
		t.Fatalf("send: %d %s %v", code, out, rz.replies)
	}
	if code, out := send("thr_9", `{"attachment":{"type":"image","payload":{}}}`); code != 400 || !strings.Contains(out, "text only") {
		t.Fatalf("attachment: %d %s", code, out)
	}
	var upload bytes.Buffer
	form := multipart.NewWriter(&upload)
	part, _ := form.CreateFormFile("filedata", "photo.png")
	_, _ = part.Write(bytes.Repeat([]byte("x"), 2<<20))
	form.Close()
	if code, out := graph("POST", "me/messages", inbox.AccessToken, form.FormDataContentType(), upload.String()); code != 400 || !strings.Contains(out, "text only") {
		t.Fatalf("upload: %d %s", code, out)
	}
	for to, message := range map[string]string{"thr_other": `{"text":"hi"}`, "thr_9": `{"text":"` + strings.Repeat("a", 2001) + `"}`} {
		if code, out := send(to, message); code != 400 {
			t.Fatalf("send to %s: %d %s", to, code, out)
		}
	}
	if code, out := send("thr_9", `{"text":"late"}`); code != 400 || !strings.Contains(out, "reply window has closed") {
		t.Fatalf("upstream error: %d %s", code, out)
	}
	if code, _ := graph("POST", "me/messages", "wrong", "application/json", "{}"); code != 401 {
		t.Fatalf("wrong token: %d", code)
	}
	if code, _ := graph("GET", "thr_9", inbox.AccessToken, "", "", "X-Forwarded-For"); code != 404 {
		t.Fatalf("proxied: %d", code)
	}
	if len(rz.replies) != 1 {
		t.Fatalf("refused messages were sent: %v", rz.replies)
	}

	// Unlink removes the inbox and the mapping; the token stops working.
	path := fmt.Sprintf("%s/%.0f", base, created["id"])
	cb.do("DELETE", fmt.Sprintf("%s/%.0f", baseB, created["id"]), nil, 404)
	ca.do("DELETE", path, nil, 204)
	if !slices.Contains(hd.deleted, int64(300)) || len(array(t, ca.do("GET", base, nil, 200))) != 1 {
		t.Fatalf("unlinked: %v", hd.deleted)
	}
	if code, _ := graph("GET", "thr_9", inbox.AccessToken, "", ""); code != 401 {
		t.Fatalf("unlinked token: %d", code)
	}
	entries, _ := h.st.ListAudit(context.Background(), nil, 0, 200)
	for _, action := range []string{"rizamo.save", "social.connect", "social.link", "social.unlink"} {
		if !slices.ContainsFunc(entries, func(e store.AuditEntry) bool { return e.Action == action && e.Result == "ok" }) {
			t.Fatalf("no audit row for %s", action)
		}
	}

	h.root.do("DELETE", "/rizamo", nil, 204)
	if len(rz.webhooks) != 1 || signedHook(t, h.http.URL, "ev_2", event, now, rizamoSecret) != 401 {
		t.Fatalf("removed: %v", rz.webhooks)
	}
}
