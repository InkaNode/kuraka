-- Instagram and Facebook Messenger through Rizamo. Each tenant gets its own
-- Rizamo profile, created when it first connects an account.
CREATE TABLE rizamo_profiles (
    tenant_id INTEGER PRIMARY KEY REFERENCES tenants(id) ON DELETE CASCADE,
    profile_id TEXT NOT NULL UNIQUE,
    created_at INTEGER NOT NULL
);

-- A Rizamo account linked to a Libredesk Messenger or Instagram inbox. The page
-- id, access token and app secret are Kuraka's own: Libredesk uses the token to
-- call Kuraka's Graph API stand-in (only its hash is kept here) and the secret
-- (sealed with the secret box) to verify the webhooks Kuraka sends it.
-- inbox_id is 0 only while a channel is created.
CREATE TABLE rizamo_channels (
    id INTEGER PRIMARY KEY,
    domain_id INTEGER NOT NULL REFERENCES domains(id) ON DELETE CASCADE,
    helpdesk_id INTEGER NOT NULL REFERENCES helpdesks(id) ON DELETE CASCADE,
    inbox_id INTEGER NOT NULL DEFAULT 0,
    network TEXT NOT NULL CHECK (network IN ('instagram', 'facebook')),
    account_id TEXT NOT NULL UNIQUE,
    profile_id TEXT NOT NULL,
    name TEXT NOT NULL,
    account_handle TEXT NOT NULL,
    account_name TEXT NOT NULL,
    page_id TEXT NOT NULL UNIQUE,
    access_token_hash TEXT NOT NULL UNIQUE,
    app_secret_enc TEXT NOT NULL,
    created_at INTEGER NOT NULL
);
CREATE INDEX rizamo_channels_domain_id ON rizamo_channels(domain_id);
CREATE INDEX rizamo_channels_helpdesk_id ON rizamo_channels(helpdesk_id);

-- The Messenger PSID or Instagram IGSID Libredesk sees is the Rizamo thread id
-- (Rizamo gives no network user id; it keeps one DM thread per person). A reply
-- is accepted only for a thread listed here for the inbox's channel.
CREATE TABLE rizamo_threads (
    channel_id INTEGER NOT NULL REFERENCES rizamo_channels(id) ON DELETE CASCADE,
    thread_id TEXT NOT NULL,
    contact_name TEXT NOT NULL,
    PRIMARY KEY (channel_id, thread_id)
);

-- Webhook deliveries by webhook-id. payload is the body still to be delivered
-- to Libredesk, and empty once delivered, dropped or not needed.
CREATE TABLE rizamo_events (
    id TEXT PRIMARY KEY,
    payload TEXT NOT NULL,
    attempts INTEGER NOT NULL DEFAULT 0,
    next_attempt INTEGER NOT NULL,
    created_at INTEGER NOT NULL
);
CREATE INDEX rizamo_events_pending ON rizamo_events(next_attempt) WHERE payload != '';
