package app

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/fpawel/kudoretro/internal/domain"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

type memberNameTestRepository struct {
	TeamRepository
	members []Member
}

func (r *memberNameTestRepository) ListMembers(_ context.Context, teamID domain.ID) ([]Member, error) {
	var result []Member
	for i := range r.members {
		member := &r.members[i]
		if member.TeamID == teamID {
			result = append(result, *member)
		}
	}
	return result, nil
}

func (r *memberNameTestRepository) MemberEmailExists(_ context.Context, teamID domain.ID, email string) (bool, error) {
	for i := range r.members {
		member := &r.members[i]
		if member.TeamID == teamID && member.ArchivedAt == nil && member.Email == email {
			return true, nil
		}
	}
	return false, nil
}

func (r *memberNameTestRepository) CreateMember(_ context.Context, member *Member) error {
	r.members = append(r.members, *member)
	return nil
}

func (r *memberNameTestRepository) UpdateMemberName(_ context.Context, teamID, memberID domain.ID, name string) error {
	for index := range r.members {
		if r.members[index].TeamID == teamID && r.members[index].ID == memberID && r.members[index].ArchivedAt == nil {
			r.members[index].DisplayName = name
			return nil
		}
	}
	return ErrNotFound
}

func (r *memberNameTestRepository) FindActiveMember(_ context.Context, teamID, memberID domain.ID) (Member, error) {
	for i := range r.members {
		member := &r.members[i]
		if member.TeamID == teamID && member.ID == memberID && member.ArchivedAt == nil {
			return *member, nil
		}
	}
	return Member{}, ErrNotFound
}

func (r *memberNameTestRepository) UpdateMemberJobTitle(_ context.Context, teamID, memberID domain.ID, title string) error {
	for i := range r.members {
		if r.members[i].TeamID == teamID && r.members[i].ID == memberID && r.members[i].ArchivedAt == nil {
			r.members[i].JobTitle = title
			return nil
		}
	}
	return ErrNotFound
}

func (r *memberNameTestRepository) UpdateMemberProfile(_ context.Context, teamID, memberID domain.ID, name, title, confluenceUser string) error {
	for i := range r.members {
		if r.members[i].TeamID == teamID && r.members[i].ID == memberID && r.members[i].ArchivedAt == nil {
			r.members[i].DisplayName = name
			r.members[i].JobTitle = title
			r.members[i].ConfluenceUser = confluenceUser
			return nil
		}
	}
	return ErrNotFound
}

func (r *memberNameTestRepository) UpdateMemberConfluenceUser(_ context.Context, teamID, memberID domain.ID, confluenceUser string) error {
	for i := range r.members {
		if r.members[i].TeamID == teamID && r.members[i].ID == memberID && r.members[i].ArchivedAt == nil {
			r.members[i].ConfluenceUser = confluenceUser
			return nil
		}
	}
	return ErrNotFound
}

func (r *memberNameTestRepository) UpdateMemberAbout(_ context.Context, teamID, memberID domain.ID, about string) error {
	for i := range r.members {
		if r.members[i].TeamID == teamID && r.members[i].ID == memberID && r.members[i].ArchivedAt == nil {
			r.members[i].About = about
			return nil
		}
	}
	return ErrNotFound
}

func TestMemberDisplayNameRuneLimit(t *testing.T) {
	t.Parallel()
	repository := &memberNameTestRepository{}
	service := NewTeamService(repository)
	name := strings.Repeat("Я", MaxMemberNameRunes)
	member, err := service.AddMember(t.Context(), "team", name, "first@example.com")
	require.NoError(t, err)
	assert.Equal(t, name, member.DisplayName)

	_, err = service.AddMember(t.Context(), "team", name+"Я", "second@example.com")
	require.ErrorIs(t, err, ErrInvalidDisplayName)
	renamed := strings.Repeat("Ю", MaxMemberNameRunes)
	require.NoError(t, service.UpdateMemberName(t.Context(), "team", member.ID, renamed))
	require.ErrorIs(t, service.UpdateMemberName(t.Context(), "team", member.ID, renamed+"Ю"), ErrInvalidDisplayName)
	assert.Equal(t, renamed, repository.members[0].DisplayName)
}

func TestMemberDisplayNamesAreUniqueAcrossActiveRoster(t *testing.T) {
	t.Parallel()
	repository := &memberNameTestRepository{}
	service := NewTeamService(repository)
	first, err := service.AddMember(context.Background(), "team", " Иван Петров ", "ivan@example.com")
	require.NoError(t, err)
	_, err = service.AddMember(context.Background(), "team", "ИВАН Петров", "other@example.com")
	require.ErrorIs(t, err, ErrDisplayNameTaken)
	second, err := service.AddMember(context.Background(), "team", "Анна Смирнова", "anna@example.com")
	require.NoError(t, err)
	require.ErrorIs(t, service.UpdateMemberName(context.Background(), "team", second.ID, " иВАн пЕтРоВ "), ErrDisplayNameTaken)
	require.ErrorIs(t, service.UpdateMemberName(context.Background(), "team", first.ID, " "), ErrInvalidDisplayName)

	archivedAt := time.Now().UTC()
	repository.members = append(repository.members, Member{ID: "archived", TeamID: "team", DisplayName: "Иван Петров", ArchivedAt: &archivedAt})
	assert.NotNil(t, repository.members[2].ArchivedAt)
}

func TestMemberProfileFieldsPermissionsAndNormalization(t *testing.T) {
	t.Parallel()
	repository := &memberNameTestRepository{members: []Member{
		{ID: "admin", TeamID: "one", IsAdmin: true},
		{ID: "person", TeamID: "one"},
		{ID: "person", TeamID: "two", JobTitle: "Other team"},
	}}
	service := NewTeamService(repository)
	ctx := context.Background()
	require.NoError(t, service.UpdateMemberJobTitle(ctx, "one", "admin", "admin", "Team lead"))
	assert.Equal(t, "Team lead", repository.members[0].JobTitle)
	require.NoError(t, service.UpdateMemberJobTitle(ctx, "one", "admin", "person", "  Senior\nEngineer\t "))
	assert.Equal(t, "Senior Engineer", repository.members[1].JobTitle)
	require.NoError(t, service.UpdateMemberProfile(ctx, "one", "admin", "person", " Person Updated ", "  Lead\nEngineer ", "person.lead"))
	assert.Equal(t, "Person Updated", repository.members[1].DisplayName)
	assert.Equal(t, "Lead Engineer", repository.members[1].JobTitle)
	assert.Equal(t, "person.lead", repository.members[1].ConfluenceUser)
	require.NoError(t, service.UpdateMemberConfluenceUser(ctx, "one", "admin", "person", "person-new"))
	assert.Equal(t, "person-new", repository.members[1].ConfluenceUser)
	require.ErrorIs(t, service.UpdateMemberConfluenceUser(ctx, "one", "person", "person", "person-new"), ErrMemberProfileForbidden)
	require.ErrorIs(t, service.UpdateMemberConfluenceUser(ctx, "one", "admin", "person", "bad+login"), ErrInvalidConfluenceUser)
	require.ErrorIs(t, service.UpdateMemberJobTitle(ctx, "one", "person", "person", "Writer"), ErrMemberProfileForbidden)
	require.ErrorIs(t, service.UpdateMemberJobTitle(ctx, "one", "admin", "person", strings.Repeat("x", MaxMemberJobTitleRunes+1)), ErrInvalidMemberJobTitle)
	require.NoError(t, service.UpdateMemberAbout(ctx, "one", "person", "person", "  Likes\ncoffee  "))
	assert.Equal(t, "Likes coffee", repository.members[1].About)
	require.ErrorIs(t, service.UpdateMemberAbout(ctx, "one", "admin", "person", "write this"), ErrMemberProfileForbidden)
	require.NoError(t, service.UpdateMemberAbout(ctx, "one", "admin", "person", "  "))
	require.ErrorIs(t, service.UpdateMemberAbout(ctx, "one", "person", "person", strings.Repeat("x", MaxMemberAboutRunes+1)), ErrInvalidMemberAbout)
	assert.Equal(t, "Other team", repository.members[2].JobTitle)
	assert.Empty(t, repository.members[2].About)
}

func TestValidateMemberJobTitle(t *testing.T) {
	t.Parallel()
	got, err := ValidateMemberJobTitle("  Senior\nEngineer\t ")
	require.NoError(t, err)
	assert.Equal(t, "Senior Engineer", got)
	_, err = ValidateMemberJobTitle(strings.Repeat("Я", MaxMemberJobTitleRunes+1))
	require.ErrorIs(t, err, ErrInvalidMemberJobTitle)
}

func TestValidateConfluenceUser(t *testing.T) {
	t.Parallel()
	for _, value := range []string{"", "User.12_@team:dc-user"} {
		got, err := ValidateConfluenceUser(value)
		require.NoError(t, err)
		assert.Equal(t, value, got)
	}
	for _, value := range []string{"invalid+user", "Пользователь", strings.Repeat("a", MaxConfluenceUserRunes+1)} {
		_, err := ValidateConfluenceUser(value)
		require.ErrorIs(t, err, ErrInvalidConfluenceUser)
	}
}
