# Database upgrades and recovery

KudoRetro checks the `schema_release` marker at startup. A database without the `v0.1.0` marker was created by a pre-release test build and cannot be upgraded safely.

Before the first `v0.1.0` release, back up the database file, remove it, and start the service again. The service creates a clean database. Existing data from pre-release databases is not migrated.

After `v0.1.0`, make and copy a database backup before upgrading. The service applies pending migrations automatically at startup. Downgrading the application after a migration is not supported; restore a compatible database backup instead.

## Docker Compose backup and restore

The app writes SQLite backups under `/data/backups` in the Compose volume. Copy them to the host before an upgrade or before changing the volume:

```sh
mkdir -p ./kudoretro-backups
docker compose cp kudoretro:/data/backups/. ./kudoretro-backups
```

Keep a copy outside the machine that runs KudoRetro. To restore a backup into the current Compose installation, stop the app first so SQLite has closed the database. Replace the filename below with the backup you want to restore:

```sh
docker compose stop kudoretro
docker compose run --rm -v ./kudoretro-backups:/restore:ro kudoretro restore /restore/kudoretro-YYYYMMDD-HHMMSS.db
docker compose up -d kudoretro
```

The restore command checks the backup, refuses a database schema newer than the running binary, and saves the current database beside it with a `.before-restore-<time>` suffix. The new database is owned by the application user. The restored database only contains changes that existed when that backup was made. Keep the pre-upgrade backup until the upgraded installation has been checked.

For a binary installation, stop the service and run the same command directly:

```sh
./kudoretro restore ./kudoretro-backups/kudoretro-YYYYMMDD-HHMMSS.db
```

Then start the service again. Set `DATABASE_PATH` to the same path used by the service.
