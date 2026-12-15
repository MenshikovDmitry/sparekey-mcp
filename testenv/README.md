# Test environment

Everything here uses dummy credentials on a private Docker network.

```sh
mkdir -p secrets
docker run --rm sparekey-mcp:dev genkey > secrets/master_key   # after build-image.sh
echo -n 'test-admin-pass-1' > secrets/admin_password
./build-image.sh
docker compose up -d && ./setup.sh          # sample notes API + an agent key
KEY=<agent-key> node mcp-e2e.mjs             # MCP end-to-end checks
KEY=<agent-key> node suggest-e2e.mjs suggest  # then approve GET /notes and GET /notes/{id}, decline POST /notes, and:
KEY=<agent-key> node suggest-e2e.mjs verify
```

Optional: `compose.gitea.yaml` (Gitea) and `compose.firefly.yaml` (Firefly III;
run `firefly/make-nginx-template.sh` first on hosts without IPv6), then
`setup-uat.sh` to register them for agent testing.
