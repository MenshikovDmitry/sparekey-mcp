---
title: Any other API
description: How to add an API that has no recipe yet, and how to write a recipe for it.
---

sparekey works with any HTTP API. You don't need a recipe, or an OpenAPI spec.

## Let the agent propose it

The quickest way: tell your agent which app you want, and let it read the app's API docs and call `suggest_service`. It proposes the name, base URL, auth type and the endpoints it needs. You review the proposal under **Services**, paste the secret yourself and click **Save and check**. The agent never sees or sends the secret.

## Or add it yourself

1. **API base URL:** the part every endpoint starts with, such as `https://app.example.com/api/v1`. Rules and spec paths are relative to it.
2. **Auth:** pick what the app's docs describe.

   | the docs say | pick |
   |---|---|
   | `Authorization: Bearer <token>` | **Bearer token** |
   | a header such as `X-Api-Key: <key>`, or `Authorization: token <key>` | **API key in a header**, with the header name and value prefix |
   | `?api_key=<key>` in the URL | **API key in the URL** |
   | username and password, or a key as the password | **Username and password (HTTP basic)** |
   | OAuth2 client credentials, client ID and secret | **OAuth2 client ID and secret**, with the token URL |
   | only a login form | **Log in with username and password** (see [session login apps](../session-login-apps/)) |

3. **API spec** (optional): import an OpenAPI 3 or Swagger 2 file by URL or paste it. The agent can then search every endpoint. **Save and check** often finds the spec by itself.
4. **Rules:** start with the read-only preset, then allow writes one at a time as the agent asks for them.

## Questions to ask before you allow writes

- **Is the action in the path?** If one path does everything and the action is in the query or body, as on Synology DSM or a GraphQL API, rules can't separate a read from a delete. Use an account or token with limited rights in the app instead.
- **Can the token be scoped in the app?** Use the narrowest token the app offers. sparekey's rules are a second lock.
- **Does the API return links that carry access?** sparekey redacts common signature parameters such as `sig` and `X-Amz-Signature`. Check for others in the app's answers.

## Write a recipe

If you got an app working, a recipe helps the next person. Recipes live in `site/src/content/docs/services/` in the [repository](https://github.com/MenshikovDmitry/sparekey-mcp). Copy one that is close, and keep the same sections:

1. What you can do
2. Before you start
3. Add the service
4. Suggested rules
5. Try it
6. Gotchas
7. Known limitations
8. Remove it

Fill the front matter honestly: `tested` names the app version, sparekey version and date you actually ran it with, and `status` is `tested` only after a real run. Use placeholder hosts such as `app.example.com`, never your own.
