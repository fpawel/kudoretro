package sqlite

import (
	"context"
	"crypto/sha256"
	"fmt"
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

func TestPasswordAuthActivationRecoveryIsolationAndMigration(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	db, err := Open(ctx, t.TempDir()+"/auth.db")
	require.NoError(t, err)
	t.Cleanup(func() { assert.NoError(t, db.Close()) })
	require.NoError(t, Migrate(ctx, db))
	repo := NewTeamRepository(db)
	mailer := &authTestMailer{}
	clock := time.Now().UTC()
	now := func() time.Time { return clock }
	auth := app.NewPasswordAuthService(repo, authTestHasher{}, mailer, app.NewLoginRateLimiter(), now)

	team, admin, err := auth.CreateFirstAdmin(ctx, "Password Team", "Admin", "shared@example.test", "https://example.test")
	require.NoError(t, err)
	activation := mailer.last()
	assert.Equal(t, app.CredentialActivation, activation.purpose)
	_, err = auth.Authenticate(ctx, team.Name, admin.Email, "secret-password", "127.0.0.1")
	require.ErrorIs(t, err, app.ErrInvalidCredentials)
	activationID := activation.link[len("https://example.test/activate/"):]
	_, err = auth.Recover(ctx, activationID, activation.code, "wrong-purpose-password")
	require.ErrorIs(t, err, app.ErrCredentialCodeInvalid)
	account, err := auth.Activate(ctx, activationID, activation.code, "first-password-123")
	require.NoError(t, err)
	assert.True(t, account.IsAdmin)
	assert.EqualValues(t, 1, account.AuthVersion)
	_, err = auth.Authenticate(ctx, team.Name, admin.Email, "first-password-123", "127.0.0.1")
	require.NoError(t, err)

	secondTeam, secondAdmin, err := auth.CreateFirstAdmin(ctx, "Other Team", "Other Admin", admin.Email, "https://example.test")
	require.NoError(t, err)
	assert.NotEqual(t, team.ID, secondTeam.ID)
	assert.NotEqual(t, admin.ID, secondAdmin.ID)
	secondCode := mailer.last()
	secondID := secondCode.link[len("https://example.test/activate/"):]
	_, err = auth.Activate(ctx, secondID, secondCode.code, "second-password-123")
	require.NoError(t, err)
	_, err = auth.Authenticate(ctx, secondTeam.Name, secondAdmin.Email, "second-password-123", "127.0.0.2")
	require.NoError(t, err)
	_, err = auth.Authenticate(ctx, team.Name, admin.Email, "first-password-123", "127.0.0.3")
	assert.NoError(t, err)

	require.NoError(t, auth.RequestRecovery(ctx, team.Name, admin.Email, "127.0.0.1", "https://example.test"))
	recovery := mailer.last()
	assert.Equal(t, app.CredentialRecovery, recovery.purpose)
	recoveryID := recovery.link[len("https://example.test/recover/"):]
	_, err = auth.Activate(ctx, recoveryID, recovery.code, "wrong-purpose-password")
	require.ErrorIs(t, err, app.ErrCredentialCodeInvalid)
	_, err = auth.Recover(ctx, recoveryID, recovery.code, "replacement-password-456")
	require.NoError(t, err)
	_, err = auth.Authenticate(ctx, team.Name, admin.Email, "first-password-123", "127.0.0.1")
	require.ErrorIs(t, err, app.ErrInvalidCredentials)
	_, err = auth.Authenticate(ctx, team.Name, admin.Email, "replacement-password-456", "127.0.0.4")
	require.NoError(t, err)
	_, err = auth.Recover(ctx, recoveryID, recovery.code, "another-password-789")
	require.ErrorIs(t, err, app.ErrCredentialCodeInvalid)

	transferAuth := app.NewPasswordAuthService(repo, authTestHasher{}, mailer, app.NewLoginRateLimiter(), now)
	require.NoError(t, transferAuth.RequestEmailTransfer(ctx, team.ID, admin.ID, "new-admin@example.test", "https://example.test"))
	transfer := mailer.last()
	assert.Equal(t, app.CredentialTransfer, transfer.purpose)
	assert.Equal(t, "new-admin@example.test", transfer.email)
	transferID := transfer.link[len("https://example.test/transfer/"):]
	_, err = transferAuth.Recover(ctx, transferID, transfer.code, "wrong-purpose-password")
	require.ErrorIs(t, err, app.ErrCredentialCodeInvalid)
	_, err = transferAuth.ConfirmEmailTransfer(ctx, transferID, transfer.code, "wrong-current-password", "127.0.0.1")
	require.ErrorIs(t, err, app.ErrInvalidCredentials)
	_, err = repo.FindPasswordAccount(ctx, team.Name, admin.Email)
	require.NoError(t, err, "old address must remain authoritative before transfer confirmation")
	_, err = repo.FindPasswordAccount(ctx, team.Name, "new-admin@example.test")
	require.ErrorIs(t, err, app.ErrNotFound)
	require.NoError(t, transferAuth.RequestRecovery(ctx, team.Name, admin.Email, "127.0.0.1", "https://example.test"))
	assert.Equal(t, app.CredentialRecovery, mailer.last().purpose, "recovery before transfer must still target old address")
	transferred, err := transferAuth.ConfirmEmailTransfer(ctx, transferID, transfer.code, "replacement-password-456", "127.0.0.1")
	require.NoError(t, err)
	assert.Equal(t, "new-admin@example.test", transferred.Email)
	_, err = transferAuth.Authenticate(ctx, team.Name, admin.Email, "replacement-password-456", "127.0.0.6")
	require.ErrorIs(t, err, app.ErrInvalidCredentials)
	_, err = transferAuth.Authenticate(ctx, team.Name, "new-admin@example.test", "replacement-password-456", "127.0.0.5")
	require.NoError(t, err)
	mailCount := len(mailer.mails)
	require.NoError(t, transferAuth.RequestRecovery(ctx, team.Name, admin.Email, "127.0.0.1", "https://example.test"))
	assert.Len(t, mailer.mails, mailCount, "old address must not receive recovery after transfer")

	legacyService := app.NewTeamService(repo, authTestHasher{})
	legacy, _, err := legacyService.CreateTeam(ctx, "Legacy Test Team")
	require.NoError(t, err)
	legacyMember, err := legacyService.AddMember(ctx, legacy.ID, "Legacy Member", "legacy@example.test")
	require.NoError(t, err)
	logins := app.NewLoginService(repo, app.DisabledMailer{}, app.NewLoginRateLimiter())
	link, err := logins.CreateManualLoginLink(ctx, legacy.ID, legacyMember.ID, "https://example.test")
	require.NoError(t, err)
	linkToken := link[len("https://example.test/login/consume/"):]
	require.NoError(t, auth.MigrateTeam(ctx, legacy.Name, legacyMember.Email, "https://example.test"))
	_, err = logins.ConsumeLoginToken(ctx, linkToken)
	require.ErrorIs(t, err, app.ErrNotFound)
	assert.Equal(t, app.CredentialActivation, mailer.last().purpose)

	demoTeam, _, err := legacyService.CreateTeam(ctx, "Password E2E Demo")
	require.NoError(t, err)
	demoAdmin, err := legacyService.AddMember(ctx, demoTeam.ID, "Demo Admin", "demo-admin@example.test")
	require.NoError(t, err)
	demoMember, err := legacyService.AddMember(ctx, demoTeam.ID, "Demo Member", "demo-member@example.test")
	require.NoError(t, err)
	demoLink, err := logins.CreateManualLoginLink(ctx, demoTeam.ID, demoMember.ID, "https://example.test")
	require.NoError(t, err)
	demoLinkToken := demoLink[len("https://example.test/login/consume/"):]
	require.NoError(t, auth.ConfigureDemoTeamCredentials(ctx, demoTeam.ID, demoAdmin.ID, "e2e-password-123"))
	demoAccount, err := auth.Authenticate(ctx, demoTeam.Name, demoAdmin.Email, "e2e-password-123", "127.0.0.7")
	require.NoError(t, err)
	assert.True(t, demoAccount.IsAdmin)
	demoAccount, err = auth.Authenticate(ctx, demoTeam.Name, demoMember.Email, "e2e-password-123", "127.0.0.8")
	require.NoError(t, err)
	assert.False(t, demoAccount.IsAdmin)
	_, err = logins.ConsumeLoginToken(ctx, demoLinkToken)
	require.ErrorIs(t, err, app.ErrNotFound)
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
	team, member, err := auth.CreateFirstAdmin(ctx, "Code Team", "Admin", "admin@example.test", "https://example.test")
	require.NoError(t, err)
	code := mailer.last()
	id := code.link[len("https://example.test/activate/"):]
	clock = clock.Add(31 * time.Minute)
	_, err = auth.Activate(ctx, id, code.code, "first-password-123")
	require.ErrorIs(t, err, app.ErrCredentialCodeInvalid)
	assert.NoError(t, repo.ArchiveMember(ctx, team.ID, member.ID, clock))
	assert.NoError(t, auth.RequestRecovery(ctx, team.Name, member.Email, "127.0.0.1", "https://example.test"))
	assert.Len(t, mailer.mails, 1, "archived member must not receive a recovery code")

	team, _, err = auth.CreateFirstAdmin(ctx, "Race Team", "Admin", "race@example.test", "https://example.test")
	require.NoError(t, err)
	code = mailer.last()
	id = code.link[len("https://example.test/activate/"):]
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

	_, _, err = auth.CreateFirstAdmin(ctx, "Attempts Team", "Admin", "attempts@example.test", "https://example.test")
	require.NoError(t, err)
	code = mailer.last()
	id = code.link[len("https://example.test/activate/"):]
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
