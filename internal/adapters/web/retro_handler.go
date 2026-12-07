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
	Role     string
	Language string
	Retros   []domain.Retrospective
	Members  []app.Member
	CSRF     string
	Messages []string
	KudosURL string
}

type boardPageData struct {
	Board                domain.RetroBoard
	TeamName             string
	Language             string
	Messages             []string
	CardGroups           map[domain.ID][]domain.Card
	ColumnTitles         map[domain.ID]string
	CardRemaining        map[domain.ID]int
	KudosRemaining       int
	CardAvailable        bool
	KudosAvailable       bool
	CardDraft            string
	CardDraftColumn      domain.ID
	KudosDraft           string
	KudosRecipient       domain.ID
	KudosRecipientsNoted map[domain.ID]bool
	KudosEditDrafts      map[domain.ID]kudosEditDraft
	OwnCards             []domain.Card
	OwnKudos             []domain.Kudos
	Members              []app.Member
	KudosGroups          map[domain.ID][]kudosRecipientGroup
	CanCreateNext        bool
	KudosURL             string
	FacilitatorName      string
	CSRF                 string
	CanManage            bool
	CanAddCards          bool
	Role                 string
}

type kudosRecipientGroup struct {
	MemberID domain.ID
	Name     string
	Color    string
	Count    int
	Items    []domain.Kudos
}

type kudosEditDraft struct {
	Present     bool
	RecipientID domain.ID
	Message     string
}

func pageLanguage(r *http.Request) string {
	if strings.TrimSpace(r.Header.Get("Accept-Language")) == "" {
		return "ru"
	}
	return languageFromAcceptLanguage(r.Header.Get("Accept-Language"))
}

const cardTokensCookiePrefix = "kudoretro_cards_"
const maxCardTokens = 64
const retroEditCookieLifetime = 30 * 24 * time.Hour

func (h *Handler) adminRetrospectives(w http.ResponseWriter, r *http.Request) {
	sess, ok := h.authorize(w, r, "admin")
	if !ok {
		return
	}
	retros, err := h.retros.List(r.Context(), sess.TeamID)
	if err != nil {
		h.internalError(w, r, "Failed to handle request", err)
		return
	}
	members, err := h.teams.ListMembers(r.Context(), sess.TeamID)
	if err != nil {
		h.internalError(w, r, "Failed to handle request", err)
		return
	}
	active := members[:0]
	for _, member := range members {
		if member.ArchivedAt == nil {
			active = append(active, member)
		}
	}
	h.render(r.Context(), w, "retrospectives.html", retrospectivesPageData{TeamName: sess.TeamName, Role: "admin", Language: pageLanguage(r), Retros: retros, Members: active, CSRF: sess.CSRF})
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
		h.internalError(w, r, "Failed to handle request", err)
		return
	}
	kudosURL := ""
	for i := len(retros) - 1; i >= 0; i-- {
		if retros[i].Phase == domain.PhaseCollect {
			kudosURL = "/retrospectives/" + string(retros[i].ID) + "#kudos-entry"
			break
		}
	}
	h.render(r.Context(), w, "retrospectives.html", retrospectivesPageData{TeamName: sess.TeamName, Role: "participant", Language: pageLanguage(r), Retros: retros, CSRF: sess.CSRF, KudosURL: kudosURL})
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
			h.internalError(w, r, "Failed to handle request", err)
			return
		}
		members, listErr := h.teams.ListMembers(r.Context(), sess.TeamID)
		if listErr != nil {
			h.internalError(w, r, "Failed to load team members", listErr)
			return
		}
		active := members[:0]
		for _, member := range members {
			if member.ArchivedAt == nil {
				active = append(active, member)
			}
		}
		h.renderStatus(r.Context(), w, "retrospectives.html", retrospectivesPageData{
			TeamName: sess.TeamName, Role: "admin", Language: pageLanguage(r), Retros: retros, Members: active, CSRF: sess.CSRF,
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
	h.clearCardTokens(w, retroID)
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
		h.clearCardTokens(w, retroID)
	}
	data, err := h.boardData(r, sess, board)
	if err != nil {
		h.internalError(w, r, "Failed to handle request", err)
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
	columnID, body := domain.ID(r.FormValue("column_id")), r.FormValue("body")
	_, token, err := h.retros.AddCard(r.Context(), sess.MemberID, retroID, columnID, body)
	if err != nil {
		if h.renderQuotaError(w, r, sess, retroID, err, body, columnID, "", "") {
			return
		}
		h.entryCreationError(w, r, err)
		return
	}
	tokens := h.cardTokens(r, retroID)
	tokens = append(tokens, token)
	if len(tokens) > maxCardTokens {
		tokens = tokens[len(tokens)-maxCardTokens:]
	}
	h.setCardTokens(w, r, retroID, tokens)
	http.Redirect(w, r, "/retrospectives/"+string(retroID), http.StatusSeeOther)
}

func (h *Handler) addRetroKudos(w http.ResponseWriter, r *http.Request) {
	sess, ok := h.authorizeParticipantPost(w, r)
	if !ok {
		return
	}
	retroID := domain.ID(r.PathValue("id"))
	columnID, message, recipientID := domain.ID(r.FormValue("column_id")), r.FormValue("message"), domain.ID(r.FormValue("recipient_member_id"))
	_, token, err := h.retros.AddKudos(r.Context(), sess.MemberID, retroID, columnID, recipientID, message)
	if err != nil {
		if h.renderQuotaError(w, r, sess, retroID, err, "", "", message, recipientID) {
			return
		}
		h.entryCreationError(w, r, err)
		return
	}
	tokens := h.cardTokens(r, retroID)
	tokens = append(tokens, token)
	if len(tokens) > maxCardTokens {
		tokens = tokens[len(tokens)-maxCardTokens:]
	}
	h.setCardTokens(w, r, retroID, tokens)
	http.Redirect(w, r, "/retrospectives/"+string(retroID), http.StatusSeeOther)
}

func (h *Handler) renderQuotaError(w http.ResponseWriter, r *http.Request, sess session, retroID domain.ID, cause error, cardDraft string, cardColumn domain.ID, kudosDraft string, kudosRecipient domain.ID) bool {
	status := http.StatusConflict
	var message string
	switch {
	case errors.Is(cause, app.ErrCreationRate):
		status = http.StatusTooManyRequests
		message = "Подождите 2 секунды перед следующей карточкой или kudos."
	case errors.Is(cause, app.ErrEntryLimit):
		message = "Лимит записей для этой колонки исчерпан. Удалите одну из своих записей, чтобы добавить новую."
	case errors.Is(cause, app.ErrRetroCapacity):
		message = "В ретро достигнут общий лимит записей."
	case errors.Is(cause, app.ErrKudosRecipientAlreadyNoted):
		message = "Вы уже отправили kudos этому участнику в этом ретро."
	default:
		return false
	}
	board, err := h.retros.Board(r.Context(), sess.TeamID, retroID)
	if err != nil {
		h.internalError(w, r, "Failed to reload board after entry limit", err)
		return true
	}
	data, err := h.boardData(r, sess, board)
	if err != nil {
		h.internalError(w, r, "Failed to render board after entry limit", err)
		return true
	}
	data.Messages = []string{message}
	data.CardDraft, data.CardDraftColumn = cardDraft, cardColumn
	data.KudosDraft, data.KudosRecipient = kudosDraft, kudosRecipient
	h.renderStatus(r.Context(), w, "retro_board.html", data, status)
	return true
}

func (h *Handler) entryCreationError(w http.ResponseWriter, r *http.Request, err error) {
	if errors.Is(err, app.ErrNotFound) || errors.Is(err, app.ErrInvalidCard) || errors.Is(err, app.ErrInvalidRetro) {
		http.NotFound(w, r)
		return
	}
	h.internalError(w, r, "Failed to create retrospective entry", err)
}

func (h *Handler) entryMutationError(w http.ResponseWriter, r *http.Request, err error) {
	if errors.Is(err, app.ErrNotFound) || errors.Is(err, app.ErrInvalidCard) || errors.Is(err, app.ErrInvalidRetro) {
		http.NotFound(w, r)
		return
	}
	h.internalError(w, r, "Failed to update or delete retrospective entry", err)
}

func (h *Handler) editRetroKudos(w http.ResponseWriter, r *http.Request) {
	sess, ok := h.authorizeParticipantPost(w, r)
	if !ok {
		return
	}
	retroID := domain.ID(r.PathValue("id"))
	kudosID := domain.ID(r.PathValue("kudos_id"))
	recipientID, message := domain.ID(r.FormValue("recipient_member_id")), r.FormValue("message")
	_, err := h.retros.UpdateOwnedKudos(r.Context(), sess.MemberID, retroID, kudosID, h.cardTokens(r, retroID), recipientID, message)
	if err != nil {
		if errors.Is(err, app.ErrKudosRecipientAlreadyNoted) {
			h.renderKudosEditConflict(w, r, sess, retroID, kudosID, recipientID, message)
			return
		}
		h.entryMutationError(w, r, err)
		return
	}
	http.Redirect(w, r, "/retrospectives/"+string(retroID), http.StatusSeeOther)
}

func (h *Handler) renderKudosEditConflict(w http.ResponseWriter, r *http.Request, sess session, retroID, kudosID, recipientID domain.ID, message string) {
	board, err := h.retros.Board(r.Context(), sess.TeamID, retroID)
	if err != nil {
		h.internalError(w, r, "Failed to reload board after duplicate kudos", err)
		return
	}
	data, err := h.boardData(r, sess, board)
	if err != nil {
		h.internalError(w, r, "Failed to render board after duplicate kudos", err)
		return
	}
	data.Messages = []string{"Вы уже отправили kudos этому участнику в этом ретро."}
	data.KudosEditDrafts[kudosID] = kudosEditDraft{Present: true, RecipientID: recipientID, Message: message}
	h.renderStatus(r.Context(), w, "retro_board.html", data, http.StatusConflict)
}

func (h *Handler) deleteRetroKudos(w http.ResponseWriter, r *http.Request) {
	sess, ok := h.authorizeParticipantPost(w, r)
	if !ok {
		return
	}
	retroID := domain.ID(r.PathValue("id"))
	token, err := h.retros.DeleteOwnedKudos(r.Context(), sess.MemberID, retroID, domain.ID(r.PathValue("kudos_id")), h.cardTokens(r, retroID))
	if err != nil {
		h.entryMutationError(w, r, err)
		return
	}
	tokens := h.cardTokens(r, retroID)
	for i, t := range tokens {
		if t == token {
			tokens = append(tokens[:i], tokens[i+1:]...)
			break
		}
	}
	h.setCardTokens(w, r, retroID, tokens)
	http.Redirect(w, r, "/retrospectives/"+string(retroID), http.StatusSeeOther)
}

func (h *Handler) createNextRetrospective(w http.ResponseWriter, r *http.Request) {
	sess, ok := h.authorizeBoardPost(w, r)
	if !ok {
		return
	}
	board, err := h.retros.Board(r.Context(), sess.TeamID, domain.ID(r.PathValue("id")))
	if err != nil || board.Retro.Phase == domain.PhaseCollect || (sess.Role != "admin" && board.Retro.FacilitatorMemberID != sess.MemberID) {
		http.NotFound(w, r)
		return
	}
	facilitatorID := domain.ID(r.FormValue("facilitator_member_id"))
	if facilitatorID == "" {
		facilitatorID = board.Retro.FacilitatorMemberID
	}
	created, err := h.retros.Create(r.Context(), sess.TeamID, r.FormValue("title"), facilitatorID)
	if err != nil {
		http.NotFound(w, r)
		return
	}
	http.Redirect(w, r, "/retrospectives/"+string(created.ID), http.StatusSeeOther)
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
	if _, err := h.retros.UpdateOwnedCard(r.Context(), sess.MemberID, retroID, cardID, h.cardTokens(r, retroID), r.FormValue("body")); err != nil {
		h.entryMutationError(w, r, err)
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
	token, err := h.retros.DeleteOwnedCard(r.Context(), sess.MemberID, retroID, domain.ID(r.PathValue("card_id")), h.cardTokens(r, retroID))
	if err != nil {
		h.entryMutationError(w, r, err)
		return
	}
	tokens := h.cardTokens(r, retroID)
	for i, t := range tokens {
		if t == token {
			tokens = append(tokens[:i], tokens[i+1:]...)
			break
		}
	}
	h.setCardTokens(w, r, retroID, tokens)
	http.Redirect(w, r, "/retrospectives/"+string(retroID), http.StatusSeeOther)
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
		h.clearCardTokens(w, id)
	}
	data, err := h.boardData(r, sess, board)
	if err != nil {
		h.internalError(w, r, "Failed to handle request", err)
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	h.render(r.Context(), w, "retro_board_fragment.html", data)
}

func (h *Handler) boardData(r *http.Request, sess session, board domain.RetroBoard) (boardPageData, error) {
	data := boardPageData{Board: board, TeamName: sess.TeamName, Language: pageLanguage(r), CSRF: sess.CSRF, Role: sess.Role, CanManage: sess.Role == "admin" || sess.MemberID == board.Retro.FacilitatorMemberID, CanAddCards: sess.Role == "participant" && board.Retro.Phase == domain.PhaseCollect, CanCreateNext: sess.Role == "admin" || sess.MemberID == board.Retro.FacilitatorMemberID, CardGroups: map[domain.ID][]domain.Card{}, KudosGroups: map[domain.ID][]kudosRecipientGroup{}, ColumnTitles: make(map[domain.ID]string), CardRemaining: make(map[domain.ID]int), KudosRecipientsNoted: make(map[domain.ID]bool), KudosEditDrafts: make(map[domain.ID]kudosEditDraft)}
	if sess.Role == "participant" {
		retros, err := h.retros.List(r.Context(), sess.TeamID)
		if err != nil {
			return boardPageData{}, err
		}
		for i := len(retros) - 1; i >= 0; i-- {
			if retros[i].Phase == domain.PhaseCollect {
				data.KudosURL = "/retrospectives/" + string(retros[i].ID) + "#kudos-entry"
				break
			}
		}
	}
	if data.CanCreateNext {
		members, err := h.teams.ListMembers(r.Context(), sess.TeamID)
		if err != nil {
			return boardPageData{}, err
		}
		for _, member := range members {
			if member.ID == board.Retro.FacilitatorMemberID {
				data.FacilitatorName = member.DisplayName
				break
			}
		}
	}
	for _, column := range board.Columns {
		data.ColumnTitles[column.ID] = column.Title
	}
	for _, c := range board.Cards {
		data.CardGroups[c.ColumnID] = append(data.CardGroups[c.ColumnID], c)
	}
	groupKudosByRecipient(board.Kudos, data.KudosGroups)
	if board.Retro.Phase == domain.PhaseCollect && sess.Role == "participant" {
		usage, err := h.retros.QuotaUsage(r.Context(), board.Retro.ID, sess.MemberID)
		if err != nil {
			return boardPageData{}, err
		}
		for _, column := range board.Columns {
			switch column.Kind {
			case domain.ColumnRegular:
				remaining := app.MaxCardsPerMemberPerColumn - usage[column.ID]
				if remaining < 0 {
					remaining = 0
				}
				data.CardRemaining[column.ID] = remaining
				data.CardAvailable = data.CardAvailable || remaining > 0
			case domain.ColumnKudos:
				data.KudosRemaining = app.MaxKudosPerMember - usage[column.ID]
				if data.KudosRemaining < 0 {
					data.KudosRemaining = 0
				}
				data.KudosAvailable = data.KudosRemaining > 0
			}
		}
		data.OwnCards, err = h.retros.OwnCards(r.Context(), sess.TeamID, board.Retro.ID, h.cardTokens(r, board.Retro.ID))
		if err != nil {
			return boardPageData{}, err
		}
		data.OwnKudos, err = h.retros.OwnKudos(r.Context(), sess.TeamID, board.Retro.ID, h.cardTokens(r, board.Retro.ID))
		if err != nil {
			return boardPageData{}, err
		}
		for _, kudos := range data.OwnKudos {
			data.KudosRecipientsNoted[kudos.RecipientMemberID] = true
		}
		members, err := h.teams.ListMembers(r.Context(), sess.TeamID)
		if err != nil {
			return boardPageData{}, err
		}
		for _, member := range members {
			if member.ArchivedAt == nil && member.ID != sess.MemberID {
				data.Members = append(data.Members, member)
			}
		}
	}
	return data, nil
}

// groupKudosByRecipient сохраняет порядок получателей по первому случайному kudos.position,
// а порядок текстов внутри карточки оставляет таким же, как при раскрытии.
func groupKudosByRecipient(items []domain.Kudos, groups map[domain.ID][]kudosRecipientGroup) {
	indexes := make(map[domain.ID]map[domain.ID]int)
	for _, item := range items {
		byRecipient := indexes[item.ColumnID]
		if byRecipient == nil {
			byRecipient = make(map[domain.ID]int)
			indexes[item.ColumnID] = byRecipient
		}
		index, exists := byRecipient[item.RecipientMemberID]
		if !exists {
			index = len(groups[item.ColumnID])
			byRecipient[item.RecipientMemberID] = index
			groups[item.ColumnID] = append(groups[item.ColumnID], kudosRecipientGroup{MemberID: item.RecipientMemberID, Name: item.RecipientName, Color: item.RecipientColor})
		}
		group := &groups[item.ColumnID][index]
		group.Count++
		group.Items = append(group.Items, item)
	}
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

func cardCookieName(id domain.ID) string { return cardTokensCookiePrefix + string(id) }
func (h *Handler) cardTokens(r *http.Request, id domain.ID) []string {
	c, e := r.Cookie(cardCookieName(id))
	if e != nil {
		return nil
	}
	var out []string
	for _, t := range strings.Split(c.Value, ",") {
		if t != "" {
			out = append(out, t)
		}
	}
	if len(out) > maxCardTokens {
		out = out[len(out)-maxCardTokens:]
	}
	return out
}
func (h *Handler) setCardTokens(w http.ResponseWriter, r *http.Request, id domain.ID, tokens []string) {
	w.Header().Add("Set-Cookie", (&http.Cookie{Name: cardCookieName(id), Value: strings.Join(tokens, ","), Path: "/retrospectives/" + string(id), HttpOnly: true, Secure: h.secureCookie || r.TLS != nil, SameSite: http.SameSiteLaxMode, MaxAge: int(retroEditCookieLifetime.Seconds()), Expires: time.Now().Add(retroEditCookieLifetime)}).String())
}
func (h *Handler) clearCardTokens(w http.ResponseWriter, id domain.ID) {
	http.SetCookie(w, &http.Cookie{Name: cardCookieName(id), Value: "", Path: "/retrospectives/" + string(id), HttpOnly: true, Secure: h.secureCookie, SameSite: http.SameSiteLaxMode, MaxAge: -1})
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
