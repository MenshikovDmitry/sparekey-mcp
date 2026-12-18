---
title: sparekey quick start
description: Connect an MCP client to sparekey with OAuth or an agent key. For people, and for agents setting themselves up.
last_checked: 2026-12-16
---

<!-- Generated from internal/clients/clients.json and quickstart.md.tmpl. Edit those, then run: go generate ./internal/clients -->

# Connect your agent to sparekey

sparekey gives your AI agent one MCP endpoint for your APIs. The agent never sees the API tokens.

**Your MCP URL** looks like this. Your sparekey shows the real one under **Access > Connect a client**, and serves this page with it filled in at `/setup`:

```
https://sparekey.example.com/mcp
```

There are two ways in:

| | OAuth sign-in | Agent key (`kh_...`) |
|---|---|---|
| You do | Paste the URL, sign in, pick what it may use | Create a key in sparekey, put it in an environment variable |
| Works in | claude.ai, Claude Desktop and mobile, ChatGPT, Claude Code, Codex, Cursor, VS Code, Gemini CLI and others | Every client that can send a header, CI, scripts, gateways |
| Needs | sparekey on a public https URL for cloud apps; sign-in set up (`SPAREKEY_OIDC_*`) | Nothing extra |
| Stops when | You disconnect it under **Access**, or it goes unused for 30 days | You revoke the key under **Access** |

> **Agents:** if you are an AI agent setting yourself up, read [Set up by an agent](#set-up-by-an-agent) first.

## How it fits together

```mermaid
flowchart LR
    subgraph cloud[Cloud apps]
        A1[claude.ai<br/>ChatGPT<br/>Claude mobile]
    end
    subgraph local[Local and CLI agents]
        A2[Claude Code<br/>Codex, Cursor<br/>n8n, CI]
    end
    IDP[Identity provider<br/>sign in once, approve services]
    subgraph boundary[Credentials never leave here]
        SK[sparekey<br/>rules, redaction,<br/>credential vault]
        API[(Your APIs)]
    end
    A1 -- OAuth sign-in --> SK
    SK -. who are you? .-> IDP
    A2 -- agent key --> SK
    SK -- API token added here --> API
```

## Which way fits you

```mermaid
flowchart TD
    A[Where does your agent run?] --> B{In a vendor app?<br/>claude.ai, ChatGPT, Claude mobile}
    B -- yes --> C{Is sparekey on a public<br/>https URL?}
    C -- no --> T[Make it reachable first:<br/>see Reach sparekey from the internet]
    C -- yes --> O1[OAuth sign-in]
    B -- no --> E{CI job, script, gateway<br/>or headless box?}
    E -- yes --> K[Agent key]
    E -- no --> F{Can the client open a browser<br/>to sign in?}
    F -- yes --> O2[OAuth sign-in]
    F -- no --> K
```

## Before you start

1. sparekey is running. You don't need any services yet: once connected, the agent can propose them with `suggest_service` and the endpoints it needs with `suggest_paths`, and you approve them in the UI.
2. For OAuth: sign-in through your identity provider is set up and `SPAREKEY_MCP_PUBLIC_URL` is the https address clients use.
3. For a key: open **Access**, create one key per client (for example `claude-code-laptop`), copy it once and put it in an environment variable:

```sh
export SPAREKEY_KEY='kh_...'    # macOS and Linux: add it to ~/.zshrc or ~/.bashrc
```

```powershell
setx SPAREKEY_KEY "kh_..."      # Windows, then open a new terminal
```

Don't put the key in a config file you commit, in a chat, or in an install link.

## Clients

Each section shows OAuth first, then the agent key. Checked against each client's docs on 2026-12-16.

### claude.ai

claude.ai, Claude Desktop and the Claude mobile apps.

Claude connects from Anthropic's cloud, so sparekey must be on a public https URL.

**OAuth.** In claude.ai or Claude Desktop open **Customize > Connectors > Add custom connector**. Name it `sparekey`, paste this URL, click **Connect**, sign in to sparekey and approve.

```
https://sparekey.example.com/mcp
```

- Mobile: add it on the web or in Claude Desktop first. It then shows in the iOS and Android apps.
- On a Team or Enterprise plan an Owner adds custom connectors. See [For admins](#for-admins).

The client's docs: https://support.claude.com/en/articles/11175166-get-started-with-custom-connectors-using-remote-mcp

### ChatGPT

ChatGPT on the web.

ChatGPT can't send an API key, so it signs in with OAuth. sparekey must be on a public https URL.

**OAuth.** Open **Plugins**, click **+**, then **Add custom MCP server**. Paste this URL, pick **OAuth**, create and install it, then sign in to sparekey and approve.

```
https://sparekey.example.com/mcp
```

- ChatGPT asks you to confirm each `http_write` call. `http_get` is marked read-only, so it doesn't.
- On Business and Enterprise, workspace settings decide who may add custom servers.

The client's docs: https://developers.openai.com/api/docs/guides/developer-mode

### Claude Code

**OAuth.** Add it, then type `/mcp` in Claude Code, pick `sparekey` and sign in:

```sh
claude mcp add --transport http sparekey https://sparekey.example.com/mcp
```

**Agent key.** With an agent key in `SPAREKEY_KEY`, in `.mcp.json` (safe to commit: the key stays in your environment):

```json
{
  "mcpServers": {
    "sparekey": {
      "type": "http",
      "url": "https://sparekey.example.com/mcp",
      "headers": { "Authorization": "Bearer ${SPAREKEY_KEY}" }
    }
  }
}
```

Check: `claude mcp list` lists `sparekey` as connected.

- With an `Authorization` header set, Claude Code doesn't fall back to OAuth if the key is refused.

The client's docs: https://code.claude.com/docs/en/mcp

### Codex

Codex CLI, IDE extension and desktop app (all read `~/.codex/config.toml`).

**OAuth.** Add it and sign in:

```sh
codex mcp add sparekey --url https://sparekey.example.com/mcp
codex mcp login sparekey
```

**Agent key.** With an agent key in `SPAREKEY_KEY`, in `~/.codex/config.toml`:

```toml
[mcp_servers.sparekey]
url = "https://sparekey.example.com/mcp"
bearer_token_env_var = "SPAREKEY_KEY"
```

Check: `codex mcp list` lists `sparekey` as connected.

The client's docs: https://learn.chatgpt.com/docs/extend/mcp

### Cursor

`~/.cursor/mcp.json` (all projects) or `.cursor/mcp.json` (one project).

**OAuth.** Leave out `headers` and Cursor asks you to sign in:

```json
{ "mcpServers": { "sparekey": { "url": "https://sparekey.example.com/mcp" } } }
```

**Agent key.** With an agent key in `SPAREKEY_KEY`:

```json
{
  "mcpServers": {
    "sparekey": {
      "url": "https://sparekey.example.com/mcp",
      "headers": { "Authorization": "Bearer ${env:SPAREKEY_KEY}" }
    }
  }
}
```

The client's docs: https://docs.grok.com/build/agents-window/mcp

### VS Code

GitHub Copilot in VS Code, `.vscode/mcp.json`.

**OAuth.** VS Code asks you to sign in on first use:

```json
{ "servers": { "sparekey": { "type": "http", "url": "https://sparekey.example.com/mcp" } } }
```

**Agent key.** With an agent key. VS Code asks for it once and stores it securely:

```json
{
  "inputs": [
    { "id": "sparekey-key", "type": "promptString", "description": "sparekey agent key", "password": true }
  ],
  "servers": {
    "sparekey": {
      "type": "http",
      "url": "https://sparekey.example.com/mcp",
      "headers": { "Authorization": "Bearer ${input:sparekey-key}" }
    }
  }
}
```

- If nothing happens, your organisation may have turned MCP off (`chat.mcp.access`).

The client's docs: https://code.visualstudio.com/docs/copilot/reference/mcp-configuration

### Claude Desktop (config file)

`claude_desktop_config.json` (macOS `~/Library/Application Support/Claude/`, Windows `%APPDATA%\Claude\`).

Use the Connectors UI (see claude.ai) when sparekey is public. For a sparekey only your computer can reach, bridge it with `mcp-remote`.

**Agent key.** Write `Authorization:${SPAREKEY_AUTH}` with no space: Claude Desktop and Windows split arguments on spaces. Add `--allow-http` only for a plain-http local URL.

```json
{
  "mcpServers": {
    "sparekey": {
      "command": "npx",
      "args": ["-y", "mcp-remote", "https://sparekey.example.com/mcp",
               "--header", "Authorization:${SPAREKEY_AUTH}"],
      "env": { "SPAREKEY_AUTH": "Bearer kh_..." }
    }
  }
}
```

- This file holds the key in plain text. Keep it out of backups you share.

The client's docs: https://github.com/geelen/mcp-remote

### Windsurf

`~/.config/devin/mcp_config.json` (older versions: `~/.codeium/windsurf/mcp_config.json`).

**Agent key.** Leave out `headers` for OAuth:

```json
{
  "mcpServers": {
    "sparekey": {
      "serverUrl": "https://sparekey.example.com/mcp",
      "headers": { "Authorization": "Bearer ${env:SPAREKEY_KEY}" }
    }
  }
}
```

- On Teams and Enterprise, MCP is off until an admin allows it.

The client's docs: https://docs.devin.ai/windsurf/plugins/cascade/mcp

### Gemini CLI

**OAuth.** Sign-in starts on first use, or run `/mcp auth sparekey`:

```sh
gemini mcp add --transport http sparekey https://sparekey.example.com/mcp
```

**Agent key.** With an agent key, in `~/.gemini/settings.json`. Use `httpUrl`: `url` means the old SSE transport, which sparekey doesn't speak. This keeps the key in plain text.

```json
{
  "mcpServers": {
    "sparekey": {
      "httpUrl": "https://sparekey.example.com/mcp",
      "headers": { "Authorization": "Bearer kh_..." }
    }
  }
}
```

The client's docs: https://github.com/google-gemini/gemini-cli/blob/main/docs/tools/mcp-server.md

### Other clients and scripts

Anything that speaks Streamable HTTP and can send a header works with the URL and `Authorization: Bearer kh_...`. Check a key from a terminal:

**Agent key.** You should see `list_services`, `search`, `http_get`, `http_write` and `suggest_paths`.

```sh
curl -s https://sparekey.example.com/mcp \
  -H "Authorization: Bearer $SPAREKEY_KEY" \
  -H "Content-Type: application/json" \
  -H "Accept: application/json, text/event-stream" \
  -d '{"jsonrpc":"2.0","id":1,"method":"tools/list"}'
```

- Clients that only run local (stdio) servers can use the `mcp-remote` bridge shown under Claude Desktop.

### More clients

Each names the transport differently, so copy the whole snippet.

| client | where | snippet |
|---|---|---|
| opencode | `opencode.json` | `"mcp": {"servers": {"sparekey": {"type": "remote", "url": "https://sparekey.example.com/mcp", "oauth": false, "headers": {"Authorization": "Bearer {env:SPAREKEY_KEY}"}}}}` |
| OpenClaw | `openclaw mcp set sparekey '<json>'` | `{"url": "https://sparekey.example.com/mcp", "transport": "streamable-http", "headers": {"Authorization": "Bearer ${SPAREKEY_KEY}"}}` |
| Hermes Agent | `~/.hermes/config.yaml` | `mcp_servers: {sparekey: {url: "https://sparekey.example.com/mcp", headers: {Authorization: "Bearer ${SPAREKEY_KEY}"}}}` |
| Cline | `cline_mcp_settings.json` | `{"mcpServers": {"sparekey": {"type": "streamableHttp", "url": "https://sparekey.example.com/mcp", "headers": {"Authorization": "Bearer kh_..."}}}}` |
| Goose | `~/.config/goose/config.yaml` | `extensions: {sparekey: {type: streamable_http, uri: "https://sparekey.example.com/mcp", headers: {Authorization: "Bearer kh_..."}}}` |
| Zed | `settings.json` | `"context_servers": {"sparekey": {"url": "https://sparekey.example.com/mcp"}}` |
| LibreChat | `librechat.yaml` | `mcpServers: {sparekey: {type: streamable-http, url: "https://sparekey.example.com/mcp", requiresOAuth: false, headers: {Authorization: "Bearer ${SPAREKEY_KEY}"}}}` |
| Open WebUI | Admin Settings > External Tools | `Type MCP (Streamable HTTP), URL https://sparekey.example.com/mcp, auth Bearer, paste the key` |
| n8n | MCP Client Tool node | `Endpoint https://sparekey.example.com/mcp, credential Bearer Auth with the key` |
| MCP gateways | MetaMCP and similar | `Streamable HTTP server, header Authorization: Bearer kh_... (one key per namespace)` |

Cline, Goose and Zed (with a header) keep the key in plain text. Use OAuth where the client offers it.

## Check it works

Ask your agent: *"List my sparekey services."* It should call `list_services` and name them. If it lists none, add a service, or check which services the key or sign-in may use.

## Reach sparekey from the internet

Cloud apps (claude.ai, ChatGPT, Claude mobile) connect from the vendor's servers. They can't reach `localhost`, your LAN or a cluster address.

- **Reverse proxy** (Traefik, Caddy, nginx) with a public https host for the MCP port (8080). Keep the admin port (8081) private or behind single sign-on. Don't publish it.
- **Tunnel** when you can't open a port: Cloudflare Tunnel, Tailscale Funnel or ngrok, pointed at port 8080 only.
- **Firewall allowlist:** Claude's connector traffic comes from `160.79.104.0/21` and `153.61.208.0/20` ([source](https://platform.claude.com/docs/en/api/ip-addresses)). Every Anthropic customer shares them, so they are no access control on their own. OAuth is.
- Give the MCP and admin listeners different hosts, or at least different paths. sparekey warns at startup when they share one.

Local clients (Claude Code, Codex, Cursor, VS Code) can use `http://localhost:8080/mcp` with an agent key.

## For admins

**Claude Team or Enterprise:** an Owner adds sparekey under **Organization settings > Connectors** with the MCP URL. Members then click **Connect** and sign in with their own sparekey account.

**Managed developer machines:** allow the sparekey URL in the client policy.

- Claude Code: `managed-mcp.json` or `allowedMcpServers`.
- Codex: `requirements.toml`.
- VS Code: `allowedMcpServers`, with `chat.mcp.access` not set to `none`.
- Cursor: the team MCP allowlist.
- Windsurf: turn MCP on and allow the URL.

**What sparekey records:** who signed in and the calls their agents make (method, path, status, size). Never request or response bodies, and never the API tokens.

## Rotate or revoke

- **Agent key:** create a new key, update the environment variable, check the client, then revoke the old key. A revoked key fails at once with `401 invalid_token` and the reason "agent key revoked".
- **OAuth app:** **Access > Disconnect**. The client asks you to sign in again.
- **An API's token:** replace it on the service page. Agents don't notice.

## Troubleshooting

| you see | why | fix |
|---|---|---|
| `401` right after adding | wrong or revoked key, or the variable is empty where the client runs | run `echo $SPAREKEY_KEY` in the shell that starts the client, then restart the client from it |
| the client asks you to sign in although you set a key | it tries OAuth first | opencode: `"oauth": false`; LibreChat: `requiresOAuth: false` |
| `405` or "SSE" in the error | the client uses the old SSE transport | set the type: Cline `streamableHttp`, OpenClaw `streamable-http`, Gemini CLI `httpUrl` |
| claude.ai or ChatGPT can't connect | sparekey isn't on public https, or `SPAREKEY_MCP_PUBLIC_URL` is wrong | open `/.well-known/oauth-protected-resource` on the MCP host from your phone |
| "This app can't sign in" | the app's client metadata failed a check | the page and sparekey's log say which |
| sign-in stops at "Wrong return address" | the app's callback isn't one it registered | sign in again from the app; check the log for the address |
| the agent says "denied" | the endpoint isn't allowed yet | allow it in the UI, or let the agent call `suggest_paths` |
| the agent sees no services, or can't write | the key or sign-in is limited | **Access** > the key or app > **Edit access** |
| Windows: the header is ignored | spaces in `args` | write `Authorization:${VAR}` with no space |

## Set up by an agent

If you are an AI agent setting up sparekey for your user, the full guide is [For AI agents](https://github.com/MenshikovDmitry/sparekey-mcp/blob/main/site/src/content/docs/agents/for-agents.md). In short:

1. Your user signs in to sparekey and adds it to you. Give them the steps for your client above, one at a time. On the **Allow** page, **Services I add later** stays ticked.
2. You do the rest. Ask which app they want, propose it with `suggest_service` (with `key_help` and `key_url`: where they get the key) and send them the `review_url`. They paste the key and press **Approve as suggested** (or **Save and check**, then **Allow** on the paths).
3. Never ask them to add services, paths or rules by hand, and never ask for a key in the chat. Agent keys go in an environment variable such as `SPAREKEY_KEY`.

A running sparekey serves this page with its own URL filled in at `/setup`, and the same as JSON at `/setup.json`.
