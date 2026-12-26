# CLAUDE.md

Notes for agents working on this repository. The README is for users; this
file is for whoever changes the code.

## What it is

sparekey is a self-hosted MCP server that calls HTTP APIs (self-hosted or public) for AI agents and
injects the API credential server-side, so the agent never sees it. One Go
binary, two listeners: MCP on :8080 (agent keys), admin UI and API on :8081
(one admin user, cookie session). SQLite for storage.

```
agent ─MCP─▶ mcpsrv ─▶ core.Engine ─▶ rules (canonicalise, decide)
                                   ├▶ store (rules, encrypted credentials, audit)
                                   └▶ proxy ─HTTPS + token─▶ upstream API
browser ─▶ admin (API + embedded web UI) ─▶ core / store
```

## Where things live

| path | what |
|---|---|
| `cmd/sparekey-mcp/main.go` | startup, env config, listeners, `genkey`, audit pruning |
| `internal/seal` | envelope encryption: master key (KEK), data keys, AES-256-GCM bound to row and field; browser-to-server ECDH envelopes |
| `internal/store` | SQLite schema and queries: services, credentials, rules (service and per-key), suggestions, declined, discovered (tried) paths, audit, agent keys and their service lists, users, OAuth clients, grants and tokens, admin UI sign-ins (`sessions.go`, cookie stored as SHA-256), expiry, browser push subscriptions (`push.go`) |
| `internal/rules` | `Canonical` (path check), `NormMethod`, `ValidatePattern`, `Decide` (most specific rule wins, default deny; effects allow, ask, deny; a tie goes to the stricter); `Spans`, `LiteralPrefix` explain near misses |
| `internal/spec` | OpenAPI 3 / Swagger 2 import into operations with param and body summaries |
| `internal/proxy` | the upstream call: URL building, header allowlists, `_method` refusal, address guard (dial-time IP check), size cap, `Redactor`, error classification (`UpstreamError`, `RequestError`); `files.go`: binary bodies, file URL fetch, multipart building; `memory.go`: the file memory budget; `content.go`: content checks and allowed types; `token.go`: OAuth2 client credentials (fetch, cache, renew once on 401); `session.go`: session login (template, token extraction, renewal, `LoginPath`) |
| `internal/core` | `Engine`: `Call` (rules, secrets, proxy, audit), `AllowedOps`, `Suggest`, connection probe; `approvals.go`: ask-rule holds in memory (`Approvals`, `Decide`, `CheckApproval`, `Notify` hook); `Limit` in the context (services, read-only) for OAuth grants and keys; `nearmiss.go`: a denied call's hint names the allowed endpoint that almost matches (only ones search shows the caller) |
| `internal/mcpsrv` | the MCP tools (`http_get`, `http_write` and the rest; a read-only connection gets a server without the write tools), bearer checks with reasons (`requireAuth`), compact output (`shape.go`), handles for big results, files and upload links (`files.go`), agent-facing errors (`errs.go`) |
| `internal/push` | Web Push without dependencies: RFC 8291 encryption, RFC 8292 VAPID, push-service host allowlist (`CheckEndpoint`), `Notifier` (VAPID key sealed in `meta`) |
| `internal/clients` | `clients.json`: how each MCP client connects. Generates `docs/quickstart.md` (`go generate ./internal/clients`; a test fails when it is stale), feeds the admin Connect panel and `/setup` |
| `internal/admin` | admin HTTP API, login and sessions, users and connected apps, per-key limits, embedded UI in `web/` (plain JS and CSS, no build step; `tour.js`: first-run tour) |
| `internal/sso` | OpenID Connect sign-in (code + PKCE), who may sign in and who is admin (`Decide`), mapping identities to users; `ssotest` is a fake provider for tests |
| `internal/clientip` | real client address behind `SPAREKEY_TRUSTED_PROXIES` (`X-Forwarded-For` read from trusted peers only, right to left) |
| `internal/oauth` | OAuth authorization server for MCP clients: metadata, dynamic client registration and client metadata documents (`cimd.go`, fetched through `proxy.PublicClient`), known-client names for consent (`known.go`), authorize (through `sso`) and consent, token and refresh rotation, revoke; tokens stored as SHA-256 |
| `testenv/` | docker compose test environment: sample API with nasty endpoints, MCP e2e, suggestion e2e, Playwright UI test; `ab/`: agent A/B test for tool changes; `uiserver/` + `ui/users-test.py`, `ui/tour-test.py`, `ui/access-test.py` (`-oauth`), `ui/rules-test.py`: browser tests CI runs |
| `deploy/compose/` | Docker Compose install (tested: up, sealed secrets, Gitea smoke, restart keeps data) |
| `deploy/kubernetes/` | example manifest (tested on k3s: apply, then create the secret) |
| `CONTRIBUTING.md`, `LICENSE` | AGPL-3.0-only; contributions need a CLA (not wired up yet) |
| `CHANGELOG.md` | add a line under Unreleased for every user-visible change; mark breaking ones (see README Versioning) |
| `docs/screenshots/` | README screenshots (WebP), taken from a test instance with dummy tokens only |

## Invariants (do not break these)

1. **Canonicalise, then forward exactly what was checked.** `rules.Canonical`
   rejects anything two HTTP stacks could read differently (encoded `/` `.`
   `%`, dot segments, `//`, `\`, `;`, `*`, `{`, `}`, non-ASCII). It never
   "fixes" a path. `proxy.Do` refuses to send if the escaped path differs from
   the checked one. Don't add normalisation that changes a path after the
   rule decision.
2. **Default deny.** No rule, or only a broad rule where a deny is more
   specific, means deny. Suggestions are inert: `suggest_paths` only writes a
   review list (`suggest_service` a proposal); only the admin UI creates rules or services.
   Path notes are saved without review because they never change access.
   A service's session login path is denied before any rule is read.
3. **The token never reaches an agent or a log.** Credentials are write-only in
   the admin API. Everything upstream sends back goes through the service's
   `Redactor` (headers, text and binary bodies, before the size cut), and
   the HTTP tools run it once more over the final rendered answer, including
   handle reads. Audit rows hold no bodies and mask secret-looking query
   values. Agent-facing errors carry a kind and a hint, never Go error text
   with addresses.
4. **Per-key isolation of handles and files.** A handle or file id is bound
   to the agent key that made it, lives in memory only and expires (handles
   10 minutes, files 30); every read or use re-checks the rules for the call
   it came from. File bytes never go into an agent's answer, except images
   as MCP image content. Upload links are short-lived, take a capped number of
   files and only create files for the key that asked, and every upload is audited without its token.
   File URLs are off unless the service allows them, are never fetched for a
   call the rules deny, and go without credentials through the same
   dial-time address guard (public only by default). Large bodies count
   against one memory budget (`proxy.Memory`, implemented by the file store)
   while sparekey holds them; never read an unbounded body outside it.
   `proxy.CheckContent` refuses bytes that contradict the declared type.
5. **The agent controls only method, path, query, allowlisted headers and the
   body.** Scheme, host, port, auth and the dial target come from the service
   config, and the origin never changes after creation (`store.SaveService`
   refuses it); redirects are never followed; `Authorization`, `Cookie`, `Host`, forwarding and method-override
   headers are never passed, and `_method` (any spelling PHP or Rack folds to
   it) is refused in query, JSON, form and multipart bodies.
6. **Users are isolated.** Every store query for services, keys, rules,
   suggestions and audit is scoped by owner; the owner comes from the session
   or token (`core.WithOwner`), never from a request field. Admins manage
   accounts, not other users' data.
7. **Key rules only narrow.** Service rules are the ceiling: a per-key rule
   can block or restrict, never allow what the service rules deny. OAuth
   grants carry no key, so key limits don't apply to them.
8. **One bad call must not take the server down.** Tool handlers are wrapped in
   `safe()`; user-supplied patterns are length-capped and compiled with
   `regexp.Compile`.
9. **The client address comes only from `clientip`.** Login and OAuth
   registration limits, and anything else keyed on who is calling, use
   `clientip` (it reads `X-Forwarded-For` only from peers in
   `SPAREKEY_TRUSTED_PROXIES`, right to left, skipping trusted hops). Never
   read `X-Forwarded-For`, `X-Real-IP` or `Forwarded` yourself: any client
   could pick its address and dodge the limits. Unset means the connecting
   address is the client (limits shared behind a proxy, nothing breaks). Docs
   for operators: security page, Trusted proxies; for agents: For AI agents,
   Helping run the server.

## Build, test, run

```sh
go build ./...
go vet ./...
go test -race ./...
go test ./internal/rules  -run '^$' -fuzz FuzzCanonical -fuzztime 30s
go test ./internal/rules  -run '^$' -fuzz FuzzDecide    -fuzztime 30s
go test ./internal/mcpsrv -run '^$' -fuzz FuzzShape     -fuzztime 30s
go test ./internal/mcpsrv -run '^$' -fuzz FuzzWhere     -fuzztime 30s
```

End to end (Docker; see `testenv/README.md`):

```sh
cd testenv
./build-image.sh                      # builds sparekey-mcp:dev
docker compose up -d && KEY=$(./setup.sh | tail -1)
KEY=$KEY node mcp-e2e.mjs             # needs @modelcontextprotocol/sdk installed
KEY=$KEY node files-e2e.mjs           # files, images, uploads, file URLs
```

Single sign-on and OAuth: `docker compose -f compose.yaml -f compose.sso.yaml up -d`
adds a local Dex (users `admin@example.com` and `friend@example.com`, password
`dummy-dex-pass-1`). `oauth-e2e.mjs start|finish|key` is a real MCP client
signing in with OAuth; `ui/ui-sso-test.py` does the browser part (run it
with `--add-host dex:127.0.0.1`). See `testenv/README.md`.

**UI changes are tested in a real browser, every time.** Any change to
`internal/admin/web/` or the admin API it uses is checked with Playwright
(`testenv/ui/ui-test.py`, run as its docstring shows): scripted interactions,
with screenshots saved to `out/` and looked at, not just a green PASS. Keep the
common scenarios scripted and extend the script when a change touches one:
add a service (each auth type, credentials on the form), set credentials and
check connection (saved without reload or scroll jump), edit rules (actions
and navigation), agent keys and connected apps (per-service access, read-only),
review suggested paths and services, and SSO sign-in (`ui-sso-test.py`).
Report which scenarios ran and attach the relevant screenshots.

CI runs `testenv/ui/users-test.py` (Users page: invite links, Sign out) and
`first-run-test.py` (empty Services page, the Access chooser and key flow, the key editor) and `access-test.py` (app sign-in on: Claude and ChatGPT panels, an app signing in) on every push, against `testenv/uiserver` (admin UI plus a fake identity
provider, no Docker); screenshots are the `ui-screenshots` artifact. Add a
scenario there when it needs no upstream API, so it runs without an agent.

Admin login in the test environment is `admin` / `test-admin-pass-1`; every
token there is a dummy. Never use real credentials in tests or fixtures.

## Conventions

- Go standard library first; dependencies are the MCP Go SDK, modernc SQLite,
  `golang.org/x/crypto` and a YAML parser. Ask before adding one.
- `gofmt`, `go vet` and `go test -race` must pass (CI enforces them).
- Errors for agents: build them with `errorResult`/`errBlock` in
  `internal/mcpsrv/errs.go` (kind, hint, retryable). Errors from the proxy are
  typed (`proxy.UpstreamError`, `proxy.RequestError`); keep raw detail for the
  audit log only.
- Output for agents is compact text (`renderCompact`), sized by `fit`. Keep
  tool descriptions short: they cost tokens on every agent turn.
- Admin UI: plain DOM through the `h()` helper, `textContent` only (no
  `innerHTML`), no inline scripts or external assets, so the strict CSP holds.
  Charts and gauges are SVG built with `sv()`; colours are attributes or
  CSSOM, never `style="..."` (the CSP blocks style attributes). Keep it
  keyboard usable and respect `prefers-reduced-motion`.
- The usage view reads `GET /api/usage` (`store.Usage`). `audit.out_bytes`
  is what the agent was sent for a call, first result plus later handle reads.
- Schema changes: append a migration to `migrations` in `internal/store/store.go`
  (the schema version is SQLite's `user_version`). Never edit or reorder a
  released one. A change older releases can't read is breaking: note it in
  CHANGELOG.md.
- Every security fix gets a regression test next to the code it fixes
  (`proxy_test.go`, `errs_test.go`, `shape_test.go`, `rules_test.go`).
- Comments explain why, not what. Keep them short.
