package dnsplan

import (
	"errors"
	"strings"
	"testing"
)

func intp(n int) *int { return &n }

func TestNormalizeCustom(t *testing.T) {
	shopify := "507382a0980f.p425.email.myshopify.com"
	tests := []struct {
		name    string
		in      Fields
		want    Fields
		invalid FieldError
	}{
		{"shopify cname", Fields{Type: "CNAME", Name: "mailerock", Content: shopify}, Fields{Type: "CNAME", Name: "mailerock", Content: shopify}, ""},
		{"nested dkim name", Fields{Type: "cname", Name: "pdk1._domainkey.maileruwp", Content: "dkim3.9ece8c8aa4bb.p280.email.myshopify.com."}, Fields{Type: "CNAME", Name: "pdk1._domainkey.maileruwp", Content: "dkim3.9ece8c8aa4bb.p280.email.myshopify.com"}, ""},
		{"underscore label", Fields{Type: "CNAME", Name: "ock._domainkey", Content: "x.test"}, Fields{Type: "CNAME", Name: "ock._domainkey", Content: "x.test"}, ""},
		{"suffix stripped", Fields{Type: "CNAME", Name: "shop.zentauro.pe", Content: "Shops.MyShopify.com"}, Fields{Type: "CNAME", Name: "shop", Content: "shops.myshopify.com"}, ""},
		{"fqdn with dot", Fields{Type: "TXT", Name: "Zentauro.PE.", Content: "google-site-verification=abc"}, Fields{Type: "TXT", Name: "@", Content: "google-site-verification=abc"}, ""},
		{"apex", Fields{Type: "A", Name: "@", Content: "192.0.2.10", Proxied: true}, Fields{Type: "A", Name: "@", Content: "192.0.2.10", Proxied: true}, ""},
		{"ipv6 canonical", Fields{Type: "AAAA", Name: "www", Content: "2001:0DB8:0:0:0:0:0:1"}, Fields{Type: "AAAA", Name: "www", Content: "2001:db8::1"}, ""},
		{"mx", Fields{Type: "MX", Name: "@", Content: "aspmx.l.google.com", Priority: intp(1)}, Fields{Type: "MX", Name: "@", Content: "aspmx.l.google.com", Priority: intp(1)}, ""},
		{"mx priority zero", Fields{Type: "MX", Name: "@", Content: "mx.test", Priority: intp(0)}, Fields{Type: "MX", Name: "@", Content: "mx.test", Priority: intp(0)}, ""},
		{"bad type", Fields{Type: "SRV", Name: "x", Content: "y"}, Fields{}, "type"},
		{"empty name", Fields{Type: "A", Name: " ", Content: "192.0.2.1"}, Fields{}, "name"},
		{"bad label", Fields{Type: "A", Name: "a b", Content: "192.0.2.1"}, Fields{}, "name"},
		{"leading hyphen", Fields{Type: "A", Name: "-a", Content: "192.0.2.1"}, Fields{}, "name"},
		{"empty label", Fields{Type: "A", Name: "a..b", Content: "192.0.2.1"}, Fields{}, "name"},
		{"long label", Fields{Type: "A", Name: strings.Repeat("a", 64), Content: "192.0.2.1"}, Fields{}, "name"},
		{"a with ipv6", Fields{Type: "A", Name: "x", Content: "2001:db8::1"}, Fields{}, "content"},
		{"aaaa with ipv4", Fields{Type: "AAAA", Name: "x", Content: "192.0.2.1"}, Fields{}, "content"},
		{"a mapped ipv6", Fields{Type: "AAAA", Name: "x", Content: "::ffff:192.0.2.1"}, Fields{}, "content"},
		{"a not an ip", Fields{Type: "A", Name: "x", Content: "example.com"}, Fields{}, "content"},
		{"cname with url", Fields{Type: "CNAME", Name: "x", Content: "https://x.test"}, Fields{}, "content"},
		{"cname empty", Fields{Type: "CNAME", Name: "x", Content: ""}, Fields{}, "content"},
		{"txt empty", Fields{Type: "TXT", Name: "x", Content: "  "}, Fields{}, "content"},
		{"txt too long", Fields{Type: "TXT", Name: "x", Content: strings.Repeat("a", 2049)}, Fields{}, "content"},
		{"txt max", Fields{Type: "TXT", Name: "x", Content: strings.Repeat("a", 2048)}, Fields{Type: "TXT", Name: "x", Content: strings.Repeat("a", 2048)}, ""},
		{"mx without priority", Fields{Type: "MX", Name: "@", Content: "mx.test"}, Fields{}, "priority"},
		{"mx priority range", Fields{Type: "MX", Name: "@", Content: "mx.test", Priority: intp(65536)}, Fields{}, "priority"},
		{"mx negative priority", Fields{Type: "MX", Name: "@", Content: "mx.test", Priority: intp(-1)}, Fields{}, "priority"},
		{"priority on cname", Fields{Type: "CNAME", Name: "x", Content: "y.test", Priority: intp(10)}, Fields{}, "priority"},
		{"proxied txt", Fields{Type: "TXT", Name: "x", Content: "v", Proxied: true}, Fields{}, "proxied"},
		{"proxied mx", Fields{Type: "MX", Name: "@", Content: "mx.test", Priority: intp(1), Proxied: true}, Fields{}, "proxied"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := NormalizeCustom("zentauro.pe", tt.in)
			var field FieldError
			if tt.invalid != "" {
				if !errors.As(err, &field) || field != tt.invalid {
					t.Fatalf("error = %v, want invalid %s", err, tt.invalid)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			if got.Type != tt.want.Type || got.Name != tt.want.Name || got.Content != tt.want.Content || got.Proxied != tt.want.Proxied ||
				(got.Priority == nil) != (tt.want.Priority == nil) || (got.Priority != nil && *got.Priority != *tt.want.Priority) {
				t.Fatalf("got %+v, want %+v", got, tt.want)
			}
		})
	}
}

func TestPlanCustom(t *testing.T) {
	const apex = "zentauro.pe"
	shopify := Custom{ID: 1, Type: "CNAME", Name: "mailerock." + apex, Content: "507382a0980f.p425.email.myshopify.com"}
	dkim := Custom{ID: 2, Type: "CNAME", Name: "pdk1._domainkey.maileruwp." + apex, Content: "dkim3.9ece8c8aa4bb.p280.email.myshopify.com"}
	txt := Custom{ID: 3, Type: "TXT", Name: apex, Content: "google-site-verification=abc"}
	mx := Custom{ID: 4, Type: "MX", Name: apex, Content: "aspmx.l.google.com", Priority: 1}
	web := Custom{ID: 5, Type: "A", Name: "www." + apex, Content: "192.0.2.10", Proxied: true}
	withID := func(c Custom, id string) Custom { c.CloudflareID = id; return c }
	mailMX := Existing{ID: "mail-mx", Type: "MX", Name: apex, Content: "mail.example.net", Priority: 10, Managed: true}
	spf := Existing{ID: "spf", Type: "TXT", Name: apex, Content: "v=spf1 mx -all", Managed: true}
	tests := []struct {
		name      string
		record    Custom
		actual    []Existing
		op        Op
		existing  string
		conflicts []string
	}{
		{"cname created", shopify, []Existing{mailMX, spf}, Create, "", nil},
		{"nested dkim cname created", dkim, nil, Create, "", nil},
		{"cname already there", shopify, []Existing{{ID: "x", Type: "CNAME", Name: shopify.Name + ".", Content: "507382A0980F.p425.email.myshopify.com."}}, OK, "x", nil},
		{"cname updated by id", withID(shopify, "mine"), []Existing{{ID: "mine", Type: "CNAME", Name: shopify.Name, Content: "old.myshopify.com", Custom: true}}, Update, "mine", nil},
		{"cname id not ours is a conflict", withID(shopify, "theirs"), []Existing{{ID: "theirs", Type: "CNAME", Name: shopify.Name, Content: "old.myshopify.com"}}, Conflict, "", []string{"theirs"}},
		{"cname id gone is created", withID(shopify, "gone"), nil, Create, "", nil},
		{"cname vs txt conflicts", shopify, []Existing{{ID: "t", Type: "TXT", Name: shopify.Name, Content: "hello"}}, Conflict, "", []string{"t"}},
		{"cname vs a conflicts", shopify, []Existing{{ID: "a", Type: "A", Name: shopify.Name, Content: "192.0.2.1"}, {ID: "z", Type: "A", Name: "other." + apex, Content: "192.0.2.2"}}, Conflict, "", []string{"a"}},
		{"cname elsewhere ignored", shopify, []Existing{{ID: "z", Type: "A", Name: "other." + apex, Content: "192.0.2.2"}}, Create, "", nil},
		{"a vs cname conflicts", web, []Existing{{ID: "c", Type: "CNAME", Name: web.Name, Content: "x.test"}}, Conflict, "", []string{"c"}},
		{"a vs other a conflicts", web, []Existing{{ID: "o", Type: "A", Name: web.Name, Content: "192.0.2.99"}}, Conflict, "", []string{"o"}},
		{"a vs txt is fine", web, []Existing{{ID: "t", Type: "TXT", Name: web.Name, Content: "hello"}}, Create, "", nil},
		{"a proxied fixed on our record", web, []Existing{{ID: "w", Type: "A", Name: web.Name, Content: "192.0.2.10", Custom: true}}, Update, "w", nil},
		{"a proxied left on a foreign record", web, []Existing{{ID: "w", Type: "A", Name: web.Name, Content: "192.0.2.10"}}, OK, "w", nil},
		{"mx next to mail mx conflicts", mx, []Existing{mailMX, spf}, Conflict, "", []string{"mail-mx"}},
		{"mx created without mx", mx, []Existing{spf}, Create, "", nil},
		{"mx same host other priority conflicts", mx, []Existing{{ID: "g", Type: "MX", Name: apex, Content: "aspmx.l.google.com", Priority: 5}}, Conflict, "", []string{"g"}},
		{"mx already there", mx, []Existing{{ID: "g", Type: "MX", Name: apex, Content: "aspmx.l.google.com.", Priority: 1}}, OK, "g", nil},
		{"txt next to spf is created", txt, []Existing{mailMX, spf}, Create, "", nil},
		{"txt vs cname conflicts", Custom{ID: 6, Type: "TXT", Name: shopify.Name, Content: "hello"}, []Existing{{ID: "c", Type: "CNAME", Name: shopify.Name, Content: "x.test"}}, Conflict, "", []string{"c"}},
		{"txt next to other txt is created", txt, []Existing{{ID: "v", Type: "TXT", Name: apex, Content: "other-verification=1"}}, Create, "", nil},
		{"txt already there, quoted", txt, []Existing{{ID: "v", Type: "TXT", Name: apex, Content: `"google-site-verification=abc"`}}, OK, "v", nil},
		{"txt updated by id", withID(txt, "mine"), []Existing{{ID: "mine", Type: "TXT", Name: apex, Content: "google-site-verification=old", Custom: true}, spf}, Update, "mine", nil},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			before := append([]Existing(nil), tt.actual...)
			got := PlanCustom([]Custom{tt.record}, tt.actual)
			if len(got) != 1 {
				t.Fatalf("changes = %d", len(got))
			}
			c := got[0]
			if c.Op != tt.op {
				t.Fatalf("op = %s, want %s (%+v)", c.Op, tt.op, c)
			}
			if tt.existing != "" && (c.Existing == nil || c.Existing.ID != tt.existing) {
				t.Fatalf("existing = %+v, want %s", c.Existing, tt.existing)
			}
			var ids []string
			for _, e := range c.Conflicts {
				ids = append(ids, e.ID)
			}
			if strings.Join(ids, ",") != strings.Join(tt.conflicts, ",") {
				t.Fatalf("conflicts = %v, want %v", ids, tt.conflicts)
			}
			for i := range before {
				if before[i] != tt.actual[i] {
					t.Fatal("PlanCustom changed its input")
				}
			}
		})
	}
}
