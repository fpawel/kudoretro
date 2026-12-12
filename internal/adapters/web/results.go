package web

import (
	"fmt"
	"sort"
	"strings"
	"unicode"

	"github.com/fpawel/kudoretro/internal/domain"
)

type resultsHighlight struct {
	ID        domain.ID
	ColumnID  domain.ID
	Column    string
	Position  int
	Votes     int
	IsTheme   bool
	Title     string
	CardCount int
	CardBody  string
}

func buildResultsHighlights(board *domain.RetroBoard) []resultsHighlight {
	return buildResultsHighlightsLimit(board, 10)
}

func buildAllResultsHighlights(board *domain.RetroBoard) []resultsHighlight {
	return buildResultsHighlightsLimit(board, 0)
}

func buildResultsHighlightsLimit(board *domain.RetroBoard, limit int) []resultsHighlight {
	grouped := make(map[domain.ID]bool)
	for _, theme := range board.Themes {
		for _, card := range theme.Cards {
			grouped[card.ID] = true
		}
	}

	columnTitles := make(map[domain.ID]string, len(board.Columns))
	for _, column := range board.Columns {
		columnTitles[column.ID] = column.Title
	}

	var highlights []resultsHighlight
	for _, theme := range board.Themes {
		votes := resultVoteCount(theme.VoteCount)
		if votes == 0 {
			continue
		}
		highlights = append(highlights, resultsHighlight{
			ID: theme.ID, ColumnID: theme.ColumnID, Column: columnTitles[theme.ColumnID],
			Position: theme.Position, Votes: votes, IsTheme: true, Title: theme.Title,
			CardCount: len(theme.Cards),
		})
	}
	for _, card := range board.Cards {
		votes := resultVoteCount(card.VoteCount)
		if votes == 0 || grouped[card.ID] {
			continue
		}
		position := 0
		if card.Position != nil {
			position = *card.Position
		}
		highlights = append(highlights, resultsHighlight{
			ID: card.ID, ColumnID: card.ColumnID, Column: columnTitles[card.ColumnID],
			Position: position, Votes: votes, CardBody: card.Body,
		})
	}
	sort.Slice(highlights, func(left, right int) bool {
		first, second := highlights[left], highlights[right]
		if first.Votes != second.Votes {
			return first.Votes > second.Votes
		}
		if first.ColumnID != second.ColumnID {
			firstColumn, secondColumn := columnPosition(board.Columns, first.ColumnID), columnPosition(board.Columns, second.ColumnID)
			if firstColumn != secondColumn {
				return firstColumn < secondColumn
			}
		}
		if first.Position != second.Position {
			return first.Position < second.Position
		}
		return first.ID < second.ID
	})
	if limit > 0 && len(highlights) > limit {
		highlights = highlights[:limit]
	}
	return highlights
}

func resultVoteCount(count *int) int {
	if count == nil {
		return 0
	}
	return *count
}

func columnPosition(columns []domain.RetroColumn, id domain.ID) int {
	for _, column := range columns {
		if column.ID == id {
			return column.Position
		}
	}
	return 0
}

func sortResultsKudos(groups []kudosRecipientGroup) {
	sort.Slice(groups, func(left, right int) bool {
		first, second := groups[left], groups[right]
		if first.VoteCount != second.VoteCount {
			return first.VoteCount > second.VoteCount
		}
		if first.Count != second.Count {
			return first.Count > second.Count
		}
		return first.Name < second.Name
	})
}

func renderResultsMarkdown(data *boardPageData) string {
	var output strings.Builder
	fmt.Fprintf(&output, "# %s\n\n", markdownText(data.Board.Retro.Title, " "))
	fmt.Fprintf(&output, "Дата: %s\n\n", data.Board.Retro.CreatedAt.In(displayLocation()).Format("02.01.2006"))
	fmt.Fprintf(&output, "Ведущий: %s\n\n", markdownText(data.FacilitatorName, " "))

	itemsByColumn := make(map[domain.ID][]resultsHighlight)
	for _, item := range data.ResultsHighlights {
		itemsByColumn[item.ColumnID] = append(itemsByColumn[item.ColumnID], item)
	}
	for _, column := range data.Board.Columns {
		if column.Kind != domain.ColumnRegular || len(itemsByColumn[column.ID]) == 0 {
			continue
		}
		fmt.Fprintf(&output, "## %s\n\n", markdownText(column.Title, " "))
		for _, item := range itemsByColumn[column.ID] {
			if item.IsTheme {
				fmt.Fprintf(&output, "- **%s, группа:** %s (%s)\n", voteCountLabel(item.Votes), markdownText(item.Title, "\\\n  "), cardCountLabel(item.CardCount, data.Language))
				continue
			}
			fmt.Fprintf(&output, "- **%s:** %s\n", voteCountLabel(item.Votes), markdownText(item.CardBody, "\\\n  "))
		}
		output.WriteByte('\n')
	}

	output.WriteString("## Kudos спринта\n\n")
	for groupIndex := range data.ResultsKudos {
		group := &data.ResultsKudos[groupIndex]
		fmt.Fprintf(&output, "- **%s** (%s, %s)\n", markdownText(group.Name, " "), voteCountLabel(group.VoteCount), kudosCountLabel(group.Count, data.Language))
		for itemIndex := range group.Items {
			item := &group.Items[itemIndex]
			fmt.Fprintf(&output, "  - %s", markdownText(item.Message, "\\\n    "))
			if reactions := data.KudosReactions[item.ID].Pills; len(reactions) > 0 {
				output.WriteString(" (реакции: ")
				for index, reaction := range reactions {
					if index > 0 {
						output.WriteString(", ")
					}
					fmt.Fprintf(&output, "%s %d", reaction.Emoji, reaction.Count)
				}
				output.WriteByte(')')
			}
			output.WriteByte('\n')
		}
	}
	if len(data.ResultsKudos) == 0 {
		output.WriteString("Пока нет kudos.\n")
	}
	output.WriteString("\n## Договорённости\n\n")
	if len(data.Board.ActionItems) == 0 {
		output.WriteString("Пока нет договорённостей.\n")
	} else {
		for index, item := range data.Board.ActionItems {
			fmt.Fprintf(&output, "%d. %s", index+1, markdownText(item.Body, "\\\n   "))
			if item.ResponsibleName != "" {
				fmt.Fprintf(&output, "\n   Ответственный: %s", markdownText(item.ResponsibleName, "   "))
			}
			output.WriteByte('\n')
		}
	}
	return output.String()
}

func markdownText(value, newlineReplacement string) string {
	var escaped strings.Builder
	for _, char := range value {
		if char == '\n' || char == '\r' {
			escaped.WriteString(newlineReplacement)
			continue
		}
		if strings.ContainsRune("\\`*_{}[]<>()#+-.!|~", char) {
			escaped.WriteByte('\\')
		}
		escaped.WriteRune(char)
	}
	return escaped.String()
}

func resultsExportContentDisposition(title string) string {
	var filename strings.Builder
	for _, char := range title {
		if unicode.IsControl(char) || strings.ContainsRune("/\\:", char) {
			filename.WriteByte('-')
			continue
		}
		filename.WriteRune(char)
	}
	name := strings.Trim(filename.String(), " .")
	if name == "" {
		name = "Итоги ретро"
	}
	return "attachment; filename*=UTF-8''" + rfc5987Escape(name+".md")
}

func rfc5987Escape(value string) string {
	const attrChars = "!#$&+-.^_`|~"
	var escaped strings.Builder
	for _, valueByte := range []byte(value) {
		if valueByte >= 'a' && valueByte <= 'z' || valueByte >= 'A' && valueByte <= 'Z' || valueByte >= '0' && valueByte <= '9' || strings.ContainsRune(attrChars, rune(valueByte)) {
			escaped.WriteByte(valueByte)
			continue
		}
		fmt.Fprintf(&escaped, "%%%02X", valueByte)
	}
	return escaped.String()
}
