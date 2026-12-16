# Changelog

All notable changes to this project are documented in this file.

The format is based on [Keep a Changelog](https://keepachangelog.com/en/1.1.0/), and this project adheres to [Semantic Versioning](https://semver.org/spec/v2.0.0.html).

## [0.6.2] - 2026-12-16

### Added

- **Mentions**: through Rizamo, posts and comments by other accounts that mention an Instagram, Facebook or TikTok account reach the helpdesk. On the domain page, **Comments, reviews and Bluesky** gives the account a **Mentions** inbox when Rizamo reads its mentions. Agents see whether the caption or a comment mentions the account, with a link to the post, and reply with a public comment. Hiding, liking and deleting are not offered, since the post belongs to another account, and a mention in a TikTok video's caption cannot be answered. Rizamo reads Instagram mentions through Facebook login; on TikTok the account has to log in again once in Rizamo to grant the new permission. Facebook Page mentions come when Rizamo adds them.
- **Private reply to a comment**: on Instagram and Facebook comment conversations, **Reply privately** sends the person who wrote the comment one direct message, as Meta allows: one per comment, within 7 days of it. The conversation then shows when it went, and the message arrives in the account's messages.

## [0.6.1] - 2026-12-15

### Added

- **Signatures by tag**: in **Admin > Inboxes > Edit inbox**, under **Signature**, **Signatures by tag** pairs a tag with a signature. A reply in a conversation with one of those tags gets that signature instead of the normal one; when several match, the first in the list wins. The composer shows the signature that will be sent and follows tag changes. **No signature** still removes it. Automation replies keep going out without a signature.
- **Live chat signature**: live chat inboxes get the **Signature** field and signatures by tag.
- **Signature image by URL**: email signatures take an image by `https` URL as well as by upload, and signature images are at most 200 px wide.

### Changed

- **Stalwart 1.3**: **System > Updates** offers Stalwart 1.3.x. It asks to update the web interface to 2.3 first, as Stalwart's upgrade notes require, and restarts Stalwart once with the new role permissions.
- **Webmail**: Stalwart WebUI 2.3.1, with Kuraka's views menu and Spanish translation.

### Fixed

- **Webmail design status**: a failed design check stored by an earlier Kuraka release, such as "View schema", no longer shows **Original design** after the update. The webmail is checked again the next time an admin opens it.

## [0.6.0] - 2026-12-14

### Added

- **Merge conversations**: agents can merge cases about the same request into one, read their combined history, choose the channel replies go out through, and separate them again.
- **Comments, reviews and Bluesky messages**: through Rizamo, comments on the posts of Instagram, Facebook, Threads, LinkedIn, TikTok, YouTube, Bluesky and Telegram, Google reviews and Bluesky direct messages reach the helpdesk. On the domain page, **Comments, reviews and Bluesky** connects accounts and gives each one an inbox per type. Agents see the post or the review, reply with text within each network's limit, and hide, like or delete comments on the network. A deleted comment stays in the conversation struck through, with who deleted it and when, and an edited one keeps its earlier versions.
- **Inbox switcher**: it searches inboxes, shows several at once, groups them by client and by what they receive, with each network's icon, and admins rename inboxes from it. The domain page's **Comments, reviews and Bluesky** renames social inboxes too, so the panel keeps the helpdesk's name. **Advanced settings** opens the inbox list, which now shows each inbox's client.
- **Who connects Rizamo accounts**: Rizamo bills the team for each new account, so in **Integrations > Rizamo** the superadmin chooses which tenants' admins can connect new accounts. After the update no tenant can, until the superadmin checks it. Reconnecting an account the tenant already has is always allowed.

### Fixed

- **Status button**: the status icon on a conversation's status button was hard to see against its colour.

### Changed

- **Helpdesk update**: social inboxes need the new Libredesk image and its relay setting. **System > Updates** offers both for every helpdesk.
- **Webmail on Stalwart WebUI 2.3.0**: the webmail moves to WebUI 2.3.0 and keeps Kuraka's branding, the menu for Kuraka-managed views and the Spanish translation, now including bookings and polls. **System > Updates** offers it.
- **Rizamo webhook**: it now also receives replies and reviews. Kuraka replaces the old webhook when it starts, and every 15 minutes fetches events the webhook missed.

## [0.5.5] - 2026-12-13

### Added

- **Inbox signature**: each Desk inbox can have a signature, set in **Admin > Inboxes > Edit inbox > Signature**. Email inboxes take formatted text and a logo; WhatsApp, Instagram and Messenger take short plain text. It is added at the end of every public agent reply, from the Desk and the API, shown under the editor, and skipped for private notes, automations, CSAT surveys, WhatsApp templates, messages that already end with it, and replies marked **No signature**.

### Changed

- **Webmail on Stalwart WebUI 2.2.0**: the webmail moves to WebUI 2.2.0 and keeps Kuraka's branding, the menu for Kuraka-managed views and the Spanish translation. **System > Updates** offers it.

### Fixed

- **Webmail design**: the customization works again with Stalwart 1.2.4, which moved the views schema, so the webmail no longer falls back to its original design with "Views schema" listed as a problem.
- **Info tips** open next to their icon on every screen.

## [0.5.4] - 2026-12-13

### Fixed

- **WhatsApp by QR code**: replies to customers who hide their phone number no longer fail with "WhatsApp did not accept the message" after Kuraka restarts or updates. Kuraka now keeps these contacts and finds the ones it saw before.

## [0.5.3] - 2026-12-13

### Fixed

- **WhatsApp by QR code**: inboxes connected by QR code can always send free text, from the Desk and the API, with no 24-hour reply window. They no longer show the closed-window notice or the template button, since templates only work with Meta's official API. Inboxes on Meta's official API keep the 24-hour rule and templates. Existing QR code inboxes are updated when Kuraka starts.

## [0.5.2] - 2026-12-06

### Changed

- **Desk on Libredesk 2.10.0**: the helpdesk moves to Libredesk 2.10.0 and keeps every Kuraka improvement, including team weight and inbox order, instant assignment, Messenger and Instagram inboxes, ticket numbers, the live chat **Waiting** status and the WhatsApp formatting toolbar. Update each helpdesk from **System > Updates**; its database is updated on the first start.

## [0.5.1] - 2026-12-03

### Added

- **Addon problems named**: when the webmail or Desk shows its original design, **System > Updates** lists which parts failed.

### Fixed

- **Info tips** stay inside the screen instead of being cut off at the edge.
- **Webmail design check**: it only runs once Stalwart's admin screen has loaded and retries once, so a slow start, the setup wizard or a Stalwart error page no longer switches the webmail to its original design. Collapsed menu groups and the search box are recognized.

## [0.5.0] - 2026-12-03

### Added

- **Custom DNS records**: a domain's **DNS** tab has a **Custom records** section to add, edit and delete CNAME, TXT, A, AAAA and MX records for any service (Shopify, Google, Meta...), with the Cloudflare proxy off by default. **Publish to Cloudflare** creates or updates only those records and never changes or deletes mail records or records the panel did not create. A record that clashes with one already in Cloudflare is listed as a conflict and is only replaced after confirming **Replace**. **Verify DNS** shows each custom record's status. See [docs/integrations.md](docs/integrations.md).

## [0.4.1] - 2026-12-01

### Added

- **WhatsApp free text in new conversations**: **New conversation > WhatsApp** can send a free text message (the default) or a template. Numbers paired by QR code can write to anyone; official Meta numbers only when the contact wrote in the last 24 hours, otherwise Meta rejects the message and it shows as failed.
- **WhatsApp formatting toolbar**: WhatsApp replies and new messages have bold, italic, strikethrough, monospace, inline code, bulleted and numbered lists and quote, sent as WhatsApp formatting. WhatsApp has no underline.

## [0.4.0] - 2026-12-01

### Added

- **Libredesk channel settings**: superadmins can update existing helpdesks for WhatsApp by QR code, Instagram and Facebook directly from Kuraka, even when the Libredesk image tag is already current.
- **Instagram and Facebook Messenger through Rizamo (backend)**: a superadmin saves a Rizamo API key, each client connects its accounts with a Rizamo link (no Meta Business Verification) and each linked account becomes an Instagram or Messenger inbox in its Libredesk, with text replies. Existing bundles need `LIBREDESK_META__API_URL: http://kuraka:8080/meta` and the new Libredesk patches. See [docs/integrations.md](docs/integrations.md).
- **Instagram and Facebook screens**: **Integrations** has a **Rizamo** card for the API key (superadmin), and each domain page has an **Instagram and Facebook** section to connect, list and unlink accounts.
- **Live chat for websites**: on a domain's page, **Add live chat** creates a Libredesk live chat for your website, with its name, website, language, button colour and side, logo, welcome message and the websites allowed to show it. It then shows the code to paste before `</body>`, with **Copy code** and **Tell your AI**, which copies instructions for the AI assistant that edits your website. Chats are listed under the mailboxes with **Code**, **Edit** and **Delete**.
- **Live chat flow**: each chat sets the form before the chat (the name always; last name, email and phone shown or required), a menu of up to 8 buttons with their answers and three templates, the team that answers (or **Create a team for this chat**), what happens when no agent is available (keep the message waiting, let visitors choose, or only offer email), closing after inactivity (30 minutes on new chats), hiding agent names (on for new chats), the theme (light, dark or as the device) and the chat button icon (your brand icon when left empty). A chat that can wait always shows the email field, and it becomes required when nobody is available. Saving an existing chat replaces its old intro "How can we help?", which repeated the greeting, with "We're here to help". See [docs/livechat.md](docs/livechat.md).
- **WhatsApp**: each domain has a **WhatsApp** section for the official WhatsApp Cloud API, under **Advanced: official Meta API**. **Connect with the official API** asks for the phone number ID, the WhatsApp Business Account ID, the access token and the app secret, has Libredesk check them with Meta and creates the WhatsApp inbox, then shows the callback URL and verify token to paste in the Meta app. Each number has **Webhook**, **Edit** and delete. See [docs/integrations.md](docs/integrations.md).
- **Libredesk live chat**: visitors can press **End chat**, and when an agent resolves or closes the conversation the widget says the chat has ended and offers a new one. Ended chats no longer show as **Continue your conversation**, and an agent reply reopens them for the visitor. Chats created while no agent is available get the new **Waiting** status ("En espera"), which becomes **Open** when an agent is assigned or replies. Visitors who already chatted are not asked again for their last name.
- **Libredesk automations**: rule types, events, conditions and actions show icons, and each rule can have its own icon. Rules are listed in compact rows with an on/off switch, **Edit** and **Delete**.
- **Libredesk tags**: a tag can have one of eight colours, which fills the whole tag in a soft shade with text that stays readable in light and dark mode. Tags without a colour look as before.
- **Libredesk Account**: the user menu shows your photo next to **Account**, with **View photo**, **Change photo** and **Remove photo**.
- **Libredesk conversation list**: **Display as** switches between **List** and **Groups**. Groups show one section per status with its count; each section opens and closes, loads more on its own, and **Closed** starts closed. Views stay a list.
- **Libredesk sort menu**: each order has an icon, also shown on the button.
- **Libredesk sidebar**: a button next to the inbox title shrinks the sidebar to icons, with each name shown on hover, and opens it again. Team inboxes and views come back when it is opened again.
- **Libredesk team inboxes**: each team has a **Weight** from 0 to 1000. Agents sort their team inboxes as **My order** (drag, or Alt + arrow keys), **Alphabetical** or **By weight**, where higher weights go first and teams with the same weight stay together, in the agent's order or by name. Teams the agent never moved go last. **Group by weight** adds a heading per weight. The choice is saved to the agent's account.
- **Libredesk automations**: update rules can assign the conversation to the **Agent who did the action**, and **Assigned user** conditions can compare with that agent. The system, the contact and AI assistants never count as that agent.
- Libredesk automations: **Unassign agent** action.
- **Libredesk automations**: **Hours since** conditions can **Count business hours only**, using the business hours of the assigned team or the default ones from General; nights, closed days and holidays do not count. Without business hours set up, those conditions never match. A new **Hours since tag added** condition counts from when the chosen tag was added.
- **Libredesk Admin → General**: **Collapse activity events after** sets how many activity events in a row are shown before they start collapsed. The default is 2.
- **Libredesk contacts**: contacts without a photo get their own solid avatar colour, one of 40, in the conversation list, messages, the contact panel and Contacts. Each contact always keeps the same colour.
- **Libredesk in Spanish**: every screen is translated, including the 834 texts that were still in English, such as the automation conditions.
- **Mail admin in Spanish**: Stalwart's admin follows the browser language when its account is left in English. Form names sent by the Stalwart server stay in English.
- **Libredesk teams**: **Keep the assigned agent** keeps a conversation's agent when it moves to that team. **Admin → General** chooses whether the new team is enough or both teams need it on. The default is **No**, as before.
- **Libredesk automatic assignment**: Round robin teams give a conversation to an agent as soon as it reaches the team, instead of waiting up to 5 minutes. **Admin → General** sets **Assign instantly** (on by default) and **Check pending conversations every**, from 10 seconds to 1 hour (5 minutes by default), which picks up conversations left without an agent because nobody was available. Each Round robin team can use the general values or its own.
- **Stalwart 1.2**: Kuraka supports Stalwart `v1.2.x`, so System → Updates offers `v1.2.0` instead of waiting. The update starts it once with `STALWART_UPDATE_ROLE_PERMISSIONS=true`, which adds the new mail rule, blocked and safe sender, calendar and Exchange permissions to the default roles. Stalwart 1.2 needs the web interface `v2.1.1` from this release, so update the web interface first.
- **Libredesk business hours**: new helpdesks start with Monday to Friday, 08:00 to 17:00, already chosen in **Admin → General**.
- **WhatsApp by QR code (backend)**: a number can be paired by scanning a QR code, with no Meta account. Kuraka keeps the number as a linked device (`whatsapp.db` next to `kuraka.db`, new table `wa_channels`), creates the Libredesk WhatsApp inbox with its own ids and credentials, and answers Libredesk's WhatsApp calls itself under `/wa` while official Cloud API numbers are passed on to Meta unchanged. Text, images, audio, video, documents, stickers and locations work both ways, with replies and delivered and read marks. New panel routes: `POST /domains/{id}/whatsapp/qr`, `GET .../{channel}/pairing`, `POST .../{channel}/disconnect` and `.../reconnect`; the channel list shows `kind` and `status`. Libredesk bundles set `LIBREDESK_WHATSAPP__API_URL=http://kuraka:8080/wa`: existing bundles must add that line to their `docker-compose.yml` and run `docker compose up -d`, and `deploy/Caddyfile` blocks `/wa` on the panel host (reload Caddy). Back up `whatsapp.db` with the `kuraka_kuraka_data` volume. See [docs/install.md](docs/install.md#whatsapp-by-qr-code).
- **WhatsApp by QR code (screen)**: **Connect WhatsApp** in a domain's WhatsApp section shows the QR code to scan with the business phone, with the steps and **Generate another code** when it expires; each number shows its status, with **Disconnect**, **Reconnect** and delete.
- **Libredesk inbox switcher**: every inbox is grouped under the domain it belongs to, with an icon for its channel, so Instagram, Messenger, WhatsApp and live chat inboxes show under their domain instead of apart. Kuraka sets the domain on new inboxes and on existing ones within 15 minutes of starting. Renaming an inbox in Libredesk does not move it.
- **Libredesk ticket numbers**: tickets are numbered from 1 instead of 100, and existing tickets are renumbered in the order they arrived when the helpdesk is updated. Conversation links use the ticket number (`/inboxes/all/conversation/12`), old links still open, and the conversation list shows `#12`. Email replies keep reaching their ticket, because they are matched by email headers and not by the number; old emails can still mention the old number.

### Changed

- **Libredesk admin**: the **Channels** menu (Inboxes, WhatsApp templates) and the **Set up** button for the first inbox are hidden, because Kuraka creates and manages the inboxes. The **Show all** switch in the user menu shows them again, with a note to change Kuraka's inboxes from Kuraka.
- **Libredesk conversation**: activity events are smaller, and two or more in a row on the same day are grouped. Groups larger than the General setting start collapsed behind **Show N activity events**.
- **Libredesk patches**: the tag colour, rule icon, activity setting, team inbox order, live chat **Waiting** status and automatic assignment patches change the database, so they are marked required. If a Libredesk update breaks one, checkout fails and nothing releases until it is fixed.
- **Libredesk config**: `autoassign_interval` in `config.toml` is no longer used. The time is set in **Admin → General** and in each team.
- **Libredesk Root URL**: helpdesks provisioned by Kuraka get their public address (`https://<helpdesk>`) as Root URL, so links Libredesk builds open the helpdesk instead of `http://localhost:9000`.
- **System → Updates**: the list refreshes on its own every 30 seconds, so versions found by the daily check show without reloading. **Check now** says whether updates were found.
- **System → Customization**: when an addon no longer recognizes the page, it shows **Original design** with a tip on how to fix it, instead of a long message and a list of page elements.
- **System**: the page has one card each for **Kuraka**, **Mail (Stalwart)** and **Helpdesk (Libredesk)**, with its versions, updates, patches and customization. **Patches** lists every patch Kuraka adds with what it adds, in the panel language, folded, and opens on its own when some could not be applied. **Check now** moved to the top of the page.

### Fixed

- **Libredesk conversation list**: a conversation leaves the list as soon as its status no longer fits it, for example when it is resolved. Before, it stayed until the page was reloaded.
- **Live chat code**: it uses the helpdesk's public address (`https://<helpdesk>`) instead of Libredesk's Root URL, which stayed `http://localhost:9000` and websites could not load. A helpdesk without a public HTTPS address shows a warning instead of the code.
- **Live chat websites**: a new chat allows the domain itself as well as its subdomains (`example.com` and `*.example.com`). Before, the chat did not show on `example.com`. Existing chats need `example.com` added in **Edit**.
- **Libredesk status icons**: inside buttons the icons follow the text size.
- **System → Updates**: right after Kuraka starts, the latest versions show at once. Before, they stayed empty until the first check a minute later, even after reloading.
- **Libredesk sidebar**: the sort button of **Team inboxes** no longer covers the arrow that opens and closes it. Section titles are a little smaller and stay on one line.
- **Libredesk automations**: **Hours since** conditions no longer match when that moment has not happened yet. Before, **Hours since resolved** less than 24 also matched conversations that were never resolved.

## [0.3.2] - 2026-11-16

### Fixed

- **Libredesk email thread**: incoming emails are shown without the white box, in light and dark mode, and a long email fades into the page above **Expand**. Email backgrounds and text colours are dropped so every email follows the theme; images and links stay, links underlined.

- **Libredesk updates**: the Libredesk image is tagged with the last commit that changed its patches, so **New patches** only appears when the patches change, not after every **Update Kuraka**. Helpdesks on a 0.3.1 or 0.3.2 image are offered the update once.

- **Libredesk inbox names**: changing a mailbox's display name in Kuraka also changes its Libredesk inbox name and the sender name of the emails it sends. Existing inboxes take the name the next time the display name is saved.

### Removed

- **Libredesk Account → Profile**: the page only changed the avatar, so agents expected to edit their name there. Admins edit agents in Admin → Agents.

## [0.3.1] - 2026-11-15

### Fixed

- **Libredesk email thread**: in dark mode a long incoming email now fades to white above **Expand** instead of a dark band over the email, and the white email box is only as wide as the email.

### Changed

- **System → Updates**: Libredesk and the Stalwart web interface show their own version (`v2.9.2`, `v2.0.6`) instead of the Kuraka build tag. When only Kuraka's patches changed, the status reads **New patches** and the update is still offered.
- **Libredesk image tags**: releases publish `ghcr.io/inkanode/libredesk:<upstream>` and `:sha-<commit>` instead of `<upstream>-kuraka.<version>`. New helpdesks and **Update now** use `sha-<commit>`, which never moves, so a rollback always returns to the same image. Existing helpdesks keep working and move to the new tag on their next update.
- **README**: overview and architecture images instead of the Mermaid chart, and sections on patches, updates and security.

## [0.3.0] - 2026-11-15

### Added

- **Patched upstream builds**: `patches/stalwart-webui` and `patches/libredesk` hold Kuraka's changes as patches on an upstream tag (`scripts/patches.sh checkout|export|rebase`). CI applies and builds them; the release attaches `stalwart-webui.zip` and publishes `ghcr.io/inkanode/libredesk:<upstream>-kuraka.<version>` and `:sha-<commit>`. A daily workflow opens a pull request for each new upstream release; patches that no longer apply are skipped with the conflict explained, and CI merges it when every check passes; the release still waits for a normal push to main. System → Updates lists what does not work while a patch is skipped, marked urgent or notice.

- **Libredesk patches**: built-in status icons with a gap before the name; email conversations as a flat thread instead of chat bubbles; an inbox switcher grouped by client; automation conditions on tags (contains, not contains, equals for exactly those tags, set, not set), on tags added or removed with a new "Tags changed" event, on contact name and phone, on channel and on conversation custom fields. Saving a rule with an unknown field, operator or event returns an input error.

### Changed

- **Stalwart 1.1**: Kuraka supports Stalwart `v1.1.x`, so System → Updates offers `v1.1.0` instead of waiting. The update starts it once with `STALWART_UPDATE_ROLE_PERMISSIONS=true`, which adds the new passkey permissions to the default roles.
- **System → Updates**: helpdesks are listed as Libredesk with their domain below, and the "Waiting for Kuraka" explanation is an info icon with a tooltip instead of a long line in the table.

## [0.2.0] - 2026-11-05

### Added

- **Client onboarding wizard** (`#/onboard`, superadmins): creates or picks the client, adds or imports the domain with its alias domains, sets up DNS, creates the tenant admin and the mailboxes, installs Libredesk, adds the admin as agent and connects the mailboxes, then shows every generated password once. A retry skips the steps that already worked.

- **Automatic DNS**: a new or imported domain picks the DNS provider whose account holds its zone. `POST /api/v1/domains/{id}/dns/zone` creates the Cloudflare zone and returns its name servers; the DNS tab offers it, and Integrations shows which token permissions each case needs.

- **Libredesk install without SSH**: `POST /api/v1/helpdesks/provision` with `install: true` asks the root updates timer to render the bundle with the running Kuraka image into `deploy/desks/<name>` and start it; `GET /api/v1/helpdesks/{id}/install` reports the progress, and Kuraka activates the helpdesk when it answers. No new settings; `git pull` brings the new `deploy/apply-updates.sh`.

## [0.1.1] - 2026-11-05

### Changed

- The panel uses the Stalwart web interface fonts: Inter for text, Plus Jakarta Sans for headings and JetBrains Mono for code (latin subsets, OFL 1.1, served from `web/static/assets/vendor/fonts`).

## [0.1.0] - 2026-11-04

First release.

### Added

- **Customization addons** for the official Stalwart web interface and Libredesk, injected by a custom Caddy image (`replace-response`) and served by Kuraka under `/_kuraka/addon/`; they replace the InkaNode/stalwart-webui fork. Updates of Stalwart, the web interface or Libredesk beyond the tested `MAJOR.MINOR` wait for a Kuraka release, and the System page warns when an addon no longer recognizes the page. Re-run `deploy/setup.sh` to build Caddy, switch the web interface and route existing helpdesks through the addons.

- **Kuraka updates** on the new **System** page (superadmins), which now also holds the Stalwart and Libredesk updates from Integrations: compares the running version and commit with the latest `InkaNode/kuraka` release, by version or by new commits, and after a confirmation the root timer backs up the data, checks out the commit, installs image `sha-<commit>` (or builds it), waits for health and rolls back on failure. While Kuraka is down, Caddy shows a maintenance page with the Kuraka branding and an optional maintenance message. New `KURAKA_MAINTENANCE_DIR`; re-run `deploy/setup.sh`.

- **Release workflow**: every CI-green push to `main` republishes release `v<version>` with the commits since the version bump, plus images `<version>`, `<major>.<minor>`, `latest` and `sha-<commit>`.

- **Security** page (superadmins): lists the addresses Stalwart blocked automatically and removes a block; internal addresses (usually the Caddy proxy, which causes webmail 502 errors while blocked) also get their /24 (IPv6 /64) trusted so they are not blocked again.

- **Branding** API (superadmins): name, logo, icon, colors and banner, global or per tenant, for Kuraka, Stalwart and Libredesk with a shared default; values cascade from tenant to global (migration 0007). Libredesk gets the name, logo and favicon on save and on activation; `GET /api/v1/branding/{kuraka|stalwart}` is public for the sign-in pages.

- **Updates** in Integrations (superadmins): daily GitHub release check plus **Check now** for the Stalwart mail server, the Stalwart web interface and each provisioned Libredesk. The web interface updates through Stalwart's `UpdateApps` action; Stalwart and Libredesk updates are applied by the new root `kuraka-updates.timer` (`deploy/apply-updates.sh`, rollback on failure; Libredesk database backup first), so Kuraka never needs the Docker socket. The Stalwart version now lives in `STALWART_VERSION` in `deploy/.env` (default `v1.0.2`); its first start after an update sets `STALWART_UPDATE_ROLE_PERMISSIONS=true` once. New `KURAKA_UPDATES_DIR` and `KURAKA_STALWART_VERSION`; re-run `deploy/setup.sh` to install the timer.

- **Create account** on ready helpdesks in Integrations: Libredesk Admin or Agent for the current Kuraka user (reusing the Kuraka password when Libredesk accepts it, and by default changing it in Libredesk whenever the Kuraka password changes) or for another person, with generated passwords shown once. The installer waits for Libredesk startup and removes the System password from `.env`; delete the downloaded ZIP after activation.

- Plug-and-play Libredesk v2.9.2 setup: tenant/host form, VPS installer with Caddy HTTPS, Cloudflare CNAME provisioning, automatic API-key activation and optional connection when creating mailboxes.

- Mail queue with tenant-scoped visibility, immediate retries and cancellation.
- Metrics dashboard with Prometheus sampling, seven-day retention and 24-hour sparklines.
- Threshold alerts with firing and resolved webhooks, including Stalwart reachability, retried up to 3 times on network errors, 429 and 5xx. The payload carries `text` and `content`, so Slack and Discord webhooks work directly.
- Alert emails to enabled superadmins from the mailbox in `KURAKA_ALERT_EMAIL_FROM`.
- Multi-tenant JSON API on top of Stalwart's JMAP management API: tenants, users, domains, alias domains, mailboxes, aliases, quotas. Tenant isolation enforced in one place (`internal/authz`).
- Embedded web panel in Spanish and English.
- Guided domain setup: one "Add domain" form that can create the tenant inline and imports domains that already exist in Stalwart (API error code `domain_in_stalwart`), then a "Getting started" checklist on the domain page.
- In-app documentation page (`#/docs`).
- Authentication with argon2id passwords, sessions, CSRF/Origin checks, login rate limiting and TOTP two-factor authentication.
- Audit log of every mutating action, including denied attempts.
- Cloudflare DNS: plan, apply and check the records Stalwart requires, conflict detection, alias-domain records and web redirects.
- Libredesk helpdesk: connect mailboxes with revocable app passwords, and per-tenant deployment bundles.
- IMAP migration tool: idempotent, cancellable background jobs with progress.
- CI with GitHub Actions: Go and web checks plus integration tests against a real Stalwart.
- Deployment bundle (`deploy/`) with Caddy, Stalwart and Kuraka, and an install guide.

[0.5.1]: https://github.com/InkaNode/kuraka/releases/tag/v0.5.1
[0.5.0]: https://github.com/InkaNode/kuraka/releases/tag/v0.5.0
[0.4.1]: https://github.com/InkaNode/kuraka/releases/tag/v0.4.1
[0.4.0]: https://github.com/InkaNode/kuraka/releases/tag/v0.4.0
[0.3.2]: https://github.com/InkaNode/kuraka/releases/tag/v0.3.2
[0.3.1]: https://github.com/InkaNode/kuraka/releases/tag/v0.3.1
[0.3.0]: https://github.com/InkaNode/kuraka/releases/tag/v0.3.0
[0.2.0]: https://github.com/InkaNode/kuraka/releases/tag/v0.2.0
[0.1.1]: https://github.com/InkaNode/kuraka/releases/tag/v0.1.1
[0.1.0]: https://github.com/InkaNode/kuraka/releases/tag/v0.1.0
