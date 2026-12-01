package api

import (
	"context"
	"crypto/rand"
	"errors"
	"net/http"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/InkaNode/kuraka/internal/authz"
	"github.com/InkaNode/kuraka/internal/libredesk"
	"github.com/InkaNode/kuraka/internal/store"
)

var whatsAppMissing = &apiError{status: 404, code: "whatsapp_missing", message: "Channel no longer exists in the helpdesk"}

// channelWhatsApp is the kind stored with a WhatsApp Cloud API channel.
const channelWhatsApp = "whatsapp"

func (s *Server) whatsAppRoutes(route func(string, string, bool, bool, endpoint)) {
	route("GET /api/v1/domains/{id}/whatsapp", "whatsapp.list", false, false, s.whatsAppChannels)
	route("POST /api/v1/domains/{id}/whatsapp", "whatsapp.create", false, false, s.createWhatsAppChannel)
	route("GET /api/v1/domains/{id}/whatsapp/{channel}", "whatsapp.get", false, false, s.whatsAppChannel)
	route("PUT /api/v1/domains/{id}/whatsapp/{channel}", "whatsapp.update", false, false, s.updateWhatsAppChannel)
	route("DELETE /api/v1/domains/{id}/whatsapp/{channel}", "whatsapp.delete", false, false, s.deleteWhatsAppChannel)
	s.whatsAppQRRoutes(route)
}

func metaID(v string) bool {
	return v != "" && len(v) <= 32 && strings.IndexFunc(v, func(r rune) bool { return r < '0' || r > '9' }) < 0
}

func metaSecret(v string) bool {
	return len(v) <= 2048 && strings.IndexFunc(v, func(r rune) bool { return unicode.IsSpace(r) || unicode.IsControl(r) }) < 0
}

// cleanWhatsApp trims and validates the fields; secrets are required only on create.
func cleanWhatsApp(w *libredesk.WhatsApp, create bool) error {
	for _, p := range []*string{&w.Name, &w.PhoneNumberID, &w.WABAID, &w.AccessToken, &w.AppSecret} {
		*p = strings.TrimSpace(*p)
	}
	switch {
	case w.Name == "" || utf8.RuneCountInString(w.Name) > 128:
		return invalid("name")
	case !metaID(w.PhoneNumberID):
		return invalid("phone_number_id")
	case !metaID(w.WABAID):
		return invalid("waba_id")
	case !metaSecret(w.AccessToken) || create && w.AccessToken == "":
		return invalid("access_token")
	case !metaSecret(w.AppSecret) || create && w.AppSecret == "":
		return invalid("app_secret")
	}
	return nil
}

// whatsAppFailure tells apart details Meta or Libredesk rejected from a
// helpdesk that failed.
func whatsAppFailure(message string, err error) error {
	if errors.Is(err, libredesk.ErrNotFound) {
		return whatsAppMissing
	}
	if ae, ok := errors.AsType[*libredesk.APIError](err); ok && (ae.Status == http.StatusBadRequest || ae.Status == http.StatusUnprocessableEntity) {
		return &apiError{status: 422, code: "whatsapp_rejected", message: "Meta details were rejected", cause: err}
	}
	return helpdeskFailure(message, err)
}

func whatsAppJSON(mc store.MetaChannel) map[string]any {
	return map[string]any{"id": mc.ID, "channel": mc.Channel, "helpdesk_id": mc.HelpdeskID, "name": mc.Name, "created_at": mc.CreatedAt,
		"kind": "official", "status": "connected"}
}

// whatsAppDetail adds the settings and what Meta's webhook setup needs.
func whatsAppDetail(mc store.MetaChannel, w libredesk.WhatsApp, rootURL string) map[string]any {
	out := whatsAppJSON(mc)
	out["settings"] = map[string]string{"name": w.Name, "phone_number_id": w.PhoneNumberID, "waba_id": w.WABAID}
	out["webhook"] = map[string]string{
		"url":          strings.TrimRight(rootURL, "/") + "/webhooks/whatsapp/" + strconv.FormatInt(mc.InboxID, 10),
		"verify_token": mc.VerifyToken,
	}
	return out
}

func (s *Server) authorizedWhatsAppChannel(r *http.Request) (store.MetaChannel, store.Helpdesk, HelpdeskAPI, error) {
	d, err := s.authorizedDomain(r)
	if err != nil {
		return store.MetaChannel{}, store.Helpdesk{}, nil, err
	}
	id, err := positiveID(r.PathValue("channel"), "channel")
	if err != nil {
		return store.MetaChannel{}, store.Helpdesk{}, nil, err
	}
	mc, err := s.st.GetMetaChannel(r.Context(), id)
	if err != nil {
		return mc, store.Helpdesk{}, nil, err
	}
	if mc.DomainID != d.ID {
		return mc, store.Helpdesk{}, nil, authz.ErrNotFound
	}
	h, client, err := s.tenantHelpdesk(r.Context(), d, mc.HelpdeskID)
	return mc, h, client, err
}

func (s *Server) whatsAppChannels(_ http.ResponseWriter, r *http.Request) (any, error) {
	d, err := s.authorizedDomain(r)
	if err != nil {
		return nil, err
	}
	list, err := s.st.ListMetaChannels(r.Context(), d.ID)
	if err != nil {
		return nil, err
	}
	qr, err := s.st.ListWAChannels(r.Context(), d.ID)
	if err != nil {
		return nil, err
	}
	out := make([]any, 0, len(list))
	for _, mc := range list {
		item := whatsAppJSON(mc)
		for _, wc := range qr {
			if wc.MetaChannelID == mc.ID {
				s.qrFields(item, wc, false)
			}
		}
		out = append(out, item)
	}
	return out, nil
}

func (s *Server) createWhatsAppChannel(_ http.ResponseWriter, r *http.Request) (any, error) {
	d, err := s.authorizedDomain(r)
	if err != nil {
		return nil, err
	}
	var in struct {
		HelpdeskID int64 `json:"helpdesk_id"`
		libredesk.WhatsApp
	}
	if err := decode(r, &in); err != nil {
		return nil, err
	}
	if err := cleanWhatsApp(&in.WhatsApp, true); err != nil {
		return nil, err
	}
	h, client, err := s.tenantHelpdesk(r.Context(), d, in.HelpdeskID)
	if err != nil {
		return nil, err
	}
	root, err := widgetBase(r.Context(), h, client)
	if err != nil {
		return nil, helpdeskFailure("Helpdesk URL is not available", err)
	}
	mc, err := s.addWhatsAppChannel(r.Context(), d, in.HelpdeskID, client, in.WhatsApp)
	if err != nil {
		return nil, err
	}
	return reply{201, whatsAppDetail(mc, in.WhatsApp, root)}, nil
}

// addWhatsAppChannel creates the channel's inbox in the helpdesk and records it.
func (s *Server) addWhatsAppChannel(ctx context.Context, d store.Domain, helpdeskID int64, client HelpdeskAPI, w libredesk.WhatsApp) (store.MetaChannel, error) {
	token := rand.Text()
	inboxID, err := client.CreateWhatsApp(ctx, w, token)
	if err != nil {
		return store.MetaChannel{}, whatsAppFailure("WhatsApp channel creation failed", err)
	}
	s.tagInbox(ctx, client, d.Name, inboxID)
	mc, err := s.st.CreateMetaChannel(ctx, store.MetaChannel{DomainID: d.ID, HelpdeskID: helpdeskID, Channel: channelWhatsApp,
		InboxID: inboxID, Name: w.Name, VerifyToken: token})
	if err != nil {
		cleanup, cancel := cleanupContext(ctx)
		defer cancel()
		_ = client.DeleteInbox(cleanup, inboxID)
	}
	return mc, err
}

func (s *Server) whatsAppChannel(_ http.ResponseWriter, r *http.Request) (any, error) {
	mc, h, client, err := s.authorizedWhatsAppChannel(r)
	if err != nil {
		return nil, err
	}
	w, err := client.GetWhatsApp(r.Context(), mc.InboxID)
	if err != nil {
		return nil, whatsAppFailure("WhatsApp channel could not be read", err)
	}
	root, err := widgetBase(r.Context(), h, client)
	if err != nil {
		return nil, helpdeskFailure("Helpdesk URL is not available", err)
	}
	out := whatsAppDetail(mc, w, root)
	if wc, ok := s.qrOf(r.Context(), mc); ok {
		delete(out, "webhook") // Meta's webhook setup does not apply
		s.qrFields(out, wc, true)
	}
	return out, nil
}

func (s *Server) updateWhatsAppChannel(_ http.ResponseWriter, r *http.Request) (any, error) {
	mc, h, client, err := s.authorizedWhatsAppChannel(r)
	if err != nil {
		return nil, err
	}
	var in libredesk.WhatsApp
	if err := decode(r, &in); err != nil {
		return nil, err
	}
	wc, isQR := s.qrOf(r.Context(), mc)
	if isQR { // only the name can change; the ids and credentials are the bridge's
		in.PhoneNumberID, in.WABAID, in.AccessToken, in.AppSecret = wc.PhoneNumberID, wc.WABAID, "", ""
	}
	if err := cleanWhatsApp(&in, false); err != nil {
		return nil, err
	}
	root, err := widgetBase(r.Context(), h, client)
	if err != nil {
		return nil, helpdeskFailure("Helpdesk URL is not available", err)
	}
	if err := client.UpdateWhatsApp(r.Context(), mc.InboxID, in, mc.VerifyToken); err != nil {
		return nil, whatsAppFailure("WhatsApp channel update failed", err)
	}
	mc.Name = in.Name
	if err := s.st.UpdateMetaChannel(r.Context(), mc.ID, mc.Name); err != nil {
		return nil, err
	}
	out := whatsAppDetail(mc, in, root)
	if isQR {
		delete(out, "webhook")
		s.qrFields(out, wc, true)
	}
	return out, nil
}

// deleteWhatsAppChannel also forgets a channel already deleted in the helpdesk.
func (s *Server) deleteWhatsAppChannel(_ http.ResponseWriter, r *http.Request) (any, error) {
	mc, _, client, err := s.authorizedWhatsAppChannel(r)
	if err != nil {
		return nil, err
	}
	if err := client.DeleteInbox(r.Context(), mc.InboxID); err != nil && !errors.Is(err, libredesk.ErrNotFound) {
		return nil, helpdeskFailure("WhatsApp channel deletion failed", err)
	}
	if wc, ok := s.qrOf(r.Context(), mc); ok && s.wa != nil {
		if err := s.wa.Remove(r.Context(), wc.ID); err != nil && !errors.Is(err, store.ErrNotFound) {
			return nil, err
		}
	}
	return reply{204, nil}, s.st.DeleteMetaChannel(r.Context(), mc.ID)
}
