package app

import (
	"context"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base32"
	"encoding/hex"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/fpawel/kudoretro/internal/domain"
)

const (
	credentialCodeLifetime = 30 * time.Minute
	credentialCodeMaxTries = 5
)

type CredentialPurpose string

const (
	CredentialActivation CredentialPurpose = "activation"
	CredentialRecovery   CredentialPurpose = "recovery"
	CredentialTransfer   CredentialPurpose = "email-transfer"
)

type PasswordAccount struct {
	Member
	TeamName         string
	PasswordHash     string
	EmailConfirmedAt string
}

type CredentialCode struct {
	ID        string
	TeamID    domain.ID
	MemberID  domain.ID
	Purpose   CredentialPurpose
	Hash      string
	NewEmail  string
	ExpiresAt time.Time
	CreatedAt time.Time
	Attempts  int64
}

type PasswordAuthRepository interface {
	CreatePasswordAuthTeam(context.Context, *Team, *Member) error
	SwitchTeamToPasswordAuth(context.Context, domain.ID, domain.ID) error
	ConfigureDemoPasswordTeam(context.Context, domain.ID, domain.ID, string, time.Time) error
	FindTeamByName(context.Context, string) (Team, error)
	FindActiveMemberByEmail(context.Context, domain.ID, string) (Member, error)
	ListMembers(context.Context, domain.ID) ([]Member, error)
	FindPasswordAccount(context.Context, string, string) (PasswordAccount, error)
	FindPasswordAccountByID(context.Context, domain.ID, domain.ID) (PasswordAccount, error)
	CreateCredentialCode(context.Context, *CredentialCode) error
	FindCredentialCode(context.Context, string, CredentialPurpose) (CredentialCode, error)
	MemberEmailExists(context.Context, domain.ID, string) (bool, error)
	RedeemCredentialCode(context.Context, string, CredentialPurpose, string, time.Time, string) (PasswordAccount, error)
	DeleteExpiredCredentialCodes(context.Context, time.Time) error
}

type CredentialMailer interface {
	Enabled() bool
	EnqueueCredentialCode(context.Context, domain.ID, string, string, string, CredentialPurpose) error
}

type PasswordAuthService struct {
	repository PasswordAuthRepository
	hasher     PasswordHasher
	mailer     CredentialMailer
	limiter    *LoginRateLimiter
	now        func() time.Time
}

type redactedRecipientError struct {
	err       error
	recipient string
}

func (e redactedRecipientError) Error() string {
	return redactRecipient(e.err.Error(), e.recipient)
}

func (e redactedRecipientError) Unwrap() error { return e.err }

func NewPasswordAuthService(repository PasswordAuthRepository, hasher PasswordHasher, mailer CredentialMailer, limiter *LoginRateLimiter, now func() time.Time) PasswordAuthService {
	if hasher == nil || limiter == nil || now == nil {
		panic("app: password auth dependencies are required")
	}
	return PasswordAuthService{repository: repository, hasher: hasher, mailer: mailer, limiter: limiter, now: now}
}

func (s PasswordAuthService) Authenticate(ctx context.Context, teamName, email, password, ip string) (PasswordAccount, error) {
	now := s.now()
	key := hashToken(strings.ToLower(strings.TrimSpace(teamName)) + "|" + NormalizeEmail(email))
	if !s.limiter.Allow(key, ip, now) {
		return PasswordAccount{}, ErrRateLimited
	}
	account, err := s.repository.FindPasswordAccount(ctx, strings.TrimSpace(teamName), NormalizeEmail(email))
	if err != nil || account.PasswordHash == "" || account.EmailConfirmedAt == "" || !s.hasher.Verify(account.PasswordHash, password) {
		return PasswordAccount{}, ErrInvalidCredentials
	}
	return account, nil
}

func (s PasswordAuthService) ValidateSession(ctx context.Context, teamID, memberID domain.ID, version int64) (PasswordAccount, error) {
	account, err := s.repository.FindPasswordAccountByID(ctx, teamID, memberID)
	if err != nil || account.PasswordHash == "" || account.AuthVersion != version {
		return PasswordAccount{}, ErrNotFound
	}
	return account, nil
}

func (s PasswordAuthService) CreateActivation(ctx context.Context, member *Member, baseURL string) error {
	account, err := s.repository.FindPasswordAccountByID(ctx, member.TeamID, member.ID)
	if err != nil {
		return fmt.Errorf("load member before activation: %w", err)
	}
	if account.PasswordHash != "" || account.EmailConfirmedAt != "" {
		return ErrPasswordAuthUnavailable
	}
	return s.createCode(ctx, member, member.Email, baseURL, CredentialActivation, "")
}

func (s PasswordAuthService) CreateFirstAdmin(ctx context.Context, teamName, displayName, email, baseURL string) (Team, Member, error) {
	teamName = strings.TrimSpace(teamName)
	displayName = strings.TrimSpace(displayName)
	email = NormalizeEmail(email)
	if teamName == "" || len([]rune(teamName)) > 100 {
		return Team{}, Member{}, errInvalidTeamName
	}
	if displayName == "" || len([]rune(displayName)) > 100 {
		return Team{}, Member{}, ErrInvalidDisplayName
	}
	if !ValidEmail(email) {
		return Team{}, Member{}, ErrInvalidEmail
	}
	now := s.now().UTC()
	team := Team{ID: domain.NewID(), Name: teamName, AuthMode: AuthModePassword, AdminPasswordHash: "!password-auth!", CreatedAt: now}
	member := Member{ID: domain.NewID(), TeamID: team.ID, DisplayName: displayName, Email: email, IsAdmin: true}
	if err := s.repository.CreatePasswordAuthTeam(ctx, &team, &member); err != nil {
		return Team{}, Member{}, fmt.Errorf("create password-auth team and first administrator: %w", err)
	}
	if err := s.CreateActivation(ctx, &member, baseURL); err != nil {
		return team, member, fmt.Errorf("send first administrator activation: %w", err)
	}
	return team, member, nil
}

func (s PasswordAuthService) MigrateTeam(ctx context.Context, teamName, adminEmail, baseURL string) error {
	team, err := s.repository.FindTeamByName(ctx, strings.TrimSpace(teamName))
	if err != nil {
		return fmt.Errorf("find team before password migration: %w", err)
	}
	if team.AuthMode == AuthModePassword {
		return ErrPasswordAuthUnavailable
	}
	admin, err := s.repository.FindActiveMemberByEmail(ctx, team.ID, NormalizeEmail(adminEmail))
	if err != nil {
		return fmt.Errorf("find first administrator in team roster: %w", err)
	}
	err = s.repository.SwitchTeamToPasswordAuth(ctx, team.ID, admin.ID)
	if err != nil {
		return fmt.Errorf("switch team to password authentication: %w", err)
	}
	members, err := s.repository.ListMembers(ctx, team.ID)
	if err != nil {
		return fmt.Errorf("list team members after password migration: %w", err)
	}
	for _, member := range members {
		if member.ArchivedAt != nil {
			continue
		}
		if err := s.CreateActivation(ctx, &member, baseURL); err != nil {
			return fmt.Errorf("send member activation after password migration: %w", err)
		}
	}
	return nil
}

// ConfigureDemoTeamCredentials включает парольный вход в локальной e2e-фикстуре.
func (s PasswordAuthService) ConfigureDemoTeamCredentials(ctx context.Context, teamID, adminMemberID domain.ID, password string) error {
	hash, err := s.hasher.Hash(password)
	if err != nil {
		return fmt.Errorf("hash demo team password: %w", err)
	}
	if err := s.repository.ConfigureDemoPasswordTeam(ctx, teamID, adminMemberID, hash, s.now().UTC()); err != nil {
		return fmt.Errorf("configure demo password accounts: %w", err)
	}
	return nil
}

func (s PasswordAuthService) RequestRecovery(ctx context.Context, teamName, email, ip, baseURL string) error {
	if s.mailer == nil || !s.mailer.Enabled() {
		return nil
	}
	now := s.now()
	key := hashToken("recovery|" + strings.ToLower(strings.TrimSpace(teamName)) + "|" + NormalizeEmail(email))
	if !s.limiter.Allow(key, ip, now) {
		return nil
	}
	account, err := s.repository.FindPasswordAccount(ctx, strings.TrimSpace(teamName), NormalizeEmail(email))
	if errors.Is(err, ErrNotFound) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("find account for password recovery: %w", err)
	}
	if account.PasswordHash == "" || account.EmailConfirmedAt == "" || !ValidEmail(account.Email) {
		return nil
	}
	return s.createCode(ctx, &account.Member, account.Email, baseURL, CredentialRecovery, "")
}

func (s PasswordAuthService) RequestEmailTransfer(ctx context.Context, teamID, memberID domain.ID, newEmail, baseURL string) error {
	newEmail = NormalizeEmail(newEmail)
	if !ValidEmail(newEmail) {
		return ErrInvalidEmail
	}
	member, err := s.repository.FindPasswordAccountByID(ctx, teamID, memberID)
	if err != nil {
		return err
	}
	if member.Email == newEmail {
		return ErrEmailUnchanged
	}
	exists, err := s.repository.MemberEmailExists(ctx, teamID, newEmail)
	if err != nil {
		return err
	}
	if exists {
		return ErrDuplicateEmail
	}
	if member.EmailConfirmedAt == "" || member.PasswordHash == "" {
		return ErrPasswordAuthUnavailable
	}
	return s.createCode(ctx, &member.Member, newEmail, baseURL, CredentialTransfer, newEmail)
}

func (s PasswordAuthService) createCode(ctx context.Context, member *Member, recipient, baseURL string, purpose CredentialPurpose, newEmail string) error {
	if s.mailer == nil || !s.mailer.Enabled() {
		return errEmailDeliveryDisabled
	}
	code, err := randomCredentialCode()
	if err != nil {
		return fmt.Errorf("generate credential code: %w", err)
	}
	now := s.now().UTC()
	requestKey := hashToken("credential-request|" + string(purpose) + "|" + string(member.ID))
	if !s.limiter.Allow(requestKey, string(member.ID), now) {
		return ErrRateLimited
	}
	request := CredentialCode{
		ID: string(domain.NewID()), TeamID: member.TeamID, MemberID: member.ID, Purpose: purpose,
		Hash: hashCredentialCode(purpose, code), NewEmail: newEmail,
		ExpiresAt: now.Add(credentialCodeLifetime), CreatedAt: now,
	}
	if err := s.repository.CreateCredentialCode(ctx, &request); err != nil {
		return fmt.Errorf("store credential code: %w", err)
	}
	path := map[CredentialPurpose]string{
		CredentialActivation: "activate",
		CredentialRecovery:   "recover",
		CredentialTransfer:   "transfer",
	}[purpose]
	if path == "" {
		return ErrPasswordAuthUnavailable
	}
	link := strings.TrimRight(baseURL, "/") + "/" + path + "/" + request.ID
	if err := s.mailer.EnqueueCredentialCode(ctx, member.ID, recipient, link, code, purpose); err != nil {
		return fmt.Errorf("enqueue credential email: %w", redactedRecipientError{err: err, recipient: recipient})
	}
	return nil
}

func (s PasswordAuthService) Activate(ctx context.Context, id, code, password string) (PasswordAccount, error) {
	return s.redeem(ctx, id, CredentialActivation, code, password)
}

func (s PasswordAuthService) Recover(ctx context.Context, id, code, password string) (PasswordAccount, error) {
	return s.redeem(ctx, id, CredentialRecovery, code, password)
}

func (s PasswordAuthService) ConfirmEmailTransfer(ctx context.Context, id, code, currentPassword, ip string) (PasswordAccount, error) {
	request, err := s.repository.FindCredentialCode(ctx, id, CredentialTransfer)
	if err != nil {
		return PasswordAccount{}, ErrCredentialCodeInvalid
	}
	account, err := s.repository.FindPasswordAccountByID(ctx, request.TeamID, request.MemberID)
	if err != nil || account.EmailConfirmedAt == "" || !s.hasher.Verify(account.PasswordHash, currentPassword) {
		key := hashToken("email-transfer|" + string(request.MemberID))
		if !s.limiter.Allow(key, ip, s.now()) {
			return PasswordAccount{}, ErrRateLimited
		}
		return PasswordAccount{}, ErrInvalidCredentials
	}
	if !s.now().Before(request.ExpiresAt) || request.Attempts >= int64(credentialCodeMaxTries) {
		return PasswordAccount{}, ErrCredentialCodeInvalid
	}
	if !hmac.Equal([]byte(request.Hash), []byte(hashCredentialCode(CredentialTransfer, code))) {
		_, err := s.repository.RedeemCredentialCode(ctx, id, CredentialTransfer, hashCredentialCode(CredentialTransfer, code), s.now().UTC(), "")
		if errors.Is(err, ErrCredentialCodeExhausted) {
			return PasswordAccount{}, err
		}
		return PasswordAccount{}, ErrCredentialCodeInvalid
	}
	return s.repository.RedeemCredentialCode(ctx, id, CredentialTransfer, request.Hash, s.now().UTC(), "")
}

func (s PasswordAuthService) redeem(ctx context.Context, id string, purpose CredentialPurpose, code, password string) (PasswordAccount, error) {
	request, err := s.repository.FindCredentialCode(ctx, id, purpose)
	if err != nil || !s.now().Before(request.ExpiresAt) || request.Attempts >= int64(credentialCodeMaxTries) {
		return PasswordAccount{}, ErrCredentialCodeInvalid
	}
	suppliedHash := hashCredentialCode(purpose, code)
	if !hmac.Equal([]byte(request.Hash), []byte(suppliedHash)) {
		_, redeemErr := s.repository.RedeemCredentialCode(ctx, id, purpose, suppliedHash, s.now().UTC(), "")
		if errors.Is(redeemErr, ErrCredentialCodeExhausted) {
			return PasswordAccount{}, redeemErr
		}
		return PasswordAccount{}, ErrCredentialCodeInvalid
	}
	if len(password) < 12 || len(password) > 1024 {
		return PasswordAccount{}, ErrPasswordRequired
	}
	hash, err := s.hasher.Hash(password)
	if err != nil {
		return PasswordAccount{}, fmt.Errorf("hash account password: %w", err)
	}
	account, err := s.repository.RedeemCredentialCode(ctx, id, purpose, hashCredentialCode(purpose, code), s.now().UTC(), hash)
	if err != nil {
		return PasswordAccount{}, err
	}
	return account, nil
}

func (s PasswordAuthService) CleanupExpired(ctx context.Context) error {
	if err := s.repository.DeleteExpiredCredentialCodes(ctx, s.now().UTC()); err != nil {
		return fmt.Errorf("delete expired credential codes: %w", err)
	}
	return nil
}

func randomCredentialCode() (string, error) {
	bytes := make([]byte, 8)
	if _, err := rand.Read(bytes); err != nil {
		return "", fmt.Errorf("read credential code entropy: %w", err)
	}
	return strings.TrimRight(base32.StdEncoding.WithPadding(base32.NoPadding).EncodeToString(bytes), "="), nil
}

func hashCredentialCode(purpose CredentialPurpose, code string) string {
	digest := sha256.Sum256([]byte(string(purpose) + "|" + strings.ToUpper(strings.TrimSpace(code))))
	return hex.EncodeToString(digest[:])
}
