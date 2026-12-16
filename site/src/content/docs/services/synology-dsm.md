---
title: Synology DSM
description: Connect a Synology NAS through a dedicated read-only DSM user, because path rules can't tell DSM's reads from its deletes.
service: Synology DSM
auth: Log in with username and password (session login)
spec: none
status: untested
---

:::caution[Untested]
Nobody has run this recipe against a real NAS yet. It is built from Synology's API documentation and how sparekey works. If you try it, please [tell us](https://github.com/MenshikovDmitry/sparekey-mcp/issues) what worked.
:::

## Read this first

Almost every DSM API call goes to **one path**, `/webapi/entry.cgi`, and the action is in the query: `?api=SYNO.FileStation.List&method=list` and `?api=SYNO.FileStation.Delete&method=start` hit the same path.

sparekey's rules match the method and path only. So **rules can't separate reading files from deleting them on DSM.** Allowing `GET /webapi/entry.cgi` allows everything that user can do.

The lock that works is the DSM account itself: make a **dedicated DSM user with read-only rights**, and let sparekey log in as that user.

## What you can do

- Ask what's on the NAS: "Which folders in `media` changed this week?"
- Ask about storage and health, if the user may see them.

## Before you start

1. In DSM, open **Control Panel > User & Group** and create a user, for example `sparekey-read`.
2. Leave it out of the `administrators` group.
3. Under **Permissions**, give it **Read only** on the shared folders the agent may see, and **No access** on the rest.
4. Under **Applications**, allow only what it needs, such as File Station.
5. Leave two-factor sign-in off for this user only. sparekey can't answer a 2FA prompt. A strong, unique password matters more here.

## Add the service

| setting | value |
|---|---|
| Name | `nas` |
| API base URL | `https://nas.example.com:5001` (port 5000 for plain http) |
| Auth | **Log in with username and password** |
| Login path | `/webapi/auth.cgi` |
| Login request | `POST`, form body |
| Login body | `api=SYNO.API.Auth&version=3&method=login&account={{username}}&passwd={{password}}&format=cookie` |
| Session from | cookie `id` (check what your DSM sends) |
| Send it as | cookie of the same name |

Under **Advanced**, check **private/LAN address** for a NAS on your network.

## Suggested rules

```
GET /webapi/entry.cgi → allow
GET /webapi/query.cgi → allow
```

Remember: this allows whatever the DSM user can do. The user's permissions are the real limit.

## Gotchas

- **Log in at `/webapi/auth.cgi`, not `/webapi/entry.cgi`.** sparekey always denies the login path to agents. If you set the login path to `entry.cgi`, every API call would be denied too. DSM accepts the login on `auth.cgi`.
- **`format=cookie`** makes DSM return the session as a cookie. With `format=sid` it comes back in the JSON instead, as `data.sid`, and you'd send it as the `_sid` query parameter.
- **Self-signed certificate.** If your NAS uses its own certificate, paste its CA under **Advanced > Private CA**.

## Known limitations

- Rules can't limit DSM actions, only paths. A future sparekey version may match query parameters; until then, the DSM user is the only lock.
- No API spec: the agent learns the API names from Synology's documentation.

## Remove it

Delete the service under **Services**, then disable or delete the DSM user.
