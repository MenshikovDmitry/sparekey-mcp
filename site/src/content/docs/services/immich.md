---
title: Immich
description: Agent searches your library and manages albums, without seeing the photos.
service: Immich
auth: API key in a header (x-api-key)
spec: published by Immich; see the Immich developer docs
logos: [immich]
status: untested
---

:::caution[Untested]
Built from Immich's API docs. Not yet run. [Tell us](https://github.com/MenshikovDmitry/sparekey-mcp/issues) if you try it.
:::

## What you can do

- Search, read metadata, build albums.
- **Not** see photos, if you deny the image endpoints.

## Before you start

- **Account Settings > API Keys** > new key.
- Permissions: `asset.read`, `album.read`, plus album permissions you want to change.
- Leave out `asset.download` and thumbnail/preview permissions (`asset.view` in recent versions; check yours).

Two locks: key permissions + sparekey rules.

## Add the service

| setting | value |
|---|---|
| API base URL | `https://immich.example.com/api` |
| Auth | **API key in a header** |
| Header name | `x-api-key` |

Import Immich's OpenAPI spec under **API spec**.

Immich on your LAN? See [Apps on your LAN](../any-api/#apps-on-your-lan).

## Suggested rules

```
POST /search/**                   → allow
GET  /assets/{id}                 → allow
GET  /albums/**                   → allow
POST /albums                      → allow
PUT  /albums/{id}/assets          → allow

GET  /assets/{id}/thumbnail       → deny
GET  /assets/{id}/original        → deny
GET  /assets/{id}/video/playback  → deny
POST /download/**                 → deny
GET  /people/{id}/thumbnail       → deny
POST /shared-links                → deny
```

These denies still win if you also allow `GET /assets/**`: the more specific rule wins, whatever the order.

## Gotchas

- **Metadata still tells a lot:** places, dates, names, smart search.
- An allowed image endpoint = the agent sees the photo.
- Immich paths change often. Check your version's spec.

## Known limitations

- An allowed `POST /search/**` runs any search.

## Remove it

Delete the service, then the key in **Account Settings > API Keys**.
