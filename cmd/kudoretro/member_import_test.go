package main

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/fpawel/kudoretro/internal/adapters/sqlite"
	"github.com/fpawel/kudoretro/internal/app"
	"github.com/fpawel/kudoretro/internal/domain"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

type memberImportTestMailer struct {
	calls []string
}

func (*memberImportTestMailer) Enabled() bool { return true }

func (m *memberImportTestMailer) EnqueueCredentialCode(_ context.Context, _ domain.ID, email, _, _ string, purpose app.CredentialPurpose, _ string) error {
	m.calls = append(m.calls, string(purpose)+":"+email)
	return nil
}

func (*memberImportTestMailer) EnqueueEmailChange(context.Context, domain.ID, string, string, string) error {
	return nil
}

func (*memberImportTestMailer) EnqueueEmailChangedNotice(context.Context, domain.ID, string, string, string) error {
	return nil
}

func newMemberImportTestServices(t *testing.T) (app.TeamService, *app.PasswordAuthService, app.Team, app.Member, *memberImportTestMailer) {
	t.Helper()
	ctx := t.Context()
	db, err := sqlite.Open(ctx, t.TempDir()+"/member-import.db")
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, db.Close()) })
	require.NoError(t, sqlite.Migrate(ctx, db))
	repository := sqlite.NewTeamRepository(db)
	teams := app.NewTeamService(repository)
	team, err := teams.CreateTeam(ctx, "Import Team")
	require.NoError(t, err)
	admin, err := teams.AddMember(ctx, team.ID, "Team Admin", "admin@example.test")
	require.NoError(t, err)
	require.NoError(t, teams.SetMemberAdmin(ctx, team.ID, admin.ID, true))
	mailer := &memberImportTestMailer{}
	passwordAuth := app.NewPasswordAuthService(repository, app.NewPBKDF2PasswordHasher(), mailer, app.NewLoginRateLimiter(), time.Now)
	return teams, passwordAuth, team, admin, mailer
}

func TestMemberImportIsIdempotentAndUpdatesExistingJobTitle(t *testing.T) {
	t.Parallel()
	teams, passwordAuth, team, admin, mailer := newMemberImportTestServices(t)
	input := "name\temail\tjob_title\nNew Person\tnew.person@example.test\tDesigner\nTeam Admin\tadmin@example.test\tTeam lead\n"

	var firstOutput strings.Builder
	require.NoError(t, importMemberRoster(t.Context(), teams, passwordAuth, team.ID, admin.ID, "http://example.test", strings.NewReader(input), &firstOutput))
	assert.Contains(t, firstOutput.String(), "New Person\t"+app.MaskEmail("new.person@example.test")+"\tДобавлен\tОтправлено")
	assert.Contains(t, firstOutput.String(), "Team Admin\t"+app.MaskEmail("admin@example.test")+"\tУже был, должность обновлена\tНе отправлялось")
	assert.NotContains(t, firstOutput.String(), "new.person@example.test")
	assert.Len(t, mailer.calls, 1, "only the new member should receive an activation email")

	var secondOutput strings.Builder
	require.NoError(t, importMemberRoster(t.Context(), teams, passwordAuth, team.ID, admin.ID, "http://example.test", strings.NewReader(input), &secondOutput))
	assert.Contains(t, secondOutput.String(), "New Person\t"+app.MaskEmail("new.person@example.test")+"\tУже был\tНе отправлялось")
	assert.Contains(t, secondOutput.String(), "Team Admin\t"+app.MaskEmail("admin@example.test")+"\tУже был\tНе отправлялось")
	assert.Len(t, mailer.calls, 1, "repeating an import must not send another activation email")

	members, err := teams.ListMembers(t.Context(), team.ID)
	require.NoError(t, err)
	assert.Len(t, members, 2)
	assert.Equal(t, "Team lead", members[0].JobTitle)
	assert.Equal(t, "Designer", members[1].JobTitle)
}

func TestMemberImportContinuesAfterRowError(t *testing.T) {
	t.Parallel()
	teams, passwordAuth, team, admin, mailer := newMemberImportTestServices(t)
	input := "name\temail\tjob_title\n" + strings.Repeat("Я", app.MaxMemberNameRunes+1) + "\tbad.name@example.test\tWriter\nValid Person\tvalid.person@example.test\tEngineer\n"

	var output strings.Builder
	err := importMemberRoster(t.Context(), teams, passwordAuth, team.ID, admin.ID, "http://example.test", strings.NewReader(input), &output)
	require.ErrorIs(t, err, errMemberImportRows)
	assert.Contains(t, output.String(), "Ошибка: некорректное имя")
	assert.Contains(t, output.String(), "Valid Person\t"+app.MaskEmail("valid.person@example.test")+"\tДобавлен\tОтправлено")
	assert.NotContains(t, output.String(), "bad.name@example.test")
	assert.NotContains(t, output.String(), "valid.person@example.test")
	assert.Len(t, mailer.calls, 1)
	members, listErr := teams.ListMembers(t.Context(), team.ID)
	require.NoError(t, listErr)
	assert.Len(t, members, 2, "the valid row after an error should still be added")
}

func TestMemberImportOptionalConfluenceColumnOnlySetsNewMembers(t *testing.T) {
	t.Parallel()
	teams, passwordAuth, team, admin, mailer := newMemberImportTestServices(t)
	require.NoError(t, teams.UpdateMemberConfluenceUser(t.Context(), team.ID, admin.ID, admin.ID, "admin.server"))
	input := "name\temail\tjob_title\tconfluence_user\n" +
		"New Person\tnew.person@example.test\tDesigner\tnew.server\n" +
		"Team Admin\tadmin@example.test\tLead\tshould_not_replace\n"
	var output strings.Builder
	require.NoError(t, importMemberRoster(t.Context(), teams, passwordAuth, team.ID, admin.ID, "http://example.test", strings.NewReader(input), &output))
	assert.Contains(t, output.String(), "New Person\t"+app.MaskEmail("new.person@example.test")+"\tДобавлен\tОтправлено")
	assert.Contains(t, output.String(), "Team Admin\t"+app.MaskEmail("admin@example.test")+"\tУже был, должность обновлена\tНе отправлялось")
	members, err := teams.ListMembers(t.Context(), team.ID)
	require.NoError(t, err)
	assert.Equal(t, "admin.server", members[0].ConfluenceUser, "existing memberships are not changed by import")
	assert.Equal(t, "new.server", members[1].ConfluenceUser)
	assert.Len(t, mailer.calls, 1)

	var repeatOutput strings.Builder
	require.NoError(t, importMemberRoster(t.Context(), teams, passwordAuth, team.ID, admin.ID, "http://example.test", strings.NewReader(input), &repeatOutput))
	assert.Len(t, mailer.calls, 1)
	members, err = teams.ListMembers(t.Context(), team.ID)
	require.NoError(t, err)
	assert.Len(t, members, 2)
}
