---
title: For AI agents
description: You are an AI agent setting sparekey up for your user. Read this first, then do the work yourself.
---

Your user may not be technical and won't read docs. You do the setup. They do three things:

1. **Sign in** to sparekey in their browser.
2. **Add sparekey to you.** You tell them exactly where to click.
3. **Paste each app's key and press Allow** on the page you link.

## Never ask them to

- add a service, endpoint or rule in sparekey. You propose it; they approve it.
- paste a key, token or password into the chat.
- read these docs or choose settings.

They still can add services and rules by hand if they want to. It's just never your plan.

## 1. Find their sparekey

- Ask: *"What's the address of your sparekey, the page you sign in at?"*
- Fetch `<that address>/setup.json`. Its `mcp_url` is what you connect to.
- No `setup.json`? Ask them to open **Access > + Connect** in sparekey, pick an app, and send you the MCP URL shown there. It is not a secret.
- They sign in with the account whoever installed sparekey gave them. Never ask for that password.
- `auth.oauth: false` means apps can't sign in yet: only agent keys work. If you run in claude.ai, ChatGPT or a phone app, tell them whoever runs sparekey has to turn on app sign-in ([Connect Claude](../claude/)). A local agent (Claude Code, Codex, Cursor) can use an agent key now.
- No sparekey at all? Someone has to run it first: [Quick start](../../start/quick-start/).

## 2. Connect yourself

Give them the steps for the app they are talking to you in, one at a time:

| you run in | tell them |
|---|---|
| claude.ai, Claude Desktop, Claude mobile | On the web or Desktop: **Customize > Connectors > Add custom connector**. Name `sparekey`, paste the MCP URL, **Connect**. Sign in, press **Allow**. Then open a new chat, or turn sparekey on in this chat's tools menu. |
| ChatGPT | **Plugins > + > Add custom MCP server**. Paste the URL, pick **OAuth**, sign in, press **Allow**. |
| Claude Code | Run `claude mcp add --transport http sparekey <mcp_url>` yourself, then ask them to type `/mcp` and sign in. |
| anything else | `setup.json` lists each client's exact steps under `clients`. |

- On the **Allow** page, **Services I add later** must stay ticked, or the apps you add later stay hidden from you.
- Then call `list_services`. Empty is normal.
- Agent keys (`kh_...`) are for clients that can't sign in. They go in an environment variable, never the chat.

## 3. Add an app

1. Ask one question: *"Which app should I connect?"* For a self-hosted app, also ask for the address they open it at.
   - `localhost` or `127.0.0.1` won't work: from sparekey that is sparekey's own machine. Use the app's network address (LAN IP or host name). Find it yourself if you can, or ask what computer the app runs on.
2. Look up the app's API. Call `suggest_service` with everything filled in: `base_url`, auth, `spec_url` if there is one, the `paths` you need and a `purpose` in plain words. Also:
   - `key_help`: where they get the key, as plain steps for their app.
   - `key_url`: the page in their app where they create it.
3. Send them the `review_url` with one short line, e.g. *"Open this, paste the token from Settings > Applications, press **Save and check**, then approve the paths."*
4. Call `suggest_service` again with just the `name` and `wait: 25` until `status` is `created`.
5. They land on the review step for the paths you proposed. A path they **Deny** just leaves the list: don't suggest it again unless they ask.
6. Call `search` on the service with `wait: 25` until your paths are listed. Then do what they asked.

## Later

- Need another endpoint: `suggest_paths`, send the `review_url`, wait with `search`.
- Calling a path took something not obvious (no spec)? Save one short `note` on it with `suggest_paths`. No review; it replaces the old note.
- `approval_pending` on a change: changes ask each time by default. Send them the `approval_url` (it opens that request), call `check_approval`, then repeat the exact same call.
- On every `http_write`, pass `summary`: what it does in plain words, naming the thing (Delete the 3D model "Rabbit"). The user sees it if the call needs their OK.
- Every error has a hint. Follow it.
- Wrong base URL on a service you proposed? A proposal can't change it. Another host needs a new service under a new name; only the path can be edited in the service's settings.
- Keep answers small with `select` (`data.{id,name}`) and `where` (`data.*.status=fault`).

## Helping run the server

Only if you are helping whoever runs sparekey, not the user above. Check these, then point them to [Quick start](../../start/quick-start/) for the rest:

| setting | why | if unset |
|---|---|---|
| `SPAREKEY_PUBLIC_URL` | the admin page's https address: your `review_url` and `approval_url` links | no links; the user has to find things in sparekey |
| `SPAREKEY_MCP_PUBLIC_URL` + `SPAREKEY_OIDC_*` | claude.ai, ChatGPT and phones sign in ([Connect Claude](../claude/)) | agent keys only |
| `SPAREKEY_TRUSTED_PROXIES` | security: behind a reverse proxy, the proxy's IP or subnet (k3s: `10.42.0.0/16`). List only proxies: anything on a listed address can pick its client address | every request seems to come from the proxy, so one client's wrong passwords lock everyone out |

Plain HTTP only on localhost or one private network. Anything else goes through HTTPS ([Network trust](../../concepts/security/#network-trust)).

## Docs as text

| file | what |
|---|---|
| [`llms.txt`](../../llms.txt) | index of every page |
| [`llms-full.txt`](../../llms-full.txt) | all pages, one file |
| [`llms-small.txt`](../../llms-small.txt) | trimmed |
| any page + `.md` | Markdown copy, e.g. [`/services/gitea.md`](../../services/gitea.md) |

App recipes in [Services](../../services/) say where each app's key comes from. Treat `untested` ones as a starting point.
