#!/usr/bin/env bash
# Exercise the combined working files without touching either live preview.
set -euo pipefail
cd -- "$(dirname -- "${BASH_SOURCE[0]}")/../.."
build=$(mktemp -d)
cp -R main.go go.{mod,sum} internal web "$build/"
# Change only the private copy. Keep the application's loopback restriction.
sed -i 's/:8081/:18281/g; s/:8091/:18291/g' "$build/internal/server/server.go"
(cd "$build" && go build -o review .)
export CANTEEN_STORE=local EXTENDDB_ENDPOINT=http://127.0.0.1:18080
CANTEEN_DATE=$(TZ=Asia/Kolkata date -d '+2 days' +%Y%m%d)
CANTEEN_REHEARSAL=$(tr -d '-' </proc/sys/kernel/random/uuid)
export CANTEEN_DATE CANTEEN_REHEARSAL
"$build/review" &
pid=$!
trap 'kill "$pid" 2>/dev/null || true' EXIT
for attempt in {1..60}; do
    kill -0 "$pid"
    if curl -fs http://127.0.0.1:18281/api/session >/dev/null &&
       curl -fs http://127.0.0.1:18291/api/session >/dev/null; then
        node scripts/qa/recovery.cjs
        exit
    fi
    sleep 0.5
done
echo "Timed out waiting for the isolated preview" >&2
exit 1
