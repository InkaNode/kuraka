package api

import (
	"context"
	"fmt"
	"maps"
	"testing"

	"github.com/InkaNode/kuraka/internal/libredesk"
)

func TestInboxDomains(t *testing.T) {
	h, _, hd := integrations(t)
	a := h.tenant("A")
	da := h.domain(a, "A.test")
	ca := h.admin(a, "a@admin.test")
	ha := helpdesk(t, ca, a)

	// A new inbox gets its domain when it is created.
	in := map[string]any{"helpdesk_id": ha, "language": "es", "name": "Ventas", "website_url": "www.a.test", "color": "#1a2b3c", "logo_url": "", "greeting": "Hola", "position": "left"}
	ca.do("POST", fmt.Sprintf("/domains/%d/livechats", da), in, 201)
	if !maps.Equal(hd.domains, map[int64]string{100: "a.test"}) {
		t.Fatalf("created inbox domains: %v", hd.domains)
	}

	// The sync sets the domain of the inboxes Kuraka made, not of the others, and only when it differs.
	hd.domains, hd.domainCalls = nil, 0
	hd.inboxes = []libredesk.Inbox{{ID: 100}, {ID: 5, Channel: "email"}}
	h.s.syncInboxDomains(context.Background())
	if !maps.Equal(hd.domains, map[int64]string{100: "a.test"}) {
		t.Fatalf("synced domains: %v", hd.domains)
	}
	hd.inboxes[0].ClientDomain = "a.test"
	hd.domainCalls = 0
	h.s.syncInboxDomains(context.Background())
	if hd.domainCalls != 0 {
		t.Fatalf("up to date inboxes were written %d times", hd.domainCalls)
	}
}
