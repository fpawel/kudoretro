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

type profileTestRepository struct {
	TeamRepository
	mu       sync.Mutex
	team     Team
	members  map[domain.ID]Member
	requests map[domain.ID]EmailChangeRequest
	tokens   map[string]profileTestLoginToken
}

type profileTestLoginToken struct {
	memberID domain.ID
	expires  time.Time
	used     bool
}

type profileTestMail struct {
	kind      string
	recipient string
	link      string
	newEmail  string
}

type profileTestMailer struct {
	calls chan profileTestMail
}

type unavailableProfileEmailQueue struct{}

func (unavailableProfileEmailQueue) EmailEnabled() bool { return true }
func (unavailableProfileEmailQueue) EnqueueEmailChangeConfirmation(context.Context, domain.ID, string, string) error {
	return errLoginEmailQueueUnavailable
}
func (unavailableProfileEmailQueue) EnqueueEmailChangedNotification(context.Context, domain.ID, string, string) error {
	return errLoginEmailQueueUnavailable
}

func (*profileTestMailer) Enabled() bool { return true }
func (m *profileTestMailer) SendLoginLink(_ context.Context, recipient, link, _ string) error {
	m.calls <- profileTestMail{kind: "login", recipient: recipient, link: link}
	return nil
}
func (m *profileTestMailer) SendEmailChangeConfirmation(_ context.Context, recipient, link string) error {
	m.calls <- profileTestMail{kind: "confirmation", recipient: recipient, link: link}
	return nil
}
func (m *profileTestMailer) SendEmailChangedNotification(_ context.Context, recipient, newEmail string) error {
	m.calls <- profileTestMail{kind: "notification", recipient: recipient, newEmail: newEmail}
	return nil
}

func newProfileTestServices(t *testing.T) (*profileTestRepository, *LoginService, *ProfileService, *profileTestMailer, Member) {
	t.Helper()
	member := Member{ID: "member-id", TeamID: "team-id", DisplayName: "Анна Смирнова", Email: "anna@example.com"}
	repository := &profileTestRepository{
		team:     Team{ID: member.TeamID, Name: "Example Team"},
		members:  map[domain.ID]Member{member.ID: member},
		requests: make(map[domain.ID]EmailChangeRequest),
		tokens:   make(map[string]profileTestLoginToken),
	}
	mailer := &profileTestMailer{calls: make(chan profileTestMail, 32)}
	teams := NewTeamService(repository)
	logins := NewLoginService(repository, mailer, NewLoginRateLimiter())
	profiles := NewProfileService(teams, repository, logins, NewEmailChangeRateLimiter())
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		defer cancel()
		if err := logins.Shutdown(ctx); err != nil {
			assert.Failf(t, "shutdown profile test email worker: %v", "", err)
		}
	})
	return repository, logins, profiles, mailer, member
}

func (r *profileTestRepository) ListMembers(_ context.Context, teamID domain.ID) ([]Member, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	var result []Member
	for _, member := range r.members {
		if member.TeamID == teamID {
			result = append(result, member)
		}
	}
	return result, nil
}

func (r *profileTestRepository) MemberEmailExists(_ context.Context, teamID domain.ID, email string) (bool, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	for _, member := range r.members {
		if member.TeamID == teamID && member.ArchivedAt == nil && member.Email == email {
			return true, nil
		}
	}
	return false, nil
}

func (r *profileTestRepository) CreateMember(_ context.Context, member Member) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.members[member.ID] = member
	return nil
}

func (r *profileTestRepository) FindActiveMember(_ context.Context, teamID, memberID domain.ID) (Member, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	member, ok := r.members[memberID]
	if !ok || member.TeamID != teamID || member.ArchivedAt != nil {
		return Member{}, ErrNotFound
	}
	return member, nil
}

func (r *profileTestRepository) FindActiveMemberByEmail(_ context.Context, teamID domain.ID, email string) (Member, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	for _, member := range r.members {
		if member.TeamID == teamID && member.ArchivedAt == nil && member.Email == email {
			return member, nil
		}
	}
	return Member{}, ErrNotFound
}

func (r *profileTestRepository) ArchiveMember(_ context.Context, teamID, memberID domain.ID, archivedAt time.Time) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	member, ok := r.members[memberID]
	if !ok || member.TeamID != teamID || member.ArchivedAt != nil {
		return ErrNotFound
	}
	member.Email, member.ArchivedAt = "", &archivedAt
	r.members[memberID] = member
	delete(r.requests, memberID)
	for tokenHash, token := range r.tokens {
		if token.memberID == memberID && !token.used {
			delete(r.tokens, tokenHash)
		}
	}
	return nil
}

func (r *profileTestRepository) UpdateMemberName(_ context.Context, teamID, memberID domain.ID, name string) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	member, ok := r.members[memberID]
	if !ok || member.TeamID != teamID || member.ArchivedAt != nil {
		return ErrNotFound
	}
	member.DisplayName = name
	r.members[memberID] = member
	return nil
}

func (r *profileTestRepository) CreateLoginToken(_ context.Context, memberID domain.ID, hash string, expiresAt time.Time) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.tokens[hash] = profileTestLoginToken{memberID: memberID, expires: expiresAt}
	return nil
}

func (r *profileTestRepository) ConsumeLoginToken(_ context.Context, hash string, now time.Time) (Member, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	token, ok := r.tokens[hash]
	member := r.members[token.memberID]
	if !ok || token.used || !now.Before(token.expires) || member.ArchivedAt != nil || member.Email == "" {
		return Member{}, ErrNotFound
	}
	token.used = true
	r.tokens[hash] = token
	return member, nil
}

func (r *profileTestRepository) FindTeamByName(_ context.Context, name string) (Team, error) {
	if r.team.Name != name {
		return Team{}, ErrNotFound
	}
	return r.team, nil
}

func (r *profileTestRepository) CreateEmailChangeRequest(_ context.Context, request EmailChangeRequest) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	for memberID, current := range r.requests {
		if !current.ExpiresAt.After(request.CreatedAt) {
			delete(r.requests, memberID)
		}
	}
	member, ok := r.members[request.MemberID]
	if !ok || member.TeamID != request.TeamID || member.ArchivedAt != nil {
		return ErrNotFound
	}
	r.requests[request.MemberID] = request
	return nil
}

func (r *profileTestRepository) PendingEmailChange(_ context.Context, teamID, memberID domain.ID, now time.Time) (EmailChangeRequest, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	request, ok := r.requests[memberID]
	member := r.members[memberID]
	if !ok || request.TeamID != teamID || !request.ExpiresAt.After(now) || member.ArchivedAt != nil {
		return EmailChangeRequest{}, ErrNotFound
	}
	return request, nil
}

func (r *profileTestRepository) EmailChangeByToken(_ context.Context, hash string, now time.Time) (EmailChangeRequest, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	for _, request := range r.requests {
		if request.TokenHash == hash && request.ExpiresAt.After(now) && r.members[request.MemberID].ArchivedAt == nil {
			return request, nil
		}
	}
	return EmailChangeRequest{}, ErrNotFound
}

func (r *profileTestRepository) ConfirmEmailChange(_ context.Context, hash string, now time.Time) (EmailChangeResult, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	var request EmailChangeRequest
	for _, candidate := range r.requests {
		if candidate.TokenHash == hash && candidate.ExpiresAt.After(now) {
			request = candidate
			break
		}
	}
	if request.ID == "" {
		return EmailChangeResult{}, ErrNotFound
	}
	member, ok := r.members[request.MemberID]
	if !ok || member.ArchivedAt != nil {
		return EmailChangeResult{}, ErrNotFound
	}
	for _, other := range r.members {
		if other.ID != member.ID && other.TeamID == member.TeamID && other.ArchivedAt == nil && other.Email == request.NewEmail {
			return EmailChangeResult{}, ErrDuplicateEmail
		}
	}
	oldEmail := member.Email
	member.Email = request.NewEmail
	r.members[member.ID] = member
	delete(r.requests, member.ID)
	for tokenHash, token := range r.tokens {
		if token.memberID == member.ID && !token.used {
			delete(r.tokens, tokenHash)
		}
	}
	return EmailChangeResult{Member: member, OldEmail: oldEmail, NewEmail: request.NewEmail}, nil
}

func (r *profileTestRepository) CancelEmailChange(_ context.Context, teamID, memberID domain.ID) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	if request, ok := r.requests[memberID]; ok && request.TeamID == teamID {
		delete(r.requests, memberID)
	}
	return nil
}

func TestProfileEmailChangeRequestValidationAndReplacement(t *testing.T) {
	repository, _, profiles, mailer, member := newProfileTestServices(t)
	ctx := context.Background()
	if err := profiles.RequestEmailChange(ctx, member.TeamID, member.ID, " NEW@EXAMPLE.COM ", "https://retro.example.com"); err != nil {
		require.FailNowf(t, "request email change: %v", "", err)
	}
	firstMail := <-mailer.calls
	if firstMail.kind != "confirmation" || firstMail.recipient != "new@example.com" || !strings.HasPrefix(firstMail.link, "https://retro.example.com/profile/email/confirm/") {
		require.FailNowf(t, "confirmation email = %+v", "", firstMail)
	}
	firstToken := strings.TrimPrefix(firstMail.link, "https://retro.example.com/profile/email/confirm/")
	firstRequest, err := profiles.EmailChangeByToken(ctx, firstToken)
	if err != nil || firstRequest.NewEmail != "new@example.com" || firstRequest.TokenHash == firstToken || firstRequest.ExpiresAt.Sub(firstRequest.CreatedAt) != EmailChangeRequestLifetime {
		require.FailNowf(t, "stored email change request = %+v, err=%v", "", firstRequest, err)
	}
	other, err := NewTeamService(repository).AddMember(ctx, member.TeamID, "Иван Петров", "taken@example.com")
	if err != nil {
		require.FailNowf(t, "add another member: %v", "", err)
	}
	if err := profiles.RequestEmailChange(ctx, member.TeamID, other.ID, "anna@example.com", "https://retro.example.com"); !errors.Is(err, ErrDuplicateEmail) {
		require.FailNowf(t, "occupied email error = %v, want ErrDuplicateEmail", "", err)
	}
	_, _, invalidProfile, invalidMailer, invalidMember := newProfileTestServices(t)
	if err := invalidProfile.RequestEmailChange(ctx, invalidMember.TeamID, invalidMember.ID, "bad-address", "https://retro.example.com"); !errors.Is(err, ErrInvalidEmail) {
		require.FailNowf(t, "invalid email error = %v, want ErrInvalidEmail", "", err)
	}
	if err := invalidProfile.RequestEmailChange(ctx, invalidMember.TeamID, invalidMember.ID, "valid@example.com", "https://retro.example.com"); err != nil {
		require.FailNowf(t, "valid request immediately after invalid address: %v", "", err)
	}
	if sent := <-invalidMailer.calls; sent.recipient != "valid@example.com" {
		require.FailNowf(t, "email after invalid request was queued for %q", "", sent.recipient)
	}
	unchangedRepo, _, unchangedProfile, _, unchangedMember := newProfileTestServices(t)
	if err := unchangedProfile.RequestEmailChange(ctx, unchangedMember.TeamID, unchangedMember.ID, unchangedMember.Email, "https://retro.example.com"); !errors.Is(err, ErrEmailUnchanged) {
		require.FailNowf(t, "unchanged email error = %v, want ErrEmailUnchanged", "", err)
	}
	if _, err := unchangedRepo.FindActiveMember(ctx, unchangedMember.TeamID, unchangedMember.ID); err != nil {
		require.FailNowf(t, "unchanged email request affected the member: %v", "", err)
	}
	limiter := NewEmailChangeRateLimiter()
	base := time.Now()
	for index := 0; index < 5; index++ {
		if !limiter.Allow("member", base.Add(time.Duration(index)*61*time.Second)) {
			require.FailNowf(t, "rate limiter rejected request %d of 5", "", index+1)
		}
	}
	if limiter.Allow("member", base.Add(5*61*time.Second)) {
		require.FailNow(t, "rate limiter allowed a sixth request within one hour")
	}
	// Повторный запрос с тем же участником после паузы заменяет предыдущую ссылку.
	profiles.limiter.attempts[member.ID] = []time.Time{time.Now().Add(-61 * time.Second)}
	if err := profiles.RequestEmailChange(ctx, member.TeamID, member.ID, "second@example.com", "https://retro.example.com"); err != nil {
		require.FailNowf(t, "replace pending email change: %v", "", err)
	}
	secondMail := <-mailer.calls
	secondToken := strings.TrimPrefix(secondMail.link, "https://retro.example.com/profile/email/confirm/")
	if _, err := profiles.EmailChangeByToken(ctx, firstToken); !errors.Is(err, ErrNotFound) {
		require.FailNowf(t, "previous token error = %v, want ErrNotFound", "", err)
	}
	if _, err := profiles.EmailChangeByToken(ctx, secondToken); err != nil {
		require.FailNowf(t, "replacement token lookup: %v", "", err)
	}
	if len(repository.requests) != 1 {
		require.FailNowf(t, "pending requests = %d, want one", "", len(repository.requests))
	}
}

func TestUpdateProfileValidatesFieldsBeforeSavingAndUpdatesBoth(t *testing.T) {
	repository, _, profiles, mailer, member := newProfileTestServices(t)
	ctx := context.Background()
	if _, err := NewTeamService(repository).AddMember(ctx, member.TeamID, "Other Person", "taken@example.com"); err != nil {
		t.Fatal(err)
	}
	_, err := profiles.UpdateProfile(ctx, member.TeamID, member.ID, " ", "taken@example.com", "https://retro.example.com")
	if !errors.Is(err, ErrInvalidDisplayName) || !errors.Is(err, ErrDuplicateEmail) {
		t.Fatalf("validation error = %v, want invalid name and duplicate email", err)
	}
	saved, err := repository.FindActiveMember(ctx, member.TeamID, member.ID)
	if err != nil || saved.DisplayName != member.DisplayName || saved.Email != member.Email {
		t.Fatalf("member changed despite validation errors: %+v, err=%v", saved, err)
	}
	if len(repository.requests) != 0 {
		t.Fatalf("invalid profile update created %d requests", len(repository.requests))
	}
	select {
	case sent := <-mailer.calls:
		t.Fatalf("invalid profile update sent email to %q", sent.recipient)
	default:
	}
	result, err := profiles.UpdateProfile(ctx, member.TeamID, member.ID, "Alice Updated", " NEW@EXAMPLE.COM ", "https://retro.example.com")
	if err != nil || !result.NameChanged || !result.EmailChangeRequested {
		t.Fatalf("valid profile update result = %+v, err=%v", result, err)
	}
	saved, err = repository.FindActiveMember(ctx, member.TeamID, member.ID)
	if err != nil || saved.DisplayName != "Alice Updated" || saved.Email != member.Email {
		t.Fatalf("member after update = %+v, err=%v", saved, err)
	}
	if pending := repository.requests[member.ID]; pending.NewEmail != "new@example.com" {
		t.Fatalf("pending email request = %+v", pending)
	}
	if sent := <-mailer.calls; sent.recipient != "new@example.com" {
		t.Fatalf("confirmation recipient = %q", sent.recipient)
	}
}

func TestProfileEmailChangeSucceedsWhenNotificationQueueIsUnavailable(t *testing.T) {
	repository, _, profiles, mailer, member := newProfileTestServices(t)
	ctx := context.Background()
	if err := profiles.RequestEmailChange(ctx, member.TeamID, member.ID, "new@example.com", "https://retro.example.com"); err != nil {
		require.FailNowf(t, "request email change: %v", "", err)
	}
	confirmation := <-mailer.calls
	token := strings.TrimPrefix(confirmation.link, "https://retro.example.com/profile/email/confirm/")
	profiles.emails = unavailableProfileEmailQueue{}
	result, err := profiles.ConfirmEmailChange(ctx, token)
	if err != nil {
		require.FailNowf(t, "confirm email change with unavailable notification queue: %v", "", err)
	}
	if result.Member.Email != "new@example.com" {
		require.FailNowf(t, "confirmed member email = %q, want new@example.com", "", result.Member.Email)
	}
	updated, err := repository.FindActiveMember(ctx, member.TeamID, member.ID)
	if err != nil || updated.Email != "new@example.com" {
		require.FailNowf(t, "stored member email = %q, err=%v", "", updated.Email, err)
	}
}

func TestProfileEmailChangeConfirmationAndLoginTokenInvalidation(t *testing.T) {
	repository, logins, profiles, mailer, member := newProfileTestServices(t)
	ctx := context.Background()
	oldLink, err := logins.CreateManualLoginLink(ctx, member.TeamID, member.ID, "https://retro.example.com")
	if err != nil {
		require.FailNowf(t, "create old login link: %v", "", err)
	}
	oldToken := strings.TrimPrefix(oldLink, "https://retro.example.com/login/consume/")
	if err := profiles.RequestEmailChange(ctx, member.TeamID, member.ID, "new@example.com", "https://retro.example.com"); err != nil {
		require.FailNowf(t, "request email change: %v", "", err)
	}
	confirmationMail := <-mailer.calls
	confirmationToken := strings.TrimPrefix(confirmationMail.link, "https://retro.example.com/profile/email/confirm/")
	if _, err := profiles.ConfirmEmailChange(ctx, confirmationToken); err != nil {
		require.FailNowf(t, "confirm email change: %v", "", err)
	}
	notification := <-mailer.calls
	if notification.kind != "notification" || notification.recipient != member.Email || notification.newEmail != "new@example.com" {
		require.FailNowf(t, "old address notification = %+v", "", notification)
	}
	if _, err := logins.ConsumeLoginToken(ctx, oldToken); !errors.Is(err, ErrNotFound) {
		require.FailNowf(t, "old login link error = %v, want ErrNotFound", "", err)
	}
	if _, err := profiles.ConfirmEmailChange(ctx, confirmationToken); !errors.Is(err, ErrNotFound) {
		require.FailNowf(t, "reused confirmation token error = %v, want ErrNotFound", "", err)
	}
	if err := logins.RequestEmailLogin(ctx, "Example Team", "new@example.com", "192.0.2.1", "https://retro.example.com", "ru"); err != nil {
		require.FailNowf(t, "request login at new email: %v", "", err)
	}
	newLogin := <-mailer.calls
	if newLogin.kind != "login" || newLogin.recipient != "new@example.com" {
		require.FailNowf(t, "new address login email = %+v", "", newLogin)
	}
	newToken := strings.TrimPrefix(newLogin.link, "https://retro.example.com/login/consume/")
	if authenticated, err := logins.ConsumeLoginToken(ctx, newToken); err != nil || authenticated.Email != "new@example.com" {
		require.FailNowf(t, "login with new email = %+v, err=%v", "", authenticated, err)
	}
	if _, ok := repository.requests[member.ID]; ok {
		require.FailNow(t, "confirmed request remains stored")
	}
}

func TestProfileEmailChangeRejectsExpiredTakenAndArchivedRequests(t *testing.T) {
	for _, test := range []struct {
		name string
		act  func(*testing.T, *profileTestRepository, *ProfileService, Member, string)
		want error
	}{
		{name: "expired", want: ErrNotFound, act: func(t *testing.T, repository *profileTestRepository, profiles *ProfileService, member Member, token string) {
			repository.mu.Lock()
			request := repository.requests[member.ID]
			request.ExpiresAt = time.Now().Add(-time.Minute)
			repository.requests[member.ID] = request
			repository.mu.Unlock()
		}},
		{name: "taken after request", want: ErrDuplicateEmail, act: func(t *testing.T, repository *profileTestRepository, profiles *ProfileService, member Member, _ string) {
			repository.mu.Lock()
			repository.members["other-member"] = Member{ID: "other-member", TeamID: member.TeamID, DisplayName: "Иван Петров", Email: "new@example.com"}
			repository.mu.Unlock()
		}},
		{name: "archived", want: ErrNotFound, act: func(t *testing.T, repository *profileTestRepository, _ *ProfileService, member Member, _ string) {
			if err := repository.ArchiveMember(context.Background(), member.TeamID, member.ID, time.Now()); err != nil {
				require.FailNowf(t, "archive member: %v", "", err)
			}
		}},
	} {
		t.Run(test.name, func(t *testing.T) {
			repository, _, profiles, mailer, member := newProfileTestServices(t)
			if err := profiles.RequestEmailChange(context.Background(), member.TeamID, member.ID, "new@example.com", "https://retro.example.com"); err != nil {
				require.FailNowf(t, "request email change: %v", "", err)
			}
			mail := <-mailer.calls
			token := strings.TrimPrefix(mail.link, "https://retro.example.com/profile/email/confirm/")
			test.act(t, repository, profiles, member, token)
			if _, err := profiles.ConfirmEmailChange(context.Background(), token); !errors.Is(err, test.want) {
				require.FailNowf(t, "confirmation error = %v, want %v", "", err, test.want)
			}
		})
	}
}
