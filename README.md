<p align="center">
  <img src="docs/logo.svg" width="88" alt="sparekey logo">
</p>

<h1 align="center">sparekey</h1>

<p align="center">
  <b>Let AI agents call any HTTP API without ever seeing your tokens.</b><br>
  An ultra-light, self-hosted MCP server: you approve the endpoints, sparekey holds the keys.
</p>

<p align="center">
  <a href="https://github.com/MenshikovDmitry/sparekey-mcp/releases"><img src="https://img.shields.io/github/v/release/MenshikovDmitry/sparekey-mcp?color=22d3ee&label=release" alt="Latest release"></a>
  <a href="https://github.com/MenshikovDmitry/sparekey-mcp/actions/workflows/ci.yml"><img src="https://github.com/MenshikovDmitry/sparekey-mcp/actions/workflows/ci.yml/badge.svg?branch=main" alt="CI"></a>
  <img src="https://img.shields.io/badge/image-~8%20MB-a3e635" alt="Image about 8 MB">
  <img src="https://img.shields.io/badge/RAM%20idle-~20%20MiB-a3e635" alt="About 20 MiB of memory when idle">
  <a href="LICENSE"><img src="https://img.shields.io/badge/license-AGPL--3.0-3b82f6" alt="AGPL-3.0"></a>
</p>

<p align="center">
  <a href="https://menshikovdmitry.github.io/sparekey-mcp/"><b>Docs</b></a> ·
  <a href="#quick-start">Quick start</a> ·
  <a href="docs/quickstart.md">Connect a client</a> ·
  <a href="#screenshots">Screenshots</a> ·
  <a href="#reference">Reference</a> ·
  <a href="CHANGELOG.md">Changelog</a> ·
  <a href="llms.txt">llms.txt</a>
</p>

> [!TIP]
> **AI agent setting this up for someone?** Read [For AI agents](site/src/content/docs/agents/for-agents.md) first. Your user signs in and adds the MCP; you do the rest.

<p align="center"><img src="docs/screenshots/service.webp" alt="A service in sparekey: endpoints an agent suggested wait for approval above the rules tree" width="100%"></p>

> [!WARNING]
> Early and moving fast (0.x): settings, tools and the database schema change between releases, and the database only migrates forward. Pin a version (for example `0.10.0`), back up `/data` before upgrading, and don't track `latest`.

## Why sparekey

Your agent wants to call your APIs. Your tokens would rather never meet your agent. sparekey keeps them apart, and makes it feel smooth.

- 🔑 **Agents never hold a token.** Encrypted at rest, added on the server per call, and redacted from every answer, even when an API echoes it back.
- 🚦 **Allow, ask or deny, per call.** Default deny. The agent proposes the endpoints it needs and you click. **Ask** holds a call until you say yes.
- 🔔 **Approve from your browser.** A notification with **Allow** and **Deny**, even with the tab closed. Add a passkey and only your device can approve. Every call lands in the audit log.
- 📦 **Files both ways.** Upload and download binaries: images, PDFs, 3D models. Files hop between APIs by id, so the model never has to chew through the bytes. Most API bridges for MCP stop at JSON.
- 🤖 **Your agent does the setup.** It proposes a whole service from the API's docs; you paste the secret and pick who can use it.
- 🧩 **Any HTTP API, one MCP URL.** Bearer, header, query, basic, OAuth2 client credentials, GitHub App or a session login. An OpenAPI spec is optional.
- ☁️ **claude.ai and ChatGPT directly.** Built-in OAuth sign-in for cloud apps, agent keys for Claude Code, Codex, Cursor and friends.
- 🪶 **Ultra light.** One static Go binary: about 8 MB to download, about 20 MiB of memory when idle, one SQLite file.

<p align="center"><img src="docs/how-it-works.svg" alt="Two ways in. Cloud apps such as claude.ai and ChatGPT sign in with OAuth through your identity provider; local and CLI agents such as Claude Code, Codex and Cursor send an agent key. sparekey checks the rules, adds the API token from its vault, redacts echoes and writes an audit log, then calls any HTTP API such as Gitea, Firefly III or GitHub. Credentials never leave sparekey and the APIs. You manage it in a browser." width="100%"></p>

## Works with

Each one from a real run:

- **Agents:** Claude (claude.ai, Desktop, mobile), Claude Code. Any MCP client over streamable HTTP should work; [set-up guides](docs/quickstart.md) cover ChatGPT, Codex, Cursor, VS Code, Windsurf and Gemini CLI.
- **Apps:** Gitea, Firefly III, Manyfold, qBittorrent, Pi-hole, Portainer, Jellyfin. Or any HTTP API with a token, a key, OAuth2 client credentials or a login.

Recipes for each app, with versions: [docs site](https://menshikovdmitry.github.io/sparekey-mcp/services/).

## Quick start

```sh
mkdir -p sparekey/secrets && cd sparekey
docker run --rm ghcr.io/menshikovdmitry/sparekey-mcp:0.10.0 genkey > secrets/master_key
printf 'a-long-admin-password' > secrets/admin_password
docker run -d --name sparekey \
  -v sparekey-data:/data -v $PWD/secrets:/run/secrets:ro \
  -e SPAREKEY_MASTER_KEY_FILE=/run/secrets/master_key \
  -e SPAREKEY_ADMIN_PASSWORD_FILE=/run/secrets/admin_password \
  -p 127.0.0.1:8080:8080 -p 127.0.0.1:8081:8081 ghcr.io/menshikovdmitry/sparekey-mcp:0.10.0
```

1. Open **http://localhost:8081** and log in as `admin`.
2. **Connect your agent.** Under **Access**, create an agent key and follow **Connect a client** (Claude Code, Codex, Cursor, VS Code…). Cloud apps like claude.ai and ChatGPT sign in with OAuth instead; see [docs/quickstart.md](docs/quickstart.md).
3. **Let it add services.** Ask the agent to work with an API, for example "set up my Gitea". It proposes the service, filled in from the API's docs; you review it, paste the secret and click **Approve as suggested** to allow the endpoints it listed too (changes still ask you each time), or **Save and check** to go through them first. (You can also add a service yourself under **Services**.)

**Back up the master key.** Without it the stored tokens can't be decrypted.

## Features

| | |
|---|---|
| **Rules** | A tree of paths × GET / POST / PUT·PATCH / DELETE, optionally checking query parameters. Click to allow, ask or deny; presets; per-key limits on top. Default deny. |
| **Suggestions** | `suggest_paths` and `suggest_service` let the agent propose endpoints and whole services. Nothing is allowed until you approve it. |
| **Auth types** | Bearer, custom header, query parameter, basic, OAuth2 client credentials (auto-renewed), GitHub App installation tokens (auto-renewed), session login (username and password, kept in memory; [settings for qBittorrent, Pi-hole, Portainer, Jellyfin](https://menshikovdmitry.github.io/sparekey-mcp/services/session-login-apps/)). |
| **Leak protection** | Token echoes redacted in every encoding (raw, URL, JSON, hex, base64), signed URLs masked, `Set-Cookie` dropped, redirects not followed, SSRF guards. |
| **Output for agents** | Compact tables instead of pretty JSON (25–60% of the tokens), budgets and handles for big answers, `select` and `where` to shape and filter, errors the agent can act on. |
| **Files and images** | Images shown to the agent; other files move between APIs by id without passing through the model; upload links for agents with a shell. |
| **Access** | Agent keys and OAuth apps in one list; limit each to some services or to read-only. Single sign-on through any OpenID Connect provider; one vault per user. |
| **Visibility** | Audit log of every call, usage charts, and connection checks that find the right base URL and an OpenAPI spec by themselves. |

## Screenshots

| | |
|---|---|
| <img src="docs/screenshots/access.webp" alt="Access page listing agent keys and connected apps"><br><sub>1. Connect your agents: keys and apps</sub> | <img src="docs/screenshots/proposal.webp" alt="The review form for a proposed service, filled in by the agent; only the client ID and secret are empty"><br><sub>2. The agent proposes a service; you add the secret</sub> |
| <img src="docs/screenshots/services.webp" alt="Services with their connection status, and a service proposed by an agent"><br><sub>Services, and an API your agent proposed</sub> | <img src="docs/screenshots/usage.webp" alt="Usage: allowed and denied calls, and tokens saved by compact output"><br><sub>Usage and tokens saved</sub> |
| <img src="docs/screenshots/audit.webp" alt="Audit log of agent calls"><br><sub>Every call in the audit log</sub> | <img src="docs/screenshots/mcp.webp" alt="What the agent sees: a search, a picked table and a denied call"><br><sub>What the agent sees</sub> |

## Install

All three use the same image. Pin a release tag; see Versioning below.

- **Docker Compose:** [`deploy/compose/compose.yaml`](deploy/compose/compose.yaml) runs it non-root with a read-only root filesystem, no capabilities and both ports on localhost:
  ```sh
  curl -fsSLO https://raw.githubusercontent.com/MenshikovDmitry/sparekey-mcp/main/deploy/compose/compose.yaml
  mkdir -p secrets && docker run --rm ghcr.io/menshikovdmitry/sparekey-mcp:0.10.0 genkey > secrets/master_key
  printf 'a-long-admin-password' > secrets/admin_password && docker compose up -d
  ```
- **docker run:** as in the quick start.
- **Kubernetes:** [`deploy/kubernetes/sparekey-mcp.yaml`](deploy/kubernetes/sparekey-mcp.yaml).

<details>
<summary><b>Kubernetes details</b></summary>

See `deploy/kubernetes/sparekey-mcp.yaml` (namespace, PVC, Deployment, Service, NetworkPolicy): one replica (SQLite), `Recreate` strategy, non-root, read-only root filesystem, no capabilities, readiness and liveness probes, and a NetworkPolicy that lets only the gateway namespace reach port 8080 and only the ingress namespace reach 8081. Apply it, then create the `sparekey` secret as the file's header shows. The manifest pins a release tag (`0.10.0`); see Versioning. Put the admin port behind https and an auth layer of your choice (forward-auth/SSO); sparekey's own login is a second gate, not the only one.

</details>

**Publishing it.** sparekey speaks plain HTTP: keep that to localhost or one Docker network or cluster, and put HTTPS in front of anything else ([Network trust](https://github.com/MenshikovDmitry/sparekey-mcp/blob/main/site/src/content/docs/concepts/security.md#network-trust)). Set `SPAREKEY_TRUSTED_PROXIES` to the proxy's address. Put the admin port (8081) behind https. claude.ai and ChatGPT need the MCP port (8080) on a public https address (`SPAREKEY_MCP_PUBLIC_URL`). One hostname for both works if the reverse proxy sends `/mcp`, `/oauth/`, `/.well-known/oauth-*`, `/setup` and `/upload/` to 8080 and everything else to 8081. A gateway such as MetaMCP also works: add sparekey as a Streamable HTTP server with one agent key per namespace.

## Reference

<details>
<summary><b>How tokens are handled</b></summary>

| where | how |
|---|---|
| Stored | Encrypted in `sparekey.db` (AES-256-GCM). The master key that unlocks it is never in the database. |
| Browser to sparekey | Encrypted in the browser to sparekey's public key (https or localhost). `SPAREKEY_REQUIRE_ENCRYPTED_SECRETS=1` refuses anything else. |
| In use | Decrypted in sparekey's memory for each call and added to the request to the service's API. |
| Answers to the agent | Never included. Echoes of it in API responses are replaced with `[REDACTED]`. |
| Logs and audit log | Never written. |
| OAuth2 client credentials | The client ID and secret are stored and handled like a token. sparekey swaps them for an access token at the token URL, keeps that token in memory only and renews it; it is redacted the same way. |
| GitHub App | The private key is stored like a token and only signs a short JWT sent to the base URL. The installation token is kept in memory only, renewed, and redacted. The app and installation IDs are not secret and are not redacted. |

| who | can read the token? |
|---|---|
| The agent | No |
| You in the admin UI | No. Write-only: you can replace or clear it. |
| Someone with only the database file | No |
| Someone with the database and the master key, or control of the running sparekey | Yes |
| The service's API | Yes, it receives it |

</details>

<details>
<summary><b>Tools the agent gets</b></summary>

MCP tools over Streamable HTTP (stateless, JSON responses):

| tool | what it does |
|---|---|
| `list_services` | the services the agent can use, with how many operations are allowed |
| `search` | the operations it is *allowed* to call. Optional `service`, `path` and `keyword` filters take `*` wildcards; a big service is browsed as a tree of path groups. Also shows what is waiting for your review and what you declined. `wait` (up to 25 s) waits for your review. |
| `http_get` | reads: `service`, `path`, optional `query`, `headers` → status, safe headers, body. Marked read-only, so clients such as ChatGPT don't ask before each call. |
| `http_write` | changes data: `service`, `method` (POST, PUT, PATCH, DELETE), `path`, optional `query`, `headers`, `body`, `summary` (what the call does in plain words, shown to you if it needs your OK). Marked as able to change data, so clients may ask you first. |
| both | `select` returns part of a JSON body (`data.0:10.name`, or several fields as a table: `data.{id,attributes.name}`; `*` flattens nested lists into one row each: `items.*.lines.*.{sku,qty}`). `tidy` (on by default) shortens decimal strings and midnight datetimes. `pick` is the old name of `select`. |
| `http_get` | `where` keeps the list rows that match, before `select`: `data.*.status=fault AND data.*.size>10` (`=`, `!=`, `contains`, `>`, `<`). The reply says how many matched. |
| `suggest_paths` | proposes endpoints not allowed yet, each with a `purpose`. You press **Allow**, **Ask** (each call waits for your OK), **Decline** (blocked for 7 days) or **Ignore**. A `note` on a path the agent can already call (how to call it) is saved at once; search shows it. |
| `suggest_service` | proposes an API you have not set up yet: name, base URL, auth type, the endpoints it needs, and where you get the key (`key_help`, `key_url`, shown next to the key box). You create it in the UI and add the credential there; the agent never sends or sees one. `wait` (up to 25 s) waits for you. |
| `upload_url` | for agents with a shell: a URL to send local files to sparekey (`curl -T model.stl <url>`, or several with `-F`). Up to 50 files in 15 minutes. Gives file ids. |
| `check_approval` | after a call held by an ask rule: waits (up to 25 s) for your answer; once approved, the agent resends the identical call. |

With `SPAREKEY_PUBLIC_URL` set, both suggest tools answer with a `review_url` to the page in the admin UI where you review the proposal, and a call held by an ask rule comes with an `approval_url`; the agent shows them to you. Opening one changes nothing: you approve with a button press while signed in.

A denied call returns an error and shows up in the UI as an orange "tried" cell you can allow with one click.

</details>

<details>
<summary><b>Errors an agent can act on</b></summary>

Every failure comes back in one shape, so the agent knows what happened and whether to try again:

```
status: 422
error:
  kind: validation
  hint: The API rejected some fields. Fix them and send again.
  retryable: false
  message: The given data was invalid.
  fields: amount: The amount must be positive.; date: The date field is required.
```

| kind | when |
|---|---|
| `denied` | sparekey's rules block the call (the hint points to `suggest_paths`) |
| `refused`, `bad_request`, `too_large` | sparekey won't send it (e.g. a `_method` override, a reserved query parameter) |
| `timeout`, `connection_refused`, `dns`, `tls`, `connection_reset`, `truncated_upstream`, `unreachable`, `blocked_address` | no answer from the API |
| `auth` (401), `forbidden` (403), `not_found` (404), `method_not_allowed` (405, with the allowed methods), `conflict` (409), `validation` (422, with field errors), `rate_limited` (429, with `retry_after`), `api_error` (500), `api_unavailable` (502-504) | the API answered with an error |
| `invalid_json`, `empty_body`, `truncated` (as `problem:`) | a 2xx answer whose body isn't what it claims |

Field errors are read from the common shapes (Laravel/Rails, JSON:API, FastAPI, RFC 7807). Error bodies are kept short (1500 characters, the rest behind a handle), an HTML error page is reduced to its title, and sparekey's own errors never include internal addresses or stack traces.

</details>

<details>
<summary><b>Output built for tokens</b></summary>

Answers are compact text, not pretty JSON: objects as `key: value` lines, lists of objects as tab-separated tables with a header, nested objects flattened into dotted columns, nulls and empty values dropped, and columns that are the same in every row printed once above the table. Measured on Gitea and Firefly III responses with Claude's tokenizer, this is 25-60% of minified JSON for lists (YAML came out at 105% of minified JSON, so it is not used).

Big responses can't flood the agent's context:

1. **Upstream cap** per service (`max_resp_kb`, default 1 MB): sparekey reads no more than that.
2. **Per-call budget** (default 6000 characters, the agent can raise it up to `SPAREKEY_MAX_OUTPUT_CHARS`): the largest list is cut to what fits, or an outline is shown. The answer says exactly what was shown and gives a **handle**.
3. **Handles** keep the full response for 10 minutes, for the agent key that made the call. The agent reads more with `handle` plus `select`/`where` or `offset`, without calling the API again. Rules are checked again on every read.
4. **Paging hints** from the API's own paging (`Link`, `X-Total-Count`, Firefly-style `meta.pagination`, `next`/`next_cursor` fields) so the agent asks for the next page instead.

</details>

<details>
<summary><b>Files and images</b></summary>

Files move between APIs without passing through the model:

- **Images** (PNG, JPEG, GIF, WebP up to `SPAREKEY_MAX_IMAGE_KB`) come back as MCP image content, so the agent can see them.
- **Other binary answers** stay in sparekey. The agent gets a file id with the name, type, size in bytes and the start of the SHA-256, not the bytes.
- **Sending a file:** `body_file` sends a file id as the raw request body, or an https URL that sparekey downloads, if the service allows file URLs (off by default; a switch in the service settings). `form` and `form_files` send `multipart/form-data` with text fields and files.
- **From the agent's machine:** an agent with a shell asks `upload_url` for a link and uploads with `curl -T` (one link per batch). Chat-only agents can't send local files; they can still pass a file id, or a URL where the service allows it.

A file id works only for the agent key that made it, for 30 minutes, in memory only. Using a file checks the rules again for the call it came from, and the call that sends it is checked like any other. Binary answers go through redaction like everything else, so a file carrying the token is forwarded with `[REDACTED]` in its place.

A service can also list the file types it takes (`image/*, model/stl`); other files are refused before they are sent. Whatever the list, a file whose first bytes contradict its type (an executable or a web page sent as an image, a PDF that is really a zip) is refused at upload, download and send.

</details>

<details>
<summary><b>Rules</b></summary>

Default is deny. A rule is `METHOD pattern → allow|ask|deny`. In patterns, `{name}` or `*` matches one path segment and a trailing `/**` matches everything below. When several rules match, the most specific one wins: compared segment by segment, a literal beats `{param}` beats `*`; then the longer pattern; then more query conditions; then an exact method beats `*`. A tie goes to the stricter effect. `HEAD` counts as `GET`. Paths are canonicalised before checking and forwarded exactly as checked; encoded slashes or dots, `..`, `//`, backslashes and similar tricks are rejected outright.

A pattern can also check query parameters: `/webapi/entry.cgi?api=SYNO.FileStation.List&method=*` matches only when each name is sent once, with that value (`*` = any). For APIs that pick the operation by query parameter. A body or form field that repeats a checked name is refused.

</details>

<details>
<summary><b>Users, single sign-on and OAuth</b></summary>

Optional. Without `SPAREKEY_OIDC_ISSUER` sparekey runs as above: one local admin and agent keys.

- **Sign-in through your identity provider** (any OpenID Connect provider: Authentik, Keycloak, Dex, Google and so on). Code flow with PKCE. Who may join is `SPAREKEY_SIGNUP` (below). Admins: `SPAREKEY_OIDC_ADMIN_GROUPS` or `SPAREKEY_ADMIN_EMAIL`. Roles follow the provider.
- **Each user has their own** services, credentials, rules, keys, suggestions and audit log. Admins manage accounts (disable, enable, delete) but don't see other users' services. Disabling someone ends their sign-ins and connected apps at once and stops their agent keys.

**Who can join** (`SPAREKEY_SIGNUP`):

| mode | for | example |
|---|---|---|
| `groups` (default) | Authentik, Keycloak: the provider's groups decide | `SPAREKEY_OIDC_ALLOWED_GROUPS=sparekey`, `SPAREKEY_OIDC_ADMIN_GROUPS=sparekey-admins` |
| `invite` | Google and other providers without groups: an admin sends a link | `SPAREKEY_SIGNUP=invite`, `SPAREKEY_ADMIN_EMAIL=you@gmail.com` |
| `open` | a hosted instance: anyone gets their own space | `SPAREKEY_SIGNUP=open`, `SPAREKEY_ADMIN_EMAIL=ops@example.com` |

- **groups:** sparekey asks the provider again every hour and at each app token refresh (it requests `offline_access` for that; allow it in the provider). Someone taken out of the group, or deactivated, loses sign-ins, apps and agent keys; signing in again restores them once the provider allows it.
- **invite:** **Users → Make an invite link**. A link works once, for 7 days. The admin emails need no invite.
- Use `SPAREKEY_ADMIN_EMAIL` only with a provider where people can't change their own verified email (Google is fine; check Authentik's user settings).
- The local password keeps working as a fallback until you set `SPAREKEY_LOCAL_LOGIN=0`.
- **OAuth for MCP clients** (with `SPAREKEY_MCP_PUBLIC_URL`): claude.ai, ChatGPT, Claude Code, Codex, Cursor, VS Code and other clients register themselves (by client metadata document or dynamic registration), send you through the provider's sign-in and a consent page, where you pick the services the app may use and whether it may only read. The consent page names the app and where it sends you back, and warns about an address sparekey doesn't know. Access tokens last 24 h and refresh tokens 30 days, rotated on every use. **Access** in the UI lists them; you can change what each may use, or disconnect it, which stops its tokens at once. `kh_` agent keys keep working alongside.

Provider settings: a confidential client, scopes `openid email profile` (plus whatever puts groups in the ID token, often `groups`), and two redirect URIs:

- `<SPAREKEY_PUBLIC_URL>/auth/callback` (admin UI)
- `<SPAREKEY_MCP_PUBLIC_URL>/oauth/callback` (MCP clients)

Give clients `<SPAREKEY_MCP_PUBLIC_URL>/mcp`. claude.ai and ChatGPT need https and have to reach the MCP port from the internet. Publish only the MCP port, not the admin one.

**Per-key limits.** A key sees every service unless you limit it (**Access** → **Edit access**; the same for apps), where you can also make it read only: it then gets no write tools and only GET and HEAD calls go through. On a service page, **Per-key limits** narrows one key further: its deny rules block, and once it has allow rules there, only those paths get through. The service rules stay the ceiling, so a key rule never allows more. A suggestion records the key that made it; if the service already allows the path, you can allow it for that key only. Per-key rules apply to `kh_` keys. An OAuth app gets the services and read-only choice picked on its consent page.

</details>

<details>
<summary><b>Configuration (environment variables)</b></summary>

| variable | default | meaning |
|---|---|---|
| `SPAREKEY_MASTER_KEY_FILE` | – | file with the 32-byte master key (base64 or hex). Preferred. |
| `SPAREKEY_MASTER_KEY` | – | same, inline (logs a warning) |
| `SPAREKEY_DATA` | `/data` | directory for `sparekey.db` |
| `SPAREKEY_ADMIN_USER` | `admin` | admin user name |
| `SPAREKEY_ADMIN_PASSWORD_FILE` / `SPAREKEY_ADMIN_PASSWORD` | – | admin password; always wins. If unset on first start, one is generated and written to `admin_password` in `SPAREKEY_DATA` (mode 0600), never to the log. |
| `SPAREKEY_MCP_ADDR` | `:8080` | MCP listener |
| `SPAREKEY_ADMIN_ADDR` | `:8081` | admin UI listener |
| `SPAREKEY_REQUIRE_ENCRYPTED_SECRETS` | off | `1` = reject credentials not encrypted in the browser |
| `SPAREKEY_COOKIE_SECURE` | `auto` | `true`/`false`/`auto` for the session cookie; `auto` = Secure on HTTPS or `X-Forwarded-Proto: https` |
| `SPAREKEY_TRUSTED_PROXIES` | – | IPs or CIDRs of your reverse proxies, comma-separated (e.g. `10.42.0.0/16`). `X-Forwarded-For` is read only from these, so login and OAuth registration limits count real clients. List only proxies: a whole subnet is fine only if nothing else on it can reach sparekey (NetworkPolicy, dedicated network). Unset: the connecting address is the client. See [Trusted proxies](https://github.com/MenshikovDmitry/sparekey-mcp/blob/main/site/src/content/docs/concepts/security.md#trusted-proxies). |
| `SPAREKEY_TLS_CERT_FILE` / `SPAREKEY_TLS_KEY_FILE` | – | serve both listeners over HTTPS with this PEM pair, to encrypt the hop from the proxy too; renewed files are picked up without a restart. Point health checks at `https://`. |
| `SPAREKEY_MAX_OUTPUT_CHARS` | `60000` | the most characters one tool answer may carry when the agent raises `max_chars` (default answer budget is 6000) |
| `SPAREKEY_SESSION_DAYS` | `14` | days without use before an admin UI sign-in ends (1 to 365; each use renews it) |
| `SPAREKEY_AUDIT_DAYS` | `90` | audit log entries older than this are deleted daily |
| `SPAREKEY_DEV_ALLOW_LOOPBACK` | off | `1` = allow upstreams on 127.0.0.0/8 (tests only) |
| `SPAREKEY_MAX_FILE_MB` | `50` | largest file sparekey downloads, uploads or sends |
| `SPAREKEY_FILE_STORE_MB` | `128` | memory for files, held and in transit; the oldest held files go first when it is full, and a transfer that still doesn't fit is refused as busy. Give the container about twice this plus 64 MB. |
| `SPAREKEY_MAX_TRANSFERS` | `4` | large downloads, uploads and file URL fetches at once; more are refused as busy |
| `SPAREKEY_MAX_IMAGE_KB` | `1024` | images up to this size are shown to the agent; `0` = never |
| `SPAREKEY_FILE_URLS` | `public` | the most a service's file URL switch allows: `public` (https, public addresses only), `private` (also http and LAN addresses), `off` (never, whatever the service says) |
| `SPAREKEY_UPLOAD_URL` | `SPAREKEY_MCP_PUBLIC_URL` | address of the MCP listener as the agent's shell reaches it, for `upload_url`. Must be https unless it is localhost; otherwise `upload_url` stays off and the log says why. Unset: `upload_url` says uploads are not set up. |
| `SPAREKEY_UPLOAD_ALLOW_HTTP` | off | `true` = allow a plain http `SPAREKEY_UPLOAD_URL` (trusted network only: anyone who sees the traffic can use an upload link) |

Single sign-on and OAuth (all optional; see the section above):

| variable | default | meaning |
|---|---|---|
| `SPAREKEY_OIDC_ISSUER` | – | issuer URL of your OpenID provider; turns single sign-on on |
| `SPAREKEY_OIDC_CLIENT_ID` | – | client id at the provider |
| `SPAREKEY_OIDC_CLIENT_SECRET_FILE` / `SPAREKEY_OIDC_CLIENT_SECRET` | – | client secret |
| `SPAREKEY_SIGNUP` | `groups` | who may join: `groups`, `invite` or `open` (see the section above) |
| `SPAREKEY_OIDC_SCOPES` | `openid email profile` (+ `offline_access` in groups mode) | scopes to ask for |
| `SPAREKEY_OIDC_PROVIDER_NAME` | guessed | name on the sign-in button: **Sign in with Authentik**. Unset: the logo's name (from the issuer, e.g. Google, Keycloak), else the issuer's host |
| `SPAREKEY_OIDC_PROVIDER_ICON` | guessed | logo on the button: `apple`, `auth0`, `authelia`, `authentik`, `cloudflare`, `discord`, `facebook`, `forgejo`, `gitea`, `github`, `gitlab`, `google`, `keycloak`, `microsoft`, `nextcloud`, `okta`, `ory`, `twitch`, or `none`. Unset: from the name, else the issuer |
| `SPAREKEY_OIDC_GROUPS_CLAIM` | `groups` | claim with the user's groups |
| `SPAREKEY_OIDC_ALLOWED_GROUPS` | – | groups mode: comma-separated groups that may sign in |
| `SPAREKEY_OIDC_ALLOWED_DOMAINS` | – | groups mode: email domains that may sign in (verified emails only) |
| `SPAREKEY_OIDC_ADMIN_GROUPS` | – | groups whose members are admins |
| `SPAREKEY_ADMIN_EMAIL` | – | comma-separated verified emails that are admins; the first to sign in takes over the 0.1 data |
| `SPAREKEY_OIDC_TRUST_EMAIL` | off | `1` = treat emails as verified when the provider sends no `email_verified` |
| `SPAREKEY_PUBLIC_URL` | – | admin UI address as browsers see it, e.g. `https://sparekey.example.com`; also used for the review links in `suggest_paths` and `suggest_service` answers (no link when unset) |
| `SPAREKEY_MCP_PUBLIC_URL` | – | MCP address as clients see it, e.g. `https://mcp.example.com`; turns on OAuth for MCP clients. Must be https (plain http only on localhost) |
| `SPAREKEY_OAUTH` | on | `off` turns OAuth for MCP clients off even with the URL set; agent keys keep working. To stop new sign-ins or disconnect every app without a restart, use **Access → App sign-in** in the UI |
| `SPAREKEY_LOCAL_LOGIN` | on | `0` = no password sign-in, single sign-on only |
| `SPAREKEY_PUSH` | on | `off` turns browser notifications (Web Push) for approvals off |
| `SPAREKEY_PUSH_SUBJECT` | project URL | contact sent to browser push services (`mailto:` or https URL) |
| `SPAREKEY_OAUTH_ACCESS_TTL` | `24h` | OAuth access token lifetime |
| `SPAREKEY_OAUTH_REFRESH_TTL` | `720h` | OAuth refresh token lifetime (rotated on use) |
| `SPAREKEY_OAUTH_CLIENT_METADATA` | on | `off` = don't fetch client metadata documents (claude.ai and ChatGPT sign in that way; dynamic registration still works) |
| `SPAREKEY_SETUP_PAGE` | on | `off` = don't serve `/setup` and `/setup.json` on the MCP listener |

</details>

<details>
<summary><b>Security details</b></summary>

- **At rest:** each token is encrypted with AES-256-GCM using a data key; the data key is itself encrypted with the master key, which is never written to the database. Every ciphertext is bound to its row and field, so a value copied to another row will not decrypt.
- **In the browser:** with https (or localhost) the token is encrypted to the server's public key (ECDH P-256 + AES-GCM) before it leaves the page, so it stays out of proxy, ingress and HAR logs. It does not protect against a compromised server, XSS or a malicious browser extension.
- **On the way to the API:** the agent cannot set `Authorization`, `Cookie`, `Host`, forwarding or method-override headers, nor `_method` in the query or body; only an allowlist of request headers passes (standard ones plus the tus upload headers; an admin can add more per service), and the agent is told which headers were not sent. Redirects are not followed. Responses are size-capped, `Set-Cookie` is dropped, only an allowlist of response headers comes back, and echoes of the token are replaced with `[REDACTED]`: raw, percent-encoded (any case), JSON-escaped, hex, base64 or base64url at any alignment (also `Bearer …` and basic-auth forms), in headers, text and binary bodies, at the size cap, and once more over the final answer. Not covered: a token the API hashes, splits or double-encodes, and secrets shorter than 6 characters.
- **Network:** link-local and cloud-metadata addresses (including AWS IPv6, Alibaba and Azure ones) are always blocked, also when hidden in NAT64, 6to4 or IPv4-compatible IPv6; loopback is blocked; private/LAN addresses and plain http need an explicit per-service switch. A service's scheme, host and port are fixed when it is created (another address needs a new service). Changing its auth type or name, or CA clears its stored credentials, and so does moving an OAuth2 token URL to another origin. The token request uses the same network rules as the service and never follows redirects.
- **Suggestions are inert.** `suggest_paths` only fills a review list (at most 100 per service, concrete paths only, no wildcards or `{param}` as the first segment). Only the admin UI turns a suggestion into a rule, and it asks for confirmation when you allow writes or deletes. Path notes skip review because they change no access; agents' notes are marked unverified.
- **Agent keys** are stored as SHA-256 hashes and compared in constant time. The admin password uses argon2id, with a per-address login limit and a cap on parallel checks. Admin sessions are HttpOnly, SameSite=Strict cookies with cross-origin request protection and a strict CSP.
- **Files:** file URLs are off until a service turns them on, and only for a call its rules allow; a denied call fetches nothing. A file URL is fetched without credentials, over https, at public addresses only (unless `SPAREKEY_FILE_URLS=private`), with every redirect checked again, and each fetch is in the audit log. Upload links take up to 50 files, expire after 15 minutes, only create a file id for the key that asked and reach no API; every upload to a live link is audited (key, size, type, result), refused ones too, and the link itself never is. The link is a credential, so it must be https unless it points to localhost. Held files and files in transit share one memory budget with a cap on parallel transfers, so many large files at once get a busy answer instead of exhausting memory. Content checks look at the first bytes only; they are not a malware scan.

Known limits: rules don't see the request body, so GraphQL or JSON-RPC endpoints are allowed as a whole; the login limit is per client address, so behind a reverse proxy set `SPAREKEY_TRUSTED_PROXIES` or it is shared by everyone; anyone who can write the database can point a service's token at another service. Not built yet: rate limits, master-key rotation, downloading a held file to the agent's machine. The full list: [Security](https://github.com/MenshikovDmitry/sparekey-mcp/blob/main/site/src/content/docs/concepts/security.md).

</details>

<details>
<summary><b>Versioning</b></summary>

[SemVer](https://semver.org). While the version is 0.x, a minor bump (0.1 → 0.2) may break things and a patch bump never does. Every change is listed in [CHANGELOG.md](CHANGELOG.md), breaking ones marked **Breaking**.

Breaking means any of these changes in a way that needs you or your agent to act:
- MCP tool names, arguments or the shape of answers and errors
- environment variables and their meaning
- the database schema in a way older releases can't read (see below)
- the admin HTTP API (`/api/...`) and the Kubernetes manifest

Images: a release tag `v1.2.3` publishes `1.2.3`, `1.2` and `latest`. Every push to main publishes `main` and `sha-<commit>`. Pin `x.y.z` (or a digest) in production.

Database: the schema version is stored in the database and migrations run on start, forward-only. A release refuses to open a database written by a newer one, so roll back by restoring a backup, not by downgrading the image.

</details>

<details>
<summary><b>Development</b></summary>

```sh
go test ./...            # unit tests (crypto, rules, redaction, errors, shaping)
go vet ./...
cd testenv && ./build-image.sh && docker compose up -d && KEY=$(./setup.sh | tail -1)
KEY=$KEY node mcp-e2e.mjs        # end-to-end checks (needs @modelcontextprotocol/sdk)
```

`testenv/` contains a tiny sample API with deliberately nasty endpoints (header echo, disguised token echoes, redirect to another host, huge response, error statuses), the MCP end-to-end scripts and a Playwright UI test. See `testenv/README.md`. All tokens there are dummies.

CI (`.github/workflows/ci.yml`) runs gofmt, vet, `go test -race`, short fuzz runs, govulncheck and a build on every push and pull request. `.github/workflows/image.yml` builds a linux/amd64 + linux/arm64 image and pushes it to GHCR on `main` and on `v*` tags. To push somewhere else, set the repository variables `IMAGE_REGISTRY` and `IMAGE_NAME` and the secrets `REGISTRY_USERNAME` and `REGISTRY_PASSWORD`.

</details>

## Licence

Copyright (C) 2026 Dmitrii Menshikov.

sparekey is free software under the [GNU Affero General Public License v3.0 only](LICENSE) (`AGPL-3.0-only`). If you run a modified version as a network service, you must offer its source to its users. Contributions need a signed CLA; see [CONTRIBUTING.md](CONTRIBUTING.md).
