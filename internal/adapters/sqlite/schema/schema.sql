CREATE TABLE teams (
    id TEXT PRIMARY KEY,
    name TEXT NOT NULL,
    admin_password_hash TEXT NOT NULL,
    auth_mode TEXT NOT NULL DEFAULT 'legacy' CHECK (auth_mode IN ('legacy', 'password')),
    created_at TEXT NOT NULL
) WITHOUT ROWID;

CREATE UNIQUE INDEX teams_name_unique ON teams (name);

CREATE TABLE team_members (
    id TEXT PRIMARY KEY,
    team_id TEXT NOT NULL,
    display_name TEXT NOT NULL,
    avatar_color TEXT,
    position INTEGER NOT NULL,
    email TEXT,
    archived_at TEXT,
    password_hash TEXT,
    auth_version INTEGER NOT NULL DEFAULT 0 CHECK (auth_version >= 0),
    is_admin INTEGER NOT NULL DEFAULT 0 CHECK (is_admin IN (0, 1)),
    email_confirmed_at TEXT,
    UNIQUE (team_id, id),
    UNIQUE (team_id, email),
    CHECK ((archived_at IS NULL AND email IS NOT NULL) OR (archived_at IS NOT NULL AND email IS NULL)),
    FOREIGN KEY (team_id) REFERENCES teams (id)
) WITHOUT ROWID;

CREATE TABLE member_avatars (
    team_id TEXT NOT NULL,
    member_id TEXT NOT NULL,
    image BLOB NOT NULL,
    updated_at TEXT NOT NULL,
    PRIMARY KEY (team_id, member_id),
    FOREIGN KEY (team_id, member_id) REFERENCES team_members (team_id, id) ON DELETE CASCADE
) WITHOUT ROWID;

CREATE TABLE login_tokens (
    token_hash TEXT PRIMARY KEY,
    member_id TEXT NOT NULL,
    expires_at TEXT NOT NULL,
    used_at TEXT,
    FOREIGN KEY (member_id) REFERENCES team_members (id)
) WITHOUT ROWID;

CREATE INDEX login_tokens_by_member ON login_tokens (member_id, used_at, expires_at);

CREATE UNIQUE INDEX team_members_one_active_admin
    ON team_members (team_id) WHERE is_admin = 1 AND archived_at IS NULL;

CREATE TABLE credential_codes (
    id TEXT PRIMARY KEY,
    team_id TEXT NOT NULL,
    member_id TEXT NOT NULL,
    purpose TEXT NOT NULL CHECK (purpose IN ('activation', 'recovery', 'email-transfer')),
    code_hash TEXT NOT NULL,
    new_email TEXT,
    expires_at TEXT NOT NULL,
    attempts INTEGER NOT NULL DEFAULT 0 CHECK (attempts >= 0),
    created_at TEXT NOT NULL,
    CHECK ((purpose = 'email-transfer' AND new_email IS NOT NULL) OR
           (purpose <> 'email-transfer' AND new_email IS NULL)),
    UNIQUE (member_id, purpose),
    FOREIGN KEY (team_id, member_id) REFERENCES team_members (team_id, id) ON DELETE CASCADE
) WITHOUT ROWID;

CREATE INDEX credential_codes_by_expiry ON credential_codes (expires_at);

CREATE TABLE email_change_requests (
    id TEXT PRIMARY KEY,
    team_id TEXT NOT NULL,
    member_id TEXT NOT NULL,
    new_email TEXT NOT NULL,
    token_hash TEXT NOT NULL UNIQUE,
    expires_at TEXT NOT NULL,
    created_at TEXT NOT NULL,
    UNIQUE (member_id),
    FOREIGN KEY (team_id, member_id) REFERENCES team_members (team_id, id) ON DELETE CASCADE
) WITHOUT ROWID;

CREATE INDEX email_change_requests_by_expiry ON email_change_requests (expires_at);

CREATE TABLE retrospectives (
    id TEXT PRIMARY KEY,
    team_id TEXT NOT NULL,
    title TEXT NOT NULL,
    phase TEXT NOT NULL CHECK (phase IN ('collect', 'grouping', 'voting', 'discussion', 'results')),
    votes_per_column INTEGER CHECK (votes_per_column BETWEEN 1 AND 10),
    facilitator_member_id TEXT NOT NULL,
    created_at TEXT NOT NULL,
    UNIQUE (team_id, id),
    FOREIGN KEY (team_id) REFERENCES teams (id),
    FOREIGN KEY (team_id, facilitator_member_id) REFERENCES team_members (team_id, id)
) WITHOUT ROWID;

CREATE TABLE retro_columns (
    id TEXT PRIMARY KEY,
    retro_id TEXT NOT NULL,
    title TEXT NOT NULL,
    kind TEXT NOT NULL CHECK (kind IN ('regular', 'kudos')),
    position INTEGER NOT NULL,
    UNIQUE (retro_id, id),
    UNIQUE (retro_id, position),
    FOREIGN KEY (retro_id) REFERENCES retrospectives (id)
) WITHOUT ROWID;

CREATE UNIQUE INDEX retro_columns_one_kudos_column
    ON retro_columns (retro_id)
    WHERE kind = 'kudos';

CREATE TABLE cards (
    id TEXT PRIMARY KEY,
    retro_id TEXT NOT NULL,
    column_id TEXT NOT NULL,
    body TEXT NOT NULL,
    owner_tag TEXT,
    position INTEGER,
    vote_count INTEGER CHECK (vote_count >= 0),
    UNIQUE (retro_id, id),
    FOREIGN KEY (retro_id) REFERENCES retrospectives (id),
    FOREIGN KEY (retro_id, column_id) REFERENCES retro_columns (retro_id, id)
) WITHOUT ROWID;

CREATE INDEX cards_by_retro_column_position
    ON cards (retro_id, column_id, position, id);

CREATE TABLE entry_quota (
    retro_id TEXT NOT NULL,
    owner_key TEXT NOT NULL,
    column_id TEXT NOT NULL,
    used INTEGER NOT NULL CHECK (used >= 0),
    PRIMARY KEY (retro_id, owner_key, column_id),
    FOREIGN KEY (retro_id) REFERENCES retrospectives (id),
    FOREIGN KEY (retro_id, column_id) REFERENCES retro_columns (retro_id, id)
) WITHOUT ROWID;

CREATE TABLE themes (
    id TEXT PRIMARY KEY,
    retro_id TEXT NOT NULL,
    column_id TEXT NOT NULL,
    title TEXT NOT NULL CHECK (length(title) <= 100),
    position INTEGER NOT NULL,
    vote_count INTEGER CHECK (vote_count >= 0),
    UNIQUE (retro_id, id),
    FOREIGN KEY (retro_id) REFERENCES retrospectives (id),
    FOREIGN KEY (retro_id, column_id) REFERENCES retro_columns (retro_id, id)
) WITHOUT ROWID;

CREATE TABLE theme_cards (
    retro_id TEXT NOT NULL,
    card_id TEXT NOT NULL,
    theme_id TEXT NOT NULL,
    PRIMARY KEY (retro_id, card_id),
    FOREIGN KEY (retro_id, card_id) REFERENCES cards (retro_id, id),
    FOREIGN KEY (retro_id, theme_id) REFERENCES themes (retro_id, id) ON DELETE CASCADE
) WITHOUT ROWID;

CREATE TABLE votes (
    retro_id TEXT NOT NULL,
    voter_key TEXT NOT NULL,
    column_id TEXT NOT NULL,
    card_id TEXT,
    theme_id TEXT,
    CHECK ((card_id IS NOT NULL) <> (theme_id IS NOT NULL)),
    FOREIGN KEY (retro_id) REFERENCES retrospectives (id) ON DELETE CASCADE,
    FOREIGN KEY (retro_id, column_id) REFERENCES retro_columns (retro_id, id),
    FOREIGN KEY (retro_id, card_id) REFERENCES cards (retro_id, id),
    FOREIGN KEY (retro_id, theme_id) REFERENCES themes (retro_id, id)
);

CREATE UNIQUE INDEX votes_by_voter_card ON votes (retro_id, voter_key, card_id) WHERE card_id IS NOT NULL;
CREATE UNIQUE INDEX votes_by_voter_theme ON votes (retro_id, voter_key, theme_id) WHERE theme_id IS NOT NULL;

CREATE TABLE kudos_votes (
    retro_id TEXT NOT NULL,
    voter_key TEXT NOT NULL,
    recipient_member_id TEXT NOT NULL,
    PRIMARY KEY (retro_id, voter_key, recipient_member_id),
    FOREIGN KEY (retro_id) REFERENCES retrospectives (id) ON DELETE CASCADE,
    FOREIGN KEY (recipient_member_id) REFERENCES team_members (id) ON DELETE CASCADE
) WITHOUT ROWID;

CREATE TABLE kudos_vote_totals (
    retro_id TEXT NOT NULL,
    recipient_member_id TEXT NOT NULL,
    vote_count INTEGER NOT NULL CHECK (vote_count > 0),
    PRIMARY KEY (retro_id, recipient_member_id),
    FOREIGN KEY (retro_id) REFERENCES retrospectives (id) ON DELETE CASCADE,
    FOREIGN KEY (recipient_member_id) REFERENCES team_members (id) ON DELETE CASCADE
) WITHOUT ROWID;

CREATE TABLE voting_done (
    retro_id TEXT NOT NULL,
    member_id TEXT NOT NULL,
    PRIMARY KEY (retro_id, member_id),
    FOREIGN KEY (retro_id) REFERENCES retrospectives (id) ON DELETE CASCADE,
    FOREIGN KEY (member_id) REFERENCES team_members (id) ON DELETE CASCADE
) WITHOUT ROWID;

CREATE TABLE kudos (
    id TEXT PRIMARY KEY,
    team_id TEXT NOT NULL,
    retro_id TEXT NOT NULL,
    column_id TEXT NOT NULL,
    recipient_member_id TEXT NOT NULL,
    message TEXT NOT NULL,
    owner_tag TEXT,
    position INTEGER,
    UNIQUE (retro_id, id),
    FOREIGN KEY (team_id, retro_id) REFERENCES retrospectives (team_id, id),
    FOREIGN KEY (team_id, recipient_member_id) REFERENCES team_members (team_id, id),
    FOREIGN KEY (retro_id, column_id) REFERENCES retro_columns (retro_id, id)
) WITHOUT ROWID;

CREATE INDEX kudos_by_retro_column_position
    ON kudos (retro_id, column_id, position, id);

CREATE TABLE kudos_pair (
    retro_id TEXT NOT NULL,
    pair_key TEXT NOT NULL,
    PRIMARY KEY (retro_id, pair_key),
    FOREIGN KEY (retro_id) REFERENCES retrospectives (id)
) WITHOUT ROWID;

CREATE TABLE action_items (
    id TEXT PRIMARY KEY,
    team_id TEXT NOT NULL,
    retro_id TEXT NOT NULL,
    body TEXT NOT NULL,
    responsible_member_id TEXT,
    completed INTEGER NOT NULL DEFAULT 0 CHECK (completed IN (0, 1)),
    created_at TEXT NOT NULL,
    FOREIGN KEY (team_id, retro_id) REFERENCES retrospectives (team_id, id),
    FOREIGN KEY (team_id, responsible_member_id) REFERENCES team_members (team_id, id)
) WITHOUT ROWID;

CREATE INDEX action_items_by_team_status
    ON action_items (team_id, completed, retro_id);
