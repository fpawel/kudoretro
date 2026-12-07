package web

import (
	"crypto/hmac"
	"net/http"
	"strings"
	"time"

	"github.com/fpawel/kudoretro/internal/adapters/sse"
	"github.com/fpawel/kudoretro/internal/app"
	"github.com/fpawel/kudoretro/internal/domain"
)

type retrospectivesPageData struct {
	TeamName string
	Retros   []domain.Retrospective
	Members  []app.Member
	CSRF     string
	Messages []string
}

type boardPageData struct {
	Board         domain.RetroBoard
	CardGroups    map[domain.ID][]domain.Card
	CSRF          string
	CanManage     bool
	CanAddCards   bool
	OwnCard       *domain.Card
	EditToken     string
	DeletedCardID string
	Message       string
}

func (h *Handler) adminRetrospectives(w http.ResponseWriter, r *http.Request) {
	sess, ok := h.authorize(w, r, "admin")
	if !ok {
		return
	}
	retros, err := h.retros.List(r.Context(), sess.TeamID)
	if err != nil {
		http.Error(w, "Internal server error", http.StatusInternalServerError)
		return
	}
	members, err := h.teams.ListMembers(r.Context(), sess.TeamID)
	if err != nil {
		http.Error(w, "Internal server error", http.StatusInternalServerError)
		return
	}
	active := members[:0]
	for _, member := range members {
		if member.ArchivedAt == nil {
			active = append(active, member)
		}
	}
	h.render(w, "retrospectives.html", retrospectivesPageData{TeamName: sess.TeamName, Retros: retros, Members: active, CSRF: sess.CSRF})
}

func (h *Handler) participantRetrospectives(w http.ResponseWriter, r *http.Request) {
	sess, ok := h.authorize(w, r, "participant")
	if !ok {
		return
	}
	if _, err := h.teams.ValidateMemberSession(r.Context(), sess.TeamID, sess.MemberID); err != nil {
		h.clearSessionCookie(w)
		http.Error(w, "Unauthorized", http.StatusUnauthorized)
		return
	}
	retros, err := h.retros.List(r.Context(), sess.TeamID)
	if err != nil {
		http.Error(w, "Internal server error", http.StatusInternalServerError)
		return
	}
	h.render(w, "retrospectives.html", retrospectivesPageData{Retros: retros})
}

func (h *Handler) createRetrospective(w http.ResponseWriter, r *http.Request) {
	sess, ok := h.authorizeAdminPost(w, r)
	if !ok {
		return
	}
	retro, err := h.retros.Create(r.Context(), sess.TeamID, r.FormValue("title"), domain.ID(r.FormValue("facilitator_member_id")))
	if err != nil {
		retros, listErr := h.retros.List(r.Context(), sess.TeamID)
		if listErr != nil {
			http.Error(w, "Internal server error", http.StatusInternalServerError)
			return
		}
		members, listErr := h.teams.ListMembers(r.Context(), sess.TeamID)
		if listErr != nil {
			http.Error(w, "Internal server error", http.StatusInternalServerError)
			return
		}
		active := members[:0]
		for _, member := range members {
			if member.ArchivedAt == nil {
				active = append(active, member)
			}
		}
		h.renderStatus(w, "retrospectives.html", retrospectivesPageData{
			TeamName: sess.TeamName, Retros: retros, Members: active, CSRF: sess.CSRF,
			Messages: []string{"Не удалось создать ретроспективу. Проверьте название и фасилитатора."},
		}, http.StatusBadRequest)
		return
	}
	http.Redirect(w, r, "/retrospectives/"+string(retro.ID), http.StatusSeeOther)
}

func (h *Handler) revealRetrospective(w http.ResponseWriter, r *http.Request) {
	sess, ok := h.authorizeAdminPost(w, r)
	if !ok {
		return
	}
	retroID := domain.ID(r.PathValue("id"))
	if err := h.retros.Reveal(r.Context(), sess.TeamID, retroID); err != nil {
		http.NotFound(w, r)
		return
	}
	http.Redirect(w, r, "/retrospectives/"+string(retroID), http.StatusSeeOther)
}

func (h *Handler) retroBoard(w http.ResponseWriter, r *http.Request) {
	sess, ok := h.authorizeBoard(w, r)
	if !ok {
		return
	}
	board, err := h.retros.Board(r.Context(), sess.TeamID, domain.ID(r.PathValue("id")))
	if err != nil {
		http.NotFound(w, r)
		return
	}
	h.renderBoard(w, boardPageData{Board: board, CSRF: sess.CSRF, CanManage: sess.Role == "admin", CanAddCards: sess.Role == "participant"})
}

func (h *Handler) addRetroCard(w http.ResponseWriter, r *http.Request) {
	sess, ok := h.authorizeParticipantPost(w, r)
	if !ok {
		return
	}
	retroID := domain.ID(r.PathValue("id"))
	if err := h.retros.AuthorizeTeam(r.Context(), sess.TeamID, retroID); err != nil {
		http.NotFound(w, r)
		return
	}
	card, token, err := h.retros.AddCard(r.Context(), sess.MemberID, retroID, domain.ID(r.FormValue("column_id")), r.FormValue("body"))
	if err != nil {
		http.NotFound(w, r)
		return
	}
	board, err := h.retros.Board(r.Context(), sess.TeamID, retroID)
	if err != nil {
		http.NotFound(w, r)
		return
	}
	h.renderBoard(w, boardPageData{Board: board, CSRF: sess.CSRF, CanAddCards: true, OwnCard: &card, EditToken: token, Message: "Карточка добавлена. Другие участники не видят её до раскрытия."})
}

func (h *Handler) editRetroCard(w http.ResponseWriter, r *http.Request) {
	sess, ok := h.authorizeParticipantPost(w, r)
	if !ok {
		return
	}
	retroID, cardID := domain.ID(r.PathValue("id")), domain.ID(r.PathValue("card_id"))
	if err := h.retros.AuthorizeTeam(r.Context(), sess.TeamID, retroID); err != nil {
		http.NotFound(w, r)
		return
	}
	if err := h.retros.UpdateCard(r.Context(), sess.MemberID, retroID, cardID, r.FormValue("edit_token"), r.FormValue("body")); err != nil {
		http.NotFound(w, r)
		return
	}
	card := domain.Card{ID: cardID, RetroID: retroID, Body: strings.TrimSpace(r.FormValue("body"))}
	board, err := h.retros.Board(r.Context(), sess.TeamID, retroID)
	if err != nil {
		http.NotFound(w, r)
		return
	}
	h.renderBoard(w, boardPageData{Board: board, CSRF: sess.CSRF, CanAddCards: true, OwnCard: &card, EditToken: r.FormValue("edit_token"), Message: "Карточка обновлена."})
}

func (h *Handler) deleteRetroCard(w http.ResponseWriter, r *http.Request) {
	sess, ok := h.authorizeParticipantPost(w, r)
	if !ok {
		return
	}
	retroID := domain.ID(r.PathValue("id"))
	if err := h.retros.AuthorizeTeam(r.Context(), sess.TeamID, retroID); err != nil {
		http.NotFound(w, r)
		return
	}
	if err := h.retros.DeleteCard(r.Context(), sess.MemberID, retroID, domain.ID(r.PathValue("card_id")), r.FormValue("edit_token")); err != nil {
		http.NotFound(w, r)
		return
	}
	board, err := h.retros.Board(r.Context(), sess.TeamID, retroID)
	if err != nil {
		http.NotFound(w, r)
		return
	}
	h.renderBoard(w, boardPageData{Board: board, CSRF: sess.CSRF, CanAddCards: true, DeletedCardID: string(r.PathValue("card_id")), Message: "Карточка удалена."})
}

func (h *Handler) renderBoard(w http.ResponseWriter, data boardPageData) {
	data.CardGroups = make(map[domain.ID][]domain.Card)
	for _, card := range data.Board.Cards {
		data.CardGroups[card.ColumnID] = append(data.CardGroups[card.ColumnID], card)
	}
	w.Header().Set("Cache-Control", "no-store")
	h.render(w, "retro_board.html", data)
}

func (h *Handler) authorizeBoard(w http.ResponseWriter, r *http.Request) (session, bool) {
	cookie, err := r.Cookie(sessionCookieName)
	if err != nil {
		http.Redirect(w, r, "/login", http.StatusSeeOther)
		return session{}, false
	}
	sess, err := h.verifySession(cookie.Value)
	if err != nil || sess.Expires <= time.Now().Unix() || (sess.Role != "participant" && sess.Role != "admin") {
		h.clearSessionCookie(w)
		http.Redirect(w, r, "/login", http.StatusSeeOther)
		return session{}, false
	}
	if sess.Role == "participant" {
		if _, err := h.teams.ValidateMemberSession(r.Context(), sess.TeamID, sess.MemberID); err != nil {
			h.clearSessionCookie(w)
			http.Error(w, "Unauthorized", http.StatusUnauthorized)
			return session{}, false
		}
	} else if err := h.teams.ValidateAdminSession(r.Context(), sess.TeamID, sess.PasswordFingerprint); err != nil {
		h.clearSessionCookie(w)
		http.Redirect(w, r, "/admin/login", http.StatusSeeOther)
		return session{}, false
	}
	if err := h.retros.AuthorizeTeam(r.Context(), sess.TeamID, domain.ID(r.PathValue("id"))); err != nil {
		http.NotFound(w, r)
		return session{}, false
	}
	return sess, true
}

func (h *Handler) authorizeParticipantPost(w http.ResponseWriter, r *http.Request) (session, bool) {
	sess, ok := h.authorize(w, r, "participant")
	if !ok {
		return session{}, false
	}
	if _, err := h.teams.ValidateMemberSession(r.Context(), sess.TeamID, sess.MemberID); err != nil {
		h.clearSessionCookie(w)
		http.Error(w, "Unauthorized", http.StatusUnauthorized)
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

func (h *Handler) authorizeSSE(w http.ResponseWriter, r *http.Request) ([]string, bool) {
	cookie, err := r.Cookie(sessionCookieName)
	if err != nil {
		http.Error(w, "Unauthorized", http.StatusUnauthorized)
		return nil, false
	}
	sess, err := h.verifySession(cookie.Value)
	if err != nil || sess.Expires <= time.Now().Unix() || (sess.Role != "participant" && sess.Role != "admin") {
		http.Error(w, "Unauthorized", http.StatusUnauthorized)
		return nil, false
	}
	if sess.Role == "participant" {
		if _, err := h.teams.ValidateMemberSession(r.Context(), sess.TeamID, sess.MemberID); err != nil {
			http.Error(w, "Unauthorized", http.StatusUnauthorized)
			return nil, false
		}
	} else if err := h.teams.ValidateAdminSession(r.Context(), sess.TeamID, sess.PasswordFingerprint); err != nil {
		http.Error(w, "Unauthorized", http.StatusUnauthorized)
		return nil, false
	}
	retroID := domain.ID(r.PathValue("id"))
	if err := h.retros.AuthorizeTeam(r.Context(), sess.TeamID, retroID); err != nil {
		http.Error(w, "Not found", http.StatusNotFound)
		return nil, false
	}
	return []string{sse.Topic(retroID)}, true
}

func hmacEqual(a, b string) bool {
	return hmac.Equal([]byte(a), []byte(b))
}
