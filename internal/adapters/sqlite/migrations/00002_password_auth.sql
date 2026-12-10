-- +goose Up
ALTER TABLE teams ADD COLUMN auth_mode TEXT NOT NULL DEFAULT 'legacy'
    CHECK (auth_mode IN ('legacy', 'password'));

ALTER TABLE team_members ADD COLUMN password_hash TEXT;
ALTER TABLE team_members ADD COLUMN auth_version INTEGER NOT NULL DEFAULT 0 CHECK (auth_version >= 0);
ALTER TABLE team_members ADD COLUMN is_admin INTEGER NOT NULL DEFAULT 0 CHECK (is_admin IN (0, 1));
ALTER TABLE team_members ADD COLUMN email_confirmed_at TEXT;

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

-- +goose Down
DROP INDEX credential_codes_by_expiry;
DROP TABLE credential_codes;
DROP INDEX team_members_one_active_admin;
ALTER TABLE team_members DROP COLUMN email_confirmed_at;
ALTER TABLE team_members DROP COLUMN is_admin;
ALTER TABLE team_members DROP COLUMN auth_version;
ALTER TABLE team_members DROP COLUMN password_hash;
ALTER TABLE teams DROP COLUMN auth_mode;
