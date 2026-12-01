package store

import (
	"context"
	"database/sql"
	"errors"
	"time"
)

// RizamoChannel is a Rizamo account linked to a Libredesk inbox.
type RizamoChannel struct {
	ID              int64
	DomainID        int64
	HelpdeskID      int64
	InboxID         int64
	Network         string
	AccountID       string
	ProfileID       string
	Name            string
	AccountHandle   string
	AccountName     string
	PageID          string
	AccessTokenHash string
	AppSecretEnc    string
	CreatedAt       time.Time
}

// RizamoEvent is a webhook delivery still to be forwarded to Libredesk.
type RizamoEvent struct {
	ID        string
	Payload   string
	Attempts  int
	CreatedAt time.Time
}

// RizamoProfile returns the tenant's Rizamo profile id, or "" when it has none.
func (s *Store) RizamoProfile(ctx context.Context, tenantID int64) (string, error) {
	var id string
	err := s.db.QueryRowContext(ctx, `SELECT profile_id FROM rizamo_profiles WHERE tenant_id = ?`, tenantID).Scan(&id)
	if errors.Is(err, sql.ErrNoRows) {
		return "", nil
	}
	return id, storeError("get rizamo profile", err)
}

func (s *Store) SetRizamoProfile(ctx context.Context, tenantID int64, profileID string) error {
	_, err := s.db.ExecContext(ctx, `INSERT INTO rizamo_profiles(tenant_id, profile_id, created_at) VALUES (?, ?, ?)
		ON CONFLICT(tenant_id) DO UPDATE SET profile_id = excluded.profile_id`, tenantID, profileID, creationTime(time.Time{}).Unix())
	return storeError("set rizamo profile", err)
}

const rizamoChannelColumns = `id, domain_id, helpdesk_id, inbox_id, network, account_id, profile_id, name,
	account_handle, account_name, page_id, access_token_hash, app_secret_enc, created_at`

func scanRizamoChannel(row scanner) (RizamoChannel, error) {
	var c RizamoChannel
	var created int64
	err := row.Scan(&c.ID, &c.DomainID, &c.HelpdeskID, &c.InboxID, &c.Network, &c.AccountID, &c.ProfileID, &c.Name,
		&c.AccountHandle, &c.AccountName, &c.PageID, &c.AccessTokenHash, &c.AppSecretEnc, &created)
	c.CreatedAt = utcTime(created)
	return c, err
}

// CreateRizamoChannel returns ErrConflict when the account is already linked.
func (s *Store) CreateRizamoChannel(ctx context.Context, c RizamoChannel) (RizamoChannel, error) {
	c.CreatedAt = creationTime(c.CreatedAt)
	result, err := s.db.ExecContext(ctx, `INSERT INTO rizamo_channels
		(domain_id, helpdesk_id, inbox_id, network, account_id, profile_id, name, account_handle, account_name,
		page_id, access_token_hash, app_secret_enc, created_at) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		c.DomainID, c.HelpdeskID, c.InboxID, c.Network, c.AccountID, c.ProfileID, c.Name, c.AccountHandle, c.AccountName,
		c.PageID, c.AccessTokenHash, c.AppSecretEnc, c.CreatedAt.Unix())
	if err != nil {
		return RizamoChannel{}, storeError("create rizamo channel", err)
	}
	c.ID, err = result.LastInsertId()
	return c, storeError("create rizamo channel", err)
}

func (s *Store) rizamoChannel(ctx context.Context, where string, arg any) (RizamoChannel, error) {
	c, err := scanRizamoChannel(s.db.QueryRowContext(ctx, `SELECT `+rizamoChannelColumns+` FROM rizamo_channels `+where, arg))
	return c, storeError("get rizamo channel", err)
}

func (s *Store) GetRizamoChannel(ctx context.Context, id int64) (RizamoChannel, error) {
	return s.rizamoChannel(ctx, `WHERE id = ?`, id)
}

func (s *Store) GetRizamoChannelByAccount(ctx context.Context, accountID string) (RizamoChannel, error) {
	return s.rizamoChannel(ctx, `WHERE account_id = ?`, accountID)
}

func (s *Store) GetRizamoChannelByToken(ctx context.Context, tokenHash string) (RizamoChannel, error) {
	return s.rizamoChannel(ctx, `WHERE access_token_hash = ?`, tokenHash)
}

// ListRizamoChannels returns the domain's channels, or every channel when
// domainID is 0.
func (s *Store) ListRizamoChannels(ctx context.Context, domainID int64) ([]RizamoChannel, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT `+rizamoChannelColumns+` FROM rizamo_channels
		WHERE ? = 0 OR domain_id = ? ORDER BY id`, domainID, domainID)
	if err != nil {
		return nil, storeError("list rizamo channels", err)
	}
	defer rows.Close()
	out := make([]RizamoChannel, 0)
	for rows.Next() {
		c, err := scanRizamoChannel(rows)
		if err != nil {
			return nil, storeError("list rizamo channels", err)
		}
		out = append(out, c)
	}
	return out, storeError("list rizamo channels", rows.Err())
}

func (s *Store) SetRizamoInbox(ctx context.Context, id, inboxID int64) error {
	return s.execOne(ctx, "set rizamo inbox", `UPDATE rizamo_channels SET inbox_id = ? WHERE id = ?`, inboxID, id)
}

func (s *Store) DeleteRizamoChannel(ctx context.Context, id int64) error {
	return s.execOne(ctx, "delete rizamo channel", `DELETE FROM rizamo_channels WHERE id = ?`, id)
}

// SaveRizamoThread records a thread of a channel; an empty name keeps the old one.
func (s *Store) SaveRizamoThread(ctx context.Context, channelID int64, threadID, name string) error {
	_, err := s.db.ExecContext(ctx, `INSERT INTO rizamo_threads(channel_id, thread_id, contact_name) VALUES (?, ?, ?)
		ON CONFLICT(channel_id, thread_id) DO UPDATE SET contact_name = excluded.contact_name
		WHERE excluded.contact_name != ''`, channelID, threadID, name)
	return storeError("save rizamo thread", err)
}

// RizamoThreadName returns the contact's name, or ErrNotFound for a thread the
// channel never received a message in.
func (s *Store) RizamoThreadName(ctx context.Context, channelID int64, threadID string) (string, error) {
	var name string
	err := s.db.QueryRowContext(ctx, `SELECT contact_name FROM rizamo_threads WHERE channel_id = ? AND thread_id = ?`,
		channelID, threadID).Scan(&name)
	return name, storeError("get rizamo thread", err)
}

// AddRizamoEvent records a delivery once; a repeated id changes nothing.
func (s *Store) AddRizamoEvent(ctx context.Context, id, payload string, now time.Time) error {
	_, err := s.db.ExecContext(ctx, `INSERT INTO rizamo_events(id, payload, next_attempt, created_at) VALUES (?, ?, ?, ?)
		ON CONFLICT(id) DO NOTHING`, id, payload, now.Unix(), now.Unix())
	return storeError("add rizamo event", err)
}

func (s *Store) DueRizamoEvents(ctx context.Context, now time.Time, limit int) ([]RizamoEvent, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT id, payload, attempts, created_at FROM rizamo_events
		WHERE payload != '' AND next_attempt <= ? ORDER BY next_attempt, created_at, rowid LIMIT ?`, now.Unix(), limit)
	if err != nil {
		return nil, storeError("list rizamo events", err)
	}
	defer rows.Close()
	var out []RizamoEvent
	for rows.Next() {
		var e RizamoEvent
		var created int64
		if err := rows.Scan(&e.ID, &e.Payload, &e.Attempts, &created); err != nil {
			return nil, storeError("list rizamo events", err)
		}
		e.CreatedAt = utcTime(created)
		out = append(out, e)
	}
	return out, storeError("list rizamo events", rows.Err())
}

func (s *Store) RetryRizamoEvent(ctx context.Context, id string, next time.Time) error {
	return s.execOne(ctx, "retry rizamo event", `UPDATE rizamo_events SET attempts = attempts + 1, next_attempt = ? WHERE id = ?`, next.Unix(), id)
}

// FinishRizamoEvent forgets the message but keeps the id to skip repeats.
func (s *Store) FinishRizamoEvent(ctx context.Context, id string) error {
	return s.execOne(ctx, "finish rizamo event", `UPDATE rizamo_events SET payload = '' WHERE id = ?`, id)
}

func (s *Store) PruneRizamoEvents(ctx context.Context, before time.Time) error {
	_, err := s.db.ExecContext(ctx, `DELETE FROM rizamo_events WHERE payload = '' AND created_at < ?`, before.Unix())
	return storeError("prune rizamo events", err)
}
