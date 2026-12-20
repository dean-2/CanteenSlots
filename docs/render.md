# Render preview

This optional single-instance preview serves students at `/` and operators at `/staff/`. Render terminates HTTPS. The Go server listens on `PORT` and uses the AWS SDK for Go v2 with a private ExtendDB PostgreSQL adapter over TLS on loopback. Neon stores data across container restarts. This is an AWS open-source integration, not a hosted DynamoDB deployment.

Use fictional data. Addresses are unverified and email recovery is off. Both portals share a browser origin. Use a separate browser profile for staff. Anyone who knows the URL can reach staff sign-in. Keep operator credentials private and restrict staff access before accepting real accounts.

## Prerequisites

1. Use a dedicated empty PostgreSQL project and a direct, unpooled TLS connection. Follow the [ExtendDB 1.2.0 setup](https://github.com/ExtendDB/extenddb/blob/v1.2.0/docs/install-from-source.md) for the PostgreSQL backend. **Before running `extenddb init`, set `EXTENDDB_APP_PASSWORD` and `EXTENDDB_ADMIN_PASSWORD` to distinct randomly generated secrets.** Never accept development defaults. Provide the PostgreSQL bootstrap password separately via `EXTENDDB_PG_PASSWORD`. Initialize once on a trusted machine with a role allowed to create roles and databases. Bind the adapter to `127.0.0.1`. Preserve the generated configuration, encryption material and TLS files privately. Never initialize on container startup.
2. Use the generated application connection string for the **catalog** database. Keep the bootstrap administrator URL out of Render. If a project has already used the default application password, rotate it and update both catalog and data connection settings before exposing the service. Use a dedicated ExtendDB user and access key for the app. It needs table creation and description, reads, scans, item writes and transactional writes for the account and dated event tables. Never use actual AWS credentials here.
3. Prepare a stable Web Push key pair in the same JSON format as the local application's private push file. Use a fresh pair for the hosted environment. Keep all credentials and encoded files outside the checkout. Base64 is reversible.
4. Build locally with `docker build -t canteen-render .`. The build requires no secrets. For a deployment, use the root Render Blueprint with automatic deployments off. Creating a Blueprint instance starts the first deployment. Review the plan and service region first.

## Runtime settings

Supply these as private environment values. Never put them in the Blueprint, Docker build arguments or Git. For base64 fields encode the file bytes as a single line without a trailing newline.

| Variable | Value |
| --- | --- |
| `CANTEEN_DATE` | Stable storage suffix, eight digits YYYYMMDD. Keep the existing value across deploys. Pickup windows follow the current IST date automatically. |
| `CANTEEN_CANTEEN_PASSWORD` | Unique operator password, 14–72 bytes with at least eight characters. Username is `canteen`. |
| `CANTEEN_CATALOG_URL` | Direct catalog application URL with a URL-encoded password and `sslmode=verify-full`. |
| `CANTEEN_DB_ID`, `CANTEEN_DB_SECRET` | Dedicated ExtendDB access key ID and secret. |
| `CANTEEN_DB_CERT_B64`, `CANTEEN_DB_KEY_B64` | Matching ExtendDB PEM certificate and key encoded separately. Include 127.0.0.1 in the certificate SAN. |
| `CANTEEN_PUSH_B64` | Encoded JSON array of private and public VAPID keys, in that order. |

The launcher selects production mode without email and the `CanteenUnverifiedV2` table prefix. Use an independent project or catalog for a clean preview. Changing the suffix selects a separate order and menu table and preserves accounts. Changing the catalog changes the entire dataset.

## Verification and limits

Check `/healthz` for HTTP 200 after startup. During startup, both portals can load their assets while the database connects. The initial session read retries temporary gateway or startup errors for about two minutes. The server returns HTTP 503 for API requests and health checks until initialization finishes. Writes are never queued by the startup handler. Render can still display its own loading or error page before the container starts. Check actual database access by registering, signing in, reserving, then marking ready and collecting in the staff portal. Restart and confirm history survives. A restart clears sessions, push bindings and rate counters. Sign in again to reconnect notifications.

[Render Free](https://render.com/docs/free) can sleep during inactivity. While the service is awake, ExtendDB background queries can keep [Neon compute](https://neon.com/docs/introduction/plans) active even without bookings. Monitor both dashboards. Do not use keep-alive traffic. This preview is unsuitable for unattended continuous service on a limited compute budget.
