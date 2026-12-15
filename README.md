# sparekey

A small self-hosted MCP server that lets AI agents call your REST APIs **without ever seeing the API tokens**.

You add a service in a web UI (just a base URL and a token; an OpenAPI/Swagger spec is optional), let the agent propose the endpoints it needs, approve them with a click, and hand the agent one MCP endpoint. sparekey checks every call against your rules, injects the token server-side, strips anything that could leak it, and writes an audit log.

```
agent ──MCP──▶ (your MCP gateway, e.g. MetaMCP) ──MCP──▶ sparekey :8080 ──HTTPS + token──▶ your API
                                                          sparekey :8081 ◀── you, in a browser
```

Status: early MVP (v0.1). Single admin user. Not audited.

## What the agent gets

Four MCP tools over Streamable HTTP (stateless, JSON responses):

| tool | what it does |
|---|---|
| `list_services` | the services the agent can use, with how many operations are allowed |
| `search` | the operations it is *allowed* to call. Optional `service`, `path` and `keyword` filters take `*` wildcards; a big service is browsed as a tree of path groups. Also shows what is waiting for your review and what you declined. `wait` (up to 60 s) waits for your review. |
| `http_request` | `service`, `method`, `path`, optional `query`, `headers`, `body` → status, safe headers, body. `pick` returns part of a JSON body (`data.0:10.name`, or several fields as a table: `data.{id,attributes.name}`). |
| `suggest_paths` | proposes endpoints the API has but you have not allowed yet. They land in the UI for you to allow or decline, one by one. |

A denied call returns a plain error and shows up in the UI as an orange "tried" cell you can allow with one click.

### Output built for tokens

Answers are compact text, not pretty JSON: objects as `key: value` lines, lists of objects as tab-separated tables with a header, nested objects flattened into dotted columns, nulls and empty values dropped, and columns that are the same in every row printed once above the table. Measured on Gitea and Firefly III responses with Claude's tokenizer, this is 25-60% of minified JSON for lists (YAML came out at 105% of minified JSON, so it is not used).

Big responses can't flood the agent's context:

1. **Upstream cap** per service (`max_resp_kb`, default 1 MB): sparekey reads no more than that.
2. **Per-call budget** (default 6000 characters, the agent can raise it up to `SPAREKEY_MAX_OUTPUT_CHARS`): the largest list is cut to what fits, or an outline is shown. The answer says exactly what was shown and gives a **handle**.
3. **Handles** keep the full response for 10 minutes, for the agent key that made the call. The agent reads more with `handle` plus `pick` or `offset`, without calling the API again. Rules are checked again on every read.
4. **Paging hints** from the API's own paging (`Link`, `X-Total-Count`, Firefly-style `meta.pagination`, `next`/`next_cursor` fields) so the agent asks for the next page instead.

## What you get (admin UI, port 8081)

- Services: base URL, auth (bearer, custom header, query param, basic, none), limits, private-network and plain-http switches, extra pass-through headers, private CA.
- Credentials are write-only. In a secure context (https or localhost) the browser encrypts the token to the server's public key before sending it.
- Spec import by URL or paste (OpenAPI 3.x or Swagger 2.0, JSON or YAML).
- Rules as a tree with four columns: **GET · POST · PUT/PATCH · DELETE**. Click a cell to cycle inherit → allow → deny. Buttons: Allow all, Deny all, Read-only (GET), Clear, Suggest `{id}` templates, filter, and a test box.
- Agent keys (one per agent or per gateway namespace), shown once, revocable.
- Audit log with filters and an "Allow" button on denied rows.

## Rules in one paragraph

Default is deny. A rule is `METHOD pattern → allow|deny`. In patterns, `{name}` or `*` matches one path segment and a trailing `/**` matches everything below. When several rules match, the most specific one wins: compared segment by segment, a literal beats `{param}` beats `*`; then the longer pattern; then an exact method beats `*`. A tie is a deny. `HEAD` counts as `GET`. Paths are canonicalised before checking and forwarded exactly as checked; encoded slashes or dots, `..`, `//`, backslashes and similar tricks are rejected outright.

## Quick start (Docker)

```sh
mkdir -p secrets
docker run --rm ghcr.io/menshikovdmitry/sparekey-mcp:latest genkey > secrets/master_key          # 32 random bytes, base64
printf 'a-long-admin-password' > secrets/admin_password
docker run -d --name sparekey \
  -v sparekey-data:/data -v $PWD/secrets:/run/secrets:ro \
  -e SPAREKEY_MASTER_KEY_FILE=/run/secrets/master_key \
  -e SPAREKEY_ADMIN_PASSWORD_FILE=/run/secrets/admin_password \
  -p 127.0.0.1:8080:8080 -p 127.0.0.1:8081:8081 ghcr.io/menshikovdmitry/sparekey-mcp:latest
```

Open http://localhost:8081, log in as `admin`, add a service (base URL and token; sparekey tests the connection), then create an agent key under **Agent keys**. Ask your agent to propose the endpoints it needs with `suggest_paths` and allow them in the UI, or import an OpenAPI spec and set rules yourself.

**Back up the master key.** Without it the stored tokens cannot be decrypted, and sparekey refuses to start with a different key on an existing database.

### Behind MetaMCP (or any MCP gateway)

Add sparekey as a Streamable HTTP server:

- URL: `http://sparekey-mcp.<namespace>.svc:8080/mcp`
- Header: `Authorization: Bearer kh_…` (the agent key)

Create one agent key per gateway namespace so the audit log tells them apart. sparekey is stateless on the MCP side, so restarting it does not break the gateway's sessions.

### Kubernetes

See `deploy/kubernetes/sparekey-mcp.yaml`: one replica (SQLite), `Recreate` strategy, non-root, read-only root filesystem, a NetworkPolicy that lets only the gateway namespace reach port 8080. Put the admin port behind https and an auth layer of your choice (forward-auth/SSO); sparekey's own login is a second gate, not the only one.

## Configuration

| variable | default | meaning |
|---|---|---|
| `SPAREKEY_MASTER_KEY_FILE` | – | file with the 32-byte master key (base64 or hex). Preferred. |
| `SPAREKEY_MASTER_KEY` | – | same, inline (logs a warning) |
| `SPAREKEY_DATA` | `/data` | directory for `sparekey.db` |
| `SPAREKEY_ADMIN_USER` | `admin` | admin user name |
| `SPAREKEY_ADMIN_PASSWORD_FILE` / `SPAREKEY_ADMIN_PASSWORD` | – | admin password; always wins. If unset on first start, one is generated and printed once. |
| `SPAREKEY_MCP_ADDR` | `:8080` | MCP listener |
| `SPAREKEY_ADMIN_ADDR` | `:8081` | admin UI listener |
| `SPAREKEY_REQUIRE_ENCRYPTED_SECRETS` | off | `1` = reject credentials not encrypted in the browser |
| `SPAREKEY_COOKIE_SECURE` | `auto` | `true`/`false`/`auto` for the session cookie |
| `SPAREKEY_MAX_OUTPUT_CHARS` | `60000` | the most characters one tool answer may carry when the agent raises `max_chars` (default answer budget is 6000) |
| `SPAREKEY_DEV_ALLOW_LOOPBACK` | off | `1` = allow upstreams on 127.0.0.0/8 (tests only) |

## Security model, plainly

- **At rest:** each token is encrypted with AES-256-GCM using a data key; the data key is itself encrypted with the master key, which is never written to the database. Every ciphertext is bound to its row and field, so a value copied to another row will not decrypt.
- **In the browser:** with https (or localhost) the token is encrypted to the server's public key (ECDH P-256 + AES-GCM) before it leaves the page. This keeps it out of request-body logs in proxies, ingress and browser HAR files. It does **not** protect against a compromised server, XSS, a malicious extension, or someone who can change the page's JavaScript. The server must decrypt the token to use it; that is the whole point of the proxy.
- **On the way to the API:** the agent cannot set `Authorization`, `Cookie`, `Host`, forwarding or method-override headers, nor `_method` in the query or body; only an allowlist of request headers passes. Redirects are not followed. Responses are size-capped, `Set-Cookie` is dropped, only an allowlist of response headers comes back, and any echo of the token (raw, base64, URL-encoded, basic-auth form) is replaced with `[redacted]`.
- **Network:** link-local and cloud-metadata addresses are always blocked; loopback is blocked; private/LAN addresses and plain http need an explicit per-service switch.
- **Suggestions are inert.** `suggest_paths` only fills a review list (at most 100 per service, concrete paths only, no wildcards or `{param}` as the first segment). Only the admin UI turns a suggestion into a rule, and it asks for confirmation when you allow writes or deletes.
- **Agent keys** are stored as SHA-256 hashes and compared in constant time. The admin password uses argon2id. Admin sessions are HttpOnly, SameSite=Strict cookies with cross-origin request protection and a strict CSP.

What sparekey does not do yet: OAuth for MCP clients, multiple users, per-agent rules in the UI, rate limits or approval prompts, master-key rotation. See `DECISIONS.md`.

## Development

```sh
go test ./...            # crypto and rules tests
go vet ./...
cd testenv && ./build-image.sh && docker compose up -d && KEY=$(./setup.sh | tail -1)
KEY=$KEY node mcp-e2e.mjs        # 33 end-to-end checks (needs @modelcontextprotocol/sdk)
```

`testenv/` contains a tiny sample API with deliberately nasty endpoints (header echo, redirect to another host, huge response), optional Gitea and Firefly III compose files, the MCP end-to-end scripts and a Playwright UI test. See `testenv/README.md`. All tokens there are dummies.

CI (`.github/workflows/ci.yml`) runs gofmt, vet, `go test -race` and a build on every push and pull request. `.github/workflows/image.yml` builds a linux/amd64 + linux/arm64 image and pushes it to GHCR on `main` and on `v*` tags. To push somewhere else, set the repository variables `IMAGE_REGISTRY` and `IMAGE_NAME` and the secrets `REGISTRY_USERNAME` and `REGISTRY_PASSWORD`.

## Licence

To be decided (see `DECISIONS.md`).

