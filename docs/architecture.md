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
| `internal/rizamo` | Client for the Rizamo API calls Instagram and Messenger need, and webhook signature verification. |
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
rizamo_profiles (tenant_id PK→tenants, profile_id UNIQUE, created_at)
rizamo_channels (id, domain_id→domains, helpdesk_id→helpdesks, inbox_id, network ∈ instagram|facebook, account_id UNIQUE,
               profile_id, name, account_handle, account_name, page_id UNIQUE, access_token_hash UNIQUE, app_secret_enc, created_at)
rizamo_threads  (channel_id→rizamo_channels, thread_id, contact_name) PK (channel_id, thread_id)
rizamo_events   (id PK, payload, attempts, next_attempt, created_at)
rizamo_accounts (id, domain_id→domains, account_id UNIQUE, profile_id, network, handle, name, created_at)
rizamo_inboxes  (id, account_id→rizamo_accounts, domain_id→domains, helpdesk_id→helpdesks, inbox_id, kind ∈ comment|review|dm,
               name, provision_id UNIQUE, status ∈ provisioning|active|disabled, bearer_hash UNIQUE, webhook_secret_enc,
               created_at) UNIQUE (account_id, kind)
rizamo_connect  (tenant_id PK→tenants, created_at)
```

`rizamo_*` (migration 0012) is Instagram and Messenger through Rizamo. `rizamo_threads` is the PSID/IGSID map: Rizamo gives no network user id and keeps one DM thread per person, so the sender id Libredesk sees **is** the thread id, and a reply is accepted only for a thread listed for that inbox. `rizamo_events` is keyed by `webhook-id`; `payload` is the message still to be delivered, emptied once delivered or dropped, and rows are deleted after 7 days. The Rizamo API key and webhook secret are sealed in `settings` (`rizamo.api_key_enc`, `rizamo.webhook_secret_enc`; the endpoint id is `rizamo.webhook_id`). There are no new Kuraka environment variables.

`rizamo_accounts` and `rizamo_inboxes` (migration 0015) are the social inboxes: one Libredesk `social` inbox per account and kind. `provision_id` makes creation idempotent: Kuraka reserves the row, then Libredesk returns the inbox it already made for that id, so a timeout is retried without a second inbox. The relay token is `hex(HMAC-SHA256(webhook secret, "relay-token"))`, stored as `bearer_hash`; both reach Libredesk sealed in the inbox config and are never returned. `rizamo_connect` lists the tenants whose admins may connect new accounts. `rizamo.events_since` in `settings` is where the event recovery resumes.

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
| `GET /rizamo` | superadmin | `{configured, webhook: {url, registered}}`; never the key or the secret |
| `PUT /rizamo` | superadmin | `{api_key}`: tested with List profiles, stored sealed, webhook registered. A failed registration keeps the key and adds `webhook.error`. `422` when Rizamo rejects the key |
| `DELETE /rizamo` | superadmin | deletes the webhook (best effort) and forgets key and secret; linked inboxes stay but stop working; 204 |
| `POST /rizamo/test` | superadmin | tests the stored key: `{ok: true}` |
| `POST /rizamo/webhook` | superadmin | registers the webhook again: creates a new one, then deletes any other with the same URL |
| `GET /domains/{id}/social` | session | linked accounts: `{id, network, account_id, username, account_name, name, helpdesk_id, inbox_id, inbox_name, status, created_at}`; `status` is Rizamo's (`connected`, `expiring`, `disconnected`), `missing` or `unknown` (Rizamo not reachable or not set up) |
| `GET /domains/{id}/social/accounts` | session | accounts not linked yet: `{id, network, username, name, status, billing, can_message}`. tenant_admin: only its tenant's profile. superadmin: every profile, plus `profile_id`, `profile_name`, `tenant_profile` |
| `POST /domains/{id}/social/connect` | session | `{network: instagram or facebook}` returns `{url, expires_at}`; creates the tenant's Rizamo profile when needed. The link is Facebook Login for both (Rizamo cannot message through Instagram's own login) and returns to `<KURAKA_PUBLIC_URL>/#/domains/{id}?social=return` (the panel then reopens the connect dialog) |
| `POST /domains/{id}/social` | session | `{account_id, helpdesk_id, name}`: creates the Libredesk inbox and the mapping; 201. tenant_admin: only accounts of its tenant's profile (others are 404). `409` already linked, `422 rizamo_no_messages` |
| `DELETE /domains/{id}/social/{channel}` | session | deletes the inbox and the mapping; 204. The account stays connected in Rizamo (removing it there also affects its posts and billing) |

| `GET /rizamo/tenants` | superadmin | `[{id, name, connect}]` |
| `PUT /rizamo/tenants/{id}` | superadmin | `{connect: bool}`: whether the tenant's admins may connect new accounts |
| `GET /domains/{id}/social/inboxes` | session | `{can_connect, accounts: [{id, network, username, name, status, billing, login, reconnect_by, can_reconnect, messages_off, bot_replies, meta_inbox, kinds: [{kind, available, reason}], inboxes}]}`; `reason` is `disconnected`, `billing`, `capability` or `exists`. superadmin also gets `profile_id`, `profile_name`, `tenant_profile` |
| `POST /domains/{id}/social/inboxes` | session | `{account_id, kind, helpdesk_id, name}`: creates the `social` inbox; 201, or 200 when it already exists. `409` taken by another domain or helpdesk, `422 account_disconnected`, `account_inactive`, `capability_missing` |
| `PUT /domains/{id}/social/inboxes/{inbox}` | session | `{name}`: renames the Libredesk inbox (`PUT /api/v1/inboxes/{id}/name`), then the row. `409` while it is still provisioning, `502` keeps the old name |
| `DELETE /domains/{id}/social/inboxes/{inbox}` | session | deletes the Libredesk inbox, then the row; 204. `502` keeps the inbox active |

`POST /domains/{id}/social/connect` also takes `{network, target: "inboxes"}` for any network but X and Pinterest (Instagram still signs in with Facebook), and `{account_id}` to reconnect an account with its `connectionId`. A new connection answers `403 rizamo_connect_off` unless the caller is a superadmin or the tenant is in `rizamo_connect`.

The `social` routes that call Rizamo (`accounts`, `connect`, link) and `POST /rizamo/test` and `/rizamo/webhook` answer `409 rizamo_not_configured` without a key, and `502 rizamo_error` with Rizamo's explanation in `params.detail` when it refuses a call.

### Inbox client domain

The helpdesk's inbox switcher groups every inbox under the client domain it belongs to. Libredesk (Kuraka's patch) keeps it in `inboxes.client_domain`, returned by `GET /api/v1/inboxes`, and Kuraka sets it with `PUT /api/v1/inboxes/{id}/client-domain` (`{client_domain}`, permission `inboxes:manage`, empty clears it). Kuraka calls it right after it creates any inbox (mailbox link, live chat, WhatsApp by QR or official, Instagram, Messenger), best effort. `StartInboxDomains` also runs 30 seconds after start and every 15 minutes: for each non-pending helpdesk it reads the inboxes and sets the domain of those Kuraka made (`helpdesk_links`, `livechats`, `meta_channels`, `rizamo_channels`, through `domains.name`) whose stored domain differs. That backfills inboxes that existed before and heals a failed call, with no action from the user. A Libredesk without the endpoint answers 404, which is ignored. An inbox with no domain is grouped by the domain of its address, then under "Other"; renaming an inbox in Libredesk does not change its group.

### Instagram and Messenger through Rizamo

Libredesk (Kuraka's patch `feat-inboxes-Messenger-and-Instagram-channels`) has `messenger` and `instagram` inboxes that speak Meta's API. Kuraka stands in for Meta in both directions.

**In:** `POST /hooks/rizamo` is public, served at the root, outside the session, CSRF and 1 MiB body rules. It verifies the Standard Webhooks signature (`webhook-signature`, any of several `v1,` values, constant-time), refuses timestamps more than 5 minutes off (`401`) and bodies over 256 KiB (`413`), records the `webhook-id` and answers 204. Only `message.received` of kind `dm` for a linked account is kept. A worker posts it to `<helpdesk>/webhooks/meta/{inbox_id}` as a Messenger or Instagram webhook signed with the inbox's app secret (`X-Hub-Signature-256`), retrying with backoff (5 s doubling, at most 1 h apart) for 24 hours. Rizamo gives no incoming attachments: a message without text arrives as a notice to open it in Instagram or Facebook. These inboxes ignore `message.sent`, which only reports replies sent from Rizamo; replies typed in Instagram or Facebook send no event, and the channel shows no echoes.

**Out:** `LIBREDESK_META__API_URL` is `http://kuraka:8080/meta` in generated bundles. Libredesk calls, with `Authorization: Bearer <inbox access token>`:

| Request | Answer |
|---|---|
| `POST /meta/{version}/me/messages` | the text goes to `POST /v1/inbox/threads/{recipient.id}/messages`. Attachments, empty text or over 2000 characters, unknown recipients and Rizamo's refusals (such as the closed 24-hour window) are Graph-shaped errors |
| `POST /meta/{version}/{page_id}/subscribed_apps` | `{"success": true}` |
| `GET /meta/{version}/{thread_id}` | `{"id", "name"}`, the contact's name |

The patch also refuses attachments when the reply is written, for both channels, while the API URL is overridden. Like `/wa`, Caddy answers 404 for `/meta` on the panel host and Kuraka refuses requests with proxy headers. Official Meta inboxes made by hand do not work behind this URL: only inboxes created by Kuraka have a token it knows.

### Comments, reviews and Bluesky through Rizamo

**In:** `/hooks/rizamo` also keeps `message.sent`, `review.received` and `review.updated` (`review.*` is kind `review`) for an account with a social inbox of that kind. The worker reads the thread from Rizamo (`GET /inbox/threads/{id}`, up to 5 pages of 100), with its post or review, and posts the thread's state to `<helpdesk>/webhooks/social/{inbox_id}` with `X-Kuraka-Delivery`, `X-Kuraka-Timestamp` and `X-Kuraka-Signature: v1=hex(HMAC-SHA256(webhook secret, timestamp.delivery.body))`. Libredesk refuses bad signatures and timestamps more than 300 seconds off (`401`) and envelopes for another account, network or kind (`400`), and answers 2xx only once everything is stored. Messages are keyed by `(inbox, thread id, message id)`, so a delivery repeats without duplicates. A thread Rizamo no longer has arrives as deleted. Every 15 minutes `GET /events` fills in what the webhook missed.

**Out:** `LIBREDESK_SOCIAL__RELAY_URL` is `http://kuraka:8080/social-relay`. Libredesk calls, with `Authorization: Bearer <relay token>`:

| Request | Answer |
|---|---|
| `POST /social-relay/threads/{thread}/messages` | `{text, idempotency_key, retry_of}`: the reply, `{message}` |
| `PATCH /social-relay/threads/{thread}/messages/{message}` | `{hidden}`: hides or shows a comment |
| `POST /social-relay/threads/{thread}/messages/{message}/like` | `{liked, idempotency_key}` |
| `DELETE /social-relay/threads/{thread}/messages/{message}` | `{deleted, thread_deleted}` |

Errors are `{"error": {code, message}}`: `401 invalid_token`, `404 not_found`, `409 conflict`, `422 capability_missing`, `text_too_long`, `window_closed` or `invalid_input`, `429 rate_limited` with `Retry-After`, and `502 rizamo_error`, after which the outcome is unknown and Libredesk does not retry by itself. The thread must belong to the inbox's account and kind.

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
