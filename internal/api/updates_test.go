package api

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/InkaNode/kuraka/internal/provision"
	"github.com/InkaNode/kuraka/internal/releases"
	"github.com/InkaNode/kuraka/internal/store"
	"github.com/InkaNode/kuraka/internal/version"
	"github.com/InkaNode/kuraka/patches"
)

type fakeGitHub struct {
	mu      sync.Mutex
	tags    map[string]string
	commits map[string]string
	urls    map[string]string
	hits    int
}

func (f *fakeGitHub) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.hits++
	repo := strings.TrimSuffix(strings.TrimPrefix(r.URL.Path, "/repos/"), "/releases/latest")
	tag, ok := f.tags[repo]
	if !ok {
		http.NotFound(w, r)
		return
	}
	_ = json.NewEncoder(w).Encode(map[string]string{"tag_name": tag, "target_commitish": f.commits[repo], "html_url": f.urls[repo]})
}

func (f *fakeGitHub) hitCount() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.hits
}

// updatesHarness has one provisioned helpdesk ("kuraka-acme-desk") and one
// connected by URL.
func updatesHarness(t *testing.T) (*harness, *fakeGitHub, string, int64, int64) {
	t.Helper()
	h := newHarness(t, true)
	gh := &fakeGitHub{
		tags:    map[string]string{stalwartRepo: "v1.0.3", kurakaRepo: "v99.0.0"},
		commits: map[string]string{kurakaRepo: strings.Repeat("a", 40)},
		urls:    map[string]string{kurakaRepo: "https://github.com/InkaNode/kuraka/releases/tag/v99.0.0"},
	}
	srv := httptest.NewServer(gh)
	t.Cleanup(srv.Close)
	h.s.releases = &releases.Client{BaseURL: srv.URL}
	dir := t.TempDir()
	h.s.cfg.UpdatesDir = dir
	h.s.cfg.StalwartVersion = "v1.0.2"
	tenant := h.tenant("Acme")
	ctx := context.Background()
	desk, err := h.st.CreateHelpdesk(ctx, store.Helpdesk{TenantID: tenant, Kind: "libredesk", Name: "desk.acme.test", URL: "http://kuraka-acme-desk:9000"})
	if err != nil {
		t.Fatal(err)
	}
	other, err := h.st.CreateHelpdesk(ctx, store.Helpdesk{TenantID: tenant, Kind: "libredesk", Name: "Other", URL: "http://desk.test"})
	if err != nil {
		t.Fatal(err)
	}
	return h, gh, dir, desk.ID, other.ID
}

type versionReply struct{ Latest, Current, State, Kind, Message, Supported string }

type kurakaReply struct {
	Latest, Current, Commit, URL, State, Kind, Message string
	LatestCommit                                       string `json:"latest_commit"`
}

type deskReply struct {
	ID               int64
	Name             string
	Current          string
	State            string
	Kind             string
	Message          string
	SettingsRequired bool `json:"settings_required"`
}

type libredeskReply struct {
	Latest    string
	Helpdesks []deskReply
}

type updatesReply struct {
	CheckedAt  *time.Time     `json:"checked_at"`
	Error      string         `json:"error"`
	UpdatesDir bool           `json:"updates_dir"`
	Stalwart   versionReply   `json:"stalwart"`
	Kuraka     kurakaReply    `json:"kuraka"`
	WebUI      versionReply   `json:"webui"`
	Libredesk  libredeskReply `json:"libredesk"`
}

func decodeUpdates(t *testing.T, b []byte) updatesReply {
	t.Helper()
	var v updatesReply
	if err := json.Unmarshal(b, &v); err != nil {
		t.Fatal(err)
	}
	return v
}

func TestUpdatesStatusAndCheck(t *testing.T) {
	h, gh, _, desk, _ := updatesHarness(t)
	// The first read checks GitHub, since nothing was checked since start.
	v := decodeUpdates(t, h.root.do("GET", "/updates", nil, 200))
	if !v.UpdatesDir || len(v.Libredesk.Helpdesks) != 1 || v.Stalwart.Current != "v1.0.2" {
		t.Fatalf("first read: %+v", v)
	}
	if d := v.Libredesk.Helpdesks[0]; d.ID != desk || d.Current != provision.LibredeskVersion || d.State != "available" || d.Kind != "patches" || !d.SettingsRequired {
		t.Fatalf("desk on first read: %+v", d)
	}
	if v.CheckedAt == nil || v.Error != "" || v.Libredesk.Latest != provision.LibredeskVersion || v.Libredesk.Helpdesks[0].State != "available" ||
		v.WebUI.Latest != patches.Upstream("stalwart-webui") || v.WebUI.Current != "" || v.WebUI.State != "available" || v.WebUI.Kind != "version" ||
		v.Stalwart.Latest != "v1.0.3" || v.Stalwart.State != "available" {
		t.Fatalf("after check: %+v", v)
	}
	// Within 30 seconds the cached result is returned.
	h.root.do("POST", "/updates/check", nil, 200)
	if n := gh.hitCount(); n != 2 {
		t.Fatalf("GitHub hits = %d, want 2", n)
	}
	h.s.updates.mu.Lock()
	h.s.updates.checkedAt = time.Now().Add(-time.Minute)
	h.s.updates.mu.Unlock()
	gh.mu.Lock()
	delete(gh.tags, kurakaRepo)
	gh.mu.Unlock()
	v = decodeUpdates(t, h.root.do("POST", "/updates/check", nil, 200))
	if n := gh.hitCount(); n != 4 {
		t.Fatalf("GitHub hits = %d, want 4", n)
	}
	if v.Error == "" || v.WebUI.Latest != patches.Upstream("stalwart-webui") || v.Kuraka.Latest != "v99.0.0" ||
		v.Kuraka.LatestCommit != strings.Repeat("a", 40) || v.Kuraka.URL != "https://github.com/InkaNode/kuraka/releases/tag/v99.0.0" ||
		!strings.Contains(v.Error, kurakaRepo) {
		t.Fatalf("failed check must keep the previous tag: %+v", v)
	}
	admin := h.admin(h.tenant("Second"), "admin@second.test")
	admin.do("GET", "/updates", nil, 403)
	admin.do("POST", "/updates/check", nil, 403)
	admin.do("POST", "/updates/stalwart", nil, 403)
	admin.do("POST", "/updates/kuraka", nil, 403)
}

func TestAddonUpdatesWaiting(t *testing.T) {
	h, gh, dir, _, _ := updatesHarness(t)
	gh.mu.Lock()
	gh.tags[stalwartRepo] = "v1.4.0"
	gh.mu.Unlock()
	v := decodeUpdates(t, h.root.do("POST", "/updates/check", nil, 200))
	if v.Stalwart.State != "waiting" || v.Stalwart.Supported != "1.3" ||
		v.Kuraka.State != "available" {
		t.Fatalf("waiting: %+v", v)
	}
	for _, tc := range []struct{ path, tag string }{
		{"/updates/stalwart", "v1.4.0"},
	} {
		body := h.root.do("POST", tc.path, nil, 409)
		assertCode(t, body, "conflict")
		got := object(t, body)["error"].(map[string]any)["message"]
		if want := "Waiting for a Kuraka update that supports " + tc.tag; got != want {
			t.Fatalf("%s: %v, want %s", tc.path, got, want)
		}
	}
	for _, name := range []string{"stalwart.json"} {
		if _, err := os.Stat(filepath.Join(dir, name)); !os.IsNotExist(err) {
			t.Fatalf("blocked update wrote %s: %v", name, err)
		}
	}
	// Disabling an addon does not bypass update compatibility.
	h.root.do("PUT", "/addons/stalwart", map[string]bool{"disabled": true}, 200)
	h.root.do("POST", "/updates/stalwart", nil, 409)
	h.root.do("POST", "/updates/kuraka", nil, 200)
}

func TestAddonCompatibilityStates(t *testing.T) {
	for _, status := range []string{"unknown", "current", "updating", "error"} {
		row := map[string]any{"state": status}
		addonCompatibility(row, "stalwart", "v99.0.0")
		if len(row) != 1 || row["state"] != status {
			t.Fatalf("%s: %v", status, row)
		}
	}
	for _, tc := range []struct{ component, tag string }{
		{"stalwart", "v1.0.99"},
	} {
		row := map[string]any{"state": "available"}
		addonCompatibility(row, tc.component, tc.tag)
		if len(row) != 1 || row["state"] != "available" {
			t.Fatalf("supported %s: %v", tc.component, row)
		}
	}
}

func TestUpdateWebUI(t *testing.T) {
	h, gh, _, _, _ := updatesHarness(t)
	h.root.do("POST", "/updates/webui", nil, 409)
	h.root.do("POST", "/updates/check", nil, 200)
	for key, value := range map[string]string{webuiSetting: gh.tags[kurakaRepo], webuiVersionSetting: "v2.1.3"} {
		if err := h.st.SetSetting(context.Background(), key, value); err != nil {
			t.Fatal(err)
		}
	}
	if v := decodeUpdates(t, h.root.do("GET", "/updates", nil, 200)); v.WebUI.Current != "v2.1.3" ||
		v.WebUI.Latest != patches.Upstream("stalwart-webui") || v.WebUI.State != "available" || v.WebUI.Kind != "version" {
		t.Fatalf("webui update under the same Kuraka tag: %+v", v.WebUI)
	}
	v := decodeUpdates(t, h.root.do("POST", "/updates/webui", nil, 200))
	if v.WebUI.Current != patches.Upstream("stalwart-webui") || v.WebUI.State != "current" {
		t.Fatalf("webui: %+v", v.WebUI)
	}
	h.sw.mu.Lock()
	n := h.sw.appsUpdated
	url := h.sw.webuiURL
	h.sw.mu.Unlock()
	if n != 1 {
		t.Fatalf("UpdateApps calls = %d", n)
	}
	if url != webuiURL {
		t.Fatalf("webui URL = %q, want %q", url, webuiURL)
	}
	if applied, err := h.st.GetSetting(context.Background(), webuiSetting); err != nil || applied != gh.tags[kurakaRepo] {
		t.Fatalf("applied = %q %v", applied, err)
	}
	// A release before 0.3.1 stored no version; it built v2.0.6.
	for key, value := range map[string]string{webuiSetting: "v0.3.0", webuiVersionSetting: ""} {
		if err := h.st.SetSetting(context.Background(), key, value); err != nil {
			t.Fatal(err)
		}
	}
	if v := decodeUpdates(t, h.root.do("GET", "/updates", nil, 200)); v.WebUI.Current != "v2.0.6" || v.WebUI.State != "available" {
		t.Fatalf("legacy webui: %+v", v.WebUI)
	}
}

func TestUpdateHelpdesk(t *testing.T) {
	h, _, dir, desk, other := updatesHarness(t)
	path := fmt.Sprintf("/helpdesks/%d/update", desk)
	h.root.do("POST", "/updates/check", nil, 200)
	assertCode(t, h.root.do("POST", fmt.Sprintf("/helpdesks/%d/update", other), nil, 422), "invalid_input")
	h.root.do("POST", "/helpdesks/999/update", nil, 404)

	v := decodeUpdates(t, h.root.do("POST", path, nil, 200))
	if v.Libredesk.Helpdesks[0].State != "updating" {
		t.Fatalf("state: %+v", v.Libredesk.Helpdesks[0])
	}
	request := filepath.Join(dir, "libredesk-kuraka-acme-desk.json")
	data, err := os.ReadFile(request)
	if err != nil {
		t.Fatal(err)
	}
	var got map[string]string
	if err := json.Unmarshal(data, &got); err != nil || len(got) != 3 || got["container"] != "kuraka-acme-desk" || got["tag"] != provision.LibredeskTag() ||
		got["version"] != provision.LibredeskVersion {
		t.Fatalf("request file: %s", data)
	}
	assertCode(t, h.root.do("POST", path, nil, 409), "conflict")

	result := filepath.Join(dir, "libredesk-kuraka-acme-desk.result.json")
	if err := os.Remove(request); err != nil {
		t.Fatal(err)
	}
	writeResult := func(body string) {
		t.Helper()
		if err := os.WriteFile(result, []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	writeResult(fmt.Sprintf(`{"tag":%q,"status":"error","message":"pull failed","at":"2026-11-04T10:00:00Z","current":%q}`, provision.LibredeskTag(), provision.LibredeskVersion))
	d := decodeUpdates(t, h.root.do("GET", "/updates", nil, 200)).Libredesk.Helpdesks[0]
	if d.State != "error" || d.Message != "pull failed" || d.Current != provision.LibredeskVersion {
		t.Fatalf("error result: %+v", d)
	}
	// A failed update can be retried.
	h.root.do("POST", path, nil, 200)
	if err := os.Remove(request); err != nil {
		t.Fatal(err)
	}
	writeResult(fmt.Sprintf(`{"tag":%q,"status":"ok","message":"","at":"2026-11-04T10:05:00Z","current":%q}`, provision.LibredeskTag(), provision.LibredeskTag()))
	d = decodeUpdates(t, h.root.do("GET", "/updates", nil, 200)).Libredesk.Helpdesks[0]
	if d.State != "available" || !d.SettingsRequired || d.Current != provision.LibredeskVersion {
		t.Fatalf("legacy same-tag result: %+v", d)
	}
	v = decodeUpdates(t, h.root.do("POST", path, nil, 200))
	if v.Libredesk.Helpdesks[0].State != "updating" {
		t.Fatalf("same-tag request: %+v", v.Libredesk.Helpdesks[0])
	}
	if sameTag, err := os.ReadFile(request); err != nil || string(sameTag) != string(data) {
		t.Fatalf("same-tag request file: %s, %v", sameTag, err)
	}
	if err := os.Remove(request); err != nil {
		t.Fatal(err)
	}
	writeResult(fmt.Sprintf(`{"tag":%q,"status":"ok","current":%q,"settings_version":2}`, provision.LibredeskTag(), provision.LibredeskTag()))
	d = decodeUpdates(t, h.root.do("GET", "/updates", nil, 200)).Libredesk.Helpdesks[0]
	if d.State != "current" || d.SettingsRequired || d.Current != provision.LibredeskVersion || d.Message != "" {
		t.Fatalf("settings applied: %+v", d)
	}
	h.root.do("POST", path, nil, 409) // nothing to update

	// sha-<commit> tags show the result's version; older tags start with it.
	sha := "sha-" + strings.Repeat("b", 40)
	for _, tc := range []struct{ current, version, shown, kind string }{
		{sha, provision.LibredeskVersion, provision.LibredeskVersion, "patches"},
		{sha, "", provision.LibredeskVersion, "patches"},
		{"v2.9.1-kuraka.0.3.0", "", "v2.9.1", "version"},
	} {
		writeResult(fmt.Sprintf(`{"tag":%q,"status":"ok","current":%q,"version":%q}`, tc.current, tc.current, tc.version))
		d = decodeUpdates(t, h.root.do("GET", "/updates", nil, 200)).Libredesk.Helpdesks[0]
		if d.State != "available" || d.Current != tc.shown || d.Kind != tc.kind {
			t.Fatalf("%+v: %+v", tc, d)
		}
	}

	h.s.cfg.UpdatesDir = ""
	assertCode(t, h.root.do("POST", path, nil, 409), "updates_disabled")
	if v := decodeUpdates(t, h.root.do("GET", "/updates", nil, 200)); v.UpdatesDir {
		t.Fatal("updates_dir must be false")
	}
}

func TestHelpdeskChannelSettingsReadiness(t *testing.T) {
	h, _, dir, desk, external := updatesHarness(t)
	ctx := context.Background()
	managed, err := h.st.GetHelpdesk(ctx, desk)
	if err != nil {
		t.Fatal(err)
	}
	other, err := h.st.GetHelpdesk(ctx, external)
	if err != nil {
		t.Fatal(err)
	}
	if err := h.s.channelSettingsError(other); err != nil {
		t.Fatal(err)
	}
	if e, ok := h.s.channelSettingsError(managed).(*apiError); !ok || e.code != "helpdesk_channel_settings" || e.params["state"] != "available" || e.params["helpdesk_id"] != fmt.Sprint(desk) {
		t.Fatalf("legacy helpdesk: %+v", e)
	}
	for _, row := range array(t, h.root.do("GET", "/helpdesks", nil, 200)) {
		if row["id"] == float64(desk) && row["channel_settings_update"] != "available" {
			t.Fatalf("helpdesk selection: %v", row)
		}
	}
	install := filepath.Join(dir, "install-acme.result.json")
	for _, tc := range []struct {
		status string
		ready  bool
	}{
		{"error", false},
		{"ok", true},
	} {
		body := fmt.Sprintf(`{"tag":%q,"status":%q,"settings_version":2}`, provision.LibredeskTag(), tc.status)
		if err := os.WriteFile(install, []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
		if err := h.s.channelSettingsError(managed); (err == nil) != tc.ready {
			t.Fatalf("%s install: %v", tc.status, err)
		}
	}
	_, status, _, required := h.s.deskUpdateState(deskContainer(managed))
	if status != "current" || required {
		t.Fatalf("new install: %s, settings required: %v", status, required)
	}
}

func TestUpdateStalwartNeedsWebUI(t *testing.T) {
	h, gh, _, _, _ := updatesHarness(t)
	gh.mu.Lock()
	gh.tags[stalwartRepo] = "v1.3.0"
	gh.mu.Unlock()
	h.root.do("POST", "/updates/check", nil, 200)
	for _, kv := range [][2]string{{webuiSetting, "v1.0.0"}, {webuiVersionSetting, "v2.2.0"}} {
		if err := h.st.SetSetting(context.Background(), kv[0], kv[1]); err != nil {
			t.Fatal(err)
		}
	}
	if body := h.root.do("POST", "/updates/stalwart", nil, 409); !strings.Contains(string(body), "web interface to 2.3") {
		t.Fatalf("old webui: %s", body)
	}
	if err := h.st.SetSetting(context.Background(), webuiVersionSetting, "v2.3.0"); err != nil {
		t.Fatal(err)
	}
	h.root.do("POST", "/updates/stalwart", nil, 200)
}

func TestUpdateStalwart(t *testing.T) {
	h, _, dir, _, _ := updatesHarness(t)
	h.root.do("POST", "/updates/stalwart", nil, 409) // latest unknown
	h.root.do("POST", "/updates/check", nil, 200)

	v := decodeUpdates(t, h.root.do("POST", "/updates/stalwart", nil, 200))
	if v.Stalwart.State != "updating" || v.Stalwart.Current != "v1.0.2" {
		t.Fatalf("state: %+v", v.Stalwart)
	}
	request := filepath.Join(dir, "stalwart.json")
	data, err := os.ReadFile(request)
	if err != nil {
		t.Fatal(err)
	}
	var got map[string]string
	if err := json.Unmarshal(data, &got); err != nil || len(got) != 1 || got["tag"] != "v1.0.3" {
		t.Fatalf("request file: %s", data)
	}
	assertCode(t, h.root.do("POST", "/updates/stalwart", nil, 409), "conflict")

	result := filepath.Join(dir, "stalwart.result.json")
	if err := os.Remove(request); err != nil {
		t.Fatal(err)
	}
	writeResult := func(body string) {
		t.Helper()
		if err := os.WriteFile(result, []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	writeResult(`{"tag":"v1.0.3","status":"error","message":"pull failed","at":"2026-11-04T10:00:00Z","current":"v1.0.2"}`)
	s := decodeUpdates(t, h.root.do("GET", "/updates", nil, 200)).Stalwart
	if s.State != "error" || s.Message != "pull failed" || s.Current != "v1.0.2" {
		t.Fatalf("error result: %+v", s)
	}
	// A failed update can be retried.
	h.root.do("POST", "/updates/stalwart", nil, 200)
	if err := os.Remove(request); err != nil {
		t.Fatal(err)
	}
	writeResult(`{"tag":"v1.0.3","status":"ok","message":"","at":"2026-11-04T10:05:00Z","current":"v1.0.3"}`)
	s = decodeUpdates(t, h.root.do("GET", "/updates", nil, 200)).Stalwart
	if s.State != "current" || s.Current != "v1.0.3" || s.Message != "" {
		t.Fatalf("ok result: %+v", s)
	}
	h.root.do("POST", "/updates/stalwart", nil, 409) // nothing to update

	h.s.cfg.UpdatesDir = ""
	assertCode(t, h.root.do("POST", "/updates/stalwart", nil, 409), "updates_disabled")
	if s := decodeUpdates(t, h.root.do("GET", "/updates", nil, 200)).Stalwart; s.Current != "v1.0.2" || s.State != "available" {
		t.Fatalf("without updates dir: %+v", s)
	}
}

func TestKurakaStates(t *testing.T) {
	h, _, dir, _, _ := updatesHarness(t)
	oldCommit := version.Commit
	version.Commit = strings.Repeat("b", 40)
	t.Cleanup(func() { version.Commit = oldCommit })
	current := "v" + version.Version
	latestCommit := strings.Repeat("a", 40)
	for _, tc := range []struct {
		name, tag, commit, result, wantState, wantKind string
		pending, disabled                              bool
	}{
		{name: "unknown", wantState: "unknown"},
		{name: "version", tag: "v99.0.0", commit: latestCommit, wantState: "available", wantKind: "version"},
		{name: "commits", tag: current, commit: latestCommit, wantState: "available", wantKind: "commits"},
		{name: "current", tag: current, commit: version.Commit, wantState: "current"},
		{name: "no latest commit", tag: current, wantState: "current"},
		{name: "error", tag: current, commit: latestCommit, result: "error", wantState: "error"},
		{name: "other tag error", tag: current, commit: latestCommit, result: "other tag", wantState: "available", wantKind: "commits"},
		{name: "other commit error", tag: current, commit: latestCommit, result: "other commit", wantState: "available", wantKind: "commits"},
		{name: "ok does not replace build", tag: "v99.0.0", commit: latestCommit, result: "ok", wantState: "available", wantKind: "version"},
		{name: "malformed result", tag: current, commit: latestCommit, result: "malformed", wantState: "available", wantKind: "commits"},
		{name: "updating before error", tag: current, commit: latestCommit, result: "error", pending: true, wantState: "updating"},
		{name: "updating before unknown", pending: true, wantState: "updating"},
		{name: "disabled ignores files", tag: current, commit: latestCommit, result: "error", pending: true, disabled: true, wantState: "available", wantKind: "commits"},
		{name: "disabled unknown", disabled: true, wantState: "unknown"},
		{name: "disabled current", tag: current, commit: version.Commit, disabled: true, wantState: "current"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			h.s.cfg.UpdatesDir = dir
			h.s.updates.mu.Lock()
			h.s.updates.kuraka = releases.Release{Tag: tc.tag, Commit: tc.commit, URL: "https://github.com/InkaNode/kuraka"}
			// Checked already, so the read below does not ask GitHub again.
			h.s.updates.checkedAt = time.Now()
			h.s.updates.mu.Unlock()
			for _, name := range []string{"kuraka.json", "kuraka.result.json"} {
				if err := os.Remove(filepath.Join(dir, name)); err != nil && !os.IsNotExist(err) {
					t.Fatal(err)
				}
			}
			if tc.result != "" {
				result := updateResult{Tag: tc.tag, Commit: tc.commit, Status: "error", Message: strings.Repeat("x", 301), Current: "v99.0.0"}
				switch tc.result {
				case "other tag":
					result.Tag = "v98.0.0"
				case "other commit":
					result.Commit = version.Commit
				case "ok":
					result.Status = "ok"
				}
				data, err := json.Marshal(result)
				if err != nil {
					t.Fatal(err)
				}
				if tc.result == "malformed" {
					data = []byte(`{"status":"error"`)
				}
				if err := os.WriteFile(filepath.Join(dir, "kuraka.result.json"), data, 0o600); err != nil {
					t.Fatal(err)
				}
			}
			if tc.pending {
				if err := os.WriteFile(filepath.Join(dir, "kuraka.json"), []byte(`{}`), 0o600); err != nil {
					t.Fatal(err)
				}
			}
			if tc.disabled {
				h.s.cfg.UpdatesDir = ""
			}
			body := h.root.do("GET", "/updates", nil, 200)
			got := decodeUpdates(t, body).Kuraka
			if got.State != tc.wantState || got.Kind != tc.wantKind || got.Current != current || got.Commit != version.Commit ||
				got.Latest != tc.tag || got.LatestCommit != tc.commit || got.URL != "https://github.com/InkaNode/kuraka" {
				t.Fatalf("kuraka: %+v", got)
			}
			row := object(t, body)["kuraka"].(map[string]any)
			_, hasKind := row["kind"]
			_, hasMessage := row["message"]
			if hasKind != (tc.wantState == "available") || hasMessage != (tc.wantState == "error") {
				t.Fatalf("conditional fields: %v", row)
			}
			if tc.wantState == "error" && got.Message != strings.Repeat("x", 300) {
				t.Fatalf("message: %q", got.Message)
			}
		})
	}
	version.Commit = ""
	if status, _ := h.s.kurakaState(releases.Release{Tag: current, Commit: latestCommit}); status != "current" {
		t.Fatalf("unknown build commit: %s", status)
	}
}

func TestUpdateKuraka(t *testing.T) {
	h, _, dir, _, _ := updatesHarness(t)
	assertCode(t, h.root.do("POST", "/updates/kuraka", nil, 409), "conflict")
	h.root.do("POST", "/updates/check", nil, 200)
	v := decodeUpdates(t, h.root.do("POST", "/updates/kuraka", nil, 200))
	if v.Kuraka.State != "updating" || v.Kuraka.Current != "v"+version.Version {
		t.Fatalf("state: %+v", v.Kuraka)
	}
	request := filepath.Join(dir, "kuraka.json")
	data, err := os.ReadFile(request)
	if err != nil {
		t.Fatal(err)
	}
	var got map[string]string
	if err := json.Unmarshal(data, &got); err != nil || len(got) != 2 || got["tag"] != "v99.0.0" || got["commit"] != strings.Repeat("a", 40) {
		t.Fatalf("request file: %s", data)
	}
	body := h.root.do("POST", "/updates/kuraka", nil, 409)
	assertCode(t, body, "conflict")
	if !strings.Contains(string(body), "Kuraka update already in progress") {
		t.Fatalf("conflict: %s", body)
	}
	if err := os.Remove(request); err != nil {
		t.Fatal(err)
	}
	result, err := json.Marshal(updateResult{Tag: "v99.0.0", Commit: strings.Repeat("a", 40), Status: "error", Message: "pull failed"})
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "kuraka.result.json"), result, 0o600); err != nil {
		t.Fatal(err)
	}
	// A failed attempt can be retried with the same tag and commit.
	h.root.do("POST", "/updates/kuraka", nil, 200)
	if err := os.Remove(request); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(filepath.Join(dir, "kuraka.result.json")); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		tag, commit string
		status      int
		message     string
	}{
		{"", "", 409, "No Kuraka update available"},
		{"v" + version.Version, version.Commit, 409, "No Kuraka update available"},
		{"v99.0.0", "", 409, "Latest release has no commit"},
		{"v99.0.0+build", strings.Repeat("a", 40), 422, "release tag"},
		{"v99.0.0-rc.1", strings.Repeat("a", 40), 200, ""},
	} {
		h.s.updates.mu.Lock()
		h.s.updates.kuraka = releases.Release{Tag: tc.tag, Commit: tc.commit}
		h.s.updates.mu.Unlock()
		body := h.root.do("POST", "/updates/kuraka", nil, tc.status)
		if tc.message != "" && !strings.Contains(string(body), tc.message) {
			t.Fatalf("response: %s", body)
		}
		if tc.status != 200 {
			if _, err := os.Stat(request); !os.IsNotExist(err) {
				t.Fatalf("rejected request wrote a file: %v", err)
			}
		}
	}
	h.s.cfg.UpdatesDir = ""
	assertCode(t, h.root.do("POST", "/updates/kuraka", nil, 409), "updates_disabled")
}
