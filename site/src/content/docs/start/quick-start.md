---
title: Quick start
description: Run sparekey with Docker Compose, connect Claude Code and approve its first API call.
---

**Goal:** an agent reads one of your APIs through sparekey, and never sees the token.

**You need:** Docker with Compose, an API and its token, and an MCP client. This page uses [Claude Code](../../agents/claude-code/).

## 1. Start sparekey

```sh
mkdir -p sparekey/secrets && cd sparekey
curl -fsSLO https://raw.githubusercontent.com/MenshikovDmitry/sparekey-mcp/main/deploy/compose/compose.yaml
docker run --rm ghcr.io/menshikovdmitry/sparekey-mcp:0.4.1 genkey > secrets/master_key
printf 'a-long-admin-password' > secrets/admin_password
docker compose up -d
```

| port | what | for |
|---|---|---|
| 8080 | MCP endpoint, `/mcp` | agents |
| 8081 | admin UI | you |

:::caution[Back up the master key]
`secrets/master_key` decrypts every stored token. Keep a copy off the server.
:::

- Pin the version (`0.4.1`), never `latest`.
- Back up the `sparekey-data` volume before upgrading. The database only migrates forward.

## 2. Create an agent key

1. Open **http://localhost:8081**, sign in as `admin`.
2. **Access** > create a key, one per client (e.g. `claude-code-laptop`).
3. Copy it once:

```sh
export SPAREKEY_KEY='kh_...'
```

Never paste the key into a chat or a committed file.

![The Access page, listing agent keys and connected apps](../../../assets/access.webp)

## 3. Connect Claude Code

`.mcp.json` in your project (safe to commit, the key stays in your environment):

```json
{
  "mcpServers": {
    "sparekey": {
      "type": "http",
      "url": "http://localhost:8080/mcp",
      "headers": { "Authorization": "Bearer ${SPAREKEY_KEY}" }
    }
  }
}
```

Ask: *"List my sparekey services."* None yet. That's expected.

## 4. Let the agent propose a service

Ask: *"Set up my Gitea at https://gitea.example.com and list my repositories."*

1. The agent calls `suggest_service`, filled in from the API's docs.
2. **Services** > review it > paste the token > **Save and check**.
3. The agent never sends or sees the token.

![The review form for a service the agent proposed: everything is filled in except the secret](../../../assets/proposal.webp)

:::note[API on your LAN?]
Private addresses and plain http are off by default. Turn them on per service under **Advanced**.
:::

## 5. Approve the first call

1. The agent asks for endpoints with `suggest_paths` (e.g. `GET /user/repos`).
2. Open the service > **Suggested endpoints** > **Allow** or **Decline**.
3. The agent gets a compact table. It waits for you with `search` + `wait`, no polling.
4. **Audit log** shows the call. Bodies and tokens are never logged.

![Suggested endpoints waiting above the rules tree, each with Allow and Decline](../../../assets/service.webp)

## Next

- **claude.ai, Desktop, phone:** [Connect Claude](../../agents/claude/)
- **Your app:** [service recipes](../../services/)
- **Kubernetes, reverse proxy, SSO:** [README](https://github.com/MenshikovDmitry/sparekey-mcp#install)
- **Before allowing writes:** [Security](../../concepts/security/)
