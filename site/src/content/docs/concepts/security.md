---
title: Security
description: What sparekey protects against, what it doesn't, and how to report a vulnerability.
---

sparekey keeps the credential away from the agent and limits what it can call. It doesn't make the agent trustworthy.

## Protects against

- **Token leaks.** The agent never gets it. Echoes are redacted (raw, URL, JSON, hex, base64).
- **Calls you didn't allow.** Default deny. Proposals do nothing until approved.
- **Signed URLs.** `sig`, `token`, `X-Amz-Signature` and similar are redacted from answers.
- **Being pointed elsewhere.** Cloud metadata always blocked. LAN and plain http need a per-service switch. No redirects followed.
- **Stolen database.** Tokens encrypted; master key stored separately.
- **Header tricks.** Agents can't set `Authorization`, `Cookie`, `Host`, forwarding or method-override headers.

## Does not protect against

:::caution
Plan your rules and tokens around these.
:::

- **What you allowed.** Allow `DELETE` and an agent can delete, including after a prompt injection.
- **One-path APIs.** Rules see method + path only. Synology DSM's `/webapi/entry.cgi` or GraphQL: a read and a delete look the same. Use a limited account in the app.
- **Your data.** sparekey hides the token, not what the agent reads.
- **A compromised host.** Server control, or database + master key, reveals tokens.
- **A compromised browser.** XSS or a bad extension in the admin UI.
- **Transformed tokens.** Hashed, split or double-encoded tokens and secrets under 6 characters aren't redacted.
- **Loops.** No per-key rate limit yet.

## Good habits

- Least-privileged token per service. Rules are the second lock.
- One agent key per client. Read-only unless it must write.
- Keep the admin port (8081) private or behind SSO.
- Back up the master key and data volume separately.

## Report a vulnerability

Use [private vulnerability reporting](https://github.com/MenshikovDmitry/sparekey-mcp/security/advisories/new), not a public issue.
