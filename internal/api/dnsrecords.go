package api

import (
	"errors"
	"fmt"
	"net/http"

	"github.com/InkaNode/kuraka/internal/cloudflare"
	"github.com/InkaNode/kuraka/internal/dnsplan"
	"github.com/InkaNode/kuraka/internal/stalwart"
	"github.com/InkaNode/kuraka/internal/store"
)

// Custom DNS records: extra records a domain keeps next to its mail records.
// Publishing creates or updates only these; it never deletes anything, and a
// record in the way is reported as a conflict until the user replaces it.

func dnsRecordJSON(rec store.DNSRecord) map[string]any {
	return map[string]any{"id": rec.ID, "type": rec.Type, "name": rec.Name, "content": rec.Content, "priority": rec.Priority, "proxied": rec.Proxied, "published": rec.CloudflareID != ""}
}

// customPlan turns stored records into planner input with full host names.
func customPlan(domain string, records []store.DNSRecord) []dnsplan.Custom {
	out := make([]dnsplan.Custom, 0, len(records))
	for _, rec := range records {
		c := dnsplan.Custom{ID: rec.ID, Type: rec.Type, Name: dnsName(domain), Content: rec.Content, Proxied: rec.Proxied, CloudflareID: rec.CloudflareID}
		if rec.Name != "@" {
			c.Name = rec.Name + "." + dnsName(domain)
		}
		if rec.Priority != nil {
			c.Priority = *rec.Priority
		}
		out = append(out, c)
	}
	return out
}

func cloudflareCustom(c dnsplan.Custom) cloudflare.Record {
	return cloudflare.Record{Type: c.Type, Name: c.Name, Content: c.Content, Priority: c.Priority, TTL: 1, Proxied: c.Proxied, Comment: customComment}
}

func (s *Server) parseDNSRecord(r *http.Request, d store.Domain) (store.DNSRecord, error) {
	var in struct {
		Type     string `json:"type"`
		Name     string `json:"name"`
		Content  string `json:"content"`
		Priority *int   `json:"priority"`
		Proxied  bool   `json:"proxied"`
	}
	if err := decode(r, &in); err != nil {
		return store.DNSRecord{}, err
	}
	f, err := dnsplan.NormalizeCustom(d.Name, dnsplan.Fields{Type: in.Type, Name: in.Name, Content: in.Content, Priority: in.Priority, Proxied: in.Proxied})
	var field dnsplan.FieldError
	if errors.As(err, &field) {
		return store.DNSRecord{}, invalid(string(field))
	}
	return store.DNSRecord{DomainID: d.ID, Type: f.Type, Name: f.Name, Content: f.Content, Priority: f.Priority, Proxied: f.Proxied}, err
}

var errDuplicateRecord = conflict("This record already exists")

func duplicate(err error) error {
	if errors.Is(err, store.ErrConflict) {
		return errDuplicateRecord
	}
	return err
}

// customRecord loads the {record} of the authorized domain.
func (s *Server) customRecord(r *http.Request) (store.Domain, store.DNSRecord, error) {
	d, err := s.authorizedDomain(r)
	if err != nil {
		return d, store.DNSRecord{}, err
	}
	id, err := positiveID(r.PathValue("record"), "record")
	if err != nil {
		return d, store.DNSRecord{}, err
	}
	rec, err := s.st.GetDNSRecord(r.Context(), d.ID, id)
	return d, rec, err
}

func (s *Server) listDNSRecords(_ http.ResponseWriter, r *http.Request) (any, error) {
	d, err := s.authorizedDomain(r)
	if err != nil {
		return nil, err
	}
	records, err := s.st.ListDNSRecords(r.Context(), d.ID)
	out := make([]any, 0, len(records))
	for _, rec := range records {
		out = append(out, dnsRecordJSON(rec))
	}
	return out, err
}

func (s *Server) createDNSRecord(_ http.ResponseWriter, r *http.Request) (any, error) {
	d, err := s.authorizedDomain(r)
	if err != nil {
		return nil, err
	}
	rec, err := s.parseDNSRecord(r, d)
	if err != nil {
		return nil, err
	}
	rec, err = s.st.CreateDNSRecord(r.Context(), rec)
	if err != nil {
		return nil, duplicate(err)
	}
	return reply{201, dnsRecordJSON(rec)}, nil
}

func (s *Server) updateDNSRecord(_ http.ResponseWriter, r *http.Request) (any, error) {
	d, old, err := s.customRecord(r)
	if err != nil {
		return nil, err
	}
	rec, err := s.parseDNSRecord(r, d)
	if err != nil {
		return nil, err
	}
	rec.ID = old.ID
	if err := s.st.UpdateDNSRecord(r.Context(), rec); err != nil {
		return nil, duplicate(err)
	}
	rec.CloudflareID = old.CloudflareID
	return dnsRecordJSON(rec), nil
}

// deleteDNSRecord removes the row and, when the panel published it and the
// zone record still has that id and content, the Cloudflare record too. Any
// other Cloudflare record stays.
func (s *Server) deleteDNSRecord(_ http.ResponseWriter, r *http.Request) (any, error) {
	d, rec, err := s.customRecord(r)
	if err != nil {
		return nil, err
	}
	if rec.CloudflareID != "" && d.DNSProviderID != nil {
		client, err := s.dnsClient(r.Context(), d)
		if err != nil {
			return nil, err
		}
		snap, err := loadDNS(r.Context(), client, []string{d.Name})
		if err != nil {
			return nil, err
		}
		c := customPlan(d.Name, []store.DNSRecord{rec})[0]
		for _, e := range snap.actual {
			if e.ID != rec.CloudflareID || !e.Custom || !c.Matches(e) {
				continue
			}
			zone := snap.zoneFor(e.Name)
			if zone == "" {
				return nil, integrationFailure("DNS record has no matching zone", nil)
			}
			if err := client.DeleteRecord(r.Context(), zone, e.ID); err != nil {
				return nil, cloudflareFailure("DNS record removal failed", cfDNSEdit, err)
			}
		}
	}
	return reply{204, nil}, s.st.DeleteDNSRecord(r.Context(), d.ID, rec.ID)
}

// replaceDNSRecord overwrites one conflicting Cloudflare record with the
// custom record. The UI asks for confirmation before calling it.
func (s *Server) replaceDNSRecord(_ http.ResponseWriter, r *http.Request) (any, error) {
	d, rec, err := s.customRecord(r)
	if err != nil {
		return nil, err
	}
	var in struct {
		ExistingID string `json:"existing_id"`
	}
	if err := decode(r, &in); err != nil {
		return nil, err
	}
	client, err := s.dnsClient(r.Context(), d)
	if err != nil {
		return nil, err
	}
	snap, err := loadDNS(r.Context(), client, []string{d.Name})
	if err != nil {
		return nil, err
	}
	c := dnsplan.PlanCustom(customPlan(d.Name, []store.DNSRecord{rec}), snap.actual)[0]
	if c.Op != dnsplan.Conflict {
		return nil, conflict("The record is not in conflict")
	}
	found := false
	for _, e := range c.Conflicts {
		found = found || e.ID == in.ExistingID
	}
	if !found {
		return nil, invalid("existing_id")
	}
	zone := snap.zoneFor(c.Record.Name)
	if zone == "" {
		return nil, integrationFailure("DNS record has no matching zone", nil)
	}
	if _, err := client.UpdateRecord(r.Context(), zone, in.ExistingID, cloudflareCustom(c.Record)); err != nil {
		return nil, cloudflareFailure("DNS update failed", cfDNSEdit, err)
	}
	rec.CloudflareID = in.ExistingID
	return dnsRecordJSON(rec), s.st.SetDNSRecordCloudflareID(r.Context(), rec.ID, in.ExistingID)
}

func customItem(c dnsplan.CustomChange) map[string]any {
	conflicts := make([]any, 0, len(c.Conflicts))
	for _, e := range c.Conflicts {
		conflicts = append(conflicts, map[string]any{"id": e.ID, "type": e.Type, "name": e.Name, "content": e.Content, "priority": e.Priority})
	}
	return map[string]any{"id": c.Record.ID, "op": c.Op, "conflicts": conflicts}
}

// changeCustom plans the custom records against the zone and, when apply is
// set, creates or updates them. The zone is read again after mail records were
// written, so a custom record meets the mail records it sits next to.
func (s *Server) changeCustom(r *http.Request, d store.Domain, client DNSAPI, names []string, snap dnsSnapshot, stale, apply bool) ([]any, int, error) {
	out := []any{}
	records, err := s.st.ListDNSRecords(r.Context(), d.ID)
	if err != nil || len(records) == 0 {
		return out, 0, err
	}
	if stale {
		if snap, err = loadDNS(r.Context(), client, names); err != nil {
			return nil, 0, err
		}
	}
	wrote := 0
	for _, c := range dnsplan.PlanCustom(customPlan(d.Name, records), snap.actual) {
		out = append(out, customItem(c))
		if !apply || c.Op == dnsplan.Conflict {
			continue
		}
		id := c.Record.CloudflareID
		if c.Op == dnsplan.OK {
			id = c.Existing.ID
		} else {
			zone := snap.zoneFor(c.Record.Name)
			if zone == "" {
				return nil, 0, integrationFailure("DNS record has no matching zone", nil)
			}
			var saved cloudflare.Record
			if c.Op == dnsplan.Update {
				saved, err = client.UpdateRecord(r.Context(), zone, c.Existing.ID, cloudflareCustom(c.Record))
				saved.ID = c.Existing.ID
			} else {
				saved, err = client.CreateRecord(r.Context(), zone, cloudflareCustom(c.Record))
			}
			if err != nil {
				return nil, 0, cloudflareFailure("DNS record write failed", cfDNSEdit, err)
			}
			id = saved.ID
			wrote++
		}
		if id != c.Record.CloudflareID {
			if err := s.st.SetDNSRecordCloudflareID(r.Context(), c.Record.ID, id); err != nil {
				return nil, 0, err
			}
		}
	}
	return out, wrote, nil
}

// checkCustom reports each custom record's status the way the mail records
// are checked: against the Cloudflare zone when the domain has a provider,
// against public DNS otherwise.
func (s *Server) checkCustom(r *http.Request, d store.Domain) ([]any, error) {
	out := []any{}
	records, err := s.st.ListDNSRecords(r.Context(), d.ID)
	if err != nil || len(records) == 0 {
		return out, err
	}
	plan := customPlan(d.Name, records)
	add := func(c dnsplan.Custom, status dnsplan.Status, found []string, conflicts any) {
		if found == nil {
			found = []string{}
		}
		out = append(out, map[string]any{"id": c.ID, "status": status, "found": found, "conflicts": conflicts})
	}
	if d.DNSProviderID == nil {
		desired := make([]stalwart.Record, 0, len(plan))
		for _, c := range plan {
			desired = append(desired, stalwart.Record{Name: c.Name, Type: c.Type, Value: c.Content, Priority: c.Priority})
		}
		for i, status := range dnsplan.CheckPublic(r.Context(), s.resolver, desired) {
			add(plan[i], status.Status, status.Found, []any{})
		}
		return out, nil
	}
	client, err := s.dnsClient(r.Context(), d)
	if err != nil {
		return nil, err
	}
	snap, err := loadDNS(r.Context(), client, []string{d.Name})
	if err != nil {
		return nil, err
	}
	for _, c := range dnsplan.PlanCustom(plan, snap.actual) {
		switch {
		case c.Op == dnsplan.OK || (c.Op == dnsplan.Update && c.Record.Matches(*c.Existing)):
			add(c.Record, dnsplan.StatusOK, nil, []any{})
		case c.Op == dnsplan.Create:
			add(c.Record, dnsplan.StatusMissing, nil, []any{})
		case c.Op == dnsplan.Update:
			add(c.Record, dnsplan.StatusDifferent, []string{c.Existing.Content}, []any{})
		default:
			found := make([]string, 0, len(c.Conflicts))
			for _, e := range c.Conflicts {
				found = append(found, fmt.Sprintf("%s %s", e.Type, e.Content))
			}
			add(c.Record, "conflict", found, customItem(c)["conflicts"])
		}
	}
	return out, nil
}
