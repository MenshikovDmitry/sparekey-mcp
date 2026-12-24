---
title: How it works
description: How sparekey hides tokens, decides which calls go through, and keeps answers small.
---

One MCP endpoint in front of your APIs. Per call:

```
agent ──MCP──▶ sparekey ─▶ rules: method + path (+ query) allowed?
                         ├─▶ vault: decrypt this service's token
                         ├─▶ API: send, token added here
                         └─▶ answer: redact, shape, audit
```

## Two ways in

| | OAuth sign-in | Agent key (`kh_...`) |
|---|---|---|
| For | claude.ai, Claude Desktop and mobile, ChatGPT | Claude Code, Codex, Cursor, scripts, CI |
| Setup | **Access** > **+ Connect** > the app: paste MCP URL, sign in, pick services | **Access** > **+ Connect** > **Use an agent key** > env variable |
| Needs | public https + single sign-on | nothing |

- The agent only ever holds a sparekey credential. Leaked? Revoke it under **Access**.
- Both can be limited to some services, or read-only.

## The token

| where | what happens |
|---|---|
| typed in the UI | encrypted in the browser before it leaves the page |
| stored | AES-256-GCM; the master key is not in the database |
| in use | decrypted in memory for one call |
| in answers | echoes replaced with `[REDACTED]` |
| in logs | never |

Nobody reads a stored token back, you included. You can only replace it.

## Rules

- Default deny. Rule = method + path pattern → allow, ask or deny, e.g. `GET /repos/** → allow`.
- **Ask** holds each matching call until you approve it. See [Approvals](../approvals/).
- Patterns: `*` or `{name}` = one path segment. A trailing `/**` = everything below.
- Query conditions: `/entry.cgi?api=X&method=list` matches only when each name is sent once with that value (`*` = any value). For APIs that pick the operation by query parameter. The agent must send those names in `query`, never in the body.
- Several match? The most specific wins, whatever the order: a literal segment beats `{name}` beats `*`, then the longer pattern, then more query conditions (an exact value beats `*`), then an exact method beats `*`. A tie goes to the stricter: deny, then ask, then allow.
- Never the body. An endpoint that takes the operation in the body (GraphQL, JSON-RPC) is allowed or denied as a whole. See [Security](../security/).
- Path tricks (`..`, `//`, encoded slashes) are refused, not "fixed". sparekey sends exactly the path it checked.

## Agents propose, you approve

| tool | proposes | you |
|---|---|---|
| `suggest_service` | a whole API: URL, auth, endpoints | paste the secret, **Save and check**, review the paths |
| `suggest_paths` | endpoints not yet allowed | **Allow** / **Ask** / **Deny** on the review step |
| a denied call | shows as "tried" in the rules tree | allow with one click |

Each proposal can carry a **purpose**: what the agent needs it for, in plain words. You read it while reviewing; an allowed path keeps it on its rule (hover **ⓘ** in Rules, **✎** to edit).

**Path notes**: one short note per path on how to call it, for APIs without a spec. Agents save them without review (no access changes). Search flags a note as maybe out of date after 3 failed calls. In Rules, hover **note** to read, click to edit or clear.

Nothing an agent sends becomes a rule until you approve it. The agent can wait up to 25 s for your answer (`wait` on `search` and `suggest_service`), no polling.

All agent tools: `list_services`, `search`, `http_get`, `http_write`, `suggest_paths`, `suggest_service`, `upload_url`.

## Answers built for agents

- **Compact:** lists as tables, 25 to 60% the size of minified JSON.
- **Budgets:** big answers are cut, with a handle to read the rest for 10 minutes.
- **`select`:** pick fields, e.g. `data.{id,attributes.name}`.
- **`where`:** keep matching rows, e.g. `data.*.status=fault`; the reply says how many matched.
- **Errors:** a kind, a hint, and whether to retry.
- **Files:** images come back viewable; other files stay in sparekey and move by id.

![What the agent sees: a search, a table picked from the answer, and a denied call](../../../assets/mcp.webp)

## Audit log

- Every call: who, method, path, status, size.
- Never bodies or tokens. Kept 90 days by default.

Full reference: [README](https://github.com/MenshikovDmitry/sparekey-mcp#reference).
