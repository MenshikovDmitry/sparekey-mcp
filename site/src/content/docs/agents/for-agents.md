---
title: For AI agents
description: Machine-readable docs, and how an agent should set itself up with sparekey.
---

## Docs as text

| file | what |
|---|---|
| [`llms.txt`](../../llms.txt) | index of every page |
| [`llms-full.txt`](../../llms-full.txt) | all pages, one file |
| [`llms-small.txt`](../../llms-small.txt) | trimmed |
| any page + `.md` | Markdown copy, e.g. [`/services/gitea.md`](../../services/gitea.md) |

Recipes carry `service`, `auth`, `spec`, `tested` and `status`. Treat `untested` as a starting point.

## Set yourself up

1. Ask the user for the MCP URL. Don't guess.
2. OAuth if you can open a browser. Otherwise ask for an agent key in `SPAREKEY_KEY`. **Never ask for it in chat.**
3. Write only your own client's config. Never commit a raw key.
4. Ask the user to restart the client.
5. Call `list_services`.

## Working with sparekey

- Find: `search`. Read: `http_get`. Change: `http_write`.
- Denied? Propose with `suggest_paths`. New API? `suggest_service`. **Never ask for the secret.**
- Fill in `purpose` on each proposal: what you need it for, in plain words. The user decides faster.
- `approval_pending`? The user must approve that call. Tell them, call `check_approval` with the id, then resend the exact same call.
- Keep answers small with the `pick` option on reads, e.g. `data.{id,name}`.
- Waiting for the user to approve? Pass `wait` (up to 25 s) on `search` or `suggest_service` instead of polling.
- Errors have a hint. Follow it.
