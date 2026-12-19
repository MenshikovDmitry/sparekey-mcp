---
title: Gitea
description: Agent reads repos, issues and pull requests on your Gitea, without your token.
service: Gitea
auth: API key in a header (Authorization, prefix "token ")
spec: https://gitea.example.com/swagger.v1.json
tested: Gitea 1.25 with sparekey 0.1.0, 2026-12-15; reads again with sparekey 0.5.1, 2026-12-17
logos: [gitea]
status: tested
---

## What you can do

- Ask about repos, issues, PRs, releases.
- Triage issues (label, comment, close) if you allow those writes.

## Before you start

- Gitea > **Settings > Applications** > new access token.
- Scopes: **read** on repository and issue. **write** only where needed.

## Add the service

| setting | value |
|---|---|
| API base URL | `https://gitea.example.com/api/v1` |
| Auth | **API key in a header** |
| Header name | `Authorization` |
| value prefix | `token ` (with the space) |

Optional: **API spec** > import `https://gitea.example.com/swagger.v1.json`.

## Suggested rules

```
GET  /repos/**                       → allow
GET  /user                           → allow
GET  /user/repos                     → allow
POST /repos/*/*/issues/*/comments    → allow   # only if it may comment
POST /repos/*/*/issues/*/labels      → allow   # only if it may label
PATCH /repos/*/*/issues/*            → allow   # only if it may close or edit
```

Keep `/admin/**`, `POST /user/repos` and all `DELETE` denied.

## Try it

*"List my Gitea repos and the open issues in the newest one."*

## Gotchas

- No `token ` prefix → every call `401`.
- Paths are relative to `/api/v1`: write `GET /repos/**`, not `/api/v1/repos/**`.
- A non-admin user for the agent (as in our test) keeps `/admin/**` closed by Gitea itself, whatever the rules say.
- Long lists, such as commits, come back as an outline with a handle. Read on with `select` (`0:20`) rather than raising `max_chars`. The total count is in the paging line.
- No spec, no rules? Fine. In our test a fresh agent found every endpoint it needed with `suggest_paths`.

## Known limitations

- `PATCH /repos/*/*/issues/*` can change any field, including closing.

## Remove it

Delete the service, then revoke the token in Gitea.
