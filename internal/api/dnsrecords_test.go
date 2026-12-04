package api

import (
	"fmt"
	"reflect"
	"testing"

	"github.com/InkaNode/kuraka/internal/cloudflare"
)

const (
	shopifyHost = "507382a0980f.p425.email.myshopify.com"
	shopifyDKIM = "dkim3.9ece8c8aa4bb.p280.email.myshopify.com"
)

func customOps(t *testing.T, result map[string]any) map[int64]string {
	t.Helper()
	ops := map[int64]string{}
	for _, item := range result["custom"].([]any) {
		c := item.(map[string]any)
		ops[int64(c["id"].(float64))] = c["op"].(string)
	}
	return ops
}

func zoneRecord(dns *fakeDNS, zone, id string) (cloudflare.Record, bool) {
	for _, r := range dns.records[zone] {
		if r.ID == id {
			return r, true
		}
	}
	return cloudflare.Record{}, false
}

func TestCustomDNSRecordsValidation(t *testing.T) {
	h, _, _ := integrations(t)
	tenant := h.tenant("A")
	domain := h.domain(tenant, "zentauro.pe")
	path := fmt.Sprintf("/domains/%d/dns/records", domain)
	h.root.do("POST", path, map[string]any{"type": "cname", "name": "mailerock.zentauro.pe.", "content": shopifyHost + "."}, 201)
	list := array(t, h.root.do("GET", path, nil, 200))
	if len(list) != 1 || list[0]["name"] != "mailerock" || list[0]["type"] != "CNAME" || list[0]["content"] != shopifyHost || list[0]["proxied"] != false || list[0]["priority"] != nil {
		t.Fatalf("stored: %v", list)
	}
	h.root.do("POST", path, map[string]any{"type": "CNAME", "name": "mailerock", "content": shopifyHost}, 409)
	h.root.do("POST", path, map[string]any{"type": "CNAME", "name": "pdk1._domainkey.maileruwp", "content": shopifyDKIM}, 201)
	for name, body := range map[string]map[string]any{
		"type":     {"type": "SRV", "name": "x", "content": "y"},
		"name":     {"type": "A", "name": "a b", "content": "192.0.2.1"},
		"content":  {"type": "A", "name": "x", "content": "2001:db8::1"},
		"priority": {"type": "MX", "name": "@", "content": "mx.test"},
		"proxied":  {"type": "TXT", "name": "x", "content": "v", "proxied": true},
		"unknown":  {"type": "TXT", "name": "x", "content": "v", "ttl": 10},
	} {
		t.Run(name, func(t *testing.T) { h.root.do("POST", path, body, 422) })
	}
	id := int64(list[0]["id"].(float64))
	one := fmt.Sprintf("%s/%d", path, id)
	h.root.do("PUT", one, map[string]any{"type": "CNAME", "name": "pdk1._domainkey.maileruwp", "content": shopifyDKIM}, 409)
	h.root.do("PUT", one, map[string]any{"type": "A", "name": "mailerock", "content": "192.0.2.1", "proxied": true}, 200)
	h.root.do("PUT", fmt.Sprintf("%s/%d", path, id+100), map[string]any{"type": "A", "name": "x", "content": "192.0.2.1"}, 404)
	// Another tenant cannot see or change these records.
	other := h.admin(h.tenant("B"), "b@b.test")
	other.do("GET", path, nil, 404)
	other.do("POST", path, map[string]any{"type": "TXT", "name": "x", "content": "v"}, 404)
	other.do("DELETE", one, nil, 404)
	h.root.do("DELETE", one, nil, 204)
	h.root.do("DELETE", one, nil, 404)
}

func TestCustomDNSRecordsPublish(t *testing.T) {
	h, dns, _ := integrations(t)
	tenant := h.tenant("A")
	domain := h.domain(tenant, "zentauro.pe")
	p := provider(t, h.root, tenant)
	base := fmt.Sprintf("/domains/%d", domain)
	path := base + "/dns/records"
	h.root.do("PUT", base+"/dns-provider", map[string]any{"provider_id": p}, 200)
	zone := "zentauro.pe"
	foreign := []cloudflare.Record{
		{ID: "old-mx", Type: "MX", Name: zone, Content: "purelymail.test", Priority: 10},
		{ID: "spf", Type: "TXT", Name: zone, Content: "v=spf1 include:old.test -all"},
		{ID: "www", Type: "A", Name: "www." + zone, Content: "192.0.2.9", Proxied: true},
		{ID: "taken", Type: "A", Name: "shop." + zone, Content: "192.0.2.50"},
	}
	dns.records[zone] = append([]cloudflare.Record{}, foreign...)
	create := func(body map[string]any) int64 {
		return int64(object(t, h.root.do("POST", path, body, 201))["id"].(float64))
	}
	mailerock := create(map[string]any{"type": "CNAME", "name": "mailerock", "content": shopifyHost})
	dkim := create(map[string]any{"type": "CNAME", "name": "pdk1._domainkey.maileruwp", "content": shopifyDKIM})
	verify := create(map[string]any{"type": "TXT", "name": "@", "content": "google-site-verification=abc"})
	shop := create(map[string]any{"type": "CNAME", "name": "shop", "content": "shops.myshopify.com"})
	mx := create(map[string]any{"type": "MX", "name": "@", "content": "aspmx.l.google.com", "priority": 1})

	plan := object(t, h.root.do("POST", base+"/dns/plan", nil, 200))
	want := map[int64]string{mailerock: "create", dkim: "create", verify: "create", shop: "conflict", mx: "conflict"}
	if got := customOps(t, plan); !reflect.DeepEqual(got, want) || len(dns.created)+len(dns.updated)+len(dns.deleted) != 0 {
		t.Fatalf("plan: %v, wrote %d", got, len(dns.created))
	}

	result := object(t, h.root.do("POST", base+"/dns/apply", nil, 200))
	if got := customOps(t, result); !reflect.DeepEqual(got, want) {
		t.Fatalf("apply: %v", got)
	}
	custom := map[string]cloudflare.Record{}
	for _, r := range dns.records[zone] {
		if r.Comment == customComment {
			custom[r.Name] = r
		}
	}
	if len(custom) != 3 || custom["mailerock.zentauro.pe"].Content != shopifyHost || custom["pdk1._domainkey.maileruwp.zentauro.pe"].Content != shopifyDKIM ||
		custom[zone].Type != "TXT" || custom["mailerock.zentauro.pe"].Proxied || custom["mailerock.zentauro.pe"].TTL != 1 {
		t.Fatalf("custom records: %+v", custom)
	}
	// Mail publishing and custom publishing never remove or rewrite what the
	// panel did not create; conflicts were not written.
	if len(dns.deleted) != 0 {
		t.Fatalf("deleted: %v", dns.deleted)
	}
	for _, f := range foreign {
		if got, ok := zoneRecord(dns, zone, f.ID); !ok || !reflect.DeepEqual(got, f) {
			t.Fatalf("record %s changed: %+v", f.ID, got)
		}
	}
	created := len(dns.created)

	// Publishing again writes nothing.
	object(t, h.root.do("POST", base+"/dns/apply", nil, 200))
	if len(dns.created) != created || len(dns.updated) != 0 {
		t.Fatal("second publish wrote records")
	}

	// An edit updates the Cloudflare record in place.
	h.root.do("PUT", fmt.Sprintf("%s/%d", path, mailerock), map[string]any{"type": "CNAME", "name": "mailerock", "content": "other.myshopify.com"}, 200)
	object(t, h.root.do("POST", base+"/dns/apply", nil, 200))
	if len(dns.updated) != 1 || dns.updated[0].Content != "other.myshopify.com" || len(dns.created) != created {
		t.Fatalf("updated: %+v", dns.updated)
	}

	// Verify DNS reports each record against the zone.
	check := object(t, h.root.do("GET", base+"/dns/check", nil, 200))
	status := map[int64]string{}
	for _, item := range check["custom"].([]any) {
		c := item.(map[string]any)
		status[int64(c["id"].(float64))] = c["status"].(string)
	}
	if !reflect.DeepEqual(status, map[int64]string{mailerock: "ok", dkim: "ok", verify: "ok", shop: "conflict", mx: "conflict"}) {
		t.Fatalf("check: %v", status)
	}

	// Replacing needs an id that is really in the way, and a record in conflict.
	replace := fmt.Sprintf("%s/%d/replace", path, shop)
	h.root.do("POST", replace, map[string]any{"existing_id": "www"}, 422)
	h.root.do("POST", fmt.Sprintf("%s/%d/replace", path, dkim), map[string]any{"existing_id": "www"}, 409)
	h.root.do("POST", replace, map[string]any{"existing_id": "taken"}, 200)
	if got, _ := zoneRecord(dns, zone, "taken"); got.Type != "CNAME" || got.Content != "shops.myshopify.com" || got.Comment != customComment || got.Proxied {
		t.Fatalf("replaced: %+v", got)
	}
	if got, _ := zoneRecord(dns, zone, "www"); !reflect.DeepEqual(got, foreign[2]) {
		t.Fatalf("www changed: %+v", got)
	}

	// Deleting removes only the records the panel published, with their content.
	h.root.do("DELETE", fmt.Sprintf("%s/%d", path, mx), nil, 204)
	if len(dns.deleted) != 0 {
		t.Fatalf("unpublished record deleted %v", dns.deleted)
	}
	h.root.do("DELETE", fmt.Sprintf("%s/%d", path, dkim), nil, 204)
	if len(dns.deleted) != 1 || dns.deleted[0].Content != shopifyDKIM {
		t.Fatalf("deleted: %+v", dns.deleted)
	}
	// An edited record whose Cloudflare content differs is left in Cloudflare.
	h.root.do("PUT", fmt.Sprintf("%s/%d", path, verify), map[string]any{"type": "TXT", "name": "@", "content": "google-site-verification=new"}, 200)
	h.root.do("DELETE", fmt.Sprintf("%s/%d", path, verify), nil, 204)
	if len(dns.deleted) != 1 {
		t.Fatalf("deleted: %+v", dns.deleted)
	}
	for _, f := range foreign[:3] {
		if got, ok := zoneRecord(dns, zone, f.ID); !ok || !reflect.DeepEqual(got, f) {
			t.Fatalf("record %s changed: %+v", f.ID, got)
		}
	}
}

func TestCustomDNSRecordsProxiedAndPublicCheck(t *testing.T) {
	h, dns, _ := integrations(t)
	tenant := h.tenant("A")
	domain := h.domain(tenant, "zentauro.pe")
	base := fmt.Sprintf("/domains/%d", domain)
	id := int64(object(t, h.root.do("POST", base+"/dns/records", map[string]any{"type": "CNAME", "name": "shop", "content": "shops.myshopify.com"}, 201))["id"].(float64))
	// Without a provider the public resolver is asked.
	check := object(t, h.root.do("GET", base+"/dns/check", nil, 200))
	item := check["custom"].([]any)[0].(map[string]any)
	if int64(item["id"].(float64)) != id || item["status"] != "missing" {
		t.Fatalf("public check: %v", item)
	}
	p := provider(t, h.root, tenant)
	h.root.do("PUT", base+"/dns-provider", map[string]any{"provider_id": p}, 200)
	// A proxied record the panel created is fixed when the stored flag changes.
	dns.records["zentauro.pe"] = nil
	object(t, h.root.do("POST", base+"/dns/apply", nil, 200))
	var cfID string
	for _, r := range dns.records["zentauro.pe"] {
		if r.Name == "shop.zentauro.pe" {
			cfID = r.ID
		}
	}
	h.root.do("PUT", fmt.Sprintf("%s/dns/records/%d", base, id), map[string]any{"type": "CNAME", "name": "shop", "content": "shops.myshopify.com", "proxied": true}, 200)
	object(t, h.root.do("POST", base+"/dns/apply", nil, 200))
	if got, _ := zoneRecord(dns, "zentauro.pe", cfID); cfID == "" || !got.Proxied || got.Content != "shops.myshopify.com" {
		t.Fatalf("proxied not fixed: %+v", got)
	}
}
