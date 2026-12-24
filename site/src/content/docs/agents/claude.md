---
title: Claude (web, Desktop, mobile)
description: Connect claude.ai, Claude Desktop and the Claude mobile apps to sparekey.
---

Add sparekey once. It shows on the web, Desktop and phone.

## Needs

- **Public https for the MCP port (8080) only.** Claude connects from Anthropic's cloud. Keep the admin port (8081) private.
- **An OpenID Connect provider** (Authentik, Authelia, Keycloak, Google...). Required: you sign in to sparekey through it when you connect Claude.
- No provider or no public URL? Use [Claude Code](../claude-code/) with an agent key, or [Desktop with a local sparekey](#desktop-with-a-local-sparekey).

## Set up

**1. Publish port 8080**, e.g. with Caddy:

```
mcp.example.com {
	reverse_proxy localhost:8080
}
```

Or a tunnel (Cloudflare Tunnel, Tailscale Funnel) to `http://localhost:8080`.

**2. Create an app at your provider.** Redirect URI: `https://mcp.example.com/oauth/callback`.

**3. Set these** in `compose.yaml` (the commented lines there), then `docker compose up -d`:

| setting | example |
|---|---|
| `SPAREKEY_MCP_PUBLIC_URL` | `https://mcp.example.com` |
| `SPAREKEY_OIDC_ISSUER` | your provider's issuer URL |
| `SPAREKEY_OIDC_CLIENT_ID` | the app's client ID |
| `SPAREKEY_OIDC_CLIENT_SECRET_FILE` | `/run/secrets/oidc_client_secret` |
| `SPAREKEY_SIGNUP` | `groups` (default), `invite` or `open`: who may join |
| `SPAREKEY_OIDC_ALLOWED_GROUPS` | groups mode: who may sign in |
| `SPAREKEY_OIDC_ADMIN_GROUPS` or `SPAREKEY_ADMIN_EMAIL` | who is admin |
| `SPAREKEY_PUBLIC_URL` | `https://sparekey.example.com`, so agents can send review links |

All settings: [README](https://github.com/MenshikovDmitry/sparekey-mcp#reference), under "Users, single sign-on and OAuth".

The MCP URL is then `https://mcp.example.com/mcp`. sparekey also shows it under **Access > + Connect > Claude**, with an **Open Claude connectors** button.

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
| can't connect | open `https://mcp.example.com/.well-known/oauth-protected-resource` from your phone; if it fails, sparekey isn't public or the URL setting is wrong |
| "This app can't sign in" | the page and sparekey's log say which check failed |
| "denied" | allow it in the UI, or let Claude call `suggest_paths` |
| no services | **Access** > the app > **Edit access** |

More: [client guide](https://github.com/MenshikovDmitry/sparekey-mcp/blob/main/docs/quickstart.md).
