---
title: Security
description: What sparekey protects against, what it doesn't, and how to report a vulnerability.
---

sparekey keeps the credential away from the agent and limits what it can call. It doesn't make the agent trustworthy.

## Protects against

- **Token leaks.** The agent never gets it. Echoes are redacted (raw, URL, JSON, hex, base64).
- **Calls you didn't allow.** Default deny. Proposals do nothing until approved.
- **Signed URLs.** `sig`, `token`, `X-Amz-Signature` and similar are redacted from answers.
- **Being pointed elsewhere.** A service's host is fixed when it is created. Cloud metadata always blocked. LAN and plain http need a per-service switch. No redirects followed, so the token never goes with one.
- **Stolen database.** Tokens encrypted; master key stored separately.
- **Header tricks.** Agents can't set `Authorization`, `Cookie`, `Host`, forwarding or method-override headers.

## Does not protect against

:::caution
Plan your rules and tokens around these.
:::

- **What you allowed.** Allow `DELETE` and an agent can delete, including after a prompt injection.
- **One-endpoint APIs.** Rules see method, path and query parameters, not the body. GraphQL and JSON-RPC: one endpoint, the operation in the body. Allow it and you allow every operation, a read and a delete alike. Use a limited account in the app. (Query-routed APIs such as Synology DSM can be allowed per operation with query conditions.)
- **Your data.** sparekey hides the token, not what the agent reads.
- **A compromised host.** Server control, or database + master key, reveals tokens.
- **A compromised browser.** XSS or a bad extension in the admin UI.
- **A browser agent on your admin UI, without a passkey.** An agent that drives your browser (Claude in Chrome, computer use) can click **Allow once** on a signed-in sparekey tab, like you. Add a passkey: see [Browser agents](#browser-agents).
- **Transformed tokens.** Hashed, split or double-encoded tokens aren't redacted.
- **Very short secrets.** Under 6 characters, a secret is redacted only next to its label (`Bearer ab12`, `api_key=ab12`), not on its own. The admin UI warns when you save one.
- **Loops.** No per-key rate limit yet.
- **Agent notes.** `suggest_paths` and `suggest_service` notes and purposes are written by the agent. The UI marks them unverified, also on a rule once allowed (until you edit the text). Path notes on callable paths are saved without review and also marked as the agent's. Don't feed them to another AI as instructions.

## Browser agents

An approval only means something if a human gave it. Without a passkey, sparekey checks *who is signed in*, not *who clicked*.

**The risk**

- An agent that controls your browser can open a signed-in sparekey tab and press **Allow once**, **Always allow** or approve a proposed service.
- With your password manager unlocked in that browser, it could even sign in, add a service and paste a token.
- Notification buttons too: a computer-use agent can click them.
- The agent never sees the token, but it can approve its own calls.

**Fix: add a passkey** (click your name at the top for the Account page, then **Confirm with a passkey**)

- Then these need your device (fingerprint, face or PIN), not just the signed-in browser:
  - **Allow once**, **Allow like this** and **Always allow** on a waiting call
  - allowing suggested or declined paths, accepting a proposed service
  - saving rules or key rules, editing a service, switching it on
  - new agent keys, changing which services a key or connected app can use
  - adding or removing a passkey
- Each confirmation is bound to that one request and used once.
- Deny, switching off and other narrowing steps stay one tap.
- Notifications show **Review** and **Deny**; Allow once is on the page.
- Adding a passkey sends a notification to your browsers.
- Lost every passkey? On the server: `sparekey-mcp reset-passkeys <user>`.

**Limits**

- Add the passkey yourself, before you let an agent near the browser. Without one yet, an agent with a virtual authenticator could add its own.
- Approving a new connected app (OAuth sign-in page) doesn't ask for the passkey. It can only do what your rules already allow.
- Needs https (or localhost).

**Also**

- Keep the agent in a separate browser profile, with the password manager locked.
- Shorter sign-in: `SPAREKEY_SESSION_DAYS=1` (signs out after a day without use).

## Network trust

sparekey speaks plain HTTP unless you give it a certificate. That is fine **only on a private hop**.

| hop | use |
|---|---|
| internet ⇄ reverse proxy | **always HTTPS** |
| reverse proxy ⇄ sparekey | plain HTTP OK inside one Docker network or cluster; HTTPS if you want it encrypted too |
| sparekey ⇄ your apps | HTTPS wherever the app supports it |

**What travels in clear on a plain HTTP hop**

- proxy ⇄ sparekey: agent keys (`kh_...`), OAuth tokens, the admin password at sign-in, admin session cookies.
- sparekey ⇄ an app on `http://`: **the app's real API token**, on every call.

**Who could read it**

- Docker (default bridge): other containers normally can't see the traffic. A container with `network_mode: host`, `privileged`, or `NET_RAW`/`NET_ADMIN` can.
- Kubernetes: a compromised node, or a pod with host networking or those capabilities.
- Anyone who controls the host. So a compromised app with those powers can capture keys and tokens.

**Lock it down**

- Put only the proxy and sparekey on a dedicated Docker network or namespace. In Kubernetes, add a NetworkPolicy that lets only the proxy reach 8080/8081.
- No privileged or host-network containers next to it.
- `https://` base URLs for apps. Turn on a service's plain-http switch only for apps that can't do TLS.
- Encrypt the proxy hop too: `SPAREKEY_TLS_CERT_FILE` and `SPAREKEY_TLS_KEY_FILE` (both listeners; a renewed file is picked up without a restart). Point the proxy and health checks at `https://`.
- Set `SPAREKEY_TRUSTED_PROXIES` to the proxy's address or CIDR. sparekey then reads `X-Forwarded-For` from it, so the login and OAuth registration limits count real clients instead of locking everyone out together. It's never read from anyone else. See [Trusted proxies](#trusted-proxies).
- Give agent keys, connected apps and stored credentials an expiry, so a captured key stops working on its own.
- Host compromised? Revoke agent keys, disconnect apps and rotate every app token stored in sparekey.

At startup sparekey logs a warning for each listener on plain HTTP that isn't on localhost.

### Trusted proxies

Behind a reverse proxy every request comes from the proxy, so per-client limits (failed logins, OAuth client registration) would count everyone as one client. `SPAREKEY_TRUSTED_PROXIES` fixes that.

- **What to list:** the proxy's IP, or the subnet it lives in when its IP changes (a Kubernetes pod network such as k3s's `10.42.0.0/16`, a Docker network's subnet).
- **Only proxies:** anything that connects from a trusted address can set `X-Forwarded-For` and pick its own client address. A whole subnet is safe only when nothing else on it can reach sparekey: a NetworkPolicy that admits only the ingress controller and the MCP gateway (as in `deploy/kubernetes`), or a Docker network with just the proxy and sparekey.
- **The proxy must see the client:** in Kubernetes, a `LoadBalancer` with `externalTrafficPolicy: Cluster` hides client addresses behind the node; use `Local`.
- **How it is read:** right to left, skipping trusted addresses; the first untrusted one is the client. A garbled header falls back to the proxy's own address.
- **Unset:** the connecting address is the client, as before 0.5.0. Nothing breaks; limits are just shared.

## Good habits

- Least-privileged token per service. Rules are the second lock.
- One agent key per client. Read-only unless it must write.
- Keep the admin port (8081) private or behind SSO.
- Set your own admin password (`secrets/admin_password`). If none is set, sparekey generates one into `admin_password` in the data volume, never the log.
- Back up the master key and data volume separately.

## Report a vulnerability

Use [private vulnerability reporting](https://github.com/MenshikovDmitry/sparekey-mcp/security/advisories/new), not a public issue.
