package store

import (
	"context"
	"time"
)

// WAChannel is a WhatsApp number paired by QR code. The token and secret are
// sealed; JID is empty until the QR code is scanned and after a logout.
type WAChannel struct {
	ID             int64
	DomainID       int64
	HelpdeskID     int64
	MetaChannelID  int64 // 0 while the channel is being created
	InboxID        int64
	Name           string
	PhoneNumberID  string
	WABAID         string
	AccessTokenEnc string
	AppSecretEnc   string
	JID            string
	CreatedAt      time.Time
}

const waChannelColumns = `id, domain_id, helpdesk_id, COALESCE(meta_channel_id, 0), inbox_id, name, phone_number_id, waba_id, access_token_enc, app_secret_enc, jid, created_at`

func scanWAChannel(row scanner) (WAChannel, error) {
	var c WAChannel
	var created int64
	err := row.Scan(&c.ID, &c.DomainID, &c.HelpdeskID, &c.MetaChannelID, &c.InboxID, &c.Name, &c.PhoneNumberID,
		&c.WABAID, &c.AccessTokenEnc, &c.AppSecretEnc, &c.JID, &created)
	c.CreatedAt = utcTime(created)
	return c, err
}

func (s *Store) CreateWAChannel(ctx context.Context, c WAChannel) (WAChannel, error) {
	c.CreatedAt = creationTime(c.CreatedAt)
	result, err := s.db.ExecContext(ctx, `INSERT INTO wa_channels
		(domain_id, helpdesk_id, name, phone_number_id, waba_id, access_token_enc, app_secret_enc, created_at)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?)`, c.DomainID, c.HelpdeskID, c.Name, c.PhoneNumberID, c.WABAID,
		c.AccessTokenEnc, c.AppSecretEnc, c.CreatedAt.Unix())
	if err != nil {
		return WAChannel{}, storeError("create whatsapp channel", err)
	}
	c.ID, err = result.LastInsertId()
	return c, storeError("create whatsapp channel", err)
}

// LinkWAChannel ties a channel to its meta_channels row and Libredesk inbox.
func (s *Store) LinkWAChannel(ctx context.Context, id, metaChannelID, inboxID int64) error {
	return s.execOne(ctx, "link whatsapp channel", `UPDATE wa_channels SET meta_channel_id = ?, inbox_id = ? WHERE id = ?`, metaChannelID, inboxID, id)
}

func (s *Store) SetWAChannelJID(ctx context.Context, id int64, jid string) error {
	return s.execOne(ctx, "set whatsapp channel device", `UPDATE wa_channels SET jid = ? WHERE id = ?`, jid, id)
}

func (s *Store) GetWAChannelByMeta(ctx context.Context, metaChannelID int64) (WAChannel, error) {
	c, err := scanWAChannel(s.db.QueryRowContext(ctx, `SELECT `+waChannelColumns+` FROM wa_channels WHERE meta_channel_id = ?`, metaChannelID))
	return c, storeError("get whatsapp channel", err)
}

// ListWAChannels returns the finished channels of a domain, or of all domains
// when domainID is 0.
func (s *Store) ListWAChannels(ctx context.Context, domainID int64) ([]WAChannel, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT `+waChannelColumns+` FROM wa_channels
		WHERE meta_channel_id IS NOT NULL AND (? = 0 OR domain_id = ?) ORDER BY id`, domainID, domainID)
	if err != nil {
		return nil, storeError("list whatsapp channels", err)
	}
	defer rows.Close()
	out := make([]WAChannel, 0)
	for rows.Next() {
		c, err := scanWAChannel(rows)
		if err != nil {
			return nil, storeError("list whatsapp channels", err)
		}
		out = append(out, c)
	}
	return out, storeError("list whatsapp channels", rows.Err())
}

func (s *Store) DeleteWAChannel(ctx context.Context, id int64) error {
	return s.execOne(ctx, "delete whatsapp channel", `DELETE FROM wa_channels WHERE id = ?`, id)
}

func (s *Store) SaveWALID(ctx context.Context, channelID int64, lid string) error {
	_, err := s.db.ExecContext(ctx, `INSERT INTO wa_channel_lids (wa_channel_id, lid) VALUES (?, ?)
		ON CONFLICT (wa_channel_id, lid) DO NOTHING`, channelID, lid)
	return storeError("save whatsapp channel lid", err)
}

func (s *Store) HasWALID(ctx context.Context, channelID int64, lid string) (bool, error) {
	var exists bool
	err := s.db.QueryRowContext(ctx, `SELECT EXISTS (
		SELECT 1 FROM wa_channel_lids WHERE wa_channel_id = ? AND lid = ?
	)`, channelID, lid).Scan(&exists)
	return exists, storeError("check whatsapp channel lid", err)
}
