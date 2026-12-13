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
	source := r.FormValue("source")
	if source != "team" && source != "board" {
		http.Error(w, "Не удалось изменить состояние договорённости. Обновите страницу и попробуйте ещё раз.", http.StatusBadRequest)
		return
	}
	status := r.FormValue("status")
	if status != "" && status != "open" && status != "done" && status != "all" {
		http.Error(w, "Не удалось изменить состояние договорённости. Обновите страницу и попробуйте ещё раз.", http.StatusBadRequest)
		return
	}
	completed, valid := actionItemCompletionTarget(r)
	if !valid {
		http.Error(w, "Не удалось изменить состояние договорённости. Обновите страницу и попробуйте ещё раз.", http.StatusBadRequest)
		return
	}
	item, err := h.retros.TeamActionItem(r.Context(), sess.TeamID, itemID)
	if errors.Is(err, app.ErrActionItemNotFound) {
		http.Error(w, "Договорённость уже удалена.", http.StatusNotFound)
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
		http.Error(w, "У вас нет прав менять эту договорённость.", http.StatusForbidden)
		return
	}
	if err := h.retros.SetActionItemCompleted(r.Context(), sess.TeamID, itemID, completed); err != nil {
		if errors.Is(err, app.ErrActionItemNotFound) {
			http.Error(w, "Договорённость уже удалена.", http.StatusNotFound)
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
	http.Redirect(w, r, "/action-items?status="+url.QueryEscape(actionItemStatusFilter(r.FormValue("status"))), http.StatusSeeOther)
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
		Label: "Фильтр договорённостей",
		Tabs: []linkTabData{
			{Label: "Открытые", Href: "/action-items?status=open", Count: openCount, Current: status == "open"},
			{Label: "Выполненные", Href: "/action-items?status=done", Count: doneCount, Current: status == "done"},
			{Label: "Все", Href: "/action-items?status=all", Count: len(allItems), Current: status == "all"},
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
		http.Error(w, "Invalid form", http.StatusBadRequest)
		return session{}, false
	}
	if !hmacEqual(sess.CSRF, r.FormValue("csrf")) {
		http.Error(w, "Forbidden", http.StatusForbidden)
		return session{}, false
	}
	return sess, true
}

func actionItemCompletionTarget(r *http.Request) (completed, valid bool) {
	values, ok := r.PostForm["completed"]
	if !ok || len(values) == 0 {
		return false, false
	}
	completed = false
	for _, value := range values {
		switch value {
		case "false":
		case "true":
			completed = true
		default:
			return false, false
		}
	}
	return completed, true
}

func actionItemStatusFilter(value string) string {
	switch value {
	case "done", "all":
		return value
	default:
		return "open"
	}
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
