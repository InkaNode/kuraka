-- WhatsApp channels paired by QR code through the bridge in the Kuraka binary.
-- The phone number and WABA ids are synthetic: the Libredesk inbox uses them
-- and the access token and app secret (sealed with the secret box) to talk to
-- Kuraka's Graph API stand-in. The linked-device session itself lives in the
-- separate whatsapp.db. meta_channel_id is NULL only while a channel is created.
CREATE TABLE wa_channels (
    id INTEGER PRIMARY KEY,
    domain_id INTEGER NOT NULL REFERENCES domains(id) ON DELETE CASCADE,
    helpdesk_id INTEGER NOT NULL REFERENCES helpdesks(id) ON DELETE CASCADE,
    meta_channel_id INTEGER UNIQUE REFERENCES meta_channels(id) ON DELETE CASCADE,
    inbox_id INTEGER NOT NULL DEFAULT 0,
    name TEXT NOT NULL,
    phone_number_id TEXT NOT NULL UNIQUE,
    waba_id TEXT NOT NULL UNIQUE,
    access_token_enc TEXT NOT NULL,
    app_secret_enc TEXT NOT NULL,
    jid TEXT NOT NULL DEFAULT '',
    created_at INTEGER NOT NULL
);
CREATE INDEX wa_channels_domain_id ON wa_channels(domain_id);
