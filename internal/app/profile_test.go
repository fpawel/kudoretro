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
	requests map[domain.ID]*EmailChangeRequest
	tokens   map[string]profileTestLoginToken
}

func (r *profileTestRepository) FindTeamByID(_ context.Context, id domain.ID) (Team, error) {
	if r.team.ID != id {
		return Team{}, ErrNotFound
	}
	return r.team, nil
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
	code      string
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
func (m *profileTestMailer) SendCredentialCode(_ context.Context, recipient, link, code string, purpose CredentialPurpose) error {
	m.calls <- profileTestMail{kind: string(purpose), recipient: recipient, link: link, code: code}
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

func newProfileTestServices(t *testing.T) (*profileTestRepository, *LoginService, ProfileService, *profileTestMailer, Member) {
	t.Helper()
	member := Member{ID: "member-id", TeamID: "team-id", DisplayName: "Анна Смирнова", Email: "anna@example.com"}
	repository := &profileTestRepository{
		team:     Team{ID: member.TeamID, Name: "Example Team"},
		members:  map[domain.ID]Member{member.ID: member},
		requests: make(map[domain.ID]*EmailChangeRequest),
		tokens:   make(map[string]profileTestLoginToken),
	}
	mailer := &profileTestMailer{calls: make(chan profileTestMail, 32)}
	teams := newTestTeamService(repository)
	logins := NewLoginService(repository, mailer, NewLoginRateLimiter())
	startLoginServiceForTest(t, logins)
	profiles := NewProfileService(teams, repository, logins, NewEmailChangeRateLimiter())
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

func (r *profileTestRepository) CreateMember(_ context.Context, member *Member) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.members[member.ID] = *member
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

func (r *profileTestRepository) CreateEmailChangeRequest(_ context.Context, request *EmailChangeRequest) error {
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
	return *request, nil
}

func (r *profileTestRepository) EmailChangeByToken(_ context.Context, hash string, now time.Time) (EmailChangeRequest, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	for _, request := range r.requests {
		if request.TokenHash == hash && request.ExpiresAt.After(now) && r.members[request.MemberID].ArchivedAt == nil {
			return *request, nil
		}
	}
	return EmailChangeRequest{}, ErrNotFound
}

func (r *profileTestRepository) ConfirmEmailChange(_ context.Context, hash string, now time.Time) (EmailChangeResult, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	var request *EmailChangeRequest
	for _, candidate := range r.requests {
		if candidate.TokenHash == hash && candidate.ExpiresAt.After(now) {
			request = candidate
			break
		}
	}
	if request == nil {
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
	t.Parallel()
	repository, _, profiles, mailer, member := newProfileTestServices(t)
	ctx := context.Background()
	require.NoError(t, profiles.RequestEmailChange(ctx, member.TeamID, member.ID, " NEW@EXAMPLE.COM ", "https://retro.example.com"), "request email change")
	firstMail := <-mailer.calls
	assert.Equal(t, "confirmation", firstMail.kind)
	assert.Equal(t, "new@example.com", firstMail.recipient)
	assert.True(t, strings.HasPrefix(firstMail.link, "https://retro.example.com/profile/email/confirm/"))
	firstToken := strings.TrimPrefix(firstMail.link, "https://retro.example.com/profile/email/confirm/")
	firstRequest, err := profiles.EmailChangeByToken(ctx, firstToken)
	require.NoError(t, err)
	assert.Equal(t, "new@example.com", firstRequest.NewEmail)
	assert.NotEqual(t, firstToken, firstRequest.TokenHash)
	assert.Equal(t, EmailChangeRequestLifetime, firstRequest.ExpiresAt.Sub(firstRequest.CreatedAt))
	other, err := newTestTeamService(repository).AddMember(ctx, member.TeamID, "Иван Петров", "taken@example.com")
	require.NoError(t, err, "add another member")
	requestErr := profiles.RequestEmailChange(ctx, member.TeamID, other.ID, "anna@example.com", "https://retro.example.com")
	require.ErrorIs(t, requestErr, ErrDuplicateEmail)
	_, _, invalidProfile, invalidMailer, invalidMember := newProfileTestServices(t)
	require.ErrorIs(t, invalidProfile.RequestEmailChange(ctx, invalidMember.TeamID, invalidMember.ID, "bad-address", "https://retro.example.com"), ErrInvalidEmail)
	require.NoError(t, invalidProfile.RequestEmailChange(ctx, invalidMember.TeamID, invalidMember.ID, "valid@example.com", "https://retro.example.com"), "valid request immediately after invalid address")
	sent := <-invalidMailer.calls
	assert.Equal(t, "valid@example.com", sent.recipient)
	unchangedRepo, _, unchangedProfile, _, unchangedMember := newProfileTestServices(t)
	require.ErrorIs(t, unchangedProfile.RequestEmailChange(ctx, unchangedMember.TeamID, unchangedMember.ID, unchangedMember.Email, "https://retro.example.com"), ErrEmailUnchanged)
	_, err = unchangedRepo.FindActiveMember(ctx, unchangedMember.TeamID, unchangedMember.ID)
	require.NoError(t, err, "unchanged email request leaves member intact")
	limiter := NewEmailChangeRateLimiter()
	base := time.Now()
	for index := 0; index < 5; index++ {
		assert.True(t, limiter.Allow("member", base.Add(time.Duration(index)*61*time.Second)), "rate limiter should allow request %d of 5", index+1)
	}
	require.False(t, limiter.Allow("member", base.Add(5*61*time.Second)), "rate limiter allowed a sixth request within one hour")
	// Повторный запрос с тем же участником после паузы заменяет предыдущую ссылку.
	profiles.limiter.attempts[member.ID] = []time.Time{time.Now().Add(-61 * time.Second)}
	require.NoError(t, profiles.RequestEmailChange(ctx, member.TeamID, member.ID, "second@example.com", "https://retro.example.com"), "replace pending email change")
	secondMail := <-mailer.calls
	secondToken := strings.TrimPrefix(secondMail.link, "https://retro.example.com/profile/email/confirm/")
	_, err = profiles.EmailChangeByToken(ctx, firstToken)
	require.ErrorIs(t, err, ErrNotFound)
	_, err = profiles.EmailChangeByToken(ctx, secondToken)
	require.NoError(t, err, "replacement token lookup")
	require.Len(t, repository.requests, 1)
}

func TestUpdateProfileValidatesFieldsBeforeSavingAndUpdatesBoth(t *testing.T) {
	t.Parallel()
	repository, _, profiles, mailer, member := newProfileTestServices(t)
	ctx := context.Background()
	if _, err := newTestTeamService(repository).AddMember(ctx, member.TeamID, "Other Person", "taken@example.com"); err != nil {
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
	t.Parallel()
	repository, _, profiles, mailer, member := newProfileTestServices(t)
	ctx := context.Background()
	require.NoError(t, profiles.RequestEmailChange(ctx, member.TeamID, member.ID, "new@example.com", "https://retro.example.com"), "request email change")
	confirmation := <-mailer.calls
	token := strings.TrimPrefix(confirmation.link, "https://retro.example.com/profile/email/confirm/")
	profiles.emails = unavailableProfileEmailQueue{}
	result, err := profiles.ConfirmEmailChange(ctx, token)
	require.NoError(t, err, "confirm email change with unavailable notification queue")
	assert.Equal(t, "new@example.com", result.Member.Email)
	updated, err := repository.FindActiveMember(ctx, member.TeamID, member.ID)
	require.NoError(t, err)
	assert.Equal(t, "new@example.com", updated.Email)
}

func TestProfileEmailChangeConfirmationAndLoginTokenInvalidation(t *testing.T) {
	t.Parallel()
	repository, logins, profiles, mailer, member := newProfileTestServices(t)
	ctx := context.Background()
	oldLink, err := logins.CreateManualLoginLink(ctx, member.TeamID, member.ID, "https://retro.example.com")
	require.NoError(t, err, "create old login link")
	oldToken := strings.TrimPrefix(oldLink, "https://retro.example.com/login/consume/")
	require.NoError(t, profiles.RequestEmailChange(ctx, member.TeamID, member.ID, "new@example.com", "https://retro.example.com"), "request email change")
	confirmationMail := <-mailer.calls
	confirmationToken := strings.TrimPrefix(confirmationMail.link, "https://retro.example.com/profile/email/confirm/")
	_, err = profiles.ConfirmEmailChange(ctx, confirmationToken)
	require.NoError(t, err, "confirm email change")
	notification := <-mailer.calls
	assert.Equal(t, "notification", notification.kind)
	assert.Equal(t, member.Email, notification.recipient)
	assert.Equal(t, "new@example.com", notification.newEmail)
	_, err = logins.ConsumeLoginToken(ctx, oldToken)
	require.ErrorIs(t, err, ErrNotFound)
	_, err = profiles.ConfirmEmailChange(ctx, confirmationToken)
	require.ErrorIs(t, err, ErrNotFound)
	require.NoError(t, logins.RequestEmailLogin(ctx, "Example Team", "new@example.com", "192.0.2.1", "https://retro.example.com", "ru"), "request login at new email")
	newLogin := <-mailer.calls
	assert.Equal(t, "login", newLogin.kind)
	assert.Equal(t, "new@example.com", newLogin.recipient)
	newToken := strings.TrimPrefix(newLogin.link, "https://retro.example.com/login/consume/")
	authenticated, err := logins.ConsumeLoginToken(ctx, newToken)
	require.NoError(t, err)
	assert.Equal(t, "new@example.com", authenticated.Email)
	assert.NotContains(t, repository.requests, member.ID, "confirmed request remains stored")
}

func TestProfileEmailChangeRejectsExpiredTakenAndArchivedRequests(t *testing.T) {
	t.Parallel()
	for _, test := range []struct {
		name string
		act  func(*testing.T, *profileTestRepository, ProfileService, Member, string)
		want error
	}{
		{name: "expired", want: ErrNotFound, act: func(_ *testing.T, repository *profileTestRepository, _ ProfileService, member Member, _ string) {
			repository.mu.Lock()
			request := repository.requests[member.ID]
			request.ExpiresAt = time.Now().Add(-time.Minute)
			repository.mu.Unlock()
		}},
		{name: "taken after request", want: ErrDuplicateEmail, act: func(_ *testing.T, repository *profileTestRepository, _ ProfileService, member Member, _ string) {
			repository.mu.Lock()
			repository.members["other-member"] = Member{ID: "other-member", TeamID: member.TeamID, DisplayName: "Иван Петров", Email: "new@example.com"}
			repository.mu.Unlock()
		}},
		{name: "archived", want: ErrNotFound, act: func(t *testing.T, repository *profileTestRepository, _ ProfileService, member Member, _ string) {
			require.NoError(t, repository.ArchiveMember(context.Background(), member.TeamID, member.ID, time.Now()), "archive member")
		}},
	} {
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()
			repository, _, profiles, mailer, member := newProfileTestServices(t)
			require.NoError(t, profiles.RequestEmailChange(context.Background(), member.TeamID, member.ID, "new@example.com", "https://retro.example.com"), "request email change")
			mail := <-mailer.calls
			token := strings.TrimPrefix(mail.link, "https://retro.example.com/profile/email/confirm/")
			test.act(t, repository, profiles, member, token)
			_, err := profiles.ConfirmEmailChange(context.Background(), token)
			require.ErrorIs(t, err, test.want)
		})
	}
}
