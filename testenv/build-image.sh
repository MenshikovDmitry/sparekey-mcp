#!/bin/sh
# Builds sparekey-mcp:dev from a vendored copy (works without network inside the build).
set -e
SRC=$(cd "$(dirname "$0")/.." && pwd)
TMP=$(mktemp -d)
cp -r "$SRC/." "$TMP/"
rm -rf "$TMP/testenv"
(cd "$TMP" && go mod vendor && docker build -q -t sparekey-mcp:dev .)
rm -rf "$TMP"
