---
title: Synology DSM
description: Use a dedicated read-only DSM user. Path rules can't tell DSM's reads from its deletes.
service: Synology DSM
auth: Log in with username and password (session login)
spec: none
status: untested
---

:::caution[Untested]
Built from Synology's API docs. Not yet run. [Tell us](https://github.com/MenshikovDmitry/sparekey-mcp/issues) if you try it.
:::

## Read this first

- Nearly every call is `/webapi/entry.cgi?api=...&method=...`.
- List and delete hit the **same path**. Rules can't separate them.
- **The DSM user's permissions are the real lock.**

## Before you start

**Control Panel > User & Group** > new user, e.g. `sparekey-read`:

- Not in `administrators`.
- **Permissions:** Read only on chosen folders, No access elsewhere.
- **Applications:** only what it needs (e.g. File Station).
- 2FA off for this user (sparekey can't answer it). Strong, unique password.

## Add the service

| setting | value |
|---|---|
| API base URL | `https://nas.example.com:5001` (5000 for http) |
| Auth | **Log in with username and password** |
| Login path | `/webapi/auth.cgi` |
| Login request | `POST`, form |
| Login body | `api=SYNO.API.Auth&version=3&method=login&account={{username}}&passwd={{password}}&format=cookie` |
| Session from | cookie `id` (check yours) |
| Send it as | same cookie |

Self-signed cert? Paste the CA under **Advanced > Private CA**.

## Suggested rules

Pick APIs with query conditions:

```
GET /webapi/query.cgi → allow
GET /webapi/entry.cgi?api=SYNO.FileStation.List&method=* → allow
GET /webapi/entry.cgi?api=SYNO.FileStation.Delete&method=* → ask
```

Anything else on `entry.cgi` stays denied. `GET /webapi/entry.cgi → allow` alone allows whatever the DSM user can do.

## Gotchas

- **Log in at `auth.cgi`, not `entry.cgi`.** The login path is always denied to agents; on `entry.cgi` it would block every call.
- `format=sid` instead: session in `data.sid`, sent as the `_sid` query param.

- Agents must send `api` and `method` in `query`. A body or form field with a checked name is refused.

## Remove it

Delete the service, then disable the DSM user.
