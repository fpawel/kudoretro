package app

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/fpawel/kudoretro/internal/domain"
	"github.com/stretchr/testify/require"
)

type textTestRepository struct {
	cardBody  string
	kudosText string
}

func (*textTestRepository) CreateRetrospective(context.Context, domain.Retrospective, []domain.RetroColumn) error {
	return nil
}
func (*textTestRepository) ListRetrospectives(context.Context, domain.ID) ([]domain.Retrospective, error) {
	return nil, nil
}
func (*textTestRepository) GetRetroBoard(context.Context, domain.ID, domain.ID) (domain.RetroBoard, error) {
	return domain.RetroBoard{}, nil
}
func (*textTestRepository) EnsureTeamRetrospective(context.Context, domain.ID, domain.ID) error {
	return nil
}
func (r *textTestRepository) CreateCard(_ context.Context, _ domain.ID, _ string, card domain.Card) error {
	r.cardBody = card.Body
	return nil
}
func (*textTestRepository) ListCardOwnerTags(context.Context, domain.ID, domain.ID) ([]domain.EntryOwnerTag, error) {
	return nil, nil
}
func (*textTestRepository) ListOwnedCards(context.Context, domain.ID, domain.ID, []domain.ID) ([]domain.Card, error) {
	return nil, nil
}
func (r *textTestRepository) UpdateOwnedCard(_ context.Context, _, _, _ domain.ID, _, body string) error {
	r.cardBody = body
	return nil
}
func (*textTestRepository) DeleteOwnedCard(context.Context, domain.ID, domain.ID, domain.ID, string, string) error {
	return nil
}
func (*textTestRepository) RevealCards(context.Context, domain.ID, domain.ID, func([]domain.ID) error) error {
	return nil
}
func (r *textTestRepository) CreateKudos(_ context.Context, _ domain.ID, _, _ string, kudos domain.Kudos) error {
	r.kudosText = kudos.Message
	return nil
}
func (*textTestRepository) ListKudosOwnerTags(context.Context, domain.ID, domain.ID) ([]domain.EntryOwnerTag, error) {
	return nil, nil
}
func (*textTestRepository) ListOwnedKudos(context.Context, domain.ID, domain.ID, []domain.ID) ([]domain.Kudos, error) {
	return nil, nil
}
func (r *textTestRepository) UpdateOwnedKudos(_ context.Context, _, _, _ domain.ID, _ string, _ func(domain.ID) string, _, message string) error {
	r.kudosText = message
	return nil
}
func (*textTestRepository) DeleteOwnedKudos(context.Context, domain.ID, domain.ID, domain.ID, string, string, func(domain.ID) string) error {
	return nil
}
func (*textTestRepository) QuotaUsage(context.Context, domain.ID, string) (map[domain.ID]int, error) {
	return nil, nil
}
func (*textTestRepository) CollectionProgress(context.Context, domain.ID) (CollectionProgress, error) {
	return CollectionProgress{}, nil
}

type textTestEvents struct{}

func (textTestEvents) PublishBoardChanged(context.Context, domain.ID) {}

func TestEntryTextIsNormalizedOnCreateAndUpdate(t *testing.T) {
	const want = "первая строка\n\nвторая строка"
	input := " \r\nпервая строка  \r\n\r\n\r\nвторая строка \t\r\n "

	t.Run("card create", func(t *testing.T) {
		repo := &textTestRepository{}
		service := NewRetroService(repo, nil, textTestEvents{}, "secret", NewCreationRateLimiter(time.Now))
		_, err := service.AddCard(context.Background(), "member", "retro-card-create", "column", input)
		if err != nil {
			require.FailNowf(t, "AddCard: %v", "", err)
		}
		if repo.cardBody != want {
			require.FailNowf(t, "stored card body = %q, want %q", "", repo.cardBody, want)
		}
	})

	t.Run("card update", func(t *testing.T) {
		repo := &textTestRepository{}
		service := NewRetroService(repo, nil, textTestEvents{}, "secret", NewCreationRateLimiter(time.Now))
		if err := service.UpdateOwnedCard(context.Background(), "member", "retro", "card", input); err != nil {
			require.FailNowf(t, "UpdateOwnedCard: %v", "", err)
		}
		if repo.cardBody != want {
			require.FailNowf(t, "stored card body = %q, want %q", "", repo.cardBody, want)
		}
	})

	t.Run("kudos create", func(t *testing.T) {
		repo := &textTestRepository{}
		service := NewRetroService(repo, nil, textTestEvents{}, "secret", NewCreationRateLimiter(time.Now))
		_, err := service.AddKudos(context.Background(), "sender", "retro-kudos-create", "column", "recipient", input)
		if err != nil {
			require.FailNowf(t, "AddKudos: %v", "", err)
		}
		if repo.kudosText != want {
			require.FailNowf(t, "stored kudos text = %q, want %q", "", repo.kudosText, want)
		}
	})

	t.Run("kudos update", func(t *testing.T) {
		repo := &textTestRepository{}
		service := NewRetroService(repo, nil, textTestEvents{}, "secret", NewCreationRateLimiter(time.Now))
		if err := service.UpdateOwnedKudos(context.Background(), "sender", "retro", "kudos", "recipient", input); err != nil {
			require.FailNowf(t, "UpdateOwnedKudos: %v", "", err)
		}
		if repo.kudosText != want {
			require.FailNowf(t, "stored kudos text = %q, want %q", "", repo.kudosText, want)
		}
	})
}

func TestEntryTextRejectsBlankAfterNormalization(t *testing.T) {
	tests := []struct {
		name string
		call func(*RetroService) error
	}{
		{name: "card create", call: func(s *RetroService) error {
			_, err := s.AddCard(context.Background(), "member", "retro", "column", " \r\n \t\n")
			return err
		}},
		{name: "card update", call: func(s *RetroService) error {
			return s.UpdateOwnedCard(context.Background(), "member", "retro", "card", " \r\n \t\n")
		}},
		{name: "kudos create", call: func(s *RetroService) error {
			_, err := s.AddKudos(context.Background(), "sender", "retro", "column", "recipient", " \r\n \t\n")
			return err
		}},
		{name: "kudos update", call: func(s *RetroService) error {
			return s.UpdateOwnedKudos(context.Background(), "sender", "retro", "kudos", "recipient", " \r\n \t\n")
		}},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			service := NewRetroService(&textTestRepository{}, nil, textTestEvents{}, "secret", NewCreationRateLimiter(time.Now))
			if err := test.call(service); !errors.Is(err, ErrEmptyText) {
				require.FailNowf(t, "error = %v, want ErrEmptyText", "", err)
			}
		})
	}
}
