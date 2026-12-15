-- Rizamo social accounts and per-(account_id, kind) Libredesk inboxes.
-- Legacy Meta DM inboxes remain in rizamo_channels / rizamo_threads.

CREATE TABLE rizamo_accounts (
    id INTEGER PRIMARY KEY,
    domain_id INTEGER NOT NULL REFERENCES domains(id) ON DELETE CASCADE,
    account_id TEXT NOT NULL UNIQUE,
    profile_id TEXT NOT NULL,
    network TEXT NOT NULL,
    handle TEXT NOT NULL DEFAULT '',
    name TEXT NOT NULL DEFAULT '',
    created_at INTEGER NOT NULL
);
CREATE INDEX rizamo_accounts_domain_id ON rizamo_accounts(domain_id);

CREATE TABLE rizamo_inboxes (
    id INTEGER PRIMARY KEY,
    account_id TEXT NOT NULL REFERENCES rizamo_accounts(account_id) ON DELETE CASCADE,
    domain_id INTEGER NOT NULL REFERENCES domains(id) ON DELETE CASCADE,
    helpdesk_id INTEGER NOT NULL REFERENCES helpdesks(id) ON DELETE CASCADE,
    inbox_id INTEGER NOT NULL DEFAULT 0,
    kind TEXT NOT NULL CHECK (kind IN ('comment', 'review', 'dm')),
    name TEXT NOT NULL,
    provision_id TEXT NOT NULL UNIQUE,
    status TEXT NOT NULL DEFAULT 'provisioning' CHECK (status IN ('provisioning', 'active', 'disabled')),
    bearer_hash TEXT NOT NULL UNIQUE,
    webhook_secret_enc TEXT NOT NULL,
    created_at INTEGER NOT NULL,
    UNIQUE(account_id, kind)
);
CREATE UNIQUE INDEX rizamo_inboxes_helpdesk_inbox ON rizamo_inboxes(helpdesk_id, inbox_id) WHERE inbox_id > 0;
CREATE INDEX rizamo_inboxes_domain_id ON rizamo_inboxes(domain_id);
CREATE INDEX rizamo_inboxes_helpdesk_id ON rizamo_inboxes(helpdesk_id);

-- Tenants whose admins may connect new Rizamo accounts, which Rizamo may bill.
CREATE TABLE rizamo_connect (
    tenant_id INTEGER PRIMARY KEY REFERENCES tenants(id) ON DELETE CASCADE,
    created_at INTEGER NOT NULL
);
