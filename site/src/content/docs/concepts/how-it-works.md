---
title: How it works
description: How sparekey keeps API tokens away from agents, decides which calls go through, and keeps answers small.
---

sparekey sits between your agent and your APIs. The agent talks to one MCP endpoint. sparekey checks each call against your rules, adds the API token on the server, sends the request, and cleans the answer before the agent sees it.

```
agent ──MCP──▶ sparekey ──▶ rules: is this method and path allowed?
                         ├─▶ vault: decrypt the token for this service
                         ├─▶ API: send the request with the token added
                         └─▶ answer: redact token echoes, shape, audit
```

## Two ways in

| | OAuth sign-in | Agent key (`kh_...`) |
|---|---|---|
| For | claude.ai, Claude Desktop and mobile, ChatGPT, and any client that supports MCP OAuth | Claude Code, Codex, Cursor, scripts, CI |
| You do | Paste the MCP URL, sign in through your identity provider, pick the services it may use | Create a key under **Access**, put it in an environment variable |
| Needs | sparekey on a public https address and single sign-on set up | Nothing extra |

Either way the agent holds a credential for sparekey only. If it leaks, you revoke it under **Access** and the API tokens stay where they were. Both can be limited to some services, or to reads only.

## The token's life

| where | what happens |
|---|---|
| Typed into the admin UI | Encrypted in the browser to sparekey's public key before it leaves the page (on https or localhost), so it stays out of proxy logs |
| Stored | Encrypted with AES-256-GCM. The master key that unlocks it is never in the database |
| In use | Decrypted in memory for one call and added to the request to the API |
| In answers | Never included. Echoes in any common encoding are replaced with `[REDACTED]` |
| In logs | Never written |

Nobody reads a stored token back, you included: the admin UI can only replace or clear it.

## Rules

Every service starts as **default deny**. A rule is a method and a path pattern with allow or deny, for example `GET /api/v1/repos/** → allow`. When several rules match, the most specific one wins, and a tie is a deny. The admin UI shows rules as a tree of paths by GET, POST, PUT/PATCH and DELETE, with presets such as read-only.

Rules match the method and path only, not query parameters or the body. Read [Security](../security/) for what that means for APIs that put the action in the query.

Paths are checked before they are sent, and sparekey sends exactly the path it checked. Encoded slashes, `..`, `//` and similar tricks are refused, not "fixed", so the API can't read a path differently from the rule.

## Agents propose, you approve

An agent doesn't have to know your setup in advance.

- **`suggest_service`** proposes a whole API: name, base URL, auth type and settings, read from the API's docs. You review it, paste the secret and click **Save and check**.
- **`suggest_paths`** proposes endpoints the service has but you haven't allowed. They wait as **Suggested endpoints** on the service page until you allow or decline them.
- A call that was denied shows in the rules tree as "tried", so you can allow it with one click.

Proposals are inert: nothing an agent sends becomes a rule or a service until you approve it in the UI.

## Answers built for agents

- **Compact output.** Lists come back as tab-separated tables instead of pretty JSON. Measured on real Gitea and Firefly III answers, that is 25 to 60% of the size of minified JSON.
- **Budgets and handles.** A big answer is cut to fit, with a handle to read the rest for ten minutes without calling the API again. `pick` selects fields, such as `data.{id,attributes.name}`.
- **Errors the agent can act on.** Every failure has a kind (`denied`, `validation`, `rate_limited` and so on), a hint and whether retrying helps.
- **Files.** Images come back so the agent can see them. Other files stay in sparekey and move between APIs by id, without passing through the model.

![What the agent sees: a search, a table picked from the answer, and a denied call](../../../assets/mcp.webp)

## The audit log

Every call is logged with the key or app that made it, method, path, status and size. Request and response bodies and tokens never are. Entries older than 90 days are deleted by default.

The full reference for tools, errors, rules and settings is in the [README](https://github.com/MenshikovDmitry/sparekey-mcp#reference).
