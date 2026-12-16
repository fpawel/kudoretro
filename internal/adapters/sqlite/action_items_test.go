package sqlite

import (
	"context"
	"fmt"
	"path/filepath"
	"testing"
	"time"

	"github.com/fpawel/kudoretro/internal/adapters/sqlite/sqlcgen"
	"github.com/fpawel/kudoretro/internal/app"
	"github.com/fpawel/kudoretro/internal/domain"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestActionItemsAndDiscussionCompletion(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	db, err := Open(ctx, filepath.Join(t.TempDir(), "action-items.db"))
	require.NoError(t, err)
	t.Cleanup(func() { _ = db.Close() })
	require.NoError(t, Migrate(ctx, db))
	insertVotingFixture(t, db, "discussion")
	insertMemberFixture(ctx, t, db, "owner", "team", "Action Owner", "owner@example.test", 1, nil)
	insertMemberFixture(ctx, t, db, "archived-owner", "team", "Archived Owner", "archived-owner@example.test", 2, nil)
	_, err = db.ExecContext(ctx, `INSERT INTO kudos (id, team_id, retro_id, column_id, recipient_member_id, message, position)
		VALUES ('kudos-a', 'team', 'retro', 'kudos', 'owner', 'Thanks', 1)`)
	require.NoError(t, err)
	_, err = db.ExecContext(ctx, `INSERT INTO kudos_reactions (retro_id, kudos_id, kind, reaction_key)
		VALUES ('retro', 'kudos-a', 'clap', 'opaque-a'), ('retro', 'kudos-a', 'clap', 'opaque-b'), ('retro', 'kudos-a', 'heart', 'opaque-c')`)
	require.NoError(t, err)

	repository := NewRetroRepository(db)
	first := domain.ActionItem{ID: "action-b", TeamID: "team", RetroID: "retro", Body: "Second by time", ResponsibleMemberID: "archived-owner", CreatedAt: time.Date(2026, 1, 2, 0, 0, 0, 0, time.UTC)}
	second := domain.ActionItem{ID: "action-a", TeamID: "team", RetroID: "retro", Body: "First by time", ResponsibleMemberID: "owner", CreatedAt: time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)}
	require.NoError(t, repository.CreateActionItem(ctx, &first))
	require.NoError(t, repository.CreateActionItem(ctx, &second))
	_, err = db.ExecContext(ctx, `UPDATE team_members SET archived_at = '2026-01-02T00:00:00Z' WHERE id = 'archived-owner'`)
	require.NoError(t, err)
	require.ErrorIs(t, repository.CreateActionItem(ctx, &domain.ActionItem{ID: "action-inactive", TeamID: "team", RetroID: "retro", Body: "Inactive", ResponsibleMemberID: "archived-owner", CreatedAt: time.Now().UTC()}), app.ErrActionItemResponsibleUnavailable)

	items, err := sqlcgen.New(db).ListActionItems(ctx, sqlcgen.ListActionItemsParams{TeamID: "team", RetroID: "retro"})
	require.NoError(t, err)
	require.Len(t, items, 2)
	assert.Equal(t, "action-a", items[0].ID, "action items should sort by creation time and then ID")
	assert.Equal(t, "action-b", items[1].ID)
	assert.Equal(t, "Archived Owner", items[1].ResponsibleName, "archiving the responsible member keeps the displayed name")

	require.NoError(t, repository.UpdateActionItem(ctx, "team", "retro", "action-b", "Updated body", "archived-owner"), "an unchanged archived assignee can remain on an edited item")
	require.ErrorIs(t, repository.UpdateActionItem(ctx, "team", "retro", "action-a", "Updated body", "archived-owner"), app.ErrActionItemResponsibleUnavailable, "a new archived assignee cannot be selected")
	require.ErrorIs(t, repository.DeleteActionItem(ctx, "team", "retro", "missing"), app.ErrActionItemNotFound)

	require.NoError(t, repository.FinishDiscussion(ctx, "team", "retro"))
	var phase string
	require.NoError(t, db.QueryRowContext(ctx, `SELECT phase FROM retrospectives WHERE id = 'retro'`).Scan(&phase))
	assert.Equal(t, string(domain.PhaseResults), phase)
	var reactions int
	require.NoError(t, db.QueryRowContext(ctx, `SELECT count(*) FROM kudos_reactions WHERE retro_id = 'retro'`).Scan(&reactions))
	assert.Zero(t, reactions, "private reaction keys must be deleted after aggregation")
	totals, err := repository.ListKudosReactionTotals(ctx, "team", "retro", []domain.ID{"kudos-a"})
	require.NoError(t, err)
	assert.Equal(t, []app.KudosReactionTotal{
		{KudosID: "kudos-a", Kind: app.KudosReactionClap, Count: 2},
		{KudosID: "kudos-a", Kind: app.KudosReactionHeart, Count: 1},
	}, totals)
	board, err := repository.GetRetroBoard(ctx, "team", "retro")
	require.NoError(t, err)
	require.Len(t, board.ActionItems, 2, "action items remain available in results")
	assert.Equal(t, "Action Owner", board.ActionItems[0].ResponsibleName)
	assert.Equal(t, "Archived Owner", board.ActionItems[1].ResponsibleName)
	require.ErrorIs(t, repository.FinishDiscussion(ctx, "team", "retro"), app.ErrDiscussionUnavailable)

	_, err = db.ExecContext(ctx, `INSERT INTO retrospectives (id, team_id, title, phase, votes_per_column, facilitator_member_id, created_at)
		VALUES ('retro-empty', 'team', 'Empty', 'discussion', 3, 'member', '2026-01-01T00:00:00Z')`)
	require.NoError(t, err)
	require.NoError(t, repository.FinishDiscussion(ctx, "team", "retro-empty"), "a discussion with no action items can finish")
}

func TestActionItemMutationErrors(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	db, err := Open(ctx, filepath.Join(t.TempDir(), "action-item-errors.db"))
	require.NoError(t, err)
	t.Cleanup(func() { _ = db.Close() })
	require.NoError(t, Migrate(ctx, db))
	insertVotingFixture(t, db, "discussion")
	insertMemberFixture(ctx, t, db, "owner", "team", "Action Owner", "owner@example.test", 1, nil)
	repository := NewRetroRepository(db)
	for index := 0; index < 30; index++ {
		item := domain.ActionItem{ID: domain.ID(fmt.Sprintf("action-%02d", index)), TeamID: "team", RetroID: "retro", Body: "Agreement", CreatedAt: time.Now().UTC()}
		require.NoError(t, repository.CreateActionItem(ctx, &item))
	}
	tooMany := domain.ActionItem{ID: "action-31", TeamID: "team", RetroID: "retro", Body: "Agreement", CreatedAt: time.Now().UTC()}
	require.ErrorIs(t, repository.CreateActionItem(ctx, &tooMany), app.ErrActionItemLimitReached)
	require.ErrorIs(t, repository.UpdateActionItem(ctx, "team", "retro", "missing", "Updated", ""), app.ErrActionItemNotFound)
	require.NoError(t, repository.DeleteActionItem(ctx, "team", "retro", "action-00"))
	_, err = db.ExecContext(ctx, `UPDATE retrospectives SET phase = 'results' WHERE id = 'retro'`)
	require.NoError(t, err)
	require.ErrorIs(t, repository.CreateActionItem(ctx, &tooMany), app.ErrActionItemDiscussionUnavailable)
	require.ErrorIs(t, repository.DeleteActionItem(ctx, "team", "retro", "action-01"), app.ErrActionItemDiscussionUnavailable)
}

func TestTeamActionItemsOrderFilterAndCompletion(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	db, err := Open(ctx, filepath.Join(t.TempDir(), "team-action-items.db"))
	require.NoError(t, err)
	t.Cleanup(func() { _ = db.Close() })
	require.NoError(t, Migrate(ctx, db))
	insertVotingFixture(t, db, "discussion")
	_, err = db.ExecContext(ctx, `UPDATE retrospectives SET created_at='2025-01-01T00:00:00Z' WHERE id='retro';
		INSERT INTO retrospectives (id, team_id, title, phase, votes_per_column, facilitator_member_id, created_at)
		VALUES ('retro-new', 'team', 'New retro', 'results', 3, 'member', '2030-01-01T00:00:00Z'),
		       ('retro-old', 'team', 'Old retro', 'results', 3, 'member', '2020-01-01T00:00:00Z');`)
	require.NoError(t, err)
	_, err = db.ExecContext(ctx, `INSERT INTO action_items (id, team_id, retro_id, body, responsible_member_id, completed, created_at) VALUES
		('new-second', 'team', 'retro-new', 'New second', NULL, 0, '2030-01-02T00:00:00Z'),
		('new-first', 'team', 'retro-new', 'New first', 'member', 1, '2030-01-03T00:00:00Z'),
		('old-first', 'team', 'retro-old', 'Old first', NULL, 0, '2020-01-01T00:00:00Z');`)
	require.NoError(t, err)
	baseItem := domain.ActionItem{ID: "base-first", TeamID: "team", RetroID: "retro", Body: "Base first", CreatedAt: time.Date(2025, 1, 1, 0, 0, 0, 0, time.UTC)}
	require.NoError(t, NewRetroRepository(db).CreateActionItem(ctx, &baseItem))

	repository := NewRetroRepository(db)
	open, err := repository.ListTeamActionItems(ctx, "team", "open", "")
	require.NoError(t, err)
	assert.Equal(t, []domain.ID{"new-second", "base-first", "old-first"}, teamActionItemIDs(open), "open items sort by newer retro then their number")
	done, err := repository.ListTeamActionItems(ctx, "team", "done", "")
	require.NoError(t, err)
	require.Len(t, done, 1)
	assert.Equal(t, domain.ID("new-first"), done[0].ID)
	assert.True(t, done[0].Completed)
	assert.Equal(t, 2, done[0].Number, "filtering must not renumber items inside a retrospective")
	assert.Equal(t, domain.PhaseResults, done[0].RetroPhase)
	allGroups, err := repository.ListTeamActionItems(ctx, "team", "all", "")
	require.NoError(t, err)
	assert.Equal(t, []domain.ID{"new-second", "new-first", "base-first", "old-first"}, teamActionItemIDs(allGroups), "all status groups by retro and keeps open items before completed items within each retro")
	all, err := repository.ListTeamActionItems(ctx, "team", "all", "retro-new")
	require.NoError(t, err)
	assert.Equal(t, []domain.ID{"base-first", "old-first"}, teamActionItemIDs(all))

	require.NoError(t, repository.SetActionItemCompleted(ctx, "team", "new-second", true))
	updated, err := repository.GetTeamActionItem(ctx, "team", "new-second")
	require.NoError(t, err)
	assert.True(t, updated.Completed)
	require.ErrorIs(t, repository.SetActionItemCompleted(ctx, "other-team", "new-second", true), app.ErrActionItemNotFound, "the update is scoped to the team")
	_, err = repository.GetTeamActionItem(ctx, "other-team", "new-second")
	assert.ErrorIs(t, err, app.ErrActionItemNotFound)
}

func teamActionItemIDs(items []domain.ActionItem) []domain.ID {
	ids := make([]domain.ID, len(items))
	for index := range items {
		ids[index] = items[index].ID
	}
	return ids
}
