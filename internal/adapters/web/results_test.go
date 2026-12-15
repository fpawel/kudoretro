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

func TestResultsHighlightsAreLimitedToTen(t *testing.T) {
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
}

func TestRenderResultsMarkdownGolden(t *testing.T) {
	t.Setenv("TZ", "UTC")
	twoVotes, threeVotes := 2, 3
	cardPosition, themePosition := 1, 0
	columnGood := domain.RetroColumn{ID: "good", Title: "Что прошло хорошо?", Kind: domain.ColumnRegular, Position: 0}
	columnImprove := domain.RetroColumn{ID: "improve", Title: "Что улучшить?", Kind: domain.ColumnRegular, Position: 1}
	columnKudos := domain.RetroColumn{ID: "kudos", Title: "Kudos", Kind: domain.ColumnKudos, Position: 2}
	groupedCard := domain.Card{ID: "grouped", ColumnID: columnGood.ID, Body: "Карточка под названием", Position: &cardPosition, VoteCount: &twoVotes}
	untitledCardFirst := domain.Card{ID: "untitled-first", ColumnID: columnGood.ID, Body: "Первая запись без заголовка", Position: &themePosition, VoteCount: &twoVotes}
	untitledCardSecond := domain.Card{ID: "untitled-second", ColumnID: columnGood.ID, Body: "Вторая запись в теме", Position: &cardPosition}
	noVotePosition := 2
	board := domain.RetroBoard{
		Retro:   domain.Retrospective{Title: "Спринт #42 [финал]", CreatedAt: time.Date(2026, 12, 12, 10, 0, 0, 0, time.UTC)},
		Columns: []domain.RetroColumn{columnGood, columnImprove, columnKudos},
		Cards: []domain.Card{
			{ID: "plain", ColumnID: columnGood.ID, Body: "Первая строка [ссылка](https://example.test)\n# заголовок\n- список", Position: &cardPosition, VoteCount: &twoVotes},
			{ID: "plain-empty", ColumnID: columnGood.ID, Body: "Карточка без голосов", Position: &noVotePosition},
			groupedCard,
			untitledCardFirst,
			untitledCardSecond,
		},
		Themes: []domain.Theme{{ID: "theme", ColumnID: columnGood.ID, Title: "Тема *важная*", Position: themePosition, Cards: []domain.Card{groupedCard}, VoteCount: &threeVotes}, {ID: "theme-untitled", ColumnID: columnGood.ID, Position: 1, Cards: []domain.Card{untitledCardFirst, untitledCardSecond}, VoteCount: &twoVotes}, {ID: "theme-empty", ColumnID: columnImprove.ID, Title: "Группа без голосов", Position: 0}},
		ActionItems: []domain.ActionItem{
			{Body: "Договорённость: *важно*", ResponsibleName: "Саша [архив]"},
			{Body: "Завершённая договорённость", Completed: true},
		},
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

func TestRenderResultsMarkdownEnglish(t *testing.T) {
	t.Parallel()
	data := boardPageData{
		Language: "en",
		Board: domain.RetroBoard{
			Retro:       domain.Retrospective{Title: "Sprint 12", CreatedAt: time.Date(2026, 12, 12, 10, 0, 0, 0, time.UTC)},
			Columns:     []domain.RetroColumn{{ID: "column", Title: "Went well?", Kind: domain.ColumnRegular}},
			ActionItems: []domain.ActionItem{{Body: "Document the release", ResponsibleName: "Sam", Completed: true}},
		},
		FacilitatorName: "Alex",
		ResultsKudos:    []kudosRecipientGroup{{Name: "Jordan", VoteCount: 2, Count: 1, Items: []domain.Kudos{{ID: "kudos", Message: "Thanks for the review"}}}},
	}
	markdown := renderResultsMarkdown(&data)
	require.Contains(t, markdown, "# Sprint 12")
	require.Contains(t, markdown, "## Went well?")
	require.Contains(t, markdown, "## Sprint kudos")
	require.Contains(t, markdown, "## Action items")
	require.Contains(t, markdown, "[x] Document the release")
	require.NotRegexp(t, `[А-Яа-яЁё]`, markdown)
}

func TestResultsHighlightsUseFirstCardAsUntitledThemeLabel(t *testing.T) {
	t.Parallel()
	positionFirst, positionSecond := 0, 1
	votes := 1
	column := domain.RetroColumn{ID: "column", Title: "Column", Kind: domain.ColumnRegular}
	board := domain.RetroBoard{
		Columns: []domain.RetroColumn{column},
		Themes: []domain.Theme{
			{ID: "named", ColumnID: column.ID, Title: "Named theme", Cards: []domain.Card{{ID: "single", Body: "Only card", Position: &positionFirst}}, VoteCount: &votes},
			{ID: "unnamed", ColumnID: column.ID, Cards: []domain.Card{{ID: "first", Body: "First card", Position: &positionFirst}, {ID: "second", Body: "Second card", Position: &positionSecond}}, VoteCount: &votes},
		},
	}
	highlights := buildResultsHighlights(&board)
	require.Len(t, highlights, 2)
	require.Equal(t, "Named theme", highlights[0].Title)
	require.Equal(t, []string{"Only card"}, highlights[0].ThemeCardBodies)
	require.Equal(t, "First card", highlights[1].Title)
	require.Equal(t, []string{"Second card"}, highlights[1].ThemeCardBodies)
}

func TestMarkdownTextEscapesOnlyMarkdownSyntax(t *testing.T) {
	t.Parallel()
	got := markdownText("Молодец! example.test (x) - обычный дефис\\\n# заголовок\n- список\n+ пункт\n> цитата\n1. список\n2) список\n[ссылка](url)\n*жирный* _курсив_ `код` a|b <tag>", "\n")
	require.Equal(t, "Молодец! example.test (x) - обычный дефис\\\\\n\\# заголовок\n\\- список\n\\+ пункт\n\\> цитата\n1\\. список\n2\\) список\n\\[ссылка\\](url)\n\\*жирный\\* \\_курсив\\_ \\`код\\` a\\|b \\<tag>", got)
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
	got := resultsExportContentDisposition("Спринт/4: Итоги", "ru")
	require.Contains(t, got, "attachment; filename*=")
	require.Contains(t, got, "%D0%A1%D0%BF%D1%80%D0%B8%D0%BD%D1%82-4-")
	require.NotContains(t, got, "/")
}
