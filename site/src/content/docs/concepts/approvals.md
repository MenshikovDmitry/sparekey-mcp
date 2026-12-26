---
title: Approvals
description: Ask rules hold an agent's call until you approve it, with a browser notification.
---

An **ask** rule lets the agent make a call, but only after you say yes to that one call.

## How it works

1. Set a rule to **ask**: press **Ask** on a suggested endpoint (the highlighted choice for POST, PUT, PATCH, DELETE), or click a switch in the rules tree until it shows the orange `?` (inherit → allow → ask → deny; Shift-click steps back).
2. The agent's matching call is held. Nothing is sent upstream.
3. The agent gets an `approval_url` to send you: it opens that request. The card leads with what the call does in plain words, then the exact call:
   - **Headline**: the agent's `summary` (labelled as its words), else sparekey's own reading from the API docs or the path, such as "Delete a model".
   - **The call**: method, path and query, always shown, plus the body with secrets masked (folded when long). A body over 600 characters is marked **truncated**; **Show all** shows up to 4000 bytes.
   - **Why am I asked?**: the rule, and what the rule is for.
4. Answer it. All answers go to the audit log. With a [passkey](../security/#browser-agents), every allow asks for it.

| button | allows |
|---|---|
| **Allow once** | this exact call, once |
| **Allow like this for 10 min** (menu: 10 min, 1 h) | this call, plus this agent's calls with the same method under the same rule (say `DELETE /models/*`), for the time you pick |
| **Always allow** (menu: Always) | this call, plus a rule so this method and path stop asking, for every agent |
| **Deny** | nothing |

The menu only changes the button; nothing is approved until you press it. The grey **Covers:** line under the buttons says what that choice covers.

5. The agent calls `check_approval` (it can wait up to 25 s per call), then sends the exact same call again.

## Rules of the hold

- One approval = one call. The next call asks again, unless you chose **Allow like this**.
- The rules must still be the ones the call was held under. If you changed them, **Allow like this** and **Always allow** refuse; **Allow once** still works.
- At most 20 waiting per agent, so one busy agent can't hold up the rest.
- Bound to the exact request (method, path, query, headers, body) and to the same key or app. A changed call asks again.
- The summary is not part of the request: a resent call with other words is the same approval, and the card keeps the first summary. Trust the call line, not the words.
- Unanswered after **15 min**: expires. Approved but not resent in **10 min**: lapses.
- Pending calls live in memory. A restart drops them; the agent just asks again.
- At most 50 waiting per user.
- On a key's own rules, ask narrows: the service must still allow or ask for the path. A key rule never opens a service deny.

## Allow like this

For batches, like 20 uploads in a row: one press instead of 20.

- **Covers:** one agent key or app, one service, one method, the ask rule that held the call. Other agents still ask.
- **Waiting calls** it covers are allowed too: the **Covers:** line shows **and N waiting**.
- **Ends** after the time you picked or 50 calls, whichever comes first. The timer starts when you press it; use doesn't extend it.
- **Ends early** when you change that service's or key's rules, deny any call from that agent, press **End now**, or sparekey restarts.
- **Active ones** are listed at the top of Approvals with time left and calls used.
- Notifications don't offer it: press **Review**.

## Get notified

Click your name at the top (on a phone: **More → Account**), then **Notify me in this browser**. Approvals shows a **Turn on notifications** link until you do.

- Works with the tab closed, also on Android Chrome. On iPhone, add sparekey to the Home Screen first.
- Needs https (or localhost).
- Optional: also notify on new suggestions.
- One subscription per browser, up to 10. Remove old ones on the Account page.
- Delivered by the browser's own push service (Google for Chrome, Mozilla for Firefox, Apple for Safari). The message is end-to-end encrypted; no third-party service and no webhooks.
- Keys (VAPID) are made on first start and stored sealed in the database.

### Buttons on the notification

| button | does |
|---|---|
| **Allow once** | approves this call, using this browser's sign-in, then shows "Allowed: …" with what it was |
| **Deny** | refuses this call, then shows "Denied: …" |
| **Review** | opens this request, with every answer |

- You get **Allow once** and **Deny** when the notification shows the whole call: no query, no body, path not cut off. Otherwise **Review** and **Deny**, so you never allow what you haven't seen.
- With a passkey: always **Review** and **Deny**. Allow on the page, with the passkey.
- The title says what the call does (the agent's summary, or sparekey's reading); the text shows who asked and the method and path.
- Tapping the notification itself opens the request.
- Signed out or session expired: **Allow once** and **Deny** open sparekey instead.
- Notifications stay on screen until you answer (Chrome and Edge; Firefox on Windows).
- **Send a test** (Account page) shows a test notification with a button, so you can check this browser draws them.

| browser | buttons |
|---|---|
| Chrome, Edge (desktop) | yes |
| Chrome, Edge (Android) | yes, once you expand the notification (drag it down) |
| Firefox 152+ | yes |
| Safari (macOS, iPhone) | no: a plain notification; tap it to open the request |

| setting | default | meaning |
|---|---|---|
| `SPAREKEY_PUSH` | on | `off` turns browser notifications off |
| `SPAREKEY_PUSH_SUBJECT` | the project's GitHub URL | contact the push services see; set a `mailto:` or your own URL |

## For agents

The held call returns `approval_pending` with an `approval_id`. Call `check_approval` with it (`wait` up to 25), tell the user it waits for them, and resend the identical call once it says `approved`.
