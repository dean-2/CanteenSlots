#!/usr/bin/env bash
# Private TLS build with a synthetic mailbox. No live credentials or network mail.
set -euo pipefail
cd -- "$(dirname -- "${BASH_SOURCE[0]}")/../.."
build=$(mktemp -d)
trap 'if [[ -n ${pid:-} ]]; then kill "$pid" 2>/dev/null || true; fi; rm -rf -- "$build"' EXIT
cp -R main.go go.{mod,sum} internal web "$build/"
export CANTEEN_STORE=local EXTENDDB_ENDPOINT=http://127.0.0.1:18080
export CANTEEN_DATE=$(TZ=Asia/Kolkata date -d '+2 days' +%Y%m%d)
unset CANTEEN_REHEARSAL CANTEEN_NO_EMAIL
export CANTEEN_PRODUCTION=1 CANTEEN_CANTEEN_PASSWORD=operator-test-only
if [[ ${1:-} == --no-email ]]; then
  unset RESEND_API_KEY CANTEEN_MAIL_FROM
  export CANTEEN_NO_EMAIL=1
else
  export RESEND_API_KEY=dummy CANTEEN_MAIL_FROM=sender@example.invalid
fi
export CANTEEN_TLS_CERT="$build/cert.pem" CANTEEN_TLS_KEY="$build/key.pem"
export TEST_INBOX="$build/inbox"
openssl req -x509 -newkey rsa:2048 -nodes -days 1 -subj /CN=localhost -keyout "$CANTEEN_TLS_KEY" -out "$CANTEEN_TLS_CERT" 2>/dev/null
id=$(tr -d '-' </proc/sys/kernel/random/uuid)
sed -i "s/:8080/:18581/g; s/:8090/:18591/g; s/CanteenVerifiedV2/CanteenMailTest_${id}_verified/g; s/CanteenUnverifiedV2/CanteenMailTest_${id}_unverified/g" "$build/internal/server/server.go"
sed -i '/^func resend(/a\ return func(_ context.Context, _, _, code string) error {return os.WriteFile(os.Getenv("TEST_INBOX"),[]byte(code),0600)}' "$build/internal/server/email.go"
sed -i '/^import (/a\ "os"' "$build/internal/server/email.go"
grep -q TEST_INBOX "$build/internal/server/email.go"
(cd "$build" && go build -o test-server .)
"$build/test-server" &
pid=$!
node scripts/qa/email.cjs "$id"
