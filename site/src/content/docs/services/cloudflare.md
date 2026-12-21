---
title: Cloudflare
description: Agent reads your zones and DNS records, without your API token.
service: Cloudflare
auth: Bearer token
spec: published by Cloudflare (cloudflare/api-schemas on GitHub); large
tested: Cloudflare API v4 (reads only) with sparekey 0.5.1, 2026-12-17
logos: [cloudflare]
status: tested
---

## What you can do

- *"List my zones and the DNS records on each."*
- Check what a hostname points at, whether it is proxied, mail records (MX, SPF, DKIM).
- Changing DNS is possible but not recommended; see [Writes](#writes).

## Before you start

- Cloudflare > **My Profile > API Tokens** > **Create Token** > template **Read all resources**, or custom: **Zone > Zone > Read** and **Zone > DNS > Read**.
- Limit **Zone Resources** to the zones the agent needs.
- The token's own scope is the real lock for DNS. Give it **DNS Edit** only if you will allow writes.

## Add the service

| setting | value |
|---|---|
| API base URL | `https://api.cloudflare.com/client/v4` |
| Auth | **Bearer token** |

No spec import needed: the agent knows the API, and the full spec is very large.

## Suggested rules

```
GET /**    → allow
```

Everything else stays denied.

## Try it

*"Which records on my zone point at the tunnel, and which are proxied?"*

- `GET /zones` → zone ids. `select: result.{id,name,status}`.
- `GET /zones/{zone_id}/dns_records` → records. `select: result.{id,type,name,content,proxied}`.
- `GET /user/tokens/verify` → is the token active.

## Writes

The paths, if you need them:

```
POST   /zones/{zone_id}/dns_records                     # create
PATCH  /zones/{zone_id}/dns_records/{dns_record_id}     # edit
DELETE /zones/{zone_id}/dns_records/{dns_record_id}     # delete
```

Not run in our test. If you allow them:

- Set them to **ask**, never allow. You see each record in the approval before it goes.
- A rule can't limit which record name or type the agent touches. One rule covers every record on the zone, mail records included.
- Safer: a second token with DNS Edit on a test zone only, as its own service.

## Gotchas

- Paging is in `result_info` (`page`, `total_pages`). Pass `page` and `per_page` as query params.
- TXT `content` comes back with its own quotes: `"v=spf1 ..."`.
- Answers carry a `Ratelimit-Policy` header: about 1200 calls per 5 minutes.

## Known limitations

- sparekey's paging hint doesn't read `result_info` yet. The agent sees it in the body.

## Remove it

Delete the service, then the token in **My Profile > API Tokens**.
