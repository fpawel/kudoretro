package web

import (
	"errors"
	"fmt"
	"net/http"
	"net/url"

	"github.com/fpawel/kudoretro/internal/app"
	"github.com/fpawel/kudoretro/internal/domain"
)

func (h *Handler) teamActionItemsPage(w http.ResponseWriter, r *http.Request) {
	sess, ok := h.authorizeMember(w, r)
	if !ok {
		return
	}
	data, err := h.teamActionItemsData(r, &sess, actionItemStatusFilter(r.URL.Query().Get("status")))
	if err != nil {
		internalError(w, r, "Failed to load team action items", err)
		return
	}
	h.renderWithSession(r.Context(), w, "team_action_items.html", data, &sess)
}

func (h *Handler) toggleTeamActionItem(w http.ResponseWriter, r *http.Request) {
	sess, ok := h.authorizeActionItemTogglePost(w, r)
	if !ok {
		return
	}
	itemID, valid := requireFormID(w, r, "action_item_id")
	if !valid {
		return
	}
	source, valid := requireFormEnum(w, r, "source", "team", "board")
	if !valid {
		return
	}
	status, valid := optionalFormEnum(w, r, "status", "open", "done", "all")
	if !valid {
		return
	}
	completed, valid := requireCheckboxBool(w, r, "completed")
	if !valid {
		return
	}
	item, err := h.retros.TeamActionItem(r.Context(), sess.TeamID, itemID)
	if errors.Is(err, app.ErrActionItemNotFound) {
		http.Error(w, text(pageLanguage(r), "error.action_item_deleted"), http.StatusNotFound)
		return
	}
	if err != nil {
		internalError(w, r, "Failed to load action item before completion change", err)
		return
	}
	retros, err := h.retros.List(r.Context(), sess.TeamID)
	if err != nil {
		internalError(w, r, "Failed to check action item completion permissions", err)
		return
	}
	if !canToggleActionItemStatus(&sess.Member, &item, retros) {
		http.Error(w, text(pageLanguage(r), "error.action_item_permission"), http.StatusForbidden)
		return
	}
	if err := h.retros.SetActionItemCompleted(r.Context(), sess.TeamID, itemID, completed); err != nil {
		if errors.Is(err, app.ErrActionItemNotFound) {
			http.Error(w, text(pageLanguage(r), "error.action_item_deleted"), http.StatusNotFound)
			return
		}
		internalError(w, r, "Failed to change action item completion", err)
		return
	}

	if source == "team" {
		status = actionItemStatusFilter(status)
		if r.Header.Get("HX-Request") != "true" {
			http.Redirect(w, r, "/action-items?status="+url.QueryEscape(status), http.StatusSeeOther)
			return
		}
		data, err := h.teamActionItemsData(r, &sess, status)
		if err != nil {
			internalError(w, r, "Failed to refresh team action items", err)
			return
		}
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		if err := h.page.ExecuteTemplate(w, "team-action-items-list", data); err != nil {
			internalError(w, r, "Failed to render team action item list", err)
		}
		return
	}
	if source == "board" {
		if r.Header.Get("HX-Request") == "true" {
			w.WriteHeader(http.StatusNoContent)
			return
		}
		http.Redirect(w, r, "/retrospectives/"+url.PathEscape(string(item.RetroID))+"#tab-action-items", http.StatusSeeOther)
		return
	}
	if r.Header.Get("HX-Request") == "true" {
		w.WriteHeader(http.StatusNoContent)
		return
	}
	http.Redirect(w, r, "/action-items?status="+url.QueryEscape(actionItemStatusFilter(status)), http.StatusSeeOther)
}

func (h *Handler) teamActionItemsData(r *http.Request, sess *session, status string) (teamActionItemsPageData, error) {
	status = actionItemStatusFilter(status)
	allItems, err := h.retros.ListTeamActionItems(r.Context(), sess.TeamID, "all", "")
	if err != nil {
		return teamActionItemsPageData{}, fmt.Errorf("list team action items: %w", err)
	}
	retros, err := h.retros.List(r.Context(), sess.TeamID)
	if err != nil {
		return teamActionItemsPageData{}, fmt.Errorf("list retrospectives for action item permissions: %w", err)
	}
	members, err := h.teams.ListMembers(r.Context(), sess.TeamID)
	if err != nil {
		return teamActionItemsPageData{}, fmt.Errorf("list team members for action items: %w", err)
	}
	openCount, doneCount := 0, 0
	items := make([]domain.ActionItem, 0, len(allItems))
	for i := range allItems {
		item := allItems[i]
		if item.Completed {
			doneCount++
		} else {
			openCount++
		}
		if status == "all" || (status == "done" && item.Completed) || (status == "open" && !item.Completed) {
			items = append(items, item)
		}
	}
	data := teamActionItemsPageData{
		TeamName: sess.TeamName, Language: pageLanguage(r), CSRF: sess.CSRF, Status: status,
		Items: items, Members: make(map[domain.ID]app.Member, len(members)),
		ActionItemToggleAllowed: make(map[domain.ID]bool, len(items)),
	}
	data.FilterTabs = linkTabListData{
		Label: text(data.Language, "action_items.filter"),
		Tabs: []linkTabData{
			{Label: text(data.Language, "action_items.open_plural"), Href: "/action-items?status=open", Count: openCount, Current: status == "open"},
			{Label: text(data.Language, "action_items.done_plural"), Href: "/action-items?status=done", Count: doneCount, Current: status == "done"},
			{Label: text(data.Language, "action_items.all_short"), Href: "/action-items?status=all", Count: len(allItems), Current: status == "all"},
		},
	}
	groupIndexes := make(map[domain.ID]int)
	for i := range items {
		item := &items[i]
		groupIndex, ok := groupIndexes[item.RetroID]
		if !ok {
			groupIndex = len(data.Groups)
			groupIndexes[item.RetroID] = groupIndex
			data.Groups = append(data.Groups, teamActionItemGroup{
				RetroID: item.RetroID, RetroTitle: item.RetroTitle, RetroCreatedAt: item.RetroCreatedAt,
			})
		}
		data.Groups[groupIndex].Items = append(data.Groups[groupIndex].Items, *item)
	}
	for i := range members {
		data.Members[members[i].ID] = members[i]
	}
	for i := range items {
		data.ActionItemToggleAllowed[items[i].ID] = canToggleActionItemStatus(&sess.Member, &items[i], retros)
	}
	return data, nil
}

func (h *Handler) authorizeActionItemTogglePost(w http.ResponseWriter, r *http.Request) (session, bool) {
	sess, ok := h.authorizeMember(w, r)
	if !ok {
		return session{}, false
	}
	if err := r.ParseForm(); err != nil {
		writeFormError(w, r)
		return session{}, false
	}
	if !validFormCSRF(r, sess.CSRF) {
		http.Error(w, text(pageLanguage(r), "error.forbidden"), http.StatusForbidden)
		return session{}, false
	}
	return sess, true
}

func actionItemStatusFilter(value string) string {
	if validFormEnum(value, "done", "all") {
		return value
	}
	return "open"
}

func canToggleActionItemStatus(member *app.Member, item *domain.ActionItem, retros []app.RetrospectiveListItem) bool {
	if canManageTeam(member) || item.ResponsibleMemberID == member.ID || item.RetroFacilitatorMemberID == member.ID {
		return true
	}
	for i := range retros {
		if retros[i].Retro.Phase != domain.PhaseResults && canFacilitate(member, &retros[i].Retro) {
			return true
		}
	}
	return false
}
