---
title: Claude Code
description: Connect Claude Code to sparekey with an agent key or OAuth sign-in.
---

Claude Code runs on your machine, so it can reach a sparekey on `localhost` or your LAN. An agent key is the quickest way in.

## With an agent key

1. In the sparekey admin UI, open **Access** and create a key named after the client, for example `claude-code-laptop`. Copy it once.
2. Put it in an environment variable, not in a file:

   ```sh
   export SPAREKEY_KEY='kh_...'   # add it to ~/.zshrc or ~/.bashrc
   ```

3. Add sparekey to `.mcp.json` in your project. This file is safe to commit: the key stays in your environment.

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

   Use your https address instead of `localhost` when sparekey runs elsewhere.

4. Run `claude mcp list`. It should list `sparekey` as connected. Then ask: *"List my sparekey services."*

With an `Authorization` header set, Claude Code doesn't fall back to OAuth if the key is refused. A `401` usually means the variable is empty in the shell that started Claude Code.

## With OAuth sign-in

If sparekey has single sign-on set up, you can skip the key:

```sh
claude mcp add --transport http sparekey https://sparekey.example.com/mcp
```

Then type `/mcp` in Claude Code, pick `sparekey` and sign in.

## Tips

- **One key per machine or project.** Revoke one under **Access** without touching the others.
- **Read-only keys** for agents that only need to look things up.
- **Rotate** by creating a new key, updating `SPAREKEY_KEY`, checking the client, then revoking the old key. A revoked key fails at once with `401 invalid_token`.
- **Let Claude Code do the set-up.** Ask it to add a service: it proposes one with `suggest_service`, and you paste the token in the UI. The [quick start](../../start/quick-start/) walks through it.

Other ways to configure Claude Code, including managed policies, are in the [client guide](https://github.com/MenshikovDmitry/sparekey-mcp/blob/main/docs/quickstart.md).
