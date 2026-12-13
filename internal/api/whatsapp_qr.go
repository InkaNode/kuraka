package api

import (
	"context"
	"crypto/rand"
	"encoding/base64"
	"errors"
	"net/http"
	"strings"
	"unicode/utf8"

	"github.com/InkaNode/kuraka/internal/authz"
	"github.com/InkaNode/kuraka/internal/libredesk"
	"github.com/InkaNode/kuraka/internal/store"
	"github.com/InkaNode/kuraka/internal/wabridge"
	"rsc.io/qr"
)

var whatsAppQRUnavailable = &apiError{status: 503, code: "whatsapp_qr_unavailable", message: "WhatsApp by QR code is not available"}

func (s *Server) whatsAppQRRoutes(route func(string, string, bool, bool, endpoint)) {
	route("POST /api/v1/domains/{id}/whatsapp/qr", "whatsapp.qr.create", false, false, s.createWhatsAppQR)
	route("GET /api/v1/domains/{id}/whatsapp/{channel}/pairing", "whatsapp.pairing", false, false, s.whatsAppPairing)
	route("POST /api/v1/domains/{id}/whatsapp/{channel}/disconnect", "whatsapp.disconnect", false, false, s.disconnectWhatsApp)
	route("POST /api/v1/domains/{id}/whatsapp/{channel}/reconnect", "whatsapp.reconnect", false, false, s.reconnectWhatsApp)
}

// qrOf returns the QR channel behind a panel channel, if it is one.
func (s *Server) qrOf(ctx context.Context, mc store.MetaChannel) (store.WAChannel, bool) {
	wc, err := s.st.GetWAChannelByMeta(ctx, mc.ID)
	return wc, err == nil
}

// qrFields adds the QR channel's kind and pairing state to a panel channel.
func (s *Server) qrFields(out map[string]any, wc store.WAChannel, withQR bool) {
	status, code, number := wabridge.StatusLoggedOut, "", ""
	if s.wa != nil {
		if st, err := s.wa.State(wc.ID); err == nil {
			status, code, number = st.Status, st.QR, st.Number
		}
	}
	out["kind"], out["status"] = "qr", status
	if number != "" {
		out["number"] = number
	}
	if withQR && code != "" {
		out["qr"] = code
		if image, err := qrImage(code); err == nil {
			out["qr_image"] = image
		}
	}
}

// qrImage renders a pairing code as a PNG data URI, which the panel shows in an
// <img> (the CSP allows img-src data:).
func qrImage(code string) (string, error) {
	c, err := qr.Encode(code, qr.L)
	if err != nil {
		return "", err
	}
	return "data:image/png;base64," + base64.StdEncoding.EncodeToString(c.PNG()), nil
}

func (s *Server) createWhatsAppQR(_ http.ResponseWriter, r *http.Request) (any, error) {
	d, err := s.authorizedDomain(r)
	if err != nil {
		return nil, err
	}
	if s.wa == nil {
		return nil, whatsAppQRUnavailable
	}
	var in struct {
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
	helpdesk, client, err := s.tenantHelpdesk(r.Context(), d, in.HelpdeskID)
	if err != nil {
		return nil, err
	}
	if err := s.channelSettingsError(helpdesk); err != nil {
		return nil, err
	}
	c, err := s.wa.NewChannel(r.Context(), d.ID, in.HelpdeskID, in.Name)
	if err != nil {
		return nil, err
	}
	// Libredesk checks the credentials with the bridge while it creates the inbox.
	// ConnectedByQR tells it to skip the 24 hour reply window and the templates.
	token := rand.Text()
	inboxID, err := client.CreateWhatsApp(r.Context(), libredesk.WhatsApp{Name: in.Name, PhoneNumberID: c.PhoneNumberID,
		WABAID: c.WABAID, AccessToken: c.AccessToken, AppSecret: c.AppSecret, ConnectedByQR: true}, token)
	if err != nil {
		s.dropQRChannel(r.Context(), c.ID, nil, 0)
		return nil, whatsAppFailure("WhatsApp channel creation failed", err)
	}
	s.tagInbox(r.Context(), client, d.Name, inboxID)
	mc, err := s.st.CreateMetaChannel(r.Context(), store.MetaChannel{DomainID: d.ID, HelpdeskID: in.HelpdeskID, Channel: channelWhatsApp,
		InboxID: inboxID, Name: in.Name, VerifyToken: token})
	if err != nil {
		s.dropQRChannel(r.Context(), c.ID, client, inboxID)
		return nil, err
	}
	if err := s.wa.Link(r.Context(), c.ID, mc.ID, inboxID); err != nil {
		cleanup, cancel := cleanupContext(r.Context())
		defer cancel()
		_ = s.st.DeleteMetaChannel(cleanup, mc.ID)
		s.dropQRChannel(r.Context(), c.ID, client, inboxID)
		return nil, helpdeskFailure("WhatsApp pairing could not start", err)
	}
	wc, err := s.st.GetWAChannelByMeta(r.Context(), mc.ID)
	if err != nil {
		return nil, err
	}
	return reply{201, s.pairingState(mc, wc)}, nil
}

// dropQRChannel undoes a channel that could not be finished.
func (s *Server) dropQRChannel(ctx context.Context, id int64, client HelpdeskAPI, inboxID int64) {
	cleanup, cancel := cleanupContext(ctx)
	defer cancel()
	if client != nil {
		_ = client.DeleteInbox(cleanup, inboxID)
	}
	_ = s.wa.Remove(cleanup, id)
}

// authorizedQRChannel loads a QR channel of the request's domain; official
// channels are not found here.
func (s *Server) authorizedQRChannel(r *http.Request) (store.MetaChannel, store.WAChannel, error) {
	d, err := s.authorizedDomain(r)
	if err != nil {
		return store.MetaChannel{}, store.WAChannel{}, err
	}
	id, err := positiveID(r.PathValue("channel"), "channel")
	if err != nil {
		return store.MetaChannel{}, store.WAChannel{}, err
	}
	mc, err := s.st.GetMetaChannel(r.Context(), id)
	if err != nil {
		return mc, store.WAChannel{}, err
	}
	if mc.DomainID != d.ID {
		return mc, store.WAChannel{}, authz.ErrNotFound
	}
	wc, err := s.st.GetWAChannelByMeta(r.Context(), mc.ID)
	if err != nil {
		return mc, wc, err
	}
	if s.wa == nil {
		return mc, wc, whatsAppQRUnavailable
	}
	return mc, wc, nil
}

func (s *Server) pairingState(mc store.MetaChannel, wc store.WAChannel) map[string]any {
	out := whatsAppJSON(mc)
	s.qrFields(out, wc, true)
	return out
}

func (s *Server) whatsAppPairing(_ http.ResponseWriter, r *http.Request) (any, error) {
	mc, wc, err := s.authorizedQRChannel(r)
	if err != nil {
		return nil, err
	}
	return s.pairingState(mc, wc), nil
}

// disconnectWhatsApp logs the number out of WhatsApp. The channel and its
// inbox stay, so Reconnect can pair a number again.
func (s *Server) disconnectWhatsApp(_ http.ResponseWriter, r *http.Request) (any, error) {
	mc, wc, err := s.authorizedQRChannel(r)
	if err != nil {
		return nil, err
	}
	if err := s.wa.Disconnect(r.Context(), wc.ID); err != nil {
		return nil, err
	}
	return s.pairingState(mc, wc), nil
}

func (s *Server) reconnectWhatsApp(_ http.ResponseWriter, r *http.Request) (any, error) {
	mc, wc, err := s.authorizedQRChannel(r)
	if err != nil {
		return nil, err
	}
	if err := s.wa.Reconnect(r.Context(), wc.ID); err != nil {
		if errors.Is(err, wabridge.ErrNotFound) {
			return nil, authz.ErrNotFound
		}
		return nil, helpdeskFailure("WhatsApp could not reconnect", err)
	}
	return s.pairingState(mc, wc), nil
}
