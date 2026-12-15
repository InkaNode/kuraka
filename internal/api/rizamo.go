package api

// Instagram and Facebook Messenger through Rizamo: the superadmin's
// integration (API key and webhook) and each domain's linked accounts.

import (
	"cmp"
	"context"
	"crypto/rand"
	"errors"
	"net/http"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/InkaNode/kuraka/internal/auth"
	"github.com/InkaNode/kuraka/internal/authz"
	"github.com/InkaNode/kuraka/internal/libredesk"
	"github.com/InkaNode/kuraka/internal/rizamo"
	"github.com/InkaNode/kuraka/internal/store"
)

// Keys of the Rizamo integration in the settings table.
const (
	rizamoKeySetting       = "rizamo.api_key_enc"
	rizamoWebhookIDSetting = "rizamo.webhook_id"
	rizamoSecretSetting    = "rizamo.webhook_secret_enc"
)

const rizamoHookPath = "/hooks/rizamo"

// rizamoEvents are the webhook's events. comment.received is left out: it
// repeats message.received for comments.
var rizamoEvents = []string{"message.received", "message.sent", "review.received", "review.updated"}

var rizamoNotConfigured = &apiError{status: 409, code: "rizamo_not_configured", message: "Rizamo is not set up"}

var rizamoNoMessages = &apiError{status: 422, code: "rizamo_no_messages",
	message: "This account cannot receive messages through Rizamo; connect it with Facebook Login"}

var rizamoAccountID = regexp.MustCompile(`^acc_[A-Za-z0-9_-]{1,96}$`)

func (s *Server) rizamoRoutes(route func(string, string, bool, bool, endpoint)) {
	route("GET /api/v1/rizamo", "rizamo.get", false, true, s.rizamoStatus)
	route("PUT /api/v1/rizamo", "rizamo.save", false, true, s.saveRizamo)
	route("DELETE /api/v1/rizamo", "rizamo.delete", false, true, s.deleteRizamo)
	route("POST /api/v1/rizamo/test", "rizamo.test", false, true, s.testRizamo)
	route("POST /api/v1/rizamo/webhook", "rizamo.webhook", false, true, s.registerRizamo)
	route("GET /api/v1/rizamo/tenants", "rizamo.tenant.list", false, true, s.rizamoTenants)
	route("PUT /api/v1/rizamo/tenants/{id}", "rizamo.tenant.update", false, true, s.setRizamoTenant)
	route("GET /api/v1/domains/{id}/social", "social.list", false, false, s.socialChannels)
	route("GET /api/v1/domains/{id}/social/accounts", "social.accounts", false, false, s.socialAccounts)
	route("POST /api/v1/domains/{id}/social/connect", "social.connect", false, false, s.connectSocial)
	route("POST /api/v1/domains/{id}/social", "social.link", false, false, s.linkSocial)
	route("DELETE /api/v1/domains/{id}/social/{channel}", "social.unlink", false, false, s.unlinkSocial)
	route("GET /api/v1/domains/{id}/social/inboxes", "social.inbox.list", false, false, s.socialInboxes)
	route("POST /api/v1/domains/{id}/social/inboxes", "social.inbox.create", false, false, s.createSocialInbox)
	route("PUT /api/v1/domains/{id}/social/inboxes/{inbox}", "social.inbox.rename", false, false, s.renameSocialInbox)
	route("DELETE /api/v1/domains/{id}/social/inboxes/{inbox}", "social.inbox.delete", false, false, s.deleteSocialInbox)
}

// rizamoFailure passes on Rizamo's own explanation, which it writes for people.
func rizamoFailure(message string, cause error) error {
	out := &apiError{status: 502, code: "rizamo_error", message: message, cause: cause}
	if ae, ok := errors.AsType[*rizamo.APIError](cause); ok && ae.Message != "" {
		detail := []rune(ae.Message)
		out.params = map[string]string{"detail": string(detail[:min(len(detail), 200)])}
	}
	return out
}

// sealedSetting opens a sealed setting; "" when it is not set.
func (s *Server) sealedSetting(ctx context.Context, key string) (string, error) {
	enc, err := s.st.GetSetting(ctx, key)
	if err != nil || enc == "" {
		return "", err
	}
	plain, err := s.box.Open(enc)
	return string(plain), err
}

func (s *Server) rizamoClient(ctx context.Context) (*rizamo.Client, error) {
	key, err := s.sealedSetting(ctx, rizamoKeySetting)
	if err != nil {
		return nil, err
	}
	if key == "" {
		return nil, rizamoNotConfigured
	}
	return rizamo.New(s.rizamoURL, key), nil
}

func (s *Server) rizamoState(ctx context.Context) (map[string]any, error) {
	key, err := s.st.GetSetting(ctx, rizamoKeySetting)
	if err != nil {
		return nil, err
	}
	hook, err := s.st.GetSetting(ctx, rizamoWebhookIDSetting)
	return map[string]any{"configured": key != "",
		"webhook": map[string]any{"url": s.cfg.PublicURL + rizamoHookPath, "registered": hook != ""}}, err
}

func (s *Server) rizamoStatus(_ http.ResponseWriter, r *http.Request) (any, error) {
	return s.rizamoState(r.Context())
}

func checkRizamo(ctx context.Context, c *rizamo.Client) error {
	_, err := c.Profiles(ctx)
	if ae, ok := errors.AsType[*rizamo.APIError](err); ok && (ae.Status == http.StatusUnauthorized || ae.Status == http.StatusForbidden) {
		return &apiError{status: 422, code: "invalid_input", message: "Rizamo rejected the API key", cause: err}
	}
	if err != nil {
		return rizamoFailure("Rizamo verification failed", err)
	}
	return nil
}

func (s *Server) testRizamo(_ http.ResponseWriter, r *http.Request) (any, error) {
	c, err := s.rizamoClient(r.Context())
	if err != nil {
		return nil, err
	}
	if err := checkRizamo(r.Context(), c); err != nil {
		return nil, err
	}
	return map[string]any{"ok": true}, nil
}

// saveRizamo stores or replaces the key and registers the webhook with it. A
// webhook that cannot be registered keeps the key and is reported.
func (s *Server) saveRizamo(_ http.ResponseWriter, r *http.Request) (any, error) {
	var in struct {
		APIKey string `json:"api_key"`
	}
	if err := decode(r, &in); err != nil {
		return nil, err
	}
	in.APIKey = strings.TrimSpace(in.APIKey)
	if in.APIKey == "" || !metaSecret(in.APIKey) {
		return nil, invalid("api_key")
	}
	s.rizamoMu.Lock()
	defer s.rizamoMu.Unlock()
	c := rizamo.New(s.rizamoURL, in.APIKey)
	if err := checkRizamo(r.Context(), c); err != nil {
		return nil, err
	}
	old, _ := s.rizamoClient(r.Context()) // nil without a readable old key
	oldHook, err := s.st.GetSetting(r.Context(), rizamoWebhookIDSetting)
	if err != nil {
		return nil, err
	}
	enc, err := s.box.Seal([]byte(in.APIKey))
	if err != nil {
		return nil, err
	}
	if err := s.st.SetSetting(r.Context(), rizamoKeySetting, enc); err != nil {
		return nil, err
	}
	hookErr := s.registerWebhook(r.Context(), c)
	// The old key may belong to another Rizamo team, whose webhook the new key
	// cannot see; when it is the same team, it is already gone.
	if hookErr == nil && old != nil && oldHook != "" {
		_ = old.DeleteWebhook(r.Context(), oldHook)
	}
	out, err := s.rizamoState(r.Context())
	if err == nil && hookErr != nil {
		s.log.Warn("rizamo webhook registration failed", "error", hookErr)
		message := "The webhook could not be registered"
		if ae, ok := errors.AsType[*rizamo.APIError](hookErr); ok && ae.Message != "" {
			message = ae.Message
		}
		hook := out["webhook"].(map[string]any)
		hook["registered"], hook["error"] = false, message
	}
	return out, err
}

// registerWebhook makes Kuraka's one webhook: it creates a new one, keeps its
// secret and then deletes any other pointing at the same address, so there is
// no moment without one.
func (s *Server) registerWebhook(ctx context.Context, c *rizamo.Client) error {
	target := s.cfg.PublicURL + rizamoHookPath
	existing, err := c.Webhooks(ctx)
	if err != nil {
		return err
	}
	hook, secret, err := c.CreateWebhook(ctx, target, rizamoEvents)
	if err != nil {
		return err
	}
	enc, err := s.box.Seal([]byte(secret))
	if err != nil {
		return err
	}
	if err := s.st.SetSetting(ctx, rizamoSecretSetting, enc); err != nil {
		return err
	}
	if err := s.st.SetSetting(ctx, rizamoWebhookIDSetting, hook.ID); err != nil {
		return err
	}
	for _, w := range existing {
		if w.URL == target && w.ID != hook.ID {
			if err := c.DeleteWebhook(ctx, w.ID); err != nil {
				s.log.Warn("old rizamo webhook not deleted", "webhook_id", w.ID, "error", err)
			}
		}
	}
	return nil
}

// upgradeRizamoWebhook registers the webhook again when it misses events, as
// one made before social inboxes does.
func (s *Server) upgradeRizamoWebhook(ctx context.Context) {
	s.rizamoMu.Lock()
	defer s.rizamoMu.Unlock()
	id, err := s.st.GetSetting(ctx, rizamoWebhookIDSetting)
	if err != nil || id == "" {
		return
	}
	c, err := s.rizamoClient(ctx)
	if err != nil {
		return
	}
	hooks, err := c.Webhooks(ctx)
	if err != nil {
		s.log.Warn("rizamo webhooks could not be read", "error", err)
		return
	}
	for _, w := range hooks {
		if w.ID == id && (w.Events == nil || !slices.ContainsFunc(rizamoEvents, func(e string) bool { return !slices.Contains(w.Events, e) })) {
			return
		}
	}
	if err := s.registerWebhook(ctx, c); err != nil {
		s.log.Warn("rizamo webhook not upgraded", "error", err)
	}
}

func (s *Server) registerRizamo(_ http.ResponseWriter, r *http.Request) (any, error) {
	s.rizamoMu.Lock()
	defer s.rizamoMu.Unlock()
	c, err := s.rizamoClient(r.Context())
	if err != nil {
		return nil, err
	}
	if err := s.registerWebhook(r.Context(), c); err != nil {
		return nil, rizamoFailure("Rizamo webhook registration failed", err)
	}
	return s.rizamoState(r.Context())
}

// deleteRizamo forgets the key. Linked inboxes stay, but nothing arrives or
// goes out until a key is saved again.
func (s *Server) deleteRizamo(_ http.ResponseWriter, r *http.Request) (any, error) {
	s.rizamoMu.Lock()
	defer s.rizamoMu.Unlock()
	hook, err := s.st.GetSetting(r.Context(), rizamoWebhookIDSetting)
	if err != nil {
		return nil, err
	}
	if c, err := s.rizamoClient(r.Context()); err == nil && hook != "" {
		if err := c.DeleteWebhook(r.Context(), hook); err != nil {
			s.log.Warn("rizamo webhook not deleted", "webhook_id", hook, "error", err)
		}
	}
	for _, key := range []string{rizamoKeySetting, rizamoWebhookIDSetting, rizamoSecretSetting, rizamoSinceSetting} {
		if err := s.st.SetSetting(r.Context(), key, ""); err != nil {
			return nil, err
		}
	}
	return reply{204, nil}, nil
}

func socialNetwork(network string) bool { return network == "instagram" || network == "facebook" }

func socialJSON(c store.RizamoChannel, status string) map[string]any {
	return map[string]any{"id": c.ID, "network": c.Network, "account_id": c.AccountID, "name": c.Name,
		"username": c.AccountHandle, "account_name": c.AccountName, "helpdesk_id": c.HelpdeskID,
		"inbox_id": c.InboxID, "inbox_name": c.Name, "status": status, "created_at": c.CreatedAt}
}

// socialChannels lists the domain's linked accounts. Status is Rizamo's
// (connected, expiring, disconnected), "missing" when Rizamo no longer has the
// account and "unknown" when Rizamo cannot be asked.
func (s *Server) socialChannels(_ http.ResponseWriter, r *http.Request) (any, error) {
	d, err := s.authorizedDomain(r)
	if err != nil {
		return nil, err
	}
	list, err := s.st.ListRizamoChannels(r.Context(), d.ID)
	if err != nil {
		return nil, err
	}
	var statuses map[string]string
	if c, err := s.rizamoClient(r.Context()); err == nil && len(list) > 0 {
		accounts, err := c.Accounts(r.Context(), "")
		if err != nil {
			s.log.Warn("rizamo account list failed", "error", err)
		} else {
			statuses = map[string]string{}
			for _, a := range accounts {
				statuses[a.ID] = a.Status
			}
		}
	}
	out := make([]any, 0, len(list))
	for _, c := range list {
		status := "unknown"
		if statuses != nil {
			if status = statuses[c.AccountID]; status == "" {
				status = "missing"
			}
		}
		out = append(out, socialJSON(c, status))
	}
	return out, nil
}

// socialAccounts lists the Instagram and Facebook accounts not linked yet: a
// superadmin sees every profile's, a tenant admin only its tenant's.
func (s *Server) socialAccounts(_ http.ResponseWriter, r *http.Request) (any, error) {
	d, err := s.authorizedDomain(r)
	if err != nil {
		return nil, err
	}
	c, err := s.rizamoClient(r.Context())
	if err != nil {
		return nil, err
	}
	super := state(r).principal.IsSuperadmin()
	own, err := s.st.RizamoProfile(r.Context(), d.TenantID)
	if err != nil {
		return nil, err
	}
	out := make([]any, 0)
	filter := ""
	if !super {
		// Without a profile there is nothing of the tenant's, and an empty
		// filter would list everyone's.
		if own == "" {
			return out, nil
		}
		filter = own
	}
	accounts, err := c.Accounts(r.Context(), filter)
	if err != nil {
		return nil, rizamoFailure("Rizamo accounts could not be read", err)
	}
	profiles := map[string]string{}
	if super {
		list, err := c.Profiles(r.Context())
		if err != nil {
			return nil, rizamoFailure("Rizamo profiles could not be read", err)
		}
		for _, p := range list {
			profiles[p.ID] = p.Name
		}
	}
	linked, err := s.st.ListRizamoChannels(r.Context(), 0)
	if err != nil {
		return nil, err
	}
	for _, a := range accounts {
		if !socialNetwork(a.Network) || !super && a.ProfileID != own ||
			slices.ContainsFunc(linked, func(c store.RizamoChannel) bool { return c.AccountID == a.ID }) {
			continue
		}
		item := map[string]any{"id": a.ID, "network": a.Network, "username": a.Handle, "name": a.Name, "status": a.Status,
			"billing": a.Billing, "can_message": slices.Contains(a.Capabilities, "messages")}
		if super {
			item["profile_id"], item["profile_name"], item["tenant_profile"] = a.ProfileID, profiles[a.ProfileID], a.ProfileID == own
		}
		out = append(out, item)
	}
	return out, nil
}

// tenantProfile returns the tenant's Rizamo profile, creating one when it has
// none or fresh is set. The random suffix keeps names unique, so a new tenant
// never takes over a deleted one's profile.
func (s *Server) tenantProfile(ctx context.Context, c *rizamo.Client, tenantID int64, fresh bool) (string, error) {
	s.rizamoMu.Lock()
	defer s.rizamoMu.Unlock()
	id, err := s.st.RizamoProfile(ctx, tenantID)
	if err != nil || id != "" && !fresh {
		return id, err
	}
	tenant, err := s.st.GetTenant(ctx, tenantID)
	if err != nil {
		return "", err
	}
	name := []rune(strings.TrimSpace(tenant.Name))
	// Rizamo allows 60 characters.
	p, err := c.CreateProfile(ctx, string(name[:min(len(name), 48)])+" ("+strings.ToLower(rand.Text()[:8])+")")
	if err != nil {
		return "", rizamoFailure("Rizamo profile creation failed", err)
	}
	return p.ID, s.st.SetRizamoProfile(ctx, tenantID, p.ID)
}

// connectSocial returns the link where a person connects accounts to the
// tenant's profile, or, with account_id, logs in again for that account's login.
// Instagram goes through Facebook Login, which brings each Page together with
// the Instagram account linked to it.
func (s *Server) connectSocial(_ http.ResponseWriter, r *http.Request) (any, error) {
	d, err := s.authorizedDomain(r)
	if err != nil {
		return nil, err
	}
	var in struct {
		Network   string `json:"network"`
		AccountID string `json:"account_id"`
		// "inboxes" when the social inboxes section asks, so the panel knows
		// which section to open on return.
		Target string `json:"target"`
	}
	if err := decode(r, &in); err != nil {
		return nil, err
	}
	if in.AccountID != "" && !rizamoAccountID.MatchString(in.AccountID) {
		return nil, invalid("account_id")
	}
	if in.AccountID == "" && !slices.Contains(connectNetworks, in.Network) {
		return nil, invalid("network")
	}
	state(r).detail = cmp.Or(in.AccountID, in.Network)
	c, err := s.rizamoClient(r.Context())
	if err != nil {
		return nil, err
	}
	// The marker tells the panel to reopen its connect dialog.
	marker := "return"
	if in.Target == "inboxes" {
		marker = "inboxes"
	}
	back := s.cfg.PublicURL + "/#/domains/" + strconv.FormatInt(d.ID, 10) + "?social=" + marker
	var link rizamo.ConnectLink
	if in.AccountID != "" {
		account, err := s.visibleAccount(r, c, d, in.AccountID)
		if err != nil {
			return nil, err
		}
		if account.ConnectionID == "" {
			return nil, invalid("account_id")
		}
		link, err = c.ReconnectLink(r.Context(), loginNetwork(cmp.Or(account.Login, account.Network)), account.ConnectionID, back)
		if err != nil {
			return nil, rizamoFailure("Rizamo connect link failed", err)
		}
		return map[string]any{"url": link.URL, "expires_at": link.ExpiresAt}, nil
	}
	if err := s.checkRizamoConnect(r, d.TenantID); err != nil {
		return nil, err
	}
	profile, err := s.tenantProfile(r.Context(), c, d.TenantID, false)
	if err != nil {
		return nil, err
	}
	login := loginNetwork(in.Network)
	link, err = c.ConnectLink(r.Context(), login, profile, back)
	if ae, ok := errors.AsType[*rizamo.APIError](err); ok && ae.Status == http.StatusNotFound {
		// The stored profile is gone (deleted, or the key is another team's).
		if profile, err = s.tenantProfile(r.Context(), c, d.TenantID, true); err != nil {
			return nil, err
		}
		link, err = c.ConnectLink(r.Context(), login, profile, back)
	}
	if err != nil {
		return nil, rizamoFailure("Rizamo connect link failed", err)
	}
	return map[string]any{"url": link.URL, "expires_at": link.ExpiresAt}, nil
}

// linkSocial creates the Libredesk inbox of a Rizamo account.
func (s *Server) linkSocial(_ http.ResponseWriter, r *http.Request) (any, error) {
	d, err := s.authorizedDomain(r)
	if err != nil {
		return nil, err
	}
	var in struct {
		AccountID  string `json:"account_id"`
		HelpdeskID int64  `json:"helpdesk_id"`
		Name       string `json:"name"`
	}
	if err := decode(r, &in); err != nil {
		return nil, err
	}
	in.Name = strings.TrimSpace(in.Name)
	if in.Name == "" || utf8.RuneCountInString(in.Name) > 128 {
		return nil, invalid("name")
	}
	if !rizamoAccountID.MatchString(in.AccountID) {
		return nil, invalid("account_id")
	}
	state(r).detail = in.AccountID
	helpdesk, desk, err := s.tenantHelpdesk(r.Context(), d, in.HelpdeskID)
	if err != nil {
		return nil, err
	}
	c, err := s.rizamoClient(r.Context())
	if err != nil {
		return nil, err
	}
	account, err := c.Account(r.Context(), in.AccountID)
	if ae, ok := errors.AsType[*rizamo.APIError](err); ok && ae.Status == http.StatusNotFound {
		return nil, authz.ErrNotFound
	}
	if err != nil {
		return nil, rizamoFailure("Rizamo account could not be read", err)
	}
	if !state(r).principal.IsSuperadmin() {
		own, err := s.st.RizamoProfile(r.Context(), d.TenantID)
		if err != nil {
			return nil, err
		}
		if own == "" || account.ProfileID != own {
			return nil, authz.ErrNotFound
		}
	}
	if account.ID != in.AccountID || !socialNetwork(account.Network) {
		return nil, invalid("account_id")
	}
	if !slices.Contains(account.Capabilities, "messages") {
		return nil, rizamoNoMessages
	}
	if err := s.channelSettingsError(helpdesk); err != nil {
		return nil, err
	}
	token, secret, verify := rand.Text()+rand.Text(), rand.Text()+rand.Text(), rand.Text()
	enc, err := s.box.Seal([]byte(secret))
	if err != nil {
		return nil, err
	}
	pageID := "rz-" + strings.ToLower(rand.Text())
	// The row comes first: it reserves the account, and Libredesk may call the
	// stand-in with the token while it creates the inbox.
	ch, err := s.st.CreateRizamoChannel(r.Context(), store.RizamoChannel{DomainID: d.ID, HelpdeskID: in.HelpdeskID,
		Network: account.Network, AccountID: account.ID, ProfileID: account.ProfileID, Name: in.Name,
		AccountHandle: account.Handle, AccountName: account.Name, PageID: pageID,
		AccessTokenHash: auth.HashToken(token), AppSecretEnc: enc})
	if errors.Is(err, store.ErrConflict) {
		return nil, conflict("Account already linked to an inbox")
	}
	if err != nil {
		return nil, err
	}
	inboxID, err := desk.CreateMetaInbox(r.Context(), libredesk.MetaInbox{Name: in.Name, Channel: deskChannel(ch.Network),
		PageID: pageID, AccessToken: token, AppSecret: secret, VerifyToken: verify})
	if err == nil {
		s.tagInbox(r.Context(), desk, d.Name, inboxID)
		if err = s.st.SetRizamoInbox(r.Context(), ch.ID, inboxID); err != nil {
			cleanup, cancel := cleanupContext(r.Context())
			defer cancel()
			_ = desk.DeleteInbox(cleanup, inboxID)
		}
	} else {
		err = helpdeskFailure("Inbox creation failed", err)
	}
	if err != nil {
		cleanup, cancel := cleanupContext(r.Context())
		defer cancel()
		_ = s.st.DeleteRizamoChannel(cleanup, ch.ID)
		return nil, err
	}
	ch.InboxID = inboxID
	return reply{201, socialJSON(ch, account.Status)}, nil
}

// unlinkSocial deletes the inbox and the mapping. The account stays connected
// in Rizamo: removing it there deletes its Rizamo inbox, moves its posts to
// Deleted, changes the bill and needs a key allowed to remove accounts.
func (s *Server) unlinkSocial(_ http.ResponseWriter, r *http.Request) (any, error) {
	d, err := s.authorizedDomain(r)
	if err != nil {
		return nil, err
	}
	id, err := positiveID(r.PathValue("channel"), "channel")
	if err != nil {
		return nil, err
	}
	ch, err := s.st.GetRizamoChannel(r.Context(), id)
	if err != nil {
		return nil, err
	}
	if ch.DomainID != d.ID {
		return nil, authz.ErrNotFound
	}
	state(r).detail = ch.AccountID
	_, desk, err := s.tenantHelpdesk(r.Context(), d, ch.HelpdeskID)
	if err != nil {
		return nil, err
	}
	if ch.InboxID != 0 {
		if err := desk.DeleteInbox(r.Context(), ch.InboxID); err != nil && !errors.Is(err, libredesk.ErrNotFound) {
			return nil, helpdeskFailure("Inbox deletion failed", err)
		}
	}
	return reply{204, nil}, s.st.DeleteRizamoChannel(r.Context(), ch.ID)
}
