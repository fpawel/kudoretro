package sqlite

import (
	"context"
	"crypto/sha256"
	"fmt"
	"net/url"
	"strings"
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
func (authTestHasher) DerivePersonalKey(password string, salt []byte) (app.PersonalKey, error) {
	input := append(append([]byte(nil), salt...), []byte(password)...)
	return app.PersonalKey(sha256.Sum256(input)), nil
}

type recordingPasswordHasher struct {
	verified []string
}

func (*recordingPasswordHasher) Hash(string) (string, error) { return "unused", nil }
func (*recordingPasswordHasher) DerivePersonalKey(string, []byte) (app.PersonalKey, error) {
	return app.PersonalKey{}, nil
}
func (h *recordingPasswordHasher) Verify(encoded, _ string) bool {
	h.verified = append(h.verified, encoded)
	return false
}

type authTestMail struct {
	accountID domain.ID
	email     string
	link      string
	code      string
	purpose   app.CredentialPurpose
	language  string
}

type authTestMailer struct {
	mu    sync.Mutex
	mails []authTestMail
}

func (*authTestMailer) Enabled() bool { return true }

func (m *authTestMailer) EnqueueCredentialCode(_ context.Context, accountID domain.ID, email, link, code string, purpose app.CredentialPurpose, language string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.mails = append(m.mails, authTestMail{accountID: accountID, email: email, link: link, code: code, purpose: purpose, language: language})
	return nil
}
func (*authTestMailer) EnqueueEmailChange(context.Context, domain.ID, string, string, string) error {
	return nil
}
func (*authTestMailer) EnqueueEmailChangedNotice(context.Context, domain.ID, string, string, string) error {
	return nil
}
func (m *authTestMailer) last() authTestMail {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.mails[len(m.mails)-1]
}

func TestCreateFirstAdminUsesRuneLimitsForNames(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	db, err := Open(ctx, t.TempDir()+"/name-limits.db")
	require.NoError(t, err)
	t.Cleanup(func() { assert.NoError(t, db.Close()) })
	require.NoError(t, Migrate(ctx, db))
	auth := app.NewPasswordAuthService(NewTeamRepository(db), authTestHasher{}, &authTestMailer{}, app.NewLoginRateLimiter(), time.Now)

	teamName := strings.Repeat("Я", app.MaxTeamNameRunes)
	displayName := strings.Repeat("Я", app.MaxMemberNameRunes)
	team, member, _, err := auth.CreateFirstAdmin(ctx, teamName, displayName, "accepted@example.test", "https://example.test")
	require.NoError(t, err)
	assert.Equal(t, teamName, team.Name)
	assert.Equal(t, displayName, member.DisplayName)

	_, _, _, err = auth.CreateFirstAdmin(ctx, strings.Repeat("Я", app.MaxTeamNameRunes+1), "Admin", "long-team@example.test", "https://example.test")
	require.Error(t, err, "team name one rune over the limit should be rejected")

	_, _, _, err = auth.CreateFirstAdmin(ctx, "Valid Team", strings.Repeat("Я", app.MaxMemberNameRunes+1), "long-member@example.test", "https://example.test")
	require.Error(t, err, "member name one rune over the limit should be rejected")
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
	assert.Equal(t, admin.AccountID, activation.accountID, "activation queue should use the account ID")
	assert.NotEmpty(t, initialCode)
	assert.Equal(t, app.CredentialActivation, activation.purpose)
	activationID := authRequestID(t, activation.link)
	_, err = auth.Recover(ctx, activationID, activation.code, "wrong-purpose-password")
	require.ErrorIs(t, err, app.ErrCredentialCodeInvalid)
	account, err := auth.Activate(ctx, activationID, activation.code, "first-password-123")
	require.NoError(t, err)
	assert.Equal(t, admin.AccountID, account.AccountID)
	assert.Len(t, account.KeySalt, 32)
	authenticated, err := auth.Authenticate(ctx, admin.Email, "first-password-123", "127.0.0.1")
	require.NoError(t, err)
	assert.Len(t, authenticated.Memberships, 1)
	assert.Equal(t, account.PersonalKey, authenticated.PersonalKey)

	secondTeam, secondAdmin, secondCode, err := auth.CreateFirstAdmin(ctx, "Other Team", "Other Admin", admin.Email, "https://example.test")
	require.NoError(t, err)
	assert.Empty(t, secondCode, "active account must not need activation again")
	assert.NotEqual(t, team.ID, secondTeam.ID)
	assert.NotEqual(t, admin.ID, secondAdmin.ID)
	assert.Equal(t, admin.AccountID, secondAdmin.AccountID)
	authenticated, err = auth.Authenticate(ctx, admin.Email, "first-password-123", "127.0.0.2")
	require.NoError(t, err)
	assert.Len(t, authenticated.Memberships, 2)

	require.NoError(t, auth.RequestRecovery(ctx, admin.Email, "127.0.0.1", "https://example.test"))
	recovery := mailer.last()
	assert.Equal(t, admin.AccountID, recovery.accountID, "recovery queue should use the account ID")
	assert.Equal(t, app.CredentialRecovery, recovery.purpose)
	recoveryID := authRequestID(t, recovery.link)
	_, err = auth.Activate(ctx, recoveryID, recovery.code, "wrong-purpose-password")
	require.ErrorIs(t, err, app.ErrCredentialCodeInvalid)
	recovered, err := auth.Recover(ctx, recoveryID, recovery.code, "replacement-password-456")
	require.NoError(t, err)
	assert.NotEqual(t, authenticated.PersonalKey, recovered.PersonalKey)
	assert.NotEqual(t, account.KeySalt, recovered.KeySalt)
	var personalKeyColumns int
	require.NoError(t, db.QueryRowContext(ctx, `SELECT count(*) FROM pragma_table_info('accounts') WHERE name IN ('personal_key', 'personalKey')`).Scan(&personalKeyColumns))
	assert.Zero(t, personalKeyColumns, "account table must not persist the personal key")
	_, err = auth.Authenticate(ctx, admin.Email, "first-password-123", "127.0.0.4")
	require.ErrorIs(t, err, app.ErrInvalidCredentials)
	_, err = auth.Authenticate(ctx, admin.Email, "replacement-password-456", "127.0.0.5")
	require.NoError(t, err)
	assert.Len(t, authenticated.Memberships, 2, "recovery must preserve memberships")
	_, err = auth.Recover(ctx, recoveryID, recovery.code, "another-password-789")
	require.ErrorIs(t, err, app.ErrCredentialCodeInvalid)
}

func TestPasswordAuthenticationUsesDummyHashForUnknownEmail(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	db, err := Open(ctx, t.TempDir()+"/dummy-password-hash.db")
	require.NoError(t, err)
	t.Cleanup(func() { assert.NoError(t, db.Close()) })
	require.NoError(t, Migrate(ctx, db))
	repo := NewTeamRepository(db)
	auth := app.NewPasswordAuthService(repo, authTestHasher{}, app.DisabledMailer{}, app.NewLoginRateLimiter(), time.Now)
	_, admin, code, err := auth.CreateFirstAdmin(ctx, "Dummy Hash Team", "Admin", "known@example.test", "http://example.test")
	require.NoError(t, err)
	_, err = auth.RedeemByIdentity(ctx, admin.Email, "127.0.0.1", app.CredentialActivation, code, "correct-password-123")
	require.NoError(t, err)
	account, err := repo.FindPasswordAccountByEmail(ctx, admin.Email)
	require.NoError(t, err)

	hasher := &recordingPasswordHasher{}
	service := app.NewPasswordAuthService(repo, hasher, app.DisabledMailer{}, app.NewLoginRateLimiter(), time.Now)
	_, err = service.Authenticate(ctx, "missing@example.test", "some-password", "127.0.0.2")
	require.ErrorIs(t, err, app.ErrInvalidCredentials)
	_, err = service.Authenticate(ctx, account.Email, "wrong-password", "127.0.0.3")
	require.ErrorIs(t, err, app.ErrInvalidCredentials)

	require.Len(t, hasher.verified, 2)
	assert.Equal(t, "unused", hasher.verified[0])
	assert.Equal(t, account.PasswordHash, hasher.verified[1])
}

func TestDemoPasswordSetupDoesNotReplaceExistingAccountPassword(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	db, err := Open(ctx, t.TempDir()+"/demo-password-preserve.db")
	require.NoError(t, err)
	t.Cleanup(func() { assert.NoError(t, db.Close()) })
	require.NoError(t, Migrate(ctx, db))
	repo := NewTeamRepository(db)
	auth := app.NewPasswordAuthService(repo, authTestHasher{}, app.DisabledMailer{}, app.NewLoginRateLimiter(), time.Now)
	firstTeam, admin, code, err := auth.CreateFirstAdmin(ctx, "Existing Team", "Admin", "shared-demo@example.test", "http://example.test")
	require.NoError(t, err)
	_, err = auth.RedeemByIdentity(ctx, admin.Email, "127.0.0.1", app.CredentialActivation, code, "existing-password-123")
	require.NoError(t, err)
	before, err := repo.FindPasswordAccountByEmail(ctx, admin.Email)
	require.NoError(t, err)

	secondTeam, secondAdmin, secondCode, err := auth.CreateFirstAdmin(ctx, "Demo Team", "Admin", admin.Email, "http://example.test")
	require.NoError(t, err)
	assert.Empty(t, secondCode)
	require.NoError(t, auth.ConfigureDemoTeamCredentials(ctx, secondTeam.ID, secondAdmin.ID, "demo-password-123"))

	after, err := repo.FindPasswordAccountByEmail(ctx, admin.Email)
	require.NoError(t, err)
	assert.Equal(t, before.PasswordHash, after.PasswordHash)
	assert.Equal(t, before.AuthVersion, after.AuthVersion)
	assert.NotEqual(t, firstTeam.ID, secondTeam.ID)
	_, err = auth.Authenticate(ctx, admin.Email, "existing-password-123", "127.0.0.4")
	require.NoError(t, err)
}

func TestCredentialCodeCanBeRedeemedByIdentityWithoutMail(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	db, err := Open(ctx, t.TempDir()+"/identity-redemption.db")
	require.NoError(t, err)
	t.Cleanup(func() { assert.NoError(t, db.Close()) })
	require.NoError(t, Migrate(ctx, db))
	service := app.NewPasswordAuthService(NewTeamRepository(db), authTestHasher{}, app.DisabledMailer{}, app.NewLoginRateLimiter(), time.Now)

	_, admin, code, err := service.CreateFirstAdmin(ctx, "Offline Team", "Admin", "admin@example.test", "http://example.test")
	require.NoError(t, err)
	assert.NotEmpty(t, code, "CLI activation must work without SMTP")
	_, err = service.RedeemByIdentity(ctx, admin.Email, "127.0.0.1", app.CredentialRecovery, code, "first-password-123")
	require.ErrorIs(t, err, app.ErrCredentialCodeInvalid, "activation code must not be accepted for recovery")
	_, err = service.RedeemByIdentity(ctx, admin.Email, "127.0.0.1", app.CredentialActivation, "WRONG-CODE", "first-password-123")
	require.ErrorIs(t, err, app.ErrCredentialCodeInvalid)
	account, err := service.RedeemByIdentity(ctx, admin.Email, "127.0.0.1", app.CredentialActivation, code, "first-password-123")
	require.NoError(t, err)
	assert.Equal(t, admin.AccountID, account.AccountID)

	_, exhaustedAdmin, exhaustedCode, err := service.CreateFirstAdmin(ctx, "Exhausted Team", "Admin", "exhausted@example.test", "http://example.test")
	require.NoError(t, err)
	for attempt := 0; attempt < 5; attempt++ {
		_, err = service.RedeemByIdentity(ctx, exhaustedAdmin.Email, "127.0.0.2", app.CredentialActivation, "WRONG-CODE", "another-password-123")
		if attempt == 4 {
			require.ErrorIs(t, err, app.ErrCredentialCodeExhausted, "fifth invalid code attempt should exhaust the code")
		} else {
			require.ErrorIs(t, err, app.ErrCredentialCodeInvalid, "invalid code attempt %d", attempt+1)
		}
	}
	request, err := NewTeamRepository(db).FindCredentialCodeByEmail(ctx, exhaustedAdmin.Email, app.CredentialActivation)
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
	team, _, _, err := auth.CreateFirstAdmin(ctx, "Code Team", "Admin", "admin@example.test", "https://example.test")
	require.NoError(t, err)
	code := mailer.last()
	id := authRequestID(t, code.link)
	clock = clock.Add(25 * time.Hour)
	_, err = auth.Activate(ctx, id, code.code, "first-password-123")
	require.ErrorIs(t, err, app.ErrCredentialCodeInvalid)
	archivedMember, err := app.NewTeamService(repo).AddMember(ctx, team.ID, "Archived member", "archived@example.test")
	require.NoError(t, err)
	assert.NoError(t, repo.ArchiveMember(ctx, team.ID, archivedMember.ID, clock))
	assert.NoError(t, auth.RequestRecovery(ctx, archivedMember.Email, "127.0.0.1", "https://example.test"))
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
