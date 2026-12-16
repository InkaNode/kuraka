package api

// Social inboxes through Rizamo: one Libredesk "social" inbox per account and
// kind (comments, mentions, Google reviews, Bluesky messages), beside the Instagram and
// Messenger DM inboxes of rizamo.go.

import (
	"context"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"net/http"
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

// connectNetworks are the logins a person may start; X bills each reply and
// Pinterest is not offered yet.
var connectNetworks = []string{"facebook", "instagram", "tiktok", "threads", "youtube", "linkedin", "google", "bluesky", "telegram"}

var commentNetworks = []string{"instagram", "facebook", "threads", "linkedin", "tiktok", "youtube", "bluesky", "telegram"}

var mentionNetworks = []string{"instagram", "facebook", "tiktok"}

var socialKinds = []string{"comment", "review", "dm", "mention"}

var rizamoConnectOff = &apiError{status: 403, code: "rizamo_connect_off",
	message: "Only the platform administrator connects new accounts for this tenant"}

var socialAlreadyTaken = conflict("Account already linked to another domain")

var socialKindErrors = map[string]error{
	"disconnected": &apiError{status: 422, code: "account_disconnected", message: "The account is disconnected in Rizamo; reconnect it first"},
	"billing":      &apiError{status: 422, code: "account_inactive", message: "The account is not active in Rizamo's billing"},
	"capability":   &apiError{status: 422, code: "capability_missing", message: "The account cannot do this through Rizamo"},
}

// checkRizamoConnect lets a tenant admin connect new accounts only when the
// superadmin allowed the tenant to: Rizamo bills accounts as they connect, to
// the superadmin's team. Logging in again for an account is never billed.
func (s *Server) checkRizamoConnect(r *http.Request, tenantID int64) error {
	if state(r).principal.IsSuperadmin() {
		return nil
	}
	allowed, err := s.st.RizamoConnect(r.Context(), tenantID)
	if err == nil && !allowed {
		err = rizamoConnectOff
	}
	return err
}

func (s *Server) rizamoTenants(_ http.ResponseWriter, r *http.Request) (any, error) {
	tenants, err := s.st.ListTenants(r.Context())
	if err != nil {
		return nil, err
	}
	allowed, err := s.st.RizamoConnectTenants(r.Context())
	if err != nil {
		return nil, err
	}
	out := make([]any, 0, len(tenants))
	for _, t := range tenants {
		out = append(out, map[string]any{"id": t.ID, "name": t.Name, "connect": slices.Contains(allowed, t.ID)})
	}
	return out, nil
}

func (s *Server) setRizamoTenant(_ http.ResponseWriter, r *http.Request) (any, error) {
	id, err := pathID(r)
	if err != nil {
		return nil, err
	}
	var in struct {
		Connect *bool `json:"connect"`
	}
	if err := decode(r, &in); err != nil {
		return nil, err
	}
	if in.Connect == nil {
		return nil, invalid("connect")
	}
	t, err := s.st.GetTenant(r.Context(), id)
	if err != nil {
		return nil, err
	}
	state(r).detail = strconv.FormatBool(*in.Connect)
	if err := s.st.SetRizamoConnect(r.Context(), t.ID, *in.Connect); err != nil {
		return nil, err
	}
	return map[string]any{"id": t.ID, "name": t.Name, "connect": *in.Connect}, nil
}

// loginNetwork is where a person logs in for a network: Instagram's own login
// is left out, Facebook Login brings the Instagram accounts linked to Pages.
func loginNetwork(network string) string {
	if network == "instagram" {
		return "facebook"
	}
	return network
}

// socialCapability is what a kind needs on the network, "" when the network
// has no such kind.
func socialCapability(network, kind string) string {
	switch {
	case kind == "comment" && slices.Contains(commentNetworks, network):
		return "comments"
	case kind == "review" && network == "google":
		return "reviews"
	case kind == "dm" && network == "bluesky":
		return "messages"
	case kind == "mention" && slices.Contains(mentionNetworks, network):
		return "mentions"
	}
	return ""
}

// socialProblem says why the account cannot have an inbox of a kind its
// network offers: a key of socialKindErrors, or "" when it can. The list also
// gives "exists" for a kind the domain already has.
func socialProblem(a rizamo.Account, kind string) string {
	switch {
	case a.Status == "disconnected":
		return "disconnected"
	case a.Billing != "active":
		return "billing"
	case !slices.Contains(a.Capabilities, socialCapability(a.Network, kind)):
		return "capability"
	}
	return ""
}

// relayToken is the bearer Libredesk sends to /social-relay. It comes from the
// secret, so a retry after a timeout sends Libredesk the same credentials.
func relayToken(secret string) string {
	mac := hmac.New(sha256.New, []byte(secret))
	mac.Write([]byte("relay-token"))
	return hex.EncodeToString(mac.Sum(nil))
}

// visibleAccount reads an account the caller may use: any for a superadmin, the
// tenant profile's for a tenant admin.
func (s *Server) visibleAccount(r *http.Request, c *rizamo.Client, d store.Domain, id string) (rizamo.Account, error) {
	account, err := c.Account(r.Context(), id)
	if ae, ok := errors.AsType[*rizamo.APIError](err); ok && ae.Status == http.StatusNotFound {
		return account, authz.ErrNotFound
	}
	if err != nil {
		return account, rizamoFailure("Rizamo account could not be read", err)
	}
	if account.ID != id {
		return account, invalid("account_id")
	}
	if !state(r).principal.IsSuperadmin() {
		own, err := s.st.RizamoProfile(r.Context(), d.TenantID)
		if err != nil {
			return account, err
		}
		if own == "" || account.ProfileID != own {
			return account, authz.ErrNotFound
		}
	}
	return account, nil
}

func socialInboxJSON(in store.RizamoInbox) map[string]any {
	return map[string]any{"id": in.ID, "account_id": in.AccountID, "kind": in.Kind, "name": in.Name,
		"helpdesk_id": in.HelpdeskID, "inbox_id": in.InboxID, "status": in.Status, "created_at": in.CreatedAt}
}

// socialInboxes lists, with whether the caller may connect new accounts, per account, the domain's social inboxes and the kinds
// still possible: the accounts the caller may use that no other domain holds,
// then this domain's accounts Rizamo did not return. Status is Rizamo's,
// "missing" when Rizamo no longer has the account and "unknown" when Rizamo
// cannot be asked.
func (s *Server) socialInboxes(_ http.ResponseWriter, r *http.Request) (any, error) {
	d, err := s.authorizedDomain(r)
	if err != nil {
		return nil, err
	}
	ctx := r.Context()
	inboxes, err := s.st.ListRizamoInboxes(ctx, 0)
	if err != nil {
		return nil, err
	}
	channels, err := s.st.ListRizamoChannels(ctx, 0)
	if err != nil {
		return nil, err
	}
	taken, own, made := map[string]bool{}, map[string][]any{}, map[string]bool{}
	var ownIDs []string
	for _, in := range inboxes {
		if in.DomainID != d.ID {
			taken[in.AccountID] = true
			continue
		}
		if own[in.AccountID] == nil {
			ownIDs = append(ownIDs, in.AccountID)
		}
		own[in.AccountID] = append(own[in.AccountID], socialInboxJSON(in))
		made[in.AccountID+" "+in.Kind] = true
	}
	metaInbox := map[string]any{}
	for _, ch := range channels {
		if ch.DomainID != d.ID {
			taken[ch.AccountID] = true
		} else {
			metaInbox[ch.AccountID] = map[string]any{"id": ch.ID, "name": ch.Name, "inbox_id": ch.InboxID}
		}
	}

	super := state(r).principal.IsSuperadmin()
	profile, err := s.st.RizamoProfile(ctx, d.TenantID)
	if err != nil {
		return nil, err
	}
	var accounts []rizamo.Account
	profiles := map[string]string{}
	asked := false
	c, err := s.rizamoClient(ctx)
	switch {
	case errors.Is(err, rizamoNotConfigured):
	case err != nil:
		return nil, err
	case !super && profile == "":
		// Without a profile there is nothing of the tenant's, and an empty
		// filter would list everyone's.
		asked = true
	default:
		filter := profile
		if super {
			filter = ""
		}
		if accounts, err = c.Accounts(ctx, filter); err != nil {
			s.log.Warn("rizamo account list failed", "error", err)
			break
		}
		asked = true
		if super {
			if list, err := c.Profiles(ctx); err == nil {
				for _, p := range list {
					profiles[p.ID] = p.Name
				}
			}
		}
	}

	canConnect := super
	if !super {
		if canConnect, err = s.st.RizamoConnect(ctx, d.TenantID); err != nil {
			return nil, err
		}
	}
	out := make([]any, 0)
	seen := map[string]bool{}
	for _, a := range accounts {
		if taken[a.ID] || !super && a.ProfileID != profile || !slices.Contains(connectNetworks, a.Network) {
			continue
		}
		seen[a.ID] = true
		kinds := make([]any, 0)
		for _, kind := range socialKinds {
			if socialCapability(a.Network, kind) != "" {
				problem := socialProblem(a, kind)
				if made[a.ID+" "+kind] {
					problem = "exists"
				}
				kinds = append(kinds, map[string]any{"kind": kind, "available": problem == "", "reason": problem})
			}
		}
		item := map[string]any{"id": a.ID, "network": a.Network, "username": a.Handle, "name": a.Name,
			"status": a.Status, "billing": a.Billing, "login": a.Login, "reconnect_by": a.ReconnectBy,
			"can_reconnect": a.ConnectionID != "", "messages_off": a.MessagesOff, "bot_replies": a.Network == "telegram",
			"meta_inbox": metaInbox[a.ID], "kinds": kinds, "inboxes": orEmpty(own[a.ID])}
		if super {
			item["profile_id"], item["profile_name"], item["tenant_profile"] = a.ProfileID, profiles[a.ProfileID], a.ProfileID == profile
		}
		out = append(out, item)
	}
	for _, id := range ownIDs {
		if seen[id] {
			continue
		}
		a, err := s.st.GetRizamoAccount(ctx, id)
		if err != nil {
			return nil, err
		}
		status := "unknown"
		if asked {
			status = "missing"
		}
		out = append(out, map[string]any{"id": a.AccountID, "network": a.Network, "username": a.Handle, "name": a.Name,
			"status": status, "bot_replies": a.Network == "telegram", "meta_inbox": metaInbox[id],
			"kinds": []any{}, "inboxes": own[id]})
	}
	return map[string]any{"can_connect": canConnect, "accounts": out}, nil
}

// refused tells a request Libredesk answered with a refusal, which made nothing.
func refused(err error) bool {
	ae, ok := errors.AsType[*libredesk.APIError](err)
	return ok && ae.Status >= 400 && ae.Status < 500
}

func orEmpty(list []any) []any {
	if list == nil {
		return []any{}
	}
	return list
}

// provisionSocialInbox asks Libredesk for the reserved inbox and activates the
// row. Libredesk answers a repeated provision id with the inbox it already
// made, so this is safe to repeat after a timeout.
func (s *Server) provisionSocialInbox(ctx context.Context, desk HelpdeskAPI, row store.RizamoInbox) (int64, error) {
	acc, err := s.st.GetRizamoAccount(ctx, row.AccountID)
	if err != nil {
		return 0, err
	}
	secret, err := s.box.Open(row.WebhookSecretEnc)
	if err != nil {
		return 0, err
	}
	inboxID, err := desk.CreateSocialInbox(ctx, libredesk.SocialInbox{Name: row.Name, ProvisionID: row.ProvisionID,
		AccountID: acc.AccountID, Network: acc.Network, Kind: row.Kind, AccountName: acc.Name, AccountHandle: acc.Handle,
		RelayToken: relayToken(string(secret)), WebhookSecret: string(secret)})
	if err != nil {
		return 0, helpdeskFailure("Inbox creation failed", err)
	}
	return inboxID, s.st.ActivateRizamoInbox(ctx, row.ID, inboxID)
}

// createSocialInbox creates the Libredesk inbox of one kind of an account. The
// row is reserved first and kept when Libredesk's answer is lost, so the same
// request again finishes it with the same inbox.
func (s *Server) createSocialInbox(_ http.ResponseWriter, r *http.Request) (any, error) {
	d, err := s.authorizedDomain(r)
	if err != nil {
		return nil, err
	}
	var in struct {
		AccountID  string `json:"account_id"`
		Kind       string `json:"kind"`
		HelpdeskID int64  `json:"helpdesk_id"`
		Name       string `json:"name"`
	}
	if err := decode(r, &in); err != nil {
		return nil, err
	}
	if in.Name, err = socialInboxName(in.Name); err != nil {
		return nil, err
	}
	if !rizamoAccountID.MatchString(in.AccountID) {
		return nil, invalid("account_id")
	}
	if !slices.Contains(socialKinds, in.Kind) {
		return nil, invalid("kind")
	}
	state(r).detail = in.AccountID + " " + in.Kind
	ctx := r.Context()
	helpdesk, desk, err := s.tenantHelpdesk(ctx, d, in.HelpdeskID)
	if err != nil {
		return nil, err
	}
	c, err := s.rizamoClient(ctx)
	if err != nil {
		return nil, err
	}
	account, err := s.visibleAccount(r, c, d, in.AccountID)
	if err != nil {
		return nil, err
	}
	if socialCapability(account.Network, in.Kind) == "" {
		return nil, invalid("kind")
	}
	if problem := socialProblem(account, in.Kind); problem != "" {
		return nil, socialKindErrors[problem]
	}
	if ch, err := s.st.GetRizamoChannelByAccount(ctx, account.ID); err == nil && ch.DomainID != d.ID {
		return nil, socialAlreadyTaken
	} else if err != nil && !errors.Is(err, store.ErrNotFound) {
		return nil, err
	}
	if err := s.channelSettingsError(helpdesk); err != nil {
		return nil, err
	}
	secret := rand.Text() + rand.Text() + rand.Text()
	enc, err := s.box.Seal([]byte(secret))
	if err != nil {
		return nil, err
	}
	row, err := s.st.ReserveRizamoInbox(ctx, store.RizamoAccount{DomainID: d.ID, AccountID: account.ID,
		ProfileID: account.ProfileID, Network: account.Network, Handle: account.Handle, Name: account.Name},
		store.RizamoInbox{HelpdeskID: in.HelpdeskID, Kind: in.Kind, Name: in.Name,
			ProvisionID: "rzi_" + strings.ToLower(rand.Text()), BearerHash: auth.HashToken(relayToken(secret)), WebhookSecretEnc: enc})
	if errors.Is(err, store.ErrConflict) {
		return nil, socialAlreadyTaken
	}
	if err != nil {
		return nil, err
	}
	if row.HelpdeskID != in.HelpdeskID || row.Status == "disabled" {
		return nil, conflict("The account already has an inbox of this kind")
	}
	if row.Status == "active" {
		return socialInboxJSON(row), nil
	}
	inboxID, err := s.provisionSocialInbox(ctx, desk, row)
	if err != nil {
		// A refusal made nothing, so the reservation goes; anything else may
		// have made the inbox, which the next try recovers.
		if refused(err) {
			cleanup, cancel := cleanupContext(ctx)
			defer cancel()
			if s.st.DeleteRizamoInbox(cleanup, row.ID) == nil {
				_ = s.st.PruneRizamoAccount(cleanup, row.AccountID)
			}
		}
		return nil, err
	}
	s.tagInbox(ctx, desk, d.Name, inboxID)
	row.InboxID, row.Status = inboxID, "active"
	return reply{201, socialInboxJSON(row)}, nil
}

func socialInboxName(name string) (string, error) {
	name = strings.TrimSpace(name)
	if name == "" || utf8.RuneCountInString(name) > 128 {
		return "", invalid("name")
	}
	return name, nil
}

// renameSocialInbox renames the Libredesk inbox, then the row, so the panel
// shows the helpdesk's name.
func (s *Server) renameSocialInbox(_ http.ResponseWriter, r *http.Request) (any, error) {
	d, err := s.authorizedDomain(r)
	if err != nil {
		return nil, err
	}
	id, err := positiveID(r.PathValue("inbox"), "inbox")
	if err != nil {
		return nil, err
	}
	var in struct {
		Name string `json:"name"`
	}
	if err := decode(r, &in); err != nil {
		return nil, err
	}
	if in.Name, err = socialInboxName(in.Name); err != nil {
		return nil, err
	}
	ctx := r.Context()
	row, err := s.st.GetRizamoInbox(ctx, id)
	if err != nil {
		return nil, err
	}
	if row.DomainID != d.ID {
		return nil, authz.ErrNotFound
	}
	state(r).detail = row.AccountID + " " + row.Kind
	if row.Status != "active" {
		return nil, conflict("The inbox is not ready yet")
	}
	_, desk, err := s.tenantHelpdesk(ctx, d, row.HelpdeskID)
	if err != nil {
		return nil, err
	}
	if err := desk.RenameInbox(ctx, row.InboxID, in.Name); err != nil {
		return nil, helpdeskFailure("Inbox rename failed", err)
	}
	if err := s.st.RenameRizamoInbox(ctx, row.ID, in.Name); err != nil {
		return nil, err
	}
	row.Name = in.Name
	return socialInboxJSON(row), nil
}

// deleteSocialInbox deletes the Libredesk inbox and the row. The relay stops
// answering the inbox first; the account stays connected in Rizamo.
func (s *Server) deleteSocialInbox(_ http.ResponseWriter, r *http.Request) (any, error) {
	d, err := s.authorizedDomain(r)
	if err != nil {
		return nil, err
	}
	id, err := positiveID(r.PathValue("inbox"), "inbox")
	if err != nil {
		return nil, err
	}
	ctx := r.Context()
	row, err := s.st.GetRizamoInbox(ctx, id)
	if err != nil {
		return nil, err
	}
	if row.DomainID != d.ID {
		return nil, authz.ErrNotFound
	}
	state(r).detail = row.AccountID + " " + row.Kind
	_, desk, err := s.tenantHelpdesk(ctx, d, row.HelpdeskID)
	if err != nil {
		return nil, err
	}
	if row.Status == "provisioning" {
		// Libredesk may have made the inbox before its answer was lost: asking
		// again gives its id.
		row.InboxID, err = s.provisionSocialInbox(ctx, desk, row)
		if refused(err) {
			// Libredesk refuses to make it, so there is none to delete.
			if err := s.st.DeleteRizamoInbox(ctx, row.ID); err != nil {
				return nil, err
			}
			return reply{204, nil}, s.st.PruneRizamoAccount(ctx, row.AccountID)
		}
		if err != nil {
			return nil, err
		}
		row.Status = "active"
	}
	if err := s.st.DisableRizamoInbox(ctx, row.ID); err != nil {
		return nil, err
	}
	if err := desk.DeleteInbox(ctx, row.InboxID); err != nil && !errors.Is(err, libredesk.ErrNotFound) {
		if row.Status == "active" {
			_ = s.st.ActivateRizamoInbox(ctx, row.ID, row.InboxID)
		}
		return nil, helpdeskFailure("Inbox deletion failed", err)
	}
	if err := s.st.DeleteRizamoInbox(ctx, row.ID); err != nil {
		return nil, err
	}
	return reply{204, nil}, s.st.PruneRizamoAccount(ctx, row.AccountID)
}
