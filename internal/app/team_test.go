package app

import (
	"bytes"
	"context"
	"io"
	"log/slog"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/fpawel/kudoretro/internal/domain"
)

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

func TestRequestEmailLoginDoesNotCallSenderSynchronously(t *testing.T) {
	repository := &loginTestRepository{
		team:          Team{ID: "team-id", Name: "Example"},
		member:        Member{ID: "member-id", TeamID: "team-id", Email: "alice@example.com"},
		lookupStarted: make(chan struct{}, 1), continueLookup: make(chan struct{}),
	}
	mailer := &loginTestMailer{calls: make(chan struct{}, 1)}
	service := NewLoginService(repository, mailer, NewLoginRateLimiter(), slog.New(slog.NewTextHandler(io.Discard, nil)))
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
			t.Errorf("shutdown login service: %v", err)
		}
	})

	started := time.Now()
	if err := service.RequestEmailLogin(context.Background(), "Example", "alice@example.com", "192.0.2.1", "https://retro.example.com", "en"); err != nil {
		t.Fatalf("RequestEmailLogin: %v", err)
	}
	if elapsed := time.Since(started); elapsed > 100*time.Millisecond {
		t.Fatalf("RequestEmailLogin took %s, expected asynchronous enqueue", elapsed)
	}
	select {
	case <-repository.lookupStarted:
	case <-time.After(time.Second):
		t.Fatal("email worker did not start processing the request")
	}
	select {
	case <-mailer.calls:
		t.Fatal("sender was called before the queued lookup completed")
	default:
	}
	releaseLookup()
	select {
	case <-mailer.calls:
	case <-time.After(time.Second):
		t.Fatal("queued request did not reach the sender")
	}
}

func TestFullLoginQueueLogsWithoutIdentity(t *testing.T) {
	var logs bytes.Buffer
	repository := &loginTestRepository{team: Team{ID: "team-id"}, member: Member{ID: "member-id"}, lookupStarted: make(chan struct{}, 1), continueLookup: make(chan struct{})}
	service := NewLoginService(repository, &loginTestMailer{calls: make(chan struct{}, 128)}, NewLoginRateLimiter(), slog.New(slog.NewTextHandler(&logs, nil)))
	if err := service.enqueue(loginRequest{}); err != nil {
		t.Fatalf("fill queue with first request: %v", err)
	}
	select {
	case <-repository.lookupStarted:
	case <-time.After(time.Second):
		t.Fatal("email worker did not block on initial request")
	}
	service.queueMu.Lock()
	for i := 0; i < cap(service.queue); i++ {
		service.queue <- loginRequest{}
	}
	service.queueMu.Unlock()
	if err := service.enqueue(loginRequest{email: "secret@example.com"}); err != nil {
		t.Fatalf("enqueue: %v", err)
	}
	if !strings.Contains(logs.String(), "Login email queue is full") {
		t.Errorf("queue warning is missing: %s", logs.String())
	}
	if strings.Contains(logs.String(), "secret@example.com") || strings.Contains(logs.String(), "private-member") {
		t.Errorf("queue warning leaked identity: %s", logs.String())
	}
	close(repository.continueLookup)
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	if err := service.Shutdown(ctx); err != nil {
		t.Errorf("shutdown login service: %v", err)
	}
}
