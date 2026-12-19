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
