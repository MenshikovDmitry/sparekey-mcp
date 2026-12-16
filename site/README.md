# sparekey docs site

The documentation website, built with [Astro Starlight](https://starlight.astro.build). Pages are Markdown in `src/content/docs/`.

```sh
cd site
npm ci
npm run dev       # http://localhost:4321/sparekey-mcp/
npm run build     # static site in dist/, with search, llms.txt and a .md copy of every page
```

`SITE` and `BASE` override the address the site is built for (default `https://menshikovdmitry.github.io` and `/sparekey-mcp`).

## Writing pages

- Short and skimmable: lead with the point, then bullets, tables and code blocks. Paragraphs of two sentences at most.
- Link between pages with relative links (`../security/`), so they work under any base path.
- Use placeholder hosts such as `app.example.com`, never a real one.
- Name buttons and menus exactly as the admin UI does, in bold.
- `docs/quickstart.md` at the repository root is generated from `internal/clients/clients.json`. The client pages here link to it rather than copy it.

## Service recipes

One page per app in `src/content/docs/services/`, with these sections: What you can do, Before you start, Add the service, Suggested rules, Try it, Gotchas, Known limitations, Remove it.

Front matter:

```yaml
service: Gitea                 # shown on the Services page
auth: Bearer token             # the auth type, as the admin UI names it
spec: where the OpenAPI spec is, or "none"
tested: Gitea 1.25 with sparekey 0.1.0, 2026-12-15   # only after a real run
status: tested                 # tested, community or untested
```

An untested recipe starts with the `:::caution[Untested]` note and has no `tested` line. Add new recipes to the sidebar in `astro.config.mjs`.

## Deploying

`.github/workflows/docs.yml` builds the site on every change. It deploys to GitHub Pages from `main` only after Pages is turned on (source: GitHub Actions) and the repository variable `DOCS_DEPLOY` is set to `true`.

## Logos

`src/data/logos.ts` holds brand marks from [Simple Icons](https://simpleicons.org) (CC0-1.0). The marks belong to their owners and only name the apps. An app with no Simple Icons mark (Manyfold, Azure DevOps), or only a wide wordmark (Synology), gets a letter tile. To add one: generate its entry from the `simple-icons` npm package (title, `hex`, `path`) in the same shape, then list its id under `logos:` in the recipe's front matter.
