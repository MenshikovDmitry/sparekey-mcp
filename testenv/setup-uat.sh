#!/bin/sh
# Registers Gitea and Firefly III for the fresh-agent rounds and prints a new
# agent key. Tokens come from files (dummy test-instance tokens).
#   GITEA_TOKEN_FILE=... FIREFLY_TOKEN_FILE=... FIREFLY_SPEC=... ./setup-uat.sh
set -e
A=${ADMIN:-http://127.0.0.1:8081}
J="Content-Type: application/json"
C=$(mktemp)
curl -sf -c "$C" -H "$J" -d '{"user":"admin","password":"test-admin-pass-1"}' $A/api/login >/dev/null
mk() { curl -sf -b "$C" -H "$J" -d "$1" $A/api/services | jq -r .id; }
tok() { jq -n --rawfile t "$2" '{value:($t|rtrimstr("\n"))}' | curl -sf -b "$C" -H "$J" -X PUT -d @- $A/api/services/$1/secret/token >/dev/null; }
# Gitea: URL + token only (the dead-simple path); the agent proposes endpoints.
G=$(mk '{"name":"git","description":"Gitea code hosting","base_url":"http://gitea:3000/api/v1","auth_type":"header","auth_name":"Authorization","auth_prefix":"token ","allow_private":true,"allow_http":true}')
tok $G "$GITEA_TOKEN_FILE"
# Firefly with a spec and read-only rules.
F=$(mk '{"name":"firefly","description":"Firefly III personal finance (read-only)","base_url":"http://firefly:8080/api","auth_type":"bearer","allow_private":true,"allow_http":true}')
tok $F "$FIREFLY_TOKEN_FILE"
jq -n --rawfile t "$FIREFLY_SPEC" '{text:$t}' | curl -sf -b "$C" -H "$J" -d @- $A/api/services/$F/spec | jq -c '{operations}' >&2
curl -sf -b "$C" -H "$J" -X PUT -d '[{"method":"GET","pattern":"/v1/**","effect":"allow"}]' $A/api/services/$F/rules >/dev/null
# Firefly with nothing allowed and no spec.
R=$(mk '{"name":"firefly-raw","description":"Firefly III personal finance","base_url":"http://firefly:8080/api","auth_type":"bearer","allow_private":true,"allow_http":true}')
tok $R "$FIREFLY_TOKEN_FILE"
curl -sf -b "$C" -H "$J" -d "{\"name\":\"${KEY_NAME:-uat-agent}\"}" $A/api/keys | jq -r .key
rm -f "$C"
