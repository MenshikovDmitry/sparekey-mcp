---
title: Home Assistant
description: Let an agent read sensor states and call chosen Home Assistant services without seeing your long-lived access token.
service: Home Assistant
auth: Bearer token (long-lived access token)
spec: none published
status: untested
---

:::caution[Untested]
Nobody has run this recipe against a real Home Assistant yet. It is built from the Home Assistant REST API documentation and how sparekey works. If you try it, please [tell us](https://github.com/MenshikovDmitry/sparekey-mcp/issues) what worked.
:::

## What you can do

- Ask about your home: "Is the garage door open? What's the temperature in the bedroom?"
- Let an agent run a few chosen actions, such as turning on a light or running a script, and nothing else.

## Before you start

1. In Home Assistant, open your **Profile > Security** and create a **long-lived access token**. Copy it once.
2. The token has your user's rights. Consider a separate, non-admin Home Assistant user for the agent.
3. Your API base URL is `https://homeassistant.example.com/api`.

## Add the service

| setting | value |
|---|---|
| Name | `home` |
| API base URL | `https://homeassistant.example.com/api` |
| Auth | **Bearer token** |
| Token | your long-lived access token |

Under **Advanced**, check **private/LAN address** if Home Assistant is on your network. Home Assistant publishes no OpenAPI spec, so the agent works from your rules and the REST API docs.

## Suggested rules

Read states:

```
GET /states            → allow
GET /states/{entity_id} → allow
```

Then allow actions one domain or one service at a time:

```
POST /services/light/turn_on   → allow
POST /services/light/turn_off  → allow
POST /services/script/*        → allow   # any script; scripts decide what runs
```

Leave `POST /services/**` denied as a whole, and deny `POST /states/**`, which lets a caller overwrite an entity's state.

## Try it

Ask your agent: *"Which lights are on right now?"* It should read `GET /states` and use `pick` to keep only lights.

## Gotchas

- **Rules can't limit entities.** `POST /services/light/turn_on` takes the entity in the body, so it works on every light. Use a script per action if you need to limit it to one device: allow `POST /services/script/garden_lights` only.
- **`/states` is big.** A home with many entities returns a large list. sparekey cuts it to fit and hands the agent a handle for the rest.
- **Locks, alarms and covers.** Think twice before allowing services that open doors or disarm alarms.

## Known limitations

- The REST API has no per-token scopes. The Home Assistant user's rights and sparekey's rules are the only locks.
- The WebSocket API isn't supported. sparekey proxies HTTP calls only.

## Remove it

Delete the service under **Services**, then delete the token under **Profile > Security** in Home Assistant.
