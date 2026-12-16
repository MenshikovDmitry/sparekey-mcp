---
title: Firefly III
description: Let an agent read and categorise transactions in Firefly III without seeing your personal access token.
service: Firefly III
auth: Bearer token
spec: Firefly III API documentation (OpenAPI)
tested: Firefly III (version not recorded) with sparekey 0.1 to 0.3, December 2026
status: tested
---

## What you can do

- Ask about spending: "What did I spend on groceries last month?"
- Let an agent suggest or set categories on uncategorised transactions, one rule at a time.
- Keep accounts, budgets and deletes out of reach.

## Before you start

1. In Firefly III, open **Options > Profile > OAuth** and create a **Personal Access Token**. Copy it once.
2. The token has your user's full rights. sparekey's rules are what limit the agent, so plan them before you allow any write.
3. Your API base URL is `https://firefly.example.com/api`.

## Add the service

| setting | value |
|---|---|
| Name | `firefly` |
| API base URL | `https://firefly.example.com/api` |
| Auth | **Bearer token** |
| Token | your personal access token |

Under **Advanced**, check **private/LAN address** if Firefly III is on your network. Click **Save and check**.

Import Firefly III's OpenAPI file under **API spec** if you have it: the agent then sees query parameters such as `start`, `end` and `limit`. A spec generated from routes alone may leave them out.

## Suggested rules

Read-only first:

```
GET /v1/** → allow
```

To let the agent categorise transactions, add one write:

```
PUT /v1/transactions/{id} → allow
```

## Try it

Ask your agent: *"List last month's transactions with no category, and suggest one for each."*

It reads `GET /v1/transactions?start=2026-11-01&end=2026-11-30&limit=500`, and with `pick` it can keep the answer to the fields it needs.

To set a category, it sends:

```json
PUT /v1/transactions/{id}
{
  "apply_rules": false,
  "transactions": [
    { "transaction_journal_id": "1234", "category_name": "Groceries" }
  ]
}
```

## Gotchas

- **Group id, not journal id.** The `{id}` in `/v1/transactions/{id}` is the transaction group. Each split inside it has its own `transaction_journal_id`, which goes in the body.
- **Splits.** A group can hold several splits. A pick such as `data.*.attributes.transactions.0` reads only the first, so check for more before you change one.
- **`apply_rules: false`** stops Firefly III's own rules from rewriting the change you just made.
- **Big answers.** `limit=500` on a busy month is large. sparekey cuts it to fit and gives the agent a handle to read the rest.

## Known limitations

- An allowed `PUT /v1/transactions/{id}` can change any field of a transaction, not only the category. Review what the agent proposes before you allow it.
- The personal access token can't be scoped in Firefly III, so the rules are the only lock.

## Remove it

Delete the service under **Services**, then revoke the token in Firefly III under **Options > Profile > OAuth**.
