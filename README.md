# KudoRetro

KudoRetro is a self-hosted retrospective tool for small teams. It brings simple feedback cards, voting, action items, and anonymous kudos for specific teammates into one place.

The project is in active development. The first release is not available yet.

## Run with Docker Compose

1. Copy `.env.example` to `.env`.
2. Set `COOKIE_SECRET` to a random value of at least 32 bytes. For example:

   ```sh
   openssl rand -hex 32
   ```

3. Start the service:

   ```sh
   docker compose up --build
   ```

4. Open <http://localhost>.

The SQLite database is stored in the `kudoretro-data` volume. The container runs as a non-root user.

For HTTPS, choose one TLS setup from the [deployment guide](docs/deployment.md). Docker publishes ports 80 and 443 to the service's unprivileged ports 8080 and 8443.

For anonymity from the server operator, the team should run the server itself. Anyone with root access to the host can replace the app or its JavaScript and capture passwords.

See [CONTRIBUTING.md](CONTRIBUTING.md) for development and pull request guidance, and [SECURITY.md](SECURITY.md) to report a vulnerability. Community participation follows the [Contributor Covenant](CODE_OF_CONDUCT.md).

## Data and backups

Run only one KudoRetro service instance for each database file. Keep the SQLite database on a local disk; NFS, SMB, and other network volumes are not supported. Do not copy `kudoretro.db` manually while the service is running. Use its backups instead.

The service creates a backup at startup when no backup exists or the newest backup is more than 24 hours old, then checks daily. It keeps the 14 newest backups in `BACKUP_DIR`, which defaults to `/data/backups` on the same volume as the database. Backups on the same disk do not protect against disk loss, so regularly copy them off the machine, for example with `rsync` from cron.

To restore a backup, stop the service, replace `kudoretro.db` with the selected backup, remove the database's `-wal` and `-shm` files, then start the service.

Read [the database upgrade guide](docs/database-upgrades.md) before changing versions. Pre-release databases must be recreated before `v0.1.0`; upgrades after that release run migrations automatically.

## First setup

Create a team from the CLI. The first administrator is created as a roster member and receives a one-time activation code. If SMTP is configured, the code is emailed; it is also printed once by the command so the first account can be activated without SMTP:

```sh
docker compose run --rm kudoretro team create --name "Example Team" --admin-name "Alex Example" --admin-email "admin@example.com"
```

Open `/activate`, enter the email and activation code, and choose a password. Activation codes expire after 24 hours. Participants added by an administrator receive an activation code if their account is not activated yet. Sign in at `/login` with email and password. If the account belongs to several teams, choose a team after sign-in or switch teams from the header. Password sign-in does not require SMTP. Recovery codes are sent only to the account's confirmed email; without SMTP, ask the administrator to archive the membership and add a replacement account if the mailbox is unavailable.

Passwords must be at least 12 characters and must not be among the built-in list of common passwords. Members change their own email in the profile after confirming the new address. Administrators can change member names but cannot change another person's email, set their password, or retrieve their activation code. If a member loses access to the old email and forgets their password, archive the membership and add them again with a new email. See the [administrator guide](docs/admin-guide.md).

For a local walkthrough, run `make demo-team NAME="Demo Team" MEMBERS=10`. It creates a separate demo team with sample retrospectives and prints test account names, emails, and passwords. Use a separate browser profile or private window for each account.

Participants can upload or remove a profile photo from **Profile**. Members can request an email change there; the new address takes effect after confirmation. Administrators manage member names from the roster.

Create a retrospective from <http://localhost:8080/retrospectives/new> and choose a facilitator from the active roster. The administrator and participants open <http://localhost:8080/retrospectives> to find the current board and retro history. During collection, everyone sees only card counts; card text stays hidden until an administrator ends collection. The reveal order is saved and shared across clients. Board changes are sent over SSE.

Configure SMTP values in `.env` to send activation and recovery codes. Codes can be used once and expire automatically. Sessions last 8 hours and are invalidated after a password reset.

For local development without an external mail provider, set `SMTP_HOST=mailpit`, `SMTP_PORT=1025`, `SMTP_FROM=no-reply@example.com`, and leave `SMTP_USER` and `SMTP_PASSWORD` empty. Start both services with:

```sh
docker compose --profile dev up --build
```

Open Mailpit at <http://localhost:8025> to inspect test messages. Unencrypted SMTP is accepted only for `localhost`, `127.0.0.1`, or `mailpit`; port `465` uses implicit TLS and port `587` requires STARTTLS.

## Browser checks

Install Node.js and Chromium once with `cd e2e && npm ci && npx playwright install chromium`, then run `make e2e-auth` or `make e2e-voting`. Each target uses a temporary SQLite database. `e2e-auth` also starts an isolated Mailpit container and checks activation, password sign-in without SMTP, recovery, session revocation, and permissions. `e2e-voting` seeds password test accounts and uses a separate browser context for each participant. It also starts a local self-signed TLS server and allows Chromium to ignore that test certificate for the sign-in check. Failures save Playwright traces in `e2e/artifacts/`. These checks are manual and are not part of `go test` or the regular build.

For a local binary, set `DATABASE_PATH` to a writable file and run `kudoretro team create --name "Example Team" --admin-name "Alex Example" --admin-email "admin@example.com"`; the same environment is used by the server.

## Configuration

| Variable | Default | Description |
| --- | --- | --- |
| `HTTP_ADDR` | `:8080` | HTTP listen address |
| `HTTPS_ADDR` | `:8443` | HTTPS listen address when TLS is enabled |
| `TLS_DOMAIN` | Empty | Comma-separated hostnames for automatic Let's Encrypt certificates |
| `TLS_CERT_FILE` | Empty | Certificate file for custom TLS; configure with `TLS_KEY_FILE` |
| `TLS_KEY_FILE` | Empty | Private key file paired with `TLS_CERT_FILE` |
| `ACME_EMAIL` | Empty | Optional contact address for Let's Encrypt |
| `TZ` | `UTC` | Time zone used to display retrospective creation dates; for example `Europe/Moscow` |
| `DATABASE_PATH` | `/data/kudoretro.db` | SQLite database file |
| `BACKUP_DIR` | `/data/backups` | Directory for daily SQLite backups |
| `COOKIE_SECRET` | Required | Secret of at least 32 bytes used to derive the session-cookie encryption key |
| `BASE_URL` | Empty | Public absolute URL used when generating links; set this to the HTTPS address in production |
| `SMTP_HOST` | Empty | SMTP server host; without SMTP, password sign-in stays available but activation and recovery codes cannot be sent |
| `SMTP_PORT` | Empty | SMTP server port; `465` for implicit TLS, `587` for STARTTLS, or a local test port |
| `SMTP_USER` | Empty | SMTP username; configure with `SMTP_PASSWORD` |
| `SMTP_PASSWORD` | Empty | SMTP password |
| `SMTP_FROM` | Empty | Sender email address, for example `KudoRetro <no-reply@example.com>` |

## Design

The service uses Go's `net/http`, the pure-Go `modernc.org/sqlite` driver with WAL, `go-sse` for board updates, embedded SQL migrations, and server-rendered HTML with `html/template` and htmx. SQLite runs without CGO. This keeps the application in one binary and avoids a Node build step.

See [the architecture and database plan](docs/architecture-plan.md) for package boundaries, the data model, and the anonymity rules.

See the [product roadmap](docs/roadmap.md) for planned stages and follow-up work.

## Contributing

Every schema change updates both the migration chain in `internal/adapters/sqlite/migrations/` and the consolidated schema in `internal/adapters/sqlite/schema/schema.sql`. Until the first `v0.1.0` tag, edit `00001_initial.sql` directly. After that release, do not edit existing migration files; add a new migration instead.

Changes to `CHECK`, foreign key, or unique constraints must rebuild the affected table and run `PRAGMA foreign_key_check` before commit. The schema equivalence test compares fresh installation from `schema.sql` with the full migration chain.

## License

MIT. See [LICENSE](LICENSE).
