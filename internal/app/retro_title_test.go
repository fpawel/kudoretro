package app

import (
	"testing"
	"time"

	"github.com/fpawel/kudoretro/internal/domain"
	"github.com/stretchr/testify/assert"
)

func TestSuggestedRetroTitle(t *testing.T) {
	t.Parallel()
	old := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	newer := old.Add(time.Hour)
	tests := []struct {
		name   string
		retros []domain.Retrospective
		want   string
	}{
		{name: "empty list", want: "Ретро 1"},
		{name: "numeric only title falls back", retros: []domain.Retrospective{{Title: "123", CreatedAt: old}}, want: "Ретро 2"},
		{name: "increment sprint", retros: []domain.Retrospective{{Title: "Спринт 41", CreatedAt: old}}, want: "Спринт 42"},
		{name: "increment hash title", retros: []domain.Retrospective{{Title: "Ретро #9", CreatedAt: old}}, want: "Ретро #10"},
		{name: "increment suffix after dash", retros: []domain.Retrospective{{Title: "Q4-2", CreatedAt: old}}, want: "Q4-3"},
		{name: "preserve zero width", retros: []domain.Retrospective{{Title: "Спринт 09", CreatedAt: old}}, want: "Спринт 10"},
		{name: "no suffix uses count", retros: []domain.Retrospective{{Title: "Планирование", CreatedAt: old}}, want: "Ретро 2"},
		{
			name: "occupied increment uses free fallback",
			retros: []domain.Retrospective{
				{Title: "Спринт 42", CreatedAt: old},
				{Title: "Спринт 41", CreatedAt: newer},
			},
			want: "Ретро 3",
		},
		{
			name: "occupied fallback increments",
			retros: []domain.Retrospective{
				{Title: "Планирование", CreatedAt: old},
				{Title: "Ретро 2", CreatedAt: newer},
			},
			want: "Ретро 3",
		},
		{
			name: "latest means latest timestamp",
			retros: []domain.Retrospective{
				{Title: "Спринт 40", CreatedAt: newer},
				{Title: "Спринт 09", CreatedAt: old},
			},
			want: "Спринт 41",
		},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()
			assert.Equal(t, test.want, SuggestedRetroTitle(test.retros, "Ретро"))
		})
	}
}

func TestSuggestedRetroTitleUsesLocalizedFallbackPrefix(t *testing.T) {
	t.Parallel()
	assert.Equal(t, "Retro 1", SuggestedRetroTitle(nil, "Retro"))
	assert.Equal(t, "Retro 2", SuggestedRetroTitle([]domain.Retrospective{{Title: "Planning"}}, "Retro"))
}
