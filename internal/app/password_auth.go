package app

import (
	"context"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base32"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/fpawel/kudoretro/internal/domain"
)

const (
	credentialCodeLifetime = 24 * time.Hour
	credentialCodeMaxTries = 5
	emailChangeLifetime    = time.Hour
)

type CredentialPurpose string

const (
	CredentialActivation CredentialPurpose = "activation"
	CredentialRecovery   CredentialPurpose = "recovery"
)

type PasswordAccount struct {
	AccountID        domain.ID
	Email            string
	PasswordHash     string
	EmailConfirmedAt string
	AuthVersion      int64
	Language         string
	KeySalt          []byte
	PersonalKey      PersonalKey
	Memberships      []Member
}

type CredentialCode struct {
	ID        string
	AccountID domain.ID
	Purpose   CredentialPurpose
	Hash      string
	ExpiresAt time.Time
	CreatedAt time.Time
	Attempts  int64
}

type EmailChangeRequest struct {
	AccountID domain.ID
	OldEmail  string
	NewEmail  string
	TokenHash string
	ExpiresAt time.Time
	CreatedAt time.Time
}

type EmailChangeResult struct {
	Account  PasswordAccount
	OldEmail string
	NewEmail string
}

type EmailChangePreview struct {
	MaskedEmail string
}

type PasswordAuthRepository interface {
	CreatePasswordAuthTeam(context.Context, *Team, *Member) (PasswordAccount, error)
	ConfigureDemoPasswordTeam(context.Context, domain.ID, domain.ID, string, time.Time) error
	FindPasswordAccountByEmail(context.Context, string) (PasswordAccount, error)
	FindPasswordAccountByID(context.Context, domain.ID) (PasswordAccount, error)
	FindPasswordAccountByMembership(context.Context, domain.ID, domain.ID) (PasswordAccount, error)
	FindActiveAccountMembership(context.Context, domain.ID, domain.ID, domain.ID) (Member, error)
	ListActiveAccountMemberships(context.Context, domain.ID) ([]Member, error)
	SetAccountLanguage(context.Context, domain.ID, string) error
	CreateCredentialCode(context.Context, *CredentialCode) error
	FindCredentialCode(context.Context, string, CredentialPurpose) (CredentialCode, error)
	FindCredentialCodeByEmail(context.Context, string, CredentialPurpose) (CredentialCode, error)
	RedeemCredentialCode(context.Context, string, CredentialPurpose, string, time.Time, string, []byte) (PasswordAccount, error)
	DeleteExpiredCredentialCodes(context.Context, time.Time) error
	AccountEmailExists(context.Context, string) (bool, error)
	CreateEmailChangeRequest(context.Context, *EmailChangeRequest) error
	FindEmailChangeRequest(context.Context, string) (EmailChangeRequest, error)
	CompleteEmailChange(context.Context, string, time.Time) (EmailChangeResult, error)
}

type CredentialMailer interface {
	Enabled() bool
	EnqueueCredentialCode(context.Context, domain.ID, string, string, string, CredentialPurpose, string) error
	EnqueueEmailChange(context.Context, domain.ID, string, string, string) error
	EnqueueEmailChangedNotice(context.Context, domain.ID, string, string, string) error
}

type DisabledMailer struct{}

func (DisabledMailer) Enabled() bool { return false }

func (DisabledMailer) EnqueueCredentialCode(context.Context, domain.ID, string, string, string, CredentialPurpose, string) error {
	return errEmailDeliveryDisabled
}

func (DisabledMailer) EnqueueEmailChange(context.Context, domain.ID, string, string, string) error {
	return errEmailDeliveryDisabled
}

func (DisabledMailer) EnqueueEmailChangedNotice(context.Context, domain.ID, string, string, string) error {
	return errEmailDeliveryDisabled
}

type PasswordAuthService struct {
	repository PasswordAuthRepository
	hasher     PasswordHasher
	mailer     CredentialMailer
	limiter    *LoginRateLimiter
	now        func() time.Time
	dummyHash  string
}

type redactedRecipientError struct {
	err       error
	recipient string
}

func (e redactedRecipientError) Error() string { return redactRecipient(e.err.Error(), e.recipient) }
func (e redactedRecipientError) Unwrap() error { return e.err }

func NewPasswordAuthService(repository PasswordAuthRepository, hasher PasswordHasher, mailer CredentialMailer, limiter *LoginRateLimiter, now func() time.Time) *PasswordAuthService {
	if mailer == nil || hasher == nil || limiter == nil || now == nil {
		panic("app: password auth dependencies are required")
	}
	dummyHash, err := hasher.Hash("kudoretro-invalid-login-dummy-password")
	if err != nil {
		panic("app: failed to create dummy authentication hash")
	}
	return &PasswordAuthService{repository: repository, hasher: hasher, mailer: mailer, limiter: limiter, now: now, dummyHash: dummyHash}
}

func (s *PasswordAuthService) Authenticate(ctx context.Context, email, password, ip string) (PasswordAccount, error) {
	now := s.now()
	email = NormalizeEmail(email)
	key := hashToken(email)
	if !s.limiter.Allow(key, ip, now) {
		return PasswordAccount{}, ErrRateLimited
	}
	account, err := s.repository.FindPasswordAccountByEmail(ctx, email)
	if errors.Is(err, ErrNotFound) {
		s.hasher.Verify(s.dummyHash, password)
		return PasswordAccount{}, ErrInvalidCredentials
	}
	if err != nil {
		return PasswordAccount{}, fmt.Errorf("find account for authentication: %w", err)
	}
	if account.PasswordHash == "" || account.EmailConfirmedAt == "" {
		s.hasher.Verify(s.dummyHash, password)
		return PasswordAccount{}, ErrInvalidCredentials
	}
	if !s.hasher.Verify(account.PasswordHash, password) {
		return PasswordAccount{}, ErrInvalidCredentials
	}
	account.PersonalKey, err = s.hasher.DerivePersonalKey(password, account.KeySalt)
	if err != nil {
		return PasswordAccount{}, fmt.Errorf("derive personal key after authentication: %w", err)
	}
	account.Memberships, err = s.repository.ListActiveAccountMemberships(ctx, account.AccountID)
	if err != nil {
		return PasswordAccount{}, fmt.Errorf("list memberships after account authentication: %w", err)
	}
	if len(account.Memberships) == 0 {
		return PasswordAccount{}, ErrInvalidCredentials
	}
	return account, nil
}

func (s *PasswordAuthService) ValidateSession(ctx context.Context, accountID, teamID, memberID domain.ID, version int64) (Member, error) {
	member, err := s.repository.FindActiveAccountMembership(ctx, accountID, teamID, memberID)
	if err != nil || member.AuthVersion != version {
		return Member{}, ErrNotFound
	}
	return member, nil
}

func (s *PasswordAuthService) ValidateAccountSession(ctx context.Context, accountID domain.ID, version int64) (PasswordAccount, error) {
	account, err := s.repository.FindPasswordAccountByID(ctx, accountID)
	if err != nil || account.PasswordHash == "" || account.EmailConfirmedAt == "" || account.AuthVersion != version {
		return PasswordAccount{}, ErrNotFound
	}
	account.Memberships, err = s.repository.ListActiveAccountMemberships(ctx, accountID)
	if err != nil {
		return PasswordAccount{}, fmt.Errorf("list memberships for account session: %w", err)
	}
	return account, nil
}

func (s *PasswordAuthService) ActiveMemberships(ctx context.Context, accountID domain.ID) ([]Member, error) {
	memberships, err := s.repository.ListActiveAccountMemberships(ctx, accountID)
	if err != nil {
		return nil, fmt.Errorf("list active account memberships: %w", err)
	}
	return memberships, nil
}

func (s *PasswordAuthService) SetLanguage(ctx context.Context, accountID domain.ID, language string) error {
	if language != "ru" && language != "en" {
		return ErrInvalidCredentials
	}
	return s.repository.SetAccountLanguage(ctx, accountID, language)
}

func (s *PasswordAuthService) CreateActivation(ctx context.Context, member *Member, baseURL string) error {
	account, err := s.repository.FindPasswordAccountByMembership(ctx, member.TeamID, member.ID)
	if err != nil {
		return fmt.Errorf("load member before activation: %w", err)
	}
	if account.PasswordHash != "" || account.EmailConfirmedAt != "" {
		return ErrPasswordAuthUnavailable
	}
	language := account.Language
	if language == "" {
		memberships, membershipErr := s.repository.ListActiveAccountMemberships(ctx, account.AccountID)
		if membershipErr != nil {
			return fmt.Errorf("load team language before activation: %w", membershipErr)
		}
		for index := range memberships {
			membership := &memberships[index]
			if membership.TeamID == member.TeamID {
				language = membership.TeamLanguage
				break
			}
		}
	}
	_, err = s.createCode(ctx, account.AccountID, account.Email, baseURL, CredentialActivation, false, language)
	return err
}

func (s *PasswordAuthService) CreateFirstAdmin(ctx context.Context, teamName, displayName, email, baseURL string) (Team, Member, string, error) {
	return s.CreateFirstAdminWithLanguage(ctx, teamName, displayName, email, baseURL, "ru")
}

func (s *PasswordAuthService) CreateFirstAdminWithLanguage(ctx context.Context, teamName, displayName, email, baseURL, language string) (Team, Member, string, error) {
	teamName = strings.TrimSpace(teamName)
	displayName = strings.TrimSpace(displayName)
	email = NormalizeEmail(email)
	if teamName == "" || utf8.RuneCountInString(teamName) > MaxTeamNameRunes {
		return Team{}, Member{}, "", errInvalidTeamName
	}
	if displayName == "" || utf8.RuneCountInString(displayName) > MaxMemberNameRunes {
		return Team{}, Member{}, "", ErrInvalidDisplayName
	}
	if !ValidEmail(email) {
		return Team{}, Member{}, "", ErrInvalidEmail
	}
	now := s.now().UTC()
	if language != "ru" && language != "en" {
		language = "ru"
	}
	team := Team{ID: domain.NewID(), Name: teamName, Language: language, CreatedAt: now}
	member := Member{ID: domain.NewID(), TeamID: team.ID, AccountID: domain.NewID(), DisplayName: displayName, Email: email, IsAdmin: true}
	account, err := s.repository.CreatePasswordAuthTeam(ctx, &team, &member)
	if err != nil {
		return Team{}, Member{}, "", fmt.Errorf("create team and first administrator: %w", err)
	}
	if account.PasswordHash == "" || account.EmailConfirmedAt == "" {
		code, codeErr := s.createCode(ctx, account.AccountID, account.Email, baseURL, CredentialActivation, true, language)
		if codeErr != nil {
			return team, member, "", fmt.Errorf("create first administrator activation code: %w", codeErr)
		}
		return team, member, code, nil
	}
	return team, member, "", nil
}

// ConfigureDemoTeamCredentials устанавливает известный пароль в локальной демо-команде.
func (s *PasswordAuthService) ConfigureDemoTeamCredentials(ctx context.Context, teamID, adminMemberID domain.ID, password string) error {
	hash, err := s.hasher.Hash(password)
	if err != nil {
		return fmt.Errorf("hash demo team password: %w", err)
	}
	if err := s.repository.ConfigureDemoPasswordTeam(ctx, teamID, adminMemberID, hash, s.now().UTC()); err != nil {
		return fmt.Errorf("configure demo password accounts: %w", err)
	}
	return nil
}

func (s *PasswordAuthService) RequestRecovery(ctx context.Context, email, ip, baseURL string) error {
	if !s.mailer.Enabled() {
		return nil
	}
	now := s.now()
	email = NormalizeEmail(email)
	key := hashToken("recovery|" + email)
	if !s.limiter.Allow(key, ip, now) {
		return nil
	}
	account, err := s.repository.FindPasswordAccountByEmail(ctx, email)
	if errors.Is(err, ErrNotFound) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("find account for password recovery: %w", err)
	}
	if account.PasswordHash == "" || account.EmailConfirmedAt == "" || !ValidEmail(account.Email) {
		return nil
	}
	memberships, err := s.repository.ListActiveAccountMemberships(ctx, account.AccountID)
	if err != nil {
		return fmt.Errorf("list memberships before recovery: %w", err)
	}
	if len(memberships) == 0 {
		return nil
	}
	language := account.Language
	if language == "" && len(memberships) > 0 {
		language = memberships[0].TeamLanguage
	}
	_, err = s.createCode(ctx, account.AccountID, account.Email, baseURL, CredentialRecovery, false, language)
	return err
}

func (s *PasswordAuthService) RequestEmailChange(ctx context.Context, accountID domain.ID, newEmail, password, ip, baseURL string) error {
	newEmail = NormalizeEmail(newEmail)
	if !ValidEmail(newEmail) {
		return ErrInvalidEmail
	}
	if !s.mailer.Enabled() {
		return errEmailDeliveryDisabled
	}
	now := s.now().UTC()
	if !s.limiter.Allow(hashToken("email-change|"+string(accountID)), ip, now) {
		return ErrRateLimited
	}
	account, err := s.repository.FindPasswordAccountByID(ctx, accountID)
	if err != nil {
		return fmt.Errorf("load account for email change: %w", err)
	}
	if account.PasswordHash == "" || account.EmailConfirmedAt == "" || !s.hasher.Verify(account.PasswordHash, password) {
		return ErrInvalidCredentials
	}
	if newEmail == account.Email {
		return ErrEmailAlreadyInUse
	}
	exists, err := s.repository.AccountEmailExists(ctx, newEmail)
	if err != nil {
		return fmt.Errorf("check email for account change: %w", err)
	}
	if exists {
		return ErrEmailAlreadyInUse
	}
	tokenBytes := make([]byte, 32)
	if _, err := rand.Read(tokenBytes); err != nil {
		return fmt.Errorf("generate email change token: %w", err)
	}
	token := base64.RawURLEncoding.EncodeToString(tokenBytes)
	request := EmailChangeRequest{
		AccountID: accountID, OldEmail: account.Email, NewEmail: newEmail,
		TokenHash: hashToken("email-change|" + token), ExpiresAt: now.Add(emailChangeLifetime), CreatedAt: now,
	}
	if err := s.repository.CreateEmailChangeRequest(ctx, &request); err != nil {
		return fmt.Errorf("store email change request: %w", err)
	}
	link := strings.TrimRight(baseURL, "/") + "/profile/email/confirm?token=" + token
	language := account.Language
	if language == "" {
		memberships, membershipErr := s.repository.ListActiveAccountMemberships(ctx, accountID)
		if membershipErr != nil {
			return fmt.Errorf("load account language for email change: %w", membershipErr)
		}
		if len(memberships) > 0 {
			language = memberships[0].TeamLanguage
		}
	}
	if err := s.mailer.EnqueueEmailChange(ctx, accountID, newEmail, link, language); err != nil {
		return fmt.Errorf("enqueue email change confirmation: %w", redactedRecipientError{err: err, recipient: newEmail})
	}
	return nil
}

func (s *PasswordAuthService) ConfirmEmailChange(ctx context.Context, token string) (EmailChangeResult, error) {
	if token == "" {
		return EmailChangeResult{}, ErrEmailChangeLinkInvalid
	}
	result, err := s.repository.CompleteEmailChange(ctx, hashToken("email-change|"+token), s.now().UTC())
	if err != nil {
		return EmailChangeResult{}, err
	}
	language := result.Account.Language
	if language == "" {
		memberships, membershipErr := s.repository.ListActiveAccountMemberships(ctx, result.Account.AccountID)
		if membershipErr != nil {
			return result, fmt.Errorf("load account language for email change notice: %w", membershipErr)
		}
		if len(memberships) > 0 {
			language = memberships[0].TeamLanguage
		}
	}
	if err := s.mailer.EnqueueEmailChangedNotice(ctx, result.Account.AccountID, result.OldEmail, result.NewEmail, language); err != nil {
		return result, fmt.Errorf("enqueue old email change notice: %w", redactedRecipientError{err: err, recipient: result.OldEmail})
	}
	return result, nil
}

func (s *PasswordAuthService) PreviewEmailChange(ctx context.Context, token string) (EmailChangePreview, error) {
	if token == "" {
		return EmailChangePreview{}, ErrEmailChangeLinkInvalid
	}
	request, err := s.repository.FindEmailChangeRequest(ctx, hashToken("email-change|"+token))
	if err != nil {
		return EmailChangePreview{}, err
	}
	if !s.now().UTC().Before(request.ExpiresAt) {
		return EmailChangePreview{}, ErrEmailChangeLinkInvalid
	}
	exists, err := s.repository.AccountEmailExists(ctx, request.NewEmail)
	if err != nil {
		return EmailChangePreview{}, fmt.Errorf("check requested email: %w", err)
	}
	if exists {
		return EmailChangePreview{MaskedEmail: MaskEmail(request.NewEmail)}, ErrEmailAlreadyInUse
	}
	return EmailChangePreview{MaskedEmail: MaskEmail(request.NewEmail)}, nil
}

// MaskEmail скрывает локальную часть адреса для подтверждений и уведомлений.
func MaskEmail(email string) string {
	local, domainPart, ok := strings.Cut(email, "@")
	if !ok || local == "" {
		return "***"
	}
	first, size := utf8.DecodeRuneInString(local)
	if size == len(local) {
		return "*@" + domainPart
	}
	return string(first) + "***@" + domainPart
}

func (s *PasswordAuthService) createCode(ctx context.Context, accountID domain.ID, recipient, baseURL string, purpose CredentialPurpose, allowNoMailer bool, language string) (string, error) {
	if !s.mailer.Enabled() && !allowNoMailer {
		return "", errEmailDeliveryDisabled
	}
	code, err := randomCredentialCode()
	if err != nil {
		return "", fmt.Errorf("generate credential code: %w", err)
	}
	now := s.now().UTC()
	requestKey := hashToken("credential-request|" + string(purpose) + "|" + string(accountID))
	if !s.limiter.Allow(requestKey, string(accountID), now) {
		return "", ErrRateLimited
	}
	request := CredentialCode{ID: string(domain.NewID()), AccountID: accountID, Purpose: purpose, Hash: hashCredentialCode(purpose, code), ExpiresAt: now.Add(credentialCodeLifetime), CreatedAt: now}
	if err := s.repository.CreateCredentialCode(ctx, &request); err != nil {
		return "", fmt.Errorf("store credential code: %w", err)
	}
	if !s.mailer.Enabled() {
		return code, nil
	}
	path := map[CredentialPurpose]string{CredentialActivation: "activate", CredentialRecovery: "password/recover"}[purpose]
	link := strings.TrimRight(baseURL, "/") + "/" + path + "?request=" + request.ID
	if language != "en" {
		language = "ru"
	}
	if err := s.mailer.EnqueueCredentialCode(ctx, accountID, recipient, link, code, purpose, language); err != nil {
		return "", fmt.Errorf("enqueue credential email: %w", redactedRecipientError{err: err, recipient: recipient})
	}
	return code, nil
}

func (s *PasswordAuthService) Activate(ctx context.Context, id, code, password string) (PasswordAccount, error) {
	return s.redeem(ctx, id, CredentialActivation, code, password)
}

func (s *PasswordAuthService) Recover(ctx context.Context, id, code, password string) (PasswordAccount, error) {
	return s.redeem(ctx, id, CredentialRecovery, code, password)
}

func (s *PasswordAuthService) RedeemByIdentity(ctx context.Context, email, ip string, purpose CredentialPurpose, code, password string) (PasswordAccount, error) {
	now := s.now()
	email = NormalizeEmail(email)
	key := hashToken(email)
	if !s.limiter.Allow(key, ip, now) {
		return PasswordAccount{}, ErrRateLimited
	}
	_, err := s.repository.FindPasswordAccountByEmail(ctx, email)
	if errors.Is(err, ErrNotFound) {
		return PasswordAccount{}, ErrCredentialCodeInvalid
	}
	if err != nil {
		return PasswordAccount{}, fmt.Errorf("find account for credential redemption: %w", err)
	}
	request, err := s.repository.FindCredentialCodeByEmail(ctx, email, purpose)
	if err != nil {
		if errors.Is(err, ErrCredentialCodeInvalid) {
			return PasswordAccount{}, ErrCredentialCodeInvalid
		}
		return PasswordAccount{}, fmt.Errorf("find account credential code: %w", err)
	}
	return s.redeem(ctx, request.ID, purpose, code, password)
}

func (s *PasswordAuthService) redeem(ctx context.Context, id string, purpose CredentialPurpose, code, password string) (PasswordAccount, error) {
	request, err := s.repository.FindCredentialCode(ctx, id, purpose)
	if err != nil {
		if errors.Is(err, ErrCredentialCodeInvalid) {
			return PasswordAccount{}, ErrCredentialCodeInvalid
		}
		return PasswordAccount{}, fmt.Errorf("load credential code for redemption: %w", err)
	}
	if !s.now().Before(request.ExpiresAt) || request.Attempts >= int64(credentialCodeMaxTries) {
		return PasswordAccount{}, ErrCredentialCodeInvalid
	}
	suppliedHash := hashCredentialCode(purpose, code)
	if !hmac.Equal([]byte(request.Hash), []byte(suppliedHash)) {
		_, redeemErr := s.repository.RedeemCredentialCode(ctx, id, purpose, suppliedHash, s.now().UTC(), "", nil)
		if errors.Is(redeemErr, ErrCredentialCodeInvalid) || errors.Is(redeemErr, ErrCredentialCodeExhausted) {
			return PasswordAccount{}, redeemErr
		}
		if redeemErr != nil {
			return PasswordAccount{}, fmt.Errorf("record invalid credential code attempt: %w", redeemErr)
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
	requestAccount, err := s.repository.FindPasswordAccountByID(ctx, request.AccountID)
	if err != nil {
		return PasswordAccount{}, fmt.Errorf("load account before credential redemption: %w", err)
	}
	keySalt := requestAccount.KeySalt
	if purpose == CredentialRecovery {
		keySalt = make([]byte, 32)
		if _, saltErr := rand.Read(keySalt); saltErr != nil {
			return PasswordAccount{}, fmt.Errorf("generate replacement account key salt: %w", saltErr)
		}
	}
	personalKey, err := s.hasher.DerivePersonalKey(password, keySalt)
	if err != nil {
		return PasswordAccount{}, fmt.Errorf("derive personal key after credential redemption: %w", err)
	}
	account, err := s.repository.RedeemCredentialCode(ctx, id, purpose, suppliedHash, s.now().UTC(), hash, keySalt)
	if err != nil {
		return PasswordAccount{}, err
	}
	account.PersonalKey = personalKey
	return account, nil
}

func (s *PasswordAuthService) CleanupExpired(ctx context.Context) error {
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
