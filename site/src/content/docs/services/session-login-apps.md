---
title: qBittorrent, Pi-hole, Portainer, Jellyfin
description: Apps with only a username and password. sparekey logs in and keeps the session.
service: qBittorrent, Pi-hole v6, Portainer, Jellyfin
auth: Log in with username and password (session login)
spec: optional; import the app's own OpenAPI file where it has one
tested: local containers with sparekey 0.3, 2026-12-16 (app versions not recorded)
logos: [qbittorrent, pihole, portainer, jellyfin]
status: tested
---

- Auth: **Log in with username and password**.
- sparekey logs in, keeps the session in memory, re-logs in when it expires.
- The agent sees neither password nor session.
- Portainer and Jellyfin also have API tokens. Prefer those.

## Settings

Tested, including re-login after the session was revoked:

| app | Login | Session from | Send it as |
|---|---|---|---|
| qBittorrent | `POST /api/v2/auth/login`, form `username={{username}}&password={{password}}` | cookie `SID` (`QBT_SID_<port>` in recent versions) | same cookie; log in again on `403` |
| Pi-hole v6 | `POST /api/auth`, JSON `{"password":"{{password}}"}` | JSON `session.sid` | header `X-FTL-SID` |
| Portainer | `POST /api/auth`, JSON `{"username":"{{username}}","password":"{{password}}"}` | JSON `jwt` | `Authorization: Bearer {{token}}`; log in again after 28000 s |
| Jellyfin | `POST /Users/AuthenticateByName`, JSON `{"Username":"{{username}}","Pw":"{{password}}"}` | JSON `AccessToken` | `Authorization: MediaBrowser Client="sparekey", Device="sparekey", DeviceId="sparekey-1", Version="1.0", Token="{{token}}"` |

Jellyfin login header: `Authorization: MediaBrowser Client="sparekey", Device="sparekey", DeviceId="sparekey-1", Version="1.0"`.

## Add the service

1. Base URL, e.g. `https://pihole.example.com`.
2. Fill **Login path**, **Login request**, **Login body**, **Session from**, **Send it as**, **Log in again** from the table.
3. Username and password of a **dedicated, low-rights account**.

## Suggested rules

Starting points from each app's API docs (not tested):

| app | read-only rules |
|---|---|
| qBittorrent | `GET /api/v2/torrents/info`, `GET /api/v2/transfer/info` |
| Pi-hole v6 | `GET /api/stats/**`, `GET /api/history/**` |
| Portainer | `GET /api/endpoints/**`, `GET /api/stacks/**` |
| Jellyfin | `GET /Items/**`, `GET /Sessions` |

## Gotchas

- The login path is **always denied** to agents. It can't double as a normal API path.
- Re-login is on `401` by default. qBittorrent needs `403`; Portainer a fixed lifetime.
- Check qBittorrent's cookie name in its `Set-Cookie`.

## Known limitations

- Anyone controlling the sparekey host can read the password.

## Remove it

Delete the service, then change the password or remove the account.
