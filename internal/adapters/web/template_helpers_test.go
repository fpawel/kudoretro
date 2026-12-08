package web

import (
	"testing"
	"time"

	"github.com/fpawel/kudoretro/internal/domain"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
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
				assert.Failf(t, "cardCountLabel(%d, ru) = %q, want %q", "", test.count, got, test.want)
			}
		})
	}
}

func TestKudosCountLabelKeepsKudosUnchanged(t *testing.T) {
	for _, test := range []struct {
		count int
		want  string
	}{{0, "0 kudos"}, {1, "1 kudos"}, {2, "2 kudos"}, {4, "4 kudos"}, {5, "5 kudos"}, {11, "11 kudos"}, {14, "14 kudos"}, {21, "21 kudos"}, {22, "22 kudos"}, {25, "25 kudos"}} {
		if got := kudosCountLabel(test.count, "ru"); got != test.want {
			assert.Failf(t, "kudosCountLabel(%d, ru) = %q, want %q", "", test.count, got, test.want)
		}
	}
}

func TestKudosCountLabelEnglish(t *testing.T) {
	if got := kudosCountLabel(1, "en"); got != "1 kudos" {
		assert.Failf(t, "kudosCountLabel(1, en) = %q", "", got)
	}
	if got := kudosCountLabel(3, "en"); got != "3 kudos" {
		assert.Failf(t, "kudosCountLabel(3, en) = %q", "", got)
	}
}

func TestFormatDateUsesConfiguredTimezone(t *testing.T) {
	t.Setenv("TZ", "Europe/Moscow")
	date := time.Date(2026, 12, 7, 12, 0, 0, 0, time.UTC)
	if got, want := formatDate(date, "ru"), "07.12.2026 15:00"; got != want {
		require.FailNowf(t, "formatDate()=%q, want %q", "", got, want)
	}
	t.Setenv("TZ", "")
	if got, want := formatDate(date, "ru"), "07.12.2026 12:00"; got != want {
		require.FailNowf(t, "formatDate() with default TZ=%q, want %q", "", got, want)
	}
}

func TestCardCountLabelEnglish(t *testing.T) {
	if got := cardCountLabel(1, "en"); got != "1 card" {
		assert.Failf(t, "cardCountLabel(1, en) = %q, want %q", "", got, "1 card")
	}
	if got := cardCountLabel(2, "en"); got != "2 cards" {
		assert.Failf(t, "cardCountLabel(2, en) = %q, want %q", "", got, "2 cards")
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
			assert.Failf(t, "presentPhase(%q, %q) = %#v, want label %q and class %q", "", test.phase, test.language, got, test.label, test.class)
		}
	}
}
