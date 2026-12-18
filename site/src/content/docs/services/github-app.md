---
title: GitHub (App)
description: Agent works on the repos a GitHub App is installed on, with short-lived installation tokens.
service: GitHub App
auth: GitHub App (app ID, installation ID, private key)
spec: https://raw.githubusercontent.com/github/rest-api-description/main/descriptions/api.github.com/api.github.com.json
logos: [github]
status: untested
---

## Why an App

- Tokens last an hour and are made per call batch. Nothing long-lived goes to the agent, and no personal token to rotate.
- The App only sees the repos it's installed on, with the permissions you gave it.
- Actions show as the App (`yourapp[bot]`), not as you.

## Before you start

- GitHub > **Settings > Developer settings > GitHub Apps > New GitHub App**.
- Webhook: off. Permissions: only what the agent needs (e.g. **Contents** and **Pull requests**: read).
- **Generate a private key**: a `.pem` file downloads.
- **Install App** on the repos you want. The installation ID is the number at the end of the installation's settings URL.

## Add the service

| setting | value |
|---|---|
| API base URL | `https://api.github.com` (Enterprise: `https://github.example.com/api/v3`) |
| Auth | **GitHub App (installation token)** |
| App ID | from the App's settings page |
| Installation ID | from the installation URL |
| Private key | paste the whole `.pem` |

Default header (optional): `Accept: application/vnd.github+json`.

## Suggested rules

```
GET  /repos/**   → allow
POST /repos/*/*/pulls   → ask
```

## Gotchas

- 404 on the first call: wrong installation ID, or the App isn't installed. On Enterprise, check the `/api/v3` base URL.
- 401: wrong App ID or private key.
- sparekey renews the token itself, a minute before it expires.
