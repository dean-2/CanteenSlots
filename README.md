# Canteen Slots

Students reserve a hot meal at a campus winter fair and wait indoors until pickup. The kitchen manages daily stock and pickup capacity from one dashboard. A delayed order keeps its original ticket and price.

![Canteen Slots winter fair](web/winter-fair.png)

## Run locally

Use Go 1.27.1, Docker with Compose v2 and a recent browser. The Go binary embeds both portals. The AWS SDK for Go v2 connects to a local AWS ExtendDB container. No cloud account or frontend build is required.

From the repository root, start the database once. Skip this command if the project's database is already running on port 18080.

```sh
docker compose up -d --no-recreate --wait db
```

Start the app with `./scripts/preview-ui.sh` on Linux or `./scripts/preview-ui.ps1` in Windows PowerShell. Leave ports 8081 and 8091 free. Each launch creates a separate rehearsal for two days ahead in Indian Standard Time. The PowerShell script uses the committed files at HEAD.

| Portal | What to try |
| --- | --- |
| [Student](http://127.0.0.1:8081/) | Create a fictional student account or expand **Local demo** and sign in as Asha. Choose Masala Noodles and reserve the first window. |
| [Staff](http://127.0.0.1:8091/) | Sign in as Canteen. Add a delay in **Controls**, mark the order ready in **Orders** and collect it using the student's code. |

To see the last spot fill, open the student portal as Dev in a separate browser profile. After Asha books the first window, Dev can still choose another time. Collection leaves the serving consumed. Prices are informational and there are no payments.

<details>
<summary>Keep the same rehearsal across restarts on Linux</summary>

Run these commands instead of the preview script. Restart with `go run .` in the same shell. Keeping the rehearsal ID preserves student accounts. Keeping the date also preserves the menu and tickets. Windows close when their start time arrives.

```sh
export CANTEEN_STORE=local EXTENDDB_ENDPOINT=http://127.0.0.1:18080
export CANTEEN_DATE=$(TZ=Asia/Kolkata date -d '+2 days' +%Y%m%d)
export CANTEEN_REHEARSAL=$(tr -d '-' </proc/sys/kernel/random/uuid)
go run .
```

</details>

## How reservations work

One DynamoDB transaction claims a time slot, consumes a serving, records the order and price, enforces one active order per student at the stall, and reserves a unique pickup code. If any condition fails, none of those changes apply.

The browser keeps the original request ID until it receives confirmation. Retrying a lost response recovers the same ticket. The server uses the authenticated account and rejects stale writes after another tab switches accounts. The ticket updates while open, with optional Web Push for delays and readiness.

## Project layout

| Path | Contents |
| --- | --- |
| [main.go](main.go) | Application entry point |
| [internal/server/](internal/server/) | Go handlers, storage, reservations, alerts and tests |
| [web/](web/) | HTML, CSS, JavaScript, service worker and embedded assets |
| [scripts/](scripts/) | Local startup and database restart checks |
| [qa/](qa/) | Browser and service worker tests |
| [docs/](docs/) | [Testing instructions](docs/testing.md) and [dependency notices](docs/THIRD_PARTY_NOTICES.txt) |

## Demo boundaries

Use fictional data and keep the database and portals on loopback. Local registration checks unique emails and roll numbers, but does not verify enrollment. Passwords are hashed with bcrypt. There is no password reset or login throttling. Sessions and push bindings expire on server restart. Keep the private Web Push configuration outside Git.

OpenAI Codex assisted with planning, design, implementation, testing and documentation. CodeRabbit CLI assisted with code review.
