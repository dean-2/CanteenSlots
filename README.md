# Canteen Slots

Students reserve a hot meal at a campus winter fair and wait indoors until pickup. The kitchen manages daily stock and pickup capacity from one dashboard. A delayed order keeps its original ticket and price.

**Live preview** · [Student portal](https://canteen-slots.onrender.com/) · [Staff portal](https://canteen-slots.onrender.com/staff/)

Use fictional details for student signup. Staff access requires an operator account. The first visit after inactivity may take a minute or two.

![Canteen Slots winter fair](web/winter-fair.png)

## Run locally

Use Go 1.27.1, Docker with Compose v2 and a recent browser. The Go binary embeds both portals. The AWS SDK for Go v2 uses the DynamoDB API through a local [ExtendDB](https://docs.aws.amazon.com/amazondynamodb/latest/developerguide/ExtendDB.html) container. No cloud account or frontend build is required.

From the repository root, start the database once. Skip this command if the project's database is already running on port 18080.

```sh
docker compose up -d --no-recreate --wait db
```

Start the app with `./scripts/preview-ui.sh` on Linux or `./scripts/preview-ui.ps1` in Windows PowerShell. Leave ports 8081 and 8091 free. Each launch creates a separate rehearsal using the current date and time in India. For an after-hours demo, pass a future YYYYMMDD date as the first Linux argument or use `-ServiceDate` on Windows to rehearse with two fixed windows. The PowerShell script uses the committed files at HEAD.

| Portal | What to try |
| --- | --- |
| [Student](http://127.0.0.1:8081/) | Create a fictional student account or expand **Local demo** and sign in as Asha. Choose Masala Noodles and reserve the first window. |
| [Staff](http://127.0.0.1:8091/) | Sign in as Canteen. Add a delay in **Controls**, mark the order ready in **Orders** and enter the student’s code in **Find order**. Check the name and dish, then press **Confirm pickup**. |

Pickup runs daily from 10 AM to 8 PM IST. Students see up to five upcoming 15-minute windows. The last window closes to new bookings at 7:45 PM. Staff can still finish existing orders. The menu carries forward with fresh daily stock at midnight IST.

Reserving immediately uses one serving and one spot. Students cannot self-cancel. Older tickets remain collectible. After the end of a pickup window plus its delay, staff can confirm **Mark missed** in Orders. This permanently closes the ticket, records the decision and lets the student reserve again. The serving and spot stay used. A code is still required to mark an order collected.

Saving menu changes checks the service date and item revision. Review changes to stock or the day before saving a retained draft. The editor accepts JPEG, PNG and WebP photos up to 4 MB, 8 megapixels and 4,096 pixels on each side.

To see the last spot fill, set the first window’s capacity to one in **Controls** and open the student portal as Dev in a separate browser profile. After Asha books the first window, Dev can still choose another time. Collection leaves the serving consumed. Prices are informational and there are no payments.

<details>
<summary>Keep the same rehearsal across restarts on Linux</summary>

Run these commands instead of the preview script. Restart with `go run .` in the same shell. Keeping the rehearsal ID preserves student accounts. Leave the date setting unchanged to keep the menu and tickets. Windows close when their start time arrives.

```sh
export CANTEEN_STORE=local EXTENDDB_ENDPOINT=http://127.0.0.1:18080
unset CANTEEN_DATE
export CANTEEN_REHEARSAL=$(tr -d '-' </proc/sys/kernel/random/uuid)
go run .
```

</details>

## How reservations work

One DynamoDB API transaction claims a time slot, consumes a serving, records the order and price, enforces one active order per student at the stall, and reserves a unique pickup code. If any condition fails, none of those changes apply.

The dashboard shares a read cache within the single server process. It refreshes affected records after writes and reconciles with storage every five minutes on demand, including after a service date change. Staff activity and student history show 25 entries per page. Older pages start after the last entry already shown, so newer bookings and events do not shift the page boundary. Active orders remain visible independently of the history page. Cold reads and reconciliation still scale with retained history. Keep a single writer and release the UI and server together.

When another operator changes a dish, review the latest menu before saving again. Untouched fields refresh automatically. If both operators changed the same field, choose which value to keep. Check the photo, dietary label and availability before confirming. Staff can adjust a delay until the pickup window ends, including any existing delay.

The browser keeps the original request ID until it receives confirmation. Retrying a lost response recovers the same ticket. The server uses the authenticated account and rejects stale writes after another tab switches accounts. The ticket updates while open, with optional Web Push for delays and readiness.

## Project layout

| Path | Contents |
| --- | --- |
| [main.go](main.go) | Application entry point |
| [internal/server/](internal/server/) | Startup, HTTP routes, sessions, portal permissions and cross-feature tests |
| [internal/auth/](internal/auth/) | Registration, passwords, roles, rate limits and email codes |
| [internal/booking/](internal/booking/) | Reservations, transactions, pickup, staff actions and the shared [schedule](internal/booking/schedule/) |
| [internal/menu/](internal/menu/) | Menu edits, photos and daily [inventory](internal/menu/inventory/) |
| [internal/dashboard/](internal/dashboard/) | Cached board rows, history and pagination |
| [internal/notifications/](internal/notifications/) | Device bindings and Web Push delivery |
| [internal/storage/](internal/storage/) | Local database client, table operations and attribute helpers |
| [internal/deployment/](internal/deployment/) | Production configuration, cloud client selection and Render adapter |
| [internal/httpapi/](internal/httpapi/) | Shared JSON request and response helpers |
| [web/](web/) | HTML, CSS, JavaScript, service worker and embedded assets |
| [scripts/](scripts/) | Local preview and database restart scripts for Bash and PowerShell |
| [scripts/qa/](scripts/qa/) | Browser and service worker tests with their own npm dependencies |
| [scripts/deploy/](scripts/deploy/) | [Startup script](scripts/deploy/start.sh) for the app and database adapter |
| [compose.yaml](compose.yaml) | Local ExtendDB database service |
| [Dockerfile](Dockerfile) | Builds the Go app and packages it with the ExtendDB PostgreSQL adapter |
| [render.yaml](render.yaml) | Render service configuration and health check |
| [docs/](docs/) | [Testing instructions](docs/testing.md), [Render setup](docs/render.md) and [dependency notices](docs/THIRD_PARTY_NOTICES.txt) |

## Render preview

The optional [Render setup](docs/render.md) serves students at `/` and staff at `/staff/` on one HTTPS address. The Go server uses the same AWS SDK through ExtendDB with PostgreSQL storage. This preview disables demo logins, email verification and password recovery.

## Security and limitations

The default rehearsal uses fictional accounts, loopback HTTP and no email. Demo credentials are public. Keep both portals and the database private. Email verification and password recovery are available in the separate HTTPS configuration below. Verifying an inbox does not prove college enrollment.

Student passwords require at least 8 characters excluding outer whitespace and fit within bcrypt’s 72-byte limit. Passwords are hashed with bcrypt. Student sessions last up to eight hours and staff sessions up to one hour. Restarting clears sessions, push bindings, pending codes and rate limits. Keep Web Push configuration and all secrets outside Git.

Student sign-in, staff sign-in and registration each allow 10 requests per rolling minute per process. Code requests and resets share another 10. Successful attempts count. Everyone using the same action shares its limit. Run a single instance only. Before public access, plan shared abuse controls, durable mail quotas and a trusted network boundary for staff.

### HTTPS with or without email

For standalone HTTPS, start the local database as described above, set the following environment variables and run `go run .` from the repository root. Keep secrets in a secret manager or inject them at runtime. Do not use the rehearsal scripts for this mode.

| Setting | Required value |
| --- | --- |
| `CANTEEN_STORE` | `local` |
| `EXTENDDB_ENDPOINT` | `http://127.0.0.1:18080` |
| `CANTEEN_PRODUCTION` | `1`, with `CANTEEN_REHEARSAL` unset |
| `CANTEEN_TLS_CERT`, `CANTEEN_TLS_KEY` | Paths to a trusted certificate chain and private key for the portal host |
| `CANTEEN_CANTEEN_PASSWORD` | Private password for the operator username `canteen`, 14–72 bytes with at least 8 characters |
| `CANTEEN_NO_EMAIL` | Set to `1` for domain-free signup. Leave both Resend settings unset. |
| `CANTEEN_DATE` | Stable table suffix (`YYYYMMDD`). An explicit date in a private rehearsal selects fixed test windows. |

HTTPS listeners stay on loopback ports 8080 and 8090. Demo students and fallback passwords are disabled. With email disabled, students can register and sign in immediately. Addresses are self-reported. Password recovery is unavailable. Keep this setup for trusted testing with fictional data.

The server uses separate account and event tables with suffixes `_Accounts` and `_YYYYMMDD`. The prefix is `CanteenUnverifiedV2` without email and `CanteenVerifiedV2` with email. Switching modes does not migrate accounts, tickets or inventory. To use managed DynamoDB instead, set `CANTEEN_STORE=aws` and `AWS_REGION`, configure AWS credentials, and unset `EXTENDDB_ENDPOINT`, `AWS_ENDPOINT_URL` and `AWS_ENDPOINT_URL_DYNAMODB`. Both selected tables must already exist.

#### Optional email verification and recovery

To enable email, unset `CANTEEN_NO_EMAIL` and supply both `RESEND_API_KEY` and `CANTEEN_MAIL_FROM` (a plain address on a [verified Resend domain](https://resend.com/docs/dashboard/domains/introduction)). Missing or conflicting settings stop HTTPS startup.

Students request an eight-digit code during signup or via **Forgot password?**. Only the latest code works for its intended action. It expires after ten minutes or five failed attempts. A confirmed signup conflict lets you correct the roll number and retry with the same valid code. Request a fresh code after an uncertain account write. Successful reset revokes the student's sessions and push subscriptions on this server. Sign in again and re-enable alerts. Staff credentials are managed outside the portal.

The server allows one send attempt per address per minute and 20 attempts per rolling 24 hours per process, including provider failures. It never automatically retries mail. A single caller can exhaust this shared budget. Restrict access before enabling email. The daily cap resets on restart, so monitor provider usage separately.

## Acknowledgements

OpenAI Codex assisted with planning, design, implementation, testing and documentation. CodeRabbit CLI assisted with code review.
