# Architecture

KudoRetro renders HTML on the server with `html/template` and uses htmx and small static JavaScript files for board updates and interactions. There is no frontend build step. Russian and English interface strings live in the Go catalog under `internal/i18n`. User-entered text, such as retro titles and cards, is not translated.

The application is a single Go process with one SQLite database file. The database uses WAL mode, an incremental Goose migration chain under `internal/adapters/sqlite/migrations`, and a consolidated fresh-install schema in `internal/adapters/sqlite/schema/schema.sql`. Startup checks integrity, applies pending migrations, takes an exclusive database lock, and starts the backup worker. A `schema_release` marker identifies databases created with the v0.1.0 schema. Existing migrations must not be edited after that release; schema changes use new migrations and update the consolidated schema.

## Packages

- `cmd/kudoretro` loads configuration, starts the HTTP and optional HTTPS servers, and provides `team create`, `team seed-demo`, and `version` commands.
- `internal/domain` contains retrospective, membership, card, kudos, and action-item types and rules.
- `internal/app` contains team, authentication, retrospective, and demo-team use cases and repository interfaces.
- `internal/adapters/sqlite` implements the repositories and database migrations.
- `internal/adapters/web` contains HTTP routes, form validation, session and CSRF handling, templates, and static assets.
- `internal/adapters/sse` publishes generic board-change events by retrospective.
- `internal/adapters/smtp` sends activation, recovery, and email-change messages.
- `internal/config` reads server, database, cookie, TLS, and SMTP settings from the environment.

## Accounts and anonymity

An account owns its email, password, confirmation state, and personal anonymity key salt. Team-specific names, language, role, archive state, job title, and about text live on membership rows. A person can have different membership details in different teams. The member summary at `/profile/summary` only reads received kudos and action items assigned to the signed-in member in the current team.

Cards and kudos have no sender member ID. While collecting, the application uses independent HMAC-derived owner tags so a participant can edit their own entries. Reveal clears those tags and stores a shuffled display order. Vote keys are also HMAC-derived from a personal key; individual votes are removed when voting finishes and replaced with totals. Private reaction rows are reduced to totals when discussion ends. See [ADR 0002](adr/0002-anonymity-threat-model.md) for the threat model and its limits.

## Retrospectives

A team can have one unfinished retrospective. A partial unique index enforces this in SQLite, and the application reports the same conflict when creation is attempted again. A retrospective moves through `collect`, `grouping`, `voting`, `discussion`, and `results`. Collection hides other participants' card and kudos text. Voting has a per-column budget. Results and the Markdown export show public totals without author or sender fields.

Kudos are messages addressed to active team members. They stay separate from feedback cards and can receive reactions during voting and discussion. The results summary groups kudos by recipient, while the export includes message text and reaction totals.

During discussion, a facilitator can add, edit, and delete action items and assign an active member. Completion can be changed by a team admin, the responsible member, the facilitator of the source retrospective, or a facilitator of an unfinished team retrospective. The team action-items page lists work across retrospectives. The board and page use the same permission checks, and status changes publish updates to the source retrospective and unfinished boards.

The retrospectives list shows the current unfinished retrospective separately from completed retrospectives. Completed rows include only aggregate card, kudos, and action-item counts. Retrospectives can only be deleted by a team admin in collection or grouping when they have no votes or action items.

## Web updates and operations

Board events contain no member, entry, or vote data. Each subscriber's `/fragment` request renders HTML using that member's language, and swaps update board tabs while preserving drafts. Personal profile, roster, action-item, results, and export pages use the same server-side language selection.

TLS is off by default. The binary supports Let's Encrypt certificates and certificate files; Compose enables direct TLS only through the TLS override files. A plain HTTP Compose deployment binds only host port 8080 for a local browser or reverse proxy. See [deployment and configuration](deployment.md) for the three deployment modes.

The service creates a SQLite backup at startup when needed and checks daily. Backups must be copied off the host. See [database upgrades](database-upgrades.md) before updating an existing installation.
