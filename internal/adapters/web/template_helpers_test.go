package web

import (
	"testing"
	"time"

	"github.com/fpawel/kudoretro/internal/domain"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestCardCountLabelPluralForms(t *testing.T) {
	t.Parallel()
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
			t.Parallel()
			assert.Equal(t, test.want, cardCountLabel(test.count, "ru"), "cardCountLabel(%d, ru)", test.count)
		})
	}
}

func TestKudosCountLabelKeepsKudosUnchanged(t *testing.T) {
	t.Parallel()
	for _, test := range []struct {
		count int
		want  string
	}{{0, "0 kudos"}, {1, "1 kudos"}, {2, "2 kudos"}, {4, "4 kudos"}, {5, "5 kudos"}, {11, "11 kudos"}, {14, "14 kudos"}, {21, "21 kudos"}, {22, "22 kudos"}, {25, "25 kudos"}} {
		assert.Equal(t, test.want, kudosCountLabel(test.count, "ru"), "kudosCountLabel(%d, ru)", test.count)
	}
}

func TestKudosCountLabelEnglish(t *testing.T) {
	t.Parallel()
	assert.Equal(t, "1 kudos", kudosCountLabel(1, "en"))
	assert.Equal(t, "3 kudos", kudosCountLabel(3, "en"))
}

func TestFormatDateUsesConfiguredTimezone(t *testing.T) {
	t.Setenv("TZ", "Europe/Moscow")
	date := time.Date(2026, 12, 7, 12, 0, 0, 0, time.UTC)
	require.Equal(t, "07.12.2026 15:00", formatDate(date, "ru"))
	t.Setenv("TZ", "")
	require.Equal(t, "07.12.2026 12:00", formatDate(date, "ru"))
}

func TestCardCountLabelEnglish(t *testing.T) {
	t.Parallel()
	assert.Equal(t, "1 card", cardCountLabel(1, "en"))
	assert.Equal(t, "2 cards", cardCountLabel(2, "en"))
}

func TestActionItemCountLabelPluralForms(t *testing.T) {
	t.Parallel()
	assert.Equal(t, "1 договорённость", actionItemCountLabel(1, "ru"))
	assert.Equal(t, "2 договорённости", actionItemCountLabel(2, "ru"))
	assert.Equal(t, "5 договорённостей", actionItemCountLabel(5, "ru"))
	assert.Equal(t, "1 action item", actionItemCountLabel(1, "en"))
	assert.Equal(t, "2 action items", actionItemCountLabel(2, "en"))
}

func TestCompletedActionItemCount(t *testing.T) {
	t.Parallel()
	items := []domain.ActionItem{{Completed: true}, {Completed: false}, {Completed: true}}
	assert.Equal(t, 2, completedActionItemCount(items))
}

func TestPresentPhaseLocalizesSharedBadge(t *testing.T) {
	t.Parallel()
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
		assert.Equal(t, test.label, got.Label)
		assert.Equal(t, test.class, got.Class)
	}
}

func TestColumnTitle(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		column domain.RetroColumn
		ru     string
		en     string
	}{
		{domain.RetroColumn{TitleKey: "column.went_well"}, "Что прошло хорошо?", "What went well?"},
		{domain.RetroColumn{TitleKey: "column.improve"}, "Что можно улучшить?", "What could be improved?"},
		{domain.RetroColumn{TitleKey: "column.kudos"}, "Kudos", "Kudos"},
		{domain.RetroColumn{Title: "My custom column"}, "My custom column", "My custom column"},
	} {
		assert.Equal(t, tc.ru, columnTitle("ru", tc.column))
		assert.Equal(t, tc.en, columnTitle("en", tc.column))
	}
}
