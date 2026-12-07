# Initial architecture and database plan

This proposal is for review before implementation. The first implementation stage will add only the project skeleton and operational files; feature tables will be introduced by the stages that need them.

## Package structure

- `cmd/kudoretro`: load environment configuration, construct dependencies, run the HTTP server, and coordinate graceful shutdown.
- `internal/domain`: team, roster member, retrospective, card, kudos, vote, and action item rules, including phase transitions and anonymity constraints.
- `internal/app`: use cases and the repository/event-publisher interfaces required by those use cases.
- `internal/adapters/sqlite`: SQLite connection setup, embedded migrations, and SQL repository implementations.
- `internal/adapters/http`: routes, request validation, session and CSRF handling, HTML templates, and static assets.
- `internal/adapters/sse`: per-retrospective topics, SSE provider setup, heartbeat, and shutdown behavior.
- `internal/config`: environment-backed address, database path, cookie signing secret, and base URL.
- `internal/i18n`: Russian and English locale files and translation lookup used by templates.

Templates and static assets will be embedded in the binary. The initial UI will use server-rendered HTML with `html/template` and htmx, without a Node build step.

## Database plan

SQLite will use WAL mode and embedded, forward-only migrations. Tables will be introduced incrementally alongside features:

- `teams`: random team ID, name, admin password hash, and creation time.
- `team_members`: random member ID, team ID, display name, optional avatar color, roster ordering, and nullable `archived_at`. Members are archived instead of physically deleted. Archived members remain available in historical retrospectives but cannot be selected as a kudos recipient or action-item owner.
- `retrospectives`: random retro ID, team ID, title, current phase, `votes_per_participant` (default `3`), facilitator-link token hash, participant-link token hash, and creation time.
- `retro_columns`: random column ID, retro ID, title, `kind` (`regular` or `kudos`), and position. A retro has its regular feedback columns and a kudos column. The kudos column is the board location for kudos entries; it is not a regular-card column.
- `cards`: random card ID, retro ID, `column_id`, body, nullable reveal `position`, and a random edit-token hash. `column_id` references `retro_columns.id` and must identify a `regular` column in the same retro. Cards have no participant ID, member ID, author hash, or other author reference. Their reveal position is assigned when the retro enters the reveal/grouping phase, persisted in SQLite, and used by every client so all participants see the same shuffled order.
- `themes`: random theme ID, retro ID, title, and position. `theme_cards` associates cards with themes; both references are scoped to the same retro.
- `votes`: retro ID, voter member ID, nullable `card_id`, and nullable `theme_id`. Exactly one target must be set, enforced by a `CHECK` constraint. Separate unique constraints on `(voter_member_id, card_id)` and `(voter_member_id, theme_id)` prevent duplicate votes for the same target. Votes are accepted only in the voting phase and limited by `votes_per_participant`; no individual votes or voter IDs are exposed to clients, only aggregate counts.
- `kudos`: random kudos ID, retro ID, `column_id`, recipient member ID, message, and a random edit-token hash. `column_id` references the retro's `retro_columns` row with `kind = 'kudos'`, associating each kudos with the dedicated kudos column. The database/application will reject a regular column for a kudos entry and require the recipient to be an active member of the retro's team. A kudos has no sender ID or sender-derived value. Its edit-token hash lets the originating browser edit or delete it during collection without storing the author's identity.
- `action_items`: random action ID, retro ID, text, optional responsible member ID, completion state, and creation time. A responsible member must be active when assigned; archived members already assigned to historical items remain visible in history.

IDs for cards, kudos, and themes will be opaque random UUIDs or 128-bit values from `crypto/rand`. They will not be generated from `INTEGER AUTOINCREMENT` or SQLite `rowid`, and application behavior will not depend on `rowid` ordering. Other entities can also use random IDs for consistency.

Foreign keys and same-retro checks will enforce ownership boundaries. Indexes will cover roster lookups, retro phase/ownership queries, card listing by retro and column, vote limit checks, and open action items by team. No schema field or audit record will connect a card or kudos to its author. Exact creation times for cards and kudos will not be returned to clients or written to logs. Reveal positions will be shuffled once and persisted, rather than recalculated on each request.
