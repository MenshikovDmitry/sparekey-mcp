---
title: Manyfold
description: Agent browses and uploads 3D models in Manyfold, with OAuth2 credentials it never sees.
service: Manyfold
auth: OAuth2 client ID and secret (client credentials)
spec: none on the server; app/api/v0/openapi.json in the Manyfold source
tested: Manyfold 0.154.4 with sparekey 0.4.0, 2026-12-16
status: tested
---

## What you can do

- Browse models and see previews.
- Upload a file without it passing through the chat.

## Before you start

- Manyfold 0.107+ > **Settings > API** > new application.
- Scopes: `read`; add `write upload` for uploads. The owner needs upload rights.

## Add the service

| setting | value |
|---|---|
| API base URL | `https://manyfold.example.com` |
| Auth | **OAuth2 client ID and secret** |
| Token URL | `https://manyfold.example.com/oauth/token` |
| Scope | `read` (or `read write upload`) |
| Default headers (**Advanced**) | `Accept: application/vnd.manyfold.v0+json` |

sparekey gets and renews the access token itself.

## Suggested rules

```
GET   /models/**                 → allow
GET   /collections/**            → allow
GET   /creators/**               → allow
POST  /upload                    → allow   # uploads
PATCH /upload/{id}               → allow   # uploads
POST  /models/{id}/model_files   → allow   # uploads
```

## Try it

*"Show my newest Manyfold models and the first one's preview."*

Upload flow:

1. `upload_url` > `curl -T file.stl <url>` > file id.
2. `POST /upload` (tus) > `Location`.
3. `PATCH /upload/{id}` with `body_file`.
4. `POST /models/{id}/model_files` with the `Location` as file id.

## Gotchas

- **No `Accept` header → HTML page with `200`.** Set it in **Default headers**.
- `updateContentUrl ?sig=` (1 h write access) is redacted.

## Known limitations

- `PUT /models/{id}/raw/{file}` → `422`, `POST /models` → `500`. Manyfold bugs; use the upload flow.
- No resumable uploads yet (`HEAD`/`OPTIONS` not passed).

## Remove it

Delete the service, then the application in **Settings > API**.
