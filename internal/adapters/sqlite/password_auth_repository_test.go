package sqlite

import (
	"context"
	"crypto/sha256"
	"fmt"
	"net/url"
	"sync"
	"testing"
	"time"

	"github.com/fpawel/kudoretro/internal/app"
	"github.com/fpawel/kudoretro/internal/domain"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

type authTestHasher struct{}

func (authTestHasher) Hash(password string) (string, error) {
	return fmt.Sprintf("test$%x", sha256.Sum256([]byte(password))), nil
}
func (authTestHasher) Verify(encoded, password string) bool {
	hash := fmt.Sprintf("test$%x", sha256.Sum256([]byte(password)))
	return encoded == hash
}

type authTestMail struct {
	memberID domain.ID
	email    string
	link     string
	code     string
	purpose  app.CredentialPurpose
}

type authTestMailer struct {
	mu    sync.Mutex
	mails []authTestMail
}

func (*authTestMailer) Enabled() bool { return true }

func (m *authTestMailer) EnqueueCredentialCode(_ context.Context, memberID domain.ID, email, link, code string, purpose app.CredentialPurpose) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.mails = append(m.mails, authTestMail{memberID: memberID, email: email, link: link, code: code, purpose: purpose})
	return nil
}
func (m *authTestMailer) last() authTestMail {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.mails[len(m.mails)-1]
}

func TestPasswordAuthActivationRecoveryAndTeamIsolation(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	db, err := Open(ctx, t.TempDir()+"/auth.db")
	require.NoError(t, err)
	t.Cleanup(func() { assert.NoError(t, db.Close()) })
	require.NoError(t, Migrate(ctx, db))
	repo := NewTeamRepository(db)
	mailer := &authTestMailer{}
	clock := time.Now().UTC()
	auth := app.NewPasswordAuthService(repo, authTestHasher{}, mailer, app.NewLoginRateLimiter(), func() time.Time { return clock })

	team, admin, initialCode, err := auth.CreateFirstAdmin(ctx, "Password Team", "Admin", "shared@example.test", "https://example.test")
	require.NoError(t, err)
	activation := mailer.last()
	assert.NotEmpty(t, initialCode)
	assert.Equal(t, app.CredentialActivation, activation.purpose)
	activationID := authRequestID(t, activation.link)
	_, err = auth.Recover(ctx, activationID, activation.code, "wrong-purpose-password")
	require.ErrorIs(t, err, app.ErrCredentialCodeInvalid)
	account, err := auth.Activate(ctx, activationID, activation.code, "first-password-123")
	require.NoError(t, err)
	assert.True(t, account.IsAdmin)
	_, err = auth.Authenticate(ctx, team.Name, admin.Email, "first-password-123", "127.0.0.1")
	require.NoError(t, err)

	secondTeam, secondAdmin, _, err := auth.CreateFirstAdmin(ctx, "Other Team", "Other Admin", admin.Email, "https://example.test")
	require.NoError(t, err)
	assert.NotEqual(t, team.ID, secondTeam.ID)
	assert.NotEqual(t, admin.ID, secondAdmin.ID)
	secondCode := mailer.last()
	_, err = auth.Activate(ctx, authRequestID(t, secondCode.link), secondCode.code, "second-password-123")
	require.NoError(t, err)
	_, err = auth.Authenticate(ctx, secondTeam.Name, secondAdmin.Email, "second-password-123", "127.0.0.2")
	require.NoError(t, err)
	_, err = auth.Authenticate(ctx, team.Name, admin.Email, "first-password-123", "127.0.0.3")
	require.NoError(t, err)

	require.NoError(t, auth.RequestRecovery(ctx, team.Name, admin.Email, "127.0.0.1", "https://example.test"))
	recovery := mailer.last()
	assert.Equal(t, app.CredentialRecovery, recovery.purpose)
	recoveryID := authRequestID(t, recovery.link)
	_, err = auth.Activate(ctx, recoveryID, recovery.code, "wrong-purpose-password")
	require.ErrorIs(t, err, app.ErrCredentialCodeInvalid)
	_, err = auth.Recover(ctx, recoveryID, recovery.code, "replacement-password-456")
	require.NoError(t, err)
	_, err = auth.Authenticate(ctx, team.Name, admin.Email, "first-password-123", "127.0.0.4")
	require.ErrorIs(t, err, app.ErrInvalidCredentials)
	_, err = auth.Authenticate(ctx, team.Name, admin.Email, "replacement-password-456", "127.0.0.5")
	require.NoError(t, err)
	_, err = auth.Recover(ctx, recoveryID, recovery.code, "another-password-789")
	require.ErrorIs(t, err, app.ErrCredentialCodeInvalid)
}

func TestCredentialCodeCanBeRedeemedByIdentityWithoutMail(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	db, err := Open(ctx, t.TempDir()+"/identity-redemption.db")
	require.NoError(t, err)
	t.Cleanup(func() { assert.NoError(t, db.Close()) })
	require.NoError(t, Migrate(ctx, db))
	service := app.NewPasswordAuthService(NewTeamRepository(db), authTestHasher{}, app.DisabledMailer{}, app.NewLoginRateLimiter(), time.Now)

	team, admin, code, err := service.CreateFirstAdmin(ctx, "Offline Team", "Admin", "admin@example.test", "http://example.test")
	require.NoError(t, err)
	assert.NotEmpty(t, code, "CLI activation must work without SMTP")
	_, err = service.RedeemByIdentity(ctx, "Unknown Team", admin.Email, "127.0.0.1", app.CredentialActivation, code, "first-password-123")
	require.ErrorIs(t, err, app.ErrCredentialCodeInvalid)
	_, err = service.RedeemByIdentity(ctx, team.Name, admin.Email, "127.0.0.1", app.CredentialRecovery, code, "first-password-123")
	require.ErrorIs(t, err, app.ErrCredentialCodeInvalid, "activation code must not be accepted for recovery")
	_, err = service.RedeemByIdentity(ctx, team.Name, admin.Email, "127.0.0.1", app.CredentialActivation, "WRONG-CODE", "first-password-123")
	require.ErrorIs(t, err, app.ErrCredentialCodeInvalid)
	account, err := service.RedeemByIdentity(ctx, team.Name, admin.Email, "127.0.0.1", app.CredentialActivation, code, "first-password-123")
	require.NoError(t, err)
	assert.True(t, account.IsAdmin)

	exhaustedTeam, exhaustedAdmin, exhaustedCode, err := service.CreateFirstAdmin(ctx, "Exhausted Team", "Admin", "exhausted@example.test", "http://example.test")
	require.NoError(t, err)
	for attempt := 0; attempt < 5; attempt++ {
		_, err = service.RedeemByIdentity(ctx, exhaustedTeam.Name, exhaustedAdmin.Email, "127.0.0.2", app.CredentialActivation, "WRONG-CODE", "another-password-123")
		if attempt == 4 {
			require.ErrorIs(t, err, app.ErrCredentialCodeExhausted, "fifth invalid code attempt should exhaust the code")
		} else {
			require.ErrorIs(t, err, app.ErrCredentialCodeInvalid, "invalid code attempt %d", attempt+1)
		}
	}
	request, err := NewTeamRepository(db).FindCredentialCodeByMember(ctx, exhaustedTeam.ID, exhaustedAdmin.ID, app.CredentialActivation)
	require.NoError(t, err)
	assert.EqualValues(t, 5, request.Attempts, "all invalid identity submissions must count toward the code limit")
	_, err = service.Activate(ctx, request.ID, exhaustedCode, "another-password-123")
	require.ErrorIs(t, err, app.ErrCredentialCodeInvalid, "code must remain unusable after attempts are exhausted")
}

func authRequestID(t *testing.T, link string) string {
	t.Helper()
	parsed, err := url.Parse(link)
	require.NoError(t, err)
	return parsed.Query().Get("request")
}

func TestCredentialCodeExpiryAttemptsAndConcurrentRedemption(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	db, err := Open(ctx, t.TempDir()+"/credential-codes.db")
	require.NoError(t, err)
	t.Cleanup(func() { assert.NoError(t, db.Close()) })
	require.NoError(t, Migrate(ctx, db))
	repo := NewTeamRepository(db)
	mailer := &authTestMailer{}
	clock := time.Now().UTC()
	auth := app.NewPasswordAuthService(repo, authTestHasher{}, mailer, app.NewLoginRateLimiter(), func() time.Time { return clock })
	team, member, _, err := auth.CreateFirstAdmin(ctx, "Code Team", "Admin", "admin@example.test", "https://example.test")
	require.NoError(t, err)
	code := mailer.last()
	id := authRequestID(t, code.link)
	clock = clock.Add(25 * time.Hour)
	_, err = auth.Activate(ctx, id, code.code, "first-password-123")
	require.ErrorIs(t, err, app.ErrCredentialCodeInvalid)
	assert.NoError(t, repo.ArchiveMember(ctx, team.ID, member.ID, clock))
	assert.NoError(t, auth.RequestRecovery(ctx, team.Name, member.Email, "127.0.0.1", "https://example.test"))
	assert.Len(t, mailer.mails, 1, "archived member must not receive a recovery code")

	team, _, _, err = auth.CreateFirstAdmin(ctx, "Race Team", "Admin", "race@example.test", "https://example.test")
	require.NoError(t, err)
	code = mailer.last()
	id = authRequestID(t, code.link)
	var wg sync.WaitGroup
	results := make(chan error, 2)
	for i := 0; i < 2; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_, redeemErr := auth.Activate(ctx, id, code.code, "race-password-123")
			results <- redeemErr
		}()
	}
	wg.Wait()
	close(results)
	successes := 0
	for redeemErr := range results {
		if redeemErr == nil {
			successes++
		} else {
			require.ErrorIs(t, redeemErr, app.ErrCredentialCodeInvalid)
		}
	}
	assert.Equal(t, 1, successes)
	assert.NotEmpty(t, team.ID)

	_, _, _, err = auth.CreateFirstAdmin(ctx, "Attempts Team", "Admin", "attempts@example.test", "https://example.test")
	require.NoError(t, err)
	code = mailer.last()
	id = authRequestID(t, code.link)
	for i := 0; i < 5; i++ {
		_, redeemErr := auth.Activate(ctx, id, "WRONG-CODE", "attempts-password-123")
		if i == 4 {
			require.ErrorIs(t, redeemErr, app.ErrCredentialCodeExhausted)
		} else {
			require.ErrorIs(t, redeemErr, app.ErrCredentialCodeInvalid)
		}
	}
	_, err = auth.Activate(ctx, id, code.code, "attempts-password-123")
	require.ErrorIs(t, err, app.ErrCredentialCodeInvalid)
}
