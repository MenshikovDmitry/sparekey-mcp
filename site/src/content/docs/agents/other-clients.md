---
title: Other clients
description: Any MCP client over streamable HTTP works with sparekey.
---

- **OAuth** if the client supports it, otherwise an **agent key** in `Authorization: Bearer`.
- Step-by-step for each: [client guide](https://github.com/MenshikovDmitry/sparekey-mcp/blob/main/docs/quickstart.md). Also served by your sparekey at `/setup` (JSON: `/setup.json`).

Covered there: ChatGPT, Codex, Cursor, VS Code, Windsurf, Gemini CLI, scripts and CI.

## Common problems

| you see | fix |
|---|---|
| `401` after adding | `echo $SPAREKEY_KEY` where the client starts, restart it from there |
| asks to sign in despite a key | turn OAuth off in the client's MCP settings |
| `405` or "SSE" | switch the client to streamable HTTP |
| Windows ignores the header | write `Authorization:${VAR}` with no space |
