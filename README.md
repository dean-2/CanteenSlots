# Canteen Slots

Reserve a serving at Frostbite Kitchen, leave the winter fair queue and return when the kitchen is ready. This is a single-stall demo with fictional accounts and local data. There are no payments or actual food orders.


**Current student registration build** — [Linux combined rehearsal](#linux-combined-rehearsal). The five-account instructions and API notes below cover the older main-only Go build.

## Student registration

On the combined local build choose **Create account** on the student portal. Use fictional test data, a unique email and a roll number. Use a test password of at least eight characters and at most 72 UTF-8 bytes. Sign in with the email after registration. This demo validates format and uniqueness. It does not verify email ownership or college enrollment. Staff accounts are provisioned separately. Expand **Local demo** to use the original three accounts.

Accounts persist across service dates within the same rehearsal ID. Orders belong to the selected date. Starting a fresh rehearsal creates a separate account namespace. Managed mode does not enable self-registration.

## First manual test

Use a fresh combined rehearsal. Sign in with the on-screen local hints. Use separate browser profiles for Asha and Dev. Keep the operator in a third tab. This walkthrough consumes one serving and one spot.

1. In Canteen → Menu, check that Masala Noodles has 20 servings. In Orders, confirm the first pickup window has one spot and the second has three.
2. As Asha choose Masala Noodles and reserve the first window. Reload the ticket. The same pickup code should remain.
3. As Dev choose another dish. The first window should be full even though the dish has stock. The second should remain available. Allow a few seconds for polling.
4. In Canteen → Controls, set a 10-minute delay on the first window and save. Asha should see the revised time. In Orders, mark the ticket ready.
5. Try an incorrect code and confirm the order remains ready. Enter the correct code once. Check Asha’s history and the operator’s activity. Noodles should have 19 remaining, and the first window should still be full.

## Start locally without USB

Use Go 1.27.1 and Docker Desktop with Linux containers. From the project directory in PowerShell run:

~~~powershell
docker compose config --quiet
docker compose up -d --no-recreate --wait db
$env:EXTENDDB_ENDPOINT = 'http://127.0.0.1:18080'
$env:CANTEEN_STORE = 'local'
go mod download
go run .
~~~

Open [student pickup](http://127.0.0.1:8080/) and [staff dashboard](http://127.0.0.1:8090/). Use separate browser profiles for simultaneous students or staff. No AWS account is needed locally. Stop Go with Ctrl+C. Stop the database with `docker compose stop db` to retain its volume.

| Account | Local demo password | Allowed actions |
| --- | --- | --- |
| asha | asha-snow26 | Reserve, track, view own history |
| dev | dev-snow26 | Same, independent account |
| mira | mira-snow26 | Pause, resume, change capacity, review activity |
| ravi | ravi-snow26 | Post delays, mark ready |
| tara | tara-snow26 | Verify the code and collect |

These public examples are for the loopback demo only. Passwords are hashed with bcrypt at startup. Sessions expire after eight hours. Restarting Go invalidates sessions and in-memory push bindings. Sign back in on the same browser to rebind alerts. The database keeps reservations and staff actions.

## Repeat a rehearsal

The default fixture is 27 Dec 2026 at 12:30 and 12:45 p.m. IST, with one and three spots. Each closes at its start. Set a future date if needed. A fresh rehearsal ID uses a separate table. Reuse the same date and ID to resume. Do not clear shared data.

~~~powershell
$env:CANTEEN_DATE = (Get-Date).AddDays(2).ToString('yyyyMMdd')
$env:CANTEEN_REHEARSAL = [guid]::NewGuid().ToString('N')
go run .
~~~

Rehearsal ports are [8081 for students](http://127.0.0.1:8081/) and [8091 for staff](http://127.0.0.1:8091/). Close that shell to leave rehearsal mode.

## AWS and data ownership

By default the Go SDK uses only the local [ExtendDB](https://docs.aws.amazon.com/amazondynamodb/latest/developerguide/ExtendDB.html) dev container on loopback with public development examples. It does not consult AWS profiles. The v2 demo uses a date-specific table and leaves the old anonymous table alone.

The Go server checks sessions and roles. Student requests carry a UUID and window ID. One DynamoDB transaction checks the original cutoff, open flag and remaining capacity, then subtracts one spot, creates an owner-scoped booking and claims that student's active order. The account can recover the same booking after a disconnect. Staff updates check revisions and record an audit entry. Collection verifies the selected order and code and releases only its active claim. Collection never replenishes capacity.

- GET /api/session identifies the current portal and account. POST /api/login and /api/logout manage sessions.
- GET /api/slots lists availability. GET /api/board returns authorized orders, windows and manager-only activity. The UI refreshes every four seconds while visible. The small demo uses a paginated scan, so plan indexed queries before scaling.
- POST /api/bookings accepts requestId and slotId. BOOKED and REPLAYED return the original code. SLOT_FULL and SLOT_CLOSED refresh choices. ACTIVE_ORDER opens the existing ticket. Never change requestId while the result is uncertain.
- POST /api/action accepts an action UUID, target and expected revision. Windows also require expected remaining capacity. POST /api/alerts binds a Chrome Web Push subscription to the current student session.

## Optional managed DynamoDB mode

This is a storage switch for the locally hosted Go app. It does not publish an HTTPS site. No AWS resources are provisioned by the local workflow. Only use the following configuration when authorized for AWS usage and charges.

1. Choose an existing, dedicated DynamoDB table named CanteenSlotsV2_YYYYMMDD for the configured fair date, with a string partition key named pk and no sort key. Managed mode seeds missing windows and never creates tables. Use a scoped IAM identity for GetItem, PutItem, UpdateItem, DeleteItem and Scan on that table, including the component operations in transactions.
2. In a fresh shell set CANTEEN_STORE=aws, AWS_REGION=ap-south-1 and CANTEEN_DATE to the matching eight digits. Leave EXTENDDB_ENDPOINT, CANTEEN_REHEARSAL and custom AWS endpoint overrides unset. Use the default AWS SDK credential chain. Never place access keys in source.
3. Set five separate secrets through the environment named CANTEEN_ASHA_PASSWORD, CANTEEN_DEV_PASSWORD, CANTEEN_MIRA_PASSWORD, CANTEEN_RAVI_PASSWORD and CANTEEN_TARA_PASSWORD. Each must be unique and 14–72 bytes. Run `go run .`. The demo hints disappear. Test the managed table separately before relying on it.

Keep staff routes on the trusted laptop. A future remote rollout needs HTTPS, protected sessions, a single persistent host or shared session and notification storage, rate limits, restricted access, and explicit cost approval. The current local app is not a public production service.

## Notifications

On Chrome, use the button on a confirmed ticket. Allow notifications, then close the tab. A kitchen delay or ready action sends Web Push after commit. Internet access, Chrome push service availability and OS permissions are required. VAPID keys are generated under the current user's configuration directory in CanteenSlots/push.json. Keep that file private. The service worker omits the pickup code. If alerts fail, reopen the tracking page. On Android Chrome the delay alert opened the revised ticket. The tester reported that the phone marked the first ready alert as spam and resolved the issue on the device. If an alert is missing, check the device’s spam filters and notification settings. A second booking with a ready alert alone opened the ready ticket. Keep tracking available even when alerts are enabled.

## Verification

With ExtendDB running and EXTENDDB_ENDPOINT set, use a separate PowerShell window:

~~~powershell
go test -count=1 ./...
go vet -tags=integration ./...
go test -tags=integration -count=1 -v ./...
~~~

Tests use local fixture tables even when the executable supports cloud mode. The legacy two-write adapter tests exercise the original primitive. TestAccountRace and TestFair cover authenticated transactions, authorization, staff changes and collection. The separate `./restart-check.ps1` deliberately restarts the local database. Run it outside any active demo.

## Linux combined rehearsal


Install Git, Bash, GNU tar and coreutils, Go 1.27.1, Docker Engine with Compose and curl. Node.js and Chromium support UI tests. With the Docker daemon running, from main run

~~~bash
docker compose config --quiet
docker compose up -d --no-recreate --wait db
BACKEND_REF=worktree ./preview-ui.sh
~~~

On Arch use `sudo systemctl start docker` if needed and prefix Docker commands with sudo if socket access is restricted. Run Go and the preview as your regular user. Open [student](http://127.0.0.1:8081/) and [operator](http://127.0.0.1:8091/). Stop the foreground preview with Ctrl+C. Only one preview can own those ports. Each launch creates a new table and private temporary build, preserving earlier data. The default service date is two days ahead in IST. Supply YYYYMMDD as the first argument to override it. The special value `BACKEND_REF=worktree` copies Go sources and module files from the sibling CanteenSlots-backend-v2 checkout, including uncommitted files. Omit it for a committed build or specify a Git ref. A clone alone lacks local edits. Rebuild after UI edits. Never use older writers against a menu table.

Run the following in each worktree with the database running

~~~bash
export CANTEEN_STORE=local EXTENDDB_ENDPOINT=http://127.0.0.1:18080
unset CANTEEN_TEST_TABLE CANTEEN_TEST_PORT CANTEEN_EXPECT_CODE
go build -o /dev/null .
go test -count=1 ./...
go vet ./...
go vet -tags=integration ./...
go test -tags=integration -count=1 -v ./...
node --check app.js && node --check sw.js
~~~

From main, run `./restart-check.sh` separately to test backend-v2 persistence. It starts, restarts and stops a dedicated container on a random loopback port, leaving the Compose database running. It retains the stopped container. Both PowerShell scripts are preserved. PowerShell is optional on Linux.

## Current reservation guarantees

The browser saves the booking request ID, window, item ID and item details version before submitting. The Go server derives the owner from the session. The updated UI includes the displayed account in X-Canteen-Account on authenticated writes. A mismatch returns HTTP 409 SESSION_CHANGED before mutation. The client reloads and keeps the pending request for the original account. Always test the updated UI and backend together. Older builds lack this protection. One signed AWS SDK transaction against local ExtendDB conditionally consumes a window spot, inserts the booking snapshot, claims the active order, consumes daily inventory and reserves the pickup code. Each write must succeed. A retry recovers a committed booking before checking current stock. Collection releases only the active claim. Code uniqueness covers one event table, including collected tickets.

Use fresh tables during review. Before upgrading existing event data, stop older writers. The updated backend checks and backfills historical pickup claims. Conflicting records require manual review. Never reset the event to bypass a conflict. The illustrated social preview is available on both updated local portals at `/winter-fair.png`. A local origin cannot provide a publicly fetchable link preview.

## Browser recovery checks on Linux

With Chromium at `/usr/bin/chromium`, Node.js and local ExtendDB available, run from main while both worktrees are stable.

~~~bash
npm install --prefix artifacts/linux-qa --no-audit --no-fund --ignore-scripts playwright-core@1.66.1
NODE_PATH="$PWD/artifacts/linux-qa/node_modules" ./qa/recovery.sh
node qa/notifications.cjs
NODE_PATH="$PWD/artifacts/linux-qa/node_modules" ./qa/registration.sh
~~~

This builds a temporary copy of the sibling Go sources and current frontend, remaps the rehearsal ports to 18281 and 18291 in that copy and verifies the fresh rehearsal identity before signing in. It checks offline sign-out, delayed reads, keyboard recovery, an interrupted reservation across reload, same-account tabs, a dropped success response and cross-account retry protection. It also denies notifications inside a disposable Chromium profile and checks that the ticket still shows a delay and readiness without submitting a push subscription. The test stops its own process and retains its isolated table.

The registration test uses ports 18481 and 18491. It exercises account creation, lost responses, duplicates, staff access restrictions, separate student sessions, pickup and history, then checks sign-in after a process restart and date change.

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
