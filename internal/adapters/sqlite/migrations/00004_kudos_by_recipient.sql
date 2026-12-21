-- +goose Up
CREATE INDEX kudos_by_recipient_retro ON kudos (recipient_member_id, retro_id);

-- +goose Down
DROP INDEX kudos_by_recipient_retro;
