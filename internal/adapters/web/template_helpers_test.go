package web

import (
	"testing"
	"time"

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

func TestKudosCountLabelUsesRussianPluralForms(t *testing.T) {
	for _, test := range []struct {
		count int
		want  string
	}{{0, "0 похвал"}, {1, "1 похвала"}, {2, "2 похвалы"}, {4, "4 похвалы"}, {5, "5 похвал"}, {11, "11 похвал"}, {14, "14 похвал"}, {21, "21 похвала"}, {22, "22 похвалы"}, {25, "25 похвал"}} {
		if got := kudosCountLabel(test.count, "ru"); got != test.want {
			t.Errorf("kudosCountLabel(%d, ru) = %q, want %q", test.count, got, test.want)
		}
	}
}

func TestKudosCountLabelEnglish(t *testing.T) {
	if got := kudosCountLabel(1, "en"); got != "1 kudos" {
		t.Errorf("kudosCountLabel(1, en) = %q", got)
	}
	if got := kudosCountLabel(3, "en"); got != "3 kudos" {
		t.Errorf("kudosCountLabel(3, en) = %q", got)
	}
}

func TestFormatDateUsesConfiguredTimezone(t *testing.T) {
	t.Setenv("TZ", "Europe/Moscow")
	date := time.Date(2026, 12, 7, 12, 0, 0, 0, time.UTC)
	if got, want := formatDate(date, "ru"), "07.12.2026 15:00"; got != want {
		t.Fatalf("formatDate()=%q, want %q", got, want)
	}
	t.Setenv("TZ", "")
	if got, want := formatDate(date, "ru"), "07.12.2026 12:00"; got != want {
		t.Fatalf("formatDate() with default TZ=%q, want %q", got, want)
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
