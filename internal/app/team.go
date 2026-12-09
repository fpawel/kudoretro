package app

import (
	"context"
	"crypto/pbkdf2"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"log/slog"
	"net/mail"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/fpawel/kudoretro/internal/domain"
)

const passwordIterations = 600_000
const LoginTokenLifetime = 15 * time.Minute

const (
	emailJobLogin               = "login"
	emailJobChangeConfirmation  = "email-change-confirmation"
	emailJobChangedNotification = "email-changed-notification"
	emailJobCredentialCode      = "credential-code" // #nosec G101 -- это обозначение типа задачи почтовой очереди, не учетные данные.
)

type Team struct {
	ID                domain.ID
	Name              string
	AdminPasswordHash string
	AuthMode          AuthMode
	CreatedAt         time.Time
}

type AuthMode string

const (
	AuthModeLegacy   AuthMode = "legacy"
	AuthModePassword AuthMode = "password"
)

// PasswordHasher создаёт и проверяет хэши паролей.
type PasswordHasher interface {
	Hash(password string) (string, error)
	Verify(encoded, password string) bool
}

// PBKDF2PasswordHasher использует PBKDF2 с фиксированной стоимостью для новых хэшей.
type PBKDF2PasswordHasher struct{}

// NewPBKDF2PasswordHasher создаёт боевой хешер паролей.
func NewPBKDF2PasswordHasher() PBKDF2PasswordHasher {
	return PBKDF2PasswordHasher{}
}

// Hash создаёт хэш пароля с солью и итерациями этого хешера.
func (PBKDF2PasswordHasher) Hash(password string) (string, error) {
	salt := make([]byte, 16)
	if _, err := rand.Read(salt); err != nil {
		return "", fmt.Errorf("generate password salt: %w", err)
	}
	key, err := pbkdf2.Key(sha256.New, password, salt, passwordIterations, 32)
	if err != nil {
		return "", fmt.Errorf("derive password hash: %w", err)
	}
	return fmt.Sprintf("pbkdf2-sha256$%d$%s$%s", passwordIterations, base64.RawStdEncoding.EncodeToString(salt), base64.RawStdEncoding.EncodeToString(key)), nil
}

// Verify проверяет пароль, используя число итераций из сохранённого хэша.
func (PBKDF2PasswordHasher) Verify(encoded, password string) bool {
	parts := strings.Split(encoded, "$")
	if len(parts) != 4 || parts[0] != "pbkdf2-sha256" {
		return false
	}
	iterations, err := strconv.Atoi(parts[1])
	if err != nil || iterations < 1 || iterations > 2_000_000 {
		return false
	}
	salt, err := base64.RawStdEncoding.DecodeString(parts[2])
	if err != nil || len(salt) < 16 {
		return false
	}
	want, err := base64.RawStdEncoding.DecodeString(parts[3])
	if err != nil || len(want) != 32 {
		return false
	}
	got, err := pbkdf2.Key(sha256.New, password, salt, iterations, len(want))
	return err == nil && subtle.ConstantTimeCompare(got, want) == 1
}

type Member struct {
	ID              domain.ID
	TeamID          domain.ID
	DisplayName     string
	Email           string
	AvatarColor     string
	Position        int
	ArchivedAt      *time.Time
	AvatarUpdatedAt *time.Time
	IsAdmin         bool
	AuthVersion     int64
}

type TeamRepository interface {
	CreateTeam(context.Context, *Team) error
	FindTeamByName(context.Context, string) (Team, error)
	FindTeamByID(context.Context, domain.ID) (Team, error)
	UpdateAdminPassword(context.Context, domain.ID, string) error
	ListMembers(context.Context, domain.ID) ([]Member, error)
	MemberEmailExists(context.Context, domain.ID, string) (bool, error)
	CreateMember(context.Context, *Member) error
	UpdateMember(context.Context, domain.ID, domain.ID, string, string) error
	UpdateMemberName(context.Context, domain.ID, domain.ID, string) error
	RestoreMember(context.Context, domain.ID, domain.ID, string, string) error
	ArchiveMember(context.Context, domain.ID, domain.ID, time.Time) error
	FindActiveMember(context.Context, domain.ID, domain.ID) (Member, error)
	FindActiveMemberByEmail(context.Context, domain.ID, string) (Member, error)
	CreateLoginToken(context.Context, domain.ID, string, time.Time) error
	ConsumeLoginToken(context.Context, string, time.Time) (Member, error)
}

type TeamService struct {
	repository TeamRepository
	hasher     PasswordHasher
}

func NewTeamService(repository TeamRepository, hasher PasswordHasher) TeamService {
	if hasher == nil {
		panic("app: password hasher is required")
	}
	return TeamService{repository: repository, hasher: hasher}
}

func (s TeamService) CreateTeam(ctx context.Context, name string) (Team, string, error) {
	name = strings.TrimSpace(name)
	if name == "" || utf8.RuneCountInString(name) > 100 {
		return Team{}, "", errInvalidTeamName
	}
	password := randomToken()
	hash, err := s.hasher.Hash(password)
	if err != nil {
		return Team{}, "", err
	}
	team := Team{ID: domain.NewID(), Name: name, AdminPasswordHash: hash, CreatedAt: time.Now().UTC()}
	if err := s.repository.CreateTeam(ctx, &team); err != nil {
		return Team{}, "", fmt.Errorf("create team: %w", err)
	}
	return team, password, nil
}

func (s TeamService) ResetAdminPassword(ctx context.Context, teamName string) (string, error) {
	team, err := s.repository.FindTeamByName(ctx, strings.TrimSpace(teamName))
	if err != nil {
		return "", fmt.Errorf("find team to reset administrator password: %w", err)
	}
	if team.AuthMode == AuthModePassword {
		return "", ErrPasswordAuthUnavailable
	}
	password := randomToken()
	hash, err := s.hasher.Hash(password)
	if err != nil {
		return "", err
	}
	if err := s.repository.UpdateAdminPassword(ctx, team.ID, hash); err != nil {
		return "", fmt.Errorf("reset administrator password: %w", err)
	}
	return password, nil
}

func (s TeamService) ValidateAdminSession(ctx context.Context, teamID domain.ID, fingerprint string) error {
	team, err := s.repository.FindTeamByID(ctx, teamID)
	if err != nil || AdminPasswordFingerprint(team.AdminPasswordHash) != fingerprint {
		return ErrNotFound
	}
	return nil
}

func AdminPasswordFingerprint(encoded string) string {
	digest := sha256.Sum256([]byte(encoded))
	return base64.RawURLEncoding.EncodeToString(digest[:])
}

func (s TeamService) AuthenticateAdmin(ctx context.Context, teamName, password string) (Team, error) {
	team, err := s.repository.FindTeamByName(ctx, strings.TrimSpace(teamName))
	if err != nil {
		return Team{}, err
	}
	if team.AuthMode == AuthModePassword {
		return Team{}, ErrNotFound
	}
	if !s.hasher.Verify(team.AdminPasswordHash, password) {
		return Team{}, ErrNotFound
	}
	return team, nil
}

func (s TeamService) FindTeamByID(ctx context.Context, teamID domain.ID) (Team, error) {
	return s.repository.FindTeamByID(ctx, teamID)
}

func (s TeamService) FindTeamByName(ctx context.Context, name string) (Team, error) {
	return s.repository.FindTeamByName(ctx, strings.TrimSpace(name))
}

func (s TeamService) ListMembers(ctx context.Context, teamID domain.ID) ([]Member, error) {
	return s.repository.ListMembers(ctx, teamID)
}

func (s TeamService) AddMember(ctx context.Context, teamID domain.ID, displayName, email string) (Member, error) {
	var err error
	displayName, email, err = validateMemberDetails(displayName, email)
	if err != nil {
		return Member{}, err
	}
	if operationErr := s.ensureDisplayNameAvailable(ctx, teamID, domain.ID(""), displayName); operationErr != nil {
		return Member{}, operationErr
	}
	exists, err := s.repository.MemberEmailExists(ctx, teamID, email)
	if err != nil {
		return Member{}, fmt.Errorf("check duplicate member email: %w", err)
	}
	if exists {
		return Member{}, ErrDuplicateEmail
	}
	member := Member{ID: domain.NewID(), TeamID: teamID, DisplayName: displayName, Email: email}
	if err := s.repository.CreateMember(ctx, &member); err != nil {
		return Member{}, fmt.Errorf("add team member: %w", err)
	}
	return member, nil
}

func (s TeamService) ArchiveMember(ctx context.Context, teamID, memberID domain.ID) error {
	if err := s.repository.ArchiveMember(ctx, teamID, memberID, time.Now().UTC()); err != nil {
		return fmt.Errorf("archive team member: %w", err)
	}
	return nil
}

func (s TeamService) UpdateMember(ctx context.Context, teamID, memberID domain.ID, displayName, email string) error {
	displayName, email, err := validateMemberDetails(displayName, email)
	if err != nil {
		return err
	}
	if err := s.ensureDisplayNameAvailable(ctx, teamID, memberID, displayName); err != nil {
		return err
	}
	if err := s.repository.UpdateMember(ctx, teamID, memberID, displayName, email); err != nil {
		return fmt.Errorf("update team member: %w", err)
	}
	return nil
}

func (s TeamService) RestoreMember(ctx context.Context, teamID, memberID domain.ID, displayName, email string) error {
	displayName, email, err := validateMemberDetails(displayName, email)
	if err != nil {
		return err
	}
	if err := s.ensureDisplayNameAvailable(ctx, teamID, memberID, displayName); err != nil {
		return err
	}
	if err := s.repository.RestoreMember(ctx, teamID, memberID, displayName, email); err != nil {
		return fmt.Errorf("restore team member: %w", err)
	}
	return nil
}

func (s TeamService) UpdateMemberName(ctx context.Context, teamID, memberID domain.ID, displayName string) error {
	displayName = strings.TrimSpace(displayName)
	if displayName == "" || utf8.RuneCountInString(displayName) > 100 {
		return ErrInvalidDisplayName
	}
	if err := s.ensureDisplayNameAvailable(ctx, teamID, memberID, displayName); err != nil {
		return err
	}
	if err := s.repository.UpdateMemberName(ctx, teamID, memberID, displayName); err != nil {
		return fmt.Errorf("update team member name: %w", err)
	}
	return nil
}

func (s TeamService) MemberEmailExists(ctx context.Context, teamID domain.ID, email string) (bool, error) {
	return s.repository.MemberEmailExists(ctx, teamID, NormalizeEmail(email))
}

func (s TeamService) ensureDisplayNameAvailable(ctx context.Context, teamID, exceptID domain.ID, displayName string) error {
	members, err := s.repository.ListMembers(ctx, teamID)
	if err != nil {
		return fmt.Errorf("check duplicate member name: %w", err)
	}
	for _, member := range members {
		if member.ID != exceptID && member.ArchivedAt == nil && strings.EqualFold(strings.TrimSpace(member.DisplayName), displayName) {
			return ErrDisplayNameTaken
		}
	}
	return nil
}

func validateMemberDetails(displayName, email string) (normalizedName, normalizedEmail string, err error) {
	displayName = strings.TrimSpace(displayName)
	if displayName == "" || utf8.RuneCountInString(displayName) > 100 {
		return "", "", ErrInvalidDisplayName
	}
	email = NormalizeEmail(email)
	if !ValidEmail(email) {
		return "", "", ErrInvalidEmail
	}
	return displayName, email, nil
}

func (s TeamService) ValidateMemberSession(ctx context.Context, teamID, memberID domain.ID) (Member, error) {
	return s.repository.FindActiveMember(ctx, teamID, memberID)
}

type LoginMailer interface {
	Enabled() bool
	SendLoginLink(context.Context, string, string, string) error
	SendCredentialCode(context.Context, string, string, string, CredentialPurpose) error
	SendEmailChangeConfirmation(context.Context, string, string) error
	SendEmailChangedNotification(context.Context, string, string) error
}

type DisabledMailer struct{}

func (DisabledMailer) Enabled() bool { return false }

func (DisabledMailer) SendLoginLink(context.Context, string, string, string) error {
	return errEmailDeliveryDisabled
}

func (DisabledMailer) SendCredentialCode(context.Context, string, string, string, CredentialPurpose) error {
	return errEmailDeliveryDisabled
}

func (DisabledMailer) SendEmailChangeConfirmation(context.Context, string, string) error {
	return errEmailDeliveryDisabled
}

func (DisabledMailer) SendEmailChangedNotification(context.Context, string, string) error {
	return errEmailDeliveryDisabled
}

type LoginService struct {
	repository TeamRepository
	mailer     LoginMailer
	limiter    *LoginRateLimiter
	queue      chan loginRequest
	queueMu    sync.Mutex
	stopped    bool
	runStarted bool
	done       chan struct{}
}

type loginRequest struct {
	kind     string
	memberID domain.ID
	teamName string
	email    string
	language string
	baseURL  string
	link     string
	newEmail string
	code     string
	purpose  CredentialPurpose
}

func NewLoginService(repository TeamRepository, mailer LoginMailer, limiter *LoginRateLimiter) *LoginService {
	return &LoginService{
		repository: repository, mailer: mailer, limiter: limiter,
		queue: make(chan loginRequest, 64), done: make(chan struct{}),
	}
}

// Name возвращает имя компонента очереди писем.
func (*LoginService) Name() string { return "login_email_worker" }

// Run обрабатывает очередь писем до её закрытия, в том числе дренируя её после отмены контекста.
func (s *LoginService) Run(ctx context.Context) error {
	s.queueMu.Lock()
	if s.runStarted {
		s.queueMu.Unlock()
		return errLoginWorkerAlreadyRun
	}
	s.runStarted = true
	s.queueMu.Unlock()
	defer close(s.done)
	deliveryCtx := context.WithoutCancel(ctx)

	for {
		select {
		case request, ok := <-s.queue:
			if !ok {
				return nil
			}
			s.deliverEmail(deliveryCtx, &request)
		case <-ctx.Done():
			for request := range s.queue {
				s.deliverEmail(deliveryCtx, &request)
			}
			return nil
		}
	}
}

// Stop закрывает очередь и ждёт, пока все уже принятые письма будут обработаны.
func (s *LoginService) Stop(ctx context.Context) error {
	s.queueMu.Lock()
	if !s.stopped {
		s.stopped = true
		close(s.queue)
	}
	runStarted := s.runStarted
	s.queueMu.Unlock()
	if !runStarted {
		return nil
	}
	select {
	case <-s.done:
		return nil
	case <-ctx.Done():
		return fmt.Errorf("wait for login worker shutdown: %w", ctx.Err())
	}
}

func (s *LoginService) EmailEnabled() bool { return s.mailer.Enabled() }

func (s *LoginService) Enabled() bool { return s.EmailEnabled() }

func (s *LoginService) RequestEmailLogin(ctx context.Context, teamName, email, ip, baseURL, language string) error {
	if err := ctx.Err(); err != nil {
		return fmt.Errorf("check login request context: %w", err)
	}
	email = NormalizeEmail(email)
	if !s.limiter.Allow(hashToken(email), ip, time.Now()) {
		return ErrRateLimited
	}
	if !s.mailer.Enabled() || !ValidEmail(email) || strings.TrimSpace(teamName) == "" {
		return nil
	}
	return s.enqueue(ctx, &loginRequest{teamName: strings.TrimSpace(teamName), email: email, language: language, baseURL: baseURL})
}

func (s *LoginService) EnqueueEmailChangeConfirmation(ctx context.Context, memberID domain.ID, email, link string) error {
	return s.enqueue(ctx, &loginRequest{kind: emailJobChangeConfirmation, memberID: memberID, email: email, link: link})
}

func (s *LoginService) EnqueueEmailChangedNotification(ctx context.Context, memberID domain.ID, oldEmail, newEmail string) error {
	return s.enqueueRequired(ctx, &loginRequest{kind: emailJobChangedNotification, memberID: memberID, email: oldEmail, newEmail: newEmail})
}

func (s *LoginService) EnqueueCredentialCode(ctx context.Context, memberID domain.ID, email, link, code string, purpose CredentialPurpose) error {
	return s.enqueueRequired(ctx, &loginRequest{kind: emailJobCredentialCode, memberID: memberID, email: email, link: link, code: code, purpose: purpose})
}

func (s *LoginService) deliverEmail(ctx context.Context, request *loginRequest) {
	if request.kind == emailJobCredentialCode {
		if err := s.mailer.SendCredentialCode(ctx, request.email, request.link, request.code, request.purpose); err != nil {
			reason := redactRecipient(err.Error(), request.email)
			slog.ErrorContext(ctx, "Failed to send account credential code", "member_id", request.memberID, "reason", reason)
		}
		return
	}
	if request.kind == emailJobChangeConfirmation {
		s.deliverEmailChangeConfirmation(ctx, request)
		return
	}
	if request.kind == emailJobChangedNotification {
		s.deliverEmailChangedNotification(ctx, request)
		return
	}
	s.deliverEmailLoginLink(ctx, request)
}

func (s *LoginService) deliverEmailChangeConfirmation(ctx context.Context, request *loginRequest) {
	if err := s.mailer.SendEmailChangeConfirmation(ctx, request.email, request.link); err != nil {
		reason := redactRecipient(err.Error(), request.email)
		slog.ErrorContext(ctx, "Failed to send email change confirmation", "member_id", request.memberID, "reason", reason)
	}
}

func (s *LoginService) deliverEmailChangedNotification(ctx context.Context, request *loginRequest) {
	if err := s.mailer.SendEmailChangedNotification(ctx, request.email, request.newEmail); err != nil {
		reason := redactRecipient(err.Error(), request.email)
		reason = redactRecipient(reason, request.newEmail)
		slog.ErrorContext(ctx, "Failed to send email change notification", "member_id", request.memberID, "reason", reason)
	}
}

func (s *LoginService) deliverEmailLoginLink(ctx context.Context, request *loginRequest) {
	team, err := s.repository.FindTeamByName(ctx, request.teamName)
	if errors.Is(err, ErrNotFound) {
		return
	}
	if err != nil {
		slog.ErrorContext(ctx, "Failed to find team for login email", "reason", err)
		return
	}
	if team.AuthMode == AuthModePassword {
		return
	}
	member, err := s.repository.FindActiveMemberByEmail(ctx, team.ID, request.email)
	if errors.Is(err, ErrNotFound) {
		return
	}
	if err != nil {
		slog.ErrorContext(ctx, "Failed to find member for login email", "reason", err)
		return
	}
	token := randomToken()
	expiresAt := time.Now().Add(LoginTokenLifetime).UTC()
	if err := s.repository.CreateLoginToken(ctx, member.ID, hashToken(token), expiresAt); err != nil {
		slog.ErrorContext(ctx, "Failed to store participant login token", "member_id", member.ID, "reason", err)
		return
	}
	link := strings.TrimRight(request.baseURL, "/") + "/login/consume/" + token
	if err := s.mailer.SendLoginLink(ctx, member.Email, link, request.language); err != nil {
		reason := redactRecipient(err.Error(), member.Email)
		slog.ErrorContext(ctx, "Failed to send participant login email", "member_id", member.ID, "reason", reason)
	}
}

func (s *LoginService) enqueue(ctx context.Context, request *loginRequest) error {
	s.queueMu.Lock()
	defer s.queueMu.Unlock()
	if s.stopped {
		return nil
	}
	select {
	case s.queue <- *request:
	default:
		slog.WarnContext(ctx, "Login email queue is full")
	}
	return nil
}

func (s *LoginService) enqueueRequired(ctx context.Context, request *loginRequest) error {
	s.queueMu.Lock()
	defer s.queueMu.Unlock()
	if s.stopped {
		return errLoginEmailQueueUnavailable
	}
	select {
	case s.queue <- *request:
		return nil
	default:
		slog.WarnContext(ctx, "Login email queue is full")
		return errLoginEmailQueueUnavailable
	}
}

func redactRecipient(message, recipient string) string {
	if recipient == "" {
		return message
	}
	needle := strings.ToLower(recipient)
	for {
		index := strings.Index(strings.ToLower(message), needle)
		if index < 0 {
			return message
		}
		message = message[:index] + "[recipient]" + message[index+len(recipient):]
	}
}

func (s *LoginService) CreateManualLoginLink(ctx context.Context, teamID, memberID domain.ID, baseURL string) (string, error) {
	team, err := s.repository.FindTeamByID(ctx, teamID)
	if err != nil {
		return "", fmt.Errorf("load team before issuing login link: %w", err)
	}
	if team.AuthMode == AuthModePassword {
		return "", ErrPasswordAuthUnavailable
	}
	member, err := s.repository.FindActiveMember(ctx, teamID, memberID)
	if err != nil {
		return "", err
	}
	token := randomToken()
	if err := s.repository.CreateLoginToken(ctx, member.ID, hashToken(token), time.Now().Add(LoginTokenLifetime).UTC()); err != nil {
		return "", fmt.Errorf("store manual login token: %w", err)
	}
	return strings.TrimRight(baseURL, "/") + "/login/consume/" + token, nil
}

func (s *LoginService) ConsumeLoginToken(ctx context.Context, token string) (Member, error) {
	if token == "" {
		return Member{}, ErrNotFound
	}
	return s.repository.ConsumeLoginToken(ctx, hashToken(token), time.Now().UTC())
}

type LoginRateLimiter struct {
	mu       sync.Mutex
	requests map[string]rateCounter
	checks   uint64
}

type rateCounter struct {
	start time.Time
	count int
}

func NewLoginRateLimiter() *LoginRateLimiter {
	return &LoginRateLimiter{requests: make(map[string]rateCounter)}
}

func (l *LoginRateLimiter) Allow(emailKey, ip string, now time.Time) bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.checks++
	if l.checks%1024 == 0 {
		for key, value := range l.requests {
			if now.Sub(value.start) >= 15*time.Minute {
				delete(l.requests, key)
			}
		}
	}
	emailAllowed := l.consume("email:"+emailKey, 5, now)
	ipAllowed := l.consume("ip:"+ip, 30, now)
	return emailAllowed && ipAllowed
}

func (l *LoginRateLimiter) consume(key string, limit int, now time.Time) bool {
	current := l.requests[key]
	if current.start.IsZero() || now.Sub(current.start) >= 15*time.Minute {
		l.requests[key] = rateCounter{start: now, count: 1}
		return true
	}
	if current.count >= limit {
		return false
	}
	current.count++
	l.requests[key] = current
	return true
}

func NormalizeEmail(email string) string {
	return strings.ToLower(strings.TrimSpace(email))
}

func ValidEmail(email string) bool {
	if len(email) > 254 || strings.TrimSpace(email) != email || strings.ContainsAny(email, "\r\n") {
		return false
	}
	address, err := mail.ParseAddress(email)
	return err == nil && address.Address == email
}

func hashToken(token string) string {
	digest := sha256.Sum256([]byte(token))
	return hex.EncodeToString(digest[:])
}

func randomToken() string {
	return rand.Text()
}
