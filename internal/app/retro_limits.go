package app

import (
	"sync"
	"time"

	"github.com/fpawel/kudoretro/internal/domain"
)

const (
	MaxCardsPerMemberPerColumn = 3
	MaxKudosPerMember          = 3
	MaxCardsPerRetro           = 100
	MaxKudosPerRetro           = 50
	CreationInterval           = 2 * time.Second
)

type creationKey struct {
	retroID  domain.ID
	memberID domain.ID
}

type creationRateLimiter struct {
	mu      sync.Mutex
	last    map[creationKey]time.Time
	pending map[creationKey]bool
	now     func() time.Time
}

func newCreationRateLimiter(now func() time.Time) *creationRateLimiter {
	return &creationRateLimiter{last: make(map[creationKey]time.Time), pending: make(map[creationKey]bool), now: now}
}

func (l *creationRateLimiter) reserve(retroID, memberID domain.ID) (func(bool), error) {
	key := creationKey{retroID: retroID, memberID: memberID}
	now := l.now()
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.pending[key] || now.Sub(l.last[key]) < CreationInterval {
		return nil, ErrCreationRate
	}
	l.pending[key] = true
	return func(committed bool) {
		l.mu.Lock()
		defer l.mu.Unlock()
		delete(l.pending, key)
		if committed {
			l.last[key] = l.now()
		}
	}, nil
}

func (l *creationRateLimiter) clearRetro(retroID domain.ID) {
	l.mu.Lock()
	defer l.mu.Unlock()
	for key := range l.last {
		if key.retroID == retroID {
			delete(l.last, key)
		}
	}
	for key := range l.pending {
		if key.retroID == retroID {
			delete(l.pending, key)
		}
	}
}
