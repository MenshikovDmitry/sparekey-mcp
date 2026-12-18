---
title: Manyfold
description: Agent browses and uploads 3D models in Manyfold, with OAuth2 credentials it never sees.
service: Manyfold
auth: OAuth2 client ID and secret (client credentials)
spec: none on the server; app/api/v0/openapi.json in the Manyfold source
tested: Manyfold 0.154.4 with sparekey 0.4.0, 2026-12-16; reads, uploads, new models, collections and deletes again with sparekey 0.5.1, 2026-12-17
status: tested
---

## What you can do

- Browse models, collections and creators, and see previews.
- Upload a file without it passing through the chat, as a new model or into an existing one.
- Create and rename collections; edit a model's name, description and tags.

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
GET    /models/**                 → allow
GET    /collections/**            → allow
GET    /creators/**               → allow
POST   /upload                    → allow   # uploads
PATCH  /upload/{id}               → allow   # uploads
POST   /models                    → allow   # new model from an upload
POST   /models/{id}/model_files   → allow   # add a file to a model
PATCH  /models/{id}               → allow   # name, description, tags
POST   /collections               → allow
PATCH  /collections/{id}          → allow
DELETE /**                        → ask
```

Use `GET /models/**`, not `GET /models/{id}/raw/{filename}`: files often sit in subfolders (`/raw/files/x.stl`, `/raw/images/x.png`), and `{filename}` matches one segment only.

## Try it

*"Show my newest Manyfold models and the first one's preview."*

Upload flow:

1. `upload_url` > `curl -T file.stl <url>` > file id `f_...`. One link takes up to 50 files.
2. `POST /upload` with headers `Tus-Resumable: 1.0.0`, `Upload-Length: <bytes>`, `Upload-Metadata: filename <base64>,filetype <base64>` > `201` and a `Location`.
3. `PATCH /upload/{id}` with headers `Tus-Resumable: 1.0.0`, `Upload-Offset: 0`, `Content-Type: application/offset+octet-stream` and `body_file: f_...` > `204`.
4. New model: `POST /models` with `{"name": "...", "files": [{"id": "<Location>", "name": "x.stl", "type": "model/stl", "size": 441}]}` > `201` and the model's `Location`.
   Existing model: `POST /models/{id}/model_files` with the same `files` list.

The `id` is the whole `Location` URL from step 2, even when it shows Manyfold's internal host.

A raw file comes back as a file id (`f_...`), kept 30 minutes. Pass it as `body_file` to send it on.

## Gotchas

- **No `Accept` header → HTML page with `200`.** Set it in **Default headers**. JSON writes also need the header `Content-Type: application/vnd.manyfold.v0+json`; with plain `application/json` Manyfold answers `400`.
- `updateContentUrl ?sig=` (1 h write access) is redacted.
- `isPartOf` (put a model in a collection) in `POST /models` or `PATCH /models/{id}` → `500`, as an object or a list. Create the model without it, then add it to the collection in the Manyfold UI.
- A `500` on `POST` says `retryable: true`. List the models before you retry: in our test the failed call created nothing, but check.

## Known limitations

- `PUT /models/{id}/raw/{file}` → `422`. Manyfold reads the request format from the file's extension (`.stl`), so it doesn't see an API call and asks for a browser form token. Upload a new file and delete the old one instead.
- `POST /models` works (an earlier note here said `500`); only `isPartOf` breaks it.
- No resumable uploads yet (`HEAD`/`OPTIONS` not passed).

## Remove it

Delete the service, then the application in **Settings > API**.
