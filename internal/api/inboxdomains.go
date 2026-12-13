package api

import (
	"context"
	"errors"
	"strings"
	"time"

	"github.com/InkaNode/kuraka/internal/libredesk"
	"github.com/InkaNode/kuraka/internal/store"
)

// inboxDomainsEvery is how often every helpdesk's inboxes are checked for a
// missing or stale client domain.
const inboxDomainsEvery = 15 * time.Minute

// tagInbox stores the domain a new inbox belongs to, so the helpdesk's inbox
// switcher groups it. It is best effort: the periodic sync retries a failure.
func (s *Server) tagInbox(ctx context.Context, client HelpdeskAPI, domain string, inboxID int64) {
	if err := client.SetInboxDomain(ctx, inboxID, strings.ToLower(domain)); err != nil {
		s.log.Warn("inbox domain not stored", "inbox_id", inboxID, "error", err)
	}
}

// StartInboxDomains gives the inboxes made before this existed (and any a failed
// tagInbox missed) their domain, half a minute after start and then every
// inboxDomainsEvery. The returned channel is closed when the loop has stopped.
func (s *Server) StartInboxDomains(ctx context.Context) <-chan struct{} {
	done := make(chan struct{})
	go func() {
		defer close(done)
		timer := time.NewTimer(30 * time.Second)
		defer timer.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-timer.C:
			}
			s.syncInboxDomains(ctx)
			s.syncQRInboxes(ctx)
			timer.Reset(inboxDomainsEvery)
		}
	}()
	return done
}

func (s *Server) syncInboxDomains(ctx context.Context) {
	desks, err := s.st.ListHelpdesks(ctx, nil)
	if err != nil {
		s.log.Warn("inbox domains: list helpdesks failed", "error", err)
		return
	}
	for _, h := range desks {
		if h.Status == "pending" {
			continue
		}
		if err := s.syncHelpdeskInboxDomains(ctx, h); err != nil && ctx.Err() == nil {
			s.log.Warn("inbox domains sync failed", "helpdesk_id", h.ID, "error", err)
		}
	}
}

// syncHelpdeskInboxDomains sets the domain of every Kuraka-made inbox whose
// stored one differs. Inboxes made by hand keep theirs, and a deleted inbox is skipped.
func (s *Server) syncHelpdeskInboxDomains(ctx context.Context, h store.Helpdesk) error {
	want, err := s.st.InboxDomains(ctx, h.ID)
	if err != nil || len(want) == 0 {
		return err
	}
	client, err := s.helpdeskClient(h)
	if err != nil {
		return err
	}
	inboxes, err := client.ListInboxes(ctx)
	if err != nil {
		return err
	}
	var failed error
	for _, in := range inboxes {
		domain, ok := want[in.ID]
		if !ok || in.ClientDomain == domain {
			continue
		}
		if err := client.SetInboxDomain(ctx, in.ID, domain); err != nil && !errors.Is(err, libredesk.ErrNotFound) {
			failed = err
		}
	}
	return failed
}

// syncQRInboxes marks the Libredesk inbox of every QR channel with
// connected_by_qr, so channels made before the flag existed lose the 24 hour
// window too. It is idempotent: an inbox that has the flag is only read. A
// failure is logged and the next channel goes on.
func (s *Server) syncQRInboxes(ctx context.Context) {
	channels, err := s.st.ListWAChannels(ctx, 0)
	if err != nil {
		s.log.Warn("qr inboxes: list channels failed", "error", err)
		return
	}
	clients := map[int64]HelpdeskAPI{}
	for _, c := range channels {
		if c.InboxID == 0 {
			continue
		}
		client, ok := clients[c.HelpdeskID]
		if !ok {
			h, err := s.st.GetHelpdesk(ctx, c.HelpdeskID)
			if err == nil && h.Status != "pending" {
				client, err = s.helpdeskClient(h)
			}
			if err != nil {
				s.log.Warn("qr inboxes: helpdesk unavailable", "helpdesk_id", c.HelpdeskID, "error", err)
			}
			clients[c.HelpdeskID] = client
		}
		if client == nil {
			continue
		}
		if err := client.MarkWhatsAppQR(ctx, c.InboxID); err != nil && !errors.Is(err, libredesk.ErrNotFound) && ctx.Err() == nil {
			s.log.Warn("qr inbox flag failed", "channel", c.ID, "inbox_id", c.InboxID, "error", err)
		}
	}
}
