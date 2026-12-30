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

func TestListMembersHidesProfileTextForArchivedMembership(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	db, err := Open(ctx, t.TempDir()+"/archived-profile.db")
	require.NoError(t, err)
	t.Cleanup(func() { assert.NoError(t, db.Close()) })
	require.NoError(t, Migrate(ctx, db))
	repo := NewTeamRepository(db)
	teams := app.NewTeamService(repo)
	team, err := teams.CreateTeam(ctx, "Profile team")
	require.NoError(t, err)
	member, err := teams.AddMember(ctx, team.ID, "Example", "example@example.test")
	require.NoError(t, err)
	_, err = db.ExecContext(ctx, `UPDATE team_members SET job_title='Engineer', about='Likes tests', confluence_user='retro.user' WHERE id=?`, string(member.ID))
	require.NoError(t, err)
	require.NoError(t, teams.ArchiveMember(ctx, team.ID, member.ID))
	members, err := teams.ListMembers(ctx, team.ID)
	require.NoError(t, err)
	require.Len(t, members, 1)
	assert.NotNil(t, members[0].ArchivedAt)
	assert.Empty(t, members[0].JobTitle)
	assert.Empty(t, members[0].About)
	assert.Empty(t, members[0].ConfluenceUser)
}

func TestConfluenceSettingsAndMemberIdentifierPersist(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	db, err := Open(ctx, t.TempDir()+"/confluence-settings.db")
	require.NoError(t, err)
	t.Cleanup(func() { assert.NoError(t, db.Close()) })
	require.NoError(t, Migrate(ctx, db))
	repo := NewTeamRepository(db)
	auth := app.NewPasswordAuthService(repo, authTestHasher{}, &authTestMailer{}, app.NewLoginRateLimiter(), time.Now)
	team, admin, _, err := auth.CreateFirstAdmin(ctx, "Confluence", "Admin", "admin@example.test", "https://example.test")
	require.NoError(t, err)
	defaultTeam, err := app.NewTeamService(repo).FindTeamByID(ctx, team.ID)
	require.NoError(t, err)
	assert.Equal(t, app.ConfluenceModeOff, defaultTeam.ConfluenceMode)
	member, err := app.NewTeamService(repo).AddMember(ctx, team.ID, "Member", "member@example.test")
	require.NoError(t, err)
	service := app.NewTeamService(repo)
	require.NoError(t, service.UpdateTeamConfluenceMode(ctx, team.ID, admin.ID, app.ConfluenceModeCloud))
	require.NoError(t, service.UpdateMemberConfluenceUser(ctx, team.ID, admin.ID, member.ID, "557058:abcd-1234"))
	gotTeam, err := service.FindTeamByID(ctx, team.ID)
	require.NoError(t, err)
	assert.Equal(t, app.ConfluenceModeCloud, gotTeam.ConfluenceMode)
	members, err := service.ListMembers(ctx, team.ID)
	require.NoError(t, err)
	assert.Equal(t, "557058:abcd-1234", members[1].ConfluenceUser)
}
