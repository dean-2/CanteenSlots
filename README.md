# Canteen Slots

Reserve one serving at a campus winter fair and return when the kitchen is ready. This local demo uses fictional accounts and makes no payments. The student and operator interfaces are embedded in one Go binary. The AWS SDK for Go v2 sends DynamoDB transactions to AWS ExtendDB in Docker. No cloud account is required.


![Canteen Slots winter fair](winter-fair.png)

## Linux combined rehearsal

Install Go 1.27.1, Docker Engine with Compose v2 and a recent browser. Start in this directory with ports 18080, 8081 and 8091 free. If this machine already runs the project's ExtendDB on 18080, reuse it by skipping the Compose command.

```sh
docker compose up -d --no-recreate --wait db
export CANTEEN_STORE=local EXTENDDB_ENDPOINT=http://127.0.0.1:18080
export CANTEEN_DATE=$(TZ=Asia/Kolkata date -d '+2 days' +%Y%m%d)
export CANTEEN_REHEARSAL=$(tr -d '-' </proc/sys/kernel/random/uuid)
go run .
```

Keep the same rehearsal ID and service date to see the same data after restart. Run only `go run .` again in that shell. Compose persists data in a named volume. A new ID selects a separate table. Keep this demo on loopback. Its local sign-in hints are intended for testing only.

## Student registration

Choose **Create account** on the student portal. Use fictional test data, a unique email and a roll number. Use a test password of at least eight characters and at most 72 UTF-8 bytes. Sign in with the email after registration. This demo validates format and uniqueness. It does not verify email ownership or college enrollment. Staff accounts are provisioned separately. Expand **Local demo** to use the original three accounts.

Accounts persist across service dates within the same rehearsal ID. Orders belong to the selected date. Starting a fresh rehearsal creates a separate account namespace. Managed mode does not enable self-registration.

## Try it

1. Open [Student](http://127.0.0.1:8081) as Asha and in a separate browser profile as Dev. Open [Operator](http://127.0.0.1:8091) as Canteen. Use the local hints.
2. Have Asha reserve Masala Noodles in the first window. Reload to see the same ticket. Dev should see that window full even for another dish. The kitchen should have 19 servings left.
3. In Controls, add a ten-minute delay. In Orders, mark the order ready. Check the student's updated ticket after each action. Notifications are optional.
4. Verify a wrong code is rejected, then collect with the ticket code. Check history and activity. Collection should leave 19 servings.

## Running the demo again

The service date uses IST. Bookings close when each window starts. A new rehearsal ID isolates both accounts and orders. Keep your original shell open to reuse its settings. Use separate browser profiles for two students because tabs in the same profile share a session. Sign in again after restarting the server.

With ExtendDB already running, `./preview-ui.sh` creates a fresh rehearsal from this checkout using a date two days ahead. Pass a future date as YYYYMMDD to override it. This shortcut uses the same two ports as the manual setup. Run only one instance on those ports. If another demo already owns them, use the automated suites below for independent testing.

### Windows PowerShell

With Docker Desktop and Go installed, start the database and run the preview from a Git checkout.

```powershell
docker compose up -d --no-recreate --wait db
./preview-ui.ps1
```

The PowerShell preview uses the committed backend at HEAD and the current UI. The primary tested environment is Linux.

## How the project fits together

| Area | Files |
| --- | --- |
| Embedded student and staff portals | [index.html](index.html), [app.js](app.js), [sw.js](sw.js) |
| Startup, authentication and routing | [main.go](main.go), [fair.go](fair.go), [registration.go](registration.go) |
| Reservation transaction and pickup codes | [booking.go](booking.go), [store.go](store.go), [pickup.go](pickup.go) |
| Operator controls, inventory and images | [actions.go](actions.go), [menu.go](menu.go), [images.go](images.go) |
| Notifications and storage selection | [alerts.go](alerts.go), [cloud.go](cloud.go) |
| Verification | Go tests alongside source, [browser tests](qa/) and [restart probe](restart-check.sh) |


## Reservation guarantees

The browser saves the booking request ID, window, item ID and item details version before submitting. The Go server derives the owner from the session. The UI includes the displayed account in X-Canteen-Account on authenticated writes. A mismatch returns HTTP 409 SESSION_CHANGED before mutation. The client reloads and keeps the pending request for the original account. Always test the updated UI and backend together. Older builds lack this protection. One signed AWS SDK transaction against local ExtendDB conditionally consumes a window spot, inserts the booking snapshot, claims the active order, consumes daily inventory and reserves the pickup code. Each write must succeed. A retry recovers a committed booking before checking current stock. Collection releases only the active claim. Code uniqueness covers one event table, including collected tickets.

Use fresh tables during review. Before upgrading existing event data, stop older writers. The backend checks and backfills historical pickup claims. Conflicting records require manual review. Never reset the event to bypass a conflict. The illustrated social preview is available on both updated local portals at `/winter-fair.png`. A local origin cannot provide a publicly fetchable link preview.

## Verification on Linux

Use the pinned Compose database on loopback. Tests use independent fixtures. Leave the persistence test variables unset for normal runs. The browser suites need Node.js 20 or later, npm and Chromium at `/usr/bin/chromium`. The application itself has no Node.js runtime dependency. Browser tests use [Playwright Core](https://github.com/microsoft/playwright) under Apache-2.0. The pinned version is in [qa/package-lock.json](qa/package-lock.json).

```bash
export CANTEEN_STORE=local EXTENDDB_ENDPOINT=http://127.0.0.1:18080
unset CANTEEN_TEST_TABLE CANTEEN_EXPECT_CODE CANTEEN_TEST_PORT
go mod verify
go build -o /dev/null .
go vet ./...
go vet -tags=integration ./...
go test -count=1 ./...
go test -race -tags=integration -count=1 ./...
npm ci --prefix qa --ignore-scripts
node --check app.js
node --check sw.js
node qa/notifications.cjs
./qa/registration.sh
./qa/recovery.sh
./restart-check.sh
```

The Go race detector requires a supported platform and C compiler. Registration uses ports 18481 and 18491. Recovery uses 18281 and 18291. Each suite starts a private server. The registration suite covers login after a process restart and a date change. Recovery covers an interrupted reservation, cross-account retries and denied notifications.

The normal Go suite skips TestPersistence. The Linux restart script runs both phases using a disposable container on a random loopback port. It needs Docker access and may invoke sudo for Docker. The older PowerShell restart script restarts the Compose database itself. Avoid it during a shared demo.

## Scope and privacy

Use fictional data only. Registration checks format and uniqueness, without email or enrollment verification. Passwords are bcrypt hashed. There is no password reset or login throttling. Sessions and push bindings are held in memory. The server stores private Web Push keys under the user configuration directory in CanteenSlots/push.json. Keep that file outside version control.

The app binds to loopback. Keep the development database private. A public service would need a separate hosting and security review. The optional managed DynamoDB mode in [cloud.go](cloud.go) requires a pre-existing table and credentials, disables registration and does not host the web app. No AWS account is needed for the local workflow.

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

For a replacement check, leave the delay notification untouched and keep the student tab closed. Mark that same booking ready. Verify Ready replaces the earlier estimate, then reopen tracking and collect the order. The worker now displays each update under a fresh tag before closing earlier pickup alerts. This passed twice in Android Chrome using the browser notification list. The earlier worker sometimes left the delay visible. Sign-out and observed collection also clear displayed pickup alerts when the browser supports it. A push already in transit can still arrive later.
