---
title: Azure DevOps
description: Let an agent read work items, repos and pipelines in Azure DevOps with a personal access token it never sees.
service: Azure DevOps
auth: Username and password (HTTP basic), empty username and the PAT as password
spec: Microsoft publishes Swagger 2 specs per area
status: untested
---

:::caution[Untested]
Nobody has run this recipe against Azure DevOps yet. It is built from Microsoft's REST API documentation and how sparekey works. If you try it, please [tell us](https://github.com/MenshikovDmitry/sparekey-mcp/issues) what worked.
:::

## What you can do

- Ask about work: "Which bugs assigned to me are still active in the current sprint?"
- Read repositories, pull requests and pipeline runs.

## Before you start

1. In Azure DevOps, open **User settings > Personal access tokens** and create a token.
2. Pick only the organization it needs and the narrowest scopes, for example **Work Items: Read** and **Code: Read**.
3. Give it a short expiry. sparekey makes rotating easy: replace the token on the service page and agents don't notice.

## Add the service

Add one service per organization:

| setting | value |
|---|---|
| Name | `devops` |
| API base URL | `https://dev.azure.com/your-org` |
| Auth | **Username and password (HTTP basic)** |
| Username | leave empty |
| Password | your personal access token |

Tick **case-insensitive paths** under **Advanced**. Azure DevOps routes paths in any letter case, so without it an agent could reach `/_APIS/...` around a rule written for `/_apis/...`.

## Suggested rules

Read-only:

```
GET  /*/_apis/wit/**         → allow
POST /*/_apis/wit/wiql       → allow   # work item queries are POST
GET  /*/_apis/git/**         → allow
GET  /*/_apis/pipelines/**   → allow
```

Leave every other `POST`, `PATCH` and `DELETE` denied.

## Gotchas

- **`api-version` is required.** Every call needs a query parameter such as `api-version=7.1`. Tell the agent, or it gets `400` errors.
- **Project in the path.** Most paths start with the project name: `/{project}/_apis/...`. The `*` in the rules above matches any one project; name projects to narrow it.
- **WIQL is a POST.** Work item queries read data but use `POST`, so they need their own rule.

## Known limitations

- Rules match the method and path, not the body. An allowed WIQL query can read any work item the token can see.
- Some areas live on other hosts, such as `vssps.dev.azure.com`. Each host is its own service in sparekey.

## Remove it

Delete the service under **Services**, then revoke the token under **User settings > Personal access tokens**.
