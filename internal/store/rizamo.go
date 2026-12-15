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

// RizamoAccount is a connected Rizamo social account bound to a domain.
type RizamoAccount struct {
	ID        int64
	DomainID  int64
	AccountID string
	ProfileID string
	Network   string
	Handle    string
	Name      string
	CreatedAt time.Time
}

// RizamoInbox is a Libredesk social inbox bound to one (account_id, kind).
type RizamoInbox struct {
	ID               int64
	AccountID        string
	DomainID         int64
	HelpdeskID       int64
	InboxID          int64
	Kind             string
	Name             string
	ProvisionID      string
	Status           string
	BearerHash       string
	WebhookSecretEnc string
	CreatedAt        time.Time
}

const rizamoAccountColumns = `id, domain_id, account_id, profile_id, network, handle, name, created_at`

func scanRizamoAccount(row scanner) (RizamoAccount, error) {
	var a RizamoAccount
	var created int64
	err := row.Scan(&a.ID, &a.DomainID, &a.AccountID, &a.ProfileID, &a.Network, &a.Handle, &a.Name, &created)
	a.CreatedAt = utcTime(created)
	return a, err
}

const rizamoInboxColumns = `id, account_id, domain_id, helpdesk_id, inbox_id, kind, name,
	provision_id, status, bearer_hash, webhook_secret_enc, created_at`

func scanRizamoInbox(row scanner) (RizamoInbox, error) {
	var in RizamoInbox
	var created int64
	err := row.Scan(&in.ID, &in.AccountID, &in.DomainID, &in.HelpdeskID, &in.InboxID, &in.Kind, &in.Name,
		&in.ProvisionID, &in.Status, &in.BearerHash, &in.WebhookSecretEnc, &created)
	in.CreatedAt = utcTime(created)
	return in, err
}

func (s *Store) GetRizamoAccount(ctx context.Context, accountID string) (RizamoAccount, error) {
	a, err := scanRizamoAccount(s.db.QueryRowContext(ctx, `SELECT `+rizamoAccountColumns+` FROM rizamo_accounts WHERE account_id = ?`, accountID))
	return a, storeError("get rizamo account", err)
}

// ReserveRizamoInbox ensures the account belongs to the domain and reserves
// (account_id, kind). A repeated reserve for the same domain returns the
// existing row; another domain's account returns ErrConflict.
func (s *Store) ReserveRizamoInbox(ctx context.Context, acc RizamoAccount, in RizamoInbox) (RizamoInbox, error) {
	if in.AccountID == "" {
		in.AccountID = acc.AccountID
	}
	if in.DomainID == 0 {
		in.DomainID = acc.DomainID
	}
	if in.Status == "" {
		in.Status = "provisioning"
	}
	now := creationTime(in.CreatedAt)

	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return RizamoInbox{}, storeError("reserve rizamo inbox", err)
	}
	defer tx.Rollback()

	existingAcc, err := scanRizamoAccount(tx.QueryRowContext(ctx, `SELECT `+rizamoAccountColumns+` FROM rizamo_accounts WHERE account_id = ?`, acc.AccountID))
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return RizamoInbox{}, storeError("reserve rizamo inbox", err)
	}
	if err == nil {
		if existingAcc.DomainID != acc.DomainID {
			return RizamoInbox{}, storeError("reserve rizamo inbox", ErrConflict)
		}
		if _, err := tx.ExecContext(ctx, `UPDATE rizamo_accounts SET
			profile_id = CASE WHEN ? != '' THEN ? ELSE profile_id END,
			network = CASE WHEN ? != '' THEN ? ELSE network END,
			handle = CASE WHEN ? != '' THEN ? ELSE handle END,
			name = CASE WHEN ? != '' THEN ? ELSE name END
			WHERE account_id = ?`,
			acc.ProfileID, acc.ProfileID, acc.Network, acc.Network,
			acc.Handle, acc.Handle, acc.Name, acc.Name, acc.AccountID); err != nil {
			return RizamoInbox{}, storeError("reserve rizamo inbox", err)
		}
	} else {
		accCreated := creationTime(acc.CreatedAt)
		if _, err := tx.ExecContext(ctx, `INSERT INTO rizamo_accounts
			(domain_id, account_id, profile_id, network, handle, name, created_at) VALUES (?, ?, ?, ?, ?, ?, ?)`,
			acc.DomainID, acc.AccountID, acc.ProfileID, acc.Network, acc.Handle, acc.Name, accCreated.Unix()); err != nil {
			return RizamoInbox{}, storeError("reserve rizamo inbox", err)
		}
	}

	existingIn, err := scanRizamoInbox(tx.QueryRowContext(ctx, `SELECT `+rizamoInboxColumns+` FROM rizamo_inboxes WHERE account_id = ? AND kind = ?`, in.AccountID, in.Kind))
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return RizamoInbox{}, storeError("reserve rizamo inbox", err)
	}
	if err == nil {
		if existingIn.DomainID != in.DomainID {
			return RizamoInbox{}, storeError("reserve rizamo inbox", ErrConflict)
		}
		if err := tx.Commit(); err != nil {
			return RizamoInbox{}, storeError("reserve rizamo inbox", err)
		}
		return existingIn, nil
	}

	in.CreatedAt = now
	res, err := tx.ExecContext(ctx, `INSERT INTO rizamo_inboxes
		(account_id, domain_id, helpdesk_id, inbox_id, kind, name, provision_id, status, bearer_hash, webhook_secret_enc, created_at)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		in.AccountID, in.DomainID, in.HelpdeskID, in.InboxID, in.Kind, in.Name,
		in.ProvisionID, in.Status, in.BearerHash, in.WebhookSecretEnc, in.CreatedAt.Unix())
	if err != nil {
		return RizamoInbox{}, storeError("reserve rizamo inbox", err)
	}
	in.ID, err = res.LastInsertId()
	if err != nil {
		return RizamoInbox{}, storeError("reserve rizamo inbox", err)
	}
	if err := tx.Commit(); err != nil {
		return RizamoInbox{}, storeError("reserve rizamo inbox", err)
	}
	return in, nil
}

func (s *Store) rizamoInbox(ctx context.Context, where string, args ...any) (RizamoInbox, error) {
	in, err := scanRizamoInbox(s.db.QueryRowContext(ctx, `SELECT `+rizamoInboxColumns+` FROM rizamo_inboxes `+where, args...))
	return in, storeError("get rizamo inbox", err)
}

func (s *Store) GetRizamoInbox(ctx context.Context, id int64) (RizamoInbox, error) {
	return s.rizamoInbox(ctx, `WHERE id = ?`, id)
}

func (s *Store) GetRizamoInboxByAccountKind(ctx context.Context, accountID, kind string) (RizamoInbox, error) {
	return s.rizamoInbox(ctx, `WHERE account_id = ? AND kind = ?`, accountID, kind)
}

func (s *Store) GetRizamoInboxByInbox(ctx context.Context, helpdeskID, inboxID int64) (RizamoInbox, error) {
	return s.rizamoInbox(ctx, `WHERE helpdesk_id = ? AND inbox_id = ?`, helpdeskID, inboxID)
}

func (s *Store) GetRizamoInboxByBearer(ctx context.Context, bearerHash string) (RizamoInbox, error) {
	return s.rizamoInbox(ctx, `WHERE bearer_hash = ?`, bearerHash)
}

// ListRizamoInboxes returns the domain's social inboxes, or all when domainID is 0.
func (s *Store) ListRizamoInboxes(ctx context.Context, domainID int64) ([]RizamoInbox, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT `+rizamoInboxColumns+` FROM rizamo_inboxes
		WHERE ? = 0 OR domain_id = ? ORDER BY id`, domainID, domainID)
	if err != nil {
		return nil, storeError("list rizamo inboxes", err)
	}
	defer rows.Close()
	out := make([]RizamoInbox, 0)
	for rows.Next() {
		in, err := scanRizamoInbox(rows)
		if err != nil {
			return nil, storeError("list rizamo inboxes", err)
		}
		out = append(out, in)
	}
	return out, storeError("list rizamo inboxes", rows.Err())
}

func (s *Store) ActivateRizamoInbox(ctx context.Context, id, inboxID int64) error {
	return s.execOne(ctx, "activate rizamo inbox", `UPDATE rizamo_inboxes SET inbox_id = ?, status = 'active' WHERE id = ?`, inboxID, id)
}

func (s *Store) RenameRizamoInbox(ctx context.Context, id int64, name string) error {
	return s.execOne(ctx, "rename rizamo inbox", `UPDATE rizamo_inboxes SET name = ? WHERE id = ?`, name, id)
}

func (s *Store) DisableRizamoInbox(ctx context.Context, id int64) error {
	return s.execOne(ctx, "disable rizamo inbox", `UPDATE rizamo_inboxes SET status = 'disabled' WHERE id = ?`, id)
}

func (s *Store) DeleteRizamoInbox(ctx context.Context, id int64) error {
	return s.execOne(ctx, "delete rizamo inbox", `DELETE FROM rizamo_inboxes WHERE id = ?`, id)
}

// PruneRizamoAccount forgets an account that has no inbox left, so another
// domain can take it.
func (s *Store) PruneRizamoAccount(ctx context.Context, accountID string) error {
	_, err := s.db.ExecContext(ctx, `DELETE FROM rizamo_accounts WHERE account_id = ?
		AND NOT EXISTS (SELECT 1 FROM rizamo_inboxes WHERE account_id = ?)`, accountID, accountID)
	return storeError("prune rizamo account", err)
}

// RizamoConnect tells whether the tenant's admins may connect new accounts.
func (s *Store) RizamoConnect(ctx context.Context, tenantID int64) (bool, error) {
	var n int
	err := s.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM rizamo_connect WHERE tenant_id = ?`, tenantID).Scan(&n)
	return n > 0, storeError("get rizamo connect", err)
}

// RizamoConnectTenants lists the tenants whose admins may connect new accounts.
func (s *Store) RizamoConnectTenants(ctx context.Context) ([]int64, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT tenant_id FROM rizamo_connect ORDER BY tenant_id`)
	if err != nil {
		return nil, storeError("list rizamo connect", err)
	}
	defer rows.Close()
	out := make([]int64, 0)
	for rows.Next() {
		var id int64
		if err := rows.Scan(&id); err != nil {
			return nil, storeError("list rizamo connect", err)
		}
		out = append(out, id)
	}
	return out, storeError("list rizamo connect", rows.Err())
}

func (s *Store) SetRizamoConnect(ctx context.Context, tenantID int64, allowed bool) error {
	var err error
	if allowed {
		_, err = s.db.ExecContext(ctx, `INSERT INTO rizamo_connect(tenant_id, created_at) VALUES (?, ?)
			ON CONFLICT(tenant_id) DO NOTHING`, tenantID, creationTime(time.Time{}).Unix())
	} else {
		_, err = s.db.ExecContext(ctx, `DELETE FROM rizamo_connect WHERE tenant_id = ?`, tenantID)
	}
	return storeError("set rizamo connect", err)
}
