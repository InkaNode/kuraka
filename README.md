<p align="center">
  <img src="web/static/assets/favicon.svg" width="88" height="88" alt="Kuraka logo">
</p>

<h1 align="center">Kuraka</h1>

<p align="center">
  Self-hosted multi-tenant mail admin panel for <a href="https://stalw.art">Stalwart Mail Server</a>,<br>
  with Cloudflare DNS and <a href="https://libredesk.io">Libredesk</a> helpdesks.
</p>

<p align="center">
  <a href="https://github.com/InkaNode/kuraka/releases/latest"><img src="https://img.shields.io/github/v/release/InkaNode/kuraka?color=A5431E" alt="Release"></a>
  <a href="https://github.com/InkaNode/kuraka/actions/workflows/ci.yml"><img src="https://github.com/InkaNode/kuraka/actions/workflows/ci.yml/badge.svg?branch=main" alt="CI"></a>
  <a href="LICENSE"><img src="https://img.shields.io/badge/license-AGPL--3.0-A5431E" alt="License: AGPL-3.0"></a>
</p>

> In the Inca empire, the *kuraka* governed his community on behalf of the Inca.
> Kuraka lets you hand each customer the keys to their own mail domains.

<p align="center">
  <img src="docs/img/overview.svg" alt="You and your customers use Kuraka, which runs mail on Stalwart, DNS on Cloudflare and helpdesks on Libredesk" width="100%">
</p>

## What it does

- **Tenants and roles:** superadmins manage everything; each tenant admin sees only their own domains, mailboxes, aliases and quotas.
- **DNS on autopilot:** plans, applies and checks the records Stalwart needs through Cloudflare, or shows them for manual setup.
- **Helpdesks:** deploys Libredesk per tenant, connects mailboxes to it and adds its live chat to websites.
- **Branding:** name, logo and colors, global or per tenant, applied to Kuraka, the official Stalwart web interface and Libredesk through small addons.
- **Updates from the panel:** Kuraka, Stalwart, its web interface and Libredesk, with a backup first and rollback on failure.
- **Day to day:** mail queue, metrics, IMAP migrations, blocked IP addresses and an audit log, in Spanish and English.

## How it works

<p align="center">
  <img src="docs/img/architecture.svg" alt="Caddy serves Kuraka, Stalwart and Libredesk on one server; each Kuraka release builds the Stalwart web interface and Libredesk from upstream plus small patches" width="100%">
</p>

Kuraka is one Go binary with an embedded SQLite database, running next to Stalwart, Caddy and the Libredesk helpdesks on one server with Docker Compose.

- **Stalwart** is used as released. Kuraka talks to it only through its public JMAP management API and keeps Stalwart's admin interface private.
- **The Stalwart web interface and Libredesk** are built from their upstream releases plus a few small patches in [`patches/`](patches) (Spanish translations, status icons, an email thread view, an inbox switcher, more automation conditions, teams that keep the assigned agent). Upstream code is never copied into this repository, and each patch says what users lose if it stops applying.
- **Updates:** The System page shows the upstream version of each part. A new upstream release shows as a new version; a Kuraka release that only changes the patches shows as **New patches**. A daily job opens a pull request for every new upstream release, and patches that no longer apply are skipped and listed on the System page until they are fixed.
- **Security:** Kuraka never gets the Docker socket. Updates are applied by a small timer on the host that accepts only a validated version, backs up first and rolls back on failure.

## Install

One VPS with Docker Compose:

```sh
git clone https://github.com/InkaNode/kuraka.git && cd kuraka
cp deploy/.env.example deploy/.env   # set PANEL_HOST, MAIL_HOST, MAIL_DOMAIN, ACME_EMAIL
bash deploy/setup.sh
```

You need a VPS with 2 GB of RAM or more, Docker with Compose, ports 25, 80, 443, 465 and 993 open (outbound 25 too) and DNS records for the panel and mail hosts. Requirements, DNS and next steps: [docs/install.md](docs/install.md).

## Docs

- [Install](docs/install.md)
- [Architecture](docs/architecture.md)
- [Integrations](docs/integrations.md): Cloudflare, Libredesk, branding and updates
- [Live chat](docs/livechat.md): pre-chat form, menu, teams and offline handling
- [UI](docs/ui.md)
- [Changelog](CHANGELOG.md)
- [Contributing](CONTRIBUTING.md): versions and commits

## Versions

### 0.6.2 (2026-12-16, current)

This release brings Rizamo mentions to the helpdesk and private replies to comments.

#### Libredesk patches

- `social` inboxes for mentions, with where the mention is and a link to the post, and **Reply privately** on Instagram and Facebook comments, once per comment.

#### Kuraka

- Offer a **Mentions** inbox on the domain page for Instagram, Facebook and TikTok accounts whose mentions Rizamo reads.
- Relay private replies to Rizamo and explain why one is refused: already sent, past 7 days, or the account cannot send messages.

### 0.6.1 (2026-12-15)

This release adds signatures by tag and supports Stalwart 1.3.

#### Libredesk patches

- Signatures by conversation tag, a signature for live chat inboxes, and email signature images by URL, at most 200 px wide.

#### Kuraka

- Offer Stalwart 1.3.x in **System > Updates** once the web interface is on 2.3.
- Stop showing webmail design reports stored by earlier Kuraka releases.

### 0.6.0 (2026-12-14)

This release merges conversations and brings comments, Google reviews and Bluesky messages from Rizamo to the helpdesk.

#### Libredesk patches

- Merge and separate conversations, read their combined history and reply through the chosen channel.
- Add `social` inboxes: one conversation per Rizamo thread with its post or review, text replies within each network's limit, and hiding, liking or deleting comments on the network. Deleted comments stay struck through with who deleted them and when, and edited ones keep their history.
- Searchable inbox switcher: several inboxes at once, grouped by client and type with each network's icon, renaming for admins, and a client column in the admin inbox list.
- Readable status icon on the conversation's status button.

#### Kuraka

- Add **Comments, reviews and Bluesky** to the domain page: connect accounts of every network but X and Pinterest, reconnect them, and give each account one inbox per type (comments, Google reviews, Bluesky messages).
- Rename social inboxes from the domain page, in the panel and in the helpdesk.
- Let the superadmin choose in **Integrations > Rizamo** which tenants can connect new accounts, which Rizamo bills. All are off after the update.
- Deliver threads to social inboxes with signed webhooks, relay replies and moderation to Rizamo, and fetch events the webhook missed every 15 minutes.

#### Deployment

- Move the webmail to Stalwart WebUI 2.3.0 with Kuraka's branding, views menu and Spanish translation.
- Add `LIBREDESK_SOCIAL__RELAY_URL` to helpdesk bundles. **System > Updates** applies it with the new Libredesk image (settings version 2).
- Block `/social-relay` on the panel host in `deploy/Caddyfile`.

<details>
<summary>Older versions</summary>

### 0.5.5 (2026-12-13)

This release adds inbox signatures, moves the webmail to Stalwart WebUI `v2.2.0` and fixes info tips.

#### Libredesk patches

- Add a signature per inbox (**Admin > Inboxes > Edit inbox > Signature**): formatted text and a logo for email, short plain text for WhatsApp, Instagram and Messenger. It is added to public agent replies from the Desk and the API, with a preview under the editor and a **No signature** option, and never to private notes, automations, CSAT surveys or WhatsApp templates.

#### Stalwart WebUI patches

- Update Stalwart WebUI to `v2.2.0` and port Kuraka's branding, the Kuraka-managed views menu and the Spanish translation.

#### Kuraka

- Accept WebUI `v2.2.x` and offer it in **System > Updates**.
- Follow Stalwart 1.2.4's views schema redirect, so the webmail keeps Kuraka's design, and keep the brand color in dark mode.
- Open info tips next to their icon.

### 0.5.4 (2026-12-13)

This release fixes WhatsApp replies to customers who hide their phone number.

#### Kuraka

- Keep WhatsApp contacts known only by a hidden ID across restarts, and find the ones seen before, so replies through numbers connected by QR code reach them after an update.

### 0.5.3 (2026-12-13)

This release lets WhatsApp inboxes connected by QR code send free text at any time.

#### Libredesk patches

- Skip the 24-hour reply window on WhatsApp inboxes connected by QR code, from the Desk and the API, and hide the closed-window notice and the template button there. Inboxes on Meta's official API keep the 24-hour rule and templates.

#### Kuraka

- Mark WhatsApp inboxes connected by QR code in Libredesk, including existing ones when Kuraka starts.

### 0.5.2 (2026-12-06)

This release moves the helpdesk to Libredesk `v2.10.0` and keeps every Kuraka improvement.

#### Libredesk patches

- Update Libredesk to `v2.10.0` and port all Kuraka patches, including team weight and inbox order, instant assignment, Messenger and Instagram inboxes, ticket numbers, the live chat **Waiting** status and the WhatsApp formatting toolbar.

#### Kuraka

- Accept Libredesk `v2.10.x` helpdesks. Update each one from **System > Updates**; its database is updated on the first start.

### 0.5.1 (2026-12-03)

This release names addon problems and fixes info tips and the webmail design check.

#### Kuraka

- List in **System > Updates** which parts failed when the webmail or Desk shows its original design.
- Keep info tips inside the screen.
- Run the webmail design check only after Stalwart's admin screen loads, and retry once, so a slow start, the setup wizard or an error page no longer switches the webmail to its original design.

### 0.5.0 (2026-12-03)

This release adds custom DNS records.

#### Kuraka

- Add, edit and delete CNAME, TXT, A, AAAA and MX records for any service (Shopify, Google, Meta...) in a domain's **DNS** tab, with the Cloudflare proxy off by default.
- **Publish to Cloudflare** changes only those records, never mail records or records the panel did not create, and replaces a clashing record only after **Replace**.
- **Verify DNS** shows each custom record's status.

### 0.4.1 (2026-12-01)

This release adds free text and formatting to WhatsApp messages.

#### Libredesk patches

- Send a free text message (the default) or a template from **New conversation > WhatsApp**. Official Meta numbers can only write to contacts who wrote in the last 24 hours.
- Format WhatsApp replies with bold, italic, strikethrough, monospace, inline code, lists and quotes.

### 0.4.0 (2026-12-01)

Kuraka adds website live chat, WhatsApp by QR code or the official Cloud API, and Instagram and Facebook Messenger through Rizamo. Libredesk gains new automation and inbox controls, and Kuraka supports Stalwart `v1.2.x`.

#### Kuraka

- Manage Libredesk channels on existing helpdesks even when the image tag is current.
- Connect and unlink Instagram and Facebook accounts through Rizamo and reply with text in Libredesk.
- Pair WhatsApp by QR code or connect through the official Cloud API and configure its webhook.
- Exchange text and media on QR-linked WhatsApp numbers, with replies and delivery and read marks.
- Create and edit domain live chats with a pre-chat form, menu, team routing, offline handling and appearance settings.
- Copy embed code or AI instructions. New chats use the public HTTPS helpdesk address and allow the domain and its subdomains.
- View versions, updates, patches and customization in separate System cards, with automatic update refresh.

#### Libredesk patches

- End and reopen live chats, use **Waiting** when no agent is available, and skip repeat last-name prompts.
- Manage rules with icons and switches, assign to the agent who acted, or unassign the agent.
- Count business hours only in **Hours since** conditions, track tag age and require the event to have occurred.
- Keep assigned agents on team transfers and configure instant Round robin assignment and pending checks.
- Start new helpdesks with Monday to Friday business hours from 08:00 to 17:00.
- Group conversations by status, use sort menu icons, collapse the sidebar and order team inboxes.
- Fill tags with soft colours, set profile photos, show stable contact avatar colours, and collapse grouped activity events.
- Group inboxes by client domain with channel icons, and drop resolved conversations from the list at once.
- Number tickets from 1 and use the ticket number in conversation links and the list.
- Translate all screens into Spanish and hide Kuraka-managed channel controls behind **Show all**.

#### Stalwart and mail admin patches

- Support Stalwart `v1.2.x` and update default role permissions on first start after upgrading.
- Follow the browser language when the mail admin account is set to English. Server-provided form names stay in English.

#### Deployment

- Update the Stalwart web interface to `v2.1.1` before updating Stalwart to `v1.2.x`.
- Configure the Kuraka WhatsApp and Rizamo endpoints in existing bundles and back up `whatsapp.db`.
- Set the public Root URL on provisioned helpdesks and block releases when required database patches fail to apply.

### 0.3.2 (2026-11-16)

This release fixes email threading and inbox names, updates Libredesk image tagging, and removes the Profile page.

#### Kuraka

- Sync mailbox display names to Libredesk inbox names and outgoing sender names.

#### Libredesk patches

- Render incoming email in the active theme, with a fade above **Expand** for long messages.
- Remove **Account → Profile** and manage agent details in **Admin → Agents**.

#### Deployment

- Tag the Libredesk image by the last commit that changed its patches so **New patches** only appears when patches change.

### 0.3.1 (2026-11-15)

This release shows upstream versions in System, changes Libredesk image tags and adjusts email threads in dark mode.

#### Kuraka

- Show Libredesk `v2.9.2` and Stalwart web interface `v2.0.6`, with **New patches** for patch-only updates.

#### Libredesk patches

- Fade long emails to white above **Expand** in dark mode and fit the white box to the message width.

#### Deployment

- Publish upstream and `sha-<commit>` Libredesk tags and use immutable commit tags for installs, updates and rollbacks.

#### Documentation

- Add overview and architecture images and README sections on patches, updates and security.

### 0.3.0 (2026-11-15)

This release adds patched upstream builds and Libredesk automation conditions, and supports Stalwart `v1.1.x`.

#### Kuraka

- List Libredesk helpdesks by domain and explain **Waiting for Kuraka** in a tooltip.

#### Libredesk patches

- Add status icons, flat email threads and a client-grouped inbox switcher.
- Add tag events and conditions for tags, contact details, channels and custom fields, with rule validation.

#### Stalwart and mail admin patches

- Support Stalwart `v1.1.x` and update default roles with passkey permissions on first start after upgrading.

#### Deployment

- Build Libredesk and Stalwart web interface patches in CI and publish the image and web interface ZIP.
- Open upstream update pull requests daily and show skipped patches and their impact in System.

### 0.2.0 (2026-11-05)

This release adds a superadmin onboarding wizard that sets up domains, DNS, mailboxes and Libredesk.

#### Kuraka

- Create or select a client, add or import domains, and set up mailboxes, a tenant admin and a helpdesk.
- Show generated passwords once and skip completed steps when onboarding is retried.
- Choose the DNS provider from the domain's existing zone and create Cloudflare zones from the DNS tab.

#### Deployment

- Install and activate Libredesk without SSH and show installation progress in Kuraka.

### 0.1.1 (2026-11-05)

This release uses the Stalwart web interface fonts in Kuraka.

#### Kuraka

- Use Inter for text, Plus Jakarta Sans for headings and JetBrains Mono for code.

### 0.1.0 (2026-11-04)

The first release includes multi-tenant mail administration, Libredesk setup and managed updates.

#### Kuraka

- Manage tenants, domains, alias domains, mailboxes, aliases and quotas through the JMAP-backed API.
- Use the English or Spanish panel, guided domain setup, in-app docs and Cloudflare DNS tools.
- Inspect the mail queue, retry or cancel mail, and run IMAP migration jobs with progress and cancellation.
- View Prometheus metrics and receive threshold and reachability alerts by webhook or email.
- Use TOTP two-factor authentication, login rate limiting and an audit log of mutating actions.
- Create and activate per-tenant helpdesks, create agent accounts and connect mailboxes with revocable app passwords.
- Configure global or tenant branding for Kuraka, Stalwart and Libredesk.

#### Libredesk patches

- Apply customization through a Kuraka addon served by Caddy.

#### Stalwart and mail admin patches

- Apply customization to the official Stalwart web interface through a Kuraka addon.
- Inspect and remove automatic Stalwart IP blocks and trust internal subnets.

#### Deployment

- Check for Kuraka, Stalwart, web interface and Libredesk updates, with rollback for timer-managed updates.
- Show a Caddy maintenance page during Kuraka updates and gate upstream upgrades beyond the tested minor version.
- Publish releases and tagged images through GitHub Actions, with Go, web and Stalwart integration checks.
- Deploy Caddy, Stalwart and Kuraka from the bundle and provision helpdesks with HTTPS and Cloudflare CNAMEs.

</details>

See [CHANGELOG.md](CHANGELOG.md) for full details.

## Roadmap

- **Other helpdesks:** connect mailboxes and live chats to helpdesks other than Libredesk.

## License

[AGPL-3.0](LICENSE). Copyright © 2026 InkaNode. Not affiliated with Stalwart Labs or Libredesk.

<p align="center"><a href="https://inkanode.com"><picture><source media="(prefers-color-scheme: dark)" srcset="https://raw.githubusercontent.com/inkanode/.github/main/brand/powered-by-dark.svg"><img src="https://raw.githubusercontent.com/inkanode/.github/main/brand/powered-by-light.svg" width="184" height="40" alt="Powered by InkaNode"></picture></a></p>
