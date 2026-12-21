---
title: Quick start
description: Run sparekey with Docker Compose, connect Claude Code and approve its first API call.
---

:::tip[AI agent helping someone?]
Read [For AI agents](../../agents/for-agents/) instead. This page is for whoever runs the server.
:::

**Goal:** an agent reads one of your APIs through sparekey, and never sees the token.

**You need:** Docker with Compose, an API and its token, and an MCP client. This page uses [Claude Code](../../agents/claude-code/).

## 1. Start sparekey

```sh
mkdir -p sparekey/secrets && cd sparekey
curl -fsSLO https://raw.githubusercontent.com/MenshikovDmitry/sparekey-mcp/main/deploy/compose/compose.yaml
docker run --rm ghcr.io/menshikovdmitry/sparekey-mcp:0.10.0 genkey > secrets/master_key
printf 'your-own-long-password' > secrets/admin_password
docker compose up -d
```

| port | what | for |
|---|---|---|
| 8080 | MCP endpoint, `/mcp` | agents |
| 8081 | admin UI | you |

:::danger[HTTPS in front, always]
sparekey speaks plain HTTP. That's only OK on `localhost` or inside one Docker network or cluster, behind a reverse proxy with HTTPS. Anything reachable from another machine goes through HTTPS. Plain HTTP carries agent keys, admin sessions, and to `http://` apps their real tokens. See [Network trust](../../concepts/security/#network-trust).
:::

:::caution[Back up the master key]
`secrets/master_key` decrypts every stored token. Keep a copy off the server.
:::

- `secrets/admin_password` holds the admin password. Put your own in it.
- Pin the version (`0.10.0`), never `latest`.
- Back up the data before upgrading. The database only migrates forward:

```sh
docker compose stop
docker run --rm -v sparekey_sparekey-data:/data:ro -v "$PWD":/backup alpine \
  tar czf /backup/sparekey-data.tgz -C /data .
docker compose start
```

## 2. Create an agent key

1. Open the admin UI at **http://localhost:8081**. Sign in as `admin` with the password from `secrets/admin_password`.
2. **Access** > create a key, one per client (e.g. `claude-code-laptop`). Agent keys start with `kh_`.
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
2. **Services** > review it > paste the token > **Approve as suggested** (saves it, allows the endpoints the agent listed with changes on ask, and tests the connection), or **Save and check** to go through the endpoints first.
3. The agent never sends or sees the token.

Or add it yourself: **Services** > add, with the values from the app's [recipe](../../services/).

![The review form for a service the agent proposed: everything is filled in except the secret](../../../assets/proposal.webp)

:::note[App on your LAN or the same host?]
`localhost` won't work from inside the container. See [Apps on your LAN](../../services/any-api/#apps-on-your-lan).
:::

## 5. Approve the first call

1. The agent asks for endpoints with `suggest_paths` (e.g. `GET /user/repos`).
2. Open the service > **Suggested endpoints** > **Allow**, **Ask**, **Decline** or **Ignore**. **Ask** makes each call wait for your OK; it is the highlighted choice for changes (POST, PUT, PATCH, DELETE). **Decline** blocks it for 7 days; **Ignore** just drops it.
3. While you decide, the agent can wait up to 25 s (`wait` on `search`), no polling. Once allowed, it gets a compact table.
4. **Audit log** shows the call. Bodies and tokens are never logged.

![Suggested endpoints waiting above the rules tree, each with Allow and Decline](../../../assets/service.webp)

## Next

- **claude.ai, Desktop, phone:** [Connect Claude](../../agents/claude/)
- **Your app:** [service recipes](../../services/)
- **Kubernetes, reverse proxy, SSO:** [README](https://github.com/MenshikovDmitry/sparekey-mcp#install)
- **Before allowing writes:** [Security](../../concepts/security/)
