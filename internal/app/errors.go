package app

import "errors"

var (
	ErrNotFound                   = errors.New("not found")
	ErrDuplicateEmail             = errors.New("email already exists in team")
	ErrRateLimited                = errors.New("login request rate limited")
	ErrInvalidRetro               = errors.New("invalid retrospective")
	ErrInvalidCard                = errors.New("card text must contain between 1 and 2000 characters")
	ErrEntryLimit                 = errors.New("participant entry limit reached")
	ErrRetroCapacity              = errors.New("retrospective capacity reached")
	ErrCreationRate               = errors.New("entry creation rate limited")
	ErrKudosRecipientAlreadyNoted = errors.New("kudos recipient was already noted by participant")
	ErrInvalidDisplayName         = errors.New("display name must contain between 1 and 100 characters")
	ErrInvalidEmail               = errors.New("valid email is required")

	errInvalidTeamName       = errors.New("team name must contain between 1 and 100 characters")
	errEmailDeliveryDisabled = errors.New("email delivery is disabled")
)
