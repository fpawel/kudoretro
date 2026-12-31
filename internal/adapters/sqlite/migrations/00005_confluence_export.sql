-- +goose Up
ALTER TABLE teams
    ADD COLUMN confluence_mentions_enabled INTEGER NOT NULL DEFAULT 0
    CHECK (confluence_mentions_enabled IN (0, 1));

-- +goose Down
ALTER TABLE teams DROP COLUMN confluence_mentions_enabled;
