package app

import (
	"context"
	"errors"
	"fmt"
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
func (r *demoTestRetros) AddCard(_ context.Context, memberID, retroID, columnID domain.ID, body string) (domain.Card, error) {
	card := domain.Card{ID: domain.NewID(), RetroID: retroID, ColumnID: columnID, Body: body}
	r.cards = append(r.cards, card)
	return card, nil
}
func (r *demoTestRetros) AddKudos(_ context.Context, memberID, retroID, columnID, recipientID domain.ID, message string) (domain.Kudos, error) {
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

type demoTestToken struct {
	memberID domain.ID
	expires  time.Time
	used     bool
}

func newDemoTestRepository() *demoTestRepository {
	return &demoTestRepository{teams: map[string]Team{}, members: map[domain.ID]Member{}, tokens: map[string]demoTestToken{}}
}

func (r *demoTestRepository) CreateTeam(_ context.Context, team Team) error {
	if _, exists := r.teams[team.Name]; exists {
		return ErrTeamAlreadyExists
	}
	r.teams[team.Name] = team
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
func (r *demoTestRepository) CreateMember(_ context.Context, member Member) error {
	r.members[member.ID] = member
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
func (m *demoTestMailer) SendEmailChangeConfirmation(context.Context, string, string) error {
	m.sent.Add(1)
	return nil
}
func (m *demoTestMailer) SendEmailChangedNotification(context.Context, string, string) error {
	m.sent.Add(1)
	return nil
}

func TestDemoTeamCreatesMembersAndWorkingOneTimeLinks(t *testing.T) {
	repository := newDemoTestRepository()
	teams := NewTeamService(repository)
	mailer := &demoTestMailer{}
	logins := NewLoginService(repository, mailer, NewLoginRateLimiter())
	retros := &demoTestRetros{}
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), time.Second)
		defer cancel()
		if err := logins.Shutdown(ctx); err != nil {
			assert.Failf(t, "shutdown login service: %v", "", err)
		}
	})

	const memberCount = 5
	result, err := NewDemoTeamService(teams, logins, retros).Create(context.Background(), "Demo team", memberCount, "https://retro.example.test")
	if err != nil {
		require.FailNowf(t, "create demo team: %v", "", err)
	}
	if result.Password == "" || len(result.Members) != memberCount || len(retros.retrospectives) != 3 {
		require.FailNowf(t, "demo team result has password %t, %d members, and %d retrospectives", "", result.Password != "", len(result.Members), len(retros.retrospectives))
	}
	seenNames := make(map[string]bool)
	seenEmails := make(map[string]bool)
	for index, memberLogin := range result.Members {
		if seenNames[memberLogin.Name] {
			assert.Failf(t, "duplicate demo member name %q", "", memberLogin.Name)
		}
		seenNames[memberLogin.Name] = true
		email := fmt.Sprintf("member%02d@kudoretro.test", index+1)
		if seenEmails[email] || !strings.HasSuffix(email, ".test") {
			assert.Failf(t, "invalid or duplicate demo email %q", "", email)
		}
		seenEmails[email] = true
		parsed, parseErr := url.Parse(memberLogin.URL)
		if parseErr != nil || parsed.Host != "retro.example.test" || !strings.HasPrefix(parsed.Path, "/login/consume/") {
			require.FailNowf(t, "invalid demo login link %q", "", memberLogin.URL)
		}
		token := strings.TrimPrefix(parsed.Path, "/login/consume/")
		member, consumeErr := logins.ConsumeLoginToken(context.Background(), token)
		if consumeErr != nil || member.DisplayName != memberLogin.Name || member.Email != email {
			require.FailNowf(t, "demo login link for %q did not authenticate its member: member=%+v err=%v", "", memberLogin.Name, member, consumeErr)
		}
		if _, consumeErr := logins.ConsumeLoginToken(context.Background(), token); !errors.Is(consumeErr, ErrNotFound) {
			assert.Failf(t, "second use of demo login link error = %v, want ErrNotFound", "", consumeErr)
		}
	}
	if mailer.sent.Load() != 0 {
		require.FailNowf(t, "seed-demo sent %d emails", "", mailer.sent.Load())
	}

	beforeMembers := len(repository.members)
	if _, err := NewDemoTeamService(teams, logins, retros).Create(context.Background(), "Demo team", memberCount, "https://retro.example.test"); !errors.Is(err, ErrTeamAlreadyExists) {
		require.FailNowf(t, "second seed-demo error = %v, want ErrTeamAlreadyExists", "", err)
	}
	if len(repository.teams) != 1 || len(repository.members) != beforeMembers {
		require.FailNowf(t, "repeat seed-demo changed data: teams=%d members=%d", "", len(repository.teams), len(repository.members))
	}
}
