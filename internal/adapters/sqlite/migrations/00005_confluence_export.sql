-- +goose Up
ALTER TABLE teams
    ADD COLUMN confluence_mode TEXT NOT NULL DEFAULT 'off'
    CHECK (confluence_mode IN ('off', 'server', 'cloud'));

ALTER TABLE team_members
    ADD COLUMN confluence_user TEXT NOT NULL DEFAULT ''
    CHECK (length(confluence_user) <= 255);

-- +goose Down
ALTER TABLE team_members DROP COLUMN confluence_user;
ALTER TABLE teams DROP COLUMN confluence_mode;
