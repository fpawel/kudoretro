# KudoRetro

KudoRetro is a self-hosted retrospective app with anonymous feedback, kudos for specific teammates, one Go binary, and SQLite.

![A short walkthrough of collection, reveal, grouping, voting, discussion, and results](docs/screenshots/retrospective-walkthrough.gif)

## What teams can do

- Collect cards without showing who wrote them, then reveal and group the feedback.
- Vote on cards, themes, and kudos recipients without showing who voted.
- Send kudos to a teammate and react to each message.
- Keep action items with a named owner across retrospectives.
- Follow the board live while teammates make changes.

![Collecting anonymous feedback](docs/screenshots/collection.png)

The discussion keeps action items beside the board. Results bring voted themes, kudos, and follow-up work together.

![Discussion with action items](docs/screenshots/discussion.png)

![Retro results](docs/screenshots/results.png)

## Run from source

You need Docker Compose and OpenSSL. Copy the example settings and replace the placeholder `COOKIE_SECRET` with a value from `openssl rand -hex 32`:

```sh
cp .env.example .env
openssl rand -hex 32
```

Create the first team and administrator, then start the app:

```sh
docker compose run --build --rm kudoretro team create --name "Example Team" --admin-name "Alex Example" --admin-email "admin@example.com"
docker compose up -d
```

The first command prints a one-time activation code. Open <http://localhost/activate> to activate the account and choose a password, then sign in at <http://localhost/login>. The database and its backups stay in the `kudoretro-data` Docker volume.

## Anonymity

Cards and kudos have no author link in the database, and votes are not linked to voters in the results. After voting, individual votes and reactions are reduced to totals. Reading the database or its backups does not reveal who wrote a card or kudos message. This does not protect against a server operator who changes the app or captures a password at sign-in, since the password unlocks the anonymity keys. The team should run the server on infrastructure it controls. See [ADR 0002](docs/adr/0002-anonymity-threat-model.md) for the threat model.

## HTTPS, email, and backups

KudoRetro can request Let's Encrypt certificates when `TLS_DOMAIN` is set, or use a certificate and key from `TLS_CERT_FILE` and `TLS_KEY_FILE`. With TLS disabled it serves HTTP. See the [deployment guide](docs/deployment.md) for certificate setup and reverse proxy limits.

Set `BASE_URL` to the public address and keep `COOKIE_SECRET` private. `DATABASE_PATH` selects the SQLite file, `BACKUP_DIR` selects its backup directory, and `TZ` sets the date display time zone. SMTP is optional. Set `SMTP_HOST`, `SMTP_PORT`, and `SMTP_FROM` to send activation, recovery, and email confirmation messages; add `SMTP_USER` and `SMTP_PASSWORD` when the server requires authentication. Port 465 uses implicit TLS, and port 587 uses STARTTLS.

The service makes a backup at startup when needed and checks daily. It keeps the 14 newest files in `BACKUP_DIR`, which is on the data volume by default. Copy backups off the host. To restore, stop the service, replace the database with a backup, remove its `-wal` and `-shm` files, and start the service again. Read the [database upgrade guide](docs/database-upgrades.md) before updating an existing installation.

## Feedback and license

Ask questions or share ideas in [Discussions](https://github.com/fpawel/kudoretro/discussions), report bugs in [Issues](https://github.com/fpawel/kudoretro/issues), and use [SECURITY.md](SECURITY.md) for security reports. KudoRetro is available under the [MIT License](LICENSE).

## Development

See [CONTRIBUTING.md](CONTRIBUTING.md) for the Go version, test commands, and pull request guidance. The project uses server-rendered HTML, htmx, and static JavaScript without a frontend build step. Run `make e2e-auth` or `make e2e-voting` for browser checks. For local email testing, start Mailpit with `docker compose --profile dev up --build` and open <http://localhost:8025>. The project structure and data model are described in the [architecture plan](docs/architecture-plan.md).
