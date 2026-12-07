package web

import (
	"testing"

	"github.com/fpawel/kudoretro/internal/domain"
)

func TestCardCountLabelPluralForms(t *testing.T) {
	tests := []struct {
		count int
		want  string
	}{
		{0, "0 карточек"},
		{1, "1 карточка"},
		{2, "2 карточки"},
		{4, "4 карточки"},
		{5, "5 карточек"},
		{11, "11 карточек"},
		{14, "14 карточек"},
		{21, "21 карточка"},
		{22, "22 карточки"},
		{25, "25 карточек"},
	}
	for _, test := range tests {
		t.Run(test.want, func(t *testing.T) {
			if got := cardCountLabel(test.count, "ru"); got != test.want {
				t.Errorf("cardCountLabel(%d, ru) = %q, want %q", test.count, got, test.want)
			}
		})
	}
}

func TestCardCountLabelEnglish(t *testing.T) {
	if got := cardCountLabel(1, "en"); got != "1 card" {
		t.Errorf("cardCountLabel(1, en) = %q, want %q", got, "1 card")
	}
	if got := cardCountLabel(2, "en"); got != "2 cards" {
		t.Errorf("cardCountLabel(2, en) = %q, want %q", got, "2 cards")
	}
}

func TestPresentPhaseLocalizesSharedBadge(t *testing.T) {
	tests := []struct {
		phase    domain.RetroPhase
		language string
		label    string
		class    string
	}{
		{domain.PhaseCollect, "ru", "Сбор", "phase-badge--collect"},
		{domain.PhaseGrouping, "ru", "Группировка", "phase-badge--grouping"},
		{domain.PhaseCollect, "en", "Collecting", "phase-badge--collect"},
		{domain.PhaseGrouping, "en", "Grouping", "phase-badge--grouping"},
	}
	for _, test := range tests {
		got := presentPhase(test.phase, test.language)
		if got.Label != test.label || got.Class != test.class {
			t.Errorf("presentPhase(%q, %q) = %#v, want label %q and class %q", test.phase, test.language, got, test.label, test.class)
		}
	}
}
