---
title: Claude Code
description: Connect Claude Code to sparekey with an agent key or OAuth.
---

## Agent key (quickest)

1. Admin UI (port 8081) > **Access** > **+ Connect** > **Use an agent key**, e.g. `claude-code-laptop`. Keys start with `kh_`.
2. `export SPAREKEY_KEY='kh_...'` in `~/.zshrc` or `~/.bashrc`.
3. `.mcp.json` (safe to commit):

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

4. `claude mcp list` shows `sparekey` connected.

`401`? The variable is empty in the shell that started Claude Code. With a header set, it won't fall back to OAuth.

## OAuth (with single sign-on)

```sh
claude mcp add --transport http sparekey https://sparekey.example.com/mcp
```

Then `/mcp` > `sparekey` > sign in.

## Tips

- One key per machine or project.
- Read-only keys for lookups.
- **Rotate:** new key > update `SPAREKEY_KEY` > check > revoke old.
- Let Claude Code add services with `suggest_service`. See the [quick start](../../start/quick-start/).

Managed policies and more: [client guide](https://github.com/MenshikovDmitry/sparekey-mcp/blob/main/docs/quickstart.md).
