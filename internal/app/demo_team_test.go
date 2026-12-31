package app

import (
	"bytes"
	"context"
	"fmt"
	"image"
	"strings"
	"testing"
	"time"

	"github.com/fpawel/kudoretro/internal/domain"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

type demoTestRepository struct {
	teams   map[string]Team
	members map[domain.ID]Member
	avatars map[string]Avatar
}

type demoTestRetros struct {
	retrospectives []domain.Retrospective
	cards          []domain.Card
	kudos          []domain.Kudos
}

func (r *demoTestRetros) Create(_ context.Context, teamID domain.ID, title string, facilitatorID domain.ID) (domain.Retrospective, error) {
	retro := domain.Retrospective{ID: domain.NewID(), TeamID: teamID, Title: title, Phase: domain.PhaseCollect, FacilitatorMemberID: facilitatorID}
	r.retrospectives = append(r.retrospectives, retro)
	return retro, nil
}
func (*demoTestRetros) Board(_ context.Context, teamID, retroID domain.ID) (domain.RetroBoard, error) {
	columns := []domain.RetroColumn{{ID: domain.NewID(), Kind: domain.ColumnRegular}, {ID: domain.NewID(), Kind: domain.ColumnRegular}, {ID: domain.NewID(), Kind: domain.ColumnKudos}}
	return domain.RetroBoard{Retro: domain.Retrospective{ID: retroID, TeamID: teamID}, Columns: columns, Cards: []domain.Card{{ID: domain.NewID(), RetroID: retroID, ColumnID: columns[0].ID}}}, nil
}
func (r *demoTestRetros) AddCard(_ context.Context, _ PersonalKey, _, retroID, columnID domain.ID, body string) (domain.Card, error) {
	card := domain.Card{ID: domain.NewID(), RetroID: retroID, ColumnID: columnID, Body: body}
	r.cards = append(r.cards, card)
	return card, nil
}
func (r *demoTestRetros) AddKudos(_ context.Context, _ PersonalKey, _, retroID, columnID, recipientID domain.ID, message string) (domain.Kudos, error) {
	kudos := domain.Kudos{ID: domain.NewID(), RetroID: retroID, ColumnID: columnID, RecipientMemberID: recipientID, Message: message}
	r.kudos = append(r.kudos, kudos)
	return kudos, nil
}
func (r *demoTestRetros) RevealWithSeed(_ context.Context, _, retroID domain.ID, _ int64, _ map[domain.ID]string) error {
	for index := range r.retrospectives {
		if r.retrospectives[index].ID == retroID {
			r.retrospectives[index].Phase = domain.PhaseGrouping
		}
	}
	return nil
}
func (*demoTestRetros) Group(context.Context, domain.ID, domain.ID, GroupingEntry, GroupingEntry) error {
	return nil
}
func (*demoTestRetros) UpdateGroupTitle(context.Context, domain.ID, domain.ID, domain.ID, string) error {
	return nil
}
func (r *demoTestRetros) StartVoting(_ context.Context, _, retroID domain.ID, _ int) error {
	for index := range r.retrospectives {
		if r.retrospectives[index].ID == retroID {
			r.retrospectives[index].Phase = domain.PhaseVoting
		}
	}
	return nil
}
func (*demoTestRetros) Vote(context.Context, PersonalKey, domain.ID, domain.ID, domain.ID, VoteEntry, bool) error {
	return nil
}
func (*demoTestRetros) ChangeKudosReaction(context.Context, PersonalKey, domain.ID, domain.ID, domain.ID, domain.ID, KudosReactionKind, bool) (domain.RetroPhase, error) {
	return domain.PhaseDiscussion, nil
}
func (*demoTestRetros) AddActionItem(_ context.Context, teamID, retroID domain.ID, body string, responsibleID domain.ID) (domain.ActionItem, error) {
	return domain.ActionItem{ID: domain.NewID(), TeamID: teamID, RetroID: retroID, Body: body, ResponsibleMemberID: responsibleID}, nil
}
func (*demoTestRetros) SetActionItemCompleted(context.Context, domain.ID, domain.ID, bool) error {
	return nil
}
func (*demoTestRetros) SeedDemoVote(context.Context, domain.ID, domain.ID, domain.ID, VoteEntry, bool) error {
	return nil
}
func (*demoTestRetros) SetVotingDone(context.Context, domain.ID, domain.ID, domain.ID, bool) error {
	return nil
}
func (r *demoTestRetros) FinishVoting(_ context.Context, _, retroID domain.ID) error {
	for index := range r.retrospectives {
		if r.retrospectives[index].ID == retroID {
			r.retrospectives[index].Phase = domain.PhaseDiscussion
		}
	}
	return nil
}
func (r *demoTestRetros) FinishDiscussion(_ context.Context, _, retroID domain.ID) error {
	for index := range r.retrospectives {
		if r.retrospectives[index].ID == retroID {
			r.retrospectives[index].Phase = domain.PhaseResults
		}
	}
	return nil
}

func newDemoTestRepository() *demoTestRepository {
	return &demoTestRepository{teams: map[string]Team{}, members: map[domain.ID]Member{}, avatars: map[string]Avatar{}}
}

func demoAvatarKey(teamID, memberID domain.ID) string { return string(teamID) + ":" + string(memberID) }
func (r *demoTestRepository) SaveAvatar(_ context.Context, teamID, memberID domain.ID, imageData []byte, updated time.Time) error {
	r.avatars[demoAvatarKey(teamID, memberID)] = Avatar{Image: append([]byte(nil), imageData...), UpdatedAt: updated}
	return nil
}
func (r *demoTestRepository) FindAvatar(_ context.Context, teamID, memberID domain.ID) (Avatar, error) {
	avatar, ok := r.avatars[demoAvatarKey(teamID, memberID)]
	if !ok {
		return Avatar{}, ErrNotFound
	}
	return avatar, nil
}
func (r *demoTestRepository) DeleteAvatar(_ context.Context, teamID, memberID domain.ID) error {
	delete(r.avatars, demoAvatarKey(teamID, memberID))
	return nil
}

func (r *demoTestRepository) CreateTeam(_ context.Context, team *Team) error {
	if _, exists := r.teams[team.Name]; exists {
		return ErrTeamAlreadyExists
	}
	r.teams[team.Name] = *team
	return nil
}
func (r *demoTestRepository) FindTeamByName(_ context.Context, name string) (Team, error) {
	team, exists := r.teams[name]
	if !exists {
		return Team{}, ErrNotFound
	}
	return team, nil
}
func (r *demoTestRepository) FindTeamByID(_ context.Context, id domain.ID) (Team, error) {
	for _, team := range r.teams {
		if team.ID == id {
			return team, nil
		}
	}
	return Team{}, ErrNotFound
}
func (*demoTestRepository) UpdateAdminPassword(context.Context, domain.ID, string) error { return nil }
func (r *demoTestRepository) ListMembers(_ context.Context, teamID domain.ID) ([]Member, error) {
	var result []Member
	for memberID := range r.members {
		member := r.members[memberID]
		if member.TeamID == teamID {
			result = append(result, member)
		}
	}
	return result, nil
}
func (r *demoTestRepository) MemberEmailExists(_ context.Context, teamID domain.ID, email string) (bool, error) {
	for memberID := range r.members {
		member := r.members[memberID]
		if member.TeamID == teamID && member.Email == email && member.ArchivedAt == nil {
			return true, nil
		}
	}
	return false, nil
}

func (r *demoTestRepository) CreateMember(_ context.Context, member *Member) error {
	r.members[member.ID] = *member
	return nil
}
func (r *demoTestRepository) SetMemberAdmin(_ context.Context, _, memberID domain.ID, isAdmin bool) error {
	member, exists := r.members[memberID]
	if !exists {
		return ErrNotFound
	}
	member.IsAdmin = isAdmin
	r.members[memberID] = member
	return nil
}
func (*demoTestRepository) UpdateMember(context.Context, domain.ID, domain.ID, string, string) error {
	return nil
}
func (*demoTestRepository) UpdateMemberName(context.Context, domain.ID, domain.ID, string) error {
	return nil
}
func (*demoTestRepository) UpdateMemberJobTitle(context.Context, domain.ID, domain.ID, string) error {
	return nil
}
func (*demoTestRepository) UpdateMemberProfile(context.Context, domain.ID, domain.ID, string, string, string) error {
	return nil
}
func (*demoTestRepository) UpdateMemberConfluenceUser(context.Context, domain.ID, domain.ID, string) error {
	return nil
}
func (*demoTestRepository) UpdateMemberAbout(context.Context, domain.ID, domain.ID, string) error {
	return nil
}
func (*demoTestRepository) RestoreMember(context.Context, domain.ID, domain.ID, string, string) error {
	return nil
}
func (*demoTestRepository) ArchiveMember(context.Context, domain.ID, domain.ID, time.Time) error {
	return nil
}
func (r *demoTestRepository) FindActiveMember(_ context.Context, teamID, memberID domain.ID) (Member, error) {
	member, exists := r.members[memberID]
	if !exists || member.TeamID != teamID || member.ArchivedAt != nil {
		return Member{}, ErrNotFound
	}
	return member, nil
}
func (r *demoTestRepository) FindActiveMemberByEmail(_ context.Context, teamID domain.ID, email string) (Member, error) {
	for memberID := range r.members {
		member := r.members[memberID]
		if member.TeamID == teamID && member.Email == email && member.ArchivedAt == nil {
			return member, nil
		}
	}
	return Member{}, ErrNotFound
}
func TestDemoTeamCreatesMembersAndRejectsDuplicateName(t *testing.T) {
	t.Parallel()
	repository := newDemoTestRepository()
	teams := newTestTeamService(repository)
	retros := &demoTestRetros{}

	const memberCount = 5
	avatars := NewAvatarService(teams, repository)
	result, err := NewDemoTeamService(teams, avatars, retros).Create(context.Background(), "Demo team", memberCount)
	require.NoError(t, err)
	require.Len(t, result.Members, memberCount)
	require.Len(t, retros.retrospectives, 5)
	assert.Equal(t, []domain.RetroPhase{domain.PhaseResults, domain.PhaseResults, domain.PhaseResults, domain.PhaseResults, domain.PhaseCollect}, []domain.RetroPhase{
		retros.retrospectives[0].Phase, retros.retrospectives[1].Phase, retros.retrospectives[2].Phase, retros.retrospectives[3].Phase, retros.retrospectives[4].Phase,
	}, "demo keeps one active retrospective and puts the previous ones in results")
	seenNames := make(map[string]bool)
	seenEmails := make(map[string]bool)
	for index, memberLogin := range result.Members {
		assert.NotContains(t, seenNames, memberLogin.Name, "demo member names should be unique")
		seenNames[memberLogin.Name] = true
		email := fmt.Sprintf("member%02d@kudoretro.test", index+1)
		assert.NotContains(t, seenEmails, email, "demo emails should be unique")
		assert.True(t, strings.HasSuffix(email, ".test"), "demo email must use the .test domain")
		seenEmails[email] = true
		assert.Equal(t, email, memberLogin.Email)
	}
	assert.Len(t, repository.avatars, memberCount-memberCount/5)
	admins := 0
	for _, member := range repository.members {
		if member.IsAdmin {
			admins++
			assert.Equal(t, result.Members[0].Name, member.DisplayName)
		}
	}
	assert.Equal(t, 1, admins)
	uniqueAvatars := make(map[string]bool)
	for _, avatar := range repository.avatars {
		config, format, decodeErr := image.DecodeConfig(bytes.NewReader(avatar.Image))
		require.NoError(t, decodeErr, "decode demo avatar header")
		assert.Equal(t, "jpeg", format)
		assert.Equal(t, 256, config.Width)
		assert.Equal(t, 256, config.Height)
		require.False(t, uniqueAvatars[string(avatar.Image)], "demo participants have duplicate avatar images")
		uniqueAvatars[string(avatar.Image)] = true
	}

	beforeMembers := len(repository.members)
	_, err = NewDemoTeamService(teams, avatars, retros).Create(context.Background(), "Demo team", memberCount)
	require.ErrorIs(t, err, ErrTeamAlreadyExists)
	assert.Len(t, repository.teams, 1)
	assert.Len(t, repository.members, beforeMembers)
}
