#!/bin/bash
set -euo pipefail
umask 077
: "${CANTEEN_DATE:?}" "${CANTEEN_CANTEEN_PASSWORD:?}" "${CANTEEN_CATALOG_URL:?}"
: "${CANTEEN_DB_ID:?}" "${CANTEEN_DB_SECRET:?}" "${CANTEEN_DB_CERT_B64:?}" "${CANTEEN_DB_KEY_B64:?}" "${CANTEEN_PUSH_B64:?}"
export CANTEEN_STORE=render CANTEEN_PRODUCTION=1 CANTEEN_NO_EMAIL=1
export XDG_CONFIG_HOME
XDG_CONFIG_HOME=$(mktemp -d)
cd "$XDG_CONFIG_HOME"
export CANTEEN_DB_CERT="$PWD/cert.pem"
mkdir CanteenSlots
printf '%s' "$CANTEEN_DB_CERT_B64" | base64 -d >cert.pem
printf '%s' "$CANTEEN_DB_KEY_B64" | base64 -d >key.pem
printf '%s' "$CANTEEN_PUSH_B64" | base64 -d >CanteenSlots/push.json
unset CANTEEN_DB_CERT_B64 CANTEEN_DB_KEY_B64 CANTEEN_PUSH_B64
cat >extenddb.toml <<TOML
[server]
bind_addr = "127.0.0.1"
port = 25438
[server.tls]
cert_path = "$PWD/cert.pem"
key_path = "$PWD/key.pem"
[storage]
backend = "postgres"
[storage.postgres]
TOML

# A failed child must stop the container so the platform can restart both.
cleanup() {
  trap - EXIT
  if [[ -n ${web:-} ]]; then kill "$web" 2>/dev/null || true; fi
  kill "$adapter" 2>/dev/null || true
  wait || true
  rm -f cert.pem key.pem CanteenSlots/push.json extenddb.toml
}
env -i PATH="$PATH" HOME="$PWD" EXTENDDB__STORAGE__POSTGRES__CONNECTION_STRING="$CANTEEN_CATALOG_URL" extenddb serve --foreground &
adapter=$!
trap cleanup EXIT
trap 'exit 0' TERM INT
unset CANTEEN_CATALOG_URL
for ((i=0; i<90; i++)); do
  kill -0 "$adapter" || exit 1
  if extenddb healthcheck --port 25438 >/dev/null 2>&1; then
    canteen &
    web=$!
    wait -n "$web" "$adapter" || exit 1
    exit 1
  fi
  sleep 1
done
echo "Adapter startup timed out" >&2
exit 1
