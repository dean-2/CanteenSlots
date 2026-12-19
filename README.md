# Canteen Slots

Reserve a bowl at Frostbite Kitchen, leave the winter fair queue and return when the kitchen is ready. This is a single-stall demo with fictional accounts and local data. There are no payments or actual food orders.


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

On Chrome, use the button on a confirmed ticket. Allow notifications, then close the tab. A kitchen delay or ready action sends Web Push after commit. Internet access, Chrome push service availability and OS permissions are required. VAPID keys are generated under the current user's configuration directory in CanteenSlots/push.json. Keep that file private. The service worker omits the pickup code. If alerts fail, reopen the tracking page. Physical Android delivery still needs a device test.

## Verification

With ExtendDB running and EXTENDDB_ENDPOINT set, use a separate PowerShell window:

~~~powershell
go test -count=1 ./...
go vet -tags=integration ./...
go test -tags=integration -count=1 -v ./...
~~~

Tests use local fixture tables even when the executable supports cloud mode. The legacy two-write adapter tests exercise the original primitive. TestAccountRace and TestFair cover authenticated transactions, authorization, staff changes and collection. The separate `./restart-check.ps1` deliberately restarts the local database. Run it outside any active demo.
