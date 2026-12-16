---
title: Approvals
description: Ask rules hold an agent's call until you approve it, with a browser notification.
---

An **ask** rule lets the agent make a call, but only after you say yes to that one call.

## How it works

1. Set a rule to **ask**: click a toggle in the rules tree until it shows `?` (inherit → allow → ask → deny).
2. The agent's matching call is held. Nothing is sent upstream.
3. You see it under **Approvals**: method, path, service, agent, query and a body preview with secrets masked.
4. **Approve** or **Deny**. Both go to the audit log.
5. The agent calls `check_approval` (it can wait up to 25 s per call), then sends the exact same call again.

## Rules of the hold

- One approval = one call. The next call asks again.
- Bound to the exact request (method, path, query, headers, body) and to the same key or app. A changed call asks again.
- Unanswered after **15 min**: expires. Approved but not resent in **10 min**: lapses.
- Pending calls live in memory. A restart drops them; the agent just asks again.
- At most 50 waiting per user.
- On a key's own rules, ask narrows: the service must still allow or ask for the path. A key rule never opens a service deny.

## Get notified

**Approvals → Notify me in this browser**.

- Works with the tab closed, also on Android Chrome. On iPhone, add sparekey to the Home Screen first.
- Needs https (or localhost).
- Optional: also notify on new suggestions.
- One subscription per browser, up to 10. Remove old ones on the same page.
- Delivered by the browser's own push service (Google for Chrome, Mozilla for Firefox, Apple for Safari). The message is end-to-end encrypted; no third-party service and no webhooks.
- Keys (VAPID) are made on first start and stored sealed in the database.

| setting | default | meaning |
|---|---|---|
| `SPAREKEY_PUSH` | on | `off` turns browser notifications off |
| `SPAREKEY_PUSH_SUBJECT` | the project's GitHub URL | contact the push services see; set a `mailto:` or your own URL |

## For agents

The held call returns `approval_pending` with an `approval_id`. Call `check_approval` with it (`wait` up to 25), tell the user it waits for them, and resend the identical call once it says `approved`.
