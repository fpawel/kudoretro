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

Create a team from the CLI. This prints the administrator password once; save it before closing the terminal:

```sh
docker compose run --rm kudoretro team create --name "Example Team"
```

Then open <http://localhost:8080/admin/login> and sign in with the team name and generated password. Add people from the roster page with rows like `Anna Example <anna@example.com>`. The email login page is available at <http://localhost:8080/login>. An admin can create a one-time sign-in link from the roster with or without SMTP. Team registration and password reset are available only through the CLI; use `kudoretro team reset-password --name "Example Team"` to issue a new administrator password. This invalidates existing administrator sessions.

For a local walkthrough, start Docker Compose and run `make demo-team NAME="Demo Team" MEMBERS=10`. It creates a separate demo team with sample retrospectives and prints the administrator password plus one-time participant links. The links expire after 15 minutes and are printed to the terminal; the command never sends email. Open each participant link in a separate browser profile or an incognito window to explore the board as different people.

Participants can update their name and email from **Profile** and upload or remove a profile photo there. Photos are cropped to a square and resized automatically. The name is saved immediately. When SMTP is configured, a new email takes effect after confirmation from the link sent to that address; until then, the current email remains active. Without SMTP, the email is read-only for participants and can be changed by a team administrator from the roster.

Create a retrospective from <http://localhost:8080/retrospectives/new> and choose a facilitator from the active roster. The administrator and participants open <http://localhost:8080/retrospectives> to find the current board and retro history. During collection, everyone sees only card counts; card text stays hidden until an administrator ends collection. The reveal order is saved and shared across clients. Board changes are sent over SSE.

Configure all SMTP values in `.env` to send email login links. Links expire after 15 minutes and can be used once. Participant sessions last 90 days.

For local development without an external mail provider, set `SMTP_HOST=mailpit`, `SMTP_PORT=1025`, `SMTP_FROM=no-reply@example.com`, and leave `SMTP_USER` and `SMTP_PASSWORD` empty. Start both services with:

```sh
docker compose --profile dev up --build
```

Open Mailpit at <http://localhost:8025> to inspect test messages. Unencrypted SMTP is accepted only for `localhost`, `127.0.0.1`, or `mailpit`; port `465` uses implicit TLS and port `587` requires STARTTLS.

## Browser checks

Install Node.js and Chromium once with `cd e2e && npm ci && npx playwright install chromium`, then run `make e2e-voting`. The target builds the app, creates a temporary SQLite database and demo fixture, runs voting through three independent browser sessions, and saves light and dark board captures in `e2e/artifacts/`. If a scenario fails, it saves Playwright traces there as well. These checks are manual and are not part of `go test` or the regular build.

For a local binary, set `DATABASE_PATH` to a writable file and run `kudoretro team create --name "Example Team"`; the same environment is used by the server.

## Configuration

| Variable | Default | Description |
| --- | --- | --- |
| `HTTP_ADDR` | `:8080` | HTTP listen address |
| `TZ` | `UTC` | Time zone used to display retrospective creation dates; for example `Europe/Moscow` |
| `DATABASE_PATH` | `/data/kudoretro.db` | SQLite database file |
| `BACKUP_DIR` | `/data/backups` | Directory for daily SQLite backups |
| `COOKIE_SECRET` | Required | Secret of at least 32 bytes for signing cookies |
| `BASE_URL` | Empty | Public absolute URL used when generating links; set this to the HTTPS address in production |
| `SMTP_HOST` | Empty | SMTP server host; leave all SMTP values empty to disable email sign-in |
| `SMTP_PORT` | Empty | SMTP server port; `465` for implicit TLS, `587` for STARTTLS, or a local test port |
| `SMTP_USER` | Empty | SMTP username; configure with `SMTP_PASSWORD` |
| `SMTP_PASSWORD` | Empty | SMTP password |
| `SMTP_FROM` | Empty | Sender email address, for example `KudoRetro <no-reply@example.com>` |

## Design

The service uses Go's `net/http`, the pure-Go `modernc.org/sqlite` driver with WAL, `go-sse` for board updates, embedded SQL migrations, and server-rendered HTML with `html/template` and htmx. SQLite runs without CGO. This keeps the application in one binary and avoids a Node build step.

See [the architecture and database plan](docs/architecture-plan.md) for package boundaries, the data model, and the anonymity rules.

Planned work is tracked in [GitHub Issues](https://github.com/fpawel/kudoretro/issues).

## Contributing

Every schema change updates both the migration chain in `internal/adapters/sqlite/migrations/` and the consolidated schema in `internal/adapters/sqlite/schema/schema.sql`. Until the first `v0.1.0` tag, edit `00001_initial.sql` directly. After that release, do not edit existing migration files; add a new migration instead.

Changes to `CHECK`, foreign key, or unique constraints must rebuild the affected table and run `PRAGMA foreign_key_check` before commit. The schema equivalence test compares fresh installation from `schema.sql` with the full migration chain.

## License

MIT. See [LICENSE](LICENSE).
