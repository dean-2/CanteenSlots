#!/usr/bin/env bash
# Probe the integrated backend using its own ExtendDB container and random port.
set -euo pipefail
cd -- "$(dirname -- "${BASH_SOURCE[0]}")/.."
grep -q CANTEEN_TEST_PORT internal/server/booking_integration_test.go || exit 1
engine=(docker)
if ! docker info >/dev/null 2>&1; then engine=(sudo docker); fi
image=$(docker compose config --images)
[[ $image == extenddb/extenddb-dev@sha256:* ]] || exit 1
container=$("${engine[@]}" run --rm -d -p 127.0.0.1::18080 "$image")
trap '"${engine[@]}" stop "$container" >/dev/null' EXIT
export EXTENDDB_ENDPOINT=http://127.0.0.1:18080 CANTEEN_STORE=local
CANTEEN_TEST_TABLE=CanteenTest_$(tr -d '-' </proc/sys/kernel/random/uuid)
export CANTEEN_TEST_TABLE
unset CANTEEN_EXPECT_CODE
probe() {
    local address
    address=$("${engine[@]}" port "$container" 18080/tcp)
    [[ $address == 127.0.0.1:* ]] || exit 1
    export CANTEEN_TEST_PORT="${address##*:}"
    for attempt in {1..60}; do
        if curl -s --max-time 2 "http://$address/" >/dev/null; then
            go test -tags=integration -count=1 -v -run '^TestPersistence$' ./internal/server
            return
        fi
        sleep 1
    done
    echo 'ExtendDB did not start' >&2
    return 1
}
result=$(probe) || { echo 'Persistence setup failed' >&2; exit 1; }
[[ $result =~ StoredCode=([A-Z2-7]{8}) ]] || exit 1
export CANTEEN_EXPECT_CODE="${BASH_REMATCH[1]}"
echo 'Persistence setup passed'
"${engine[@]}" restart "$container" >/dev/null
probe
