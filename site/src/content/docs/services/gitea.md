---
title: Gitea
description: Let an agent read repositories, issues and pull requests on your Gitea server without seeing your access token.
service: Gitea
auth: API key in a header (Authorization, prefix "token ")
spec: https://gitea.example.com/swagger.v1.json
tested: Gitea 1.25 with sparekey 0.1.0, 2026-12-15
status: tested
---

## What you can do

- Ask about repositories, issues, pull requests and releases: "Which issues in `infra` are still open?"
- Let an agent triage issues: label, comment or close, only if you allow those writes.
- Keep repository creation, deletion and admin endpoints out of reach.

## Before you start

1. In Gitea, open **Settings > Applications** and generate a new access token.
2. Give it the narrowest scopes that fit, for example **read** on repository and issue. Add **write** only for what you want the agent to change.
3. Note your API base URL: `https://gitea.example.com/api/v1`.

## Add the service

Ask your agent to propose it, or add it under **Services** yourself:

| setting | value |
|---|---|
| Name | `gitea` |
| API base URL | `https://gitea.example.com/api/v1` |
| Auth | **API key in a header** |
| Header name | `Authorization` |
| value prefix | `token ` (with the space) |
| Token | your Gitea access token |

Under **Advanced**, check **private/LAN address** if Gitea is on your network, and **allow plain http** only if it has no https. Click **Save and check**.

The spec is optional. With it, the agent can search every endpoint before you allow it. Under **API spec**, import `https://gitea.example.com/swagger.v1.json`.

## Suggested rules

Start read-only and add writes one at a time:

```
GET  /repos/**             → allow
GET  /user                 → allow
GET  /user/repos           → allow
POST /repos/*/*/issues/*/comments → allow   # only if the agent may comment
```

Leave `/admin/**`, `POST /user/repos` and every `DELETE` denied.

## Try it

Ask your agent: *"List my Gitea repositories and the open issues in the newest one."*

It should call `list_services`, then `http_get` on `/user/repos` and `/repos/{owner}/{repo}/issues`. A call you haven't allowed comes back as `denied` and shows as "tried" in the rules tree.

## Gotchas

- **Header format.** Gitea expects `Authorization: token <value>`. Without the `token ` prefix every call is `401`.
- **Base URL ends in `/api/v1`.** Rules and spec paths are relative to it, so a rule is `GET /repos/**`, not `GET /api/v1/repos/**`.
- **Agents start with nothing allowed.** In testing, a fresh agent with no spec and no rules proposed the endpoints it needed with `suggest_paths`, and finished its tasks once they were allowed.

## Known limitations

- Rules match method and path only. An allowed `PATCH /repos/*/*/issues/*` can change any field of an issue, including closing it.
- The token's own scopes are the second lock. Keep them as narrow as your rules.

## Remove it

Delete the service under **Services**, then revoke the token in Gitea under **Settings > Applications**.
