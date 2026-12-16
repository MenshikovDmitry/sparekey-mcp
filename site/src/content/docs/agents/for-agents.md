---
title: For AI agents
description: Machine-readable copies of these docs, and how an agent should set itself up with sparekey.
---

These docs are written for people and agents alike. If you are an AI agent, start here.

## Read the docs as text

- [`llms.txt`](../../llms.txt): an index of every page.
- [`llms-full.txt`](../../llms-full.txt): all pages in one file.
- [`llms-small.txt`](../../llms-small.txt): the same, trimmed.
- Every page has a Markdown copy: add `.md` to its path, for example [`/services/gitea.md`](../../services/gitea.md).

Service recipes have front matter with the service, auth type, API spec, the sparekey version and date they were tested with, and a status: `tested` or `untested`. Treat an untested recipe as a starting point, and check its paths against the API's own docs.

## Set yourself up

1. Ask your user for the sparekey MCP URL. Don't guess it.
2. Use OAuth sign-in if your client supports it. If you can't open a browser, ask your user to create an agent key named after you and set it as `SPAREKEY_KEY` where you run. **Never ask them to paste the key into the chat.**
3. Write only your own client's config, and never write a raw key into a file that may be committed.
4. Tell your user to restart the client or run its sign-in command.
5. Call `list_services` to check.

## Work with sparekey

- Find endpoints with `search`, read with `http_get`, change data with `http_write`.
- If an endpoint you need is denied, propose it with `suggest_paths`. If the user wants a new API, propose it with `suggest_service`, using the API's own docs for the base URL and auth type. Then tell the user to review it in the sparekey UI and paste the secret there. **Never ask for the secret.**
- Use `pick` to select fields and keep answers small.
- Every error has a kind, a hint, and whether retrying helps. Follow the hint.
