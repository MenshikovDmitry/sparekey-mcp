---
title: Manyfold
description: Let an agent browse and upload 3D models in Manyfold with OAuth2 client credentials it never sees.
service: Manyfold
auth: OAuth2 client ID and secret (client credentials)
spec: none published by the server; the Manyfold source has app/api/v0/openapi.json
tested: Manyfold 0.154.4 with sparekey 0.4.0, 2026-12-16
status: tested
---

## What you can do

- Ask about your library: "Which models are tagged `planter`?" The agent can also see preview images.
- Let an agent upload a model file it made or downloaded, without the file passing through the chat.
- Keep deletes and settings out of reach.

## Before you start

1. You need Manyfold 0.107 or later, which added OAuth2 client credentials.
2. In Manyfold, open **Settings > API** and create an application. Copy the client ID and secret.
3. Pick the scopes you need: `read` for browsing, plus `write` and `upload` for uploads. The user that owns the application needs upload rights for uploads to work.

## Add the service

| setting | value |
|---|---|
| Name | `manyfold` |
| API base URL | `https://manyfold.example.com` |
| Auth | **OAuth2 client ID and secret** |
| Token URL | `https://manyfold.example.com/oauth/token` |
| Scope | `read` (or `read write upload`) |
| Client ID, Client secret | from **Settings > API** |
| Default headers (Advanced) | `Accept: application/vnd.manyfold.v0+json` |

Click **Save and check**. sparekey swaps the ID and secret for an access token, keeps that token in memory and renews it by itself.

## Suggested rules

Browsing:

```
GET /models/**      → allow
GET /collections/** → allow
GET /creators/**    → allow
```

Uploads add three more:

```
POST  /upload                    → allow
PATCH /upload/{id}               → allow
POST  /models/{id}/model_files   → allow
```

## Try it

Ask your agent: *"List my newest Manyfold models and show me the preview of the first one."*

To upload, an agent with a shell asks `upload_url` for a one-time link, sends the file with `curl -T`, then:

1. `POST /upload` starts an upload (tus protocol) and returns a `Location`.
2. `PATCH /upload/{id}` with `body_file` sends the file from sparekey, so the bytes never reach the model.
3. `POST /models/{id}/model_files` attaches it, with the upload's `Location` as the file id.

## Gotchas

- **Set the `Accept` header.** Without `Accept: application/vnd.manyfold.v0+json`, Manyfold answers API calls with its HTML web page and status `200`. Add it under **Default headers** so the agent doesn't have to.
- **Signed URLs are hidden.** Answers can include an `updateContentUrl` with a `?sig=` that grants an hour of write access. sparekey replaces the signature with `[REDACTED]`, so the agent can only change content through your rules.
- **No spec on the server.** Manyfold doesn't serve its OpenAPI file. The agent works from your rules and `suggest_paths`, or you can import `app/api/v0/openapi.json` from the Manyfold source.

## Known limitations

- `PUT /models/{id}/raw/{file}` fails with `422` for API clients, and `POST /models` fails with `500`, in the version tested. Both are Manyfold issues. Use the upload flow above.
- Resuming a broken upload needs `HEAD` and `OPTIONS` on `/upload/{id}`, which sparekey doesn't pass yet. A failed upload starts again from the beginning.

## Remove it

Delete the service under **Services**, then delete the application in Manyfold under **Settings > API**.
