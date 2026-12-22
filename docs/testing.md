# Testing Canteen Slots

Run commands from the repository root after [starting ExtendDB](../README.md#run-locally).

Go tests live beside each feature. Run the full suite with `./...` to include them. Tests that exercise several features through the student and staff portals stay in [internal/server](../internal/server/), including the two-phase restart probe used by both shell scripts.

## Linux checks

Use the pinned Compose database on loopback. Tests use independent fixtures. Leave the persistence test variables unset for normal runs. The browser suites need Node.js 20 or later, npm and Chromium at `/usr/bin/chromium`. The application itself has no Node.js runtime dependency. Browser tests use [Playwright Core](https://github.com/microsoft/playwright) under Apache-2.0. The pinned version is in [scripts/qa/package-lock.json](../scripts/qa/package-lock.json).

```bash
export CANTEEN_STORE=local EXTENDDB_ENDPOINT=http://127.0.0.1:18080
unset CANTEEN_TEST_TABLE CANTEEN_EXPECT_CODE CANTEEN_TEST_PORT
go mod verify
go build -o /dev/null .
go vet ./...
go vet -tags=integration ./...
go test -count=1 ./...
go test -race -tags=integration -count=1 ./...
npm ci --prefix scripts/qa --ignore-scripts
node --check web/app.js
node --check web/sw.js
node scripts/qa/notifications.cjs
node scripts/qa/audit.cjs
./scripts/qa/registration.sh
./scripts/qa/email.sh
./scripts/qa/email.sh --no-email
./scripts/qa/recovery.sh
./scripts/restart-check.sh
```

The Go race detector requires a supported platform and C compiler. Registration uses ports 18481 and 18491. Recovery uses 18281 and 18291. Each suite starts a private server. The registration suite covers login after a process restart and a date change. Recovery covers an interrupted reservation, cross-account retries and denied notifications.

The normal Go suite skips TestPersistence. The Linux restart script runs both phases using a disposable container on a random loopback port. It needs Docker access and may invoke sudo for Docker. The older PowerShell restart script restarts the Compose database itself. Avoid it during a shared demo.

## Android Chrome notification rehearsal

Use a fresh combined build and an authorized Android phone with Chrome and internet access. Keep the operator and database ports on the computer. For USB testing, check `adb devices` locally and confirm the intended phone is authorized. Avoid sharing its identifier. Check `adb reverse --list` for existing mappings. For a student rehearsal on host port 8081 with phone port 8384 free, use

~~~bash
adb reverse --no-rebind tcp:8384 tcp:8081
~~~

Open http://127.0.0.1:8384/ in a regular Chrome tab on the phone. Create a fictional student account, check the inline error with mismatched passwords, correct the confirmation and sign in. Reserve a serving and reload to confirm the ticket survives. Tap **Enable pickup alerts** and grant notification permission if desired. Wait for **Alerts on**. Close the tab while keeping the USB connection active.

1. From the operator portal save a ten-minute delay on the booked window. Check for the notification on the phone and tap it. Confirm the correct ticket opens with the revised estimate.
2. Close the ticket tab again. Mark the order ready and check the new notification and its destination. Notifications must omit the pickup code.
3. Complete pickup on the computer and verify the phone shows collected history. Sign out and remove only the temporary mapping created for this test with `adb reverse --remove tcp:8384`.

A successful push service response only establishes acceptance by the provider. Record phone delivery and tap behavior separately. If permission is declined, keep the tracking page open to see updates.

For a second check, leave the delay notification untouched and keep the student tab closed. Mark that same booking ready. Verify that Ready replaces the earlier estimate. Reopen tracking, collect the order and check history. A push already in transit can arrive after sign-out.

## HTTPS account checks

Run `./scripts/qa/email.sh --no-email` to test domain-free signup, rejection of demo credentials and disabled recovery. Run `./scripts/qa/email.sh` for the optional code flow with OpenSSL and the Linux browser prerequisites. It uses ports 18581 and 18591, a temporary certificate, independent local tables and a synthetic inbox in a private build. It waits through the full one-minute cooldown. No Resend credentials or live delivery are needed. The temporary directory is removed on exit. The isolated test tables remain in the local database.


## Audit regression checks

Run `node scripts/qa/audit.cjs` after installing the QA dependencies. Chromium intercepts every request locally. Synthetic sessions and a 320×568 viewport exercise registration errors, CSS zoom, startup failures, retry, stale selection, elapsed tickets, closed windows, delay limits, history cursors and menu draft conflicts. The draft checks cover both availability directions, retaining a selected file, and refreshing untouched price, diet, image and stock fields. CSS zoom does not certify native zoom or assistive technology.

The integration suite includes TestMissedPickupAndDashboard, TestEarlyMissedPickup, TestDashboardPagination and TestDashboardCursorHTTP. Each storage fixture uses its own local table. They cover terminal state, stock and capacity, active-order release, date checks, role visibility, expired delay rejection, insertion between page requests, cursor validation and retries. Verify a physical phone separately when available.
