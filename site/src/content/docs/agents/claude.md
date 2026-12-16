---
title: Claude (web, Desktop, mobile)
description: Connect claude.ai, Claude Desktop and the Claude mobile apps to sparekey with OAuth sign-in, or bridge a local sparekey into Claude Desktop.
---

Claude on the web, on the desktop and on your phone shares one list of connectors. Add sparekey once and it shows everywhere.

## Before you start

Claude connects from Anthropic's cloud, not from your computer. So:

- sparekey must be on a **public https address** for the MCP port (8080). A reverse proxy or a tunnel pointed at port 8080 only both work. Keep the admin port (8081) private.
- **Sign-in through your identity provider** must be set up (`SPAREKEY_OIDC_*`), and `SPAREKEY_MCP_PUBLIC_URL` must be the https address Claude uses. See the [README](https://github.com/MenshikovDmitry/sparekey-mcp#reference) for the settings.

Your sparekey shows its real MCP URL under **Access > Connect a client**. This page uses a placeholder:

```
https://sparekey.example.com/mcp
```

## Add the connector

1. In claude.ai or Claude Desktop, open **Customize > Connectors > Add custom connector**.
2. Name it `sparekey` and paste your MCP URL.
3. Click **Connect**, sign in to sparekey and pick which services Claude may use.
4. Ask Claude: *"List my sparekey services."*

The mobile apps pick up the connector once you've added it on the web or in Claude Desktop.

On a Team or Enterprise plan, an Owner adds the connector under **Organization settings > Connectors**. Members then click **Connect** and sign in with their own sparekey account.

To stop it, use **Access > Disconnect** in sparekey. An app that goes unused for 30 days is disconnected too.

## Claude Desktop with a local sparekey

If sparekey only runs on your computer or LAN, the connectors UI can't reach it. Bridge it with `mcp-remote` and an agent key in `claude_desktop_config.json` (macOS `~/Library/Application Support/Claude/`, Windows `%APPDATA%\Claude\`):

```json
{
  "mcpServers": {
    "sparekey": {
      "command": "npx",
      "args": ["-y", "mcp-remote", "http://localhost:8080/mcp",
               "--allow-http",
               "--header", "Authorization:${SPAREKEY_AUTH}"],
      "env": { "SPAREKEY_AUTH": "Bearer kh_..." }
    }
  }
}
```

- Write `Authorization:${SPAREKEY_AUTH}` with no space. Claude Desktop and Windows split arguments on spaces.
- Use `--allow-http` only for a plain-http local URL.
- This file holds the key in plain text. Keep it out of backups you share, and make the key read-only if Claude only needs to read.

## If it doesn't connect

| you see | fix |
|---|---|
| Claude can't connect | Open `https://sparekey.example.com/.well-known/oauth-protected-resource` from your phone. If it doesn't load, sparekey isn't public yet, or `SPAREKEY_MCP_PUBLIC_URL` is wrong |
| "This app can't sign in" | The page and sparekey's log say which check failed |
| The agent says "denied" | Allow the endpoint in the UI, or let Claude propose it with `suggest_paths` |
| Claude sees no services | **Access** > the app > **Edit access** |

More clients and troubleshooting are in the [client guide](https://github.com/MenshikovDmitry/sparekey-mcp/blob/main/docs/quickstart.md).
