package api

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/InkaNode/kuraka/internal/auth"
	"github.com/InkaNode/kuraka/internal/libredesk"
	"github.com/InkaNode/kuraka/internal/rizamo"
	"github.com/InkaNode/kuraka/internal/store"
)

// fakeSocial is what a fake helpdesk made of social inboxes. lost drops that
// many answers after making the inbox; refuse answers with a refusal.
type fakeSocial struct {
	ids       map[string]int64
	made      []libredesk.SocialInbox
	lost      int
	refuse    bool
	renameErr error
}

var socialDesks sync.Map // *fakeHelpdesk -> *fakeSocial

func (f *fakeHelpdesk) social() *fakeSocial {
	v, _ := socialDesks.LoadOrStore(f, &fakeSocial{ids: map[string]int64{}})
	return v.(*fakeSocial)
}

func (f *fakeHelpdesk) CreateSocialInbox(_ context.Context, in libredesk.SocialInbox) (int64, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	fs := f.social()
	if fs.refuse {
		return 0, &libredesk.APIError{Status: 400, Message: "Invalid config"}
	}
	id, ok := fs.ids[in.ProvisionID]
	if !ok {
		id = int64(500 + len(fs.made))
		fs.ids[in.ProvisionID], fs.made = id, append(fs.made, in)
	}
	if fs.lost > 0 {
		fs.lost--
		return 0, errors.New("timeout")
	}
	return id, nil
}

func (f *fakeHelpdesk) RenameInbox(_ context.Context, id int64, name string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	fs := f.social()
	if fs.renameErr != nil {
		return fs.renameErr
	}
	f.renamed = append(f.renamed, fmt.Sprintf("%d %s", id, name))
	return nil
}

// socialKindsOf writes an account's kinds as "kind:available:reason".
func socialKindsOf(account map[string]any) string {
	var out []string
	for _, k := range account["kinds"].([]any) {
		k := k.(map[string]any)
		out = append(out, fmt.Sprintf("%v:%v:%v", k["kind"], k["available"], k["reason"]))
	}
	return strings.Join(out, " ")
}

func socialList(t *testing.T, body []byte) []map[string]any {
	t.Helper()
	raw, _ := json.Marshal(object(t, body)["accounts"])
	return array(t, raw)
}

func socialAccountIn(t *testing.T, list []map[string]any, id string) map[string]any {
	t.Helper()
	for _, a := range list {
		if a["id"] == id {
			return a
		}
	}
	t.Fatalf("no account %s in %v", id, list)
	return nil
}

func TestRizamoSocialInboxes(t *testing.T) {
	h, _, hd := integrations(t)
	ctx := context.Background()
	rz := &fakeRizamo{profiles: []rizamo.Profile{{ID: "prof_default", Name: "Default"}}}
	rzServer := httptest.NewServer(rz)
	t.Cleanup(rzServer.Close)
	h.s.rizamoURL = rzServer.URL + "/v1"

	a, b := h.tenant("A"), h.tenant("B")
	da, db := h.domain(a, "a.test"), h.domain(b, "b.test")
	ca, cb := h.admin(a, "a@admin.test"), h.admin(b, "b@admin.test")
	ha, hb := helpdesk(t, ca, a), helpdesk(t, cb, b)
	base, baseB := fmt.Sprintf("/domains/%d/social", da), fmt.Sprintf("/domains/%d/social", db)
	create := func(c *testClient, path, account, kind string, desk int64, status int) []byte {
		return c.do("POST", path+"/inboxes", map[string]any{"account_id": account, "kind": kind, "helpdesk_id": desk, "name": "Acme " + kind}, status)
	}

	// Without a key the list is empty and nothing can be made.
	if list := socialList(t, ca.do("GET", base+"/inboxes", nil, 200)); len(list) != 0 {
		t.Fatalf("unconfigured list: %v", list)
	}
	assertCode(t, create(ca, base, "acc_ig", "comment", ha, 409), "rizamo_not_configured")
	h.root.do("PUT", "/rizamo", map[string]string{"api_key": "rz_live_good"}, 200)

	// Connecting new accounts, which Rizamo may bill, waits for the superadmin.
	assertCode(t, ca.do("POST", base+"/connect", map[string]string{"network": "google"}, 403), "rizamo_connect_off")
	if got := object(t, ca.do("GET", base+"/inboxes", nil, 200)); got["can_connect"] != false {
		t.Fatalf("can_connect: %v", got)
	}
	tenantPath := fmt.Sprintf("/rizamo/tenants/%d", a)
	ca.do("PUT", tenantPath, map[string]bool{"connect": true}, 403)
	ca.do("GET", "/rizamo/tenants", nil, 403)
	h.root.do("PUT", tenantPath, map[string]any{}, 422)
	h.root.do("PUT", "/rizamo/tenants/999", map[string]bool{"connect": true}, 404)
	h.root.do("PUT", tenantPath, map[string]bool{"connect": true}, 200)
	if list := array(t, h.root.do("GET", "/rizamo/tenants", nil, 200)); len(list) < 2 || list[0]["connect"] != true || list[1]["connect"] != false {
		t.Fatalf("tenants: %v", list)
	}
	if got := object(t, ca.do("GET", base+"/inboxes", nil, 200)); got["can_connect"] != true {
		t.Fatalf("can_connect: %v", got)
	}

	// New logins: every network but X and Pinterest; Instagram through Facebook.
	for network, login := range map[string]string{"google": "google", "telegram": "telegram", "instagram": "facebook", "bluesky": "bluesky"} {
		if got := object(t, ca.do("POST", base+"/connect", map[string]string{"network": network}, 200)); got["url"] != "https://app.rizamo.test/link/prof_1" || rz.network != login || rz.connection != "" {
			t.Fatalf("connect %s: %v %q", network, got, rz.network)
		}
	}
	ca.do("POST", base+"/connect", map[string]string{"network": "x"}, 422)
	ca.do("POST", base+"/connect", map[string]string{"network": "pinterest"}, 422)
	ca.do("POST", base+"/connect", map[string]string{"network": "tiktok", "target": "inboxes"}, 200)
	if rz.redirect != fmt.Sprintf("http://kuraka.test/#/domains/%d?social=inboxes", da) {
		t.Fatalf("inboxes return: %q", rz.redirect)
	}

	rz.accounts = []rizamo.Account{
		{ID: "acc_ig", ProfileID: "prof_1", Network: "instagram", Handle: "@ig", Name: "IG", Status: "connected", Billing: "active",
			Capabilities: []string{"comments", "messages"}, Login: "facebook", ConnectionID: "conn_fb", MessagesOff: true},
		{ID: "acc_g", ProfileID: "prof_1", Network: "google", Name: "Local", Status: "expiring", Billing: "active",
			Capabilities: []string{"reviews"}, Login: "google", ConnectionID: "conn_g", ReconnectBy: "2027-01-01T00:00:00Z"},
		{ID: "acc_bsky", ProfileID: "prof_1", Network: "bluesky", Status: "connected", Billing: "active", Capabilities: []string{"comments", "messages"}},
		{ID: "acc_li", ProfileID: "prof_1", Network: "linkedin", Status: "connected", Billing: "active", Capabilities: []string{"publish"}},
		{ID: "acc_tg", ProfileID: "prof_1", Network: "telegram", Status: "disconnected", Billing: "active", Capabilities: []string{"comments"}},
		{ID: "acc_th", ProfileID: "prof_1", Network: "threads", Status: "connected", Billing: "awaiting_payment", Capabilities: []string{"comments"}},
		{ID: "acc_x", ProfileID: "prof_1", Network: "x", Status: "connected", Billing: "active", Capabilities: []string{"comments"}},
		{ID: "acc_other", ProfileID: "prof_default", Network: "youtube", Status: "connected", Billing: "active", Capabilities: []string{"comments"}},
	}

	// Each account offers the kinds its network has, and says why one is not possible.
	list := socialList(t, ca.do("GET", base+"/inboxes", nil, 200))
	if len(list) != 6 || list[0]["id"] != "acc_ig" || list[0]["profile_id"] != nil {
		t.Fatalf("own accounts: %v", list)
	}
	for id, want := range map[string]string{"acc_ig": "comment:true: mention:false:capability", "acc_g": "review:true:", "acc_bsky": "comment:true: dm:true:",
		"acc_li": "comment:false:capability", "acc_tg": "comment:false:disconnected", "acc_th": "comment:false:billing"} {
		if got := socialKindsOf(socialAccountIn(t, list, id)); got != want {
			t.Fatalf("%s kinds: %q", id, got)
		}
	}
	if ig, g, tg := socialAccountIn(t, list, "acc_ig"), socialAccountIn(t, list, "acc_g"), socialAccountIn(t, list, "acc_tg"); ig["messages_off"] != true || ig["can_reconnect"] != true ||
		g["reconnect_by"] != "2027-01-01T00:00:00Z" || tg["bot_replies"] != true || ig["bot_replies"] != false || ig["meta_inbox"] != nil {
		t.Fatalf("account fields: %v %v %v", ig, g, tg)
	}
	if all := socialList(t, h.root.do("GET", base+"/inboxes", nil, 200)); len(all) != 7 || socialAccountIn(t, all, "acc_other")["profile_name"] != "Default" {
		t.Fatalf("superadmin accounts: %v", all)
	}

	// Reconnecting renews the account's own login, and is never billed.
	h.root.do("PUT", tenantPath, map[string]bool{"connect": false}, 200)
	ca.do("POST", base+"/connect", map[string]string{"account_id": "acc_g"}, 200)
	if rz.network != "google" || rz.connection != "conn_g" {
		t.Fatalf("reconnect google: %q %q", rz.network, rz.connection)
	}
	ca.do("POST", base+"/connect", map[string]string{"account_id": "acc_ig"}, 200)
	if rz.network != "facebook" || rz.connection != "conn_fb" {
		t.Fatalf("reconnect instagram: %q %q", rz.network, rz.connection)
	}
	ca.do("POST", base+"/connect", map[string]string{"account_id": "acc_other"}, 404)
	ca.do("POST", base+"/connect", map[string]string{"account_id": "acc_bsky"}, 422)
	ca.do("POST", base+"/connect", map[string]string{"account_id": "bad"}, 422)

	// What cannot be made is refused before anything is reserved.
	assertCode(t, create(ca, base, "acc_ig", "review", ha, 422), "invalid_input")
	assertCode(t, create(ca, base, "acc_ig", "mention", ha, 422), "capability_missing")
	assertCode(t, create(ca, base, "acc_li", "mention", ha, 422), "invalid_input")
	assertCode(t, create(ca, base, "acc_li", "comment", ha, 422), "capability_missing")
	assertCode(t, create(ca, base, "acc_tg", "comment", ha, 422), "account_disconnected")
	assertCode(t, create(ca, base, "acc_th", "comment", ha, 422), "account_inactive")
	create(ca, base, "acc_other", "comment", ha, 404)
	create(ca, base, "acc_ig", "comment", hb, 404)
	create(cb, base, "acc_ig", "comment", ha, 404)
	h.newClient().do("POST", base+"/inboxes", nil, 401)
	if list, _ := h.st.ListRizamoInboxes(ctx, 0); len(list) != 0 {
		t.Fatalf("reserved: %v", list)
	}

	// The account's Instagram DM inbox comes first and stays as it is.
	ca.do("POST", base, map[string]any{"account_id": "acc_ig", "helpdesk_id": ha, "name": "IG DM"}, 201)

	// A lost answer leaves the reservation, and the same request recovers the inbox.
	hd.social().lost = 1
	assertCode(t, create(ca, base, "acc_ig", "comment", ha, 502), "helpdesk_error")
	if row, err := h.st.GetRizamoInboxByAccountKind(ctx, "acc_ig", "comment"); err != nil || row.Status != "provisioning" {
		t.Fatalf("after timeout: %+v %v", row, err)
	}
	got := object(t, create(ca, base, "acc_ig", "comment", ha, 201))
	fs := hd.social()
	if len(fs.made) != 1 || got["inbox_id"] != float64(500) || got["status"] != "active" || got["kind"] != "comment" {
		t.Fatalf("recovered: %v %+v", got, fs.made)
	}
	made := fs.made[0]
	if made.Network != "instagram" || made.Kind != "comment" || made.AccountID != "acc_ig" || made.AccountHandle != "@ig" || made.Name != "Acme comment" ||
		!strings.HasPrefix(made.ProvisionID, "rzi_") || len(made.WebhookSecret) < 64 || made.RelayToken != relayToken(made.WebhookSecret) ||
		!regexp.MustCompile(`^[0-9a-f]{64}$`).MatchString(made.RelayToken) {
		t.Fatalf("social inbox: %+v", made)
	}
	row, _ := h.st.GetRizamoInbox(ctx, int64(got["id"].(float64)))
	if row.BearerHash != auth.HashToken(made.RelayToken) || strings.Contains(row.WebhookSecretEnc, made.WebhookSecret) {
		t.Fatalf("row: %+v", row)
	}
	if again := object(t, create(ca, base, "acc_ig", "comment", ha, 200)); again["id"] != got["id"] || len(fs.made) != 1 {
		t.Fatalf("repeat: %v", again)
	}
	if dms := array(t, ca.do("GET", base, nil, 200)); len(dms) != 1 || dms[0]["name"] != "IG DM" {
		t.Fatalf("meta inbox: %v", dms)
	}
	other := helpdesk(t, ca, a)
	assertCode(t, create(ca, base, "acc_ig", "comment", other, 409), "conflict")

	// Another domain cannot take the account, nor see it.
	assertCode(t, create(h.root, baseB, "acc_ig", "comment", hb, 409), "conflict")
	if all := socialList(t, h.root.do("GET", baseB+"/inboxes", nil, 200)); slices.ContainsFunc(all, func(a map[string]any) bool { return a["id"] == "acc_ig" }) {
		t.Fatalf("taken account listed: %v", all)
	}

	// A refusal made nothing, so nothing stays reserved.
	fs.refuse = true
	assertCode(t, create(ca, base, "acc_g", "review", ha, 502), "helpdesk_error")
	if _, err := h.st.GetRizamoAccount(ctx, "acc_g"); !errors.Is(err, store.ErrNotFound) {
		t.Fatalf("refused reservation kept: %v", err)
	}
	fs.refuse = false
	review := object(t, create(ca, base, "acc_g", "review", ha, 201))

	list = socialList(t, ca.do("GET", base+"/inboxes", nil, 200))
	ig := socialAccountIn(t, list, "acc_ig")
	if socialKindsOf(ig) != "comment:false:exists mention:false:capability" || len(ig["inboxes"].([]any)) != 1 || ig["meta_inbox"].(map[string]any)["name"] != "IG DM" {
		t.Fatalf("listed: %v", ig)
	}

	// Mentions have their own inbox once Rizamo reads them for the account.
	rz.accounts[0].Capabilities = append(rz.accounts[0].Capabilities, "mentions")
	mention := object(t, create(ca, base, "acc_ig", "mention", ha, 201))
	if mention["kind"] != "mention" || mention["status"] != "active" {
		t.Fatalf("mention inbox: %v", mention)
	}
	ca.do("DELETE", fmt.Sprintf("%s/inboxes/%v", base, mention["id"]), nil, 204)

	// An account Rizamo lost still shows its inboxes.
	rz.accounts = slices.DeleteFunc(rz.accounts, func(a rizamo.Account) bool { return a.ID == "acc_g" })
	if g := socialAccountIn(t, socialList(t, ca.do("GET", base+"/inboxes", nil, 200)), "acc_g"); g["status"] != "missing" || len(g["inboxes"].([]any)) != 1 {
		t.Fatalf("missing account: %v", g)
	}

	// Renaming: Libredesk first, so a failed call keeps the old name.
	path := fmt.Sprintf("%s/inboxes/%v", base, got["id"])
	cb.do("PUT", path, map[string]any{"name": "Other"}, 404)
	assertCode(t, ca.do("PUT", path, map[string]any{"name": "  "}, 422), "invalid_input")
	fs.renameErr = errors.New("down")
	assertCode(t, ca.do("PUT", path, map[string]any{"name": "IG comments"}, 502), "helpdesk_error")
	if row, _ := h.st.GetRizamoInbox(ctx, row.ID); row.Name == "IG comments" {
		t.Fatalf("renamed after failed call: %+v", row)
	}
	fs.renameErr = nil
	if out := object(t, ca.do("PUT", path, map[string]any{"name": " IG comments "}, 200)); out["name"] != "IG comments" {
		t.Fatalf("rename: %v", out)
	}
	if row, _ := h.st.GetRizamoInbox(ctx, row.ID); row.Name != "IG comments" || !slices.Contains(hd.renamed, fmt.Sprintf("%d IG comments", row.InboxID)) {
		t.Fatalf("after rename: %+v %v", row, hd.renamed)
	}

	// Deleting: a failed Libredesk call keeps the inbox working.
	cb.do("DELETE", path, nil, 404)
	hd.deleteErr = errors.New("down")
	ca.do("DELETE", path, nil, 502)
	if row, _ := h.st.GetRizamoInbox(ctx, row.ID); row.Status != "active" {
		t.Fatalf("after failed delete: %+v", row)
	}
	hd.deleteErr = nil
	ca.do("DELETE", path, nil, 204)
	if _, err := h.st.GetRizamoAccount(ctx, "acc_ig"); !slices.Contains(hd.deleted, 500) || !errors.Is(err, store.ErrNotFound) {
		t.Fatalf("deleted: %v %v", hd.deleted, err)
	}
	ca.do("DELETE", path, nil, 404)
	ca.do("DELETE", fmt.Sprintf("%s/inboxes/%v", base, review["id"]), nil, 204)

	// A reservation whose answer was lost is found and deleted in Libredesk.
	fs.lost = 1
	create(ca, base, "acc_bsky", "dm", ha, 502)
	pending, _ := h.st.GetRizamoInboxByAccountKind(ctx, "acc_bsky", "dm")
	ca.do("DELETE", fmt.Sprintf("%s/inboxes/%d", base, pending.ID), nil, 204)
	if id := fs.ids[pending.ProvisionID]; id == 0 || !slices.Contains(hd.deleted, id) {
		t.Fatalf("pending delete: %v %v", fs.ids, hd.deleted)
	}
}

func TestRizamoSocialDelivery(t *testing.T) {
	h, _, hd := integrations(t)
	ctx := context.Background()
	now := time.Now()
	h.s.now = func() time.Time { return now }
	rating := 4
	rz := &fakeRizamo{
		accounts: []rizamo.Account{
			{ID: "acc_ig", ProfileID: "prof_a", Network: "instagram", Handle: "@ig", Name: "IG", Status: "connected", Billing: "active", Capabilities: []string{"comments"}},
			{ID: "acc_g", ProfileID: "prof_a", Network: "google", Name: "Local Centro", Status: "connected", Billing: "active", Capabilities: []string{"reviews"}}},
		threads: map[string]rizamo.ThreadDetail{
			"thr_c": {Thread: rizamo.Thread{ID: "thr_c", ProfileID: "prof_a", AccountID: "acc_ig", Network: "instagram", Kind: "comment",
				NetworkPostID: "npost_1", PostID: "post_1", Contact: &rizamo.Contact{Name: "Ana", Handle: "@ana"}},
				Messages: []rizamo.Message{{ID: "msg_root", Direction: "in", Text: "Linda foto", First: true, At: "2026-12-01T10:00:00Z"},
					{ID: "msg_c", Direction: "in", Text: "Hola", Author: &rizamo.Contact{Name: "Beto"}, Hidden: true},
					{ID: "msg_out", Direction: "out", Text: "Gracias", Delivery: "sent", SentBy: &rizamo.Actor{Name: "Agente"}}}},
			"thr_r": {Thread: rizamo.Thread{ID: "thr_r", ProfileID: "prof_a", AccountID: "acc_g", Network: "google", Kind: "review",
				LastMessageAt: "2026-12-02T10:00:00Z", Review: &rizamo.Review{Rating: &rating, Reply: &rizamo.ReviewReply{State: "approved"}}},
				Messages: []rizamo.Message{{ID: "msg_r", Direction: "in", Text: "Bien"}}},
			"thr_moved": {Thread: rizamo.Thread{ID: "thr_moved", ProfileID: "prof_b", AccountID: "acc_ig", Network: "instagram", Kind: "comment"}},
		},
		posts: map[string]rizamo.NetworkPost{"npost_1": {ID: "npost_1", Caption: "Cap", URL: "https://instagram.test/p/1"}},
	}
	rzServer := httptest.NewServer(rz)
	t.Cleanup(rzServer.Close)
	h.s.rizamoURL = rzServer.URL + "/v1"

	var calls []*http.Request
	var bodies [][]byte
	status := 503
	desk := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		calls, bodies = append(calls, r), append(bodies, body)
		w.WriteHeader(status)
	}))
	t.Cleanup(desk.Close)

	a := h.tenant("A")
	da := h.domain(a, "a.test")
	ha := int64(object(t, h.root.do("POST", "/helpdesks", map[string]any{"tenant_id": a, "name": "Support", "url": desk.URL, "api_key": "k", "api_secret": "s"}, 201))["id"].(float64))
	base := fmt.Sprintf("/domains/%d/social/inboxes", da)

	// The webhook takes every event social inboxes need, and an older one is upgraded.
	h.root.do("PUT", "/rizamo", map[string]string{"api_key": "rz_live_good"}, 200)
	if !slices.Equal(rz.events, rizamoEvents) || rizamoEvents[0] != "message.received" {
		t.Fatalf("events: %v", rz.events)
	}
	h.s.upgradeRizamoWebhook(ctx)
	if len(rz.events) != 4 {
		t.Fatalf("upgraded a full webhook: %v", rz.events)
	}
	rz.webhooks[0].Events = []string{"message.received"}
	h.s.upgradeRizamoWebhook(ctx)
	if len(rz.events) != 8 || len(rz.webhooks) != 1 || len(rz.webhooks[0].Events) != 4 {
		t.Fatalf("upgrade: %v %v", rz.events, rz.webhooks)
	}

	comments := object(t, h.root.do("POST", base, map[string]any{"account_id": "acc_ig", "kind": "comment", "helpdesk_id": ha, "name": "IG comments"}, 201))
	reviews := object(t, h.root.do("POST", base, map[string]any{"account_id": "acc_g", "kind": "review", "helpdesk_id": ha, "name": "Reviews"}, 201))
	secrets := map[float64]string{}
	for _, m := range hd.social().made {
		secrets[float64(hd.social().ids[m.ProvisionID])] = m.WebhookSecret
	}

	hook := func(id, body string) {
		t.Helper()
		if code := signedHook(t, h.http.URL, id, []byte(body), now, rizamoSecret); code != 204 {
			t.Fatalf("hook %s: %d", id, code)
		}
	}
	comment := `{"type":"message.received","at":"2026-12-01T10:05:00Z","data":{"threadId":"thr_c","messageId":"msg_c","kind":"comment","network":"instagram","accountId":"acc_ig","author":{"name":"Beto"},"text":"Hola"}}`
	if code := signedHook(t, h.http.URL, "ev_c", []byte(comment), now, "whsec_d3Jvbmc="); code != 401 {
		t.Fatalf("bad signature: %d", code)
	}
	hook("ev_c", comment)
	hook("ev_c", comment)
	hook("ev_r", `{"type":"review.updated","data":{"threadId":"thr_r","messageId":"msg_r","network":"google","accountId":"acc_g","rating":4,"text":"Bien","changed":["rating"]}}`)
	hook("ev_moved", strings.ReplaceAll(comment, "thr_c", "thr_moved"))
	hook("ev_dm", strings.Replace(comment, `"kind":"comment"`, `"kind":"dm"`, 1))
	hook("ev_other", strings.Replace(comment, "acc_ig", "acc_g", 1))
	var due []string
	list, _ := h.st.DueRizamoEvents(ctx, now, 100)
	for _, e := range list {
		due = append(due, e.ID)
	}
	if !slices.Equal(due, []string{"ev_c", "ev_r", "ev_moved"}) {
		t.Fatalf("kept: %v", due)
	}

	// A refusal is retried; the thread of another profile goes nowhere.
	h.s.deliverRizamo(ctx)
	if len(calls) != 2 {
		t.Fatalf("first round: %d", len(calls))
	}
	status, now = 200, now.Add(time.Minute)
	h.s.deliverRizamo(ctx)
	h.s.deliverRizamo(ctx)
	if len(calls) != 4 {
		t.Fatalf("calls: %d", len(calls))
	}
	byInbox := map[string][]byte{}
	for i, r := range calls[2:] {
		inbox := strings.TrimPrefix(r.URL.Path, "/webhooks/social/")
		byInbox[inbox] = bodies[i+2]
		key := secrets[map[string]float64{fmt.Sprint(comments["inbox_id"]): comments["inbox_id"].(float64), fmt.Sprint(reviews["inbox_id"]): reviews["inbox_id"].(float64)}[inbox]]
		mac := hmac.New(sha256.New, []byte(key))
		mac.Write([]byte(r.Header.Get("X-Kuraka-Timestamp") + "." + r.Header.Get("X-Kuraka-Delivery") + "."))
		mac.Write(bodies[i+2])
		if key == "" || r.Header.Get("X-Kuraka-Signature") != "v1="+hex.EncodeToString(mac.Sum(nil)) || r.Header.Get("X-Kuraka-Timestamp") != strconv.FormatInt(now.Unix(), 10) {
			t.Fatalf("signature of %s: %v", r.URL.Path, r.Header)
		}
	}
	var env struct {
		Kind   string `json:"kind"`
		Thread struct {
			RootMessageID string            `json:"root_message_id"`
			PostID        *string           `json:"post_id"`
			Post          map[string]string `json:"post"`
			Review        map[string]any    `json:"review"`
			Contact       map[string]string `json:"contact"`
			Deleted       bool              `json:"deleted"`
		} `json:"thread"`
		Messages []struct {
			ID     string            `json:"id"`
			Author map[string]string `json:"author"`
			Hidden bool              `json:"hidden"`
			Status string            `json:"status"`
			Liked  *bool             `json:"liked"`
		} `json:"messages"`
	}
	_ = json.Unmarshal(byInbox[fmt.Sprint(comments["inbox_id"])], &env)
	if env.Kind != "comment" || env.Thread.RootMessageID != "msg_root" || *env.Thread.PostID != "post_1" || env.Thread.Post["caption"] != "Cap" ||
		env.Thread.Contact["handle"] != "@ana" || env.Thread.Review != nil || len(env.Messages) != 3 || env.Messages[0].Author["name"] != "Ana" ||
		env.Messages[1].Author["name"] != "Beto" || !env.Messages[1].Hidden || env.Messages[2].Author["name"] != "Agente" || env.Messages[0].Status != "sent" {
		t.Fatalf("comment envelope: %s", byInbox[fmt.Sprint(comments["inbox_id"])])
	}
	env.Thread.Post, env.Thread.Review = nil, nil
	_ = json.Unmarshal(byInbox[fmt.Sprint(reviews["inbox_id"])], &env)
	if env.Kind != "review" || env.Thread.Review["rating"] != float64(4) || env.Thread.Review["state"] != "approved" ||
		env.Thread.Review["location"] != "Local Centro" || env.Thread.PostID != nil || env.Thread.Post != nil || env.Thread.RootMessageID != "msg_r" {
		t.Fatalf("review envelope: %s", byInbox[fmt.Sprint(reviews["inbox_id"])])
	}

	// Events the webhook missed are read again, from where the last read ended
	// less an overlap, and each is stored once.
	h.s.recoverRizamoEvents(ctx)
	start := now.UTC().Format(time.RFC3339)
	if len(rz.reads) != 0 {
		t.Fatalf("first read: %v", rz.reads)
	}
	rizamoEventPage = 1
	t.Cleanup(func() { rizamoEventPage = 200 })
	at := func(d time.Duration) string { return now.Add(d).UTC().Format(time.RFC3339) }
	data := json.RawMessage(`{"threadId":"thr_r","messageId":"msg_r2","network":"google","accountId":"acc_g"}`)
	rz.activity = []rizamo.ActivityEvent{
		{ID: "ev_late", Type: "review.received", At: at(4 * time.Minute), Data: data},
		{ID: "ev_r", Type: "review.received", At: at(3 * time.Minute), Data: data},
		{ID: "ev_old", Type: "review.received", At: at(-time.Hour), Data: data},
	}
	now = now.Add(5 * time.Minute)
	h.s.recoverRizamoEvents(ctx)
	if want := "review.received " + now.Add(-5*time.Minute-recoverOverlap).UTC().Format(time.RFC3339) + " " + at(0); !slices.Contains(rz.reads, want) || !strings.HasPrefix(rz.reads[0], "message.received "+at(-5*time.Minute-recoverOverlap)) {
		t.Fatalf("reads from %s: %v", start, rz.reads)
	}
	due = nil
	list, _ = h.st.DueRizamoEvents(ctx, now, 100)
	for _, e := range list {
		due = append(due, e.ID)
	}
	if !slices.Equal(due, []string{"ev_late"}) {
		t.Fatalf("recovered: %v", due)
	}
	h.s.deliverRizamo(ctx)
	if len(calls) != 5 || !strings.Contains(string(bodies[4]), `"kind":"review"`) {
		t.Fatalf("recovered delivery: %d", len(calls))
	}
	calls, bodies = calls[:4], bodies[:4]

	// Libredesk's replies and moderation go through the relay with the inbox's token.
	commentToken, reviewToken := relayToken(secrets[comments["inbox_id"].(float64)]), relayToken(secrets[reviews["inbox_id"].(float64)])
	rz.threads["thr_w"] = rizamo.ThreadDetail{Thread: rizamo.Thread{ID: "thr_w", ProfileID: "prof_a", AccountID: "acc_ig", Network: "instagram",
		Kind: "comment", ReplyWindowEndsAt: at(-time.Minute)}}
	relay := func(method, path, token string, body any, status int, header ...string) map[string]any {
		t.Helper()
		var reader io.Reader
		if body != nil {
			raw, _ := json.Marshal(body)
			reader = bytes.NewReader(raw)
		}
		req, _ := http.NewRequest(method, h.http.URL+"/social-relay"+path, reader)
		req.Header.Set("Authorization", "Bearer "+token)
		req.Header.Set("Content-Type", "application/json")
		for _, name := range header {
			req.Header.Set(name, "203.0.113.1")
		}
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		raw, _ := io.ReadAll(resp.Body)
		if resp.StatusCode != status {
			t.Fatalf("%s %s: %d %s", method, path, resp.StatusCode, raw)
		}
		var out map[string]any
		_ = json.Unmarshal(raw, &out)
		return out
	}
	code := func(out map[string]any) any { return out["error"].(map[string]any)["code"] }
	reply := map[string]any{"text": "Gracias", "idempotency_key": "ld-1"}
	relay("POST", "/threads/thr_c/messages", commentToken, reply, 404, "X-Forwarded-For")
	relay("POST", "/threads/thr_c/messages", "wrong", reply, 401)
	if out := relay("POST", "/threads/thr_c/messages", commentToken, reply, 200); out["message"].(map[string]any)["id"] != "msg_out" ||
		rz.replies[len(rz.replies)-1] != "thr_c: Gracias" || rz.moderated[len(rz.moderated)-1] != "POST /inbox/threads/thr_c/messages ld-1" {
		t.Fatalf("reply: %v %v", out, rz.moderated)
	}
	for _, thread := range []string{"thr_r", "thr_moved", "thr_none"} {
		if out := relay("POST", "/threads/"+thread+"/messages", commentToken, reply, 404); code(out) != "not_found" {
			t.Fatalf("%s: %v", thread, out)
		}
	}
	relay("POST", "/threads/thr_r/messages", reviewToken, reply, 200)
	if code(relay("POST", "/threads/thr_c/messages", commentToken, map[string]any{"text": strings.Repeat("a", 2001), "idempotency_key": "k"}, 422)) != "text_too_long" ||
		code(relay("POST", "/threads/thr_c/messages", commentToken, map[string]any{"text": " ", "idempotency_key": "k"}, 422)) != "invalid_input" ||
		code(relay("POST", "/threads/thr_w/messages", commentToken, reply, 422)) != "window_closed" ||
		code(relay("POST", "/threads/thr_c/messages", commentToken, map[string]any{"text": "late", "idempotency_key": "k"}, 409)) != "conflict" {
		t.Fatal("refusals")
	}
	moderated := len(rz.moderated)
	if out := relay("PATCH", "/threads/thr_c/messages/msg_c", commentToken, map[string]bool{"hidden": true}, 200); out["message"].(map[string]any)["hidden"] != true {
		t.Fatalf("hide: %v", out)
	}
	relay("PATCH", "/threads/thr_c/messages/msg_c", commentToken, map[string]any{}, 422)
	relay("PATCH", "/threads/thr_c/messages/msg_foreign", commentToken, map[string]bool{"hidden": true}, 404)
	if out := relay("DELETE", "/threads/thr_c/messages/msg_root", commentToken, nil, 200); out["deleted"] != true || out["thread_deleted"] != true {
		t.Fatalf("delete: %v", out)
	}
	if out := relay("POST", "/threads/thr_c/messages/msg_c/like", commentToken, map[string]any{"liked": true, "idempotency_key": "like-1"}, 200); out["message"].(map[string]any)["liked"] != true {
		t.Fatalf("like: %v", out)
	}
	relay("POST", "/threads/thr_c/messages/msg_c/like", commentToken, map[string]any{"liked": true}, 422)
	relay("GET", "/threads/thr_c/messages", commentToken, nil, 404)
	want := []string{"PATCH /inbox/threads/thr_c/messages/msg_c ", "PATCH /inbox/threads/thr_c/messages/msg_foreign ",
		"DELETE /inbox/threads/thr_c/messages/msg_root ", "POST /inbox/threads/thr_c/messages/msg_c/like like-1"}
	if !slices.Equal(rz.moderated[moderated:], want) {
		t.Fatalf("moderated: %q", rz.moderated[moderated:])
	}
	if err := h.st.DisableRizamoInbox(ctx, int64(comments["id"].(float64))); err != nil {
		t.Fatal(err)
	}
	relay("POST", "/threads/thr_c/messages", commentToken, reply, 401)
	if err := h.st.ActivateRizamoInbox(ctx, int64(comments["id"].(float64)), int64(comments["inbox_id"].(float64))); err != nil {
		t.Fatal(err)
	}

	// A comment is answered privately once; a refusal says why.
	private := map[string]any{"text": "Te escribo", "idempotency_key": "p-1"}
	if out := relay("POST", "/threads/thr_c/private-reply", commentToken, private, 200); out["private_reply"].(map[string]any)["thread_id"] != "thr_dm" ||
		rz.moderated[len(rz.moderated)-1] != "POST /inbox/threads/thr_c/private-reply p-1" {
		t.Fatalf("private reply: %v %v", out, rz.moderated)
	}
	if code(relay("POST", "/threads/thr_r/private-reply", reviewToken, private, 422)) != "private_reply_unsupported" ||
		code(relay("POST", "/threads/thr_c/private-reply", commentToken, map[string]any{"text": strings.Repeat("ñ", 501), "idempotency_key": "k"}, 422)) != "text_too_long" {
		t.Fatal("private reply checks")
	}
	refusedPrivate := map[string]any{"text": "refuse", "idempotency_key": "p-2"}
	rz.accounts[0].Capabilities = []string{"comments", "messages"}
	rz.accounts[0].MessagesOff = true
	if code(relay("POST", "/threads/thr_c/private-reply", commentToken, refusedPrivate, 422)) != "messages_off" {
		t.Fatal("messages off")
	}
	rz.accounts[0].MessagesOff = false
	original := rz.threads["thr_c"]
	old := original
	old.Messages = []rizamo.Message{{ID: "msg_root", Direction: "in", First: true, At: at(-8 * 24 * time.Hour)}}
	rz.threads["thr_c"] = old
	if code(relay("POST", "/threads/thr_c/private-reply", commentToken, refusedPrivate, 422)) != "private_reply_expired" {
		t.Fatal("expired")
	}
	old.Thread.PrivateReply = &rizamo.ThreadPrivateReply{At: at(0), ThreadID: "thr_dm"}
	rz.threads["thr_c"] = old
	if code(relay("POST", "/threads/thr_c/private-reply", commentToken, private, 409)) != "private_reply_sent" {
		t.Fatal("already sent")
	}
	rz.threads["thr_c"] = original

	// Mentions, from the webhook and from recovered events, go to the mention
	// inbox, which answers them and does nothing else.
	rz.accounts[0].Capabilities = []string{"comments", "mentions"}
	mentions := object(t, h.root.do("POST", base, map[string]any{"account_id": "acc_ig", "kind": "mention", "helpdesk_id": ha, "name": "IG mentions"}, 201))
	rz.threads["thr_m"] = rizamo.ThreadDetail{Thread: rizamo.Thread{ID: "thr_m", ProfileID: "prof_a", AccountID: "acc_ig", Network: "instagram", Kind: "mention",
		Mention: &rizamo.ThreadMention{In: "caption", URL: "https://instagram.test/p/9"}},
		Messages: []rizamo.Message{{ID: "msg_m", Direction: "in", Text: "Con @ig", First: true}}}
	before := len(calls)
	hook("ev_m", `{"type":"message.received","data":{"threadId":"thr_m","messageId":"msg_m","kind":"mention","network":"instagram","accountId":"acc_ig"}}`)
	h.s.deliverRizamo(ctx)
	if len(calls) != before+1 || calls[before].URL.Path != fmt.Sprintf("/webhooks/social/%v", mentions["inbox_id"]) ||
		!strings.Contains(string(bodies[before]), `"kind":"mention"`) || !strings.Contains(string(bodies[before]), `"mention":{"in":"caption","url":"https://instagram.test/p/9"}`) {
		t.Fatalf("mention delivery: %d %s", len(calls), bodies[len(bodies)-1])
	}
	rz.activity = []rizamo.ActivityEvent{{ID: "ev_m2", Type: "message.received", At: at(time.Minute),
		Data: json.RawMessage(`{"threadId":"thr_m","messageId":"msg_m","kind":"mention","network":"instagram","accountId":"acc_ig"}`)}}
	now = now.Add(2 * time.Minute)
	h.s.recoverRizamoEvents(ctx)
	h.s.deliverRizamo(ctx)
	if len(calls) != before+2 || calls[before+1].URL.Path != calls[before].URL.Path {
		t.Fatalf("recovered mention: %d", len(calls))
	}
	mentionToken := ""
	for _, m := range hd.social().made {
		if m.Kind == "mention" {
			mentionToken = relayToken(m.WebhookSecret)
		}
	}
	relay("POST", "/threads/thr_m/messages", mentionToken, reply, 200)
	if rz.replies[len(rz.replies)-1] != "thr_m: Gracias" {
		t.Fatalf("mention reply: %v", rz.replies)
	}
	moderated = len(rz.moderated)
	relay("PATCH", "/threads/thr_m/messages/msg_m", mentionToken, map[string]bool{"hidden": true}, 422)
	relay("DELETE", "/threads/thr_m/messages/msg_m", mentionToken, nil, 422)
	relay("POST", "/threads/thr_m/messages/msg_m/like", mentionToken, map[string]any{"liked": true, "idempotency_key": "k"}, 422)
	if code(relay("POST", "/threads/thr_m/private-reply", mentionToken, private, 422)) != "private_reply_unsupported" || len(rz.moderated) != moderated {
		t.Fatalf("mention actions: %v", rz.moderated[moderated:])
	}
	calls, bodies = calls[:4], bodies[:4]

	// A thread Rizamo no longer has is sent as deleted.
	delete(rz.threads, "thr_c")
	hook("ev_gone", strings.Replace(comment, "msg_c", "msg_root", 1))
	h.s.deliverRizamo(ctx)
	if len(calls) != 5 || !strings.Contains(string(bodies[4]), `"deleted":true`) {
		t.Fatalf("deleted thread: %d %s", len(calls), bodies[len(bodies)-1])
	}
}
