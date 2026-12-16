---
title: Claude (web, Desktop, mobile)
description: Connect claude.ai, Claude Desktop and the Claude mobile apps to sparekey.
---

Add sparekey once. It shows on the web, Desktop and phone.

## Needs

- sparekey's MCP port (8080) on **public https**. Claude connects from Anthropic's cloud.
- **Single sign-on** set up (`SPAREKEY_OIDC_*`) and `SPAREKEY_MCP_PUBLIC_URL` set. See the [README](https://github.com/MenshikovDmitry/sparekey-mcp#reference).
- Keep the admin port (8081) private.

Your real URL is under **Access > Connect a client**. Placeholder here: `https://sparekey.example.com/mcp`.

## Add it

1. claude.ai or Desktop: **Customize > Connectors > Add custom connector**.
2. Name `sparekey`, paste the URL, **Connect**.
3. Sign in, pick the services Claude may use.
4. Ask: *"List my sparekey services."*

- **Team / Enterprise:** an Owner adds it under **Organization settings > Connectors**.
- **Disconnect:** **Access > Disconnect**. Unused for 30 days disconnects too.

## Desktop with a local sparekey

Not public? Bridge it with `mcp-remote` in `claude_desktop_config.json`:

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

- No space in `Authorization:${SPAREKEY_AUTH}` (Windows splits on spaces).
- `--allow-http` only for plain-http local URLs.
- The key sits in this file in plain text. Make it read-only if you can.

## Troubleshooting

| you see | fix |
|---|---|
| can't connect | open `https://sparekey.example.com/.well-known/oauth-protected-resource` from your phone; if it fails, sparekey isn't public or the URL setting is wrong |
| "This app can't sign in" | the page and sparekey's log say which check failed |
| "denied" | allow it in the UI, or let Claude call `suggest_paths` |
| no services | **Access** > the app > **Edit access** |

More: [client guide](https://github.com/MenshikovDmitry/sparekey-mcp/blob/main/docs/quickstart.md).
