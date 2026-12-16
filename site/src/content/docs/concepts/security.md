---
title: Security
description: What sparekey protects against, what it does not, and how to report a vulnerability.
---

sparekey keeps a credential out of an agent's hands and limits what the agent can do with an API. It does not make an agent trustworthy. Read this page before you allow writes.

## What sparekey protects against

- **An agent leaking your token.** The agent never receives it, so a prompt injection, a careless log or a shared chat can't give it away. Token echoes in API answers are redacted in raw, URL-encoded, JSON, hex and base64 forms.
- **An agent calling what you didn't allow.** Every call is checked against your rules, default deny. Proposals do nothing until you approve them.
- **Signed URLs that go around the rules.** Credential-like query values in answers (`sig`, `token`, `X-Amz-Signature` and similar) are redacted, so the agent can't use an upload or download link outside sparekey.
- **Being pointed at the wrong place.** Cloud metadata and link-local addresses are always blocked; private addresses and plain http need a switch per service. Redirects are not followed.
- **Stolen database files.** Tokens are encrypted, and the master key is not in the database.
- **Header tricks.** The agent can't set `Authorization`, `Cookie`, `Host`, forwarding or method-override headers, nor `_method` in the query or body.

## What sparekey does not protect against

:::caution
These are real limits. Plan your rules and your API tokens with them in mind.
:::

- **Anything you allowed.** If a rule allows `DELETE /api/assets/**`, an agent can delete assets, including when a prompt injection told it to. Allow writes and deletes only where you need them.
- **APIs that put the action in the query or body.** Rules match the method and path only. When one path does everything, as with Synology DSM's `/webapi/entry.cgi` or a GraphQL endpoint, sparekey can't tell a read from a delete. Use a token or account with limited rights in the app itself.
- **Data the agent reads.** sparekey hides the token, not your data. What the agent reads goes into its context and to the model provider.
- **A compromised sparekey host.** Whoever controls the running server, or has both the database and the master key, can read the tokens.
- **A compromised browser.** Browser-side encryption keeps tokens out of proxy logs. It doesn't help against cross-site scripting or a malicious extension.
- **Tokens the API transforms.** Redaction covers the token as stored. A token the API hashes, splits or double-encodes, and secrets shorter than six characters, are not redacted.
- **Rate limits.** There is no per-key rate limit yet, so an agent in a loop can make many allowed calls.

## Good habits

- Give each service the **least privileged token** the app offers. sparekey's rules are a second lock, not the only one.
- Make one **agent key per client**, so you can revoke one without the others.
- Make keys **read-only** unless the agent needs to write.
- Keep the **admin port (8081) private** or behind single sign-on. Publish only the MCP port, and only if you use cloud apps.
- **Back up** the master key and the data volume separately.

## Report a vulnerability

Please report security issues privately through [GitHub's private vulnerability reporting](https://github.com/MenshikovDmitry/sparekey-mcp/security/advisories/new) for the repository, not in a public issue.

The security details, including encryption and network guards, are in the [README](https://github.com/MenshikovDmitry/sparekey-mcp#reference).
