# KudoRetro

[Get the latest release](https://github.com/fpawel/kudoretro/releases/latest)

KudoRetro is a self-hosted team retrospective app with anonymous feedback, kudos for specific teammates, one Go binary, and SQLite.

![A short walkthrough of collection, reveal, grouping, voting, discussion, and results](docs/screenshots/retrospective-walkthrough.gif)

## What teams can do

- Collect cards anonymously, reveal and group them, then vote on cards and themes.
- Send kudos to a teammate and react to each message.
- Keep action items with an owner across retrospectives.
- Follow the board live while teammates make changes.

![Collecting anonymous feedback](docs/screenshots/collection.png)

![Kudos messages and reactions](docs/screenshots/kudos.png)

![Retro results](docs/screenshots/results.png)

## Quick start with Docker

You need Docker and OpenSSL. Set a session secret and create a persistent data volume:

```sh
export COOKIE_SECRET="$(openssl rand -hex 32)"
docker volume create kudoretro-data
```

Create your team and first administrator, then start the server:

```sh
docker run --rm -v kudoretro-data:/data -e COOKIE_SECRET -e BASE_URL=http://localhost:8080 ghcr.io/fpawel/kudoretro:latest team create --name "Example Team" --admin-name "Alex Example" --admin-email "admin@example.com"
docker run -d --name kudoretro -p 8080:8080 -v kudoretro-data:/data -e COOKIE_SECRET -e BASE_URL=http://localhost:8080 ghcr.io/fpawel/kudoretro:latest
```

Give the container a moment to start, then open <http://localhost:8080/activate> and use the one-time code printed by `team create`. Set a password, then sign in at <http://localhost:8080/login>. The database stays in the `kudoretro-data` volume.

See the [administrator guide](docs/admin-guide.md) for team management and account recovery.

## Docker Compose

Copy the example settings and generate a secret in `.env`:

```sh
cp .env.example .env
sed -i.bak "s/^COOKIE_SECRET=.*/COOKIE_SECRET=$(openssl rand -hex 32)/" .env
```

Create the first team and start KudoRetro:

```sh
docker compose run --rm kudoretro team create --name "Example Team" --admin-name "Alex Example" --admin-email "admin@example.com"
docker compose up -d
```

After `docker compose up -d`, give the service a moment to start before opening <http://localhost:8080>. Compose pulls `ghcr.io/fpawel/kudoretro:latest`. Releases also publish version tags such as `0.1.0` and `0.1`. It uses a named volume for the database and backups. Read the [deployment guide](docs/deployment.md) before enabling TLS or putting the service behind a proxy.

## Run a release binary

Download an archive for Linux, macOS, or Windows from the [latest release](https://github.com/fpawel/kudoretro/releases/latest). For example, on Linux amd64:

```sh
VERSION="$(curl -fsSL https://api.github.com/repos/fpawel/kudoretro/releases/latest | sed -nE 's/^[[:space:]]*"tag_name":[[:space:]]*"v?([^"]+)".*/\1/p')"
test -n "$VERSION"
ARCHIVE="kudoretro_${VERSION}_linux_amd64.tar.gz"
curl -fLO "https://github.com/fpawel/kudoretro/releases/download/v${VERSION}/${ARCHIVE}"
curl -fLO "https://github.com/fpawel/kudoretro/releases/download/v${VERSION}/checksums.txt"
sha256sum -c --ignore-missing checksums.txt
tar -xzf "$ARCHIVE"
export DATABASE_PATH="$HOME/.local/share/kudoretro/kudoretro.db"
export BACKUP_DIR="$HOME/.local/share/kudoretro/backups"
export COOKIE_SECRET="$(openssl rand -hex 32)"
export BASE_URL=http://localhost:8080
mkdir -p "$(dirname "$DATABASE_PATH")"
./kudoretro team create --name "Example Team" --admin-name "Alex Example" --admin-email "admin@example.com"
./kudoretro
```

On macOS, use `shasum -a 256` to compare the downloaded archive with its entry in `checksums.txt`.

The server listens on port 8080 by default. Keep the cookie secret safe and use the same value after restarts. See the [deployment guide](docs/deployment.md) for all settings.

## Anonymity

Reading the database, backups, and logs does not identify authors of cards and kudos. After voting, individual votes and reactions are reduced to totals. A server operator with root access can replace the app or JavaScript, or capture passwords during sign-in, and learn authorship. Teams should run KudoRetro on infrastructure they control. See [ADR 0002](docs/adr/0002-anonymity-threat-model.md).

## HTTPS, email, and backups

KudoRetro can get Let's Encrypt certificates when `TLS_DOMAIN` is set or use files from `TLS_CERT_FILE` and `TLS_KEY_FILE`. Built-in TLS is off by default in Compose. SMTP can send activation, recovery, and email-change messages. The app backs up SQLite on startup when needed and checks for a backup daily. See the [deployment guide](docs/deployment.md) and [database upgrade guide](docs/database-upgrades.md).

To copy the automatic backups out of the Compose volume:

```sh
mkdir -p ./kudoretro-backups
docker compose cp kudoretro:/data/backups/. ./kudoretro-backups
```

To restore one, stop the app, run the restore command, then start it again. Use the actual backup filename from `kudoretro-backups`:

```sh
docker compose stop kudoretro
docker compose run --rm -v ./kudoretro-backups:/restore:ro kudoretro restore /restore/kudoretro-YYYYMMDD-HHMMSS.db
docker compose up -d kudoretro
```

The restore command checks the backup and saves the current database beside it before replacing it. For binary installs, stop the service and run `./kudoretro restore ./kudoretro-backups/kudoretro-YYYYMMDD-HHMMSS.db` with the same `DATABASE_PATH` as the service. A restore replaces all changes made after that backup. See the [database upgrade guide](docs/database-upgrades.md).

## Feedback and license

Ask questions or share ideas in [Discussions](https://github.com/fpawel/kudoretro/discussions), report bugs in [Issues](https://github.com/fpawel/kudoretro/issues), and use [SECURITY.md](SECURITY.md) for security reports. KudoRetro is available under the [MIT License](LICENSE).

## Development

To build from source, start with the local Compose override:

```sh
docker compose -f docker-compose.yml -f docker-compose.dev.yml --profile dev up -d --build
```

For local email testing, open <http://localhost:8025>. Run `go test ./...`, `golangci-lint run`, `make sqlc-check`, or `make e2e-voting` for checks. Read [CONTRIBUTING.md](CONTRIBUTING.md) for setup details and the [project roadmap](https://github.com/fpawel/kudoretro/issues/87) for planned work.
