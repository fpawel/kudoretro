package sqlite

import (
	"context"
	"errors"
	"sync"
	"testing"
	"time"

	"github.com/fpawel/kudoretro/internal/app"
	"github.com/fpawel/kudoretro/internal/domain"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestConcurrentAdministratorDemotionsKeepOneActiveAdmin(t *testing.T) {
	t.Parallel()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	db, err := Open(ctx, t.TempDir()+"/team-admins.db")
	require.NoError(t, err)
	t.Cleanup(func() { assert.NoError(t, db.Close()) })
	require.NoError(t, Migrate(ctx, db))
	repo := NewTeamRepository(db)
	mailer := &authTestMailer{}
	auth := app.NewPasswordAuthService(repo, authTestHasher{}, mailer, app.NewLoginRateLimiter(), time.Now)
	team, first, _, err := auth.CreateFirstAdmin(ctx, "Admin team", "First admin", "first-admin@example.test", "https://example.test")
	require.NoError(t, err)
	teams := app.NewTeamService(repo)
	second, err := teams.AddMember(ctx, team.ID, "Second admin", "second-admin@example.test")
	require.NoError(t, err)
	require.NoError(t, teams.SetMemberAdmin(ctx, team.ID, second.ID, true))

	results := make(chan error, 2)
	var wait sync.WaitGroup
	for _, memberID := range []domain.ID{first.ID, second.ID} {
		wait.Add(1)
		go func(memberID domain.ID) {
			defer wait.Done()
			results <- teams.SetMemberAdmin(ctx, team.ID, memberID, false)
		}(memberID)
	}
	wait.Wait()
	close(results)
	succeeded, rejected := 0, 0
	for result := range results {
		switch {
		case result == nil:
			succeeded++
		case errors.Is(result, app.ErrLastActiveAdministrator):
			rejected++
		default:
			require.NoError(t, result)
		}
	}
	assert.Equal(t, 1, succeeded)
	assert.Equal(t, 1, rejected)
	members, err := teams.ListMembers(ctx, team.ID)
	require.NoError(t, err)
	activeAdmins := 0
	for _, member := range members {
		if member.ArchivedAt == nil && member.IsAdmin {
			activeAdmins++
		}
	}
	assert.Equal(t, 1, activeAdmins)
}
