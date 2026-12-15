# Integrations, CI and migrations (Phases 2.5, 3 and 5)

Builds on [architecture.md](architecture.md). Same rules: tenancy is decided in `internal/authz`, every mutation is audited, stored secrets are encrypted with the secret box and never returned by the API; newly generated agent passwords are returned only once.

## Ownership

| Resource | Owner | Who manages it | Who uses it |
|---|---|---|---|
| DNS provider (Cloudflare token) | a tenant, or global (`tenant_id` NULL) | superadmin: all; tenant_admin: own tenant's | domains of the same tenant; global ones only when a superadmin assigns them |
| Helpdesk (Libredesk instance) | **always one tenant** | superadmin: all; tenant_admin: own tenant's | mailboxes of the same tenant only |
| Migration job | the mailbox's domain | anyone who can access that mailbox | |

A helpdesk is never global: one Libredesk shared by two tenants would let their agents read each other's tickets.

## Data model (migrations 0002 and 0004)

```
dns_providers   (id, tenant_id NULL→tenants, kind CHECK kind='cloudflare', name, token_enc, created_at)
domains         + dns_provider_id NULL→dns_providers ON DELETE SET NULL
dns_records     (id, domain_id→domains ON DELETE CASCADE, type CHECK IN (A,AAAA,CNAME,MX,TXT), name ('@' = apex, else relative),
                 content, priority NULL (MX only), proxied DEFAULT 0, cloudflare_id NULL, created_at, updated_at,
                 UNIQUE(domain_id,type,name,content))                                       -- migration 0013
helpdesks       (id, tenant_id NOT NULL→tenants, kind CHECK kind='libredesk', name, url, api_key, api_secret_enc,
                 status CHECK IN (pending,ready) DEFAULT ready, setup_secret_enc DEFAULT '', created_at)
helpdesk_links  (id, domain_id→domains ON DELETE CASCADE, account_id, helpdesk_id→helpdesks ON DELETE CASCADE,
                 inbox_id INTEGER, app_password_id TEXT, created_at, UNIQUE(account_id, helpdesk_id))
migrations      (id, domain_id→domains ON DELETE CASCADE, account_id, source_host, source_port, source_tls,
                 source_user, source_secret_enc NULL, status CHECK IN (queued,running,done,failed,cancelled),
                 folders_total, folders_done, messages_total, messages_copied, messages_skipped, error,
                 created_by NULL→users, created_at, started_at NULL, finished_at NULL)
```

`source_secret_enc` is wiped when a job ends, whatever the result.

## Cloudflare (Phase 2.5)

Package `internal/cloudflare`: `VerifyToken`, `FindZone(name)` (exact name, then parent labels), paginated `ListRecords`, `CreateRecord`, `UpdateRecord` (PATCH), `DeleteRecord`, `SetRedirect(zoneID, target)` (Single Redirects ruleset, path and query preserved). Records created by Kuraka carry the comment `managed by Kuraka`. `CreateZone(name)` adds a `full` zone; it sets the account only when `GET /accounts` returns exactly one, otherwise Cloudflare picks the token's account. The reply carries `status` and `name_servers`.

When a domain is created or imported, Kuraka assigns the first usable provider whose token finds the zone: the tenant's providers first, then global ones when a superadmin made the request. A failed lookup is logged and never fails the request.

`POST /domains/{id}/dns/zone` creates the zone for a domain that is not in Cloudflare yet, assigns the provider and returns the name servers to set at the registrar. It answers 409 when the zone already exists and 422 `zone_permission` when Cloudflare refuses the creation (4xx).

Token profiles (Cloudflare > My Profile > API Tokens > Create Token > Custom token):

- Domain already in Cloudflare: Zone > Zone > Read and Zone > DNS > Edit, scoped to the zones you manage.
- New domain (Kuraka creates the zone): Zone > Zone > Edit and Zone > DNS > Edit, scoped to all zones of the account.
- Alias redirects (optional): add Zone > Single Redirect > Edit.

Package `internal/dnsplan`:

- **Desired** = `stalwart.ParseZone(domain.ZoneFile)` for the primary domain, plus `RewriteForAlias` for each alias domain.
- **Plan(desired, actual)** produces one change per desired record: `ok`, `create`, `update` (same type and name, managed value differs) or `conflict`.
  - A conflict is a record Kuraka would have to delete to apply the plan: another MX on the same name, another SPF TXT, a CNAME where an A is needed, and so on.
  - Conflicts are applied only with `replace_conflicts: true`, because replacing an MX moves the mail. directorioarenales.com still receives mail at Purelymail.
  - Records Kuraka does not manage are never touched.
- **Check** compares desired records with what the world sees: through Cloudflare when the domain has a provider, otherwise through public DNS (`net.Resolver` pointed at `KURAKA_DNS_RESOLVER`, default `1.1.1.1:53`). Each record becomes `ok`, `missing` or `different`.

### Custom DNS records

Extra records a domain needs besides the mail ones (Shopify, Google, Meta...), kept in `dns_records` and shown under "Custom records" in the DNS tab.

- **Validation** (`dnsplan.NormalizeCustom`): type in A, AAAA, CNAME, MX, TXT; name `@` or DNS labels (underscores allowed, so `pdk1._domainkey.maileruwp` works), and a trailing `.<domain>` or the full name is stripped; A is IPv4, AAAA is IPv6, CNAME and MX are host names, TXT is non-empty up to 2048 characters; `priority` is required (0-65535) for MX and rejected otherwise; `proxied` is accepted only for A, AAAA and CNAME and is off by default. The same type, name and content twice is `409`.
- **Publish** (`POST /dns/plan` and `/dns/apply`, same endpoints as the mail records) also returns `custom: [{id, op, conflicts}]` and applies only these records, after the mail records, against a fresh read of the zone (`dnsplan.PlanCustom`). It never deletes, and never changes a record that is not the custom record's own. Records it writes carry the comment `custom record from Kuraka` (not `managed by Kuraka`, so mail publishing never plans changes to them). Per record, looking at the zone records at the same name:
  - same type, name and content exists: `ok`, its id is stored, nothing is written (proxied is fixed if the panel created it);
  - the stored `cloudflare_id` is a record the panel created: `update` in place;
  - CNAME: any record at the name with other content is a `conflict`; A and AAAA: an A, AAAA or CNAME with other content; MX: any MX at the name (it would change mail routing); TXT: never, several TXT per name are normal;
  - otherwise `create` (proxied as stored, priority for MX) and the new id is stored.
- **Conflicts** are not written. They are listed per record with the existing type and content. `POST /domains/{id}/dns/records/{record}/replace` with `{existing_id}` (one of those conflicts) overwrites that Cloudflare record with the custom one; the UI asks for confirmation first.
- **Delete** removes the row and, only if `cloudflare_id` is set and the zone record has that id, the panel's comment and the same content, that Cloudflare record. Any other record stays. Editing saves the row; the next publish updates the Cloudflare record by its id.
- **Check** adds `custom: [{id, status, found, conflicts}]`: `ok`, `missing`, `different` or `conflict`, against the zone with a provider and against public DNS (`CheckPublic`, which also resolves A and AAAA) without one. It does not change the mail `summary`.

## Libredesk (Phase 2.5)

Package `internal/libredesk`: `Ping`, `SystemAPIKey`, `ListInboxes`, `CreateEmailInbox`, `DeleteInbox`, `CreateAgent`, `SetAgentPassword`. Auth is `Authorization: token key:secret`.

**Connect a mailbox:**
1. Stalwart `x:AppPassword/set` with `accountId` = the mailbox creates a revocable password (verified live: IMAP login works with it).
2. `POST /api/v1/inboxes` in Libredesk: IMAP 993 TLS and SMTP 465 TLS against `KURAKA_MAIL_HOST`, username = mailbox email, password = the app password.
3. Store the link.

**Disconnect:** delete the Libredesk inbox (best effort), destroy the app password, delete the link.

**Live chat embed code:** `widget.base_url` is the helpdesk's public address: `https://<name>` for a helpdesk provisioned by Kuraka, the Libredesk Root URL (`app.root_url`) for one connected by URL. If it is not a public HTTPS address (http, localhost, 127.0.0.1, ::1 or a host without a dot), the panel shows a warning instead of the code.

## WhatsApp

Each domain's page has a **WhatsApp** section (code in `web/static/assets/views/domain-whatsapp.js`, `internal/api/whatsapp.go`, `internal/api/whatsapp_qr.go`). Its main button, **Connect WhatsApp**, pairs a number by QR code (below). Each channel is listed with its status (**Connected**, **Disconnected**, **Connecting** or **Waiting for scan**). The official WhatsApp Cloud API, entered by hand, is under **Advanced: official Meta API** and needs a verified Meta business account. **Connect with the official API** takes a name, the phone number ID, the WhatsApp Business Account ID, the access token and the app secret, and a ready same-tenant helpdesk when there is more than one. Libredesk checks the details with Meta (`422 whatsapp_rejected` when it refuses them) and creates the WhatsApp inbox. Kuraka generates the webhook verify token, keeps it in `meta_channels` (Libredesk only returns it masked) and shows it with the callback URL `<helpdesk root>/webhooks/whatsapp/<inbox id>` and the steps to paste both in the Meta app. Meta calls the helpdesk directly; Kuraka relays nothing. Each official number has **Webhook**, **Edit** (empty secrets keep the stored ones) and delete (it also forgets a number already deleted in the helpdesk).

**WhatsApp by QR code.** A number can also be paired by scanning a QR code (WhatsApp > Linked devices), with no Meta account: `POST /domains/{id}/whatsapp/qr` takes a name and the helpdesk, creates the WhatsApp inbox with Kuraka's own ids and credentials and starts pairing. The number is a linked device inside the Kuraka binary (`internal/wabridge`, sessions in `whatsapp.db`), and Libredesk reaches it through the Graph API stand-in under `/wa` (`LIBREDESK_WHATSAPP__API_URL`, see [architecture.md](architecture.md) and [install.md](install.md#whatsapp-by-qr-code)). Also `GET .../{channel}/pairing`, `POST .../{channel}/disconnect` and `.../reconnect`. Text, images, audio, video, documents, stickers and locations work both ways; templates do not. Official channels keep working unchanged and are listed with `kind: "official"`.

In the panel, **Connect WhatsApp** asks for a name (and the helpdesk when there is more than one) and shows the QR code with the steps to scan it. The image is the `qr_image` field of the pairing response, a PNG data URI made by Kuraka (`rsc.io/qr`). The dialog reads `pairing` about every 2 seconds until the number connects or the dialog closes, and offers **Generate another code** when pairing ends or fails. Each QR number has **Disconnect** (the inbox and history stay) while it is not disconnected, **Reconnect** once it is, **Show QR code** while it waits for a scan, and delete (removes the inbox too).

Storage: table `meta_channels` (migration 0009, kept under that name; only `channel = 'whatsapp'` rows are listed). Its `external_id` column (migration 0010) is no longer used. This table holds WhatsApp only, with no one-click Meta login; Instagram and Messenger are below. Old `settings` keys `meta.*` and `meta_channels` rows of other kinds, if any, are ignored and left in place.

## Instagram and Facebook Messenger (Rizamo)

Direct messages go through [Rizamo](https://docs.rizamo.com), which Meta has already approved: clients connect their accounts with a Rizamo link and need no Meta Business Verification. In the panel, a superadmin saves the key in the **Rizamo** card of **Integrations**, and each domain page has an **Instagram and Facebook** section below WhatsApp to connect, list and unlink accounts. The API is in [architecture.md](architecture.md#instagram-and-messenger-through-rizamo).

**Set up (superadmin, once):**
1. In the Rizamo web app, under **Developers**, create an API key (`rz_live_...`) for the whole team (not limited to profiles, because Kuraka creates one per client). It needs to read and reply to the inbox (including `inbox:read`), read and connect accounts, create profiles and manage webhooks.
2. Paste it in **Integrations > Rizamo** and save (`PUT /api/v1/rizamo` `{"api_key": "rz_live_..."}`). Kuraka tests it, stores it encrypted (it is never returned) and registers one webhook at `<KURAKA_PUBLIC_URL>/hooks/rizamo` for `message.received`, `message.sent`, `review.received` and `review.updated` of every profile, keeping its secret encrypted. A webhook registered by an older Kuraka is replaced at start with one for all four events. `KURAKA_PUBLIC_URL` must be a public `https` address, as Rizamo sends nowhere else.
3. Check that the card shows **Webhook registered** (`webhook.registered`). Saving with the field empty (`POST /api/v1/rizamo/webhook`) registers it again, also after changing `KURAKA_PUBLIC_URL` (then delete the old one in Rizamo).

Update `deploy/Caddyfile` and reload Caddy (`/meta` is blocked on the panel host; `/hooks/rizamo` passes through).

**Existing Libredesk bundles** can get the patched image and both channel settings from **System > Updates**. The WhatsApp QR and Rizamo dialogs flag helpdesks whose settings have yet to be confirmed. Superadmins can request the same update from the dialog. Tenant admins are asked to contact an administrator. See [install.md](install.md#instagram-and-messenger).

**Connecting an account:** on the domain page, **Connect Instagram or Facebook** lists the accounts not linked yet (**Use this account** names the inbox after the network and account) and offers **Connect Instagram** and **Connect Facebook**, which open the Rizamo link in the same tab; on return the panel reopens the dialog. Each tenant gets its own Rizamo profile the first time it connects. `POST /api/v1/domains/{id}/social/connect` returns a link (valid 30 minutes) where the client signs in with Facebook; it brings Pages and the Instagram professional accounts linked to them. An Instagram account must be linked to a Facebook Page: with Instagram's own login Rizamo cannot message. Then `POST /api/v1/domains/{id}/social` creates the inbox in a helpdesk of the same tenant. A superadmin can also link accounts of any profile, such as those already in **Default**. Rizamo bills accounts (the first 2 are free); one that is not `active` cannot send.

**Limits:** replies are text only, up to 2000 characters (Libredesk splits Instagram replies at 1000), and only within 24 hours of the person's last message. Incoming attachments show as a notice. Replies typed in Instagram or Facebook do not appear in Libredesk. Messages received before the account was linked are not imported. Rizamo allows 600 calls a minute, 120 of them writes, per team. Unlinking deletes the inbox but leaves the account connected in Rizamo; remove it in the Rizamo web app.

## Comments, reviews and Bluesky messages (Rizamo)

The same Rizamo key brings comments on posts, Google reviews and Bluesky direct messages to Libredesk, each in a `social` inbox (Kuraka's Libredesk patch `feat-inboxes-social-inboxes-for-Rizamo-comments-reviews-and`). On the domain page, the **Comments, reviews and Bluesky** section lists the connected accounts of the tenant and their inboxes. Each account can have one inbox per type:

| Type | Networks | Rizamo capability |
|---|---|---|
| Comments | Instagram, Facebook, Threads, LinkedIn, TikTok, YouTube, Bluesky, Telegram | `comments` |
| Reviews | Google | `reviews` |
| Messages | Bluesky | `messages` |

Instagram and Facebook direct messages stay in the Messenger and Instagram inboxes above; X and Pinterest are not offered. An account that is disconnected, not `active` in Rizamo's billing or lacks the capability cannot get the inbox, and the section says why. **Reconnect** opens Rizamo's reconnection link for the same account, before `reconnect_by` or after the network removed the permission.

**Who connects accounts:** Rizamo bills the team for each new account. In **Integrations > Rizamo**, **Tenants that can connect accounts** lists every tenant, all off at first. Tenant admins of a checked tenant can connect new accounts; the others use the accounts a superadmin connects for them, and **Connect an account** asks them to contact an administrator (`403 rizamo_connect_off`). Reconnecting an account the tenant already has is always allowed.

**In Libredesk:** each Rizamo thread is one conversation, with one contact per thread (people are never merged by name). The conversation shows the post (text, picture, link) or the review (stars and Google's state of the reply) above the messages. Agents reply with text only, up to the network's limit: 2000 characters on Instagram, Facebook, YouTube, Google and Telegram, 1248 on LinkedIn, 1200 on TikTok, 500 on Threads and 300 on Bluesky, with no inbox signature. Comment and review replies are public. On comments, the message menu can hide or show a comment on the network, like it, or delete it (deleting the comment that started the thread closes the conversation to replies). A reply Rizamo reports as failed can be retried; Rizamo never sends it twice. A thread where only the account wrote, such as a reply made in the network's app, arrives resolved; a new message from someone reopens it.

**Delivery:** every 15 minutes Kuraka also reads Rizamo's event list from the last run (minus 10 minutes), so events the webhook missed still arrive. Messages from before the inbox existed are not imported. **Rename** changes the inbox's name in Libredesk and in the panel; a name changed in Libredesk alone is not seen by the panel. Deleting an inbox in the section deletes it in Libredesk; its past conversations stay.

## Migration tool (Phase 5)

Package `internal/migrate` copies one mailbox from any IMAP server into a Stalwart mailbox:

- **Access:**
  - Source: IMAP with the user's credentials. TLS by default; STARTTLS and plain only when chosen explicitly.
  - Target: IMAP to `KURAKA_MAIL_HOST:993`, logged in with an app password created for the job and destroyed afterwards.
- **Folders:**
  - Every source folder is copied.
  - Special-use folders (Sent, Drafts, Trash, Junk, Archive) map to the target's special-use folders; the rest keep their names, creating parents as needed.
- **Messages:** `APPEND` keeps the flags and the internal date.
- **Idempotent:** a message whose Message-ID already exists in the target folder is skipped, so a job can be re-run after a failure or to catch up before the MX switch.
- **Execution:**
  - Runs in a background worker pool (`KURAKA_MIGRATION_WORKERS`, default 2), reporting progress to the DB.
  - Cancellable.
  - A job left `running` at startup is marked `failed` with "interrupted".

## Libredesk provisioning (Phase 5)

A superadmin fills **Create helpdesk** with the tenant and public hostname. `POST /api/v1/helpdesks/provision` returns a ZIP containing `docker-compose.yml`, `config.toml`, `.env`, `desk.caddy`, `install.sh` and bilingual `README.txt`, and stores a `pending` helpdesk with its System password encrypted. Keep the ZIP and extracted secrets private.

For installation from the panel without SSH, send `{tenant_id, host, install:true}` to the same endpoint. `KURAKA_UPDATES_DIR` must be set; otherwise it returns `409 updates_disabled` with `KURAKA_UPDATES_DIR is not set`. Kuraka creates the same pending helpdesk and DNS record, writes `install-<name>.json` atomically with mode `0600` and fields `{name, host, system_password}`, then returns `201` with the helpdesk JSON plus `dns` (`created`, `exists`, `manual` or `error`). The name is the sanitized tenant name, capped at 48 characters, with `tenant` as fallback. The System password in this request is a secret; the host removes the request after processing. If writing the request fails, Kuraka removes the new pending helpdesk so provisioning can be retried.

The existing root host timer installs into `${KURAKA_DEPLOY:-/root/kuraka/deploy}/desks/<name>`. It validates all three fields and the request filename, then runs the trusted `ghcr.io/inkanode/kuraka:<KURAKA_VERSION>` image (`latest` by default) with `--network none` and `KURAKA_BUNDLE_SYSTEM_PASSWORD` to render `kuraka bundle <name> <host>` as a tar stream. Root extracts that stream and runs its `install.sh`; it never executes a compose file or script written by Kuraka. An existing `docker-compose.yml` returns `already installed`. Failed rendering removes the directory; once the installer may have started Compose, the directory is retained to protect partial installation data.

Poll `GET /api/v1/helpdesks/{id}/install` as a superadmin. It returns `{status, message}`: `installing` while the request exists; otherwise `ok` or `error` from `install-<name>.result.json`, or `none` without an install request/result (also when updates are disabled or the helpdesk was connected by URL). The name comes from the stored internal container URL, so renaming the tenant does not change the status path. A pending request takes precedence over an older result. Kuraka activates the helpdesk automatically within ~20 s after the host install finishes, without the panel open. Omitting `install` or sending `false` keeps the ZIP download as a fallback.

Unzip on the VPS and run `sh install.sh`. The installer starts Libredesk **v2.9.2**, Postgres and Redis, waits up to 180 seconds for the app logs to contain `server starting`, removes `LIBREDESK_SYSTEM_USER_PASSWORD` from `.env` (only the first idempotent install needs it), copies the HTTPS site into `${KURAKA_DEPLOY:-/root/kuraka/deploy}/sites/` and reloads Caddy. Caddy and Kuraka reach `http://kuraka-<name>-desk:9000` over `kuraka_mail`; Libredesk has no published host port. Kuraka never gets the Docker socket.

The hostname must point to the VPS. When a matching tenant domain has a Cloudflare provider, Kuraka creates an unproxied CNAME to `KURAKA_MAIL_HOST`; any existing record at that name is preserved. `X-Kuraka-DNS` reports `created`, `exists`, `manual` (no provider) or `error`. A DNS failure never discards the ZIP.

Press **Activate** in Kuraka (opening Integrations also tries once for each pending row). Kuraka logs in as System, takes the returned user ID, manually carries the Secure session and CSRF cookies over internal HTTP, and creates an agent API key with `X-CSRFTOKEN`. Login itself requires no CSRF token or Origin/Referer header. Activation verifies the new key, encrypts its secret, clears the stored setup password and marks the helpdesk `ready`. Activations are serialized so concurrent calls never regenerate an already stored key. Unavailable instances return `409 helpdesk_not_ready`; pending instances cannot connect mailboxes.

The System password is only used by Kuraka once at activation. After **Activate**, delete the downloaded ZIP. System is not used by people; Libredesk retains it internally and Kuraka uses its Admin API key.

After activation, a superadmin presses **Create account** on a ready helpdesk in **Integrations**, with role **Admin** (default) or **Agent**. Libredesk always creates the System user and it cannot be deleted; Kuraka uses it through its API key, people never sign in with it. **My Kuraka account** asks for the current Kuraka password, verifies it (same rate limits as login; a wrong password is `422`, never `401`) and reuses it in Libredesk when it passes Libredesk v2.9.2 `IsStrongPassword` (10-72 bytes, upper, lower, digit and symbol); otherwise a random password is generated. **Another person** takes a name and email and always gets a generated password. Kuraka creates the agent, then sets the password in a second request because Libredesk ignores `new_password` on creation. The response is `{email, url}` plus `password` only when generated, shown once. An existing agent returns `409 conflict`; other upstream failures return `502 upstream_error`. If the password update fails after creation, the agent remains with an unknown password; an administrator must reset it in Libredesk.

**My Kuraka account** also offers a checked option, `sync` (default `true`), to keep the Libredesk password in step with the Kuraka one. Kuraka stores the agent id in `helpdesk_agents`; each later `POST /auth/password` reads the agent and writes it back with the new password, keeping its roles, teams and enabled state. The Kuraka change never fails because of Libredesk: the response adds `helpdesk_synced`, `helpdesk_weak` (the new password fails `IsStrongPassword` and was not sent) and `helpdesk_failed` counts, and the account page warns about the last two. Pending helpdesks are skipped.

The manual **Connect Libredesk** form still registers existing instances as `ready`. New mailbox forms offer a checked **Connect to Libredesk** option when the domain's tenant has a ready helpdesk. Connection failures show a warning while preserving the created mailbox and its generated password.

## Updates

Before processing Libredesk updates, the same host timer processes regular, non-symlink `install-*.json` requests, skipping `*.result.json`. Names must match `^[a-z0-9]+(-[a-z0-9]+)*$` and be at most 48 characters; hosts must match `^([a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?\.)+[a-z]{2,63}$`; passwords must match `^Aa9![0-9a-f]{48}$`; the filename must be exactly `install-<name>.json`. Invalid requests are logged and removed. Each valid attempt writes `install-<name>.result.json` through the root-only temporary directory with `status`, `message` and `at`, then removes the request. Successful installs record the image tag in `tag` and `current` and the settings proof in `settings_version`. Results contain no passwords.

Superadmins see versions and updates on the **System** page (`#/system`), in one card each for Kuraka itself, the Stalwart mail server ([stalwartlabs/stalwart](https://github.com/stalwartlabs/stalwart)), the Stalwart web interface (Kuraka's build of [stalwartlabs/webui](https://github.com/stalwartlabs/webui)) and every helpdesk provisioned by Kuraka (internal URL host `kuraka-<name>-desk`; helpdesks connected by URL are not listed).

- **Check:** Kuraka reads `GET https://api.github.com/repos/{owner}/{repo}/releases/latest` (`tag_name`) for `stalwartlabs/stalwart` and `InkaNode/kuraka`, one minute after start and then every 24 hours, plus **Check now** (`POST /updates/check`, at most once per 30 seconds; otherwise the cached result is returned). Tags are kept in memory; a failed lookup keeps the previous tag and reports `error`.
- **States:** `current` (up to date), `available` (update found), `updating`, `error` (with a message), `unknown` (no release read yet).
- **Stalwart:** the image tag comes from `STALWART_VERSION` in `deploy/.env` (default `v1.0.2` in `deploy/docker-compose.yml`, which deploys reset to `origin/main`, so the version is never edited there). Kuraka gets the same value as `KURAKA_STALWART_VERSION`. **Update now** asks for confirmation (mail pauses for a few seconds), then writes `KURAKA_UPDATES_DIR/stalwart.json` = `{"tag"}` (`POST /updates/stalwart`) with the same checks and `409`s as Libredesk. The host timer sets `STALWART_VERSION` in `deploy/.env` (file mode kept), runs `docker compose pull stalwart`, starts it once with `STALWART_UPDATE_ROLE_PERMISSIONS=true` (adds new permissions to the default roles), waits up to 180 seconds until it is healthy or answers `/jmap/session`, then runs `docker compose up -d stalwart kuraka` without the variable. On failure it restores the previous `STALWART_VERSION` and restarts Stalwart. The result goes to `stalwart.result.json`. Update the web interface right after: the card reminds you.
- **Web interface:** Kuraka releases build it with `patches/stalwart-webui` and attach `stalwart-webui.zip`, so its latest version is the latest Kuraka release. **Update now** sets the `resourceUrl` of the `x:Application` served at `/admin` to `https://github.com/InkaNode/kuraka/releases/latest/download/stalwart-webui.zip` when it differs (as `deploy/setup.sh` does), then runs the JMAP action `x:Action/set` `{"@type": "UpdateApps"}`, which makes Stalwart download its app bundles again, and stores the applied Kuraka tag (`webui_applied`) and its upstream version from `patches/stalwart-webui/UPSTREAM` (`webui_version`, `patches.Upstream`) in the `settings` table (migration 0006). A tag stored before 0.3.1 has no version and reads as `v2.0.6`. Until the first update the current tag is empty and shown as an available update.
- **Libredesk:** every Kuraka release builds `ghcr.io/inkanode/libredesk` from `provision.LibredeskVersion` (equal to `REF` in `patches/libredesk/UPSTREAM`) and `patches/libredesk`, and tags it `<upstream>` (moved by every release) and `sha-<commit>`, the last commit that changed `patches/libredesk` (`git log -1 -- patches/libredesk`). The release passes that commit to the Kuraka image as the `LIBREDESK_COMMIT` build argument (`version.LibredeskCommit`). New bundles install and **Update now** offers `sha-<version.LibredeskCommit>` (`provision.LibredeskTag`), so only a patch change offers **New patches**, and a rollback always finds the old image; a build without that commit uses `<upstream>`. That image exists only for commits the release workflow published on `main`. The package must be public so hosts can pull it. **Update now** asks for confirmation, then writes `KURAKA_UPDATES_DIR/libredesk-<container>.json` = `{"container", "tag", "version"}` atomically, `version` being the upstream version. Kuraka only sends `sha-<40 hex>` or `vX.Y.Z` tags; the host also accepts `vX.Y.Z-kuraka.X.Y.Z` requests from releases before 0.3.1; a request already pending returns `409`, and so does an unset `KURAKA_UPDATES_DIR` (`updates_disabled`). The page re-reads the state every 10 seconds while an update runs.
- **Channel settings:** a successful install or update records `settings_version: 2` for `LIBREDESK_WHATSAPP__API_URL: http://kuraka:8080/wa`, `LIBREDESK_META__API_URL: http://kuraka:8080/meta` and `LIBREDESK_SOCIAL__RELAY_URL: http://kuraka:8080/social-relay`. Kuraka offers the update for older results without that proof, including when the current image tag matches the latest one. When host updates are enabled, Kuraka checks the result before creating a WhatsApp QR channel or linking a Rizamo account to a provisioned helpdesk. Use `bash scripts/ci/check-libredesk-settings.sh` to test the Compose edit in a temporary directory.
- **Host timer:** `kuraka-updates.timer` (installed by `deploy/setup.sh`, every minute) runs `deploy/apply-updates.sh` as root under `flock /run/kuraka-updates.lock`. It dumps the database to `backup-<UTC time>.sql` (mode 600) in the helpdesk's compose directory, sets the `app` image and adds the channel settings under `app` → `environment:` in `docker-compose.yml`. It runs `docker compose pull app` and `docker compose up -d app` (the app runs `--upgrade` on every start) and waits up to 180 seconds for `server starting`. On failure it restores the previous image, restores the database if the upgrade may have run, and restarts the app. The channel settings may stay in Compose. It writes `libredesk-<container>.result.json` with `tag`, `status`, `message`, `at`, `current`, `version` (the upstream version of `current` when known) and `settings_version`, then removes the request.
- **Version shown:** the table shows the upstream version (`v2.9.2`, `v2.0.6`) for Libredesk and the web interface, not the tag; the server compares tags and sends `kind` `version` (new upstream version) or `patches` (same version, new Kuraka build), shown as **New patches**. A pending request is `updating`; otherwise `current` from the result file, with the version from its `version` or, for older tags, the part before `-kuraka.`, else `KURAKA_STALWART_VERSION` or `provision.LibredeskVersion`. A helpdesk without a result has an unknown tag and is offered the update. An `error` result for the latest tag shows its message, and **Update now** retries it.
- **Kuraka:** releases come from `InkaNode/kuraka`. `.github/workflows/release.yml` runs after every successful CI push to `main` and republishes the release `v<version>` (version from `internal/version/version.go`) with every commit since `chore: bump version to <version>`, targeting the pushed commit, plus the images `<version>`, `<major>.<minor>`, `latest` (stable versions only) and `sha-<commit>`. Kuraka reads the release's `target_commitish` and `html_url` and compares them with its own `version.Version` and `version.Commit` (set at build time from the `KURAKA_COMMIT` build argument). `available` has `kind` `version` (new tag) or `commits` (same tag, new commits). **Update Kuraka** asks for confirmation (the panel is down for a few minutes, mail and helpdesks keep working) and writes `kuraka.json` = `{"tag", "commit"}` (`POST /updates/kuraka`). The host timer handles it last: it requires a full commit on `origin/main`, stops Kuraka, saves its data volume to `deploy/backups/kuraka-<UTC time>.tar`, runs `git reset --hard <commit>` in the checkout, sets `KURAKA_VERSION=sha-<commit>` in `deploy/.env`, pulls that image (or builds it from the checkout when the pull fails), runs `docker compose up -d`, reloads Caddy and waits up to 180 seconds for a healthy container. On failure it restores the checkout, `KURAKA_VERSION` and the data, then restarts. The script runs from a private copy because the checkout can replace it.
- **Maintenance page:** while Kuraka is down, Caddy answers the panel with `503` and `KURAKA_MAINTENANCE_DIR/index.html` (`deploy/maintenance/`, written by Kuraka at start and whenever the global Kuraka branding is saved: name, color, logo inlined, optional `maintenance_message`), or `deploy/maintenance.html` if Kuraka never wrote one. It reloads itself every 20 seconds.
- **Waiting for Kuraka:** `internal/addons.Supported` holds the highest `MAJOR.MINOR` of Stalwart (`1.3`) the addons were tested with (the web interface and Libredesk follow Kuraka releases). A newer release shows `waiting` with `supported`, and its update request returns `409` until a Kuraka release raises the table.
- **Security:** Kuraka never gets the Docker socket. Its Libredesk request supplies only the container, tag and upstream version. The root script validates all three, requires `^kuraka-[a-z0-9-]+-desk$`, checks that the filename matches the container, skips symlinks and takes the compose directory from the container's `com.docker.compose.project.working_dir` label. The channel URLs are fixed in the script. For Stalwart it reads only the tag and always uses its own deploy directory (`KURAKA_DEPLOY`); for Kuraka only the tag and a 40-character commit that must be on `origin/main`.

## Branding

Superadmins set branding globally or for one tenant (migration 0007, tables `branding` and `branding_assets`). Each app has its own row and a shared `default` row; every empty field inherits, in this order: tenant app, tenant default, global app, global default.

- **Kuraka:** name, logo, icon, color, gradient (`gradient_from`, `gradient_to`) and banner. `GET /branding/kuraka` is public; a signed-in tenant user gets the tenant's values, everyone else the global ones.
- **Stalwart:** the same fields, global only (one shared server; tenant rows are rejected and ignored). The Stalwart addon applies them through `/_kuraka/addon/`.
- **Libredesk (`desk`):** only name, logo and favicon (`icon`). Saving `default` or `desk` pushes them to every ready helpdesk in scope (`app.site_name`, `app.logo_url`, `app.favicon_url` in its general settings, other settings unchanged), and so does activation. A helpdesk provisioned by Kuraka also gets `app.root_url` = `https://<name>`, even with no branding. Push failures are reported per helpdesk and do not fail the save.
- **Images:** uploaded as a base64 data URL, at most 512 KiB, PNG, JPEG, WebP, GIF or SVG (bytes must match the declared type). Served at `/branding/assets/{id}` (absolute URLs from `KURAKA_PUBLIC_URL`) with a one-year immutable cache; SVG gets a sandbox CSP. Unreferenced uploads older than an hour are deleted on the next save.
- **Validation:** names are trimmed, at most 64 characters, no control characters; colors are `#rrggbb`, stored lowercase.

## Customization addons

Kuraka no longer ships a fork of the Stalwart web interface. The custom Caddy image (`deploy/caddy`, with `replace-response`) adds `<link rel=stylesheet href=/_kuraka/addon/<app>.css>` and `<script defer src=/_kuraka/addon/<app>.js>` before `</head>` of every HTML page of the mail host (`stalwart`) and of each provisioned helpdesk (`desk`), and proxies `/_kuraka/addon/*` to Kuraka. Public: `GET /_kuraka/addon/<app>.css|js|json` (branding as CSS variables and JSON, empty when disabled) and `POST /_kuraka/addon/<app>/report` (`{version, missing}`, rate-limited). The Stalwart addon applies name, icon, logo (header and login) and color; the desk addon applies icon, color (from Default) and the login logo. In `/admin` the Stalwart addon hides the views Kuraka manages (`x:Account/User`, `x:Tenant`, `x:Domain`, `x:DkimSignature`) and Enterprise views behind a toggle. If an expected element is missing after 5 seconds it leaves the original interface alone and reports the probe ids; the **System** page then asks to wait for a Kuraka update. Superadmins can disable each addon there (`GET /api/v1/addons`, `PUT /api/v1/addons/{app}` `{disabled}`).

## Security

Stalwart blocks addresses that look like attacks, such as many failed logins or port scans. The **Security** page (superadmins) lists those blocks with the reason, since when and until when, and lets you remove one.

- **External** addresses: **Unblock** removes the block. If the address attacks again, Stalwart blocks it again.
- **Internal** addresses (private or loopback): usually the Caddy proxy, and while it is blocked webmail can show error 502. **Fix** removes the block and adds its network (/24 for IPv4, /64 for IPv6) to Stalwart's allowed list so it is not blocked again. Kuraka works out that network from Stalwart's record, never from the browser.
- Every change reloads Stalwart's blocked list, so it takes effect at once. The audit log records the address and the trusted network.

## New configuration

| Variable | Default | Purpose |
|---|---|---|
| `KURAKA_MAIL_HOST` | `mail.example.com` style, required for helpdesk and migrations | IMAP/SMTP host given to Libredesk and used as migration target |
| `KURAKA_MAIL_TLS_SKIP_VERIFY` | `false` | lab only: self-signed certificates |
| `KURAKA_DNS_RESOLVER` | `1.1.1.1:53` | resolver for public DNS checks |
| `KURAKA_MIGRATION_WORKERS` | `2` | concurrent migration jobs |
| `KURAKA_UPDATES_DIR` | empty (host updates and Libredesk panel installation disabled) | absolute directory shared with `deploy/apply-updates.sh`; `/updates` in `deploy/docker-compose.yml` |
| `KURAKA_MAINTENANCE_DIR` | empty (no branded maintenance page) | absolute directory where Kuraka writes `index.html` for Caddy; `/maintenance` in `deploy/docker-compose.yml` |
| `KURAKA_STALWART_VERSION` | `v1.0.2` | Stalwart version shown before the first update; `STALWART_VERSION` from `deploy/.env` in `deploy/docker-compose.yml` |

## HTTP API additions (`/api/v1`)

| Method and path | Who | Purpose |
|---|---|---|
| `GET/POST /dns-providers`, `DELETE /dns-providers/{id}` | superadmin; tenant_admin for own tenant | token verified on create, never returned |
| `PUT /domains/{id}/dns-provider` | domain access + provider usable | `{provider_id|null}` |
| `POST /domains/{id}/dns/zone` | domain access + provider usable | `{provider_id}`; creates the Cloudflare zone, assigns the provider, returns `{domain, zone: {name, status, name_servers}}` |
| `GET /domains/{id}/dns/check` | domain access | per-record status and summary |
| `POST /domains/{id}/dns/plan` | domain access, provider set | dry run: changes and conflicts |
| `POST /domains/{id}/dns/apply` | domain access, provider set | `{replace_conflicts}`; returns applied changes and `custom` (see Custom DNS records) |
| `GET/POST /domains/{id}/dns/records` | domain access | list or add a custom record `{type, name, content, priority?, proxied?}`; `201` on create, `422` names the invalid field, `409` duplicate |
| `PUT/DELETE /domains/{id}/dns/records/{record}` | domain access | edit (same body) or delete; delete also removes the Cloudflare record the panel published |
| `POST /domains/{id}/dns/records/{record}/replace` | domain access, provider set | `{existing_id}`: overwrite that conflicting Cloudflare record with the custom one |
| `PUT /domains/{id}/alias-redirect` | domain access, provider set | `{target}`: alias domains' web redirects to the target URL |
| `GET/POST /helpdesks`, `DELETE /helpdesks/{id}` | superadmin; tenant_admin for own tenant | credentials verified on create |
| `POST /helpdesks/provision` | superadmin | `{tenant_id, host, install?}`; deployment ZIP and `X-Kuraka-DNS` by default; `install:true` queues host installation and returns `201` helpdesk JSON plus `dns`; stores pending helpdesk |
| `GET /helpdesks/{id}/install` | superadmin only | `{status:"installing"|"ok"|"error"|"none", message}` from the install request/result |
| `POST /helpdesks/{id}/agents` | superadmin only | `{mode:"self", password, role, sync}` (`sync` defaults to `true`) or `{mode:"other", name, email, role}` (Admin default or Agent); returns 201 `{email, url}` plus a generated `password` once; ready helpdesk required |
| `GET /updates`, `POST /updates/check` | superadmin only | `{checked_at, error?, updates_dir, kuraka: {current, commit, latest, latest_commit, url, state, kind?, message?}, webui: {latest, current, state}, libredesk: {latest, helpdesks: [{id, name, current, state, message?}]}}` |
| `POST /updates/kuraka` | superadmin only | Kuraka update available (or a failed one) and a release commit; writes the request file; same body |
| `POST /updates/webui` | superadmin only | Stalwart `UpdateApps`, stores the applied tag; same body |
| `POST /helpdesks/{id}/update` | superadmin only | provisioned helpdesk with an available update (or a failed one); writes the request file; same body |
| `GET /branding/{app}` | public | `kuraka` or `stalwart`; resolved fields, images as absolute URLs, empty fields omitted |
| `GET /branding`, `PUT /branding/{app}` | superadmin only | optional `?tenant=`; GET returns `{scope, global?}`, PUT takes the fields and returns `{saved, desks: [{id, url, error?}]}` |
| `POST /branding/assets` | superadmin only | `{data: "data:<type>;base64,..."}`; returns 201 `{id}` |
| `GET /blocked-ips` | superadmin only | `[{id, address, reason, createdAt, expiresAt, internal, trust}]` |
| `DELETE /blocked-ips/{id}` | superadmin only | removes the block, trusts `trust` for internal addresses, reloads Stalwart's bans; 204 |
| `POST /helpdesks/{id}/activate` | superadmin; tenant_admin for own tenant | creates and verifies API credentials; ready helpdesk or `409 helpdesk_not_ready` |
| `GET/POST /domains/{id}/mailboxes/{mid}/helpdesk`, `DELETE .../helpdesk/{link}` | mailbox access + same-tenant helpdesk | connect and disconnect |
| `GET/POST /domains/{id}/migrations`, `POST /domains/{id}/migrations/{mig}/cancel` | domain access | `{account_id, source_host, source_port, source_tls, source_user, source_password}` |
| `GET /domains/{id}/helpdesks/{helpdesk}/teams` | domain access + same-tenant ready helpdesk | `[{id, name, conversation_assignment_type, members}]` for the live chat team select; see [livechat.md](livechat.md) |
| `GET/POST /domains/{id}/whatsapp`, `GET/PUT/DELETE /domains/{id}/whatsapp/{channel}` | domain access | create takes `{helpdesk_id, name, phone_number_id, waba_id, access_token, app_secret}`; GET returns `settings` (no secrets) and `webhook: {url, verify_token}`; `422 whatsapp_rejected`, `404 whatsapp_missing` |

## CI (Phase 3)

GitHub Actions, `.github/workflows/ci.yml`:

1. **go:** `gofmt -l`, `go vet`, `go test ./...`, build.
2. **web:** `node --check` on every module, plus a script that fails on `innerHTML`, inline styles or external URLs.
3. **integration** (matrix of Stalwart image tags, starting with `v1`):
   - Start Stalwart, finish bootstrap with `x:Bootstrap/set`, restart, create an API key with the returned admin.
   - Run `go test -tags integration ./internal/integration/...`: the Stalwart client contract plus tenant isolation through the real API (two tenants, cross-tenant reads, writes and aliases denied, SMTP RCPT acceptance for mailboxes, aliases and alias domains).
