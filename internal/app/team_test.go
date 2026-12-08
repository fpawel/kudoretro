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

func (r *memberNameTestRepository) CreateMember(_ context.Context, member Member) error {
	r.members = append(r.members, member)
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
	repository := &memberNameTestRepository{}
	service := NewTeamService(repository)
	first, err := service.AddMember(context.Background(), "team", " Иван Петров ", "ivan@example.com")
	if err != nil {
		require.FailNowf(t, "add first member: %v", "", err)
	}
	if _, err := service.AddMember(context.Background(), "team", "ИВАН Петров", "other@example.com"); !errors.Is(err, ErrDisplayNameTaken) {
		require.FailNowf(t, "add duplicate name error = %v, want ErrDisplayNameTaken", "", err)
	}
	second, err := service.AddMember(context.Background(), "team", "Анна Смирнова", "anna@example.com")
	if err != nil {
		require.FailNowf(t, "add second member: %v", "", err)
	}
	if err := service.UpdateMemberName(context.Background(), "team", second.ID, " иВАн пЕтРоВ "); !errors.Is(err, ErrDisplayNameTaken) {
		require.FailNowf(t, "update duplicate name error = %v, want ErrDisplayNameTaken", "", err)
	}
	archivedAt := time.Now().UTC()
	repository.members = append(repository.members, Member{ID: "archived", TeamID: "team", DisplayName: "Иван Петров", Email: "", ArchivedAt: &archivedAt})
	if err := service.RestoreMember(context.Background(), "team", "archived", "иван петров", "archived@example.com"); !errors.Is(err, ErrDisplayNameTaken) {
		require.FailNowf(t, "restore duplicate name error = %v, want ErrDisplayNameTaken", "", err)
	}
	if err := service.UpdateMemberName(context.Background(), "team", first.ID, " "); !errors.Is(err, ErrInvalidDisplayName) {
		require.FailNowf(t, "empty name update error = %v, want ErrInvalidDisplayName", "", err)
	}
	if err := service.UpdateMemberName(context.Background(), "team", first.ID, strings.Repeat("a", 101)); !errors.Is(err, ErrInvalidDisplayName) {
		require.FailNowf(t, "long name update error = %v, want ErrInvalidDisplayName", "", err)
	}
}

type loginTestRepository struct {
	team           Team
	member         Member
	lookupStarted  chan struct{}
	continueLookup chan struct{}
	lookupOnce     sync.Once
}

func (*loginTestRepository) CreateTeam(context.Context, Team) error { return nil }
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
func (*loginTestRepository) UpdateAdminPassword(context.Context, domain.ID, string) error { return nil }
func (*loginTestRepository) ListMembers(context.Context, domain.ID) ([]Member, error) {
	return nil, nil
}
func (*loginTestRepository) MemberEmailExists(context.Context, domain.ID, string) (bool, error) {
	return false, nil
}
func (*loginTestRepository) CreateMember(context.Context, Member) error { return nil }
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
func (m *loginTestMailer) SendEmailChangeConfirmation(context.Context, string, string) error {
	m.calls <- struct{}{}
	return nil
}
func (m *loginTestMailer) SendEmailChangedNotification(context.Context, string, string) error {
	m.calls <- struct{}{}
	return nil
}

func TestRequestEmailLoginDoesNotCallSenderSynchronously(t *testing.T) {
	repository := &loginTestRepository{
		team:          Team{ID: "team-id", Name: "Example"},
		member:        Member{ID: "member-id", TeamID: "team-id", Email: "alice@example.com"},
		lookupStarted: make(chan struct{}, 1), continueLookup: make(chan struct{}),
	}
	mailer := &loginTestMailer{calls: make(chan struct{}, 1)}
	service := NewLoginService(repository, mailer, NewLoginRateLimiter())
	released := false
	releaseLookup := func() {
		if !released {
			close(repository.continueLookup)
			released = true
		}
	}
	t.Cleanup(func() {
		releaseLookup()
		ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		defer cancel()
		if err := service.Shutdown(ctx); err != nil {
			assert.Failf(t, "shutdown login service: %v", "", err)
		}
	})

	started := time.Now()
	if err := service.RequestEmailLogin(context.Background(), "Example", "alice@example.com", "192.0.2.1", "https://retro.example.com", "en"); err != nil {
		require.FailNowf(t, "RequestEmailLogin: %v", "", err)
	}
	if elapsed := time.Since(started); elapsed > 100*time.Millisecond {
		require.FailNowf(t, "RequestEmailLogin took %s, expected asynchronous enqueue", "", elapsed)
	}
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
	repository := &loginTestRepository{team: Team{ID: "team-id"}, member: Member{ID: "member-id"}, lookupStarted: make(chan struct{}, 1), continueLookup: make(chan struct{})}
	service := NewLoginService(repository, &loginTestMailer{calls: make(chan struct{}, 128)}, NewLoginRateLimiter())
	if err := service.enqueue(context.Background(), loginRequest{}); err != nil {
		require.FailNowf(t, "fill queue with first request: %v", "", err)
	}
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
	if err := service.RequestEmailLogin(context.Background(), "Example", "alice@example.com", "192.0.2.1", "https://example.test", "en"); err != nil {
		require.FailNowf(t, "request email login with full queue: %v", "", err)
	}
	if elapsed := time.Since(started); elapsed > 100*time.Millisecond {
		require.FailNowf(t, "request with full queue blocked for %s", "", elapsed)
	}
	close(repository.continueLookup)
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	if err := service.Shutdown(ctx); err != nil {
		assert.Failf(t, "shutdown login service: %v", "", err)
	}
}
