package web

import (
	"errors"
	"fmt"
	"html"
	"html/template"
	"strings"

	"github.com/fpawel/kudoretro/internal/app"
)

type controlHint struct {
	TitleKey string
	TextKey  string
}

var (
	errUnknownControlHint     = errors.New("unknown control hint")
	errTooManyControlHintArgs = errors.New("too many control hint arguments")
	errInvalidControlHintArg  = errors.New("invalid control hint argument")

	// Названия и пояснения собраны здесь, чтобы их можно было переводить вместе.
	controlHints = map[string]controlHint{
		"privacy":                     {"nav.privacy", "hint.privacy"},
		"brand-retrospectives":        {"nav.retrospectives", "hint.brand_retrospectives"},
		"logout":                      {"nav.logout", "hint.logout"},
		"members":                     {"nav.members", "hint.members"},
		"action-items":                {"nav.action_items", "hint.action_items"},
		"member-summary":              {"profile.summary", "hint.member_summary"},
		"theme":                       {"nav.theme", "hint.theme"},
		"language":                    {"nav.language", "hint.language"},
		"team-switcher":               {"nav.teams", "hint.team_switcher"},
		"retro-delete":                {"retros.delete", "hint.retro_delete"},
		"current-retro":               {"current_retro.title", "hint.current_retro"},
		"phase-steps":                 {"phase.steps", "hint.phase_steps"},
		"facilitator":                 {"facilitator.label", "hint.facilitator"},
		"facilitator-change":          {"facilitator.change", "hint.facilitator_change"},
		"collection-progress":         {"hint.collection_title", "hint.collection_progress"},
		"voting-progress":             {"hint.voting_progress_title", "hint.voting_progress"},
		"discussion-progress":         {"action_items.title", "hint.discussion_progress"},
		"grouping-progress":           {"hint.phase_grouping", "hint.grouping_progress"},
		"voting-not-done":             {"hint.voting_not_done_title", "hint.voting_not_done"},
		"new-retro":                   {"board.new_retro_title", "hint.new_retro"},
		"copy-results":                {"results.copy", "hint.copy_results"},
		"download-results":            {"results.download", "hint.download_results"},
		"copy-confluence-results":     {"results.copy_confluence", "hint.copy_confluence_results"},
		"download-confluence-results": {"results.download_confluence", "hint.download_confluence_results"},
		"confluence-mode":             {"admin.confluence_export", "hint.confluence_mode"},
		"confluence-user-save":        {"admin.confluence_user", "hint.confluence_user_save"},
		"add-action-item":             {"action_items.add", "hint.add_action_item"},
		"add-member":                  {"member.add_title", "hint.add_member"},
		"member-archive":              {"roster.archive", "hint.member_archive"},
		"member-name-save":            {"roster.save_name", "hint.member_name_save"},
		"member-job-title-save":       {"roster.save_job_title", "hint.member_job_title_save"},
		"member-profile":              {"hint.member_profile", "hint.member_profile"},
		"member-about-clear":          {"profile.about_clear", "hint.member_about_clear"},
		"activation-resend":           {"roster.resend_activation", "hint.member_activation_resend"},
		"admin-toggle":                {"roster.make_admin", "hint.admin_toggle"},
		"admin-revoke":                {"roster.revoke_admin", "hint.admin_toggle"},
		"card-delete":                 {"entry.delete", "hint.card_delete"},
		"entry-edit":                  {"entry.edit_card", "hint.entry_edit"},
		"entry-delete":                {"entry.delete", "hint.entry_delete"},
		"reaction-picker":             {"board.add_reaction", "hint.reaction_picker"},
		"vote-count":                  {"results.vote_total", "hint.vote_count"},
		"kudos-count":                 {"results.kudos_total", "hint.kudos_count"},
		"vote-add":                    {"votes.like", "hint.vote_add"},
		"vote-remove":                 {"votes.remove", "hint.vote_remove"},
		"vote-disabled":               {"hint.vote_disabled_title", "hint.vote_disabled"},
		"step-collect":                {"common.phase_collect", "hint.step_collect"},
		"step-grouping":               {"common.phase_grouping", "hint.step_grouping"},
		"step-voting":                 {"common.phase_voting", "hint.step_voting"},
		"step-discussion":             {"common.phase_discussion", "hint.step_discussion"},
		"step-results":                {"common.phase_results", "hint.step_results"},
		"save":                        {"action_items.save", "hint.save"},
		"cancel":                      {"common.cancel", "hint.cancel"},
		"last-admin":                  {"hint.last_admin_title", "hint.last_admin"},
		"archive-self":                {"hint.readonly_archive_title", "hint.archive_self"},
		"reaction-count":              {"board.reactions", "hint.reaction_count"},
		"avatar-delete":               {"profile.delete_photo", "hint.avatar_delete"},
		"group-drag":                  {"board.group_drag", "hint.group_drag"},
		"group-title-save":            {"board.save_group_title", "hint.group_title_save"},
		"retro-phase":                 {"hint.retro_phase_title", "hint.retro_phase"},
		"admin-badge":                 {"common.admin", "hint.admin_badge"},
		"tab-count":                   {"hint.roster_count", "hint.tab_count"},
		"collection-own-count":        {"hint.own_count_title", "hint.collection_own_count"},
		"vote-budget":                 {"hint.vote_remaining_title", "hint.vote_budget"},
		"kudos-messages":              {"results.kudos_total", "hint.kudos_count"},
		"reaction-add":                {"board.add_reaction", "hint.reaction_add"},
		"reaction-remove":             {"board.remove_reaction", "hint.reaction_remove"},
		"action-item-status":          {"action_items.done", "hint.action_item_status"},
		"action-item-readonly":        {"hint.action_item_readonly_title", "hint.action_item_readonly"},
		"collection-counts":           {"hint.collection_counts_title", "hint.collection_counts"},
	}
)

func hintAttrs(key string, arguments ...any) (template.HTMLAttr, error) {
	return hintAttrsLanguage(string(languageRussian), key, arguments...)
}

func hintAttrsLanguage(language, key string, arguments ...any) (template.HTMLAttr, error) {
	value, ok := controlHints[key]
	if !ok {
		return "", fmt.Errorf("%w: %q", errUnknownControlHint, key)
	}
	if len(arguments) > 1 {
		return "", fmt.Errorf("%w: %q", errTooManyControlHintArgs, key)
	}
	title := text(language, value.TitleKey)
	body := text(language, value.TextKey)
	if len(arguments) == 1 {
		switch argument := arguments[0].(type) {
		case int:
			title = fmt.Sprintf(title, argument)
		case app.Member:
			title = argument.DisplayName
			var details []string
			if argument.JobTitle != "" {
				details = append(details, fmt.Sprintf(text(language, "hint.member_job_title"), argument.JobTitle))
			}
			if argument.About != "" {
				details = append(details, fmt.Sprintf(text(language, "hint.member_about"), argument.About))
			}
			if len(details) == 0 {
				return "", fmt.Errorf("%w: member has no profile details", errInvalidControlHintArg)
			}
			body = strings.Join(details, "\n")
		default:
			return "", fmt.Errorf("%w for %q: %T", errInvalidControlHintArg, key, arguments[0])
		}
	}
	// #nosec G203 -- оба значения экранированы до сборки атрибутов.
	return template.HTMLAttr(`data-hint-key="` + html.EscapeString(key) + `" data-hint-title="` + html.EscapeString(title) + `" data-hint-text="` + html.EscapeString(body) + `"`), nil
}
