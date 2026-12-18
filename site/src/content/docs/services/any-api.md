---
title: Any other API
description: Add an API with no recipe, and write a recipe for it.
---

No recipe or spec needed.

## Easiest: let the agent propose it

1. Tell the agent the app. It reads the API docs and calls `suggest_service`.
2. **Services** > review > paste the secret > **Save and check**.

## Or add it yourself

| the docs say | pick in **Auth** |
|---|---|
| `Authorization: Bearer <token>` | **Bearer token** |
| `X-Api-Key: <key>` or `Authorization: token <key>` | **API key in a header** |
| `?api_key=<key>` | **API key in the URL** |
| username + password, or key as password | **Username and password (HTTP basic)** |
| client ID + secret | **OAuth2 client ID and secret** |
| a GitHub App | **GitHub App (installation token)** ([recipe](../github-app/)) |
| only a login form | **Log in with username and password** ([examples](../session-login-apps/)) |

- **Base URL:** the common prefix. Rules are relative to it.
- **API spec:** optional; **Save and check** often finds it.
- **Rules:** start with **Presets > Read-only (GET)** above the rules tree. [Rule syntax](../../concepts/how-it-works/#rules).

## Apps on your LAN

sparekey runs in a container, so `localhost` there is sparekey itself (and loopback is blocked anyway).

| app runs | base URL |
|---|---|
| on another machine on your LAN | its LAN IP, e.g. `http://192.168.1.20:2283/api` |
| on the same Docker host | the host's LAN IP, or the app's container name if both share a Docker network |

- **Advanced > private/LAN address**: needed for LAN IPs. Ticked from the URL.
- **Advanced > allow plain http**: only if the app has no https.

## Before allowing writes

- **Action in the path?** If not (DSM, GraphQL), limit the app account instead.
- **Token scopes?** Use the narrowest.
- **Signed links in answers?** Common ones are redacted; check for others.

## Write a recipe

File: `site/src/content/docs/services/<app>.md`. Sections:

1. What you can do
2. Before you start
3. Add the service
4. Suggested rules
5. Try it
6. Gotchas
7. Known limitations
8. Remove it

Bullets and tables, not paragraphs. `status: tested` and a `tested:` line only after a real run. Placeholder hosts only.
