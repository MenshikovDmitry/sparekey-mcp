---
title: Quick start
description: Run sparekey with Docker Compose, connect an agent and approve its first API call, in about ten minutes.
---

By the end of this page an agent on your machine reads from one of your APIs through sparekey, and the API token never leaves the server. You need Docker with Compose, an API you want the agent to use (Gitea, Firefly III or any other HTTP API) and a token for it, and an MCP client. This page uses [Claude Code](../../agents/claude-code/); [other clients](../../agents/other-clients/) work the same way.

## 1. Start sparekey

```sh
mkdir -p sparekey/secrets && cd sparekey
curl -fsSLO https://raw.githubusercontent.com/MenshikovDmitry/sparekey-mcp/main/deploy/compose/compose.yaml
docker run --rm ghcr.io/menshikovdmitry/sparekey-mcp:0.4.1 genkey > secrets/master_key
printf 'a-long-admin-password' > secrets/admin_password
docker compose up -d
```

The Compose file runs sparekey as a non-root user with a read-only filesystem, no capabilities and both ports on localhost only:

| port | what | who should reach it |
|---|---|---|
| 8080 | MCP endpoint at `/mcp` | your agents |
| 8081 | admin UI | you |

:::caution[Back up the master key]
`secrets/master_key` decrypts every stored token. Without it a restored database is useless. Keep a copy somewhere other than the server.
:::

Pin a version as above and back up the `sparekey-data` volume before upgrading. sparekey is 0.x, so a minor release can change settings and the database only migrates forward.

## 2. Sign in and create an agent key

1. Open **http://localhost:8081** and sign in as `admin` with the password from `secrets/admin_password`.
2. Open **Access** and create an agent key, one per client, for example `claude-code-laptop`.
3. Copy the key once and put it in an environment variable where your agent runs:

```sh
export SPAREKEY_KEY='kh_...'
```

Don't paste the key into a chat or a file you commit.

![The Access page, listing agent keys and connected apps](../../../assets/access.webp)

## 3. Connect your agent

For Claude Code, add this to `.mcp.json` in your project. It is safe to commit, since the key stays in your environment:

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

Start Claude Code and ask: *"List my sparekey services."* It calls `list_services` and finds none yet. That is expected: everything is denied until you approve it.

## 4. Let the agent propose a service

Ask the agent for something real, for example *"Set up my Gitea at https://gitea.example.com and list my repositories."*

1. The agent calls `suggest_service` with the name, base URL, auth type and the endpoints it plans to use, filled in from the API's docs.
2. In the admin UI the proposal waits under **Services**. Check the base URL and auth type, paste the API token and click **Save and check**. sparekey checks the connection and looks for an OpenAPI spec by itself.
3. The token goes straight into sparekey's vault. The agent never sends or sees it.

![The review form for a service the agent proposed: everything is filled in except the secret](../../../assets/proposal.webp)

You can also add a service yourself under **Services** and skip the proposal.

:::note[Reaching services on your network]
sparekey refuses private addresses and plain http unless you turn them on for that service, so a typo can't point an agent at your router. If your API lives on your LAN or in a cluster, tick the private and http switches on that service.
:::

## 5. Approve the first call

The agent now asks for the endpoints it needs with `suggest_paths`, for example `GET /user/repos`.

1. Open the service. **Suggested endpoints** sit above the rules tree.
2. Allow the ones you want, decline the rest. Writes and deletes ask you to confirm.
3. The agent retries and gets the answer as a compact table. It can wait for your review with `search` and `wait`, so it doesn't poll.

![Suggested endpoints waiting above the rules tree, each with Allow and Decline](../../../assets/service.webp)

Open **Audit log** to see the call: method, path, status and size. Bodies and tokens are never logged.

## Next steps

- **Use claude.ai, Claude Desktop or your phone:** these connect from the vendor's cloud, so sparekey needs a public https address and OAuth sign-in. See [Connect Claude](../../agents/claude/).
- **Pick an app:** the [service recipes](../../services/) list suggested rules and gotchas for each one.
- **Kubernetes, reverse proxy and single sign-on:** see Install and Users, single sign-on and OAuth in the [README](https://github.com/MenshikovDmitry/sparekey-mcp#install).
- **Know the limits:** read [Security](../../concepts/security/) before you give an agent write access.
