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
	credentialCodeLifetime = 24 * time.Hour
	credentialCodeMaxTries = 5
)

type CredentialPurpose string

const (
	CredentialActivation CredentialPurpose = "activation"
	CredentialRecovery   CredentialPurpose = "recovery"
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
	ExpiresAt time.Time
	CreatedAt time.Time
	Attempts  int64
}

type PasswordAuthRepository interface {
	CreatePasswordAuthTeam(context.Context, *Team, *Member) error
	ConfigureDemoPasswordTeam(context.Context, domain.ID, domain.ID, string, time.Time) error
	FindTeamByName(context.Context, string) (Team, error)
	FindPasswordAccount(context.Context, string, string) (PasswordAccount, error)
	FindPasswordAccountByID(context.Context, domain.ID, domain.ID) (PasswordAccount, error)
	CreateCredentialCode(context.Context, *CredentialCode) error
	FindCredentialCode(context.Context, string, CredentialPurpose) (CredentialCode, error)
	FindCredentialCodeByMember(context.Context, domain.ID, domain.ID, CredentialPurpose) (CredentialCode, error)
	RedeemCredentialCode(context.Context, string, CredentialPurpose, string, time.Time, string) (PasswordAccount, error)
	DeleteExpiredCredentialCodes(context.Context, time.Time) error
}

type CredentialMailer interface {
	Enabled() bool
	EnqueueCredentialCode(context.Context, domain.ID, string, string, string, CredentialPurpose) error
}

type DisabledMailer struct{}

func (DisabledMailer) Enabled() bool { return false }

func (DisabledMailer) EnqueueCredentialCode(context.Context, domain.ID, string, string, string, CredentialPurpose) error {
	return errEmailDeliveryDisabled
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

func (e redactedRecipientError) Error() string { return redactRecipient(e.err.Error(), e.recipient) }
func (e redactedRecipientError) Unwrap() error { return e.err }

func NewPasswordAuthService(repository PasswordAuthRepository, hasher PasswordHasher, mailer CredentialMailer, limiter *LoginRateLimiter, now func() time.Time) PasswordAuthService {
	if mailer == nil || hasher == nil || limiter == nil || now == nil {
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
	_, err = s.createCode(ctx, member, member.Email, baseURL, CredentialActivation, false)
	return err
}

func (s PasswordAuthService) CreateFirstAdmin(ctx context.Context, teamName, displayName, email, baseURL string) (Team, Member, string, error) {
	teamName = strings.TrimSpace(teamName)
	displayName = strings.TrimSpace(displayName)
	email = NormalizeEmail(email)
	if teamName == "" || len([]rune(teamName)) > 100 {
		return Team{}, Member{}, "", errInvalidTeamName
	}
	if displayName == "" || len([]rune(displayName)) > 100 {
		return Team{}, Member{}, "", ErrInvalidDisplayName
	}
	if !ValidEmail(email) {
		return Team{}, Member{}, "", ErrInvalidEmail
	}
	now := s.now().UTC()
	team := Team{ID: domain.NewID(), Name: teamName, CreatedAt: now}
	member := Member{ID: domain.NewID(), TeamID: team.ID, DisplayName: displayName, Email: email, IsAdmin: true}
	if err := s.repository.CreatePasswordAuthTeam(ctx, &team, &member); err != nil {
		return Team{}, Member{}, "", fmt.Errorf("create team and first administrator: %w", err)
	}
	code, err := s.createCode(ctx, &member, member.Email, baseURL, CredentialActivation, true)
	if err != nil {
		return team, member, "", fmt.Errorf("create first administrator activation code: %w", err)
	}
	return team, member, code, nil
}

// ConfigureDemoTeamCredentials устанавливает известный пароль в локальной демо-команде.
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
	if !s.mailer.Enabled() {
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
	_, err = s.createCode(ctx, &account.Member, account.Email, baseURL, CredentialRecovery, false)
	return err
}

func (s PasswordAuthService) createCode(ctx context.Context, member *Member, recipient, baseURL string, purpose CredentialPurpose, allowNoMailer bool) (string, error) {
	if !s.mailer.Enabled() && !allowNoMailer {
		return "", errEmailDeliveryDisabled
	}
	code, err := randomCredentialCode()
	if err != nil {
		return "", fmt.Errorf("generate credential code: %w", err)
	}
	now := s.now().UTC()
	requestKey := hashToken("credential-request|" + string(purpose) + "|" + string(member.ID))
	if !s.limiter.Allow(requestKey, string(member.ID), now) {
		return "", ErrRateLimited
	}
	request := CredentialCode{ID: string(domain.NewID()), TeamID: member.TeamID, MemberID: member.ID, Purpose: purpose, Hash: hashCredentialCode(purpose, code), ExpiresAt: now.Add(credentialCodeLifetime), CreatedAt: now}
	if err := s.repository.CreateCredentialCode(ctx, &request); err != nil {
		return "", fmt.Errorf("store credential code: %w", err)
	}
	if !s.mailer.Enabled() {
		return code, nil
	}
	path := map[CredentialPurpose]string{CredentialActivation: "activate", CredentialRecovery: "password/recover"}[purpose]
	link := strings.TrimRight(baseURL, "/") + "/" + path + "?request=" + request.ID
	if err := s.mailer.EnqueueCredentialCode(ctx, member.ID, recipient, link, code, purpose); err != nil {
		return "", fmt.Errorf("enqueue credential email: %w", redactedRecipientError{err: err, recipient: recipient})
	}
	return code, nil
}

func (s PasswordAuthService) Activate(ctx context.Context, id, code, password string) (PasswordAccount, error) {
	return s.redeem(ctx, id, CredentialActivation, code, password)
}

func (s PasswordAuthService) Recover(ctx context.Context, id, code, password string) (PasswordAccount, error) {
	return s.redeem(ctx, id, CredentialRecovery, code, password)
}

func (s PasswordAuthService) RedeemByIdentity(ctx context.Context, teamName, email, ip string, purpose CredentialPurpose, code, password string) (PasswordAccount, error) {
	now := s.now()
	key := hashToken(strings.ToLower(strings.TrimSpace(teamName)) + "|" + NormalizeEmail(email))
	if !s.limiter.Allow(key, ip, now) {
		return PasswordAccount{}, ErrCredentialCodeInvalid
	}
	account, err := s.repository.FindPasswordAccount(ctx, strings.TrimSpace(teamName), NormalizeEmail(email))
	if errors.Is(err, ErrNotFound) {
		return PasswordAccount{}, ErrCredentialCodeInvalid
	}
	if err != nil {
		return PasswordAccount{}, fmt.Errorf("find account for credential redemption: %w", err)
	}
	request, err := s.repository.FindCredentialCodeByMember(ctx, account.TeamID, account.ID, purpose)
	if err != nil {
		return PasswordAccount{}, ErrCredentialCodeInvalid
	}
	return s.redeem(ctx, request.ID, purpose, code, password)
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
	if err = validatePassword(password); err != nil {
		return PasswordAccount{}, err
	}
	hash, err := s.hasher.Hash(password)
	if err != nil {
		return PasswordAccount{}, fmt.Errorf("hash account password: %w", err)
	}
	return s.repository.RedeemCredentialCode(ctx, id, purpose, suppliedHash, s.now().UTC(), hash)
}

func (s PasswordAuthService) CleanupExpired(ctx context.Context) error {
	if err := s.repository.DeleteExpiredCredentialCodes(ctx, s.now().UTC()); err != nil {
		return fmt.Errorf("delete expired credential codes: %w", err)
	}
	return nil
}

func randomCredentialCode() (string, error) {
	value := make([]byte, 8)
	if _, err := rand.Read(value); err != nil {
		return "", fmt.Errorf("read credential code entropy: %w", err)
	}
	return strings.TrimRight(base32.StdEncoding.WithPadding(base32.NoPadding).EncodeToString(value), "="), nil
}

func hashCredentialCode(purpose CredentialPurpose, code string) string {
	digest := sha256.Sum256([]byte(string(purpose) + "|" + strings.ToUpper(strings.TrimSpace(code))))
	return hex.EncodeToString(digest[:])
}

func redactRecipient(message, recipient string) string {
	if recipient == "" {
		return message
	}
	message = strings.ReplaceAll(message, recipient, "[redacted]")
	message = strings.ReplaceAll(message, strings.ToLower(recipient), "[redacted]")
	return strings.ReplaceAll(message, strings.ToUpper(recipient), "[redacted]")
}
