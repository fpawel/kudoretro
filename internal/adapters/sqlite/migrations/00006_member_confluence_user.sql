-- +goose Up
ALTER TABLE team_members
    ADD COLUMN confluence_user TEXT NOT NULL DEFAULT ''
    CHECK (length(confluence_user) <= 255);

ALTER TABLE teams DROP COLUMN confluence_mentions_enabled;

-- +goose Down
ALTER TABLE teams
    ADD COLUMN confluence_mentions_enabled INTEGER NOT NULL DEFAULT 0
    CHECK (confluence_mentions_enabled IN (0, 1));

ALTER TABLE team_members DROP COLUMN confluence_user;
