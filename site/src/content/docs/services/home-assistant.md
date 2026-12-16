---
title: Home Assistant
description: Agent reads states and calls chosen services, without your long-lived token.
service: Home Assistant
auth: Bearer token (long-lived access token)
spec: none published
logos: [homeassistant]
status: untested
---

:::caution[Untested]
Built from the Home Assistant REST API docs. Not yet run. [Tell us](https://github.com/MenshikovDmitry/sparekey-mcp/issues) if you try it.
:::

## What you can do

- *"Is the garage door open?"*
- Run a few chosen actions, nothing else.

## Before you start

- **Profile > Security** > long-lived access token.
- Consider a separate non-admin user for the agent.

## Add the service

| setting | value |
|---|---|
| API base URL | `https://homeassistant.example.com/api` |
| Auth | **Bearer token** |

## Suggested rules

```
GET  /states                    → allow
GET  /states/{entity_id}        → allow
POST /services/light/turn_on    → allow
POST /services/light/turn_off   → allow
POST /services/script/*         → allow   # scripts decide what runs
```

Keep `POST /services/**` and `POST /states/**` denied.

## Gotchas

- Rules can't limit entities (they're in the body). One script per action limits it to one device.
- `/states` is big. sparekey cuts it and gives a handle.
- Think twice about locks, alarms, covers.

## Known limitations

- No per-token scopes in Home Assistant.
- REST only, no WebSocket API.

## Remove it

Delete the service, then the token under **Profile > Security**.
