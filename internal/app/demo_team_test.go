package app

import (
	"bytes"
	"context"
	"fmt"
	"image"
	"net/url"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/fpawel/kudoretro/internal/domain"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

type demoTestRepository struct {
	teams   map[string]Team
	members map[domain.ID]Member
	tokens  map[string]demoTestToken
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
	return domain.RetroBoard{Retro: domain.Retrospective{ID: retroID, TeamID: teamID}, Columns: []domain.RetroColumn{
		{ID: domain.NewID(), RetroID: retroID, Kind: domain.ColumnRegular},
		{ID: domain.NewID(), RetroID: retroID, Kind: domain.ColumnRegular},
		{ID: domain.NewID(), RetroID: retroID, Kind: domain.ColumnKudos},
	}}, nil
}
func (r *demoTestRetros) AddCard(_ context.Context, _, retroID, columnID domain.ID, body string) (domain.Card, error) {
	card := domain.Card{ID: domain.NewID(), RetroID: retroID, ColumnID: columnID, Body: body}
	r.cards = append(r.cards, card)
	return card, nil
}
func (r *demoTestRetros) AddKudos(_ context.Context, _, retroID, columnID, recipientID domain.ID, message string) (domain.Kudos, error) {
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
func (*demoTestRetros) Vote(context.Context, domain.ID, domain.ID, domain.ID, VoteEntry, bool) error {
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

type demoTestToken struct {
	memberID domain.ID
	expires  time.Time
	used     bool
}

func newDemoTestRepository() *demoTestRepository {
	return &demoTestRepository{teams: map[string]Team{}, members: map[domain.ID]Member{}, tokens: map[string]demoTestToken{}, avatars: map[string]Avatar{}}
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
	for _, member := range r.members {
		if member.TeamID == teamID {
			result = append(result, member)
		}
	}
	return result, nil
}
func (r *demoTestRepository) MemberEmailExists(_ context.Context, teamID domain.ID, email string) (bool, error) {
	for _, member := range r.members {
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
func (*demoTestRepository) UpdateMember(context.Context, domain.ID, domain.ID, string, string) error {
	return nil
}
func (*demoTestRepository) UpdateMemberName(context.Context, domain.ID, domain.ID, string) error {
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
	for _, member := range r.members {
		if member.TeamID == teamID && member.Email == email && member.ArchivedAt == nil {
			return member, nil
		}
	}
	return Member{}, ErrNotFound
}
func (r *demoTestRepository) CreateLoginToken(_ context.Context, memberID domain.ID, tokenHash string, expiresAt time.Time) error {
	r.tokens[tokenHash] = demoTestToken{memberID: memberID, expires: expiresAt}
	return nil
}
func (r *demoTestRepository) ConsumeLoginToken(_ context.Context, tokenHash string, now time.Time) (Member, error) {
	token, exists := r.tokens[tokenHash]
	if !exists || token.used || !now.Before(token.expires) {
		return Member{}, ErrNotFound
	}
	token.used = true
	r.tokens[tokenHash] = token
	return r.members[token.memberID], nil
}

type demoTestMailer struct {
	sent atomic.Int32
}

func (*demoTestMailer) Enabled() bool { return true }
func (m *demoTestMailer) SendLoginLink(context.Context, string, string, string) error {
	m.sent.Add(1)
	return nil
}
func (m *demoTestMailer) SendCredentialCode(context.Context, string, string, string, CredentialPurpose) error {
	m.sent.Add(1)
	return nil
}
func (m *demoTestMailer) SendEmailChangeConfirmation(context.Context, string, string) error {
	m.sent.Add(1)
	return nil
}
func (m *demoTestMailer) SendEmailChangedNotification(context.Context, string, string) error {
	m.sent.Add(1)
	return nil
}

func TestDemoTeamCreatesMembersAndWorkingOneTimeLinks(t *testing.T) {
	t.Parallel()
	repository := newDemoTestRepository()
	teams := newTestTeamService(repository)
	mailer := &demoTestMailer{}
	logins := NewLoginService(repository, mailer, NewLoginRateLimiter())
	retros := &demoTestRetros{}

	const memberCount = 5
	avatars := NewAvatarService(teams, repository)
	result, err := NewDemoTeamService(teams, logins, avatars, retros).Create(context.Background(), "Demo team", memberCount, "https://retro.example.test")
	require.NoError(t, err, "create demo team")
	require.NotEmpty(t, result.Password, "demo team result has password, expected members, and three retrospectives")
	require.Len(t, result.Members, memberCount, "demo team result has password, expected members, and three retrospectives")
	require.Len(t, retros.retrospectives, 5, "demo team result has password, expected members, and five retrospectives")
	seenNames := make(map[string]bool)
	seenEmails := make(map[string]bool)
	for index, memberLogin := range result.Members {
		assert.NotContains(t, seenNames, memberLogin.Name, "demo member names should be unique")
		seenNames[memberLogin.Name] = true
		email := fmt.Sprintf("member%02d@kudoretro.test", index+1)
		assert.False(t, seenEmails[email], "demo emails should be unique")
		assert.True(t, strings.HasSuffix(email, ".test"), "demo email must use the .test domain")
		seenEmails[email] = true
		parsed, parseErr := url.Parse(memberLogin.URL)
		require.NoError(t, parseErr, "parse demo login link")
		require.Equal(t, "retro.example.test", parsed.Host)
		require.True(t, strings.HasPrefix(parsed.Path, "/login/consume/"), "demo link should point to token consumption")
		token := strings.TrimPrefix(parsed.Path, "/login/consume/")
		member, consumeErr := logins.ConsumeLoginToken(context.Background(), token)
		require.NoError(t, consumeErr, "consume demo login link for %s", memberLogin.Name)
		assert.Equal(t, memberLogin.Name, member.DisplayName)
		assert.Equal(t, email, member.Email)
		_, consumeErr = logins.ConsumeLoginToken(context.Background(), token)
		require.ErrorIs(t, consumeErr, ErrNotFound)
	}
	assert.Zero(t, mailer.sent.Load(), "seed-demo must not send email")
	assert.Len(t, repository.avatars, memberCount-memberCount/5)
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
	_, err = NewDemoTeamService(teams, logins, avatars, retros).Create(context.Background(), "Demo team", memberCount, "https://retro.example.test")
	require.ErrorIs(t, err, ErrTeamAlreadyExists)
	assert.Len(t, repository.teams, 1)
	assert.Len(t, repository.members, beforeMembers)
}
