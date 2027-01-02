-- +goose Up
ALTER TABLE retrospectives
    ADD COLUMN timer_phase TEXT NOT NULL DEFAULT '' CHECK (timer_phase IN ('', 'collect', 'discussion'));
ALTER TABLE retrospectives
    ADD COLUMN timer_theme_id TEXT NOT NULL DEFAULT '';
ALTER TABLE retrospectives
    ADD COLUMN timer_end_at_ms INTEGER NOT NULL DEFAULT 0 CHECK (timer_end_at_ms >= 0);
ALTER TABLE retrospectives
    ADD COLUMN timer_remaining_ms INTEGER NOT NULL DEFAULT 0 CHECK (timer_remaining_ms >= 0);
-- +goose Down
ALTER TABLE retrospectives DROP COLUMN timer_remaining_ms;
ALTER TABLE retrospectives DROP COLUMN timer_end_at_ms;
ALTER TABLE retrospectives DROP COLUMN timer_theme_id;
ALTER TABLE retrospectives DROP COLUMN timer_phase;
