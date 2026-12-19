---
title: Firefly III
description: Agent reads and categorises transactions in Firefly III, without your token.
service: Firefly III
auth: Bearer token
spec: Firefly III API documentation (OpenAPI)
tested: Firefly III with sparekey 0.1 to 0.3, December 2026; reads again on Firefly III 6.7.20 with sparekey 0.5.1, 2026-12-17
logos: [fireflyiii]
status: tested
---

## What you can do

- *"What did I spend on groceries last month?"*
- Categorise transactions, with one write rule.

## Before you start

- Firefly III > **Options > Profile > OAuth** > **Personal Access Token**.
- It has your full rights and can't be scoped. The rules are the only lock.

## Add the service

| setting | value |
|---|---|
| API base URL | `https://firefly.example.com/api` |
| Auth | **Bearer token** |

Import Firefly III's OpenAPI file so the agent sees query params (`start`, `end`, `limit`).

## Suggested rules

```
GET /v1/**                  → allow
PUT /v1/transactions/{id}   → allow   # to categorise
```

## Try it

*"List last month's uncategorised transactions and suggest a category for each."*

Read: `GET /v1/transactions?start=2026-11-01&end=2026-11-30&limit=500`

Write:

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

- `{id}` is the **group** id. The split's `transaction_journal_id` goes in the body.
- A group can hold several splits. `transactions.0` reads only the first.
- `apply_rules: false` stops Firefly's own rules overwriting the change.
- Paging: sparekey reads Firefly's `meta.pagination` and tells the agent the next `page`. Select the fields you need: `data.{id,attributes.transactions.0.description,attributes.transactions.0.amount}`.
- Amounts come as strings with 12 decimals (`"40.450000000000"`); sparekey shortens them (`tidy`, on by default).
- Your token reaches real money data. To try writes, create a throwaway asset account first and only touch that; `POST /v1/accounts` and `POST /v1/transactions` set to **ask** keep it in your hands.

## Known limitations

- An allowed `PUT` can change any field, not just the category.

## Remove it

Delete the service, then revoke the token under **Options > Profile > OAuth**.
