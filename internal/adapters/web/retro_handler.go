package web

import (
	"context"
	"crypto/hmac"
	"errors"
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
	Board           domain.RetroBoard
	CardGroups      map[domain.ID][]domain.Card
	OwnCards        []domain.Card
	OwnKudos        []domain.Kudos
	KudosRecipients []app.Member
	CSRF            string
	CanManage       bool
	CanAddCards     bool
}

const editTokensCookiePrefix = "kudoretro_edit_tokens_"
const maxRetroEditTokens = 16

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
	h.render(r.Context(), w, "retrospectives.html", retrospectivesPageData{TeamName: sess.TeamName, Retros: retros, Members: active, CSRF: sess.CSRF})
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
	h.render(r.Context(), w, "retrospectives.html", retrospectivesPageData{Retros: retros})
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
		h.renderStatus(r.Context(), w, "retrospectives.html", retrospectivesPageData{
			TeamName: sess.TeamName, Retros: retros, Members: active, CSRF: sess.CSRF,
			Messages: []string{"Не удалось создать ретроспективу. Проверьте название и фасилитатора."},
		}, http.StatusBadRequest)
		return
	}
	http.Redirect(w, r, "/retrospectives/"+string(retro.ID), http.StatusSeeOther)
}

func (h *Handler) revealRetrospective(w http.ResponseWriter, r *http.Request) {
	sess, ok := h.authorizeBoardPost(w, r)
	if !ok {
		return
	}
	retroID := domain.ID(r.PathValue("id"))
	board, err := h.retros.Board(r.Context(), sess.TeamID, retroID)
	if err != nil || (sess.Role != "admin" && board.Retro.FacilitatorMemberID != sess.MemberID) {
		http.Error(w, "Forbidden", http.StatusForbidden)
		return
	}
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
	retroID := domain.ID(r.PathValue("id"))
	board, err := h.retros.Board(r.Context(), sess.TeamID, retroID)
	if err != nil {
		http.NotFound(w, r)
		return
	}
	if board.Retro.Phase != domain.PhaseCollect {
		h.clearEditTokens(w, retroID)
	}
	data, err := h.boardData(r, sess, board, true)
	if err != nil {
		http.Error(w, "Internal server error", http.StatusInternalServerError)
		return
	}
	h.renderBoard(r.Context(), w, data)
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
	_, token, err := h.retros.AddCard(r.Context(), sess.MemberID, retroID, domain.ID(r.FormValue("column_id")), r.FormValue("body"))
	if err != nil {
		http.NotFound(w, r)
		return
	}
	tokens := h.editTokens(r, retroID)
	tokens = append(tokens, token)
	if len(tokens) > maxRetroEditTokens {
		tokens = tokens[len(tokens)-maxRetroEditTokens:]
	}
	h.setEditTokens(w, r, retroID, tokens)
	http.Redirect(w, r, "/retrospectives/"+string(retroID), http.StatusSeeOther)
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
	if _, err := h.retros.UpdateOwnedCard(r.Context(), sess.MemberID, retroID, cardID, h.editTokens(r, retroID), r.FormValue("body")); err != nil {
		http.NotFound(w, r)
		return
	}
	http.Redirect(w, r, "/retrospectives/"+string(retroID), http.StatusSeeOther)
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
	token, err := h.retros.DeleteOwnedCard(r.Context(), sess.MemberID, retroID, domain.ID(r.PathValue("card_id")), h.editTokens(r, retroID))
	if err != nil {
		http.NotFound(w, r)
		return
	}
	h.removeEditToken(w, r, retroID, token)
	http.Redirect(w, r, "/retrospectives/"+string(retroID), http.StatusSeeOther)
}

func (h *Handler) addRetroKudos(w http.ResponseWriter, r *http.Request) {
	sess, ok := h.authorizeParticipantPost(w, r)
	if !ok {
		return
	}
	retroID := domain.ID(r.PathValue("id"))
	_, token, err := h.retros.AddKudos(r.Context(), sess.TeamID, sess.MemberID, retroID, domain.ID(r.FormValue("column_id")), domain.ID(r.FormValue("recipient_member_id")), r.FormValue("message"))
	if err != nil {
		if errors.Is(err, app.ErrKudosToSelf) {
			http.Error(w, "Нельзя отправить kudos себе", http.StatusBadRequest)
		} else {
			http.NotFound(w, r)
		}
		return
	}
	tokens := append(h.editTokens(r, retroID), token)
	if len(tokens) > maxRetroEditTokens {
		tokens = tokens[len(tokens)-maxRetroEditTokens:]
	}
	h.setEditTokens(w, r, retroID, tokens)
	http.Redirect(w, r, "/retrospectives/"+string(retroID), http.StatusSeeOther)
}

func (h *Handler) editRetroKudos(w http.ResponseWriter, r *http.Request) {
	sess, ok := h.authorizeParticipantPost(w, r)
	if !ok {
		return
	}
	retroID, kudosID := domain.ID(r.PathValue("id")), domain.ID(r.PathValue("kudos_id"))
	_, err := h.retros.UpdateOwnedKudos(r.Context(), sess.TeamID, sess.MemberID, retroID, kudosID, domain.ID(r.FormValue("recipient_member_id")), h.editTokens(r, retroID), r.FormValue("message"))
	if err != nil {
		if errors.Is(err, app.ErrKudosToSelf) {
			http.Error(w, "Нельзя отправить kudos себе", http.StatusBadRequest)
		} else {
			http.NotFound(w, r)
		}
		return
	}
	http.Redirect(w, r, "/retrospectives/"+string(retroID), http.StatusSeeOther)
}

func (h *Handler) deleteRetroKudos(w http.ResponseWriter, r *http.Request) {
	sess, ok := h.authorizeParticipantPost(w, r)
	if !ok {
		return
	}
	retroID, kudosID := domain.ID(r.PathValue("id")), domain.ID(r.PathValue("kudos_id"))
	token, err := h.retros.DeleteOwnedKudos(r.Context(), sess.TeamID, sess.MemberID, retroID, kudosID, h.editTokens(r, retroID))
	if err != nil {
		http.NotFound(w, r)
		return
	}
	h.removeEditToken(w, r, retroID, token)
	http.Redirect(w, r, "/retrospectives/"+string(retroID), http.StatusSeeOther)
}

func (h *Handler) removeEditToken(w http.ResponseWriter, r *http.Request, retroID domain.ID, token string) {
	tokens := h.editTokens(r, retroID)
	for i, t := range tokens {
		if t == token {
			tokens = append(tokens[:i], tokens[i+1:]...)
			break
		}
	}
	h.setEditTokens(w, r, retroID, tokens)
}

func (h *Handler) renderBoard(ctx context.Context, w http.ResponseWriter, data boardPageData) {
	data.CardGroups = make(map[domain.ID][]domain.Card)
	for _, card := range data.Board.Cards {
		data.CardGroups[card.ColumnID] = append(data.CardGroups[card.ColumnID], card)
	}
	w.Header().Set("Cache-Control", "no-store")
	h.render(ctx, w, "retro_board.html", data)
}

func (h *Handler) boardFragment(w http.ResponseWriter, r *http.Request) {
	sess, ok := h.authorizeBoard(w, r)
	if !ok {
		return
	}
	id := domain.ID(r.PathValue("id"))
	board, err := h.retros.Board(r.Context(), sess.TeamID, id)
	if err != nil {
		http.NotFound(w, r)
		return
	}
	if board.Retro.Phase != domain.PhaseCollect {
		h.clearEditTokens(w, id)
	}
	data, err := h.boardData(r, sess, board, false)
	if err != nil {
		http.Error(w, "Internal server error", http.StatusInternalServerError)
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	h.render(r.Context(), w, "retro_board_fragment.html", data)
}

func (h *Handler) boardData(r *http.Request, sess session, board domain.RetroBoard, includePersonal bool) (boardPageData, error) {
	data := boardPageData{Board: board, CSRF: sess.CSRF, CanManage: sess.Role == "admin" || sess.MemberID == board.Retro.FacilitatorMemberID, CanAddCards: sess.Role == "participant" && board.Retro.Phase == domain.PhaseCollect, CardGroups: map[domain.ID][]domain.Card{}}
	for _, c := range board.Cards {
		data.CardGroups[c.ColumnID] = append(data.CardGroups[c.ColumnID], c)
	}
	if includePersonal && board.Retro.Phase == domain.PhaseCollect && sess.Role == "participant" {
		var err error
		data.OwnCards, err = h.retros.OwnCards(r.Context(), sess.TeamID, board.Retro.ID, h.editTokens(r, board.Retro.ID))
		if err != nil {
			return boardPageData{}, err
		}
		data.OwnKudos, err = h.retros.OwnKudos(r.Context(), sess.TeamID, board.Retro.ID, h.editTokens(r, board.Retro.ID))
		if err != nil {
			return boardPageData{}, err
		}
		members, err := h.teams.ListMembers(r.Context(), sess.TeamID)
		if err != nil {
			return boardPageData{}, err
		}
		for _, member := range members {
			if member.ArchivedAt == nil && member.ID != sess.MemberID {
				data.KudosRecipients = append(data.KudosRecipients, member)
			}
		}
	}
	return data, nil
}

func (h *Handler) authorizeBoardPost(w http.ResponseWriter, r *http.Request) (session, bool) {
	sess, ok := h.authorizeBoard(w, r)
	if !ok {
		return session{}, false
	}
	if err := r.ParseForm(); err != nil {
		http.Error(w, "Invalid form", 400)
		return session{}, false
	}
	if !hmacEqual(sess.CSRF, r.FormValue("csrf")) {
		http.Error(w, "Forbidden", http.StatusForbidden)
		return session{}, false
	}
	return sess, true
}

func editTokensCookieName(id domain.ID) string { return editTokensCookiePrefix + string(id) }
func (h *Handler) editTokens(r *http.Request, id domain.ID) []string {
	c, e := r.Cookie(editTokensCookieName(id))
	if e != nil {
		return nil
	}
	var out []string
	for _, t := range strings.Split(c.Value, ",") {
		if t != "" {
			out = append(out, t)
		}
	}
	if len(out) > maxRetroEditTokens {
		out = out[len(out)-maxRetroEditTokens:]
	}
	return out
}
func (h *Handler) setEditTokens(w http.ResponseWriter, r *http.Request, id domain.ID, tokens []string) {
	w.Header().Add("Set-Cookie", (&http.Cookie{Name: editTokensCookieName(id), Value: strings.Join(tokens, ","), Path: "/retrospectives/" + string(id), HttpOnly: true, Secure: h.secureCookie || r.TLS != nil, SameSite: http.SameSiteLaxMode}).String())
}
func (h *Handler) clearEditTokens(w http.ResponseWriter, id domain.ID) {
	http.SetCookie(w, &http.Cookie{Name: editTokensCookieName(id), Value: "", Path: "/retrospectives/" + string(id), HttpOnly: true, Secure: h.secureCookie, SameSite: http.SameSiteLaxMode, MaxAge: -1})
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

func (h *Handler) retroEvents(w http.ResponseWriter, r *http.Request) {
	topics, ok := h.authorizeSSE(w, r)
	if !ok {
		return
	}
	h.events.ServeHTTP(w, r, topics[0])
}

func hmacEqual(a, b string) bool {
	return hmac.Equal([]byte(a), []byte(b))
}
