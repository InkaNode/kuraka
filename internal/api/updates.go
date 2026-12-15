package api

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/InkaNode/kuraka/internal/addons"
	"github.com/InkaNode/kuraka/internal/provision"
	"github.com/InkaNode/kuraka/internal/releases"
	"github.com/InkaNode/kuraka/internal/store"
	"github.com/InkaNode/kuraka/internal/version"
	"github.com/InkaNode/kuraka/patches"
)

const (
	stalwartRepo = "stalwartlabs/stalwart"
	kurakaRepo   = "InkaNode/kuraka"
	webuiSetting = "webui_applied"
	// The upstream version of the applied web interface.
	webuiVersionSetting = "webui_version"
	// Keep in sync with WEBUI_URL in deploy/setup.sh.
	webuiURL = "https://github.com/InkaNode/kuraka/releases/latest/download/stalwart-webui.zip"
)

var deskHost = regexp.MustCompile(`^kuraka-[a-z0-9-]+-desk$`)
var stableTag = regexp.MustCompile(`^v[0-9]+\.[0-9]+\.[0-9]+$`)

// deskTag is a patched Libredesk image tag: sha-<commit> (see
// provision.LibredeskTag) or, before 0.3.1, <upstream>-kuraka.<version>.
var deskTag = regexp.MustCompile(`^(sha-[0-9a-f]{40}|v[0-9]+\.[0-9]+\.[0-9]+-kuraka\.[0-9]+\.[0-9]+\.[0-9]+(-[0-9A-Za-z.-]+)?)$`)
var kurakaTag = regexp.MustCompile(`^v[0-9]+\.[0-9]+\.[0-9]+(-[0-9A-Za-z.-]+)?$`)

// updateState caches the latest release tags read from GitHub.
type updateState struct {
	checkMu   sync.Mutex // serializes checks
	requestMu sync.Mutex // serializes update requests written to the host
	mu        sync.Mutex // guards the fields below
	checkedAt time.Time
	stalwart  string
	kuraka    releases.Release
	err       string
}

func (s *Server) updateRoutes(route func(string, string, bool, bool, endpoint)) {
	route("GET /api/v1/updates", "update.list", false, true, s.updatesStatus)
	route("POST /api/v1/updates/check", "update.check", false, true, s.checkUpdatesNow)
	route("POST /api/v1/updates/webui", "update.webui", false, true, s.updateWebUI)
	route("POST /api/v1/updates/stalwart", "update.stalwart", false, true, s.updateStalwart)
	route("POST /api/v1/updates/kuraka", "update.kuraka", false, true, s.updateKuraka)
	route("POST /api/v1/helpdesks/{id}/update", "helpdesk.update", false, true, s.updateHelpdesk)
	route("GET /api/v1/helpdesks/{id}/install", "helpdesk.install", false, true, s.installStatus)
}

// StartUpdateChecks reads GitHub releases a minute after start and then
// daily. The returned channel is closed when the loop has stopped.
func (s *Server) StartUpdateChecks(ctx context.Context) <-chan struct{} {
	if err := s.writeMaintenancePage(ctx); err != nil {
		s.log.Warn("maintenance page render failed", "error", err)
	}
	done := make(chan struct{})
	go func() {
		defer close(done)
		timer := time.NewTimer(time.Minute)
		defer timer.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-timer.C:
			}
			s.checkUpdates(ctx)
			timer.Reset(24 * time.Hour)
		}
	}()
	return done
}

// checkUpdates refreshes the cached tags, at most once every 30 seconds. A
// failed lookup keeps the previous tag.
func (s *Server) checkUpdates(ctx context.Context) {
	u := &s.updates
	u.checkMu.Lock()
	defer u.checkMu.Unlock()
	u.mu.Lock()
	recent := !u.checkedAt.IsZero() && s.now().Sub(u.checkedAt) < 30*time.Second
	u.mu.Unlock()
	if recent {
		return
	}
	stalwart, stalwartErr := s.releases.Latest(ctx, stalwartRepo)
	kuraka, kurakaErr := s.releases.LatestRelease(ctx, kurakaRepo)
	if ctx.Err() != nil {
		return
	}
	err := errors.Join(stalwartErr, kurakaErr)
	if err != nil {
		s.log.Warn("update check failed", "error", err)
	}
	u.mu.Lock()
	defer u.mu.Unlock()
	u.checkedAt, u.err = s.now(), ""
	if err != nil {
		u.err = err.Error()
	}
	if stalwartErr == nil {
		u.stalwart = stalwart
	}
	if kurakaErr == nil {
		u.kuraka = kuraka
	}
}

func versionState(current, latest string) string {
	switch {
	case latest == "":
		return "unknown"
	case current == latest:
		return "current"
	}
	return "available"
}

// updateKind tells a new upstream version from new Kuraka patches on the same
// one, for builds Kuraka patches.
func updateKind(row map[string]any, current, latest string) {
	if row["state"] == "available" {
		row["kind"] = "version"
		if current == latest {
			row["kind"] = "patches"
		}
	}
}

func addonCompatibility(row map[string]any, component, latest string) {
	if row["state"] == "available" && !addons.Allows(component, latest) {
		row["state"] = "waiting"
		row["supported"] = addons.Supported[component]
	}
}

// deskContainer returns the container of a helpdesk provisioned by Kuraka,
// or "" for helpdesks connected by URL.
func deskContainer(h store.Helpdesk) string {
	u, err := url.Parse(h.URL)
	if err != nil || !deskHost.MatchString(u.Hostname()) {
		return ""
	}
	return u.Hostname()
}

// deskURL is the public address of a helpdesk provisioned by Kuraka.
func deskURL(h store.Helpdesk) string { return "https://" + h.Name }

// updateResult is written by deploy/apply-updates.sh. Current is the tag the
// compose project runs after the attempt and Version its upstream version
// (Libredesk only).
type updateResult struct {
	Tag             string `json:"tag"`
	Commit          string `json:"commit"`
	Status          string `json:"status"`
	Message         string `json:"message"`
	At              string `json:"at"`
	Current         string `json:"current"`
	Version         string `json:"version"`
	SettingsVersion int    `json:"settings_version"`
}

// latestTags returns the versions to offer. Libredesk and the web interface
// are built by Kuraka releases with patches/<app>, so they follow Kuraka: the
// web interface is the latest Kuraka release tag.
func (s *Server) latestTags() (libredesk, webui, stalwart string) {
	s.updates.mu.Lock()
	defer s.updates.mu.Unlock()
	return provision.LibredeskTag(), s.updates.kuraka.Tag, s.updates.stalwart
}

func (s *Server) versionResult(name string) (result updateResult) {
	if s.cfg.UpdatesDir == "" {
		return result
	}
	if f, err := os.Open(filepath.Join(s.cfg.UpdatesDir, name+".result.json")); err == nil {
		err = json.NewDecoder(io.LimitReader(f, 64<<10)).Decode(&result)
		f.Close()
		if err != nil || !stableTag.MatchString(result.Tag) && !deskTag.MatchString(result.Tag) {
			result = updateResult{}
		}
	}
	return result
}

// requestVersion combines the last host result with any pending request.
func (s *Server) requestVersion(name, tag, upstream, latest string, result updateResult) (shown, status, message string) {
	current := tag
	shown = upstream
	switch {
	case stableTag.MatchString(result.Current) || deskTag.MatchString(result.Current):
		current, shown = result.Current, result.Version
	case result.Status == "ok":
		current, shown = result.Tag, result.Version
	}
	if !stableTag.MatchString(shown) {
		// Stalwart tags and Libredesk tags before 0.3.1 start with the version.
		if shown, _, _ = strings.Cut(current, "-kuraka."); !stableTag.MatchString(shown) {
			shown = upstream
		}
	}
	if s.cfg.UpdatesDir != "" {
		if _, err := os.Stat(filepath.Join(s.cfg.UpdatesDir, name+".json")); err == nil {
			return shown, "updating", ""
		}
	}
	if result.Status == "error" && result.Tag == latest {
		message = result.Message
		if len(message) > 300 {
			message = message[:300]
		}
		return shown, "error", message
	}
	return shown, versionState(current, latest), ""
}

// deskSettingsVersion is DESK_SETTINGS_VERSION of deploy/apply-updates.sh: 1
// attests the WhatsApp and Meta URLs, 2 adds the social relay's.
const deskSettingsVersion = 2

func (s *Server) deskUpdateState(container string) (shown, status, message string, settingsRequired bool) {
	name := "libredesk-" + container
	result := s.versionResult(name)
	installed := s.versionResult("install-" + strings.TrimSuffix(strings.TrimPrefix(container, "kuraka-"), "-desk"))
	settingsRequired = s.cfg.UpdatesDir != "" && result.SettingsVersion < deskSettingsVersion && !(installed.Status == "ok" && installed.SettingsVersion >= deskSettingsVersion)
	tag := ""
	if installed.Status == "ok" {
		tag = installed.Tag
	}
	shown, status, message = s.requestVersion(name, tag, provision.LibredeskVersion, provision.LibredeskTag(), result)
	if settingsRequired && status == "current" {
		status = "available"
	}
	return shown, status, message, settingsRequired
}

func (s *Server) channelSettingsError(h store.Helpdesk) error {
	container := deskContainer(h)
	if container == "" || s.cfg.UpdatesDir == "" {
		return nil
	}
	_, status, _, required := s.deskUpdateState(container)
	if !required {
		return nil
	}
	return &apiError{status: 409, code: "helpdesk_channel_settings", message: "The helpdesk needs a channel settings update", params: map[string]string{
		"helpdesk_id": strconv.FormatInt(h.ID, 10), "state": status,
	}}
}

func (s *Server) kurakaState(latest releases.Release) (status, message string) {
	if s.cfg.UpdatesDir != "" {
		base := filepath.Join(s.cfg.UpdatesDir, "kuraka")
		if _, err := os.Stat(base + ".json"); err == nil {
			return "updating", ""
		}
		var result updateResult
		if f, err := os.Open(base + ".result.json"); err == nil {
			err = json.NewDecoder(io.LimitReader(f, 64<<10)).Decode(&result)
			f.Close()
			if err == nil && result.Status == "error" && result.Tag == latest.Tag && result.Commit == latest.Commit {
				message = result.Message
				if len(message) > 300 {
					message = message[:300]
				}
				return "error", message
			}
		}
	}
	status = versionState("v"+version.Version, latest.Tag)
	if status == "current" && version.Commit != "" && latest.Commit != "" && version.Commit != latest.Commit {
		status = "available"
	}
	return status, ""
}

func (s *Server) updatesBody(ctx context.Context) (any, error) {
	s.updates.mu.Lock()
	checkedAt, checkErr, kuraka := s.updates.checkedAt, s.updates.err, s.updates.kuraka
	s.updates.mu.Unlock()
	_, webui, stalwart := s.latestTags()
	applied, err := s.st.GetSetting(ctx, webuiSetting)
	if err != nil {
		return nil, err
	}
	appliedVersion, err := s.st.GetSetting(ctx, webuiVersionSetting)
	if err != nil {
		return nil, err
	}
	// Releases before 0.3.1 stored no version; they built v2.0.6.
	if applied != "" && appliedVersion == "" {
		appliedVersion = "v2.0.6"
	}
	// frugal: the upstream is this build's; a newer Kuraka release may use a newer one.
	webuiVersion := ""
	if webui != "" {
		webuiVersion = patches.Upstream("stalwart-webui")
	}
	rows, err := s.st.ListHelpdesks(ctx, nil)
	if err != nil {
		return nil, err
	}
	webuiPatches, err := patches.Series("stalwart-webui")
	if err != nil {
		return nil, err
	}
	deskPatches, err := patches.Series("libredesk")
	if err != nil {
		return nil, err
	}
	desks := make([]any, 0, len(rows))
	for _, h := range rows {
		container := deskContainer(h)
		if container == "" {
			continue
		}
		// Without a result the installed tag is unknown, so an update is offered.
		current, status, message, settingsRequired := s.deskUpdateState(container)
		row := map[string]any{"id": h.ID, "name": h.Name, "current": current, "state": status}
		updateKind(row, current, provision.LibredeskVersion)
		if settingsRequired {
			row["settings_required"] = true
		}
		if message != "" {
			row["message"] = message
		}
		desks = append(desks, row)
	}
	current, status, message := s.requestVersion("stalwart", s.cfg.StalwartVersion, s.cfg.StalwartVersion, stalwart, s.versionResult("stalwart"))
	server := map[string]any{"latest": stalwart, "current": current, "state": status}
	addonCompatibility(server, "stalwart", stalwart)
	if message != "" {
		server["message"] = message
	}
	status, message = s.kurakaState(kuraka)
	self := map[string]any{
		"current":       "v" + version.Version,
		"commit":        version.Commit,
		"latest":        kuraka.Tag,
		"latest_commit": kuraka.Commit,
		"url":           kuraka.URL,
		"state":         status,
	}
	if status == "available" {
		self["kind"] = "version"
		if kuraka.Tag == "v"+version.Version {
			self["kind"] = "commits"
		}
	}
	if status == "error" {
		self["message"] = message
	}
	webuiState := versionState(applied, webui)
	if webuiState == "current" {
		// Kuraka can publish a new WebUI under the same release tag.
		webuiState = versionState(appliedVersion, webuiVersion)
	}
	web := map[string]any{"latest": webuiVersion, "current": appliedVersion, "state": webuiState, "patches": webuiPatches}
	updateKind(web, appliedVersion, webuiVersion)
	out := map[string]any{
		"checked_at":  nil,
		"updates_dir": s.cfg.UpdatesDir != "",
		"stalwart":    server,
		"kuraka":      self,
		"webui":       web,
		"libredesk":   map[string]any{"latest": provision.LibredeskVersion, "helpdesks": desks, "patches": deskPatches},
	}
	if !checkedAt.IsZero() {
		out["checked_at"] = checkedAt
	}
	if checkErr != "" {
		out["error"] = checkErr
	}
	return out, nil
}

// updatesStatus checks right away when nothing was checked since start, so the
// latest versions show without waiting for the first scheduled check.
func (s *Server) updatesStatus(_ http.ResponseWriter, r *http.Request) (any, error) {
	s.updates.mu.Lock()
	never := s.updates.checkedAt.IsZero()
	s.updates.mu.Unlock()
	if never {
		s.checkUpdates(r.Context())
	}
	return s.updatesBody(r.Context())
}

func (s *Server) checkUpdatesNow(_ http.ResponseWriter, r *http.Request) (any, error) {
	s.checkUpdates(r.Context())
	return s.updatesBody(r.Context())
}

// updateWebUI points Stalwart's web interface to Kuraka's patched build,
// which always serves the latest Kuraka release, and makes Stalwart download
// it again.
func (s *Server) updateWebUI(_ http.ResponseWriter, r *http.Request) (any, error) {
	_, latest, _ := s.latestTags()
	if latest == "" {
		return nil, conflict("Latest release unknown; check for updates first")
	}
	state(r).detail = latest
	if err := s.sw.SetWebUIURL(r.Context(), webuiURL); err != nil {
		return nil, upstream(err)
	}
	if err := s.sw.UpdateApps(r.Context()); err != nil {
		return nil, upstream(err)
	}
	if err := s.st.SetSetting(r.Context(), webuiSetting, latest); err != nil {
		return nil, err
	}
	if err := s.st.SetSetting(r.Context(), webuiVersionSetting, patches.Upstream("stalwart-webui")); err != nil {
		return nil, err
	}
	return s.updatesBody(r.Context())
}

// updateHelpdesk leaves a request for deploy/apply-updates.sh, which runs as
// root on the host. Kuraka only writes the container name, the tag and its
// upstream version; the host validates them and finds the compose directory
// from Docker labels.
func (s *Server) updateHelpdesk(_ http.ResponseWriter, r *http.Request) (any, error) {
	id, err := pathID(r)
	if err != nil {
		return nil, err
	}
	h, err := s.st.GetHelpdesk(r.Context(), id)
	if err != nil {
		return nil, err
	}
	state(r).tenant = &h.TenantID
	container := deskContainer(h)
	if container == "" {
		return nil, invalid("helpdesk: not provisioned by Kuraka")
	}
	if s.cfg.UpdatesDir == "" {
		return nil, &apiError{status: 409, code: "updates_disabled", message: "KURAKA_UPDATES_DIR is not set"}
	}
	latest, _, _ := s.latestTags()
	s.updates.requestMu.Lock()
	defer s.updates.requestMu.Unlock()
	// A failed attempt can be retried; it is reported as "error".
	switch _, status, _, _ := s.deskUpdateState(container); status {
	case "updating":
		return nil, conflict("Helpdesk update already in progress")
	case "available", "error":
	default:
		return nil, conflict("No helpdesk update available")
	}
	state(r).detail = latest
	if !deskTag.MatchString(latest) && !stableTag.MatchString(latest) {
		return nil, invalid("release tag")
	}
	data, err := json.Marshal(map[string]string{"container": container, "tag": latest, "version": provision.LibredeskVersion})
	if err != nil {
		return nil, err
	}
	if err := writeFileAtomic(filepath.Join(s.cfg.UpdatesDir, "libredesk-"+container+".json"), data); err != nil {
		return nil, err
	}
	return s.updatesBody(r.Context())
}

// updateStalwart leaves a request for deploy/apply-updates.sh. Kuraka only
// writes the tag; the host validates it and updates its own compose project.
func (s *Server) updateStalwart(_ http.ResponseWriter, r *http.Request) (any, error) {
	if s.cfg.UpdatesDir == "" {
		return nil, &apiError{status: 409, code: "updates_disabled", message: "KURAKA_UPDATES_DIR is not set"}
	}
	_, _, latest := s.latestTags()
	s.updates.requestMu.Lock()
	defer s.updates.requestMu.Unlock()
	switch _, status, _ := s.requestVersion("stalwart", s.cfg.StalwartVersion, s.cfg.StalwartVersion, latest, s.versionResult("stalwart")); status {
	case "updating":
		return nil, conflict("Stalwart update already in progress")
	case "available", "error":
	default:
		return nil, conflict("No Stalwart update available")
	}
	state(r).detail = latest
	if !addons.Allows("stalwart", latest) {
		return nil, conflict("Waiting for a Kuraka update that supports " + latest)
	}
	webui, err := s.st.GetSetting(r.Context(), webuiVersionSetting)
	if err != nil {
		return nil, err
	}
	if applied, err := s.st.GetSetting(r.Context(), webuiSetting); err != nil {
		return nil, err
	} else if applied != "" && webui == "" {
		webui = "v2.0.6" // releases before 0.3.1 stored no version
	}
	if need := addons.WebUINeeded(latest, webui); need != "" {
		return nil, conflict("Update the web interface to " + need + " before Stalwart " + latest)
	}
	if !stableTag.MatchString(latest) {
		return nil, invalid("release tag")
	}
	data, err := json.Marshal(map[string]string{"tag": latest})
	if err != nil {
		return nil, err
	}
	if err := writeFileAtomic(filepath.Join(s.cfg.UpdatesDir, "stalwart.json"), data); err != nil {
		return nil, err
	}
	return s.updatesBody(r.Context())
}

// updateKuraka leaves the release tag and immutable commit for the host timer.
func (s *Server) updateKuraka(_ http.ResponseWriter, r *http.Request) (any, error) {
	if s.cfg.UpdatesDir == "" {
		return nil, &apiError{status: 409, code: "updates_disabled", message: "KURAKA_UPDATES_DIR is not set"}
	}
	s.updates.requestMu.Lock()
	defer s.updates.requestMu.Unlock()
	s.updates.mu.Lock()
	latest := s.updates.kuraka
	s.updates.mu.Unlock()
	switch status, _ := s.kurakaState(latest); status {
	case "updating":
		return nil, conflict("Kuraka update already in progress")
	case "available", "error":
	default:
		return nil, conflict("No Kuraka update available")
	}
	if latest.Commit == "" {
		return nil, conflict("Latest release has no commit")
	}
	if !kurakaTag.MatchString(latest.Tag) {
		return nil, invalid("release tag")
	}
	state(r).detail = latest.Tag + " " + latest.Commit[:7]
	data, err := json.Marshal(map[string]string{"tag": latest.Tag, "commit": latest.Commit})
	if err != nil {
		return nil, err
	}
	if err := writeFileAtomic(filepath.Join(s.cfg.UpdatesDir, "kuraka.json"), data); err != nil {
		return nil, err
	}
	return s.updatesBody(r.Context())
}

// writeFileAtomic keeps readers from seeing a partial file.
func writeFileAtomic(path string, data []byte) error {
	f, err := os.CreateTemp(filepath.Dir(path), ".tmp-*")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	if _, err := f.Write(data); err != nil {
		f.Close()
		return err
	}
	if err := f.Close(); err != nil {
		return err
	}
	return os.Rename(f.Name(), path)
}
