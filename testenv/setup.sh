#!/bin/sh
# Registers the sample API through the admin API (what the UI does) and
# creates an agent key. Prints the key on the last line.
set -e
A=${ADMIN:-http://127.0.0.1:8081}
J="Content-Type: application/json"
C=$(mktemp)
curl -sf -c "$C" -H "$J" -d '{"user":"admin","password":"test-admin-pass-1"}' $A/api/login >/dev/null
SVC=$(curl -sf -b "$C" -H "$J" -d '{"name":"notes","description":"Sample notes API","base_url":"http://notes-api:9000","auth_type":"bearer","allow_private":true,"allow_http":true,"max_resp_kb":16,"file_urls":true}' $A/api/services | jq -r .id)
curl -sf -b "$C" -H "$J" -X PUT -d '{"value":"dummy-notes-token-123"}' $A/api/services/$SVC/secret/token >/dev/null
curl -sf -b "$C" -H "$J" -d '{"url":"http://notes-api:9000/openapi.json"}' $A/api/services/$SVC/spec | jq -c . >&2
curl -sf -b "$C" -H "$J" -X PUT -d '[
 {"method":"GET","pattern":"/notes/**","effect":"allow"},
 {"method":"POST","pattern":"/notes","effect":"allow"},
 {"method":"PUT","pattern":"/notes/{id}","effect":"allow"},
 {"method":"DELETE","pattern":"/notes/{id}","effect":"deny"},
 {"method":"GET","pattern":"/echo","effect":"allow"},
 {"method":"GET","pattern":"/redirect","effect":"allow"},
 {"method":"GET","pattern":"/big","effect":"allow"},
 {"method":"GET","pattern":"/errors/**","effect":"allow"},
 {"method":"GET","pattern":"/leak/**","effect":"allow"},
 {"method":"GET","pattern":"/files/**","effect":"allow"},
 {"method":"POST","pattern":"/files","effect":"allow"},
 {"method":"GET","pattern":"/images/**","effect":"allow"}
]' $A/api/services/$SVC/rules | jq -c 'length' >&2
curl -sf -b "$C" -H "$J" -d '{"name":"metamcp-test"}' $A/api/keys | jq -r .key
rm -f "$C"
