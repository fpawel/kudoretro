package app

import "errors"

var (
	ErrNotFound                   = errors.New("not found")
	ErrDuplicateEmail             = errors.New("email already exists in team")
	ErrRateLimited                = errors.New("login request rate limited")
	ErrInvalidRetro               = errors.New("invalid retrospective")
	ErrTeamAlreadyExists          = errors.New("team already exists")
	ErrInvalidDemoMemberCount     = errors.New("demo member count must be between 1 and 50")
	ErrBaseURLRequired            = errors.New("base URL is required")
	ErrInvalidCard                = errors.New("card text must contain between 1 and 2000 characters")
	ErrEmptyText                  = errors.New("empty text")
	ErrEntryLimit                 = errors.New("participant entry limit reached")
	ErrRetroCapacity              = errors.New("retrospective capacity reached")
	ErrCreationRate               = errors.New("entry creation rate limited")
	ErrKudosRecipientAlreadyNoted = errors.New("kudos recipient was already noted by participant")
	ErrInvalidDisplayName         = errors.New("display name must contain between 1 and 100 characters")
	ErrDisplayNameTaken           = errors.New("display name already exists in team")
	ErrInvalidEmail               = errors.New("valid email is required")
	ErrEmailUnchanged             = errors.New("new email matches current email")
	ErrEmailChangeDisabled        = errors.New("email change is disabled")
	ErrAvatarUnsupportedFormat    = errors.New("unsupported avatar format")
	ErrAvatarUnreadable           = errors.New("avatar image is unreadable")
	ErrAvatarTooLarge             = errors.New("avatar image resolution is too large")
	ErrAvatarCropInvalid          = errors.New("avatar crop is invalid")

	errInvalidTeamName            = errors.New("team name must contain between 1 and 100 characters")
	errEmailDeliveryDisabled      = errors.New("email delivery is disabled")
	errLoginEmailQueueUnavailable = errors.New("login email queue is unavailable")
	errLoginWorkerAlreadyRun      = errors.New("login email worker has already run")
)
