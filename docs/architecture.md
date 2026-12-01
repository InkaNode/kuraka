# Architecture (Phase 1)

Kuraka is one Go binary with an embedded SQLite database. It sits on the private network next to Stalwart and is the only component exposed to tenant admins. Stalwart's admin interface is never public.

```
browser ──HTTPS──▶ reverse proxy ──▶ kuraka (:8080) ──JMAP (Bearer API key)──▶ stalwart (:8080, private)
                                         │
                                         └── SQLite (tenants, users, domains, sessions, audit)
```

## Roles

| Role | Scope |
|---|---|
| `superadmin` | Everything. Creates tenants, users, domains. Operated by the Kuraka owner (InkaNode). |
| `tenant_admin` | Only the domains of its tenant: mailboxes, aliases, passwords, quotas, alias domains, DNS status. |

## Packages

| Package | Responsibility |
|---|---|
| `cmd/kuraka` | Entry point: load config, open store, start HTTP server, print setup token. |
| `internal/version` | Release version. |
| `internal/config` | Env config (`KURAKA_*`). |
| `internal/auth` | argon2id password hashing, TOTP (RFC 6238), random tokens, AES-GCM secret box. |
| `internal/store` | SQLite (modernc, no cgo), embedded migrations, repositories. |
| `internal/stalwart` | Typed JMAP client: **only** the methods Kuraka needs (allowlist by construction, no generic passthrough). DNS zone file parser. |
| `internal/authz` | The single place that decides whether a principal may touch a domain or mailbox. |
| `internal/api` | HTTP handlers, sessions, CSRF/Origin checks, rate limiting, audit hooks. |
| `internal/wabridge` | WhatsApp by QR code: whatsmeow linked-device sessions, the Graph API stand-in Libredesk calls under `/wa`, and the Cloud API webhooks it sends back. |

## Configuration

| Variable | Default | Purpose |
|---|---|---|
| `KURAKA_LISTEN` | `:8080` | HTTP listen address |
| `KURAKA_DB` | `kuraka.db` | SQLite path |
| `KURAKA_PUBLIC_URL` | required | e.g. `https://panel.inkanode.com`; used for Origin checks |
| `KURAKA_SECRET_KEY` | required | 64 hex chars (32 bytes); encrypts TOTP secrets |
| `KURAKA_STALWART_URL` | `http://stalwart:8080` | JMAP base URL |
| `KURAKA_STALWART_API_KEY` | required | Stalwart API key (`API_...`) for the Kuraka service account |
| `KURAKA_ALERT_EMAIL_FROM` | unset | Kuraka-managed mailbox that emails alerts to enabled superadmins; requires `KURAKA_MAIL_HOST` |
| `KURAKA_INSECURE_COOKIES` | `false` | Allow non-Secure cookies for local http dev |

## Data model (SQLite)

```
tenants   (id, name UNIQUE, created_at)
users     (id, tenant_id NULL→tenants, email UNIQUE, name, role, password_hash,
           totp_secret_enc NULL, totp_enabled, disabled, created_at, last_login_at NULL)
           CHECK role='superadmin' ⇔ tenant_id IS NULL
domains   (id, tenant_id→tenants, name UNIQUE, stalwart_id UNIQUE, created_at)
sessions  (id = sha256(token) hex, user_id→users, mfa_pending, created_at, expires_at, ip, user_agent)
audit_log (id, at, user_id NULL, tenant_id NULL, action, target, result, detail, ip)
meta_channels (id, domain_id→domains, helpdesk_id→helpdesks, channel='whatsapp', inbox_id, name, verify_token, created_at)
wa_channels   (id, domain_id→domains, helpdesk_id→helpdesks, meta_channel_id UNIQUE NULL→meta_channels, inbox_id, name,
               phone_number_id UNIQUE, waba_id UNIQUE, access_token_enc, app_secret_enc, jid, created_at)
```

`wa_channels` holds the numbers paired by QR code (one row per `meta_channels` row of kind `qr`; official Cloud API numbers have none). The phone number and WABA ids are synthetic 15-digit numbers; the access token and app secret are random and sealed with the secret box. `jid` is the paired device, empty while unpaired. `meta_channel_id` is NULL only while a channel is being created. The WhatsApp sessions (keys, device store) live in a separate SQLite file, `whatsapp.db`, in the directory of `KURAKA_DB`, managed by whatsmeow.

Deleting a tenant is refused while it still owns domains.

## Authorization rules (`internal/authz`)

1. A `tenant_admin` may access a domain only if `domains.tenant_id` equals its tenant. Otherwise the result is **not found**, never "forbidden", so domain IDs cannot be probed.
2. A mailbox belongs to a domain when the Stalwart account's `domainId` equals that domain's `stalwart_id`. Mailbox routes load the account from Stalwart and check this before acting.
3. Every alias on a mailbox must point to a domain owned by the same tenant. This blocks the cross-tenant vector of adding `ceo@other-tenant.com` as an alias.
4. Alias domains (`Domain.aliases`) must not already exist as a domain in Stalwart or in Kuraka.
5. Only superadmins create, import or delete domains and manage tenants and users.

## HTTP API (`/api/v1`, JSON)

Errors: `{"error": {"code": "not_found", "message": "..."}}` with a matching HTTP status.

`GET /healthz` is served at the root, outside `/api/v1`, to anyone: 200 `{"status": "ok", "version", "stalwart": "ok"}`, or 503 with `"stalwart": "unreachable"` when Stalwart does not answer.

| Method and path | Who | Purpose |
|---|---|---|
| `POST /setup` | anyone with setup token | create the first superadmin; only while none exists |
| `POST /auth/login` | anyone | `{email, password}` → session cookie; `{"mfa_required": true}` when TOTP is on |
| `POST /auth/totp` | pending session | `{code}` completes login |
| `POST /auth/logout`, `GET /auth/me` | session | |
| `POST /auth/password` | session | `{current, new}` |
| `POST /auth/totp/enroll`, `POST /auth/totp/confirm`, `POST /auth/totp/disable` | session | TOTP management |
| `GET/POST /tenants`, `PATCH/DELETE /tenants/{id}` | superadmin | tenants |
| `GET/POST /users`, `PATCH /users/{id}` | superadmin | users (`role`, `tenant_id`, `disabled`, reset password) |
| `POST /tenants/{id}/domains` | superadmin | create in Stalwart `{name, aliases[]}` and assign |
| `POST /tenants/{id}/domains/import` | superadmin | link an existing Stalwart domain `{name}` |
| `DELETE /domains/{id}` | superadmin | unlink from Kuraka (Stalwart keeps the domain) |
| `GET /domains` | session | domains of the principal |
| `GET /domains/{id}` | session | name, alias domains, DKIM selectors, parsed DNS records (including derived alias-domain records) |
| `PUT /domains/{id}/aliases` | session | replace alias domains `{aliases[]}` |
| `GET /domains/{id}/mailboxes` | session | list users and groups of the domain |
| `POST /domains/{id}/mailboxes` | session | `{name, display_name, password?, quota_mb?, aliases[{name, domain_id}], shared?}`; a generated password is returned once |
| `PATCH /domains/{id}/mailboxes/{mid}` | session | display name, password, quota, aliases (full list); a new display name also renames its Libredesk inboxes (name and sender name) |
| `DELETE /domains/{id}/mailboxes/{mid}` | session | destroy |
| `GET /audit` | session | superadmin: all; tenant_admin: own tenant |
| `GET /domains/{id}/whatsapp` | session | WhatsApp channels of the domain, each with `kind` (`official` or `qr`) and `status` (`connected`; for `qr`: `pairing`, `connecting`, `connected` or `logged_out`) |
| `POST /domains/{id}/whatsapp` | session | official Cloud API channel `{helpdesk_id, name, phone_number_id, waba_id, access_token, app_secret}` |
| `POST /domains/{id}/whatsapp/qr` | session | `{helpdesk_id, name}`: creates the Libredesk inbox with synthetic ids and credentials and starts pairing; 201 with the channel, `status` and `qr` |
| `GET /domains/{id}/whatsapp/{channel}/pairing` | session | QR channel: `status`, `qr` (the string to render as a QR code while `pairing`) with `qr_image` (the same code as a PNG data URI; poll about every 2 s) and `number` once paired; 404 for official channels |
| `POST /domains/{id}/whatsapp/{channel}/disconnect` | session | QR channel: logs out of WhatsApp and forgets the device; the inbox stays |
| `POST /domains/{id}/whatsapp/{channel}/reconnect` | session | QR channel: reconnects the paired device, or starts a new pairing with a new QR |
| `GET/PUT/DELETE /domains/{id}/whatsapp/{channel}` | session | read, rename (QR channels: name only), delete (also removes the device, the row and the inbox) |

### WhatsApp Graph API stand-in (`/wa`, private)

Libredesk's `whatsapp.api_url` is `http://kuraka:8080/wa` (`LIBREDESK_WHATSAPP__API_URL`, set in generated bundles). Libredesk builds `{api_url}/{version}/{id}[/{path}]` (version `v26.0` by default), so Kuraka serves, authenticated by `Authorization: Bearer <channel access token>` (constant-time compare):

| Request | Answer |
|---|---|
| `GET /{version}/{phone_id}` | phone number object |
| `GET /{version}/{waba_id}/phone_numbers` | list holding the phone number, no next page |
| `POST /{version}/{waba_id}/subscribed_apps` | `{"success": true}` |
| `GET /{version}/{waba_id}/message_templates` | empty list (QR numbers have no templates; creating one is a 400) |
| `POST /{version}/{phone_id}/messages` | send text, image, audio, video, document, sticker or location, with reply `context`; `status: read` marks a message read. Returns the Cloud API shape with the WhatsApp message id |
| `POST /{version}/{phone_id}/media` | multipart upload, kept in memory until sent (1 h, 256 MiB in total, 100 MiB each) |
| `GET /{version}/{media_id}` | media object whose `url` is `http://<host Libredesk used>/wa/dl/{media_id}` |
| `GET /dl/{media_id}` | the file, with the channel's token |

Ids that are not a QR channel's phone number, WABA or a held media id belong to official numbers: the request (path without `/wa`, query, `Authorization`, body) goes unchanged to `https://graph.facebook.com`. The media URL keeps the host Libredesk used, which its media host check (Meta hosts, or the configured API host) accepts, so Libredesk needs no patch. Caddy answers 404 for `/wa` on the panel host and Kuraka refuses requests with proxy headers (`X-Forwarded-*`, `Forwarded`); these routes are outside the session, CSRF and 1 MiB body rules.

Incoming messages and receipts go to the helpdesk's `/webhooks/whatsapp/{inbox_id}` as Cloud API webhooks (text, image, audio, document, video, sticker, location; contact name and `wa_id`) with `X-Hub-Signature-256` (HMAC-SHA256 of the body with the channel's app secret); groups, status broadcasts and channels are skipped. Delivered and read receipts become `statuses` for the message ids the bridge returned.

## Security baseline

- Passwords: argon2id (m=64 MiB, t=3, p=2, 16-byte salt, 32-byte key), PHC string format. Minimum length 12.
- Sessions: 32-byte random token in cookie `kuraka_session` (HttpOnly, Secure, SameSite=Strict, 12 h). Only the SHA-256 is stored.
- CSRF: mutating requests require `Content-Type: application/json` and an `Origin` header (or `Referer` when it is missing) that matches `KURAKA_PUBLIC_URL`.
- Login rate limits: 5 failures per IP+email in 15 minutes locks that pair for 15 minutes; 30 failed logins or TOTP codes per IP in 15 minutes locks that IP for 15 minutes across all emails. Successful authentication clears only the pair counter. Both in-memory limiters prune expired windows and cap storage at 100,000 keys, evicting the oldest window when full. Responses never reveal whether an email exists.
- TOTP secrets are encrypted at rest with AES-256-GCM using `KURAKA_SECRET_KEY`.
- Setup token: 32 random bytes, printed once to the log at startup while no superadmin exists; held in memory only.
- Every mutating action writes an audit row, including denied attempts.
