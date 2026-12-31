package app

import (
	"context"
	"crypto/pbkdf2"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/hex"
	"fmt"
	"log/slog"
	"net/mail"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/fpawel/kudoretro/internal/domain"
)

const passwordIterations = 600_000

const (
	// MaxMemberNameRunes ограничивает длину отображаемого имени участника в рунах.
	MaxMemberNameRunes = 100
	// MaxTeamNameRunes ограничивает длину названия команды в рунах.
	MaxTeamNameRunes       = 100
	MaxMemberJobTitleRunes = 60
	MaxMemberAboutRunes    = 200
	MaxConfluenceUserRunes = 255
)

// Team описывает команду.
type Team struct {
	ID        domain.ID
	Name      string
	Language  string
	CreatedAt time.Time
}

// PasswordHasher создаёт и проверяет хэши паролей.
type PasswordHasher interface {
	Hash(password string) (string, error)
	Verify(encoded, password string) bool
	DerivePersonalKey(password string, salt []byte) (PersonalKey, error)
}

// PersonalKey хранит ключ анонимности в памяти и зашифрованной сессии.
type PersonalKey [32]byte

func (PersonalKey) String() string { return "[redacted]" }

func (PersonalKey) LogValue() slog.Value { return slog.StringValue("[redacted]") }

// PBKDF2PasswordHasher использует PBKDF2 с фиксированной стоимостью для новых хэшей.
type PBKDF2PasswordHasher struct{}

// NewPBKDF2PasswordHasher создаёт боевой хешер паролей.
func NewPBKDF2PasswordHasher() PBKDF2PasswordHasher { return PBKDF2PasswordHasher{} }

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

// DerivePersonalKey выводит ключ анонимности отдельно от хеша пароля.
func (PBKDF2PasswordHasher) DerivePersonalKey(password string, salt []byte) (PersonalKey, error) {
	key, err := pbkdf2.Key(sha256.New, password, salt, passwordIterations, 32)
	if err != nil {
		return PersonalKey{}, fmt.Errorf("derive personal key: %w", err)
	}
	var result PersonalKey
	copy(result[:], key)
	return result, nil
}

type Member struct {
	ID               domain.ID
	TeamID           domain.ID
	AccountID        domain.ID
	DisplayName      string
	JobTitle         string
	About            string
	ConfluenceUser   string
	TeamName         string
	Email            string
	EmailConfirmedAt string
	AvatarColor      string
	Position         int
	ArchivedAt       *time.Time
	AvatarUpdatedAt  *time.Time
	IsAdmin          bool
	AuthVersion      int64
	Language         string
	TeamLanguage     string
}

type TeamRepository interface {
	CreateTeam(context.Context, *Team) error
	FindTeamByName(context.Context, string) (Team, error)
	FindTeamByID(context.Context, domain.ID) (Team, error)
	ListMembers(context.Context, domain.ID) ([]Member, error)
	MemberEmailExists(context.Context, domain.ID, string) (bool, error)
	CreateMember(context.Context, *Member) error
	UpdateMemberName(context.Context, domain.ID, domain.ID, string) error
	UpdateMemberJobTitle(context.Context, domain.ID, domain.ID, string) error
	UpdateMemberProfile(context.Context, domain.ID, domain.ID, string, string, string) error
	UpdateMemberConfluenceUser(context.Context, domain.ID, domain.ID, string) error
	UpdateMemberAbout(context.Context, domain.ID, domain.ID, string) error
	ArchiveMember(context.Context, domain.ID, domain.ID, time.Time) error
	SetMemberAdmin(context.Context, domain.ID, domain.ID, bool) error
	FindActiveMember(context.Context, domain.ID, domain.ID) (Member, error)
}

type TeamService struct{ repository TeamRepository }

func NewTeamService(repository TeamRepository) TeamService {
	return TeamService{repository: repository}
}

func (s TeamService) CreateTeam(ctx context.Context, name string) (Team, error) {
	return s.CreateTeamWithLanguage(ctx, name, "ru")
}

func (s TeamService) CreateTeamWithLanguage(ctx context.Context, name, language string) (Team, error) {
	name = strings.TrimSpace(name)
	if name == "" || utf8.RuneCountInString(name) > MaxTeamNameRunes {
		return Team{}, errInvalidTeamName
	}
	if language != "ru" && language != "en" {
		language = "ru"
	}
	team := Team{ID: domain.NewID(), Name: name, Language: language, CreatedAt: time.Now().UTC()}
	if err := s.repository.CreateTeam(ctx, &team); err != nil {
		return Team{}, fmt.Errorf("create team: %w", err)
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
	displayName, email, err := validateMemberDetails(displayName, email)
	if err != nil {
		return Member{}, err
	}
	if err = s.ensureDisplayNameAvailable(ctx, teamID, "", displayName); err != nil {
		return Member{}, err
	}
	exists, err := s.repository.MemberEmailExists(ctx, teamID, email)
	if err != nil {
		return Member{}, fmt.Errorf("check duplicate member email: %w", err)
	}
	if exists {
		return Member{}, ErrDuplicateEmail
	}
	member := Member{ID: domain.NewID(), TeamID: teamID, AccountID: domain.NewID(), DisplayName: displayName, Email: email}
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

func (s TeamService) SetMemberAdmin(ctx context.Context, teamID, memberID domain.ID, isAdmin bool) error {
	if err := s.repository.SetMemberAdmin(ctx, teamID, memberID, isAdmin); err != nil {
		return fmt.Errorf("update team member administrator status: %w", err)
	}
	return nil
}

func (s TeamService) UpdateMemberName(ctx context.Context, teamID, memberID domain.ID, displayName string) error {
	displayName = strings.TrimSpace(displayName)
	if displayName == "" || utf8.RuneCountInString(displayName) > MaxMemberNameRunes {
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

func (s TeamService) UpdateMemberJobTitle(ctx context.Context, teamID, actorID, memberID domain.ID, jobTitle string) error {
	actor, err := s.repository.FindActiveMember(ctx, teamID, actorID)
	if err != nil {
		return err
	}
	if !actor.IsAdmin {
		return ErrMemberProfileForbidden
	}
	jobTitle, err = ValidateMemberJobTitle(jobTitle)
	if err != nil {
		return err
	}
	if _, err := s.repository.FindActiveMember(ctx, teamID, memberID); err != nil {
		return err
	}
	return s.repository.UpdateMemberJobTitle(ctx, teamID, memberID, jobTitle)
}

func (s TeamService) UpdateMemberProfile(ctx context.Context, teamID, actorID, memberID domain.ID, displayName, jobTitle, confluenceUser string) error {
	actor, err := s.repository.FindActiveMember(ctx, teamID, actorID)
	if err != nil {
		return err
	}
	if !actor.IsAdmin {
		return ErrMemberProfileForbidden
	}
	displayName = strings.TrimSpace(displayName)
	if displayName == "" || !utf8.ValidString(displayName) || utf8.RuneCountInString(displayName) > MaxMemberNameRunes {
		return ErrInvalidDisplayName
	}
	jobTitle, err = ValidateMemberJobTitle(jobTitle)
	if err != nil {
		return err
	}
	confluenceUser, err = ValidateConfluenceUser(confluenceUser)
	if err != nil {
		return err
	}
	if _, err := s.repository.FindActiveMember(ctx, teamID, memberID); err != nil {
		return err
	}
	if err := s.ensureDisplayNameAvailable(ctx, teamID, memberID, displayName); err != nil {
		return err
	}
	if err := s.repository.UpdateMemberProfile(ctx, teamID, memberID, displayName, jobTitle, confluenceUser); err != nil {
		return fmt.Errorf("update team member profile: %w", err)
	}
	return nil
}

func (s TeamService) UpdateMemberConfluenceUser(ctx context.Context, teamID, actorID, memberID domain.ID, confluenceUser string) error {
	actor, err := s.repository.FindActiveMember(ctx, teamID, actorID)
	if err != nil {
		return err
	}
	if !actor.IsAdmin {
		return ErrMemberProfileForbidden
	}
	confluenceUser, err = ValidateConfluenceUser(confluenceUser)
	if err != nil {
		return err
	}
	if _, err := s.repository.FindActiveMember(ctx, teamID, memberID); err != nil {
		return err
	}
	return s.repository.UpdateMemberConfluenceUser(ctx, teamID, memberID, confluenceUser)
}

// ValidateConfluenceUser проверяет формат логина Confluence.
func ValidateConfluenceUser(value string) (string, error) {
	value = strings.TrimSpace(value)
	if !utf8.ValidString(value) || utf8.RuneCountInString(value) > MaxConfluenceUserRunes {
		return "", ErrInvalidConfluenceUser
	}
	for _, char := range value {
		if char >= 'a' && char <= 'z' || char >= 'A' && char <= 'Z' || char >= '0' && char <= '9' || strings.ContainsRune("._@:-", char) {
			continue
		}
		return "", ErrInvalidConfluenceUser
	}
	return value, nil
}

// ValidateMemberJobTitle очищает должность и проверяет её длину.
func ValidateMemberJobTitle(jobTitle string) (string, error) {
	jobTitle = normalizeMemberProfileText(jobTitle)
	if utf8.RuneCountInString(jobTitle) > MaxMemberJobTitleRunes {
		return "", ErrInvalidMemberJobTitle
	}
	return jobTitle, nil
}

func (s TeamService) UpdateMemberAbout(ctx context.Context, teamID, actorID, memberID domain.ID, about string) error {
	actor, err := s.repository.FindActiveMember(ctx, teamID, actorID)
	if err != nil {
		return err
	}
	_, err = s.repository.FindActiveMember(ctx, teamID, memberID)
	if err != nil {
		return err
	}
	about = normalizeMemberProfileText(about)
	if utf8.RuneCountInString(about) > MaxMemberAboutRunes {
		return ErrInvalidMemberAbout
	}
	if actorID != memberID && (!actor.IsAdmin || about != "") {
		return ErrMemberProfileForbidden
	}
	return s.repository.UpdateMemberAbout(ctx, teamID, memberID, about)
}

func normalizeMemberProfileText(value string) string {
	value = strings.Map(func(r rune) rune {
		if unicode.IsControl(r) || r == '\u2028' || r == '\u2029' {
			return ' '
		}
		return r
	}, value)
	return normalizeEntryText(value)
}

func (s TeamService) ensureDisplayNameAvailable(ctx context.Context, teamID, exceptID domain.ID, displayName string) error {
	members, err := s.repository.ListMembers(ctx, teamID)
	if err != nil {
		return fmt.Errorf("check duplicate member name: %w", err)
	}
	for i := range members {
		member := &members[i]
		if member.ID != exceptID && member.ArchivedAt == nil && strings.EqualFold(strings.TrimSpace(member.DisplayName), displayName) {
			return ErrDisplayNameTaken
		}
	}
	return nil
}

func validateMemberDetails(displayName, email string) (normalizedName, normalizedEmail string, err error) {
	displayName = strings.TrimSpace(displayName)
	if displayName == "" || utf8.RuneCountInString(displayName) > MaxMemberNameRunes {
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

func NormalizeEmail(email string) string { return strings.ToLower(strings.TrimSpace(email)) }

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
