# Database upgrades

KudoRetro checks the `schema_release` marker at startup. A database without the `v0.1.0` marker was created by a pre-release test build and cannot be upgraded safely.

Before the first `v0.1.0` release, back up the database file, remove it, and start the service again. The service creates a clean database. Existing data from pre-release databases is not migrated.

After `v0.1.0`, back up the database before upgrading. The service applies pending migrations automatically at startup. Downgrading the application after a migration is not supported; restore a compatible database backup instead.
