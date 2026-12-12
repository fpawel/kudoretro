package web

import (
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/fpawel/kudoretro/internal/domain"
	"github.com/stretchr/testify/require"
)

func TestResultsHighlightsHaveDeterministicTieOrder(t *testing.T) {
	t.Parallel()
	firstColumn := domain.RetroColumn{ID: "column-a", Title: "First", Kind: domain.ColumnRegular, Position: 0}
	secondColumn := domain.RetroColumn{ID: "column-b", Title: "Second", Kind: domain.ColumnRegular, Position: 1}
	firstPosition, laterPosition := 0, 1
	oneVote, twoVotes := 1, 2
	board := domain.RetroBoard{
		Columns: []domain.RetroColumn{secondColumn, firstColumn},
		Cards: []domain.Card{
			{ID: "card-b", ColumnID: firstColumn.ID, Position: &firstPosition, VoteCount: &oneVote, Body: "B"},
			{ID: "card-a", ColumnID: firstColumn.ID, Position: &firstPosition, VoteCount: &oneVote, Body: "A"},
			{ID: "card-c", ColumnID: secondColumn.ID, Position: &firstPosition, VoteCount: &oneVote, Body: "C"},
			{ID: "card-top", ColumnID: firstColumn.ID, Position: &laterPosition, VoteCount: &twoVotes, Body: "Top"},
		},
	}

	got := buildResultsHighlights(&board)
	require.Equal(t, []domain.ID{"card-top", "card-a", "card-b", "card-c"}, resultHighlightIDs(got))

	board.Cards[0], board.Cards[1] = board.Cards[1], board.Cards[0]
	require.Equal(t, []domain.ID{"card-top", "card-a", "card-b", "card-c"}, resultHighlightIDs(buildResultsHighlights(&board)))

	kudos := []kudosRecipientGroup{
		{Name: "Вера", VoteCount: 1, Count: 2},
		{Name: "Анна", VoteCount: 1, Count: 2},
		{Name: "Борис", VoteCount: 1, Count: 3},
		{Name: "Глеб", VoteCount: 2, Count: 1},
	}
	sortResultsKudos(kudos)
	require.Equal(t, []string{"Глеб", "Борис", "Анна", "Вера"}, []string{kudos[0].Name, kudos[1].Name, kudos[2].Name, kudos[3].Name})
}

func TestResultsHighlightsAreLimitedToTenButExportCanIncludeAll(t *testing.T) {
	t.Parallel()
	column := domain.RetroColumn{ID: "column", Title: "Column", Kind: domain.ColumnRegular}
	votes := 1
	cards := make([]domain.Card, 12)
	for index := range cards {
		position := index
		cards[index] = domain.Card{ID: domain.ID(fmt.Sprintf("card-%02d", index)), ColumnID: column.ID, Position: &position, VoteCount: &votes}
	}
	board := domain.RetroBoard{Columns: []domain.RetroColumn{column}, Cards: cards}
	require.Len(t, buildResultsHighlights(&board), 10)
	require.Len(t, buildAllResultsHighlights(&board), 12)
}

func TestRenderResultsMarkdownGolden(t *testing.T) {
	t.Setenv("TZ", "UTC")
	twoVotes, threeVotes := 2, 3
	cardPosition, themePosition := 1, 0
	columnGood := domain.RetroColumn{ID: "good", Title: "Что прошло хорошо?", Kind: domain.ColumnRegular, Position: 0}
	columnImprove := domain.RetroColumn{ID: "improve", Title: "Что улучшить?", Kind: domain.ColumnRegular, Position: 1}
	columnKudos := domain.RetroColumn{ID: "kudos", Title: "Kudos", Kind: domain.ColumnKudos, Position: 2}
	groupedCard := domain.Card{ID: "grouped", ColumnID: columnGood.ID, Body: "Скрытый текст карточки", Position: &cardPosition}
	board := domain.RetroBoard{
		Retro:   domain.Retrospective{Title: "Спринт #42 [финал]", CreatedAt: time.Date(2026, 12, 12, 10, 0, 0, 0, time.UTC)},
		Columns: []domain.RetroColumn{columnGood, columnImprove, columnKudos},
		Cards: []domain.Card{
			{ID: "plain", ColumnID: columnGood.ID, Body: "Первая строка [ссылка](https://example.test)\n# заголовок\n- список", Position: &cardPosition, VoteCount: &twoVotes},
			groupedCard,
		},
		Themes:      []domain.Theme{{ID: "theme", ColumnID: columnGood.ID, Title: "Тема *важная*", Position: themePosition, Cards: []domain.Card{groupedCard}, VoteCount: &threeVotes}},
		ActionItems: []domain.ActionItem{{Body: "Договорённость: *важно*", ResponsibleName: "Саша [архив]"}},
	}
	messageOne := domain.Kudos{ID: "message-one", RecipientName: "Мария", Message: "Молодец! [текст](url)"}
	messageTwo := domain.Kudos{ID: "message-two", RecipientName: "Мария", Message: "Спасибо"}
	data := boardPageData{
		Board: board, Language: "ru", FacilitatorName: "Иван Петров",
		ResultsHighlights: buildResultsHighlights(&board),
		ResultsKudos:      []kudosRecipientGroup{{Name: "Мария", VoteCount: 1, Count: 2, Items: []domain.Kudos{messageOne, messageTwo}}},
		KudosReactions: map[domain.ID]kudosReactionMessageView{
			messageOne.ID: {Pills: []kudosReactionPillView{{Emoji: "👏", Count: 2}, {Emoji: "❤️", Count: 1}}},
		},
	}

	want, err := os.ReadFile(filepath.Join("testdata", "results-export.md"))
	require.NoError(t, err)
	require.Equal(t, string(want), renderResultsMarkdown(&data))
}

func resultHighlightIDs(highlights []resultsHighlight) []domain.ID {
	ids := make([]domain.ID, len(highlights))
	for index := range highlights {
		ids[index] = highlights[index].ID
	}
	return ids
}

func TestResultsExportContentDispositionUsesSafeRFC5987Filename(t *testing.T) {
	t.Parallel()
	got := resultsExportContentDisposition("Спринт/4: Итоги")
	require.Contains(t, got, "attachment; filename*=")
	require.Contains(t, got, "%D0%A1%D0%BF%D1%80%D0%B8%D0%BD%D1%82-4-")
	require.NotContains(t, got, "/")
}
