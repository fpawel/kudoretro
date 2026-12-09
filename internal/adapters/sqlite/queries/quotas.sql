-- name: GetQuotaUsage :many
SELECT column_id, used FROM entry_quota
WHERE retro_id = sqlc.arg(retro_id) AND owner_key = sqlc.arg(owner_key);

-- name: GetCollectionProgress :one
SELECT
    (SELECT count(DISTINCT owner_key) FROM entry_quota WHERE retro_id = sqlc.arg(retro_id) AND used > 0) AS contributors,
    (SELECT count(*) FROM team_members m JOIN retrospectives r ON r.team_id = m.team_id
     WHERE r.id = sqlc.arg(retro_id) AND m.archived_at IS NULL) AS participants;

-- name: IncrementQuota :one
INSERT INTO entry_quota (retro_id, owner_key, column_id, used)
SELECT sqlc.arg(retro_id), sqlc.arg(owner_key), sqlc.arg(column_id), 1
WHERE CAST(sqlc.arg(max_used) AS INTEGER) IS NOT NULL
ON CONFLICT (retro_id, owner_key, column_id) DO UPDATE SET used = used + 1
WHERE used < CAST(?4 AS INTEGER)
RETURNING used;

-- name: DecrementQuota :one
UPDATE entry_quota SET used = used - 1
WHERE retro_id = sqlc.arg(retro_id) AND owner_key = sqlc.arg(owner_key)
  AND column_id = sqlc.arg(column_id) AND used > 0
RETURNING used;

-- name: ClearEntryQuotas :exec
DELETE FROM entry_quota WHERE retro_id = sqlc.arg(retro_id);
