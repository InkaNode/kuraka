-- Extra DNS records a domain wants next to its mail records (Shopify, Google,
-- Meta...). name is relative to the domain ('@' for the apex). cloudflare_id is
-- the id of the record the panel published for this row, if any.
CREATE TABLE dns_records (
    id INTEGER PRIMARY KEY,
    domain_id INTEGER NOT NULL REFERENCES domains(id) ON DELETE CASCADE,
    type TEXT NOT NULL CHECK (type IN ('A', 'AAAA', 'CNAME', 'MX', 'TXT')),
    name TEXT NOT NULL,
    content TEXT NOT NULL,
    priority INTEGER,
    proxied INTEGER NOT NULL DEFAULT 0,
    cloudflare_id TEXT,
    created_at INTEGER NOT NULL,
    updated_at INTEGER NOT NULL,
    UNIQUE (domain_id, type, name, content)
);
