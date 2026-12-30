package web

import (
	"fmt"
	"sort"
	"strings"
	"unicode"

	"github.com/fpawel/kudoretro/internal/domain"
)

type resultsHighlight struct {
	ID              domain.ID
	ColumnID        domain.ID
	Column          string
	Position        int
	Votes           int
	IsTheme         bool
	Title           string
	CardCount       int
	CardBody        string
	ThemeCardBodies []string
}

type resultsExportSection struct {
	Column domain.RetroColumn
	Title  string
	Themes []domain.Theme
	Cards  []domain.Card
}

func resultsExportSections(data *boardPageData) []resultsExportSection {
	grouped := make(map[domain.ID]bool)
	for _, theme := range data.Board.Themes {
		for _, card := range theme.Cards {
			grouped[card.ID] = true
		}
	}
	sections := make([]resultsExportSection, 0, len(data.Board.Columns))
	for _, column := range data.Board.Columns {
		if column.Kind != domain.ColumnRegular {
			continue
		}
		section := resultsExportSection{Column: column, Title: columnTitle(data.Language, column)}
		for _, theme := range data.Board.Themes {
			if theme.ColumnID == column.ID {
				section.Themes = append(section.Themes, theme)
			}
		}
		sort.Slice(section.Themes, func(left, right int) bool {
			return resultEntryLess(resultVoteCount(section.Themes[left].VoteCount), section.Themes[left].Position, section.Themes[left].ID, resultVoteCount(section.Themes[right].VoteCount), section.Themes[right].Position, section.Themes[right].ID)
		})
		for _, card := range data.Board.Cards {
			if card.ColumnID == column.ID && !grouped[card.ID] {
				section.Cards = append(section.Cards, card)
			}
		}
		sort.Slice(section.Cards, func(left, right int) bool {
			return resultEntryLess(resultVoteCount(section.Cards[left].VoteCount), cardPosition(&section.Cards[left]), section.Cards[left].ID, resultVoteCount(section.Cards[right].VoteCount), cardPosition(&section.Cards[right]), section.Cards[right].ID)
		})
		sections = append(sections, section)
	}
	return sections
}

func buildResultsHighlights(board *domain.RetroBoard) []resultsHighlight {
	return buildResultsHighlightsLanguage(board, 10, string(languageRussian))
}

func buildResultsHighlightsLanguage(board *domain.RetroBoard, limit int, language string) []resultsHighlight {
	grouped := make(map[domain.ID]bool)
	for _, theme := range board.Themes {
		for _, card := range theme.Cards {
			grouped[card.ID] = true
		}
	}

	columnTitles := make(map[domain.ID]string, len(board.Columns))
	for _, column := range board.Columns {
		columnTitles[column.ID] = columnTitle(language, column)
	}

	var highlights []resultsHighlight
	for _, theme := range board.Themes {
		votes := resultVoteCount(theme.VoteCount)
		if votes == 0 {
			continue
		}
		cards := append([]domain.Card(nil), theme.Cards...)
		sort.Slice(cards, func(left, right int) bool {
			if cardPosition(&cards[left]) != cardPosition(&cards[right]) {
				return cardPosition(&cards[left]) < cardPosition(&cards[right])
			}
			return cards[left].ID < cards[right].ID
		})
		displayTitle := theme.Title
		firstAdditionalCard := 0
		if displayTitle == "" {
			displayTitle = text(language, "common.theme_fallback")
			if len(cards) > 0 {
				displayTitle = cards[0].Body
				firstAdditionalCard = 1
			}
		}
		cardBodies := make([]string, 0, len(cards)-firstAdditionalCard)
		for _, card := range cards[firstAdditionalCard:] {
			cardBodies = append(cardBodies, card.Body)
		}
		highlights = append(highlights, resultsHighlight{
			ID: theme.ID, ColumnID: theme.ColumnID, Column: columnTitles[theme.ColumnID],
			Position: theme.Position, Votes: votes, IsTheme: true, Title: displayTitle,
			CardCount: len(theme.Cards), ThemeCardBodies: cardBodies,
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
	lang := data.Language
	var output strings.Builder
	fmt.Fprintf(&output, "# %s\n\n", markdownText(data.Board.Retro.Title, " "))
	fmt.Fprintf(&output, "%s: %s\n\n", text(lang, "common.date_label"), formatDateOnly(data.Board.Retro.CreatedAt, lang))
	fmt.Fprintf(&output, "%s: %s\n\n", text(lang, "common.facilitator"), markdownText(data.FacilitatorName, " "))

	sections := resultsExportSections(data)
	for sectionIndex := range sections {
		section := &sections[sectionIndex]
		fmt.Fprintf(&output, "## %s\n\n", markdownText(section.Title, " "))
		for _, theme := range section.Themes {
			themeTitle := theme.Title
			if themeTitle == "" {
				themeTitle = text(lang, "common.theme_fallback")
			}
			if votes := resultVoteCount(theme.VoteCount); votes > 0 {
				fmt.Fprintf(&output, "- **%s, %s:** %s (%s)\n", voteCountLabel(votes, lang), text(lang, "common.group_label"), markdownText(themeTitle, "\\\n  "), cardCountLabel(len(theme.Cards), lang))
			} else {
				fmt.Fprintf(&output, "- **%s:** %s (%s)\n", text(lang, "results.group_label"), markdownText(themeTitle, "\\\n  "), cardCountLabel(len(theme.Cards), lang))
			}
			cards := append([]domain.Card(nil), theme.Cards...)
			sort.Slice(cards, func(left, right int) bool {
				return resultEntryLess(resultVoteCount(cards[left].VoteCount), cardPosition(&cards[left]), cards[left].ID, resultVoteCount(cards[right].VoteCount), cardPosition(&cards[right]), cards[right].ID)
			})
			for index := range cards {
				writeMarkdownCard(&output, &cards[index], "  ", lang)
			}
		}
		for index := range section.Cards {
			writeMarkdownCard(&output, &section.Cards[index], "", lang)
		}
		output.WriteByte('\n')
	}

	fmt.Fprintf(&output, "## %s\n\n", text(lang, "results.sprint_kudos"))
	for groupIndex := range data.ResultsKudos {
		group := &data.ResultsKudos[groupIndex]
		fmt.Fprintf(&output, "- **%s** (%s, %s)\n", markdownText(group.Name, " "), voteCountLabel(group.VoteCount, lang), kudosCountLabel(group.Count, lang))
		for itemIndex := range group.Items {
			item := &group.Items[itemIndex]
			fmt.Fprintf(&output, "  - %s", markdownText(item.Message, "\\\n    "))
			if reactions := data.KudosReactions[item.ID].Pills; len(reactions) > 0 {
				fmt.Fprintf(&output, " (%s: ", text(lang, "common.reactions_label"))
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
		fmt.Fprintf(&output, "%s\n", text(lang, "results.empty_kudos"))
	}
	fmt.Fprintf(&output, "\n## %s\n\n", text(lang, "action_items.title"))
	if len(data.Board.ActionItems) == 0 {
		fmt.Fprintf(&output, "%s\n", text(lang, "results.empty_action_items"))
	} else {
		for index := range data.Board.ActionItems {
			item := &data.Board.ActionItems[index]
			state := "[ ]"
			if item.Completed {
				state = "[x]"
			}
			fmt.Fprintf(&output, "%d. %s %s", index+1, state, markdownText(item.Body, "\\\n   "))
			if item.ResponsibleName != "" {
				fmt.Fprintf(&output, "\n   %s: %s", text(lang, "common.owner"), markdownText(item.ResponsibleName, "   "))
			}
			output.WriteByte('\n')
		}
	}
	return output.String()
}

func markdownText(value, newlineReplacement string) string {
	var escaped strings.Builder
	lines := strings.Split(strings.ReplaceAll(strings.ReplaceAll(value, "\r\n", "\n"), "\r", "\n"), "\n")
	for lineIndex, line := range lines {
		if lineIndex > 0 {
			escaped.WriteString(newlineReplacement)
		}
		listMarker := markdownListMarkerIndex(line)
		for index, char := range line {
			if strings.ContainsRune("\\`*_[]<|", char) || index == listMarker && strings.ContainsRune("#-+>", char) || (index == listMarker && (char == '.' || char == ')')) {
				escaped.WriteByte('\\')
			}
			escaped.WriteRune(char)
		}
	}
	return escaped.String()
}

func markdownListMarkerIndex(line string) int {
	index := 0
	for index < len(line) && index < 3 && line[index] == ' ' {
		index++
	}
	if index >= len(line) {
		return -1
	}
	if strings.ContainsRune("#-+>", rune(line[index])) && (index+1 == len(line) || line[index+1] == ' ' || line[index+1] == '\t') {
		return index
	}
	end := index
	for end < len(line) && line[end] >= '0' && line[end] <= '9' {
		end++
	}
	if end == index || end >= len(line) || line[end] != '.' && line[end] != ')' {
		return -1
	}
	if end+1 == len(line) || line[end+1] == ' ' || line[end+1] == '\t' {
		return end
	}
	return -1
}

func cardPosition(card *domain.Card) int {
	if card.Position == nil {
		return 0
	}
	return *card.Position
}

func resultEntryLess(leftVotes, leftPosition int, leftID domain.ID, rightVotes, rightPosition int, rightID domain.ID) bool {
	if leftVotes != rightVotes {
		return leftVotes > rightVotes
	}
	if leftPosition != rightPosition {
		return leftPosition < rightPosition
	}
	return leftID < rightID
}

func writeMarkdownCard(output *strings.Builder, card *domain.Card, indent, language string) {
	if votes := resultVoteCount(card.VoteCount); votes > 0 {
		fmt.Fprintf(output, "%s- **%s:** %s\n", indent, voteCountLabel(votes, language), markdownText(card.Body, "\\\n"+indent+"  "))
		return
	}
	fmt.Fprintf(output, "%s- %s\n", indent, markdownText(card.Body, "\\\n"+indent+"  "))
}

func resultsExportContentDisposition(title, locale string) string {
	return resultsExportContentDispositionExt(title, locale, ".md")
}

func resultsExportContentDispositionExt(title, locale, extension string) string {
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
		name = text(locale, "page.title_results")
	}
	return "attachment; filename*=UTF-8''" + rfc5987Escape(name+extension)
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
