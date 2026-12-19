-- +goose Up
CREATE UNIQUE INDEX retrospectives_one_unfinished_per_team
    ON retrospectives (team_id)
    WHERE phase <> 'results';

-- +goose Down
DROP INDEX retrospectives_one_unfinished_per_team;
