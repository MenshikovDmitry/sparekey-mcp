---
title: Azure DevOps
description: Agent reads work items, repos and pipelines, without your PAT.
service: Azure DevOps
auth: Username and password (HTTP basic), empty username and the PAT as password
spec: Microsoft publishes Swagger 2 specs per area
status: untested
---

:::caution[Untested]
Built from Microsoft's REST API docs. Not yet run. [Tell us](https://github.com/MenshikovDmitry/sparekey-mcp/issues) if you try it.
:::

## Before you start

- **User settings > Personal access tokens** > new token.
- One organization, narrow scopes (e.g. **Work Items: Read**, **Code: Read**), short expiry.

## Add the service

One service per organization:

| setting | value |
|---|---|
| API base URL | `https://dev.azure.com/your-org` |
| Auth | **Username and password (HTTP basic)** |
| Username | empty |
| Password | the PAT |
| **Advanced** | tick **case-insensitive paths** |

Without case-insensitive paths, `/_APIS/...` could slip past a rule for `/_apis/...`.

## Suggested rules

```
GET  /*/_apis/wit/**         → allow
POST /*/_apis/wit/wiql       → allow   # queries are POST
GET  /*/_apis/git/**         → allow
GET  /*/_apis/pipelines/**   → allow
```

## Gotchas

- Every call needs `api-version=7.1` (or similar), or `400`.
- Paths start with the project: `/{project}/_apis/...`.
- WIQL reads data but is a `POST`.

## Known limitations

- An allowed WIQL query reads any work item the PAT can see.
- Other hosts (e.g. `vssps.dev.azure.com`) need their own service.

## Remove it

Delete the service, then revoke the PAT.
