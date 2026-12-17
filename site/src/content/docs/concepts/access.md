---
title: Names and expiry
description: Rename agent keys and connected apps, and set when credentials and access end.
---

## Keys and apps

**Access** lists every agent key and connected app.

- Each sign-in is its own row: three Claudes = three apps, each with its own services and expiry.
- **Edit → Rename**. The audit log shows the new name for old rows too.
- Empty name on an app = the name it signed in with.
- Known apps get an icon (Claude, Cursor, Gemini, Perplexity, Windsurf, Cline), others a letter. The icon is a label only; nothing trusts it.

## Expiry

Optional, off by default. Pick a day; access ends at the end of it (your time zone).

| what | where | when it ends |
|---|---|---|
| a service's credential | service page → **Credential and connection** | sparekey stops using it; calls fail with a clear error |
| an agent key | **Create key** or **Access → Edit** | the key is refused (401) |
| a connected app | **Access → Edit** | its tokens are refused; it can't refresh |

- A chip warns 7 days ahead.
- Refused sign-ins are logged (at most once an hour per key or app).
- Change or clear the date any time.

:::caution
Expiring a credential in sparekey does **not** revoke it at the API. Revoke it there too.
:::
