---
title: qBittorrent, Pi-hole, Portainer, Jellyfin
description: Apps that only take a username and password. sparekey logs in for the agent and keeps the session to itself.
service: qBittorrent, Pi-hole v6, Portainer, Jellyfin
auth: Log in with username and password (session login)
spec: optional; import the app's own OpenAPI file where it has one
tested: local containers with sparekey 0.3, 2026-12-16 (app versions not recorded)
status: tested
---

Some apps have no API token, only a login. For these, pick **Log in with username and password** as the auth type. sparekey sends the login request, keeps the session in memory, sends it on every call and logs in again when it expires. The agent never sees the password or the session.

Prefer an API token where the app has one: Portainer and Jellyfin do. A session login holds the account's password.

## Settings that work

These were checked against local containers, including logging in again after the session was revoked. Adjust them for your version.

| app | Login | Session from | Send it as |
|---|---|---|---|
| qBittorrent | `POST /api/v2/auth/login`, form `username={{username}}&password={{password}}` | cookie `SID` (`QBT_SID_<port>` in recent versions) | cookie of the same name; log in again on `403` |
| Pi-hole v6 | `POST /api/auth`, JSON `{"password":"{{password}}"}` | JSON `session.sid` | header `X-FTL-SID` |
| Portainer | `POST /api/auth`, JSON `{"username":"{{username}}","password":"{{password}}"}` | JSON `jwt` | header `Authorization: Bearer {{token}}`; log in again after 28000 s |
| Jellyfin | `POST /Users/AuthenticateByName`, JSON `{"Username":"{{username}}","Pw":"{{password}}"}` | JSON `AccessToken` | header `Authorization: MediaBrowser Client="sparekey", Device="sparekey", DeviceId="sparekey-1", Version="1.0", Token="{{token}}"` |

Jellyfin also needs a login header: `Authorization: MediaBrowser Client="sparekey", Device="sparekey", DeviceId="sparekey-1", Version="1.0"`.

## Add the service

1. Under **Services**, add the app with its base URL, for example `https://pihole.example.com`.
2. Pick **Log in with username and password**, then fill **Login path**, **Login request**, **Login body**, **Session from**, **Send it as** and **Log in again** from the table.
3. Enter the username and password.
4. Tick **private/LAN address** for an app on your network. Click **Save and check**.

Use a dedicated account with the least rights the app allows, not your admin login.

## Suggested rules

The logins above were tested. These rules are starting points taken from each app's API docs, so check the paths against your version. Start read-only, for example:

| app | rules |
|---|---|
| qBittorrent | `GET /api/v2/torrents/info → allow`, `GET /api/v2/transfer/info → allow` |
| Pi-hole v6 | `GET /api/stats/** → allow`, `GET /api/history/** → allow` |
| Portainer | `GET /api/endpoints/** → allow`, `GET /api/stacks/** → allow` |
| Jellyfin | `GET /Items/** → allow`, `GET /Sessions → allow` |

## Gotchas

- **The login path is always denied to agents,** whatever the rules say, so an agent can't log in as you with other details. That also means the login path can't be one the agent needs for normal calls.
- **Session lifetime.** sparekey logs in again on `401` by default. Set the status (qBittorrent answers `403`) or a fixed lifetime (Portainer) where the app differs.
- **qBittorrent's cookie name** changed to `QBT_SID_<port>` in recent versions. Check the `Set-Cookie` your version sends.

## Known limitations

- Rules match method and path only. On qBittorrent, actions such as delete are separate paths, so rules can tell them apart. Check this for any other app before you allow writes.
- The password is stored encrypted like a token. Anyone who controls the sparekey host can still read it.

## Remove it

Delete the service under **Services**, then change the account's password or remove the account in the app.
