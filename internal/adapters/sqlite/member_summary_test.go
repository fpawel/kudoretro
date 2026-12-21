package sqlite

import (
	"context"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestMemberSummaryReturnsOnlyVisibleReceivedKudosAndAssignedActionItems(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	db, err := Open(ctx, filepath.Join(t.TempDir(), "member-summary.db"))
	require.NoError(t, err)
	t.Cleanup(func() { _ = db.Close() })
	require.NoError(t, Migrate(ctx, db))
	insertVotingFixture(t, db, "results")
	insertMemberFixture(ctx, t, db, "other", "team", "Other Member", "other@example.test", 1, nil)

	for _, retro := range []struct{ id, title, phase, created string }{
		{"retro-old", "Older retro", "results", "2026-01-01T00:00:00Z"},
		{"retro-hidden", "Still collecting", "collect", "2026-01-03T00:00:00Z"},
		{"retro-deleted", "Deleted retro", "results", "2026-01-04T00:00:00Z"},
	} {
		_, execErr := db.ExecContext(ctx, `INSERT INTO retrospectives (id, team_id, title, phase, votes_per_column, facilitator_member_id, created_at)
			VALUES (?, 'team', ?, ?, CASE WHEN ? IN ('voting', 'discussion', 'results') THEN 3 ELSE NULL END, 'member', ?)`, retro.id, retro.title, retro.phase, retro.phase, retro.created)
		require.NoError(t, execErr)
		_, execErr = db.ExecContext(ctx, `INSERT INTO retro_columns (id, retro_id, title, kind, position) VALUES (?, ?, 'Kudos', 'kudos', 0)`, retro.id+"-kudos-column", retro.id)
		require.NoError(t, execErr)
	}
	for _, kudos := range []struct{ id, retroID, recipient, message string }{
		{"kudos-result-a", "retro", "member", "Visible newer one"},
		{"kudos-result-b", "retro", "member", "Visible newer two"},
		{"kudos-old", "retro-old", "member", "Visible older"},
		{"kudos-hidden", "retro-hidden", "member", "Hidden until reveal"},
		{"kudos-other-recipient", "retro", "other", "Not for this member"},
		{"kudos-deleted", "retro-deleted", "member", "Must disappear with retro"},
	} {
		columnID := "kudos"
		if kudos.retroID != "retro" {
			columnID = kudos.retroID + "-kudos-column"
		}
		_, execErr := db.ExecContext(ctx, `INSERT INTO kudos (id, team_id, retro_id, column_id, recipient_member_id, message, owner_tag, position)
			VALUES (?, 'team', ?, ?, ?, ?, 'opaque-author-tag', 0)`, kudos.id, kudos.retroID, columnID, kudos.recipient, kudos.message)
		require.NoError(t, execErr)
	}
	for _, item := range []struct {
		id, retroID, body string
		completed         int
		responsible       string
	}{
		{"action-done", "retro", "Completed action", 1, "member"},
		{"action-open-old", "retro-old", "Open action", 0, "member"},
		{"action-other", "retro", "Other member action", 0, "other"},
		{"action-deleted", "retro-deleted", "Deleted action", 0, "member"},
	} {
		_, execErr := db.ExecContext(ctx, `INSERT INTO action_items (id, team_id, retro_id, body, responsible_member_id, completed, created_at)
			VALUES (?, 'team', ?, ?, ?, ?, '2026-01-01T00:00:00Z')`, item.id, item.retroID, item.body, item.responsible, item.completed)
		require.NoError(t, execErr)
	}
	_, err = db.ExecContext(ctx, `DELETE FROM action_items WHERE retro_id = 'retro-deleted'`)
	require.NoError(t, err)
	_, err = db.ExecContext(ctx, `DELETE FROM kudos WHERE retro_id = 'retro-deleted'`)
	require.NoError(t, err)
	_, err = db.ExecContext(ctx, `DELETE FROM retro_columns WHERE retro_id = 'retro-deleted'`)
	require.NoError(t, err)
	_, err = db.ExecContext(ctx, `DELETE FROM retrospectives WHERE id = 'retro-deleted'`)
	require.NoError(t, err)
	_, err = db.ExecContext(ctx, `INSERT INTO teams (id, name, created_at) VALUES ('other-team', 'Other Team', '2026-01-01T00:00:00Z')`)
	require.NoError(t, err)
	insertMemberFixture(ctx, t, db, "other-team-member", "other-team", "Other Team Member", "other-team-member@example.test", 0, nil)
	_, err = db.ExecContext(ctx, `INSERT INTO retrospectives (id, team_id, title, phase, votes_per_column, facilitator_member_id, created_at)
		VALUES ('retro-other-team', 'other-team', 'Other team retro', 'results', 3, 'other-team-member', '2026-01-05T00:00:00Z')`)
	require.NoError(t, err)
	_, err = db.ExecContext(ctx, `INSERT INTO retro_columns (id, retro_id, title, kind, position) VALUES ('other-team-kudos', 'retro-other-team', 'Kudos', 'kudos', 0)`)
	require.NoError(t, err)
	_, err = db.ExecContext(ctx, `INSERT INTO kudos (id, team_id, retro_id, column_id, recipient_member_id, message) VALUES ('other-team-kudos-row', 'other-team', 'retro-other-team', 'other-team-kudos', 'other-team-member', 'Other team message')`)
	require.NoError(t, err)

	summary, err := NewRetroRepository(db).MemberSummary(ctx, "team", "member")
	require.NoError(t, err)
	require.Len(t, summary.ReceivedKudos, 2)
	assert.Equal(t, "retro", string(summary.ReceivedKudos[0].RetroID), "newest visible retro is first")
	assert.Equal(t, 2, summary.ReceivedKudos[0].Count)
	assert.Equal(t, []string{"Visible newer one", "Visible newer two"}, summary.ReceivedKudos[0].Messages)
	assert.Equal(t, "retro-old", string(summary.ReceivedKudos[1].RetroID))
	assert.Equal(t, 3, summary.TotalKudos, "only the three visible kudos should be counted")
	require.Len(t, summary.ActionItems, 2)
	assert.Equal(t, "Open action", summary.ActionItems[0].Body, "open items come first")
	assert.False(t, summary.ActionItems[0].Completed)
	assert.Equal(t, "retro-old", string(summary.ActionItems[0].RetroID))
	assert.Equal(t, "Completed action", summary.ActionItems[1].Body)
	assert.True(t, summary.ActionItems[1].Completed)
	for _, message := range append(summary.ReceivedKudos[0].Messages, summary.ReceivedKudos[1].Messages...) {
		assert.NotContains(t, message, "opaque-author-tag")
		assert.NotContains(t, message, "Other Member")
	}
	assert.NotContains(t, summary.ReceivedKudos[0].Messages, "Hidden until reveal")
	assert.NotContains(t, summary.ReceivedKudos[0].Messages, "Not for this member")
	assert.NotContains(t, summary.ReceivedKudos[0].Messages, "Must disappear with retro")
	assert.NotContains(t, summary.ReceivedKudos[0].Messages, "Other team message")
	assert.NotContains(t, summary.ActionItems[0].Body, "Deleted action")
	assert.NotContains(t, summary.ActionItems[0].Body, "Other member action")
}
