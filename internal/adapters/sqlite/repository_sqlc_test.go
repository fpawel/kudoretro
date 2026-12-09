package sqlite

import (
	"context"
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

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
