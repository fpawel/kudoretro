package app

import (
	"context"
	"errors"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/fpawel/kudoretro/internal/domain"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestCredentialDeliveryErrorRedactsRecipient(t *testing.T) {
	t.Parallel()
	recipient := "person@example.test"
	sentinel := errors.New("SMTP rejected person@example.test")
	err := redactedRecipientError{err: sentinel, recipient: recipient}
	assert.NotContains(t, err.Error(), recipient)
	require.ErrorIs(t, err, sentinel)
}

type memberNameTestRepository struct {
	TeamRepository
	members []Member
}

func (r *memberNameTestRepository) ListMembers(_ context.Context, teamID domain.ID) ([]Member, error) {
	var result []Member
	for _, member := range r.members {
		if member.TeamID == teamID {
			result = append(result, member)
		}
	}
	return result, nil
}

func (r *memberNameTestRepository) MemberEmailExists(_ context.Context, teamID domain.ID, email string) (bool, error) {
	for _, member := range r.members {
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

func (r *memberNameTestRepository) UpdateMember(_ context.Context, teamID, memberID domain.ID, name, email string) error {
	for index := range r.members {
		if r.members[index].TeamID == teamID && r.members[index].ID == memberID && r.members[index].ArchivedAt == nil {
			r.members[index].DisplayName, r.members[index].Email = name, email
			return nil
		}
	}
	return ErrNotFound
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

func (r *memberNameTestRepository) RestoreMember(_ context.Context, teamID, memberID domain.ID, name, email string) error {
	for index := range r.members {
		if r.members[index].TeamID == teamID && r.members[index].ID == memberID && r.members[index].ArchivedAt != nil {
			r.members[index].DisplayName, r.members[index].Email, r.members[index].ArchivedAt = name, email, nil
			return nil
		}
	}
	return ErrNotFound
}

func TestMemberDisplayNamesAreUniqueAcrossActiveRoster(t *testing.T) {
	t.Parallel()
	repository := &memberNameTestRepository{}
	service := newTestTeamService(repository)
	first, err := service.AddMember(context.Background(), "team", " Иван Петров ", "ivan@example.com")
	require.NoError(t, err, "add first member")
	_, operationErr := service.AddMember(context.Background(), "team", "ИВАН Петров", "other@example.com")
	require.ErrorIs(t, operationErr, ErrDisplayNameTaken)
	second, err := service.AddMember(context.Background(), "team", "Анна Смирнова", "anna@example.com")
	require.NoError(t, err, "add second member")
	require.ErrorIs(t, service.UpdateMemberName(context.Background(), "team", second.ID, " иВАн пЕтРоВ "), ErrDisplayNameTaken)
	archivedAt := time.Now().UTC()
	repository.members = append(repository.members, Member{ID: "archived", TeamID: "team", DisplayName: "Иван Петров", Email: "", ArchivedAt: &archivedAt})
	require.ErrorIs(t, service.RestoreMember(context.Background(), "team", "archived", "иван петров", "archived@example.com"), ErrDisplayNameTaken)
	require.ErrorIs(t, service.UpdateMemberName(context.Background(), "team", first.ID, " "), ErrInvalidDisplayName)
	require.ErrorIs(t, service.UpdateMemberName(context.Background(), "team", first.ID, strings.Repeat("a", 101)), ErrInvalidDisplayName)
}

func TestNewTeamServiceRequiresPasswordHasher(t *testing.T) {
	t.Parallel()
	assert.PanicsWithValue(t, "app: password hasher is required", func() {
		NewTeamService(nil, nil)
	})
}

func TestResetAdminPasswordUsesInjectedHasher(t *testing.T) {
	t.Parallel()
	repository := &loginTestRepository{team: Team{ID: "team", Name: "Team", AdminPasswordHash: "old-hash"}}
	service := newTestTeamService(repository)
	password, err := service.ResetAdminPassword(context.Background(), "Team")
	require.NoError(t, err, "reset administrator password")
	assert.NotEqual(t, "old-hash", repository.team.AdminPasswordHash)
	_, err = service.AuthenticateAdmin(context.Background(), "Team", password)
	require.NoError(t, err, "authenticate with new administrator password")
	_, err = service.AuthenticateAdmin(context.Background(), "Team", "wrong-password")
	require.ErrorIs(t, err, ErrNotFound, "reject an incorrect administrator password")
}

type loginTestRepository struct {
	team           Team
	member         Member
	lookupStarted  chan struct{}
	continueLookup chan struct{}
	lookupOnce     sync.Once
}

func (*loginTestRepository) CreateTeam(context.Context, *Team) error { return nil }
func (r *loginTestRepository) FindTeamByName(context.Context, string) (Team, error) {
	if r.lookupStarted != nil {
		r.lookupOnce.Do(func() {
			r.lookupStarted <- struct{}{}
			<-r.continueLookup
		})
	}
	return r.team, nil
}
func (r *loginTestRepository) FindTeamByID(context.Context, domain.ID) (Team, error) {
	return r.team, nil
}
func (r *loginTestRepository) UpdateAdminPassword(_ context.Context, _ domain.ID, passwordHash string) error {
	r.team.AdminPasswordHash = passwordHash
	return nil
}
func (*loginTestRepository) ListMembers(context.Context, domain.ID) ([]Member, error) {
	return nil, nil
}
func (*loginTestRepository) MemberEmailExists(context.Context, domain.ID, string) (bool, error) {
	return false, nil
}
func (*loginTestRepository) CreateMember(context.Context, *Member) error { return nil }
func (*loginTestRepository) UpdateMember(context.Context, domain.ID, domain.ID, string, string) error {
	return nil
}
func (*loginTestRepository) UpdateMemberName(context.Context, domain.ID, domain.ID, string) error {
	return nil
}
func (*loginTestRepository) RestoreMember(context.Context, domain.ID, domain.ID, string, string) error {
	return nil
}
func (*loginTestRepository) ArchiveMember(context.Context, domain.ID, domain.ID, time.Time) error {
	return nil
}
func (r *loginTestRepository) FindActiveMember(context.Context, domain.ID, domain.ID) (Member, error) {
	return r.member, nil
}
func (r *loginTestRepository) FindActiveMemberByEmail(context.Context, domain.ID, string) (Member, error) {
	return r.member, nil
}
func (*loginTestRepository) CreateLoginToken(context.Context, domain.ID, string, time.Time) error {
	return nil
}
func (r *loginTestRepository) ConsumeLoginToken(context.Context, string, time.Time) (Member, error) {
	return r.member, nil
}

type loginTestMailer struct {
	calls chan struct{}
}

func (*loginTestMailer) Enabled() bool { return true }
func (m *loginTestMailer) SendLoginLink(context.Context, string, string, string) error {
	m.calls <- struct{}{}
	return nil
}
func (*loginTestMailer) SendCredentialCode(context.Context, string, string, string, CredentialPurpose) error {
	return nil
}
func (m *loginTestMailer) SendEmailChangeConfirmation(context.Context, string, string) error {
	m.calls <- struct{}{}
	return nil
}
func (m *loginTestMailer) SendEmailChangedNotification(context.Context, string, string) error {
	m.calls <- struct{}{}
	return nil
}

func TestRequestEmailLoginDoesNotCallSenderSynchronously(t *testing.T) {
	t.Parallel()
	repository := &loginTestRepository{
		team:          Team{ID: "team-id", Name: "Example"},
		member:        Member{ID: "member-id", TeamID: "team-id", Email: "alice@example.com"},
		lookupStarted: make(chan struct{}, 1), continueLookup: make(chan struct{}),
	}
	mailer := &loginTestMailer{calls: make(chan struct{}, 1)}
	service := NewLoginService(repository, mailer, NewLoginRateLimiter())
	startLoginServiceForTest(t, service)
	released := false
	releaseLookup := func() {
		if !released {
			close(repository.continueLookup)
			released = true
		}
	}
	t.Cleanup(releaseLookup)

	started := time.Now()
	require.NoError(t, service.RequestEmailLogin(context.Background(), "Example", "alice@example.com", "192.0.2.1", "https://retro.example.com", "en"), "RequestEmailLogin")
	assert.LessOrEqual(t, time.Since(started), 100*time.Millisecond, "RequestEmailLogin should enqueue asynchronously")
	select {
	case <-repository.lookupStarted:
	case <-time.After(time.Second):
		require.FailNow(t, "email worker did not start processing the request")
	}
	select {
	case <-mailer.calls:
		require.FailNow(t, "sender was called before the queued lookup completed")
	default:
	}
	releaseLookup()
	select {
	case <-mailer.calls:
	case <-time.After(time.Second):
		require.FailNow(t, "queued request did not reach the sender")
	}
}

func TestFullLoginQueueDoesNotBlock(t *testing.T) {
	t.Parallel()
	repository := &loginTestRepository{team: Team{ID: "team-id"}, member: Member{ID: "member-id"}, lookupStarted: make(chan struct{}, 1), continueLookup: make(chan struct{})}
	service := NewLoginService(repository, &loginTestMailer{calls: make(chan struct{}, 128)}, NewLoginRateLimiter())
	stopLoginService := startLoginServiceForTest(t, service)
	require.NoError(t, service.enqueue(context.Background(), &loginRequest{}), "fill queue with first request")
	select {
	case <-repository.lookupStarted:
	case <-time.After(time.Second):
		require.FailNow(t, "email worker did not block on initial request")
	}
	service.queueMu.Lock()
	for i := 0; i < cap(service.queue); i++ {
		service.queue <- loginRequest{}
	}
	service.queueMu.Unlock()
	started := time.Now()
	require.NoError(t, service.RequestEmailLogin(context.Background(), "Example", "alice@example.com", "192.0.2.1", "https://example.test", "en"), "request email login with full queue")
	assert.LessOrEqual(t, time.Since(started), 100*time.Millisecond, "request with full queue should not block")
	close(repository.continueLookup)
	stopLoginService()
}

func TestLoginServiceStopDrainsQueuedEmails(t *testing.T) {
	t.Parallel()
	repository := &loginTestRepository{
		team:   Team{ID: "team-id", Name: "Example"},
		member: Member{ID: "member-id", TeamID: "team-id", Email: "alice@example.com"},
	}
	mailer := &loginTestMailer{calls: make(chan struct{}, 2)}
	service := NewLoginService(repository, mailer, NewLoginRateLimiter())
	for i := 0; i < 2; i++ {
		require.NoError(t, service.enqueue(context.Background(), &loginRequest{
			teamName: "Example", email: "alice@example.com", baseURL: "https://example.test",
		}), "enqueue email %d", i)
	}
	stop := startLoginServiceForTest(t, service)
	stop()
	assert.Len(t, mailer.calls, 2, "Stop should wait until queued messages are delivered")
}
