-- Social inboxes can also hold an account's mentions. SQLite changes a CHECK
-- only by rebuilding the table.
CREATE TABLE rizamo_inboxes_new (
    id INTEGER PRIMARY KEY,
    account_id TEXT NOT NULL REFERENCES rizamo_accounts(account_id) ON DELETE CASCADE,
    domain_id INTEGER NOT NULL REFERENCES domains(id) ON DELETE CASCADE,
    helpdesk_id INTEGER NOT NULL REFERENCES helpdesks(id) ON DELETE CASCADE,
    inbox_id INTEGER NOT NULL DEFAULT 0,
    kind TEXT NOT NULL CHECK (kind IN ('comment', 'review', 'dm', 'mention')),
    name TEXT NOT NULL,
    provision_id TEXT NOT NULL UNIQUE,
    status TEXT NOT NULL DEFAULT 'provisioning' CHECK (status IN ('provisioning', 'active', 'disabled')),
    bearer_hash TEXT NOT NULL UNIQUE,
    webhook_secret_enc TEXT NOT NULL,
    created_at INTEGER NOT NULL,
    UNIQUE(account_id, kind)
);
INSERT INTO rizamo_inboxes_new (id, account_id, domain_id, helpdesk_id, inbox_id, kind, name, provision_id, status, bearer_hash, webhook_secret_enc, created_at)
    SELECT id, account_id, domain_id, helpdesk_id, inbox_id, kind, name, provision_id, status, bearer_hash, webhook_secret_enc, created_at FROM rizamo_inboxes;
DROP TABLE rizamo_inboxes;
ALTER TABLE rizamo_inboxes_new RENAME TO rizamo_inboxes;
CREATE UNIQUE INDEX rizamo_inboxes_helpdesk_inbox ON rizamo_inboxes(helpdesk_id, inbox_id) WHERE inbox_id > 0;
CREATE INDEX rizamo_inboxes_domain_id ON rizamo_inboxes(domain_id);
CREATE INDEX rizamo_inboxes_helpdesk_id ON rizamo_inboxes(helpdesk_id);
