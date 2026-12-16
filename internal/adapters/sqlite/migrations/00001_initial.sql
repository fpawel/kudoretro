-- +goose Up
CREATE TABLE schema_release (
    version TEXT PRIMARY KEY CHECK (version = 'v0.1.0')
) WITHOUT ROWID;

INSERT INTO schema_release (version) VALUES ('v0.1.0');

CREATE TABLE teams (
    id TEXT PRIMARY KEY,
    name TEXT NOT NULL CHECK (length(name) BETWEEN 1 AND 100),
    language TEXT NOT NULL DEFAULT 'ru' CHECK (language IN ('ru', 'en')),
    created_at TEXT NOT NULL
) WITHOUT ROWID;

CREATE UNIQUE INDEX teams_name_unique ON teams (name);

CREATE TABLE accounts (
    id TEXT PRIMARY KEY,
    email TEXT NOT NULL UNIQUE,
    language TEXT CHECK (language IS NULL OR language IN ('ru', 'en')),
    key_salt BLOB NOT NULL CHECK (length(key_salt) = 32),
    password_hash TEXT,
    email_confirmed_at TEXT,
    auth_version INTEGER NOT NULL DEFAULT 0 CHECK (auth_version >= 0),
    created_at TEXT NOT NULL
) WITHOUT ROWID;

CREATE TABLE team_members (
    id TEXT PRIMARY KEY,
    team_id TEXT NOT NULL,
    account_id TEXT NOT NULL,
    display_name TEXT NOT NULL CHECK (length(display_name) BETWEEN 1 AND 100),
    avatar_color TEXT,
    position INTEGER NOT NULL CHECK (position >= 0),
    archived_at TEXT,
    is_admin INTEGER NOT NULL DEFAULT 0 CHECK (is_admin IN (0, 1)),
    UNIQUE (team_id, id),
    FOREIGN KEY (team_id) REFERENCES teams (id),
    FOREIGN KEY (account_id) REFERENCES accounts (id)
) WITHOUT ROWID;

CREATE UNIQUE INDEX team_members_one_active_account
    ON team_members (team_id, account_id) WHERE archived_at IS NULL;

CREATE INDEX team_members_by_account ON team_members (account_id);
CREATE INDEX team_members_active_by_account ON team_members (account_id, team_id, id) WHERE archived_at IS NULL;
CREATE INDEX team_members_by_team_position ON team_members (team_id, position, id);

CREATE TABLE member_avatars (
    team_id TEXT NOT NULL,
    member_id TEXT NOT NULL,
    image BLOB NOT NULL,
    updated_at TEXT NOT NULL,
    PRIMARY KEY (team_id, member_id),
    FOREIGN KEY (team_id, member_id) REFERENCES team_members (team_id, id) ON DELETE CASCADE
) WITHOUT ROWID;

CREATE TABLE credential_codes (
    id TEXT PRIMARY KEY,
    account_id TEXT NOT NULL,
    purpose TEXT NOT NULL CHECK (purpose IN ('activation', 'recovery')),
    code_hash TEXT NOT NULL,
    expires_at TEXT NOT NULL,
    attempts INTEGER NOT NULL DEFAULT 0 CHECK (attempts BETWEEN 0 AND 5),
    created_at TEXT NOT NULL,
    UNIQUE (account_id, purpose),
    FOREIGN KEY (account_id) REFERENCES accounts (id) ON DELETE CASCADE
) WITHOUT ROWID;

CREATE INDEX credential_codes_by_expiry ON credential_codes (expires_at);

CREATE TABLE email_change_requests (
    account_id TEXT PRIMARY KEY,
    old_email TEXT NOT NULL,
    new_email TEXT NOT NULL,
    token_hash TEXT NOT NULL UNIQUE,
    expires_at TEXT NOT NULL,
    created_at TEXT NOT NULL,
    FOREIGN KEY (account_id) REFERENCES accounts (id) ON DELETE CASCADE
) WITHOUT ROWID;

CREATE INDEX email_change_requests_by_expiry ON email_change_requests (expires_at);

CREATE TABLE retrospectives (
    id TEXT PRIMARY KEY,
    team_id TEXT NOT NULL,
    title TEXT NOT NULL CHECK (length(title) BETWEEN 1 AND 160),
    phase TEXT NOT NULL CHECK (phase IN ('collect', 'grouping', 'voting', 'discussion', 'results')),
    votes_per_column INTEGER CHECK (votes_per_column BETWEEN 1 AND 10),
    facilitator_member_id TEXT NOT NULL,
    created_at TEXT NOT NULL,
    CHECK ((phase IN ('collect', 'grouping') AND votes_per_column IS NULL) OR (phase IN ('voting', 'discussion', 'results') AND votes_per_column IS NOT NULL)),
    UNIQUE (team_id, id),
    FOREIGN KEY (team_id) REFERENCES teams (id),
    FOREIGN KEY (team_id, facilitator_member_id) REFERENCES team_members (team_id, id)
) WITHOUT ROWID;

CREATE INDEX retrospectives_by_team_created ON retrospectives (team_id, created_at DESC, id);
CREATE INDEX retrospectives_by_team_facilitator_phase ON retrospectives (team_id, facilitator_member_id, phase);

CREATE TABLE retro_member_keys (
    retro_id TEXT NOT NULL,
    member_id TEXT NOT NULL,
    key_check TEXT NOT NULL,
    PRIMARY KEY (retro_id, member_id),
    FOREIGN KEY (retro_id) REFERENCES retrospectives (id) ON DELETE CASCADE,
    FOREIGN KEY (member_id) REFERENCES team_members (id) ON DELETE CASCADE
) WITHOUT ROWID;

CREATE INDEX retro_member_keys_by_member ON retro_member_keys (member_id, retro_id);

CREATE TABLE retro_columns (
    id TEXT PRIMARY KEY,
    retro_id TEXT NOT NULL,
    title TEXT,
    title_key TEXT,
    kind TEXT NOT NULL CHECK (kind IN ('regular', 'kudos')),
    position INTEGER NOT NULL CHECK (position >= 0),
    CHECK ((title IS NULL) <> (title_key IS NULL)),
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
    body TEXT NOT NULL CHECK (length(body) BETWEEN 1 AND 2000),
    owner_tag TEXT,
    position INTEGER CHECK (position IS NULL OR position >= 0),
    vote_count INTEGER CHECK (vote_count >= 0),
    UNIQUE (retro_id, id),
    UNIQUE (retro_id, column_id, id),
    FOREIGN KEY (retro_id) REFERENCES retrospectives (id),
    FOREIGN KEY (retro_id, column_id) REFERENCES retro_columns (retro_id, id)
) WITHOUT ROWID;

CREATE INDEX cards_by_retro_column_position
    ON cards (retro_id, column_id, position, id);
CREATE INDEX cards_by_retro_position ON cards (retro_id, position, id);

CREATE TABLE entry_quota (
    retro_id TEXT NOT NULL,
    owner_key TEXT NOT NULL,
    column_id TEXT NOT NULL,
    used INTEGER NOT NULL CHECK (used >= 0),
    PRIMARY KEY (retro_id, owner_key, column_id),
    FOREIGN KEY (retro_id) REFERENCES retrospectives (id),
    FOREIGN KEY (retro_id, column_id) REFERENCES retro_columns (retro_id, id)
) WITHOUT ROWID;

CREATE INDEX entry_quota_by_retro_column ON entry_quota (retro_id, column_id);

CREATE TABLE themes (
    id TEXT PRIMARY KEY,
    retro_id TEXT NOT NULL,
    column_id TEXT NOT NULL,
    title TEXT NOT NULL CHECK (length(title) <= 100),
    position INTEGER NOT NULL CHECK (position >= 0),
    vote_count INTEGER CHECK (vote_count >= 0),
    UNIQUE (retro_id, id),
    UNIQUE (retro_id, column_id, id),
    FOREIGN KEY (retro_id) REFERENCES retrospectives (id),
    FOREIGN KEY (retro_id, column_id) REFERENCES retro_columns (retro_id, id)
) WITHOUT ROWID;

CREATE INDEX themes_by_retro_column_position ON themes (retro_id, column_id, position, id);
CREATE INDEX themes_by_retro_position ON themes (retro_id, position, id);

CREATE TABLE theme_cards (
    retro_id TEXT NOT NULL,
    card_id TEXT NOT NULL,
    theme_id TEXT NOT NULL,
    PRIMARY KEY (retro_id, card_id),
    FOREIGN KEY (retro_id, card_id) REFERENCES cards (retro_id, id),
    FOREIGN KEY (retro_id, theme_id) REFERENCES themes (retro_id, id) ON DELETE CASCADE
) WITHOUT ROWID;

CREATE INDEX theme_cards_by_retro_theme ON theme_cards (retro_id, theme_id, card_id);

CREATE TABLE votes (
    retro_id TEXT NOT NULL,
    voter_key TEXT NOT NULL,
    column_id TEXT NOT NULL,
    card_id TEXT,
    theme_id TEXT,
    CHECK ((card_id IS NOT NULL) <> (theme_id IS NOT NULL)),
    FOREIGN KEY (retro_id) REFERENCES retrospectives (id) ON DELETE CASCADE,
    FOREIGN KEY (retro_id, column_id) REFERENCES retro_columns (retro_id, id),
    FOREIGN KEY (retro_id, column_id, card_id) REFERENCES cards (retro_id, column_id, id),
    FOREIGN KEY (retro_id, column_id, theme_id) REFERENCES themes (retro_id, column_id, id)
);

CREATE UNIQUE INDEX votes_by_voter_card ON votes (retro_id, voter_key, card_id) WHERE card_id IS NOT NULL;
CREATE UNIQUE INDEX votes_by_voter_theme ON votes (retro_id, voter_key, theme_id) WHERE theme_id IS NOT NULL;
CREATE INDEX votes_by_retro_column ON votes (retro_id, column_id);
CREATE INDEX votes_by_retro_voter_column ON votes (retro_id, voter_key, column_id);
CREATE INDEX votes_by_retro_card ON votes (retro_id, card_id) WHERE card_id IS NOT NULL;
CREATE INDEX votes_by_retro_theme ON votes (retro_id, theme_id) WHERE theme_id IS NOT NULL;
CREATE INDEX votes_by_retro_column_card ON votes (retro_id, column_id, card_id) WHERE card_id IS NOT NULL;
CREATE INDEX votes_by_retro_column_theme ON votes (retro_id, column_id, theme_id) WHERE theme_id IS NOT NULL;

CREATE TABLE kudos_votes (
    retro_id TEXT NOT NULL,
    voter_key TEXT NOT NULL,
    recipient_member_id TEXT NOT NULL,
    PRIMARY KEY (retro_id, voter_key, recipient_member_id),
    FOREIGN KEY (retro_id) REFERENCES retrospectives (id) ON DELETE CASCADE,
    FOREIGN KEY (recipient_member_id) REFERENCES team_members (id) ON DELETE CASCADE
) WITHOUT ROWID;

CREATE INDEX kudos_votes_by_recipient_retro ON kudos_votes (recipient_member_id, retro_id);

CREATE TABLE kudos_vote_totals (
    retro_id TEXT NOT NULL,
    recipient_member_id TEXT NOT NULL,
    vote_count INTEGER NOT NULL CHECK (vote_count > 0),
    PRIMARY KEY (retro_id, recipient_member_id),
    FOREIGN KEY (retro_id) REFERENCES retrospectives (id) ON DELETE CASCADE,
    FOREIGN KEY (recipient_member_id) REFERENCES team_members (id) ON DELETE CASCADE
) WITHOUT ROWID;

CREATE INDEX kudos_vote_totals_by_recipient ON kudos_vote_totals (recipient_member_id, retro_id);

CREATE TABLE voting_done (
    retro_id TEXT NOT NULL,
    member_id TEXT NOT NULL,
    PRIMARY KEY (retro_id, member_id),
    FOREIGN KEY (retro_id) REFERENCES retrospectives (id) ON DELETE CASCADE,
    FOREIGN KEY (member_id) REFERENCES team_members (id) ON DELETE CASCADE
) WITHOUT ROWID;

CREATE INDEX voting_done_by_member ON voting_done (member_id, retro_id);

CREATE TABLE kudos (
    id TEXT PRIMARY KEY,
    team_id TEXT NOT NULL,
    retro_id TEXT NOT NULL,
    column_id TEXT NOT NULL,
    recipient_member_id TEXT NOT NULL,
    message TEXT NOT NULL CHECK (length(message) BETWEEN 1 AND 500),
    owner_tag TEXT,
    position INTEGER CHECK (position IS NULL OR position >= 0),
    UNIQUE (retro_id, id),
    FOREIGN KEY (team_id, retro_id) REFERENCES retrospectives (team_id, id),
    FOREIGN KEY (team_id, recipient_member_id) REFERENCES team_members (team_id, id),
    FOREIGN KEY (retro_id, column_id) REFERENCES retro_columns (retro_id, id)
) WITHOUT ROWID;

CREATE TABLE kudos_reactions (
    retro_id TEXT NOT NULL,
    kudos_id TEXT NOT NULL,
    kind TEXT NOT NULL CHECK (kind IN ('clap', 'heart', 'fire', 'laugh')),
    reaction_key TEXT NOT NULL,
    PRIMARY KEY (kudos_id, kind, reaction_key),
    FOREIGN KEY (retro_id) REFERENCES retrospectives (id) ON DELETE CASCADE,
    FOREIGN KEY (retro_id, kudos_id) REFERENCES kudos (retro_id, id) ON DELETE CASCADE
) WITHOUT ROWID;

CREATE INDEX kudos_reactions_by_retro_kudos_kind ON kudos_reactions (retro_id, kudos_id, kind);

CREATE TABLE kudos_reaction_totals (
    retro_id TEXT NOT NULL,
    kudos_id TEXT NOT NULL,
    kind TEXT NOT NULL CHECK (kind IN ('clap', 'heart', 'fire', 'laugh')),
    reaction_count INTEGER NOT NULL CHECK (reaction_count > 0),
    PRIMARY KEY (retro_id, kudos_id, kind),
    FOREIGN KEY (retro_id, kudos_id) REFERENCES kudos (retro_id, id) ON DELETE CASCADE,
    FOREIGN KEY (retro_id) REFERENCES retrospectives (id) ON DELETE CASCADE
) WITHOUT ROWID;

CREATE INDEX kudos_by_retro_column_position
    ON kudos (retro_id, column_id, position, id);
CREATE INDEX kudos_by_retro_position ON kudos (retro_id, position, id);
CREATE INDEX kudos_by_team_retro ON kudos (team_id, retro_id);
CREATE INDEX kudos_by_team_recipient ON kudos (team_id, recipient_member_id);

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
    body TEXT NOT NULL CHECK (length(body) BETWEEN 1 AND 500),
    responsible_member_id TEXT,
    completed INTEGER NOT NULL DEFAULT 0 CHECK (completed IN (0, 1)),
    created_at TEXT NOT NULL,
    FOREIGN KEY (team_id, retro_id) REFERENCES retrospectives (team_id, id),
    FOREIGN KEY (team_id, responsible_member_id) REFERENCES team_members (team_id, id)
) WITHOUT ROWID;

CREATE INDEX action_items_by_team_status
    ON action_items (team_id, completed, retro_id);
CREATE INDEX action_items_by_team_retro_created ON action_items (team_id, retro_id, created_at, id);
CREATE INDEX action_items_by_team_responsible ON action_items (team_id, responsible_member_id, retro_id) WHERE responsible_member_id IS NOT NULL;

-- +goose Down
DROP TABLE action_items;
DROP TABLE kudos_pair;
DROP TABLE kudos_reaction_totals;
DROP TABLE kudos_reactions;
DROP TABLE kudos;
DROP TABLE voting_done;
DROP TABLE kudos_vote_totals;
DROP TABLE kudos_votes;
DROP TABLE votes;
DROP TABLE theme_cards;
DROP TABLE themes;
DROP TABLE cards;
DROP TABLE entry_quota;
DROP TABLE retro_columns;
DROP TABLE retro_member_keys;
DROP TABLE retrospectives;
DROP TABLE email_change_requests;
DROP TABLE credential_codes;
DROP TABLE member_avatars;
DROP TABLE team_members;
DROP TABLE accounts;
DROP TABLE teams;
DROP TABLE schema_release;
