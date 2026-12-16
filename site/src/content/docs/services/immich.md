---
title: Immich
description: Let an agent search your Immich library and manage albums without seeing your photos or your API key.
service: Immich
auth: API key in a header (x-api-key)
spec: Immich publishes an OpenAPI spec; see the Immich developer docs
status: untested
---

:::caution[Untested]
Nobody has run this recipe against a real Immich server yet. It is built from Immich's API documentation and how sparekey works. If you try it, please [tell us](https://github.com/MenshikovDmitry/sparekey-mcp/issues) what worked.
:::

## What you can do

- Search your library: "Find photos from the beach in March and put them in an album called *Holiday*."
- Read metadata: dates, places, people's names, album lists.
- **Not** see the photos themselves, if you deny the endpoints that return images. That is the point of this recipe.

## Before you start

1. In Immich, open **Account Settings > API Keys** and create a key.
2. Immich lets you pick permissions per key. Give it only what the agent needs, for example `asset.read` and `album.read`, plus the album permissions for any changes you want. Leave out `asset.download`, and any permission that returns thumbnails or previews (`asset.view` in recent versions; check the list in your version).
3. Your API base URL is `https://immich.example.com/api`.

The key's permissions and sparekey's rules are two separate locks. Set both.

## Add the service

| setting | value |
|---|---|
| Name | `immich` |
| API base URL | `https://immich.example.com/api` |
| Auth | **API key in a header** |
| Header name | `x-api-key` |
| Token | your Immich API key |

Import Immich's OpenAPI spec under **API spec** so the agent can find search and album endpoints. Check the Immich developer docs for where your version publishes it.

## Suggested rules

Allow search, metadata and albums:

```
POST /search/**           → allow
GET  /assets/{id}         → allow
GET  /albums/**           → allow
POST /albums              → allow   # create albums
PUT  /albums/{id}/assets  → allow   # add photos to an album
```

Deny everything that returns image or video bytes, or shares them:

```
GET  /assets/{id}/thumbnail       → deny
GET  /assets/{id}/original        → deny
GET  /assets/{id}/video/playback  → deny
POST /download/**                 → deny
GET  /people/{id}/thumbnail       → deny
POST /shared-links                → deny
```

Deny rules are explicit on purpose: a later broad allow such as `GET /assets/**` won't open them, because the more specific rule wins.

## Gotchas

- **Metadata still describes your photos.** Places, dates, people's names and smart-search results say a lot about a picture without the picture. Decide whether that is acceptable before you allow search.
- **Images come back as images.** sparekey passes image answers to the agent so it can see them. If an image endpoint is allowed, the agent sees the photo.
- **Paths move between versions.** Immich's API changes often. Check the paths against your version's spec.

## Known limitations

- Rules match method and path, not the body. An allowed `POST /search/**` runs any search the agent sends.

## Remove it

Delete the service under **Services**, then delete the API key in Immich under **Account Settings > API Keys**.
