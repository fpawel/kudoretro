-- +goose Up
ALTER TABLE team_members ADD COLUMN job_title TEXT NOT NULL DEFAULT '' CHECK (length(job_title) <= 60);
ALTER TABLE team_members ADD COLUMN about TEXT NOT NULL DEFAULT '' CHECK (length(about) <= 200);

-- +goose Down
ALTER TABLE team_members DROP COLUMN about;
ALTER TABLE team_members DROP COLUMN job_title;
