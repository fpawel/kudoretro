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

4. Open <http://localhost:8080>.

The SQLite database is stored in the `kudoretro-data` volume. The container runs as a non-root user.

## Data and backups

Run only one KudoRetro service instance for each database file. Keep the SQLite database on a local disk; NFS, SMB, and other network volumes are not supported. Do not copy `kudoretro.db` manually while the service is running. Use its backups instead.

The service creates a backup at startup when no backup exists or the newest backup is more than 24 hours old, then checks daily. It keeps the 14 newest backups in `BACKUP_DIR`, which defaults to `/data/backups` on the same volume as the database. Backups on the same disk do not protect against disk loss, so regularly copy them off the machine, for example with `rsync` from cron.

To restore a backup, stop the service, replace `kudoretro.db` with the selected backup, remove the database's `-wal` and `-shm` files, then start the service.

## First setup

Create a team from the CLI. The first administrator receives an activation code by email and sets a password:

```sh
docker compose run --rm kudoretro team create --name "Example Team" --email "admin@example.com"
```

Configure SMTP before creating the first team. Participants and the administrator activate accounts from an email code, then sign in with team name, email, and password. Password sign-in does not require SMTP. Recovery codes go only to the currently confirmed email; without SMTP, ask the administrator for help. Administrators can add people from the roster with rows like `Anna Example <anna@example.com>`, change names, and start an email transfer. The account owner confirms the transfer with the current password and the code sent to the new address. Until confirmation, the old address remains active for sign-in and recovery. If the owner cannot confirm, archive the old membership and add a new one. Administrators cannot set another person's password or issue password-account sign-in links.

Existing teams keep their current sign-in mode until they are explicitly migrated. For one test team, `kudoretro team migrate-password-auth --name "Example Team" --email "admin@example.com"` sends activation codes to active members and invalidates outstanding one-time links. Bulk migration is a later task.

For a local walkthrough, start Docker Compose and run `make demo-team NAME="Demo Team" MEMBERS=10`. It creates a separate demo team with sample retrospectives and prints the administrator password plus one-time participant links. The links expire after 15 minutes and are printed to the terminal; the command never sends email. Open each participant link in a separate browser profile or an incognito window to explore the board as different people.

Participants can upload or remove a profile photo from **Profile**. In password-auth teams, name and email are read-only to participants; administrators manage names and initiate confirmed email transfers from the roster.

Create a retrospective from <http://localhost:8080/retrospectives/new> and choose a facilitator from the active roster. The administrator and participants open <http://localhost:8080/retrospectives> to find the current board and retro history. During collection, everyone sees only card counts; card text stays hidden until an administrator ends collection. The reveal order is saved and shared across clients. Board changes are sent over SSE.

Configure SMTP values in `.env` to send activation, recovery, and email-transfer codes. Codes expire after 30 minutes and can be used once. Participant sessions last 90 days and are invalidated after a password reset.

For local development without an external mail provider, set `SMTP_HOST=mailpit`, `SMTP_PORT=1025`, `SMTP_FROM=no-reply@example.com`, and leave `SMTP_USER` and `SMTP_PASSWORD` empty. Start both services with:

```sh
docker compose --profile dev up --build
```

Open Mailpit at <http://localhost:8025> to inspect test messages. Unencrypted SMTP is accepted only for `localhost`, `127.0.0.1`, or `mailpit`; port `465` uses implicit TLS and port `587` requires STARTTLS.

## Browser checks

Install Node.js and Chromium once with `cd e2e && npm ci && npx playwright install chromium`, then run `make e2e-auth` or `make e2e-voting`. Each target uses a temporary SQLite database. `e2e-auth` also starts an isolated Mailpit container and checks activation, password sign-in without SMTP, recovery, sessions, permissions, and email transfer. `e2e-voting` seeds password test accounts and uses a separate browser context for each participant. Failures save Playwright traces in `e2e/artifacts/`. These checks are manual and are not part of `go test` or the regular build.

For a local binary, set `DATABASE_PATH` to a writable file and run `kudoretro team create --name "Example Team" --email "admin@example.com"`; the same environment is used by the server.

## Configuration

| Variable | Default | Description |
| --- | --- | --- |
| `HTTP_ADDR` | `:8080` | HTTP listen address |
| `TZ` | `UTC` | Time zone used to display retrospective creation dates; for example `Europe/Moscow` |
| `DATABASE_PATH` | `/data/kudoretro.db` | SQLite database file |
| `BACKUP_DIR` | `/data/backups` | Directory for daily SQLite backups |
| `COOKIE_SECRET` | Required | Secret of at least 32 bytes for signing cookies |
| `BASE_URL` | Empty | Public absolute URL used when generating links; set this to the HTTPS address in production |
| `SMTP_HOST` | Empty | SMTP server host; without SMTP, password sign-in stays available but activation, recovery, and email-transfer codes cannot be sent |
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
