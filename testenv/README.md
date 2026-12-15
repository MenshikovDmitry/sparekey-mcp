# Test environment

Everything here uses dummy credentials on a private Docker network.

```sh
mkdir -p secrets
docker run --rm sparekey-mcp:dev genkey > secrets/master_key   # after build-image.sh
echo -n 'test-admin-pass-1' > secrets/admin_password
./build-image.sh
docker compose up -d && ./setup.sh          # sample notes API + an agent key
KEY=<agent-key> node mcp-e2e.mjs             # MCP end-to-end checks
KEY=<agent-key> node files-e2e.mjs           # files, images, uploads, file URLs
KEY=<agent-key> node suggest-e2e.mjs suggest  # then approve GET /notes and GET /notes/{id}, decline POST /notes, and:
KEY=<agent-key> node suggest-e2e.mjs verify
```

`suggest-e2e.mjs` needs a second service, `notes-nospec`: the same API with no
spec and only `GET /echo` allowed (create it in the UI).

UI test: `ui/ui-test.py` is a Playwright (Python) script; run it in the
`mcr.microsoft.com/playwright/python` image with `--network host`, `KEY` set
and a volume on `/out` for the screenshots.

## Single sign-on and OAuth

`compose.sso.yaml` adds a local OpenID provider (Dex, users
`admin@example.com` and `friend@example.com`, password `dummy-dex-pass-1`) and
turns on single sign-on and OAuth for MCP clients. The browser has to reach
Dex as `dex`, so the Playwright container gets `--add-host dex:127.0.0.1`.

```sh
docker compose -f compose.yaml -f compose.sso.yaml up -d && KEY=$(./setup.sh | tail -1)
node oauth-e2e.mjs start                      # registers a client, prints its sign-in URL
AUTH_URL=<that URL> python -I ui/ui-sso-test.py 1   # signs in through Dex, sets a key rule, approves the client
node oauth-e2e.mjs finish $(cat ui/out/code)  # trades the code, calls tools, rotates the refresh token
KEY=$KEY node oauth-e2e.mjs key               # the key rule from step 1 blocks GET /notes/2
python -I ui/ui-sso-test.py 2                 # connected apps, a second user, disable, disconnect
```
