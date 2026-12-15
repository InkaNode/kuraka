package api

import (
	"context"
	"errors"
	"fmt"
	"net/http/httptest"
	"regexp"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/InkaNode/kuraka/internal/auth"
	"github.com/InkaNode/kuraka/internal/libredesk"
	"github.com/InkaNode/kuraka/internal/rizamo"
	"github.com/InkaNode/kuraka/internal/store"
)

// fakeSocial is what a fake helpdesk made of social inboxes. lost drops that
// many answers after making the inbox; refuse answers with a refusal.
type fakeSocial struct {
	ids    map[string]int64
	made   []libredesk.SocialInbox
	lost   int
	refuse bool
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

// socialKindsOf writes an account's kinds as "kind:available:reason".
func socialKindsOf(account map[string]any) string {
	var out []string
	for _, k := range account["kinds"].([]any) {
		k := k.(map[string]any)
		out = append(out, fmt.Sprintf("%v:%v:%v", k["kind"], k["available"], k["reason"]))
	}
	return strings.Join(out, " ")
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
	if list := array(t, ca.do("GET", base+"/inboxes", nil, 200)); len(list) != 0 {
		t.Fatalf("unconfigured list: %v", list)
	}
	assertCode(t, create(ca, base, "acc_ig", "comment", ha, 409), "rizamo_not_configured")
	h.root.do("PUT", "/rizamo", map[string]string{"api_key": "rz_live_good"}, 200)

	// New logins: every network but X and Pinterest; Instagram through Facebook.
	for network, login := range map[string]string{"google": "google", "telegram": "telegram", "instagram": "facebook", "bluesky": "bluesky"} {
		if got := object(t, ca.do("POST", base+"/connect", map[string]string{"network": network}, 200)); got["url"] != "https://app.rizamo.test/link/prof_1" || rz.network != login || rz.connection != "" {
			t.Fatalf("connect %s: %v %q", network, got, rz.network)
		}
	}
	ca.do("POST", base+"/connect", map[string]string{"network": "x"}, 422)
	ca.do("POST", base+"/connect", map[string]string{"network": "pinterest"}, 422)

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
	list := array(t, ca.do("GET", base+"/inboxes", nil, 200))
	if len(list) != 6 || list[0]["id"] != "acc_ig" || list[0]["profile_id"] != nil {
		t.Fatalf("own accounts: %v", list)
	}
	for id, want := range map[string]string{"acc_ig": "comment:true:", "acc_g": "review:true:", "acc_bsky": "comment:true: dm:true:",
		"acc_li": "comment:false:capability", "acc_tg": "comment:false:disconnected", "acc_th": "comment:false:billing"} {
		if got := socialKindsOf(socialAccountIn(t, list, id)); got != want {
			t.Fatalf("%s kinds: %q", id, got)
		}
	}
	if ig, g, tg := socialAccountIn(t, list, "acc_ig"), socialAccountIn(t, list, "acc_g"), socialAccountIn(t, list, "acc_tg"); ig["messages_off"] != true || ig["can_reconnect"] != true ||
		g["reconnect_by"] != "2027-01-01T00:00:00Z" || tg["bot_replies"] != true || ig["bot_replies"] != false || ig["meta_inbox"] != nil {
		t.Fatalf("account fields: %v %v %v", ig, g, tg)
	}
	if all := array(t, h.root.do("GET", base+"/inboxes", nil, 200)); len(all) != 7 || socialAccountIn(t, all, "acc_other")["profile_name"] != "Default" {
		t.Fatalf("superadmin accounts: %v", all)
	}

	// Reconnecting renews the account's own login.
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
	assertCode(t, create(ca, base, "acc_ig", "mention", ha, 422), "invalid_input")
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
	if all := array(t, h.root.do("GET", baseB+"/inboxes", nil, 200)); slices.ContainsFunc(all, func(a map[string]any) bool { return a["id"] == "acc_ig" }) {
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

	list = array(t, ca.do("GET", base+"/inboxes", nil, 200))
	ig := socialAccountIn(t, list, "acc_ig")
	if socialKindsOf(ig) != "comment:false:exists" || len(ig["inboxes"].([]any)) != 1 || ig["meta_inbox"].(map[string]any)["name"] != "IG DM" {
		t.Fatalf("listed: %v", ig)
	}

	// An account Rizamo lost still shows its inboxes.
	rz.accounts = slices.DeleteFunc(rz.accounts, func(a rizamo.Account) bool { return a.ID == "acc_g" })
	if g := socialAccountIn(t, array(t, ca.do("GET", base+"/inboxes", nil, 200)), "acc_g"); g["status"] != "missing" || len(g["inboxes"].([]any)) != 1 {
		t.Fatalf("missing account: %v", g)
	}

	// Deleting: a failed Libredesk call keeps the inbox working.
	path := fmt.Sprintf("%s/inboxes/%v", base, got["id"])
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
