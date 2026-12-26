# Changelog

All notable changes are listed here, newest first. Format: [Keep a Changelog](https://keepachangelog.com/en/1.1.0/); versions follow [SemVer](https://semver.org) (see Versioning in the README). Breaking changes are marked **Breaking**.

## [Unreleased]

## [0.14.0] - 2026-12-26

**Upgrading:** no schema change.

### Changed
- Rules tree redesign. Each method is a three-position switch: green ✓ allow (right), orange ? ask (middle), red ✕ deny (left); solid when set on the row, hollow and dashed when it comes from a folder above, a quiet dot where the API spec has no such method.
- Folder rows sum up every path under them and show **mixed** (the ✓ ? ✕ that occur below) when those differ, so a collapsed `/ (everything)` no longer looks denied while paths under it are allowed. The folder's own `/**` rule moves to an **anything else under /x** row when expanded.
- A click still cycles inherit → allow → ask → deny; Shift-click steps back, and the tooltip names the next click. On a folder it cycles allow all → ask all → deny all → reset (replacing the rules below for that method), then back to how it was if it was mixed.
- **In use** (default) and **Full API** views: In use shows only paths with a rule, a note or a blocked call, and counts the rest; Full API shows the whole spec with counts. A folder with one child shares its row (`/Users/{userId}/Items`).
- **Undo** (also Ctrl+Z) and **Discard** in the unsaved bar, until **Save rules**.
- **Check a path** moved into the filter box: type a concrete path to see what each method gets and which rule decides it.
- Legend cut to five items. The "an agent suggested it" ring is gone (the Review step covers it); "an agent tried it" is now a grey **⊘ blocked ×N** note on the row.
- Tour: step 2 no longer says "No key needed", and the last step offers only **Connect an agent**.
- Access tile **Other app** is now **Other OAuth app**.

## [0.13.0] - 2026-12-24

**Upgrading:** no schema change.

### Changed
- **Access** is app-first: one **+ Connect** opens tiles for **Claude**, **ChatGPT**, **Other app** (OAuth sign-in) and **Use an agent key**, plus chips for coding tools (Claude Code, Codex, Cursor, VS Code). A sign-in panel shows the MCP URL, up to three steps (Claude: **Open Claude connectors**) and waits for the app to sign in. With nothing connected the choices show right away; afterwards the list comes first. The key flow shows setup for the chosen client only. **New key**, the **Connect an app** disclosure and per-row **Connect a client** are gone. `#/access/connect` opens the choices (`#/access/new` still works).
- claude.ai and ChatGPT steps in the quickstart follow their current menus (**+ Add**, **Add custom connector**; **Plugins**, **+**, **Add custom MCP server**; choose OAuth).

## [0.12.0] - 2026-12-24

**Upgrading:** no schema change. Agents get new tool text: reconnect the connector (claude.ai) or restart the client, then start a new session.

### Added
- Review step for an agent's paths (`#/service/<id>/review`): only the paths it asked for, grouped Reads and Changes, one **Allow / Ask / Deny** choice each (preset: reads Allow, changes Ask, DELETE tagged "deletes data"), a live summary, and one button: **Approve as suggested**, or **Save rules** once you change something. A proposed service goes there right after **Save and check** (step 2 of 2).
- `POST /api/services/{id}/suggested/approve` takes an optional `effect` (`allow` or `ask`) per item; it wins over the batch `effect`. One call, one passkey prompt.
- First-run tour in the admin UI: five quick highlights of the nav (Services, Access, Approvals, Audit log) that end at connecting an agent. It shows once to every user, new and existing, never on a review or approval link; **Tour** in the nav (**More, Show tour** on a phone) replays it. Seen state lives in the browser, no schema change.

### Changed
- New **Account** page (click your name at the top; on a phone **More → Account**) holds notifications and passkeys. **Approvals** now shows only approvals, with a **Turn on notifications** link while they are off in this browser. **Allow** on an approval card and notification is now **Allow once**.
- First run: an empty **Services** page offers two paths, **Connect an agent** (recommended: the agent proposes services, you paste the key and approve) and **Add a service yourself**. Once a key or app exists, it shows a short prompt to paste into your agent instead.
- **Access**: **New key** opens the create form. After a key is made, the reveal panel ends with that same next-step prompt. **Edit** saves name, services, read only and expiry with one **Save**, and **Revoke** (**Disconnect** for an app) moved inside **Edit**.
- The service page shows a one-line banner "N new paths waiting for you · Review" instead of the Suggested endpoints table.
- Proposed services offer **Review** and **Deny** only. The add form no longer has **Approve as suggested**.
- **Breaking** (agents): Deny drops a path or a proposal and remembers nothing, so the agent may suggest it again; there is no 7-day block. `search` no longer lists `declined_by_user`; `suggest_service` with `wait` reports `denied` when the user turns a proposal down. `review_url` from `suggest_paths` opens the review step.
- **Breaking** (admin API): `suggested/dismiss`, `service-suggestions/{id}/decline`, `/restore`, `service-suggestions/declined` and `declined/allow` are gone. Declines saved by older releases are ignored.

## [0.11.0] - 2026-12-23

**Upgrading:** back up `/data` first. This release moves the database to schema 15; 0.10.x can't open it.

### Added
- `SPAREKEY_SIGNUP` says who may join: `groups` (default, as before), `invite` (an admin sends a single-use link that works for 7 days, made on **Users**) or `open` (anyone the provider signs in gets their own space; there `/oauth/authorize` never redirects an error). `SPAREKEY_ADMIN_EMAIL` takes a list.
- **Sign out** on **Users**: an admin ends someone's admin UI sign-ins and connected apps, e.g. after taking them out of the provider's group. Their agent keys keep working; **Disable** stops those too.

### Changed
- Approval cards: **Allow like this** and **Always allow** are now one split button. Its menu picks 10 min, 1 h or Always (picking approves nothing), a grey **Covers:** line says exactly what the choice covers, and **Deny** sits on the right.
- Disabling a user also deletes their app tokens straight away (sign-ins already ended).
- Giving a key, connected app or credential more time (a later date or no expiry) asks for your passkey, as creating a key does. So does enabling a user.

### Fixed
- `/oauth/authorize` no longer sends an app that nobody has connected yet back to its return address with an error; it shows an error page. Anyone can register a client, so this was an open redirect.
- The token endpoint's limit of 30 a minute now counts only failed requests, per client and address. Before, anyone could use up a public client id's quota (claude.ai's is the same for everyone) and block other people's sign-ins and refreshes.

## [0.10.0] - 2026-12-21

**Upgrading:** back up `/data` first. This release moves the database to schema 14; 0.9.x can't open it.

### Added
- **Allow like this** on an approval card: allows this call and this agent's other calls with the same method under the same ask rule, for 10 minutes or 1 hour, up to 50 calls. It also answers that agent's matching calls already waiting (**+N waiting**). The timer never extends; changing the rules, denying one of that agent's calls, **End now** or a restart ends it early. Active ones are listed on Approvals.
- The new service screen says that sparekey sends the token to the address you approve and can't vet the API, with **Don't show again** (saved per user).
- `http_get` takes `where`: keep the list rows that match before shaping the answer, e.g. `data.*.status=fault AND data.*.size>10`. Operators `=`, `!=` (both case-insensitive), `contains`, `>` and `<` (numbers, or text such as ISO dates). Works on a `handle` too, so a big answer can be filtered without calling the API again. The reply says how many rows matched (`matched: 18 of 300 rows`) and, when none did, which values the field has.

### Changed
- A service's scheme, host and port are fixed once it is created; only the path can change. Another address needs a new service, so a typo or a stolen session can't point a stored token at another server. Existing services keep working as they are.
- `pick` is now `select`. `pick` still works and is marked deprecated; it will be removed in a later release.
- `tidy` is on by default; send `tidy: false` for values exactly as the API sent them.
- Shorter `http_get` description. The full `select`/`where` syntax comes in the reply only when a path fails. Agents see the new tools after the connector is reconnected and a new session starts.
- Admin UI sign-ins are kept in the database (only a hash of each cookie), so a restart or upgrade no longer signs everyone out. Sign-ins made before this release end once, at the upgrade.
- A sign-in now ends after 14 days without use, not 30 days after signing in. Using the UI renews it (written at most once an hour). **Breaking:** `SPAREKEY_SESSION_DAYS` now sets the idle days (it was the total lifetime).

### Fixed
- **Always allow** on a card whose rules changed after the call was held now refuses, instead of writing an allow that could undo the new rule (a deny added meanwhile, say). An answer pressed at the same moment can no longer land halfway through.
- One agent can have at most 20 calls waiting, so a looping agent can't fill all 50 places and block your other agents.

## [0.9.0] - 2026-12-18

**Upgrading:** back up `/data` first. This release moves the database to schema 13; 0.8.x can't open it.

### Added
- Path notes for APIs without a spec. An agent sends a short `note` on a path it can already call with `suggest_paths` (params, content type, example body). It is saved at once with no review, since it changes no access, and replaces the old note. Search shows it, marked as the agent's. After 3 calls in a row fail with 400, 415 or 422, it shows as maybe out of date; a working call or a new note clears that. In Rules, hover **note** to read it and click to edit or clear. An approved suggestion's note becomes the path note.

### Changed
- One `upload_url` link takes a batch: up to 50 files in 15 minutes, each sent on its own or several in one multipart request (`curl -F f=@a.stl -F f=@b.stl <url>`). Before, every file needed a new link.
- An empty reply to a write (200, 201, 202 or 204) is plain success: no more `empty_body` problem. Only a GET that should carry data is still flagged.
- MCP clients now see the real server version (the release, or branch and commit), not a fixed `0.2.0-dev`, so a client that caches tool lists can tell when tools changed.
- The hint to add `summary` to a held write comes once per agent, and only asks for it where the agent's tool list has the field.

## [0.8.1] - 2026-12-18

### Added
- `http_write` takes an optional `summary`: what the call does in plain words, naming the thing (Delete the 3D model "Rabbit"). If the call needs approval, it leads the card and the notification, labelled as the agent's words. It is not part of the approval, so it can't change what you allow. Without one, sparekey's pending message asks the agent to add it next time.

### Changed
- Approval cards and notifications lead with what the call does, not `DELETE /models/jsu37djso`: the agent's summary, else sparekey's reading from the API docs or the path ("Delete a model"). The exact method, path and query stay on screen; long bodies fold; **Why am I asked?** shows the rule. On a phone the buttons are full-size. After Allow or Deny on a notification, the follow-up names the call.

## [0.8.0] - 2026-12-18

**Upgrading:** back up `/data` first. This release moves the database to schema 12 (a service can be switched off; passkeys), and 0.7.0 can't open it, so a rollback means restoring that backup.

### Added
- **GitHub App** auth type: paste the app ID, installation ID and private key; sparekey signs a JWT, swaps it for an hour-long installation token at the base URL, keeps it in memory and renews it. Works with GitHub Enterprise.
- **Approve as suggested** on a service an agent proposed with endpoints: saves it and allows those endpoints in one go, reads allowed and changes on ask. **Save and check** still lets you review them first.
- Enter in the **Check with GET** box runs the connection check.
- Rules can check query parameters: `/webapi/entry.cgi?api=SYNO.FileStation.List&method=*` matches only that API, so Synology DSM and similar APIs can be allowed per operation. **Always allow** keeps the conditions. A body or form field that repeats a checked name is refused.
- **Switch off** on a service page: agents see the service as off and every call is refused, while its rules, credential and access stay. **Switch on** brings it back. New admin API `PUT /api/services/{id}/off`. Database schema 11.
- The test notification has a button, so you can check whether this browser shows them. Notify me says when a browser shows none.
- **Confirm with a passkey** (Approvals page): once added, approving calls and giving agents more access (rules, keys, access, switching a service on) need your passkey, bound to that one request. Notifications then offer Review and Deny. `sparekey-mcp reset-passkeys <user>` removes a user's passkeys. Database schema 12.

### Changed
- Docs: shorter README (examples moved to the docs site), current versions everywhere, query rules and passkeys covered, **Browser agents** section in Security.

### Fixed
- Tapping a notification on Android could leave you on an old sparekey tab instead of the request: an old tab the notification worker can't steer now gets a fresh window.
- The notification worker updates whenever sparekey opens, not only when the notification settings are opened.
- **Who can use it** on a service proposed by a connected app (claude.ai, ChatGPT) now ticks that app. It only ticked agent keys.
- The admin UI fits a phone: on narrow screens the menu shows Services, Approvals, Access and Usage, with Audit log, Users and Log out under **More**; the page no longer scrolls sideways; suggested endpoints, rules, access and recent approvals show as stacked cards; the Approvals count stays beside its label and is hidden at 0.

## [0.7.0] - 2026-12-17

No database change: 0.6.0 and 0.7.0 open the same data, so rolling back needs no restore.

### Added
- **Add a service** has **Who can use it**: every agent key and connected app, with the proposing agent's key ticked, the others unticked, and ones that already see every service shown greyed. It says which ones won't see the new service. New admin API `POST /api/services/{id}/access`.
- The "needs approval" notification has **Deny** beside **Allow**. When the notification can't show the whole call, it offers **Review** and **Deny** instead.
- The rules tree shows which spec endpoints a wildcard rule covers (**covers N**, hover or focus for the list).
- A call denied by default names the closest allowed endpoint when it nearly matches, e.g. a `{filename}` placeholder that matches one path segment while the path has several, with how the user can widen it.
- Paging hints for Cloudflare's `result_info` and Hydra/JSON-LD `view` (Manyfold and other API Platform apps).
- A successful answer that is a web page (HTML) carries a warning: the API may need an `Accept` header.
- `SPAREKEY_SESSION_DAYS`: how long a browser stays signed in to the admin UI.
- README and docs: a fresh **Why sparekey**, with files both ways and browser approvals.

### Changed
- Admin sign-in lasts 30 days (was 12 hours). Sessions are still kept in memory, so a restart signs everyone out.
- A server error, timeout or dropped connection on POST or PATCH is no longer `retryable`: the change may have been applied, so the agent is told to read the object back first. 429 stays retryable.
- `search` with a method filter counts everything the service allows, says so when only other methods are allowed, and `method=*` means any method.
- Agent-facing examples are generic (no app-specific Accept type or file name).

### Fixed
- `search` with a method filter said "Nothing is allowed on this service yet" when other methods were allowed.
- A spec with no operations (often a docs page, which parses as YAML) imported "0 operations" as if it worked. It is now an error.
- A proposed service's `spec_url` that failed to import showed a toast that vanished as the page changed. The service page now shows the error with **Try again**.
- A stray compiled Python file in `testenv/ui` is gone, and Python caches are ignored.

## [0.6.0] - 2026-12-17

### Added
- Guide for AI agents setting sparekey up for someone (**For AI agents** in the docs, linked from the README top and `llms.txt`): the user signs in, adds sparekey to their agent and pastes a key; the agent does the rest.
- `key_help` and `key_url` on `suggest_service`: where the user gets the key, shown next to the key box on the proposal (marked as the agent's words).
- `approval_url` on a call waiting for approval, linking straight to that request (needs `SPAREKEY_PUBLIC_URL`). **Approve** is now **Allow**.
- `/setup` and `/setup.json` are also served on the admin address, so an agent given the sparekey address can find its MCP URL.
- **Allow again** on a service page for paths you declined in the last 7 days, and **Review again** on the Services page for a declined proposal. Agents' messages point the user there.
- The agent guide has a short checklist for whoever runs the server: `SPAREKEY_PUBLIC_URL`, app sign-in and `SPAREKEY_TRUSTED_PROXIES`.
- The MCP address opened in a browser goes to the setup page. The admin page tells an agent where the guide is.
- **Ask** next to **Allow** and **Decline** on each suggested endpoint, and **Ask selected**. Ask is highlighted for POST, PUT, PATCH and DELETE, Allow for GET.
- The "needs approval" browser notification has **Allow** and **Open** buttons (Chrome, Edge, Firefox 152+; Safari shows a plain notification) and stays on screen until answered. **Allow** shows only when the notification shows the whole call. Signed out, it opens sparekey.
- **Always allow** on a waiting call: approves it and adds an allow rule for that method and path. Not offered when an agent key's own rule asks for it.
- A request body cut at 600 characters on **Approvals** is marked **truncated**, with **Show all**.
- **Ignore** on suggested endpoints (each row, **Ignore selected**, **Ignore all**) and on proposed services: takes it off the list with no rule and no 7-day block, so the agent can suggest it again any time.

### Changed
- Changes (POST, PUT, PATCH, DELETE) from **Suggested endpoints** default to **ask**, so each call needs your OK. The admin API takes `effect: "ask" | "allow"` for every item, or `writes` for changes only (default ask).
- `SPAREKEY_OAUTH=off` lets you set `SPAREKEY_MCP_PUBLIC_URL` without single sign-on, so the setup page and agent guide can show the MCP URL with agent keys.
- `suggest_service` refuses a `localhost` base URL (sparekey's own machine, always blocked) and says to use the app's network address. `blocked_address` errors say which case it is and who can fix it.
- Proposing an existing service name with another base URL says the proposal can't change it, instead of "use it as usual".
- Server instructions and tool messages tell the agent never to ask the user to add services or rules by hand, and to send the `review_url`. Without `SPAREKEY_PUBLIC_URL` they say where to look instead.

### Fixed
- A declined suggestion was refused for about 10 minutes instead of 7 days.
- A proposed service's `spec_url` was never imported. It is now imported when you save the proposal.
- The notification for a new proposed service opens that proposal, not the Services list.

## [0.5.1] - 2026-12-17

**Upgrading:** back up `/data` first. This release moves the database to schema 10 (rules and suggestions gain a purpose), and 0.5.0 can't open it, so a rollback means restoring that backup.

### Added
- `purpose` on `suggest_paths` and `suggest_service` (the service and each path): what the agent needs it for, in plain words. Shown first when you review, marked as the agent's words. An allowed path keeps it on its rule: hover **ⓘ** in the rules tree to read it, **✎** to write or change it (then it's yours).

## [0.5.0] - 2026-12-17

**Upgrading:** back up `/data` first. This release moves the database to schema 9, and older releases can't open it, so a rollback means restoring that backup. Behind a reverse proxy, set `SPAREKEY_TRUSTED_PROXIES` (see Security).

### Security
- A generated admin password is written to `admin_password` in the data directory (mode 0600) instead of the log, where Loki and the like could pick it up.
- `SPAREKEY_TRUSTED_PROXIES`: `X-Forwarded-For` is read only from these addresses. Login and OAuth registration limits count the real client, so one client's bad passwords no longer lock everyone behind the proxy out.
- Plain HTTP warning at startup for each listener that isn't on localhost, saying what crosses unencrypted and how to fix it. New **Network trust** section in the docs.
- Optional HTTPS on both listeners (`SPAREKEY_TLS_CERT_FILE`, `SPAREKEY_TLS_KEY_FILE`), reloaded when the files change.
- The audit log masks the service's own credential query parameter by name, and runs the service's redactor over the logged query.
- Secrets under 6 characters are redacted next to their label (`Bearer ab12`, `api_key=ab12`, `"X-Api-Key": "ab12"`), and the admin UI warns when you save one.
- Agent notes on proposals are labelled as unverified in the UI.

### Added
- **Ask** rules: a third effect beside allow and deny. A matching call waits for the user under **Approvals** (method, path, agent, query, body preview with secrets masked); one approval lets that exact call through once. New agent tool `check_approval`; the held call answers `approval_pending` with an id. Unanswered calls expire after 15 minutes. Approve and reject are in the audit log.
- Browser notifications (Web Push, RFC 8291/8292, no third-party service) for calls waiting for approval, and optionally for new suggestions: **Approvals → Notify me in this browser**. Works with the tab closed. `SPAREKEY_PUSH=off` turns it off; `SPAREKEY_PUSH_SUBJECT` sets the contact sent to push services.
- Optional expiry on a service's credential, on agent keys (also at creation) and on connected apps. A chip warns 7 days ahead; after it, use is refused with a clear error and logged. Expiring a credential in sparekey does not revoke it upstream.
- Rename agent keys and connected apps (**Access → Edit**). The audit log shows each key's and app's current name, also on older rows. Each OAuth sign-in stays its own entry, so several Claudes can be told apart.
- Icons for known apps on Access (Claude, Cursor, Gemini, Perplexity, Windsurf, Cline; CC0 from Simple Icons), a letter otherwise.
- Documentation site in `site/` (Astro Starlight): quick start, how it works, security, client set-up, and service recipes that say which versions they were tested with. Search, `llms.txt`, `llms-full.txt` and a Markdown copy of every page. A workflow builds it on every change and deploys to GitHub Pages once Pages is turned on.

### Changed
- **Breaking:** database schema 9. Older releases refuse to open it; back up `/data` before upgrading.
- Rules tree toggles cycle inherit → allow → ask → deny. A tie between rules goes to the stricter effect.

## [0.4.1] - 2026-12-16

### Added
- `SPAREKEY_OIDC_PROVIDER_NAME` and `SPAREKEY_OIDC_PROVIDER_ICON`: the sign-in button names your identity provider and shows its logo (**Sign in with Authentik**). 18 logos are built in (GitHub, Google, Microsoft, Apple, Okta, Auth0, Authentik, Keycloak, Authelia, GitLab and others); both are guessed from the issuer when unset.

### Changed
- New sign-in page: centered card with the sparekey mark, a full-width provider button, labelled fields, a clear message on a wrong password, and a phone layout.

## [0.4.0] - 2026-12-16

### Removed
- **Breaking:** the deprecated `http_request` tool. Use `http_get` and `http_write`.

### Added
- Default headers per service: fixed `Name: value` headers sent on every call unless the agent sends its own, e.g. a vendor `Accept` type (Manyfold). No credentials: the auth header, `Authorization`, `Cookie`, hop-by-hop and the session header are refused.
- `suggest_service` takes every non-secret setting: `auth_name`, `auth_prefix`, `token_url`, `token_scope`, `token_auth`, `login`, `default_headers` and `spec_url`, checked like the admin form. The review form arrives filled in and asks only for the secret. A token URL on another host than the base URL must be confirmed with a tick, since the client secret goes there.
- **Access** page: agent keys and connected apps in one list with one access editor. Apps can now change their services and read-only mode after sign-in (`PUT /api/grants/{id}/access`); before, the only way was to disconnect and sign in again. Each service shows who can use it.
- App sign-in panel for admins (on Access): the OAuth issuer and client-metadata state, **Pause new sign-ins** and **Disconnect all apps**. Both only make things stricter; turning OAuth on stays in the server settings.
- `SPAREKEY_OAUTH=off` turns OAuth for MCP clients off even with `SPAREKEY_MCP_PUBLIC_URL` set.
- Outlines of large JSON name an object's keys (`{id, name, amount}`, then `...N more keys`) instead of only counting them.

### Changed
- Add a service: the auth type and its credential fields (token, username and password, client ID and secret) are on the form; one **Save and check** stores everything and checks the connection. Network, limits, headers and session details are under **Advanced**, with session defaults filled in. Basic auth credentials typed on the add form were dropped before; now they are kept.
- Service page: one credential form with **Save and check**; saving no longer reloads the page, and re-rendering keeps the scroll position and open sections. Settings, access and API spec are plain sections below the rules.
- Rules toolbar: navigation (filter, expand, collapse), **Presets** (each asks before replacing rules) and a save area that sticks to the bottom while there are unsaved changes.
- Audit rows stay on one line; click a row for the full text.
- Calmer type scale, lighter buttons, shorter help text.
- Database schema 8 (default headers; settings on proposed services). Back up `/data` before upgrading; to roll back, restore it.

### Security
- Signed URLs in API answers no longer reach agents whole. Values of credential-like query parameters (`sig`, `signature`, `token`, `access_token`, `key`, `X-Amz-Signature`, `X-Amz-Credential`, `X-Goog-Signature` and similar) are replaced with `[REDACTED]` in response headers and text bodies. A signed URL such as Manyfold's `updateContentUrl` (`?sig=`, an hour of write access) would otherwise let an agent act outside the rules and the audit log. Paths, ids and paging parameters (`page_token`, `cursor`) are kept.
- `SPAREKEY_MCP_PUBLIC_URL` must be https, except on localhost: sparekey refuses to start with plain http on another host, since sign-in codes and tokens would cross the network in clear. Set `SPAREKEY_OAUTH=off` to keep such an address for agent keys only.

## [0.3.1] - 2026-12-16

### Changed
- `list_services` now shows, under each service, the paths this caller may use right now, grouped by method (up to 5 per method, then `+N more` pointing to the search tool, and `none` for a method with nothing allowed). The list reflects the caller's key rules and OAuth grant, so it is specific to who is asking, unlike the cached, shared tool descriptions.

## [0.3.0] - 2026-12-16

### Security

- File-URL fetches (`body_file`/`form_files` with an https URL) no longer reveal why a fetch failed. The agent picks the URL, so the old messages (the exact HTTP status, connection refused, DNS failure) were an SSRF scanner and status oracle, worse under `SPAREKEY_FILE_URLS=private` where fetches reach the LAN. Every non-200 and every network failure now gives one message; only the address guard, which fires on the URL before any connection, is still named.

### Added
- OAuth sign-in for claude.ai and ChatGPT: clients that identify with a client metadata document (an https `client_id`) sign in without registering first. sparekey fetches the document over the public internet only, with no redirects, 32 KB at most, and caches it for an hour. `SPAREKEY_OAUTH_CLIENT_METADATA=off` turns this off.
- `offline_access` scope, and a checked `resource` parameter: a token asked for another resource is refused.
- The consent page lets you pick which services an app may use (and whether services you add later count) and whether it may only read. It names the app, where its details come from and where it sends you back, and warns about an address sparekey doesn't know. **Connected apps** shows what each app may use.
- Read-only agent keys (**Agent keys** > the key's service list). A read-only key or app gets no write tools and only GET and HEAD calls go through.
- Tools `http_get` (marked read-only) and `http_write` (marked as changing data), so clients such as ChatGPT ask before writes only. Every tool has a title.
- Clearer 401s: `WWW-Authenticate` carries `error="invalid_token"` and a reason (unknown key, revoked key, disabled user, expired token). A `GET` on `/mcp` answers 405 with a hint for clients set to the old SSE transport. The 401 body also names the client setup guide (`setup_guide`).
- A quick start for every common client (`docs/quickstart.md`), generated from `internal/clients/clients.json`. The same file feeds **Connect a client** in the UI (after a key is created, and on each key) and `/setup` and `/setup.json` on the MCP listener, which agents can read to set themselves up (no secrets; `SPAREKEY_SETUP_PAGE=off` turns them off).
- A startup warning when the admin and MCP public addresses share a host and path.

### Changed
- Database schema 7 adds read-only keys and the limits an OAuth sign-in was approved with. Back up `/data` before upgrading; to roll back, restore it.
- The README diagram shows the two ways in: OAuth for cloud apps, agent keys for local agents.

### Deprecated
- `http_request`: use `http_get` or `http_write`. It still works and goes away in the next release.

## [0.2.0] - 2026-12-16

### Added
- Files and images. Image answers come back as MCP image content; other binary answers are kept by sparekey and the agent gets a file id with name, type, size and SHA-256. `http_request` sends files with `body_file` (a file id or an https URL sparekey downloads) or as `multipart/form-data` with `form` and `form_files`. New tool `upload_url` gives agents with a shell a one-time link to upload a local file. New settings `SPAREKEY_MAX_FILE_MB`, `SPAREKEY_FILE_STORE_MB`, `SPAREKEY_MAX_IMAGE_KB`, `SPAREKEY_FILE_URLS` and `SPAREKEY_UPLOAD_URL`.
- `testenv/files-e2e.mjs`: downloads, images, uploads and file URLs end to end.
- tus resumable uploads: the `Tus-Resumable` and `Upload-*` request headers pass, and the tus response headers (`Upload-Offset`, `Upload-Expires` and others) come back.
- `http_request` lists request headers it did not send (`dropped_headers`), so a refused header no longer looks like an API bug.
- `search` shows a vendor JSON type the API answers with (`accept(...)`), the request body type when it is not plain JSON (`content_type(...)`), required header parameters, and `body(file)` for raw file bodies.
- Users and single sign-on through any OpenID Connect provider (code flow with PKCE). Access by groups or email domains, admins by group or email; roles follow the provider at each sign-in. Each user has their own services, credentials, rules, keys, suggestions and audit log. Admins can disable or delete accounts.
- OAuth for MCP clients (`SPAREKEY_MCP_PUBLIC_URL`): dynamic client registration, PKCE S256, consent page, access tokens (24 h) and rotating refresh tokens (30 days), both configurable. **Connected apps** page to see and disconnect them. `kh_` agent keys keep working.
- Per-key limits: a key can be limited to some services, and given its own rules on a service that only narrow the service rules. Suggestions record the proposing key and can be allowed for that key only.
- `testenv/compose.sso.yaml` with a local Dex, `oauth-e2e.mjs` (a real MCP client signing in with OAuth) and a browser test for sign-in, users, per-key limits and consent.
- Images for `feat/*` branches, tagged with the branch name.
- Docker Compose file (`deploy/compose/compose.yaml`) as an install option: non-root, read-only root, no capabilities, ports on localhost.
- Tab icon for the admin UI.
- File security settings. Per service: **agents may send files from URLs** (off by default) and a list of allowed file types. New env settings `SPAREKEY_MAX_TRANSFERS` (4) and `SPAREKEY_UPLOAD_ALLOW_HTTP` (off).
- Every upload through an upload link is in the audit log (service `(upload)`: key, size, type, result), refused ones too.
- OAuth2 client credentials as a service auth type (`oauth2`): you enter the client ID and secret (stored encrypted like a token), the token URL, an optional scope, and whether the client sends its ID and secret as basic auth or in the form body. sparekey gets the access token, keeps it in memory only, renews it before it expires and once after a 401, and redacts it like any other secret. A token endpoint failure reaches the agent as kind `token` with a hint; Check connection shows it too.
- Session login as a service auth type (`session`) for APIs with only a username and password: a login request template, where the session comes back (JSON field, cookie or answer header) and how to send it (header template, cookie or query parameter). sparekey logs in on demand, one login at a time, and again on a 401 (or listed codes) or after a set time. Username and password are stored encrypted; the session stays in memory and is redacted. Agents can never call the login path, whatever the rules say, and `suggest_paths` skips it. A login failure reaches the agent as kind `login`.
- New tool `suggest_service`: an agent proposes a service you have not set up (name, base URL, auth type, docs link, note, endpoints). It waits at the top of the Services page; Review opens the new-service form filled in, and on Add service the endpoints go to the review list and, if you tick it, the proposing key may use the service. Declined names are refused for 7 days; at most 20 proposals wait at once. Calling it again with just the name (and `wait`) checks on the proposal.
- `suggest_paths` and `suggest_service` answer with a `review_url` to the review page when `SPAREKEY_PUBLIC_URL` is set. Opening it changes nothing; approving needs a signed-in button press. After sign-in, the UI returns to the page the link opened.

### Changed
- Files are refused when their first bytes contradict their type (an executable or HTML page as an image, a PDF that is really a zip): at upload, after a URL download and before sending.
- Held files and files in transit share the `SPAREKEY_FILE_STORE_MB` budget, with at most `SPAREKEY_MAX_TRANSFERS` large transfers at once; past that the agent gets a retryable `busy` error instead of memory running out.
- File URLs are fetched only for a service that allows them and a call its rules allow. `SPAREKEY_FILE_URLS` is now the ceiling for that switch.
- `upload_url` stays off when `SPAREKEY_UPLOAD_URL` is plain http, unless it is localhost or `SPAREKEY_UPLOAD_ALLOW_HTTP=true`. Upload answers send `Referrer-Policy: no-referrer` as well as `Cache-Control: no-store`.
- Database schema 6 adds the per-service session login and the table of proposed services. Back up `/data` before upgrading; to roll back, restore it.
- `list_services`: when the key has proposals waiting, the answer is an object with `services` and `proposed_waiting_for_user`; with no services at all, it points to `suggest_service`.
- Database schema 5 adds the per-service token URL, scope and client auth for `oauth2`.
- Moving an `oauth2` service's token URL to another origin clears its client ID and secret, as a base URL change does for a token.
- Database schema 4 adds the two per-service file settings. Back up `/data` before upgrading; to roll back, restore it.
- `http_request`: an HTML error page (over 500 chars) is not shown; its title is in `error.message` and the page stays readable through the handle. A 201 with a `Location` and an empty body is no longer flagged as `empty_body`.
- `http_request`: binary answers no longer come back as base64 text (`body_encoding: base64`); they are a file id, or an image. An `application/octet-stream` answer that is plain text is shown as text.
- **Breaking:** database schema 3 (users, OAuth, per-key limits). 0.1 data is kept and goes to the admin. Back up `/data` before upgrading and roll back by restoring it: 0.1.0 doesn't check the schema version and would read per-key rules as service rules.
- The sign-in page offers single sign-on and/or the local password, whichever is turned on.
- `http_request`: `*` in `pick` maps over a list and flattens, so nested lists give one row per element (`items.*.lines.*.{sku,qty}`); the description shows that an index after a mapped list applies inside each element.
- `http_request`: optional `tidy` turns decimal strings into numbers without trailing zeros and midnight datetimes into dates.
- `http_request`: a result that fits shows its size (`size: N of M chars`).
- `search`: `wait` is capped at 25 s (many MCP clients time out at 30 s). With nothing allowed but suggestions pending, the hint says how many wait for review; a service without an API spec gets a hint to import one.
- A denied call on a path that already waits for review says so, instead of asking the agent to propose it again.
- Check connection: sparekey tries your path, then a few common ones that need a token, with `/api` and `/v1` added or removed, then a couple of health paths. At most 8 requests, one a second, on the service's own origin, stopping at the first clear answer: Connected, Token refused, Server reached but no API found, or Can't connect. When the API answers below another base URL, one click fixes it. Once connected, it looks for an OpenAPI description at two common places and offers to import it. The paths tried are under a details toggle.

## [0.1.0] - 2026-12-15

First release, licensed under AGPL-3.0-only. Single admin user, bearer agent keys.

### Added
- MCP server (Streamable HTTP, stateless) with four tools: `list_services`, `search`, `http_request`, `suggest_paths`.
- Token injection server-side; tokens encrypted at rest (AES-256-GCM, master key outside the database) and, in a secure context, encrypted in the browser before sending.
- Allow/deny rules per method and path, default deny; agent suggestions that you approve or decline in the UI.
- Compact output for agents, per-call budget, handles for paging through big responses, structured errors with `kind`, `hint` and `retryable`.
- Redaction of token echoes in responses; SSRF guards for link-local, metadata and loopback addresses.
- Admin UI: services with connection test, rules tree, suggestions, agent keys, audit log and usage page.
- Docker image (amd64, arm64) and an example Kubernetes manifest.
- Numbered, forward-only database migrations; a release refuses a database written by a newer one.

[Unreleased]: https://github.com/MenshikovDmitry/sparekey-mcp/compare/v0.10.0...HEAD
[0.10.0]: https://github.com/MenshikovDmitry/sparekey-mcp/compare/v0.9.0...v0.10.0
[0.9.0]: https://github.com/MenshikovDmitry/sparekey-mcp/compare/v0.8.1...v0.9.0
[0.8.1]: https://github.com/MenshikovDmitry/sparekey-mcp/compare/v0.8.0...v0.8.1
[0.8.0]: https://github.com/MenshikovDmitry/sparekey-mcp/compare/v0.7.0...v0.8.0
[0.7.0]: https://github.com/MenshikovDmitry/sparekey-mcp/compare/v0.6.0...v0.7.0
[0.6.0]: https://github.com/MenshikovDmitry/sparekey-mcp/compare/v0.5.1...v0.6.0
[0.5.1]: https://github.com/MenshikovDmitry/sparekey-mcp/compare/v0.5.0...v0.5.1
[0.5.0]: https://github.com/MenshikovDmitry/sparekey-mcp/compare/v0.4.1...v0.5.0
[0.4.1]: https://github.com/MenshikovDmitry/sparekey-mcp/compare/v0.4.0...v0.4.1
[0.4.0]: https://github.com/MenshikovDmitry/sparekey-mcp/compare/v0.3.1...v0.4.0
[0.3.1]: https://github.com/MenshikovDmitry/sparekey-mcp/compare/v0.3.0...v0.3.1
[0.3.0]: https://github.com/MenshikovDmitry/sparekey-mcp/compare/v0.2.0...v0.3.0
[0.2.0]: https://github.com/MenshikovDmitry/sparekey-mcp/compare/v0.1.0...v0.2.0
[0.1.0]: https://github.com/MenshikovDmitry/sparekey-mcp/releases/tag/v0.1.0
