package app

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"sync"
	"time"

	"github.com/fpawel/kudoretro/internal/domain"
)

const EmailChangeRequestLifetime = 24 * time.Hour

type EmailChangeRequest struct {
	ID        domain.ID
	TeamID    domain.ID
	MemberID  domain.ID
	NewEmail  string
	TokenHash string
	ExpiresAt time.Time
	CreatedAt time.Time
}

type EmailChangeResult struct {
	Member   Member
	OldEmail string
	NewEmail string
}

type ProfileUpdateResult struct {
	NameChanged          bool
	EmailChangeRequested bool
}

type ProfileValidationError struct {
	DisplayName error
	Email       error
}

func (*ProfileValidationError) Error() string { return "profile contains invalid fields" }

func (e *ProfileValidationError) Unwrap() []error {
	var errs []error
	if e.DisplayName != nil {
		errs = append(errs, e.DisplayName)
	}
	if e.Email != nil {
		errs = append(errs, e.Email)
	}
	return errs
}

type ProfileRepository interface {
	CreateEmailChangeRequest(context.Context, EmailChangeRequest) error
	PendingEmailChange(context.Context, domain.ID, domain.ID, time.Time) (EmailChangeRequest, error)
	EmailChangeByToken(context.Context, string, time.Time) (EmailChangeRequest, error)
	ConfirmEmailChange(context.Context, string, time.Time) (EmailChangeResult, error)
	CancelEmailChange(context.Context, domain.ID, domain.ID) error
}

type ProfileEmailQueue interface {
	EmailEnabled() bool
	EnqueueEmailChangeConfirmation(context.Context, domain.ID, string, string) error
	EnqueueEmailChangedNotification(context.Context, domain.ID, string, string) error
}

type ProfileService struct {
	teams      TeamService
	repository ProfileRepository
	emails     ProfileEmailQueue
	limiter    *EmailChangeRateLimiter
}

func NewProfileService(teams TeamService, repository ProfileRepository, emails ProfileEmailQueue, limiter *EmailChangeRateLimiter) ProfileService {
	return ProfileService{teams: teams, repository: repository, emails: emails, limiter: limiter}
}

func (s ProfileService) EmailChangeEnabled() bool {
	return s.emails.EmailEnabled()
}

func (s ProfileService) RequestEmailChange(ctx context.Context, teamID, memberID domain.ID, newEmail, baseURL string) error {
	member, err := s.teams.ValidateMemberSession(ctx, teamID, memberID)
	if err != nil {
		return err
	}
	now := time.Now().UTC()
	newEmail = NormalizeEmail(newEmail)
	if err := s.validateEmailChange(ctx, &member, newEmail, baseURL, true); err != nil {
		return err
	}
	return s.createEmailChange(ctx, &member, newEmail, baseURL, now)
}

func (s ProfileService) UpdateProfile(ctx context.Context, teamID, memberID domain.ID, displayName, email, baseURL string) (ProfileUpdateResult, error) {
	member, err := s.teams.ValidateMemberSession(ctx, teamID, memberID)
	if err != nil {
		return ProfileUpdateResult{}, err
	}
	displayName = strings.TrimSpace(displayName)
	var nameErr error
	if displayName == "" || len([]rune(displayName)) > 100 {
		nameErr = ErrInvalidDisplayName
	} else if err := s.teams.ensureDisplayNameAvailable(ctx, teamID, memberID, displayName); err != nil {
		nameErr = err
	}
	result := ProfileUpdateResult{NameChanged: displayName != member.DisplayName}
	newEmail := member.Email
	var emailErr error
	if s.EmailChangeEnabled() {
		newEmail = NormalizeEmail(email)
		if newEmail != member.Email {
			emailErr = s.validateEmailChange(ctx, &member, newEmail, baseURL, false)
		}
	}
	if nameErr != nil || emailErr != nil {
		return ProfileUpdateResult{}, &ProfileValidationError{DisplayName: nameErr, Email: emailErr}
	}
	if !result.NameChanged && newEmail == member.Email {
		return result, nil
	}
	if newEmail != member.Email && !s.limiter.Allow(memberID, time.Now().UTC()) {
		return ProfileUpdateResult{}, ErrRateLimited
	}
	if result.NameChanged {
		if err := s.teams.UpdateMemberName(ctx, teamID, memberID, displayName); err != nil {
			return ProfileUpdateResult{}, err
		}
	}
	if newEmail != member.Email {
		if err := s.createEmailChange(ctx, &member, newEmail, baseURL, time.Now().UTC()); err != nil {
			return ProfileUpdateResult{}, err
		}
		result.EmailChangeRequested = true
	}
	return result, nil
}

func (s ProfileService) validateEmailChange(ctx context.Context, member *Member, newEmail, baseURL string, countAttempt bool) error {
	if !s.EmailChangeEnabled() {
		return ErrEmailChangeDisabled
	}
	if !ValidEmail(newEmail) {
		return ErrInvalidEmail
	}
	if newEmail == member.Email {
		return ErrEmailUnchanged
	}
	exists, err := s.teams.MemberEmailExists(ctx, member.TeamID, newEmail)
	if err != nil {
		return fmt.Errorf("check requested email availability: %w", err)
	}
	if exists {
		return ErrDuplicateEmail
	}
	if strings.TrimSpace(baseURL) == "" {
		return ErrBaseURLRequired
	}
	if countAttempt && !s.limiter.Allow(member.ID, time.Now().UTC()) {
		return ErrRateLimited
	}
	return nil
}

func (s ProfileService) createEmailChange(ctx context.Context, member *Member, newEmail, baseURL string, now time.Time) error {
	token := randomToken()
	request := EmailChangeRequest{
		ID: domain.NewID(), TeamID: member.TeamID, MemberID: member.ID,
		NewEmail: newEmail, TokenHash: hashToken(token),
		ExpiresAt: now.Add(EmailChangeRequestLifetime), CreatedAt: now,
	}
	if err := s.repository.CreateEmailChangeRequest(ctx, request); err != nil {
		if errors.Is(err, ErrDuplicateEmail) {
			return ErrDuplicateEmail
		}
		return fmt.Errorf("create email change request: %w", err)
	}
	link := strings.TrimRight(baseURL, "/") + "/profile/email/confirm/" + token
	return s.emails.EnqueueEmailChangeConfirmation(ctx, member.ID, newEmail, link) //nolint:wrapcheck // Передаём ошибку вызывающему слою без потери её типа.
}

func (s ProfileService) PendingEmailChange(ctx context.Context, teamID, memberID domain.ID) (EmailChangeRequest, error) {
	return s.repository.PendingEmailChange(ctx, teamID, memberID, time.Now().UTC()) //nolint:wrapcheck // Передаём ошибку вызывающему слою без потери её типа.
}

func (s ProfileService) EmailChangeByToken(ctx context.Context, token string) (EmailChangeRequest, error) {
	if token == "" {
		return EmailChangeRequest{}, ErrNotFound
	}
	return s.repository.EmailChangeByToken(ctx, hashToken(token), time.Now().UTC()) //nolint:wrapcheck // Передаём ошибку вызывающему слою без потери её типа.
}

func (s ProfileService) ConfirmEmailChange(ctx context.Context, token string) (EmailChangeResult, error) {
	if token == "" {
		return EmailChangeResult{}, ErrNotFound
	}
	result, err := s.repository.ConfirmEmailChange(ctx, hashToken(token), time.Now().UTC())
	if err != nil {
		return EmailChangeResult{}, err //nolint:wrapcheck // Передаём ошибку вызывающему слою без потери её типа.
	}
	if err := s.emails.EnqueueEmailChangedNotification(ctx, result.Member.ID, result.OldEmail, result.NewEmail); err != nil {
		slog.ErrorContext(ctx, "Failed to queue email change notification", "member_id", result.Member.ID, "reason", err)
	}
	return result, nil
}

func (s ProfileService) CancelEmailChange(ctx context.Context, teamID, memberID domain.ID) error {
	if _, err := s.teams.ValidateMemberSession(ctx, teamID, memberID); err != nil {
		return err
	}
	return s.repository.CancelEmailChange(ctx, teamID, memberID) //nolint:wrapcheck // Передаём ошибку вызывающему слою без потери её типа.
}

type EmailChangeRateLimiter struct {
	mu       sync.Mutex
	attempts map[domain.ID][]time.Time
}

func NewEmailChangeRateLimiter() *EmailChangeRateLimiter {
	return &EmailChangeRateLimiter{attempts: make(map[domain.ID][]time.Time)}
}

func (l *EmailChangeRateLimiter) Allow(memberID domain.ID, now time.Time) bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	cutoff := now.Add(-time.Hour)
	attempts := l.attempts[memberID][:0]
	for _, attempt := range l.attempts[memberID] {
		if attempt.After(cutoff) {
			attempts = append(attempts, attempt)
		}
	}
	if len(attempts) > 0 && now.Sub(attempts[len(attempts)-1]) < time.Minute || len(attempts) >= 5 {
		l.attempts[memberID] = attempts
		return false
	}
	l.attempts[memberID] = append(attempts, now)
	return true
}
