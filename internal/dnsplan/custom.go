package dnsplan

import (
	"net/netip"
	"slices"
	"strings"

	"github.com/InkaNode/kuraka/internal/stalwart"
)

// FieldError names the input field that failed validation.
type FieldError string

func (e FieldError) Error() string { return "invalid " + string(e) }

// Fields is a custom record as a user types it. Name is relative to the domain
// ('@' for the apex) once normalized.
type Fields struct {
	Type, Name, Content string
	Priority            *int
	Proxied             bool
}

const maxTXT = 2048

// NormalizeCustom validates one custom record of domain and returns it in
// stored form: upper-case type, name relative to the domain, lower-case host
// names without a trailing dot, canonical IP addresses.
func NormalizeCustom(domain string, in Fields) (Fields, error) {
	out := Fields{Type: strings.ToUpper(strings.TrimSpace(in.Type)), Proxied: in.Proxied}
	if !slices.Contains([]string{"A", "AAAA", "CNAME", "MX", "TXT"}, out.Type) {
		return out, FieldError("type")
	}
	domain = dnsName(domain)
	name := dnsName(strings.TrimSpace(in.Name))
	if name == "@" || name == domain {
		name = "@"
	}
	name = strings.TrimSuffix(name, "."+domain)
	if name != "@" && !validHost(name) {
		return out, FieldError("name")
	}
	out.Name = name
	content := strings.TrimSpace(in.Content)
	switch out.Type {
	case "A", "AAAA":
		addr, err := netip.ParseAddr(content)
		if err != nil || addr.Is4() != (out.Type == "A") || addr.Is4In6() || addr.Zone() != "" {
			return out, FieldError("content")
		}
		content = addr.String()
	case "CNAME", "MX":
		if content = dnsName(content); !validHost(content) {
			return out, FieldError("content")
		}
	case "TXT":
		if content == "" || len(content) > maxTXT || strings.ContainsFunc(content, func(r rune) bool { return r < ' ' }) {
			return out, FieldError("content")
		}
	}
	out.Content = content
	if out.Type == "MX" {
		if in.Priority == nil || *in.Priority < 0 || *in.Priority > 65535 {
			return out, FieldError("priority")
		}
		out.Priority = in.Priority
	} else if in.Priority != nil {
		return out, FieldError("priority")
	}
	if out.Proxied && !proxyable(out.Type) {
		return out, FieldError("proxied")
	}
	return out, nil
}

func proxyable(t string) bool { return t == "A" || t == "AAAA" || t == "CNAME" }

// validHost accepts dot-separated DNS labels, underscores included
// (ock._domainkey), up to 253 characters.
func validHost(s string) bool {
	if s == "" || len(s) > 253 {
		return false
	}
	for _, label := range strings.Split(s, ".") {
		if label == "" || len(label) > 63 || label[0] == '-' || label[len(label)-1] == '-' {
			return false
		}
		for _, c := range label {
			if !(c >= 'a' && c <= 'z' || c >= '0' && c <= '9' || c == '-' || c == '_') {
				return false
			}
		}
	}
	return true
}

// Custom is a custom record to publish. Name is the full host name.
type Custom struct {
	ID           int64
	Type, Name   string
	Content      string
	Priority     int
	Proxied      bool
	CloudflareID string
}

func (c Custom) record() stalwart.Record {
	return stalwart.Record{Name: c.Name, Type: c.Type, Value: c.Content, Priority: c.Priority}
}

// Matches reports whether e holds the same type, name and content as c.
func (c Custom) Matches(e Existing) bool { return sameRecord(c.record(), e) }

// CustomChange describes one custom record. Existing is the zone record kept
// (OK) or rewritten (Update); Conflicts holds the records in the way.
type CustomChange struct {
	Op        Op
	Record    Custom
	Existing  *Existing
	Conflicts []Existing
}

// PlanCustom decides, per record, what publishing needs. It never plans a
// deletion and never rewrites a zone record other than the one the panel
// created for the custom record (Existing.Custom, found by the stored id). A
// record in the way is a Conflict and is left alone.
func PlanCustom(records []Custom, actual []Existing) []CustomChange {
	out := make([]CustomChange, 0, len(records))
	for _, c := range records {
		change := CustomChange{Op: Create, Record: c}
		var same, mine *Existing
		var others []Existing
		for i := range actual {
			e := &actual[i]
			if c.CloudflareID != "" && e.ID == c.CloudflareID && e.Custom {
				mine = e
			}
			if dnsName(e.Name) != dnsName(c.Name) {
				continue
			}
			if c.Matches(*e) {
				if same == nil {
					same = e
				}
			} else {
				others = append(others, *e)
			}
		}
		switch {
		case same != nil:
			change.Op, change.Existing = OK, same
			if same.Custom && proxyable(c.Type) && same.Proxied != c.Proxied {
				change.Op = Update
			}
		case mine != nil:
			change.Op, change.Existing = Update, mine
		default:
			for _, e := range others {
				if blocks(recordType(c.Type), recordType(e.Type)) {
					change.Conflicts = append(change.Conflicts, e)
				}
			}
			if len(change.Conflicts) > 0 {
				change.Op = Conflict
			}
		}
		out = append(out, change)
	}
	return out
}

// blocks reports whether an existing record of type e, with other content,
// stops a custom record of type t from being added. A CNAME takes the whole
// name; otherwise only TXT never conflicts.
func blocks(t, e string) bool {
	if t == "CNAME" || e == "CNAME" {
		return true
	}
	switch t {
	case "A", "AAAA":
		return e == "A" || e == "AAAA"
	case "MX":
		return e == "MX"
	}
	return false
}
