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

## Configuration

| Variable | Default | Description |
| --- | --- | --- |
| `HTTP_ADDR` | `:8080` | HTTP listen address |
| `DATABASE_PATH` | `/data/kudoretro.db` | SQLite database file |
| `COOKIE_SECRET` | Required | Secret of at least 32 bytes for signing cookies |
| `BASE_URL` | Empty | Public absolute URL used when generating links |

## Design

The service uses Go's `net/http`, the pure-Go `modernc.org/sqlite` driver with WAL, embedded SQL migrations, and server-rendered HTML with `html/template` and htmx. SQLite runs without CGO. This keeps the application in one binary and avoids a Node build step.

See [the architecture and database plan](docs/architecture-plan.md) for package boundaries, the data model, and the anonymity rules.

## Contributing

Every schema change updates both the migration chain in `internal/adapters/sqlite/migrations/` and the consolidated schema in `internal/adapters/sqlite/schema/schema.sql`. Until the first `v0.1.0` tag, edit `00001_initial.sql` directly. After that release, do not edit existing migration files; add a new migration instead.

Changes to `CHECK`, foreign key, or unique constraints must rebuild the affected table and run `PRAGMA foreign_key_check` before commit. The schema equivalence test compares fresh installation from `schema.sql` with the full migration chain.

## License

MIT. See [LICENSE](LICENSE).
