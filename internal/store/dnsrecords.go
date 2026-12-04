package store

import (
	"context"
	"database/sql"
	"time"
)

// DNSRecord is a custom DNS record of a domain. Name is relative to the domain
// ('@' for the apex); Priority is set for MX only; CloudflareID is the record
// the panel published for it.
type DNSRecord struct {
	ID           int64
	DomainID     int64
	Type         string
	Name         string
	Content      string
	Priority     *int
	Proxied      bool
	CloudflareID string
	CreatedAt    time.Time
	UpdatedAt    time.Time
}

const dnsRecordColumns = `id, domain_id, type, name, content, priority, proxied, cloudflare_id, created_at, updated_at`

func scanDNSRecord(row scanner) (DNSRecord, error) {
	var rec DNSRecord
	var priority sql.NullInt64
	var cloudflareID sql.NullString
	var created, updated int64
	err := row.Scan(&rec.ID, &rec.DomainID, &rec.Type, &rec.Name, &rec.Content, &priority, &rec.Proxied, &cloudflareID, &created, &updated)
	if priority.Valid {
		p := int(priority.Int64)
		rec.Priority = &p
	}
	rec.CloudflareID = cloudflareID.String
	rec.CreatedAt, rec.UpdatedAt = utcTime(created), utcTime(updated)
	return rec, err
}

func nullablePriority(p *int) any {
	if p == nil {
		return nil
	}
	return *p
}

func (s *Store) CreateDNSRecord(ctx context.Context, rec DNSRecord) (DNSRecord, error) {
	rec.CreatedAt = creationTime(rec.CreatedAt)
	rec.UpdatedAt = rec.CreatedAt
	result, err := s.db.ExecContext(ctx, `INSERT INTO dns_records
		(domain_id, type, name, content, priority, proxied, cloudflare_id, created_at, updated_at)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?)`, rec.DomainID, rec.Type, rec.Name, rec.Content,
		nullablePriority(rec.Priority), rec.Proxied, nullableString(rec.CloudflareID), rec.CreatedAt.Unix(), rec.UpdatedAt.Unix())
	if err != nil {
		return DNSRecord{}, storeError("create DNS record", err)
	}
	rec.ID, err = result.LastInsertId()
	return rec, storeError("create DNS record", err)
}

// GetDNSRecord returns the record id of the domain.
func (s *Store) GetDNSRecord(ctx context.Context, domainID, id int64) (DNSRecord, error) {
	rec, err := scanDNSRecord(s.db.QueryRowContext(ctx, `SELECT `+dnsRecordColumns+` FROM dns_records WHERE domain_id = ? AND id = ?`, domainID, id))
	return rec, storeError("get DNS record", err)
}

func (s *Store) ListDNSRecords(ctx context.Context, domainID int64) ([]DNSRecord, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT `+dnsRecordColumns+` FROM dns_records WHERE domain_id = ? ORDER BY id`, domainID)
	if err != nil {
		return nil, storeError("list DNS records", err)
	}
	defer rows.Close()
	out := make([]DNSRecord, 0)
	for rows.Next() {
		rec, err := scanDNSRecord(rows)
		if err != nil {
			return nil, storeError("list DNS records", err)
		}
		out = append(out, rec)
	}
	return out, storeError("list DNS records", rows.Err())
}

// UpdateDNSRecord saves the editable fields; the Cloudflare id is kept.
func (s *Store) UpdateDNSRecord(ctx context.Context, rec DNSRecord) error {
	return s.execOne(ctx, "update DNS record", `UPDATE dns_records SET type = ?, name = ?, content = ?, priority = ?, proxied = ?, updated_at = ?
		WHERE domain_id = ? AND id = ?`, rec.Type, rec.Name, rec.Content, nullablePriority(rec.Priority), rec.Proxied, time.Now().Unix(), rec.DomainID, rec.ID)
}

func (s *Store) SetDNSRecordCloudflareID(ctx context.Context, id int64, cloudflareID string) error {
	return s.execOne(ctx, "set DNS record Cloudflare id", `UPDATE dns_records SET cloudflare_id = ? WHERE id = ?`, nullableString(cloudflareID), id)
}

func (s *Store) DeleteDNSRecord(ctx context.Context, domainID, id int64) error {
	return s.execOne(ctx, "delete DNS record", `DELETE FROM dns_records WHERE domain_id = ? AND id = ?`, domainID, id)
}
