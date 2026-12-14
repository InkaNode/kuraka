package store

import (
	"context"
	"strings"
)

// InboxDomains maps the Libredesk inbox ids of a helpdesk to the name of the
// domain each belongs to: mailbox links, live chats, WhatsApp and Instagram or
// Messenger channels. Inboxes still being created (id 0) are left out.
func (s *Store) InboxDomains(ctx context.Context, helpdeskID int64) (map[int64]string, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT x.inbox_id, d.name FROM (
		SELECT domain_id, inbox_id FROM helpdesk_links WHERE helpdesk_id = ?1
		UNION SELECT domain_id, inbox_id FROM livechats WHERE helpdesk_id = ?1
		UNION SELECT domain_id, inbox_id FROM meta_channels WHERE helpdesk_id = ?1
		UNION SELECT domain_id, inbox_id FROM rizamo_channels WHERE helpdesk_id = ?1
		UNION SELECT domain_id, inbox_id FROM rizamo_inboxes WHERE helpdesk_id = ?1
	) x JOIN domains d ON d.id = x.domain_id WHERE x.inbox_id > 0`, helpdeskID)
	if err != nil {
		return nil, storeError("list inbox domains", err)
	}
	defer rows.Close()
	out := map[int64]string{}
	for rows.Next() {
		var id int64
		var name string
		if err := rows.Scan(&id, &name); err != nil {
			return nil, storeError("list inbox domains", err)
		}
		out[id] = strings.ToLower(name)
	}
	return out, storeError("list inbox domains", rows.Err())
}
