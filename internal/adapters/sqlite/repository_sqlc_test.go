package sqlite

import (
	"context"
	"database/sql"
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/fpawel/kudoretro/internal/adapters/sqlite/sqlcgen"
	"github.com/fpawel/kudoretro/internal/app"
	"github.com/fpawel/kudoretro/internal/domain"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestRepositoriesKeepDomainSQLInQueriesFiles(t *testing.T) {
	t.Parallel()
	entries, err := os.ReadDir(".")
	require.NoError(t, err, "read sqlite package")
	fileSet := token.NewFileSet()
	var violations []string
	for _, entry := range entries {
		name := entry.Name()
		if entry.IsDir() || !strings.HasSuffix(name, ".go") || strings.HasSuffix(name, "_test.go") {
			continue
		}
		if name == "sqlite.go" || name == "backup.go" {
			continue
		}
		file, err := parser.ParseFile(fileSet, filepath.Clean(name), nil, parser.AllErrors)
		require.NoError(t, err, "parse %s", name)
		ast.Inspect(file, func(node ast.Node) bool {
			call, ok := node.(*ast.CallExpr)
			if !ok {
				return true
			}
			selector, ok := call.Fun.(*ast.SelectorExpr)
			if !ok {
				return true
			}
			switch selector.Sel.Name {
			case "ExecContext", "QueryContext", "QueryRowContext":
				violations = append(violations, name+":"+token.NewFileSet().Position(call.Pos()).String())
			}
			return true
		})
	}
	assert.Empty(t, violations, "database calls with raw SQL must stay in sqlite.go, backup.go, or sqlcgen")
}

func TestSQLCGeneratedCodeDoesNotUseAnyTypes(t *testing.T) {
	t.Parallel()
	fileSet := token.NewFileSet()
	var violations []string
	err := filepath.WalkDir("sqlcgen", func(path string, entry os.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		if entry.IsDir() || !strings.HasSuffix(path, ".go") {
			return nil
		}
		file, err := parser.ParseFile(fileSet, path, nil, parser.AllErrors)
		if err != nil {
			return fmt.Errorf("parse generated sqlc file %q: %w", path, err)
		}
		ast.Inspect(file, func(node ast.Node) bool {
			checkFields := func(fields *ast.FieldList, kind string) {
				if fields == nil {
					return
				}
				for _, field := range fields.List {
					if isAnyType(field.Type) {
						violations = append(violations, fmt.Sprintf("%s: %s has any type", fileSet.Position(field.Pos()), kind))
					}
				}
			}
			switch typed := node.(type) {
			case *ast.StructType:
				checkFields(typed.Fields, "struct field")
			case *ast.FuncType:
				checkFields(typed.Params, "function parameter")
			}
			return true
		})
		return nil
	})
	require.NoError(t, err, "walk generated sqlc code")
	assert.Empty(t, violations, "generated sqlc code must use concrete types")
}

func isAnyType(expression ast.Expr) bool {
	switch typed := expression.(type) {
	case *ast.Ident:
		return typed.Name == "any"
	case *ast.InterfaceType:
		return len(typed.Methods.List) == 0
	default:
		return false
	}
}

func TestRepositoryTransactionsCompleteWithinFiveSecondContext(t *testing.T) {
	t.Parallel()
	setupCtx := context.Background()
	db, err := Open(setupCtx, filepath.Join(t.TempDir(), "transactions.db"))
	require.NoError(t, err, "open sqlite database")
	t.Cleanup(func() { _ = db.Close() })
	require.NoError(t, Migrate(setupCtx, db), "migrate sqlite database")

	now := time.Date(2026, 12, 9, 12, 0, 0, 0, time.UTC)
	_, err = db.ExecContext(setupCtx, `INSERT INTO teams (id, name, admin_password_hash, created_at) VALUES (?, ?, ?, ?)`,
		"team", "Team", "hash", formatTime(now))
	require.NoError(t, err, "insert team fixture")
	for position, member := range []struct {
		id, name, email string
		archived        bool
	}{
		{id: "facilitator", name: "Facilitator", email: "facilitator@example.com"},
		{id: "sender", name: "Sender", email: "sender@example.com"},
		{id: "recipient", name: "Recipient", email: "recipient@example.com"},
		{id: "recipient-2", name: "Recipient Two", email: "recipient-2@example.com"},
		{id: "archived", name: "Archived", archived: true},
		{id: "to-archive", name: "To Archive", email: "to-archive@example.com"},
	} {
		var archivedAt any
		var email any = member.email
		if member.archived {
			archivedAt, email = formatTime(now), nil
		}
		_, err = db.ExecContext(setupCtx, `INSERT INTO team_members (id, team_id, display_name, email, position, archived_at) VALUES (?, 'team', ?, ?, ?, ?)`,
			member.id, member.name, email, position, archivedAt)
		require.NoError(t, err, "insert member fixture %s", member.id)
	}

	teamRepository := NewTeamRepository(db)
	retroRepository := NewRetroRepository(db)
	withTimeout := func(operation string, run func(context.Context) error) {
		t.Helper()
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		require.NoError(t, run(ctx), "%s should complete before its context deadline", operation)
		assert.NoError(t, ctx.Err(), "%s should not consume the full timeout", operation)
	}

	retroID := domain.ID("retro")
	cardColumnID, kudosColumnID := domain.ID("cards"), domain.ID("kudos-column")
	withTimeout("create retrospective", func(ctx context.Context) error {
		return retroRepository.CreateRetrospective(ctx, &domain.Retrospective{
			ID: retroID, TeamID: "team", Title: "Retro", Phase: domain.PhaseCollect,
			FacilitatorMemberID: "facilitator", CreatedAt: now,
		}, []domain.RetroColumn{
			{ID: cardColumnID, RetroID: retroID, Title: "Cards", Kind: domain.ColumnRegular, Position: 0},
			{ID: kudosColumnID, RetroID: retroID, Title: "Kudos", Kind: domain.ColumnKudos, Position: 1},
		})
	})
	withTimeout("create card", func(ctx context.Context) error {
		return retroRepository.CreateCard(ctx, "sender", "quota-card", &domain.Card{
			ID: "card-delete", RetroID: retroID, ColumnID: cardColumnID, Body: "Delete me", OwnerTag: "card-owner",
		})
	})
	withTimeout("delete owned card", func(ctx context.Context) error {
		return retroRepository.DeleteOwnedCard(ctx, "sender", retroID, "card-delete", "quota-card", "card-owner")
	})
	withTimeout("create revealed card", func(ctx context.Context) error {
		return retroRepository.CreateCard(ctx, "sender", "quota-card", &domain.Card{
			ID: "card-retain", RetroID: retroID, ColumnID: cardColumnID, Body: "Keep me", OwnerTag: "card-owner-2",
		})
	})
	withTimeout("create kudos", func(ctx context.Context) error {
		return retroRepository.CreateKudos(ctx, "sender", "quota-kudos", "pair-recipient", &domain.Kudos{
			ID: "kudos", RetroID: retroID, ColumnID: kudosColumnID, RecipientMemberID: "recipient",
			Message: "Thanks", OwnerTag: "kudos-owner",
		})
	})
	withTimeout("update owned kudos", func(ctx context.Context) error {
		return retroRepository.UpdateOwnedKudos(ctx, "sender", retroID, "kudos", "kudos-owner", func(memberID domain.ID) string {
			return "pair-" + string(memberID)
		}, "recipient-2", "Thanks for the review")
	})
	withTimeout("delete owned kudos", func(ctx context.Context) error {
		return retroRepository.DeleteOwnedKudos(ctx, "sender", retroID, "kudos", "quota-kudos", "kudos-owner", func(memberID domain.ID) string {
			return "pair-" + string(memberID)
		})
	})
	withTimeout("reveal retrospective", func(ctx context.Context) error {
		return retroRepository.RevealCards(ctx, "team", retroID, func(_ []domain.ID) error { return nil })
	})
	withTimeout("start voting", func(ctx context.Context) error {
		return retroRepository.StartVoting(ctx, "team", retroID, 3)
	})
	withTimeout("cast vote", func(ctx context.Context) error {
		return retroRepository.ChangeVote(ctx, "team", retroID, "sender", "anonymous-voter-key", app.VoteEntry{Kind: app.VoteCard, ID: "card-retain"}, true)
	})
	withTimeout("mark voting done", func(ctx context.Context) error {
		return retroRepository.SetVotingDone(ctx, "team", retroID, "sender", true)
	})
	withTimeout("finish voting", func(ctx context.Context) error {
		return retroRepository.FinishVoting(ctx, "team", retroID)
	})
	withTimeout("update member", func(ctx context.Context) error {
		return teamRepository.UpdateMember(ctx, "team", "sender", "Sender Updated", "sender-updated@example.com")
	})
	withTimeout("restore member", func(ctx context.Context) error {
		return teamRepository.RestoreMember(ctx, "team", "archived", "Restored", "restored@example.com")
	})
	withTimeout("archive member", func(ctx context.Context) error {
		return teamRepository.ArchiveMember(ctx, "team", "to-archive", now)
	})
	withTimeout("save avatar", func(ctx context.Context) error {
		return teamRepository.SaveAvatar(ctx, "team", "sender", []byte("avatar"), now)
	})
	withTimeout("create login token", func(ctx context.Context) error {
		return teamRepository.CreateLoginToken(ctx, "sender", "login-token-hash", now.Add(time.Hour))
	})
	withTimeout("consume login token", func(ctx context.Context) error {
		_, err := teamRepository.ConsumeLoginToken(ctx, "login-token-hash", now.Add(time.Minute))
		return err
	})
	withTimeout("create email change request", func(ctx context.Context) error {
		return teamRepository.CreateEmailChangeRequest(ctx, &app.EmailChangeRequest{
			ID: "email-request", TeamID: "team", MemberID: "sender", NewEmail: "sender-final@example.com",
			TokenHash: "email-token", CreatedAt: now, ExpiresAt: now.Add(time.Hour),
		})
	})
	withTimeout("confirm email change", func(ctx context.Context) error {
		_, err := teamRepository.ConfirmEmailChange(ctx, "email-token", now.Add(time.Minute))
		return err
	})
}

func TestIncrementQuotaRejectsTheFirstEntryBeyondTheLimit(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	db, err := Open(ctx, filepath.Join(t.TempDir(), "quota-boundary.db"))
	require.NoError(t, err, "open quota test database")
	t.Cleanup(func() { _ = db.Close() })
	require.NoError(t, Migrate(ctx, db), "migrate quota test database")

	_, err = db.ExecContext(ctx, `INSERT INTO teams (id, name, admin_password_hash, created_at) VALUES ('team', 'Team', 'hash', '2026-01-01T00:00:00Z')`)
	require.NoError(t, err, "insert team fixture")
	_, err = db.ExecContext(ctx, `INSERT INTO team_members (id, team_id, display_name, email, position) VALUES ('member', 'team', 'Member', 'member@example.com', 0)`)
	require.NoError(t, err, "insert member fixture")

	retroID, columnID := domain.ID("retro"), domain.ID("column")
	retroRepository := NewRetroRepository(db)
	require.NoError(t, retroRepository.CreateRetrospective(ctx, &domain.Retrospective{
		ID: retroID, TeamID: "team", Title: "Retro", Phase: domain.PhaseCollect,
		FacilitatorMemberID: "member", CreatedAt: time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC),
	}, []domain.RetroColumn{{
		ID: columnID, RetroID: retroID, Title: "What went well", Kind: domain.ColumnRegular,
	}}), "create retrospective fixture")

	for index := 1; index <= app.MaxCardsPerMemberPerColumn; index++ {
		createErr := retroRepository.CreateCard(ctx, "member", "quota-owner", &domain.Card{
			ID: domain.ID(fmt.Sprintf("card-%d", index)), RetroID: retroID, ColumnID: columnID,
			Body: "Card", OwnerTag: fmt.Sprintf("owner-%d", index),
		})
		require.NoError(t, createErr, "entry %d should be allowed at the quota boundary", index)
	}
	err = retroRepository.CreateCard(ctx, "member", "quota-owner", &domain.Card{
		ID: "card-over-limit", RetroID: retroID, ColumnID: columnID, Body: "One too many", OwnerTag: "owner-over-limit",
	})
	require.ErrorIs(t, err, app.ErrEntryLimit, "the first entry beyond the limit should be rejected")

	usage, err := retroRepository.QuotaUsage(ctx, retroID, "quota-owner")
	require.NoError(t, err, "read quota usage")
	assert.Equal(t, app.MaxCardsPerMemberPerColumn, usage[columnID], "quota usage should stop exactly at the limit")
}

func TestGroupingTransactionsCoverMovesMergesAndSingletonCleanup(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	fixture := newGroupingRepositoryFixture(t)
	db, repository, retroID, columns := fixture.db, fixture.repository, fixture.retroID, fixture.columns
	defer func() { _ = db.Close() }()
	seedGroupingCards(ctx, t, repository, retroID, columns[0], "card-a", "card-b", "card-c", "card-d", "card-e")
	seedGroupingCards(ctx, t, repository, retroID, columns[1], "card-other-column")
	require.NoError(t, repository.RevealCards(ctx, "team", retroID, func(_ []domain.ID) error { return nil }), "reveal cards before grouping")

	withTimeout := func(name string, run func(context.Context) error) {
		t.Helper()
		timeoutCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		require.NoError(t, run(timeoutCtx), "%s should complete inside its transaction context", name)
	}
	groupID := domain.NewID()
	withTimeout("create group from two cards", func(ctx context.Context) error {
		return repository.GroupEntries(ctx, "team", retroID, groupID,
			app.GroupingEntry{Kind: app.GroupingCard, ID: "card-a"},
			app.GroupingEntry{Kind: app.GroupingCard, ID: "card-b"})
	})
	withTimeout("add card to group", func(ctx context.Context) error {
		return repository.GroupEntries(ctx, "team", retroID, domain.NewID(),
			app.GroupingEntry{Kind: app.GroupingCard, ID: "card-c"},
			app.GroupingEntry{Kind: app.GroupingTheme, ID: groupID})
	})
	secondGroupID := domain.NewID()
	withTimeout("create second group", func(ctx context.Context) error {
		return repository.GroupEntries(ctx, "team", retroID, secondGroupID,
			app.GroupingEntry{Kind: app.GroupingCard, ID: "card-d"},
			app.GroupingEntry{Kind: app.GroupingCard, ID: "card-e"})
	})
	var createdSecondGroup string
	require.NoError(t, db.QueryRowContext(ctx, `SELECT id FROM themes WHERE retro_id=? AND id=?`, retroID, secondGroupID).Scan(&createdSecondGroup), "verify second group exists")
	var createdFirstGroup string
	require.NoError(t, db.QueryRowContext(ctx, `SELECT id FROM themes WHERE retro_id=? AND id=?`, retroID, groupID).Scan(&createdFirstGroup), "verify first group exists")
	var sourceGroupCards int
	require.NoError(t, db.QueryRowContext(ctx, `SELECT count(*) FROM theme_cards WHERE retro_id=? AND theme_id=?`, retroID, secondGroupID).Scan(&sourceGroupCards), "verify source group membership")
	assert.Equal(t, 2, sourceGroupCards)
	_, sourceLookupErr := sqlcgen.New(db).GetGroupingTheme(ctx, sqlcgen.GetGroupingThemeParams{TeamID: "team", RetroID: string(retroID), ThemeID: string(secondGroupID)})
	_, targetLookupErr := sqlcgen.New(db).GetGroupingTheme(ctx, sqlcgen.GetGroupingThemeParams{TeamID: "team", RetroID: string(retroID), ThemeID: string(groupID)})
	require.NoError(t, sourceLookupErr, "source group should be queryable for merging")
	require.NoError(t, targetLookupErr, "target group should be queryable for merging")
	withTimeout("merge groups", func(ctx context.Context) error {
		return repository.GroupEntries(ctx, "team", retroID, domain.NewID(),
			app.GroupingEntry{Kind: app.GroupingTheme, ID: secondGroupID},
			app.GroupingEntry{Kind: app.GroupingTheme, ID: groupID})
	})
	withTimeout("save trimmed group title", func(ctx context.Context) error {
		return repository.UpdateGroupTitle(ctx, "team", retroID, groupID, "Release")
	})
	board, err := repository.GetRetroBoard(ctx, "team", retroID)
	require.NoError(t, err, "load grouped board")
	require.Len(t, board.Themes, 1, "merged groups should leave one group")
	assert.Equal(t, "Release", board.Themes[0].Title)
	assert.Len(t, board.Themes[0].Cards, 5, "merged group should contain all cards")
	assert.Equal(t, columns[0], board.Themes[0].ColumnID)
	firstPosition := board.Themes[0].Cards[0].Position
	require.NotNil(t, firstPosition, "revealed group cards should have persisted positions")
	for _, card := range board.Themes[0].Cards[1:] {
		require.NotNil(t, card.Position, "revealed group cards should have persisted positions")
		if *card.Position < *firstPosition {
			firstPosition = card.Position
		}
	}
	assert.Equal(t, *firstPosition, board.Themes[0].Position, "group position should follow its first card")
	again, err := repository.GetRetroBoard(ctx, "team", retroID)
	require.NoError(t, err, "reload grouped board")
	assert.Equal(t, board.Themes[0].ID, again.Themes[0].ID, "group ordering should stay stable across board reloads")

	err = repository.GroupEntries(ctx, "team", retroID, domain.NewID(),
		app.GroupingEntry{Kind: app.GroupingCard, ID: "card-a"},
		app.GroupingEntry{Kind: app.GroupingCard, ID: "card-other-column"})
	require.ErrorIs(t, err, app.ErrInvalidGrouping, "cards from different columns must not be combined")
	for _, cardID := range []domain.ID{"card-a", "card-b", "card-c", "card-d"} {
		withTimeout("remove card from group", func(ctx context.Context) error {
			return repository.RemoveCardFromGroup(ctx, "team", retroID, groupID, cardID)
		})
	}
	board, err = repository.GetRetroBoard(ctx, "team", retroID)
	require.NoError(t, err, "load board after singleton cleanup")
	assert.Empty(t, board.Themes, "a group with one remaining card should be removed")

	withTimeout("create an untitled group", func(ctx context.Context) error {
		return repository.GroupEntries(ctx, "team", retroID, domain.NewID(),
			app.GroupingEntry{Kind: app.GroupingCard, ID: "card-a"},
			app.GroupingEntry{Kind: app.GroupingCard, ID: "card-b"})
	})
	var title string
	require.NoError(t, db.QueryRowContext(ctx, `SELECT title FROM themes WHERE retro_id=? LIMIT 1`, retroID).Scan(&title), "read empty group title")
	assert.Empty(t, title, "group title should allow an empty string")
	_, err = db.ExecContext(ctx, `UPDATE retrospectives SET phase='collect' WHERE id=?`, retroID)
	require.NoError(t, err, "move fixture back to collection")
	err = repository.GroupEntries(ctx, "team", retroID, domain.NewID(),
		app.GroupingEntry{Kind: app.GroupingCard, ID: "card-a"},
		app.GroupingEntry{Kind: app.GroupingCard, ID: "card-c"})
	assert.ErrorIs(t, err, app.ErrGroupingUnavailable, "grouping must be rejected during collection")
}

func TestConcurrentGroupingKeepsGroupsValid(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	fixture := newGroupingRepositoryFixture(t)
	db, repository, retroID, columns := fixture.db, fixture.repository, fixture.retroID, fixture.columns
	defer func() { _ = db.Close() }()
	seedGroupingCards(ctx, t, repository, retroID, columns[0], "card-a", "card-b", "card-c")
	require.NoError(t, repository.RevealCards(ctx, "team", retroID, func(_ []domain.ID) error { return nil }), "reveal cards")

	start := make(chan struct{})
	errs := make(chan error, 2)
	for _, targetID := range []domain.ID{"card-b", "card-c"} {
		go func() {
			<-start
			operationCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			defer cancel()
			errs <- repository.GroupEntries(operationCtx, "team", retroID, domain.NewID(),
				app.GroupingEntry{Kind: app.GroupingCard, ID: "card-a"},
				app.GroupingEntry{Kind: app.GroupingCard, ID: targetID})
		}()
	}
	close(start)
	for range 2 {
		require.NoError(t, <-errs, "concurrent grouping should serialize into valid transactions")
	}
	board, err := repository.GetRetroBoard(ctx, "team", retroID)
	require.NoError(t, err, "load concurrently grouped board")
	seen := make(map[domain.ID]int)
	for _, theme := range board.Themes {
		assert.GreaterOrEqual(t, len(theme.Cards), 2, "concurrent operations must not leave a singleton group")
		for _, card := range theme.Cards {
			seen[card.ID]++
		}
	}
	for cardID, count := range seen {
		assert.LessOrEqual(t, count, 1, "card %s must not appear in more than one group", cardID)
	}
}

type groupingRepositoryFixture struct {
	db         *sql.DB
	repository RetroRepository
	retroID    domain.ID
	columns    []domain.ID
}

func newGroupingRepositoryFixture(t *testing.T) groupingRepositoryFixture {
	t.Helper()
	ctx := context.Background()
	db, err := Open(ctx, filepath.Join(t.TempDir(), "grouping.db"))
	require.NoError(t, err, "open grouping database")
	require.NoError(t, Migrate(ctx, db), "migrate grouping database")
	_, err = db.ExecContext(ctx, `INSERT INTO teams (id, name, admin_password_hash, created_at) VALUES ('team', 'Team', 'hash', '2026-01-01T00:00:00Z')`)
	require.NoError(t, err, "create team fixture")
	for index, id := range []string{"member-a", "member-b", "member-c", "member-d", "member-e", "member-other"} {
		_, err = db.ExecContext(ctx, `INSERT INTO team_members (id, team_id, display_name, email, position) VALUES (?, 'team', ?, ?, ?)`,
			id, id, id+"@example.com", index)
		require.NoError(t, err, "create member fixture %s", id)
	}
	retroID := domain.ID("retro")
	columns := []domain.RetroColumn{
		{ID: "regular-a", RetroID: retroID, Title: "Column A", Kind: domain.ColumnRegular},
		{ID: "regular-b", RetroID: retroID, Title: "Column B", Kind: domain.ColumnRegular, Position: 1},
		{ID: "kudos-column", RetroID: retroID, Title: "Kudos", Kind: domain.ColumnKudos, Position: 2},
	}
	repository := NewRetroRepository(db)
	require.NoError(t, repository.CreateRetrospective(ctx, &domain.Retrospective{
		ID: retroID, TeamID: "team", Title: "Grouping", Phase: domain.PhaseCollect,
		FacilitatorMemberID: "member-a", CreatedAt: time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC),
	}, columns), "create grouping retrospective")
	return groupingRepositoryFixture{db: db, repository: repository, retroID: retroID, columns: []domain.ID{columns[0].ID, columns[1].ID}}
}

func seedGroupingCards(ctx context.Context, t *testing.T, repository RetroRepository, retroID, columnID domain.ID, cardIDs ...domain.ID) {
	t.Helper()
	for index, id := range cardIDs {
		memberID := domain.ID(fmt.Sprintf("member-%c", 'a'+index))
		if id == "card-other-column" {
			memberID = "member-other"
		}
		err := repository.CreateCard(ctx, memberID, "owner-"+string(id), &domain.Card{
			ID: id, RetroID: retroID, ColumnID: columnID, Body: "Text " + string(id), OwnerTag: "tag-" + string(id),
		})
		require.NoError(t, err, "create card fixture %s", id)
	}
}
