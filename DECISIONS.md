# Decision record

Short notes on why sparekey is built the way it is. Newest decisions at the bottom of each section.

## 1. Build it rather than adopt something

Looked at (code read, not just READMEs): Janee, ciphergate, CyberArk secretless-broker, Infisical agent-vault, OneCLI, NyxID, Docker MCP gateway, IBM ContextForge, Unla, Pomerium's MCP support, MetaMCP.

- **Janee** is the closest fit (MCP tool, per-path rules, token injection) but keeps the master key in the same file as the ciphertexts, checks rules on the raw path before URL normalisation (so `..` and `%2e%2e` get past a deny), has an unauthenticated HTTP mode and logs bodies by default. No UI; config is a YAML file edited over SSH.
- **OneCLI** (Apache-2.0) has the best crypto design (associated data binding ciphertext to its row, KMS support, rotation) and a good rule model, but it is an HTTP forward proxy for CLIs, not an MCP tool, and heavier to run.
- **NyxID** (Apache-2.0) has the best path canonicalisation and header allowlisting.
- **Gateways** (ContextForge, Unla, MetaMCP) aggregate MCP servers; none stores third-party API tokens with per-path rules behind a UI.

Nothing did "add a service in a UI, tick paths, done", so sparekey was written from scratch. **No code was copied** from any of these projects; ideas borrowed are credited here (OneCLI: AAD-bound envelope encryption and rule vocabulary; NyxID: canonicalise-then-forward-exactly and header allowlists; agent-vault: write-only credentials).

## 2. Language: Go, not Rust

The request was "Rust for speed?". Every call waits on an upstream API (tens to hundreds of ms); sparekey's own work per call is well under a millisecond in Go. Rust would not be noticeably faster here, and its MCP server SDK (rmcp) lacked server-side auth, while the OpenAPI crates only handle 3.0. Go has the official MCP SDK (`modelcontextprotocol/go-sdk`, maintained with Google), a strong stdlib for HTTP, TLS and crypto (`crypto/ecdh`, `crypto/hkdf`, AES-GCM), and builds a 26 MB static image. An independent review (Opus) reached the same conclusion.

## 3. Storage: SQLite only

One file, WAL mode, pure-Go driver (no CGO). No Postgres: a single-node homelab tool does not need a database server, and one replica is enough. No Redis: there is nothing to cache that SQLite plus in-memory maps does not already handle; adding it would add a second place secrets could leak. The schema already has `users` and `owner_id` everywhere so multi-user can be added without a migration of meaning.

## 4. Encryption at rest

- 32-byte master key (KEK) comes from a file or env var and is **never stored**. Its id (first 8 hex of its SHA-256) is stored so a wrong key fails loudly at startup instead of silently corrupting.
- A random data key (DEK) is wrapped by the KEK and stored. Values are sealed with the DEK using AES-256-GCM, random 96-bit nonces, and associated data naming owner, table, row id and field. Copying a ciphertext to another row or field makes it fail to decrypt.
- Why envelope: lets us add KEK rotation later by rewrapping one DEK instead of re-encrypting every row.
- "Salt?": salts are for deriving keys from passwords. sparekey uses a random key, not a password, so there is nothing to salt; the only password (admin login) is hashed with argon2id, which salts by design. A passphrase-derived master key is deferred.

## 5. Encrypt in the browser with a public key?

Implemented, with honest scope. The server derives a P-256 key pair from the master key; the UI does ECDH + HKDF + AES-GCM in WebCrypto, with the purpose (`credential:<service>:<field>`) bound into the key and the associated data, so a captured envelope cannot be replayed into another service or field.

It protects against **passive capture of request bodies**: ingress or proxy logs, debugging tools, HAR files. It does **not** protect against whoever serves the JavaScript (an active TLS-terminating proxy could swap it), XSS, browser extensions, or a compromised sparekey. sparekey must decrypt tokens to inject them, so "nothing ever sees the token" is not achievable for a proxy; the realistic goal is "the agent never sees it, and it is never stored or logged in clear". WebCrypto only works in a secure context; on plain http the UI says so and sends JSON. `SPAREKEY_REQUIRE_ENCRYPTED_SECRETS=1` refuses the fallback.

## 6. MCP transport

Streamable HTTP, **stateless**, JSON responses. MetaMCP is known to get stuck when a stateful backend restarts and its session disappears; stateless avoids that entirely. Auth is a bearer agent key per agent or gateway namespace, checked with the SDK's `RequireBearerToken`. No OAuth for MCP clients in v0.1 (the gateway in front handles the user-facing OAuth). If it is added later, Pomerium's MCP code is the best Go reference read; Unla's authorisation server should not be copied (no login step, optional plain PKCE).

### Tool surface

Four tools: `list_services`, `search`, `http_request`, `suggest_paths`. A separate `describe_service` was merged into `search` (a service filter alone is the same thing), and a `format` switch was dropped, because every tool and every parameter costs tokens in each agent's context. The tool list and instructions are about 1,300 tokens.

### Output format

Measured with Claude's tokenizer on real Gitea and Firefly III responses, as a share of minified JSON: pretty JSON 134%, YAML 105-106%, minified JSON without nulls 85%, compact tables with repeated columns hoisted 23-60% for lists. Single objects only shrink to about 90%. So answers are compact text (see README), and strings that look like numbers, booleans or null are quoted so the agent can tell `"5"` from `5`. Caveat: seed data is uniform, which flatters the hoisting.

### Big responses

Upstream cap, then a per-call character budget with a binary-searched cut of the largest list (or an outline), then a handle (in memory, 10 minutes, 64 MB total, oldest evicted first, bound to the agent key, rules re-checked on read), plus paging hints from the API's own paging. In memory because handles are a convenience: after a restart the agent just calls again.

### Agent-proposed endpoints

The simplest setup is a URL and a token. The agent works out the endpoints from docs, source code or what it knows and proposes them; you allow or decline each in the UI. Declined paths are shown back to the agent for 7 days and refused if proposed again, so an agent does not keep waiting on or re-asking for something you said no to. `search` can wait up to 60 s for your review so the agent doesn't poll.

### Fresh-agent rounds

Four rounds, each with a new agent that had only the MCP tools, doing realistic tasks on Gitea (no spec, nothing allowed) and Firefly III (with and without a spec), including a deliberately huge response. Round 1 needed 34 calls and about 10,200 output tokens; it led to multi-field `pick`, the empty-service hint and a fixed next-page pointer. Round 2 showed agents polling for approvals (30 searches, 4,600 tokens) and led to `wait`, the declined list and a note for missing fields. Rounds 3 and 4 got every task right in 23 and 27 calls with no retries; the remaining notes were cosmetic.

## 7. Rules

Default deny; most specific match wins; tie is deny (see README). Chosen over "first match wins" because order-dependent lists are easy to get wrong in a click UI. Canonicalisation rejects ambiguous paths instead of normalising them, and the exact checked path is what is sent upstream, so the API cannot interpret a path differently from the rule check. Per-service case-insensitive matching exists for APIs that route case-insensitively (ASP.NET, Azure DevOps), otherwise `/Admin` would slip past a `/admin` deny.

UI columns are GET · POST · PUT/PATCH · DELETE (PUT and PATCH share a column and write two rules). `rules.agent_key_id` exists but the UI does not set it yet; per-agent rules are a later feature.

## 8. Admin side

Separate port so the MCP port can be network-restricted to the gateway and the admin port put behind https and SSO. Single admin user; the password from env/file always wins so you can reset it by restarting. Vanilla JS, no build step, no framework, about 400 lines, so the UI is cheap to change and has no npm supply chain.

## 9. Open source hygiene

- No secrets, hostnames or personal values in code; everything is env vars. Test tokens are dummies; `testenv/secrets/` is git-ignored.
- Dependencies: go-sdk (MIT), modernc.org/sqlite (BSD-3), oklog/ulid (Apache-2.0), yaml.v3 (MIT/Apache-2.0), golang.org/x/crypto (BSD-3). All compatible with MIT or Apache-2.0.

## 10. Deferred

OAuth/OIDC (Google, GitHub) for the admin UI and MCP clients; multiple users; per-agent rules in the UI; rate limits and "ask me first" approvals; master-key rotation command; passphrase-derived master key; Postgres; metrics.

## Open decisions (owner's call)

1. **Licence.** Recommendation: Apache-2.0 (explicit patent grant, same as OneCLI and NyxID). MIT is fine if you prefer shorter.
2. **Name.** Chosen: sparekey-mcp (repo, image, binary); "sparekey" in prose.
3. **Code and image.** github.com/MenshikovDmitry/sparekey-mcp; the image goes to GHCR by default and can be pointed elsewhere with repository variables.
