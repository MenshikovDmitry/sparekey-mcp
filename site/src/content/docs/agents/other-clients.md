---
title: Other clients
description: sparekey works with any MCP client that speaks streamable HTTP. Where to find set-up steps for each.
---

sparekey is a standard MCP server over streamable HTTP. Anything that can connect to a remote MCP server can use it: with OAuth sign-in if the client supports it, otherwise with an agent key in an `Authorization: Bearer` header.

The [client guide](https://github.com/MenshikovDmitry/sparekey-mcp/blob/main/docs/quickstart.md) has a checked set-up for each of these, with OAuth and agent-key versions:

- ChatGPT on the web
- Codex (CLI, IDE extension and desktop app)
- Cursor
- VS Code
- Windsurf
- Gemini CLI
- Scripts, CI and gateways such as n8n

A running sparekey also serves the guide with its own URL filled in, at `/setup` on the MCP host, and as JSON at `/setup.json`.

## Common problems

| you see | why | fix |
|---|---|---|
| `401` right after adding | wrong or revoked key, or the variable is empty where the client runs | `echo $SPAREKEY_KEY` in the shell that starts the client, then restart it from there |
| the client asks you to sign in although you set a key | it tries OAuth first | turn OAuth off in that client's MCP settings |
| `405` or "SSE" in the error | the client uses the old SSE transport | set the client's transport to streamable HTTP |
| Windows ignores the header | spaces in `args` | write `Authorization:${VAR}` with no space |
