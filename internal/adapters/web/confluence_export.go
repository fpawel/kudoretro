package web

import (
	"fmt"
	"sort"
	"strings"
	"unicode"

	"github.com/fpawel/kudoretro/internal/app"
	"github.com/fpawel/kudoretro/internal/domain"
)

func renderResultsConfluence(data *boardPageData) string {
	lang := data.Language
	var output strings.Builder
	fmt.Fprintf(&output, "h1. %s\n\n", confluenceText(data.Board.Retro.Title))
	fmt.Fprintf(&output, "*%s:* %s\\\\\n", text(lang, "common.date_label"), formatDateOnly(data.Board.Retro.CreatedAt, lang))
	fmt.Fprintf(&output, "*%s:* %s\n\n", text(lang, "common.facilitator"), confluenceMember(data.Facilitator.ConfluenceUser, data.FacilitatorName, data.ConfluenceMode))

	sections := resultsExportSections(data)
	for sectionIndex := range sections {
		section := &sections[sectionIndex]
		fmt.Fprintf(&output, "h2. %s\n\n", confluenceText(section.Title))
		for index := range section.Themes {
			theme := &section.Themes[index]
			themeTitle := theme.Title
			if themeTitle == "" {
				themeTitle = text(lang, "common.theme_fallback")
			}
			if votes := resultVoteCount(theme.VoteCount); votes > 0 {
				fmt.Fprintf(&output, "* *%s, %s:* %s (%s)\n", voteCountLabel(votes, lang), text(lang, "common.group_label"), confluenceText(themeTitle), cardCountLabel(len(theme.Cards), lang))
			} else {
				fmt.Fprintf(&output, "* *%s:* %s (%s)\n", text(lang, "results.group_label"), confluenceText(themeTitle), cardCountLabel(len(theme.Cards), lang))
			}
			cards := append([]domain.Card(nil), theme.Cards...)
			sort.Slice(cards, func(left, right int) bool {
				return resultEntryLess(resultVoteCount(cards[left].VoteCount), cardPosition(&cards[left]), cards[left].ID, resultVoteCount(cards[right].VoteCount), cardPosition(&cards[right]), cards[right].ID)
			})
			for cardIndex := range cards {
				writeConfluenceCard(&output, &cards[cardIndex], "**", lang)
			}
		}
		for index := range section.Cards {
			writeConfluenceCard(&output, &section.Cards[index], "*", lang)
		}
		output.WriteByte('\n')
	}

	fmt.Fprintf(&output, "h2. %s\n\n", text(lang, "results.sprint_kudos"))
	for groupIndex := range data.ResultsKudos {
		group := &data.ResultsKudos[groupIndex]
		fmt.Fprintf(&output, "* *%s* (%s, %s)\n", confluenceMember(group.Avatar.ConfluenceUser, group.Name, data.ConfluenceMode), voteCountLabel(group.VoteCount, lang), kudosCountLabel(group.Count, lang))
		for itemIndex := range group.Items {
			item := &group.Items[itemIndex]
			fmt.Fprintf(&output, "** %s", confluenceText(item.Message))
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

	fmt.Fprintf(&output, "\nh2. %s\n\n", text(lang, "action_items.title"))
	if len(data.Board.ActionItems) == 0 {
		fmt.Fprintf(&output, "%s\n", text(lang, "results.empty_action_items"))
	} else {
		for index := range data.Board.ActionItems {
			item := &data.Board.ActionItems[index]
			status := "☐"
			if item.Completed {
				status = "☑"
			}
			fmt.Fprintf(&output, "# %s %s", status, confluenceText(item.Body))
			if item.ResponsibleName != "" {
				member := data.ActionItemMemberAvatars[item.ResponsibleMemberID]
				fmt.Fprintf(&output, " (%s: %s)", text(lang, "common.owner"), confluenceMember(member.ConfluenceUser, item.ResponsibleName, data.ConfluenceMode))
			}
			output.WriteByte('\n')
		}
	}
	return output.String()
}

func writeConfluenceCard(output *strings.Builder, card *domain.Card, listPrefix, language string) {
	if votes := resultVoteCount(card.VoteCount); votes > 0 {
		fmt.Fprintf(output, "%s *%s:* %s\n", listPrefix, voteCountLabel(votes, language), confluenceText(card.Body))
		return
	}
	fmt.Fprintf(output, "%s %s\n", listPrefix, confluenceText(card.Body))
}

func confluenceMember(confluenceUser, displayName, mode string) string {
	if confluenceUser == "" {
		return confluenceText(displayName)
	}
	if mode == app.ConfluenceModeCloud {
		return "[~accountid:" + confluenceUser + "]"
	}
	return "[~" + confluenceUser + "]"
}

func confluenceText(value string) string {
	var output strings.Builder
	for _, char := range value {
		if unicode.IsControl(char) {
			if char == '\n' || char == '\r' || char == '\t' {
				output.WriteByte(' ')
			}
			continue
		}
		switch char {
		case '[':
			output.WriteRune('［')
		case ']':
			output.WriteRune('］')
		case '{':
			output.WriteRune('｛')
		case '}':
			output.WriteRune('｝')
		case '|':
			output.WriteRune('｜')
		case '*':
			output.WriteRune('＊')
		case '_':
			output.WriteRune('＿')
		case '-':
			output.WriteRune('－')
		case '+':
			output.WriteRune('＋')
		case '^':
			output.WriteRune('＾')
		case '~':
			output.WriteRune('～')
		case '#':
			output.WriteRune('＃')
		case '.':
			output.WriteRune('．')
		case '!':
			output.WriteRune('！')
		case '<':
			output.WriteRune('＜')
		case '>':
			output.WriteRune('＞')
		case '`':
			output.WriteRune('｀')
		case '\\':
			output.WriteRune('＼')
		case '&':
			output.WriteRune('＆')
		case '@':
			output.WriteRune('＠')
		case ':':
			output.WriteRune('：')
		case '/':
			output.WriteRune('／')
		case '?':
			output.WriteRune('？')
		case '=':
			output.WriteRune('＝')
		default:
			output.WriteRune(char)
		}
	}
	return strings.TrimSpace(output.String())
}
