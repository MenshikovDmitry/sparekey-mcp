# Changelog

All notable changes are listed here, newest first. Format: [Keep a Changelog](https://keepachangelog.com/en/1.1.0/); versions follow [SemVer](https://semver.org) (see Versioning in the README). Breaking changes are marked **Breaking**.

## [Unreleased]

### Added
- Docker Compose file (`deploy/compose/compose.yaml`) as an install option: non-root, read-only root, no capabilities, ports on localhost.
- Tab icon for the admin UI.

### Changed
- `http_request`: `*` in `pick` maps over a list and flattens, so nested lists give one row per element (`items.*.lines.*.{sku,qty}`); the description shows that an index after a mapped list applies inside each element.
- `http_request`: optional `tidy` turns decimal strings into numbers without trailing zeros and midnight datetimes into dates.
- `http_request`: a result that fits shows its size (`size: N of M chars`).
- `search`: `wait` is capped at 25 s (many MCP clients time out at 30 s). With nothing allowed but suggestions pending, the hint says how many wait for review; a service without an API spec gets a hint to import one.
- A denied call on a path that already waits for review says so, instead of asking the agent to propose it again.
- Check connection: sparekey tries your path, then a few common ones that need a token, with `/api` and `/v1` added or removed, then a couple of health paths. At most 8 requests, one a second, on the service's own origin, stopping at the first clear answer: Connected, Token refused, Server reached but no API found, or Can't connect. When the API answers below another base URL, one click fixes it. Once connected, it looks for an OpenAPI description at two common places and offers to import it. The paths tried are under a details toggle.

## [0.1.0] - 2026-12-15

First release, licensed under AGPL-3.0-only. Single admin user, bearer agent keys.

### Added
- MCP server (Streamable HTTP, stateless) with four tools: `list_services`, `search`, `http_request`, `suggest_paths`.
- Token injection server-side; tokens encrypted at rest (AES-256-GCM, master key outside the database) and, in a secure context, encrypted in the browser before sending.
- Allow/deny rules per method and path, default deny; agent suggestions that you approve or decline in the UI.
- Compact output for agents, per-call budget, handles for paging through big responses, structured errors with `kind`, `hint` and `retryable`.
- Redaction of token echoes in responses; SSRF guards for link-local, metadata and loopback addresses.
- Admin UI: services with connection test, rules tree, suggestions, agent keys, audit log and usage page.
- Docker image (amd64, arm64) and an example Kubernetes manifest.
- Numbered, forward-only database migrations; a release refuses a database written by a newer one.

[Unreleased]: https://github.com/MenshikovDmitry/sparekey-mcp/compare/v0.1.0...HEAD
[0.1.0]: https://github.com/MenshikovDmitry/sparekey-mcp/releases/tag/v0.1.0
