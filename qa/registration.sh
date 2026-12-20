#!/usr/bin/env bash
# Exercise startup and persistence on a unique local rehearsal.
set -euo pipefail
cd -- "$(dirname -- "${BASH_SOURCE[0]}")/.."
build=$(mktemp -d)
cp ./*.go go.{mod,sum} index.html app.js sw.js winter-fair.png "$build/"
sed -i 's/:8081/:18481/g; s/:8091/:18491/g' "$build/main.go"
(cd "$build" && go build -o review .)
export CANTEEN_STORE=local EXTENDDB_ENDPOINT=http://127.0.0.1:18080
export CANTEEN_DATE=$(TZ=Asia/Kolkata date -d '+2 days' +%Y%m%d)
export CANTEEN_REHEARSAL=$(tr -d '-' </proc/sys/kernel/random/uuid)
node qa/registration.cjs "$build/review"
