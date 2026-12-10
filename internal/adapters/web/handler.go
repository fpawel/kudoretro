package web

import (
	"context"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"embed"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"html/template"
	"io/fs"
	"log/slog"
	"net"
	"net/http"
	"os"
	"strconv"
	"strings"
	"time"

	sseadapter "github.com/fpawel/kudoretro/internal/adapters/sse"
	"github.com/fpawel/kudoretro/internal/app"
	"github.com/fpawel/kudoretro/internal/domain"
)

var (
	errInvalidSession          = errors.New("invalid session")
	errInvalidSessionSignature = errors.New("invalid session signature")
	errInvalidSessionPayload   = errors.New("invalid session payload")
	errInvalidRosterRow        = errors.New("invalid roster row")
	//go:embed templates/*.html templates/partials/*.html static/*
	templateFiles embed.FS
)

const sessionCookieName = "kudoretro_session"
const emailConfirmCSRFCookieName = "kudoretro_email_confirm_csrf"
const boardFlashCookieName = "kudoretro_board_flash"
const adminSessionLifetime = 30 * 24 * time.Hour
const participantSessionLifetime = 90 * 24 * time.Hour
const loginFormLifetime = 10 * time.Minute

type Handler struct {
	teams        app.TeamService
	logins       *app.LoginService
	passwordAuth app.PasswordAuthService
	profiles     app.ProfileService
	avatars      app.AvatarService
	retros       app.RetroService
	events       *sseadapter.Hub
	page         *template.Template
	cookieKey    []byte
	baseURL      string
	secureCookie bool
}

type session struct {
	Role                string    `json:"r"`
	TeamID              domain.ID `json:"t"`
	MemberID            domain.ID `json:"m,omitempty"`
	TeamName            string    `json:"n,omitempty"`
	CSRF                string    `json:"c,omitempty"`
	PasswordFingerprint string    `json:"p,omitempty"`
	Expires             int64     `json:"e"`
	AuthVersion         int64     `json:"v,omitempty"`
}

type adminPageData struct {
	TeamName        string
	AuthMode        app.AuthMode
	Members         []app.Member
	ActiveMembers   []app.Member
	ArchivedMembers []app.Member
	CSRF            string
	IssuedURL       string
	EmailEnabled    bool
	Messages        []string
	NewMember       bool
	RosterDraft     string
}

type archiveConfirmPageData struct {
	TeamName string
	Member   app.Member
	CSRF     string
}

type memberFormPageData struct {
	TeamName    string
	Member      app.Member
	DisplayName string
	Email       string
	CSRF        string
	Restore     bool
	Messages    []string
	NameError   string
	EmailError  string
}

type profileNotice struct {
	Text    string
	IsError bool
}

type profilePageData struct {
	TeamName      string
	Role          string
	Member        app.Member
	NameDraft     string
	HasNameDraft  bool
	EmailDraft    string
	HasEmailDraft bool
	CSRF          string
	EmailEnabled  bool
	PasswordMode  bool
	PendingEmail  string
	Messages      []profileNotice
	NameError     string
	EmailError    string
	AvatarError   string
}

type emailConfirmPageData struct {
	Email   string
	Token   string
	CSRF    string
	Invalid bool
	Taken   bool
}

type loginPageData struct {
	Language     string
	Title        string
	Team         string
	Email        string
	Submit       string
	Password     string
	PasswordHint string
	Recovery     string
	LinkSubmit   string
	Message      string
	Error        string
	EmailEnabled bool
	PasswordMode bool
}

type pageMessage struct {
	Text string
	Kind string
	Role string
}

type pageView struct {
	Language   string
	Title      string
	TeamName   string
	Role       string
	CSRF       string
	CSRFMeta   string
	WithHTMX   bool
	Messages   []pageMessage
	UserName   string
	UserAvatar app.Member
	ActiveNav  string
	RetroTitle string
	Auth       bool
	IssuedURL  string
	Data       any
}

type avatarView struct {
	URL      string
	Initials string
	Color    string
	Size     string
	Alt      string
}

func avatarTemplateData(member *app.Member, size, alt string) avatarView {
	view := avatarView{Initials: memberInitials(member.DisplayName), Color: avatarColor(member.ID, member.AvatarColor), Size: size, Alt: alt}
	if member.AvatarUpdatedAt != nil {
		view.URL = "/avatars/" + string(member.ID) + ".jpg?v=" + strconv.FormatInt(member.AvatarUpdatedAt.Unix(), 10)
	}
	return view
}

type pageHeadingData struct {
	Title     string
	Action    string
	ActionURL string
	FormID    string
	Count     int
	ShowCount bool
}

type ownedCardTemplateData struct {
	Data boardPageData
	Card domain.Card
}

type ownedKudosTemplateData struct {
	Data  boardPageData
	Kudos domain.Kudos
}

type phasePresentation struct {
	Label string
	Class string
}

func NewHandler(teams app.TeamService, logins *app.LoginService, passwordAuth app.PasswordAuthService, profiles app.ProfileService, avatars app.AvatarService, retros app.RetroService, events *sseadapter.Hub, cookieSecret, baseURL string) (http.Handler, error) {
	page, err := template.New("pages").Funcs(template.FuncMap{
		"phase":     presentPhase,
		"phaseStep": phaseStepClass,
		"phaseStepLabel": func(phase domain.RetroPhase, language string) string {
			if language == "en" {
				switch phase {
				case domain.PhaseCollect:
					return "Collecting"
				case domain.PhaseGrouping:
					return "Grouping"
				case domain.RetroPhase("voting"):
					return "Voting"
				case domain.RetroPhase("discussion"):
					return "Discussion"
				case domain.RetroPhase("results"):
					return "Results"
				}
			}
			switch phase {
			case domain.PhaseCollect:
				return "Сбор"
			case domain.PhaseGrouping:
				return "Группировка"
			case domain.RetroPhase("voting"):
				return "Голосование"
			case domain.RetroPhase("discussion"):
				return "Обсуждение"
			case domain.RetroPhase("results"):
				return "Итоги"
			default:
				return "Неизвестный этап"
			}
		},
		"heading": newPageHeading,
		"headingCount": func(title, action, actionURL string, count int) pageHeadingData {
			return pageHeadingData{Title: title, Action: action, ActionURL: actionURL, Count: count, ShowCount: true}
		},
		"headingSubmit": func(title, action, formID string) pageHeadingData {
			return pageHeadingData{Title: title, Action: action, FormID: formID}
		},
		"boardColumn": func(data boardPageData, column domain.RetroColumn) boardColumnTemplateData {
			if data.Role == "admin" {
				data.OOB = false
			}
			return boardColumnTemplateData{Data: data, Column: column}
		},
		"tabKey": boardTabKey,
		"isSelectedBoardColumn": func(data boardPageData, column domain.RetroColumn) bool {
			return data.SelectedTab == boardTabKey(column)
		},
		"boardCount": boardColumnCount,
		"boardTotalCount": func(data boardPageData) int {
			total := 0
			for _, column := range data.Board.Columns {
				total += boardColumnCount(data.Board.Retro.Phase, data.Board.CardCounts, data.CardGroups, data.Board.KudosCount, column)
			}
			return total
		},
		"ownedCard": func(data boardPageData, card domain.Card) ownedCardTemplateData {
			return ownedCardTemplateData{Data: data, Card: card}
		},
		"ownedKudos": func(data boardPageData, kudos domain.Kudos) ownedKudosTemplateData {
			return ownedKudosTemplateData{Data: data, Kudos: kudos}
		},
		"boardCard": func(data boardPageData, card domain.Card, themeID domain.ID) boardCardTemplateData {
			return boardCardTemplateData{Data: data, Card: card, ThemeID: themeID, OwnVoteCount: data.OwnVotes[app.VoteEntry{Kind: app.VoteCard, ID: card.ID}], Remaining: data.VoteRemaining[card.ColumnID]}
		},
		"boardTheme": func(data boardPageData, theme domain.Theme) boardThemeTemplateData {
			return boardThemeTemplateData{Data: data, Theme: theme, OwnVoteCount: data.OwnVotes[app.VoteEntry{Kind: app.VoteTheme, ID: theme.ID}], Remaining: data.VoteRemaining[theme.ColumnID]}
		},
		"voteControls": func(data boardPageData, kind string, id domain.ID, count, remaining int) voteControlsTemplateData {
			return voteControlsTemplateData{Data: data, Kind: kind, ID: id, Count: count, Remaining: remaining}
		},
		"voteCount": func(count *int) int {
			if count == nil {
				return 0
			}
			return *count
		},
		"kudosRecipientCard": func(data boardPageData, group kudosRecipientGroup) kudosRecipientCardTemplateData {
			return kudosRecipientCardTemplateData{Data: data, Group: group}
		},
		"voteBudgets": func() []int { return []int{1, 2, 3, 4, 5, 6, 7, 8, 9, 10} },
		"recipientSelectData": func(data boardPageData, selected domain.ID, fieldID, fieldError string, allowSelectedNoted bool) recipientSelectTemplateData {
			return recipientSelectTemplateData{Data: data, Selected: selected, FieldID: fieldID, Error: fieldError, AllowSelectedNoted: allowSelectedNoted}
		},
		"editRecipient": func(draft kudosEditDraft, current domain.ID) domain.ID {
			if draft.Present {
				return draft.RecipientID
			}
			return current
		},
		"count":       cardCountLabel,
		"date":        formatDate,
		"kudosCount":  kudosCountLabel,
		"initials":    memberInitials,
		"avatarColor": avatarColor,
		"avatar": func(member app.Member, size, alt string) avatarView {
			return avatarTemplateData(&member, size, alt)
		},
		"cardsInColumn": func(cards []domain.Card, columnID domain.ID) []domain.Card {
			var result []domain.Card
			for _, card := range cards {
				if card.ColumnID == columnID {
					result = append(result, card)
				}
			}
			return result
		},
		"kudosByRecipient": func(items []domain.Kudos) []kudosRecipientGroup {
			if len(items) == 0 {
				return nil
			}
			groups := make(map[domain.ID][]kudosRecipientGroup)
			groupKudosByRecipient(items, groups)
			return groups[items[0].ColumnID]
		},
	}).ParseFS(templateFiles, "templates/*.html", "templates/partials/*.html")
	if err != nil {
		return nil, fmt.Errorf("parse web templates: %w", err)
	}
	handler := &Handler{
		teams: teams, logins: logins, passwordAuth: passwordAuth, profiles: profiles, avatars: avatars, retros: retros, events: events, page: page, cookieKey: []byte(cookieSecret), baseURL: strings.TrimRight(baseURL, "/"),
		secureCookie: strings.HasPrefix(strings.ToLower(baseURL), "https://"),
	}
	mux := http.NewServeMux()
	staticFiles, err := fs.Sub(templateFiles, "static")
	if err != nil {
		return nil, fmt.Errorf("open embedded static files: %w", err)
	}
	mux.Handle("GET /static/", http.StripPrefix("/static/", http.FileServer(http.FS(staticFiles))))
	mux.HandleFunc("GET /{$}", handler.landing)
	mux.HandleFunc("GET /admin/login", handler.adminLoginPage)
	mux.HandleFunc("POST /admin/login", handler.adminLogin)
	mux.HandleFunc("POST /logout", handler.logout)
	mux.HandleFunc("GET /profile", handler.profilePage)
	mux.HandleFunc("POST /profile", handler.updateProfile)
	mux.HandleFunc("POST /profile/avatar", handler.uploadAvatar)
	mux.HandleFunc("POST /profile/avatar/delete", handler.deleteOwnAvatar)
	mux.HandleFunc("POST /admin/members/{id}/avatar/delete", handler.deleteMemberAvatar)
	mux.HandleFunc("GET /avatars/{file}", handler.avatarImage)
	mux.HandleFunc("POST /profile/email/cancel", handler.cancelProfileEmailChange)
	mux.HandleFunc("GET /profile/email/confirm/{token}", handler.confirmProfileEmailPage)
	mux.HandleFunc("POST /profile/email/confirm/{token}", handler.confirmProfileEmail)
	mux.HandleFunc("GET /admin", handler.adminRoster)
	mux.HandleFunc("GET /admin/members", handler.adminRoster)
	mux.HandleFunc("GET /admin/members/new", handler.newMemberPage)
	mux.HandleFunc("POST /admin/members", handler.addMembers)
	mux.HandleFunc("GET /admin/members/{id}/edit", handler.editMemberPage)
	mux.HandleFunc("POST /admin/members/{id}/edit", handler.updateMember)
	mux.HandleFunc("GET /admin/members/{id}/restore", handler.restoreMemberPage)
	mux.HandleFunc("POST /admin/members/{id}/restore", handler.restoreMember)
	mux.HandleFunc("POST /admin/members/{id}/login-link", handler.manualLoginLink)
	mux.HandleFunc("POST /admin/members/{id}/activation", handler.resendActivation)
	mux.HandleFunc("POST /admin/members/{id}/archive", handler.archiveMember)
	mux.HandleFunc("GET /admin/members/{id}/archive/confirm", handler.confirmArchiveMemberPage)
	mux.HandleFunc("GET /admin/retrospectives", handler.adminRetrospectives)
	mux.HandleFunc("GET /retrospectives/new", handler.newRetrospectivePage)
	mux.HandleFunc("POST /retrospectives", handler.createRetrospective)
	mux.HandleFunc("POST /admin/retrospectives", handler.createRetrospective)
	mux.HandleFunc("POST /admin/retrospectives/{id}/reveal", handler.revealRetrospective)
	mux.HandleFunc("POST /retrospectives/{id}/voting/start", handler.startVoting)
	mux.HandleFunc("POST /retrospectives/{id}/voting/finish", handler.finishVoting)
	mux.HandleFunc("POST /retrospectives/{id}/votes/{kind}/{entry_id}/add", handler.changeVote)
	mux.HandleFunc("POST /retrospectives/{id}/votes/{kind}/{entry_id}/remove", handler.changeVote)
	mux.HandleFunc("POST /retrospectives/{id}/voting/done", handler.setVotingDone)
	mux.HandleFunc("POST /retrospectives/{id}/voting/continue", handler.setVotingDone)
	mux.HandleFunc("GET /login", handler.participantLoginPage)
	mux.HandleFunc("POST /login", handler.requestEmailLogin)
	mux.HandleFunc("POST /login/recovery", handler.requestPasswordRecovery)
	mux.HandleFunc("GET /activate/{id}", handler.credentialCodePage)
	mux.HandleFunc("POST /activate/{id}", handler.activateAccount)
	mux.HandleFunc("GET /recover/{id}", handler.credentialCodePage)
	mux.HandleFunc("POST /recover/{id}", handler.recoverAccount)
	mux.HandleFunc("GET /transfer/{id}", handler.credentialCodePage)
	mux.HandleFunc("POST /transfer/{id}", handler.confirmEmailTransfer)
	mux.HandleFunc("GET /login/consume/{token}", handler.consumeLoginToken)
	mux.HandleFunc("POST /login/consume/{token}", handler.confirmLoginToken)
	mux.HandleFunc("GET /team", handler.participantHome)
	mux.HandleFunc("GET /retrospectives", handler.retrospectivesPage)
	mux.HandleFunc("GET /retrospectives/{id}", handler.retroBoard)
	mux.HandleFunc("GET /retrospectives/{id}/fragment", handler.boardFragment)
	mux.HandleFunc("POST /retrospectives/{id}/cards", handler.addRetroCard)
	mux.HandleFunc("POST /retrospectives/{id}/cards/{card_id}/edit", handler.editRetroCard)
	mux.HandleFunc("POST /retrospectives/{id}/cards/{card_id}/delete", handler.deleteRetroCard)
	mux.HandleFunc("POST /retrospectives/{id}/kudos", handler.addRetroKudos)
	mux.HandleFunc("POST /retrospectives/{id}/kudos/{kudos_id}/edit", handler.editRetroKudos)
	mux.HandleFunc("POST /retrospectives/{id}/kudos/{kudos_id}/delete", handler.deleteRetroKudos)
	mux.HandleFunc("POST /retrospectives/{id}/group", handler.groupRetroEntries)
	mux.HandleFunc("POST /retrospectives/{id}/groups/{theme_id}/title", handler.updateGroupTitle)
	mux.HandleFunc("POST /retrospectives/{id}/groups/{theme_id}/cards/{card_id}/remove", handler.removeCardFromGroup)
	mux.HandleFunc("GET /retrospectives/{id}/events", handler.retroEvents)
	return mux, nil
}

func (h *Handler) landing(w http.ResponseWriter, r *http.Request) {
	h.render(r.Context(), w, "index.html", h.loginData("ru", ""))
}

func (h *Handler) adminLoginPage(w http.ResponseWriter, r *http.Request) {
	csrf := randomCSRF()
	sess := session{Role: "login", CSRF: csrf, Expires: time.Now().Add(loginFormLifetime).Unix()}
	h.setSessionCookie(w, r, &sess)
	h.render(r.Context(), w, "admin_login.html", map[string]string{"CSRF": csrf})
}

func (h *Handler) adminLogin(w http.ResponseWriter, r *http.Request) {
	if err := r.ParseForm(); err != nil {
		http.Error(w, "Invalid form", http.StatusBadRequest)
		return
	}
	cookie, err := r.Cookie(sessionCookieName)
	if err != nil {
		http.Error(w, "Forbidden", http.StatusForbidden)
		return
	}
	loginSession, err := h.verifySession(cookie.Value)
	if err != nil || loginSession.Role != "login" || loginSession.Expires <= time.Now().Unix() || !hmac.Equal([]byte(loginSession.CSRF), []byte(r.FormValue("csrf"))) {
		http.Error(w, "Forbidden", http.StatusForbidden)
		return
	}
	if strings.TrimSpace(r.FormValue("email")) != "" {
		account, authErr := h.passwordAuth.Authenticate(r.Context(), r.FormValue("team"), r.FormValue("email"), r.FormValue("password"), clientIP(r))
		if authErr != nil || !account.IsAdmin {
			if authErr != nil && !errors.Is(authErr, app.ErrInvalidCredentials) && !errors.Is(authErr, app.ErrRateLimited) {
				internalError(w, r, "Failed to authenticate administrator", authErr)
				return
			}
			h.renderStatus(r.Context(), w, "admin_login.html", map[string]string{"Error": "Неверная команда, email или пароль", "CSRF": loginSession.CSRF}, http.StatusUnauthorized)
			return
		}
		h.setSessionCookie(w, r, &session{Role: "admin", TeamID: account.TeamID, MemberID: account.ID, TeamName: account.TeamName, AuthVersion: account.AuthVersion, CSRF: loginSession.CSRF, Expires: time.Now().Add(adminSessionLifetime).Unix()})
		http.Redirect(w, r, "/admin", http.StatusSeeOther)
		return
	}
	team, err := h.teams.AuthenticateAdmin(r.Context(), r.FormValue("team"), r.FormValue("password"))
	if err != nil || team.AuthMode == app.AuthModePassword {
		h.renderStatus(r.Context(), w, "admin_login.html", map[string]string{"Error": "Неверная команда или пароль", "CSRF": loginSession.CSRF}, http.StatusUnauthorized)
		return
	}
	h.setSessionCookie(w, r, &session{Role: "admin", TeamID: team.ID, TeamName: team.Name, CSRF: loginSession.CSRF, PasswordFingerprint: app.AdminPasswordFingerprint(team.AdminPasswordHash), Expires: time.Now().Add(adminSessionLifetime).Unix()})
	http.Redirect(w, r, "/admin", http.StatusSeeOther)
}

func (h *Handler) logout(w http.ResponseWriter, r *http.Request) {
	if err := r.ParseForm(); err != nil {
		http.Error(w, "Invalid form", http.StatusBadRequest)
		return
	}
	cookie, err := r.Cookie(sessionCookieName)
	if err != nil {
		http.Error(w, "Forbidden", http.StatusForbidden)
		return
	}
	sess, err := h.verifySession(cookie.Value)
	if err != nil || sess.Expires <= time.Now().Unix() || !hmac.Equal([]byte(sess.CSRF), []byte(r.FormValue("csrf"))) {
		http.Error(w, "Forbidden", http.StatusForbidden)
		return
	}
	h.clearSessionCookie(w)
	http.Redirect(w, r, "/", http.StatusSeeOther)
}

func (h *Handler) profilePage(w http.ResponseWriter, r *http.Request) {
	sess, member, ok := h.authorizeProfile(w, r)
	if !ok {
		return
	}
	var messages []profileNotice
	switch r.URL.Query().Get("message") {
	case "saved":
		messages = append(messages, profileNotice{Text: "Сохранено"})
	case "saved-email":
		messages = append(messages, profileNotice{Text: "Сохранено. Подтвердите новый email по ссылке из письма"})
	case "unchanged":
		messages = append(messages, profileNotice{Text: "Ничего не изменилось"})
	case "email-change-cancelled":
		messages = append(messages, profileNotice{Text: "Запрос смены email отменён"})
	case "email-changed":
		messages = append(messages, profileNotice{Text: "Email изменён"})
	}
	if text := avatarMessage(r); text != "" {
		messages = append(messages, profileNotice{Text: text})
	}
	h.renderProfile(w, r, &sess, &member, "", false, "", false, messages, http.StatusOK)
}

func (h *Handler) updateProfile(w http.ResponseWriter, r *http.Request) {
	sess, member, ok := h.authorizeProfilePost(w, r)
	if !ok {
		return
	}
	team, err := h.teams.FindTeamByID(r.Context(), sess.TeamID)
	if err != nil {
		internalError(w, r, "Failed to load profile before update", err)
		return
	}
	if team.AuthMode == app.AuthModePassword {
		http.NotFound(w, r)
		return
	}
	nameDraft, emailDraft := r.FormValue("display_name"), r.FormValue("email")
	result, err := h.profiles.UpdateProfile(r.Context(), sess.TeamID, sess.MemberID, nameDraft, emailDraft, h.baseURL)
	if err != nil {
		var validation *app.ProfileValidationError
		if errors.As(err, &validation) {
			if validation.DisplayName != nil {
				if status, _ := profileNameError(validation.DisplayName); status == http.StatusInternalServerError {
					internalError(w, r, "Failed to validate profile name", validation.DisplayName)
					return
				}
			}
			if validation.Email != nil {
				if status, _ := profileEmailError(validation.Email); status == http.StatusInternalServerError {
					internalError(w, r, "Failed to validate profile email", validation.Email)
					return
				}
			}
			data, dataErr := h.profileDraftData(r, &sess, &member, nameDraft, emailDraft)
			if dataErr != nil {
				internalError(w, r, "Failed to load profile after validation", dataErr)
				return
			}
			data.NameError = profileFieldMessage(validation.DisplayName, profileNameError)
			data.EmailError = profileFieldMessage(validation.Email, profileEmailError)
			status := http.StatusBadRequest
			if errors.Is(err, app.ErrDisplayNameTaken) || errors.Is(err, app.ErrDuplicateEmail) {
				status = http.StatusConflict
			}
			if errors.Is(err, app.ErrRateLimited) {
				status = http.StatusTooManyRequests
			}
			h.renderStatus(r.Context(), w, "profile.html", data, status)
			return
		}
		if errors.Is(err, app.ErrRateLimited) {
			data, dataErr := h.profileDraftData(r, &sess, &member, nameDraft, emailDraft)
			if dataErr != nil {
				internalError(w, r, "Failed to load profile after rate limit", dataErr)
				return
			}
			data.EmailError = "Слишком много попыток, попробуйте позже"
			h.renderStatus(r.Context(), w, "profile.html", data, http.StatusTooManyRequests)
			return
		}
		if errors.Is(err, app.ErrNotFound) {
			http.NotFound(w, r)
			return
		}
		internalError(w, r, "Failed to update profile", err)
		return
	}
	switch {
	case result.EmailChangeRequested:
		http.Redirect(w, r, "/profile?message=saved-email", http.StatusSeeOther)
	case result.NameChanged:
		http.Redirect(w, r, "/profile?message=saved", http.StatusSeeOther)
	default:
		http.Redirect(w, r, "/profile?message=unchanged", http.StatusSeeOther)
	}
}

func profileFieldMessage(err error, mapper func(error) (int, string)) string {
	if err == nil {
		return ""
	}
	_, message := mapper(err)
	return message
}

func profileNameError(err error) (status int, message string) {
	switch {
	case errors.Is(err, app.ErrInvalidDisplayName):
		return http.StatusBadRequest, "Имя должно содержать от 1 до 100 символов"
	case errors.Is(err, app.ErrDisplayNameTaken):
		return http.StatusConflict, "Такое имя уже есть в команде"
	case errors.Is(err, app.ErrNotFound):
		return http.StatusNotFound, ""
	default:
		return http.StatusInternalServerError, ""
	}
}

func profileEmailError(err error) (status int, message string) {
	switch {
	case errors.Is(err, app.ErrInvalidEmail):
		return http.StatusBadRequest, "Укажите корректный email"
	case errors.Is(err, app.ErrEmailUnchanged):
		return http.StatusBadRequest, "Новый email совпадает с текущим"
	case errors.Is(err, app.ErrDuplicateEmail):
		return http.StatusConflict, "Этот email уже используется в команде"
	case errors.Is(err, app.ErrRateLimited):
		return http.StatusTooManyRequests, "Слишком много попыток, попробуйте позже"
	case errors.Is(err, app.ErrNotFound):
		return http.StatusNotFound, ""
	default:
		return http.StatusInternalServerError, ""
	}
}

func (h *Handler) cancelProfileEmailChange(w http.ResponseWriter, r *http.Request) {
	sess, _, ok := h.authorizeProfilePost(w, r)
	if !ok {
		return
	}
	team, err := h.teams.FindTeamByID(r.Context(), sess.TeamID)
	if err != nil {
		internalError(w, r, "Failed to load team before email change cancellation", err)
		return
	}
	if team.AuthMode == app.AuthModePassword {
		http.NotFound(w, r)
		return
	}
	if err := h.profiles.CancelEmailChange(r.Context(), sess.TeamID, sess.MemberID); err != nil {
		if errors.Is(err, app.ErrNotFound) {
			http.NotFound(w, r)
			return
		}
		internalError(w, r, "Failed to cancel profile email change", err)
		return
	}
	http.Redirect(w, r, "/profile?message=email-change-cancelled", http.StatusSeeOther)
}

func (h *Handler) renderProfile(w http.ResponseWriter, r *http.Request, sess *session, member *app.Member, nameDraft string, hasNameDraft bool, emailDraft string, hasEmailDraft bool, messages []profileNotice, status int) {
	team, err := h.teams.FindTeamByID(r.Context(), sess.TeamID)
	if err != nil {
		internalError(w, r, "Failed to load profile authentication mode", err)
		return
	}
	data := profilePageData{
		TeamName: sess.TeamName, Role: sess.Role, Member: *member, NameDraft: nameDraft, HasNameDraft: hasNameDraft,
		EmailDraft: emailDraft, HasEmailDraft: hasEmailDraft,
		CSRF: sess.CSRF, EmailEnabled: h.profiles.EmailChangeEnabled(), PasswordMode: team.AuthMode == app.AuthModePassword, Messages: messages,
	}
	for _, message := range messages {
		if message.IsError {
			data.AvatarError = message.Text
		}
	}
	if data.EmailEnabled {
		pending, err := h.profiles.PendingEmailChange(r.Context(), sess.TeamID, sess.MemberID)
		if err != nil && !errors.Is(err, app.ErrNotFound) {
			internalError(w, r, "Failed to load pending profile email change", err)
			return
		}
		data.PendingEmail = pending.NewEmail
	}
	h.renderStatus(r.Context(), w, "profile.html", data, status)
}

func (h *Handler) profileDraftData(r *http.Request, sess *session, member *app.Member, nameDraft, emailDraft string) (profilePageData, error) {
	team, err := h.teams.FindTeamByID(r.Context(), sess.TeamID)
	if err != nil {
		return profilePageData{}, err
	}
	emailEnabled := h.profiles.EmailChangeEnabled()
	if !emailEnabled {
		emailDraft = member.Email
	}
	data := profilePageData{
		TeamName: sess.TeamName, Role: sess.Role, Member: *member, NameDraft: nameDraft, HasNameDraft: true,
		EmailDraft: emailDraft, HasEmailDraft: true, CSRF: sess.CSRF,
		EmailEnabled: emailEnabled, PasswordMode: team.AuthMode == app.AuthModePassword,
	}
	if data.EmailEnabled {
		pending, err := h.profiles.PendingEmailChange(r.Context(), sess.TeamID, sess.MemberID)
		if err != nil && !errors.Is(err, app.ErrNotFound) {
			return profilePageData{}, err
		}
		data.PendingEmail = pending.NewEmail
	}
	return data, nil
}

func (h *Handler) authorizeProfile(w http.ResponseWriter, r *http.Request) (session, app.Member, bool) {
	cookie, err := r.Cookie(sessionCookieName)
	if err != nil {
		http.Redirect(w, r, "/login", http.StatusSeeOther)
		return session{}, app.Member{}, false
	}
	sess, err := h.verifySession(cookie.Value)
	if err != nil || sess.Expires <= time.Now().Unix() {
		h.clearSessionCookie(w)
		http.Redirect(w, r, "/login", http.StatusSeeOther)
		return session{}, app.Member{}, false
	}
	if sess.Role == "admin" && sess.MemberID == "" {
		http.NotFound(w, r)
		return session{}, app.Member{}, false
	}
	if sess.Role != "participant" && sess.Role != "admin" {
		http.Redirect(w, r, "/login", http.StatusSeeOther)
		return session{}, app.Member{}, false
	}
	err = h.validateAccountSession(r.Context(), &sess)
	if err != nil {
		h.clearSessionCookie(w)
		http.Redirect(w, r, "/login", http.StatusSeeOther)
		return session{}, app.Member{}, false
	}
	member, err := h.teams.ValidateMemberSession(r.Context(), sess.TeamID, sess.MemberID)
	if err != nil {
		h.clearSessionCookie(w)
		http.Redirect(w, r, "/login", http.StatusSeeOther)
		return session{}, app.Member{}, false
	}
	return sess, member, true
}

func (h *Handler) validateAccountSession(ctx context.Context, sess *session) error {
	team, err := h.teams.FindTeamByID(ctx, sess.TeamID)
	if err != nil {
		return err
	}
	if team.AuthMode == app.AuthModePassword {
		account, err := h.passwordAuth.ValidateSession(ctx, sess.TeamID, sess.MemberID, sess.AuthVersion)
		if err != nil {
			return err
		}
		if account.IsAdmin != (sess.Role == "admin") {
			return app.ErrNotFound
		}
		return nil
	}
	if sess.Role == "participant" {
		_, err := h.teams.ValidateMemberSession(ctx, sess.TeamID, sess.MemberID)
		return err
	}
	return h.teams.ValidateAdminSession(ctx, sess.TeamID, sess.PasswordFingerprint)
}

func (h *Handler) authorizeProfilePost(w http.ResponseWriter, r *http.Request) (session, app.Member, bool) {
	sess, member, ok := h.authorizeProfile(w, r)
	if !ok {
		return session{}, app.Member{}, false
	}
	if err := r.ParseForm(); err != nil {
		http.Error(w, "Invalid form", http.StatusBadRequest)
		return session{}, app.Member{}, false
	}
	if !hmac.Equal([]byte(sess.CSRF), []byte(r.FormValue("csrf"))) {
		http.Error(w, "Forbidden", http.StatusForbidden)
		return session{}, app.Member{}, false
	}
	return sess, member, true
}

func (h *Handler) confirmProfileEmailPage(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Referrer-Policy", "no-referrer")
	request, err := h.profiles.EmailChangeByToken(r.Context(), r.PathValue("token"))
	if errors.Is(err, app.ErrNotFound) {
		h.render(r.Context(), w, "email_confirm.html", emailConfirmPageData{Invalid: true})
		return
	}
	if err != nil {
		profileConfirmationError(w, r, err)
		return
	}
	team, err := h.teams.FindTeamByID(r.Context(), request.TeamID)
	if err != nil || team.AuthMode == app.AuthModePassword {
		h.render(r.Context(), w, "email_confirm.html", emailConfirmPageData{Invalid: true})
		return
	}
	csrf := randomCSRF()
	h.setEmailConfirmCSRFCookie(w, r, csrf)
	h.render(r.Context(), w, "email_confirm.html", emailConfirmPageData{Email: request.NewEmail, Token: r.PathValue("token"), CSRF: csrf})
}

func (h *Handler) confirmProfileEmail(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Referrer-Policy", "no-referrer")
	if err := r.ParseForm(); err != nil {
		h.clearEmailConfirmCSRFCookie(w)
		http.Error(w, "Invalid form", http.StatusBadRequest)
		return
	}
	cookie, err := r.Cookie(emailConfirmCSRFCookieName)
	if err != nil || r.FormValue("token") != r.PathValue("token") || !hmac.Equal([]byte(cookie.Value), []byte(r.FormValue("csrf"))) {
		h.clearEmailConfirmCSRFCookie(w)
		http.Error(w, "Forbidden", http.StatusForbidden)
		return
	}
	h.clearEmailConfirmCSRFCookie(w)
	request, lookupErr := h.profiles.EmailChangeByToken(r.Context(), r.FormValue("token"))
	if lookupErr != nil {
		h.render(r.Context(), w, "email_confirm.html", emailConfirmPageData{Invalid: true})
		return
	}
	team, lookupErr := h.teams.FindTeamByID(r.Context(), request.TeamID)
	if lookupErr != nil || team.AuthMode == app.AuthModePassword {
		h.render(r.Context(), w, "email_confirm.html", emailConfirmPageData{Invalid: true})
		return
	}
	_, err = h.profiles.ConfirmEmailChange(r.Context(), r.FormValue("token"))
	if errors.Is(err, app.ErrNotFound) {
		h.render(r.Context(), w, "email_confirm.html", emailConfirmPageData{Invalid: true})
		return
	}
	if errors.Is(err, app.ErrDuplicateEmail) {
		h.renderStatus(r.Context(), w, "email_confirm.html", emailConfirmPageData{Taken: true}, http.StatusConflict)
		return
	}
	if err != nil {
		profileConfirmationError(w, r, err)
		return
	}
	if h.activeParticipantSession(r) {
		http.Redirect(w, r, "/profile?message=email-changed", http.StatusSeeOther)
		return
	}
	http.Redirect(w, r, "/login?message=email-changed", http.StatusSeeOther)
}

func (h *Handler) activeParticipantSession(r *http.Request) bool {
	cookie, err := r.Cookie(sessionCookieName)
	if err != nil {
		return false
	}
	sess, err := h.verifySession(cookie.Value)
	if err != nil || sess.Role != "participant" || sess.Expires <= time.Now().Unix() {
		return false
	}
	return h.validateAccountSession(r.Context(), &sess) == nil
}

func profileConfirmationError(w http.ResponseWriter, r *http.Request, err error) {
	slog.ErrorContext(r.Context(), "Failed to confirm profile email", "path", "/profile/email/confirm/{token}", "reason", err)
	http.Error(w, "Internal server error", http.StatusInternalServerError)
}

func (h *Handler) setEmailConfirmCSRFCookie(w http.ResponseWriter, _ *http.Request, csrf string) {
	http.SetCookie(w, &http.Cookie{ //nolint:gosec // Secure зависит от TLS; HttpOnly и SameSite установлены явно.
		Name: emailConfirmCSRFCookieName, Value: csrf, Path: "/profile/email/confirm",
		HttpOnly: true, Secure: h.secureCookie, SameSite: http.SameSiteStrictMode,
		MaxAge: int(loginFormLifetime.Seconds()),
	})
}

func (h *Handler) clearEmailConfirmCSRFCookie(w http.ResponseWriter) {
	http.SetCookie(w, &http.Cookie{Name: emailConfirmCSRFCookieName, Value: "", Path: "/profile/email/confirm", MaxAge: -1, HttpOnly: true, Secure: h.secureCookie, SameSite: http.SameSiteStrictMode}) //nolint:gosec // Secure зависит от TLS; HttpOnly и SameSite установлены явно.
}

func (h *Handler) adminRoster(w http.ResponseWriter, r *http.Request) {
	sess, ok := h.authorize(w, r, "admin")
	if !ok {
		return
	}
	h.renderAdmin(w, r, &sess, &adminPageData{})
}

func (h *Handler) newMemberPage(w http.ResponseWriter, r *http.Request) {
	sess, ok := h.authorize(w, r, "admin")
	if !ok {
		return
	}
	h.renderAdmin(w, r, &sess, &adminPageData{NewMember: true})
}

func (h *Handler) editMemberPage(w http.ResponseWriter, r *http.Request) {
	sess, ok := h.authorize(w, r, "admin")
	if !ok {
		return
	}
	member, ok := h.rosterMember(w, r, &sess, false)
	if ok {
		data := memberFormPageData{TeamName: sess.TeamName, Member: member, DisplayName: member.DisplayName, Email: member.Email, CSRF: sess.CSRF}
		if r.URL.Query().Get("message") == "avatar-deleted" {
			data.Messages = append(data.Messages, "Фото удалено")
		}
		h.render(r.Context(), w, "member_form.html", data)
	}
}

func (h *Handler) restoreMemberPage(w http.ResponseWriter, r *http.Request) {
	sess, ok := h.authorize(w, r, "admin")
	if !ok {
		return
	}
	member, ok := h.rosterMember(w, r, &sess, true)
	if ok {
		h.render(r.Context(), w, "member_form.html", memberFormPageData{TeamName: sess.TeamName, Member: member, DisplayName: member.DisplayName, CSRF: sess.CSRF, Restore: true})
	}
}

func (h *Handler) updateMember(w http.ResponseWriter, r *http.Request) {
	sess, ok := h.authorizeAdminPost(w, r)
	if !ok {
		return
	}
	h.saveMemberDetails(w, r, &sess, false)
}

func (h *Handler) restoreMember(w http.ResponseWriter, r *http.Request) {
	sess, ok := h.authorizeAdminPost(w, r)
	if !ok {
		return
	}
	h.saveMemberDetails(w, r, &sess, true)
}

func (h *Handler) rosterMember(w http.ResponseWriter, r *http.Request, sess *session, archived bool) (app.Member, bool) {
	members, err := h.teams.ListMembers(r.Context(), sess.TeamID)
	if err != nil {
		internalError(w, r, "Failed to load team member", err)
		return app.Member{}, false
	}
	memberID := domain.ID(r.PathValue("id"))
	for _, member := range members {
		if member.ID == memberID && (member.ArchivedAt != nil) == archived {
			return member, true
		}
	}
	http.NotFound(w, r)
	return app.Member{}, false
}

func (h *Handler) saveMemberDetails(w http.ResponseWriter, r *http.Request, sess *session, restore bool) {
	member, ok := h.rosterMember(w, r, sess, restore)
	if !ok {
		return
	}
	data := memberFormPageData{
		TeamName: sess.TeamName, Member: member, DisplayName: r.FormValue("display_name"),
		Email: r.FormValue("email"), CSRF: sess.CSRF, Restore: restore,
	}
	team, teamErr := h.teams.FindTeamByID(r.Context(), sess.TeamID)
	if teamErr != nil {
		internalError(w, r, "Failed to load team before member update", teamErr)
		return
	}
	if team.AuthMode == app.AuthModePassword {
		if restore {
			http.NotFound(w, r)
			return
		}
		data.Email = app.NormalizeEmail(data.Email)
		if data.Email != member.Email {
			if !app.ValidEmail(data.Email) {
				data.EmailError = "Укажите корректный email"
				h.renderStatus(r.Context(), w, "member_form.html", data, http.StatusBadRequest)
				return
			}
			exists, checkErr := h.teams.MemberEmailExists(r.Context(), sess.TeamID, data.Email)
			if checkErr != nil {
				internalError(w, r, "Failed to validate member email transfer", checkErr)
				return
			}
			if exists {
				data.EmailError = "Этот email уже используется в команде"
				h.renderStatus(r.Context(), w, "member_form.html", data, http.StatusConflict)
				return
			}
			if !h.logins.EmailEnabled() {
				data.EmailError = "Для переноса адреса требуется настроенная почта"
				h.renderStatus(r.Context(), w, "member_form.html", data, http.StatusServiceUnavailable)
				return
			}
		}
		if err := h.teams.UpdateMemberName(r.Context(), sess.TeamID, member.ID, data.DisplayName); err != nil {
			h.renderMemberSaveError(w, r, &data, err)
			return
		}
		message := "Имя участника обновлено"
		if app.NormalizeEmail(data.Email) != member.Email {
			if err := h.passwordAuth.RequestEmailTransfer(r.Context(), sess.TeamID, member.ID, data.Email, h.baseURL); err != nil {
				h.renderMemberSaveError(w, r, &data, err)
				return
			}
			message = "Запрос переноса адреса отправлен на новый email. До подтверждения вход и восстановление работают по прежнему адресу."
		}
		h.renderAdminStatus(w, r, sess, message, http.StatusOK)
		return
	}
	var err error
	if restore {
		err = h.teams.RestoreMember(r.Context(), sess.TeamID, member.ID, data.DisplayName, data.Email)
	} else {
		err = h.teams.UpdateMember(r.Context(), sess.TeamID, member.ID, data.DisplayName, data.Email)
	}
	if err != nil {
		switch {
		case errors.Is(err, app.ErrDuplicateEmail):
			data.EmailError = "Этот email уже используется в команде"
			h.renderStatus(r.Context(), w, "member_form.html", data, http.StatusConflict)
		case errors.Is(err, app.ErrDisplayNameTaken):
			data.NameError = "Такое имя уже есть в команде"
			h.renderStatus(r.Context(), w, "member_form.html", data, http.StatusConflict)
		case errors.Is(err, app.ErrInvalidDisplayName):
			data.NameError = "Имя должно содержать от 1 до 100 символов"
			h.renderStatus(r.Context(), w, "member_form.html", data, http.StatusBadRequest)
		case errors.Is(err, app.ErrInvalidEmail):
			data.EmailError = "Укажите корректный email"
			h.renderStatus(r.Context(), w, "member_form.html", data, http.StatusBadRequest)
		case errors.Is(err, app.ErrNotFound):
			http.NotFound(w, r)
		default:
			internalError(w, r, "Failed to save team member", err)
		}
		return
	}
	message := "Изменения участника сохранены"
	if restore {
		message = "Участник восстановлен"
	}
	h.renderAdminStatus(w, r, sess, message, http.StatusOK)
}

func (h *Handler) renderMemberSaveError(w http.ResponseWriter, r *http.Request, data *memberFormPageData, err error) {
	switch {
	case errors.Is(err, app.ErrDuplicateEmail):
		data.EmailError = "Этот email уже используется в команде"
		h.renderStatus(r.Context(), w, "member_form.html", data, http.StatusConflict)
	case errors.Is(err, app.ErrDisplayNameTaken):
		data.NameError = "Такое имя уже есть в команде"
		h.renderStatus(r.Context(), w, "member_form.html", data, http.StatusConflict)
	case errors.Is(err, app.ErrInvalidDisplayName):
		data.NameError = "Имя должно содержать от 1 до 100 символов"
		h.renderStatus(r.Context(), w, "member_form.html", data, http.StatusBadRequest)
	case errors.Is(err, app.ErrInvalidEmail):
		data.EmailError = "Укажите корректный email"
		h.renderStatus(r.Context(), w, "member_form.html", data, http.StatusBadRequest)
	case errors.Is(err, app.ErrNotFound):
		http.NotFound(w, r)
	default:
		internalError(w, r, "Failed to save team member", err)
	}
}

func (h *Handler) addMembers(w http.ResponseWriter, r *http.Request) {
	sess, ok := h.authorizeAdminPost(w, r)
	if !ok {
		return
	}
	var messages []string
	team, err := h.teams.FindTeamByID(r.Context(), sess.TeamID)
	if err != nil {
		internalError(w, r, "Failed to load team before adding members", err)
		return
	}
	if team.AuthMode == app.AuthModePassword && !h.logins.EmailEnabled() {
		h.renderAdminStatus(w, r, &sess, "Для добавления участников требуется настроенная почта", http.StatusServiceUnavailable)
		return
	}
	added := 0
	for lineNumber, line := range strings.Split(r.FormValue("members"), "\n") {
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		name, email, err := parseRosterLine(line)
		if err != nil {
			messages = append(messages, rosterLineError(lineNumber+1, "укажите строку в формате Имя <email@example.com>"))
			continue
		}
		member, err := h.teams.AddMember(r.Context(), sess.TeamID, name, email)
		if err != nil {
			switch {
			case errors.Is(err, app.ErrDuplicateEmail):
				messages = append(messages, rosterLineError(lineNumber+1, "email уже есть в ростере"))
			case errors.Is(err, app.ErrDisplayNameTaken):
				messages = append(messages, rosterLineError(lineNumber+1, "такое имя уже есть в команде"))
			default:
				messages = append(messages, rosterLineError(lineNumber+1, "проверьте имя и email"))
			}
			continue
		}
		if team.AuthMode == app.AuthModePassword {
			if err := h.passwordAuth.CreateActivation(r.Context(), &member, h.baseURL); err != nil {
				slog.ErrorContext(r.Context(), "Failed to queue member activation", "member_id", member.ID, "reason", err)
				messages = append(messages, rosterLineError(lineNumber+1, "участник добавлен, но письмо активации не отправлено"))
			}
		}
		added++
	}
	if added > 0 {
		messages = append([]string{formatAddedMessage(added)}, messages...)
	}
	if len(messages) > 0 && added == 0 {
		h.renderAdmin(w, r, &sess, &adminPageData{NewMember: true, Messages: messages, RosterDraft: r.FormValue("members")})
		return
	}
	h.renderAdmin(w, r, &sess, &adminPageData{Messages: messages})
}

func (h *Handler) resendActivation(w http.ResponseWriter, r *http.Request) {
	sess, ok := h.authorizeAdminPost(w, r)
	if !ok {
		return
	}
	team, err := h.teams.FindTeamByID(r.Context(), sess.TeamID)
	if err != nil {
		internalError(w, r, "Failed to load team before activation resend", err)
		return
	}
	if team.AuthMode != app.AuthModePassword || !h.logins.EmailEnabled() {
		http.NotFound(w, r)
		return
	}
	member, err := h.teams.ValidateMemberSession(r.Context(), sess.TeamID, domain.ID(r.PathValue("id")))
	if err != nil {
		http.NotFound(w, r)
		return
	}
	if err := h.passwordAuth.CreateActivation(r.Context(), &member, h.baseURL); err != nil {
		slog.ErrorContext(r.Context(), "Failed to queue member activation", "member_id", member.ID, "reason", err)
		h.renderAdminStatus(w, r, &sess, "Не удалось отправить письмо активации", http.StatusServiceUnavailable)
		return
	}
	h.renderAdminStatus(w, r, &sess, "Письмо активации отправлено", http.StatusOK)
}

func (h *Handler) manualLoginLink(w http.ResponseWriter, r *http.Request) {
	sess, ok := h.authorizeAdminPost(w, r)
	if !ok {
		return
	}
	link, err := h.logins.CreateManualLoginLink(r.Context(), sess.TeamID, domain.ID(r.PathValue("id")), h.baseURL)
	if err != nil {
		h.renderAdminStatus(w, r, &sess, "Не удалось создать ссылку. Проверьте настройки входа и участника.", http.StatusBadRequest)
		return
	}
	h.renderAdmin(w, r, &sess, &adminPageData{IssuedURL: link})
}

func (h *Handler) archiveMember(w http.ResponseWriter, r *http.Request) {
	sess, ok := h.authorizeAdminPost(w, r)
	if !ok {
		return
	}
	if err := h.teams.ArchiveMember(r.Context(), sess.TeamID, domain.ID(r.PathValue("id"))); err != nil {
		h.renderAdminStatus(w, r, &sess, "Не удалось архивировать участника", http.StatusNotFound)
		return
	}
	h.renderAdminStatus(w, r, &sess, "Участник архивирован", http.StatusOK)
}

func (h *Handler) confirmArchiveMemberPage(w http.ResponseWriter, r *http.Request) {
	sess, ok := h.authorize(w, r, "admin")
	if !ok {
		return
	}
	members, err := h.teams.ListMembers(r.Context(), sess.TeamID)
	if err != nil {
		internalError(w, r, "Failed to handle request", err)
		return
	}
	memberID := domain.ID(r.PathValue("id"))
	for _, member := range members {
		if member.ID == memberID && member.ArchivedAt == nil {
			h.render(r.Context(), w, "archive_confirm.html", archiveConfirmPageData{TeamName: sess.TeamName, Member: member, CSRF: sess.CSRF})
			return
		}
	}
	http.NotFound(w, r)
}

func (h *Handler) participantLoginPage(w http.ResponseWriter, r *http.Request) {
	language := languageFromAcceptLanguage(r.Header.Get("Accept-Language"))
	message := ""
	if r.URL.Query().Get("message") == "email-changed" {
		message = "Email изменён. Теперь войдите с новым адресом."
	}
	h.renderLogin(r.Context(), w, language, message)
}

func (h *Handler) requestEmailLogin(w http.ResponseWriter, r *http.Request) {
	if err := r.ParseForm(); err != nil {
		http.Error(w, "Invalid form", http.StatusBadRequest)
		return
	}
	language := supportedLanguage(r.FormValue("language"))
	if strings.TrimSpace(r.FormValue("password")) != "" {
		account, authErr := h.passwordAuth.Authenticate(r.Context(), r.FormValue("team"), r.FormValue("email"), r.FormValue("password"), clientIP(r))
		if authErr != nil {
			if !errors.Is(authErr, app.ErrInvalidCredentials) && !errors.Is(authErr, app.ErrRateLimited) {
				internalError(w, r, "Failed to authenticate participant", authErr)
				return
			}
			message := "Неверная команда, email или пароль"
			status := http.StatusUnauthorized
			if errors.Is(authErr, app.ErrRateLimited) {
				message = "Слишком много попыток, попробуйте позже"
				status = http.StatusTooManyRequests
			}
			h.renderLoginStatus(r.Context(), w, language, message, status)
			return
		}
		role := "participant"
		if account.IsAdmin {
			role = "admin"
		}
		h.setSessionCookie(w, r, &session{Role: role, TeamID: account.TeamID, MemberID: account.ID, TeamName: account.TeamName, AuthVersion: account.AuthVersion, CSRF: randomCSRF(), Expires: time.Now().Add(participantSessionLifetime).Unix()})
		http.Redirect(w, r, "/team", http.StatusSeeOther)
		return
	}
	if err := h.logins.RequestEmailLogin(r.Context(), r.FormValue("team"), r.FormValue("email"), clientIP(r), h.baseURL, language); err != nil {
		slog.WarnContext(r.Context(), "Failed to queue login email", "reason", err)
	}
	h.renderLogin(r.Context(), w, language, genericLoginMessage(language))
}

func (h *Handler) requestPasswordRecovery(w http.ResponseWriter, r *http.Request) {
	if err := r.ParseForm(); err != nil {
		http.Error(w, "Invalid form", http.StatusBadRequest)
		return
	}
	if err := h.passwordAuth.RequestRecovery(r.Context(), r.FormValue("team"), r.FormValue("email"), clientIP(r), h.baseURL); err != nil {
		slog.ErrorContext(r.Context(), "Failed to queue password recovery", "reason", err)
	}
	h.renderLogin(r.Context(), w, supportedLanguage(r.FormValue("language")), "Если аккаунт активирован, письмо с кодом отправлено.")
}

func (h *Handler) credentialCodePage(w http.ResponseWriter, r *http.Request) {
	purpose := "activation"
	if strings.HasPrefix(r.URL.Path, "/recover/") {
		purpose = "recovery"
	} else if strings.HasPrefix(r.URL.Path, "/transfer/") {
		purpose = "transfer"
	}
	h.render(r.Context(), w, "credential_code.html", map[string]string{"ID": r.PathValue("id"), "Purpose": purpose})
}

func (h *Handler) activateAccount(w http.ResponseWriter, r *http.Request) {
	h.redeemCredentialCode(w, r, app.CredentialActivation)
}
func (h *Handler) recoverAccount(w http.ResponseWriter, r *http.Request) {
	h.redeemCredentialCode(w, r, app.CredentialRecovery)
}

func (h *Handler) confirmEmailTransfer(w http.ResponseWriter, r *http.Request) {
	if err := r.ParseForm(); err != nil {
		http.Error(w, "Invalid form", http.StatusBadRequest)
		return
	}
	account, err := h.passwordAuth.ConfirmEmailTransfer(r.Context(), r.PathValue("id"), r.FormValue("code"), r.FormValue("current_password"), clientIP(r))
	if err != nil {
		message := "Ссылка или код недействительны, истекли или уже использованы"
		if errors.Is(err, app.ErrInvalidCredentials) {
			message = "Неверный текущий пароль"
		}
		if errors.Is(err, app.ErrDuplicateEmail) {
			message = "Этот email уже используется в команде"
		}
		h.renderStatus(r.Context(), w, "credential_code.html", map[string]string{"ID": r.PathValue("id"), "Purpose": string(app.CredentialTransfer), "Error": message}, http.StatusBadRequest)
		return
	}
	_ = account
	http.Redirect(w, r, "/login?message=email-changed", http.StatusSeeOther)
}

func (h *Handler) redeemCredentialCode(w http.ResponseWriter, r *http.Request, purpose app.CredentialPurpose) {
	if err := r.ParseForm(); err != nil {
		http.Error(w, "Invalid form", http.StatusBadRequest)
		return
	}
	var account app.PasswordAccount
	var err error
	if purpose == app.CredentialActivation {
		account, err = h.passwordAuth.Activate(r.Context(), r.PathValue("id"), r.FormValue("code"), r.FormValue("password"))
	} else {
		account, err = h.passwordAuth.Recover(r.Context(), r.PathValue("id"), r.FormValue("code"), r.FormValue("password"))
	}
	if err != nil {
		text := "Код недействителен, истёк или уже использован"
		h.renderStatus(r.Context(), w, "credential_code.html", map[string]string{"ID": r.PathValue("id"), "Purpose": string(purpose), "Error": text}, http.StatusBadRequest)
		return
	}
	role := "participant"
	if account.IsAdmin {
		role = "admin"
	}
	h.setSessionCookie(w, r, &session{Role: role, TeamID: account.TeamID, MemberID: account.ID, TeamName: account.TeamName, AuthVersion: account.AuthVersion, CSRF: randomCSRF(), Expires: time.Now().Add(participantSessionLifetime).Unix()})
	http.Redirect(w, r, "/team", http.StatusSeeOther)
}

func (h *Handler) consumeLoginToken(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Referrer-Policy", "no-referrer")
	h.render(r.Context(), w, "consume_login.html", map[string]string{"Token": r.PathValue("token")})
}

func (h *Handler) confirmLoginToken(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Referrer-Policy", "no-referrer")
	if err := r.ParseForm(); err != nil || r.FormValue("token") != r.PathValue("token") {
		http.NotFound(w, r)
		return
	}
	member, err := h.logins.ConsumeLoginToken(r.Context(), r.FormValue("token"))
	if err != nil {
		http.NotFound(w, r)
		return
	}
	team, err := h.teams.FindTeamByID(r.Context(), member.TeamID)
	if err != nil {
		http.NotFound(w, r)
		return
	}
	h.setSessionCookie(w, r, &session{Role: "participant", TeamID: member.TeamID, MemberID: member.ID, TeamName: team.Name, CSRF: randomCSRF(), Expires: time.Now().Add(participantSessionLifetime).Unix()})
	http.Redirect(w, r, "/team", http.StatusSeeOther)
}

func (h *Handler) participantHome(w http.ResponseWriter, r *http.Request) {
	h.retrospectivesPage(w, r)
}

func (h *Handler) authorizeAdminPost(w http.ResponseWriter, r *http.Request) (session, bool) {
	sess, ok := h.authorize(w, r, "admin")
	if !ok {
		return session{}, false
	}
	if err := r.ParseForm(); err != nil {
		http.Error(w, "Invalid form", http.StatusBadRequest)
		return session{}, false
	}
	if !hmac.Equal([]byte(sess.CSRF), []byte(r.FormValue("csrf"))) {
		http.Error(w, "Forbidden", http.StatusForbidden)
		return session{}, false
	}
	return sess, true
}

func (h *Handler) authorize(w http.ResponseWriter, r *http.Request, role string) (session, bool) {
	cookie, err := r.Cookie(sessionCookieName)
	if err != nil {
		http.Redirect(w, r, loginPathForRole(role), http.StatusSeeOther)
		return session{}, false
	}
	sess, err := h.verifySession(cookie.Value)
	if err != nil || sess.Role != role || sess.Expires <= time.Now().Unix() {
		h.clearSessionCookie(w)
		http.Redirect(w, r, loginPathForRole(role), http.StatusSeeOther)
		return session{}, false
	}
	if err := h.validateAccountSession(r.Context(), &sess); err != nil {
		h.clearSessionCookie(w)
		http.Redirect(w, r, loginPathForRole(sess.Role), http.StatusSeeOther)
		return session{}, false
	}
	return sess, true
}

func (h *Handler) renderAdmin(w http.ResponseWriter, r *http.Request, sess *session, pageData *adminPageData) {
	members, err := h.teams.ListMembers(r.Context(), sess.TeamID)
	if err != nil {
		internalError(w, r, "Failed to handle request", err)
		return
	}
	pageData.TeamName = sess.TeamName
	team, err := h.teams.FindTeamByID(r.Context(), sess.TeamID)
	if err != nil {
		internalError(w, r, "Failed to load team authentication mode", err)
		return
	}
	pageData.AuthMode = team.AuthMode
	pageData.Members = members
	pageData.ActiveMembers = make([]app.Member, 0, len(members))
	pageData.ArchivedMembers = make([]app.Member, 0, len(members))
	for _, member := range members {
		if member.ArchivedAt == nil {
			pageData.ActiveMembers = append(pageData.ActiveMembers, member)
		} else {
			pageData.ArchivedMembers = append(pageData.ArchivedMembers, member)
		}
	}
	pageData.CSRF = sess.CSRF
	pageData.EmailEnabled = h.logins.EmailEnabled()
	if !pageData.EmailEnabled && pageData.AuthMode == app.AuthModeLegacy {
		pageData.Messages = append([]string{"Вход по email отключён. Выдавайте одноразовые ссылки из ростера."}, pageData.Messages...)
	}
	h.render(r.Context(), w, "admin.html", pageData)
}

func (h *Handler) renderAdminStatus(w http.ResponseWriter, r *http.Request, sess *session, message string, status int) {
	h.renderAdminStatusMessages(w, r, sess, []string{message}, status)
}

func (h *Handler) renderAdminStatusMessages(w http.ResponseWriter, r *http.Request, sess *session, messages []string, status int) {
	members, err := h.teams.ListMembers(r.Context(), sess.TeamID)
	if err != nil {
		internalError(w, r, "Failed to handle request", err)
		return
	}
	team, err := h.teams.FindTeamByID(r.Context(), sess.TeamID)
	if err != nil {
		internalError(w, r, "Failed to load team authentication mode", err)
		return
	}
	pageData := adminPageData{TeamName: sess.TeamName, AuthMode: team.AuthMode, Members: members, CSRF: sess.CSRF, EmailEnabled: h.logins.EmailEnabled(), Messages: messages}
	pageData.ActiveMembers = make([]app.Member, 0, len(members))
	pageData.ArchivedMembers = make([]app.Member, 0, len(members))
	for _, member := range members {
		if member.ArchivedAt == nil {
			pageData.ActiveMembers = append(pageData.ActiveMembers, member)
		} else {
			pageData.ArchivedMembers = append(pageData.ArchivedMembers, member)
		}
	}
	if !pageData.EmailEnabled && pageData.AuthMode == app.AuthModeLegacy {
		pageData.Messages = append([]string{"Вход по email отключён. Выдавайте одноразовые ссылки из ростера."}, pageData.Messages...)
	}
	h.renderStatus(r.Context(), w, "admin.html", pageData, status)
}

func (h *Handler) renderLogin(ctx context.Context, w http.ResponseWriter, language, message string) {
	data := h.loginData(language, message)
	w.Header().Set("Cache-Control", "no-store")
	h.render(ctx, w, "login.html", data)
}

func (h *Handler) renderLoginStatus(ctx context.Context, w http.ResponseWriter, language, message string, status int) {
	data := h.loginData(language, "")
	data.Error = message
	w.Header().Set("Cache-Control", "no-store")
	h.renderStatus(ctx, w, "login.html", data, status)
}

func (h *Handler) loginData(language, message string) loginPageData {
	data := loginPageData{Language: language, Message: message, EmailEnabled: h.logins.EmailEnabled()}
	if language == "ru" {
		data.Title, data.Team, data.Email, data.Submit, data.Password, data.LinkSubmit = "Вход в команду", "Команда", "Email", "Войти", "Пароль", "Получить ссылку для входа"
		data.Recovery = "Восстановить пароль"
	} else {
		data.Title, data.Team, data.Email, data.Submit, data.Password, data.LinkSubmit = "Sign in to your team", "Team", "Email", "Sign in", "Password", "Get a sign-in link"
		data.Recovery = "Reset password"
	}
	return data
}

func (h *Handler) render(ctx context.Context, w http.ResponseWriter, name string, data any) {
	h.renderStatus(ctx, w, name, data, http.StatusOK)
}

func internalError(w http.ResponseWriter, r *http.Request, message string, err error) {
	slog.ErrorContext(r.Context(), message, "path", r.URL.Path, "reason", err)
	http.Error(w, "Internal server error", http.StatusInternalServerError)
}

func (h *Handler) renderStatus(ctx context.Context, w http.ResponseWriter, name string, data any, status int) {
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.WriteHeader(status)
	if name == "retro_board_fragment.html" {
		if err := h.page.ExecuteTemplate(w, name, data); err != nil {
			slog.ErrorContext(ctx, "Failed to render HTML template", "template", name, "reason", err)
		}
		return
	}
	view := makePageView(name, data, status)
	if err := h.page.ExecuteTemplate(w, name, view); err != nil {
		slog.ErrorContext(ctx, "Failed to render HTML template", "template", name, "reason", err)
		return
	}
}

func makePageView(name string, data any, status int) pageView {
	switch page := data.(type) {
	case *adminPageData:
		data = *page
	case *retrospectivesPageData:
		data = *page
	case *boardPageData:
		data = *page
	case *archiveConfirmPageData:
		data = *page
	case *memberFormPageData:
		data = *page
	case *profilePageData:
		data = *page
	case *emailConfirmPageData:
		data = *page
	}
	view := pageView{Language: "ru", Title: "KudoRetro", Data: data}
	addMessage := func(text string, isError bool) {
		if text == "" {
			return
		}
		message := pageMessage{Text: text, Kind: "success", Role: "status"}
		if strings.HasPrefix(text, "Вход по email отключён") {
			message.Kind = "info"
		}
		if isError {
			message.Kind, message.Role = "error", "alert"
		}
		view.Messages = append(view.Messages, message)
	}
	switch page := data.(type) {
	case adminPageData:
		view.Title, view.TeamName, view.Role = "Участники · KudoRetro", page.TeamName, "admin"
		view.CSRF = page.CSRF
		view.UserName, view.ActiveNav = "Администратор", "members"
		view.IssuedURL = page.IssuedURL
		if page.NewMember {
			view.Title = "Добавить участников · KudoRetro"
		}
		for _, message := range page.Messages {
			addMessage(message, strings.HasPrefix(message, "Строка "))
		}
	case loginPageData:
		view.Language, view.Title = page.Language, page.Title+" · KudoRetro"
		view.Auth = true
		addMessage(page.Message, false)
	case retrospectivesPageData:
		view.Title, view.TeamName, view.Role, view.Language = "Ретроспективы · KudoRetro", page.TeamName, page.Role, page.Language
		view.CSRF = page.CSRF
		view.CSRFMeta = page.CSRF
		view.UserAvatar = page.UserAvatar
		view.ActiveNav = "retrospectives"
		if page.New {
			view.Title = "Новое ретро · KudoRetro"
		}
		if page.Role == "admin" {
			view.UserName = "Администратор"
		} else {
			view.UserName = page.UserName
		}
		for _, message := range page.Messages {
			addMessage(message, true)
		}
	case boardPageData:
		view.Title, view.Role, view.CSRFMeta, view.WithHTMX, view.Language = page.Board.Retro.Title+" · KudoRetro", page.Role, page.CSRF, true, page.Language
		view.CSRF, view.TeamName = page.CSRF, page.TeamName
		view.RetroTitle = page.Board.Retro.Title
		view.UserAvatar = page.UserAvatar
		view.ActiveNav, view.UserName = "retrospectives", page.UserName
		if page.Role == "admin" {
			view.UserName = "Администратор"
		}
		for _, message := range page.Messages {
			addMessage(message, true)
		}
	case archiveConfirmPageData:
		view.Title, view.TeamName, view.Role, view.CSRF = "Архивировать участника · KudoRetro", page.TeamName, "admin", page.CSRF
		view.UserName, view.ActiveNav = "Администратор", "members"
	case memberFormPageData:
		view.Title, view.TeamName, view.Role, view.CSRF = "Изменить участника · KudoRetro", page.TeamName, "admin", page.CSRF
		view.UserName, view.ActiveNav = "Администратор", "members"
		if page.Restore {
			view.Title = "Восстановить участника · KudoRetro"
		}
		for _, message := range page.Messages {
			addMessage(message, true)
		}
	case profilePageData:
		view.Title, view.TeamName, view.Role, view.CSRF = "Профиль · KudoRetro", page.TeamName, page.Role, page.CSRF
		view.CSRFMeta, view.WithHTMX = page.CSRF, true
		view.UserName = page.Member.DisplayName
		view.UserAvatar = page.Member
		for _, message := range page.Messages {
			addMessage(message.Text, message.IsError)
		}
	case emailConfirmPageData:
		view.Title, view.Auth = "Подтверждение email · KudoRetro", true
	case map[string]string:
		switch name {
		case "admin_login.html":
			view.Title = "Вход администратора · KudoRetro"
			view.Auth = true
		case "consume_login.html":
			view.Title = "Подтверждение входа · KudoRetro"
			view.Auth = true
		case "member.html":
			view.Title, view.Role, view.CSRF, view.CSRFMeta, view.TeamName = "KudoRetro", "participant", page["CSRF"], page["CSRF"], page["TeamName"]
			view.UserName, view.ActiveNav = page["Name"], "retrospectives"
		}
		if name == "admin_login.html" {
			view.Data = page
		}
	}
	if name == "index.html" {
		view.Auth = true
		view.Title = "KudoRetro"
	}
	if name == "archive_confirm.html" {
		view.Language = "ru"
	}
	if name == "member_form.html" && status >= http.StatusBadRequest {
		for i := range view.Messages {
			view.Messages[i].Kind, view.Messages[i].Role = "error", "alert"
		}
	}
	if name == "admin.html" && status >= http.StatusBadRequest {
		for i := range view.Messages {
			view.Messages[i].Kind, view.Messages[i].Role = "error", "alert"
		}
	}
	return view
}

func presentPhase(phase domain.RetroPhase, language string) phasePresentation {
	if language == "en" {
		switch phase {
		case domain.PhaseCollect:
			return phasePresentation{Label: "Collecting", Class: "phase-badge--collect"}
		case domain.PhaseGrouping:
			return phasePresentation{Label: "Grouping", Class: "phase-badge--grouping"}
		case domain.PhaseVoting:
			return phasePresentation{Label: "Voting", Class: "phase-badge--voting"}
		case domain.PhaseDiscussion:
			return phasePresentation{Label: "Discussion", Class: "phase-badge--discussion"}
		default:
			return phasePresentation{Label: "Unknown phase", Class: "phase-badge--unknown"}
		}
	}
	switch phase {
	case domain.PhaseCollect:
		return phasePresentation{Label: "Сбор", Class: "phase-badge--collect"}
	case domain.PhaseGrouping:
		return phasePresentation{Label: "Группировка", Class: "phase-badge--grouping"}
	case domain.PhaseVoting:
		return phasePresentation{Label: "Голосование", Class: "phase-badge--voting"}
	case domain.PhaseDiscussion:
		return phasePresentation{Label: "Обсуждение", Class: "phase-badge--discussion"}
	default:
		return phasePresentation{Label: "Неизвестный этап", Class: "phase-badge--unknown"}
	}
}

func newPageHeading(title, action, actionURL string) pageHeadingData {
	return pageHeadingData{Title: title, Action: action, ActionURL: actionURL}
}

func phaseStepClass(current, step domain.RetroPhase) string {
	rank := map[domain.RetroPhase]int{
		"collect":    0,
		"grouping":   1,
		"voting":     2,
		"discussion": 3,
		"results":    4,
	}
	if rank[current] == rank[step] {
		return "is-current"
	}
	if rank[current] > rank[step] {
		return "is-done"
	}
	return "is-future"
}

func cardCountLabel(count int, language string) string {
	word := "карточек"
	if language == "en" {
		word = "cards"
		if count == 1 {
			word = "card"
		}
	} else {
		lastTwo, last := count%100, count%10
		switch {
		case lastTwo >= 11 && lastTwo <= 14:
			word = "карточек"
		case last == 1:
			word = "карточка"
		case last >= 2 && last <= 4:
			word = "карточки"
		}
	}
	return strconv.Itoa(count) + " " + word
}

func formatDate(date time.Time, language string) string {
	date = date.In(displayLocation())
	if language == "en" {
		return date.Format("Jan 2, 2006 15:04")
	}
	return date.Format("02.01.2006 15:04")
}

func kudosCountLabel(count int, _ string) string {
	return strconv.Itoa(count) + " kudos"
}

func displayLocation() *time.Location {
	name := strings.TrimSpace(os.Getenv("TZ"))
	if name == "" {
		name = "UTC"
	}
	location, err := time.LoadLocation(name)
	if err != nil {
		return time.UTC
	}
	return location
}

func memberInitials(name string) string {
	parts := strings.Fields(name)
	if len(parts) == 0 {
		return "?"
	}
	first := []rune(parts[0])
	out := string(first[0])
	if len(parts) > 1 {
		r := []rune(parts[len(parts)-1])
		out += string(r[0])
	}
	return strings.ToUpper(out)
}

func avatarColor(id domain.ID, configured string) string {
	if configured != "" {
		return configured
	}
	palette := []string{"#7c3aed", "#0369a1", "#15803d", "#be123c", "#a16207", "#0f766e"}
	var n int
	for _, r := range string(id) {
		n = (n*31 + int(r)) % len(palette)
	}
	return palette[n]
}

func (h *Handler) setSessionCookie(w http.ResponseWriter, r *http.Request, sess *session) {
	data, _ := json.Marshal(sess) //nolint:errchkjson,errcheck // Сессионная структура содержит только JSON-совместимые скалярные поля.
	encoded := base64.RawURLEncoding.EncodeToString(data)
	mac := hmac.New(sha256.New, h.cookieKey)
	_, _ = mac.Write([]byte(encoded))
	value := encoded + "." + base64.RawURLEncoding.EncodeToString(mac.Sum(nil))
	expires := time.Unix(sess.Expires, 0)
	maxAge := int(time.Until(expires).Seconds())
	//nolint:gosec // Secure включается для HTTPS или при явной конфигурации прокси.
	http.SetCookie(w, &http.Cookie{Name: sessionCookieName, Value: value, Path: "/", HttpOnly: true, Secure: h.secureCookie || r.TLS != nil, SameSite: http.SameSiteLaxMode, Expires: expires, MaxAge: maxAge})
}

func (h *Handler) verifySession(value string) (session, error) {
	parts := strings.Split(value, ".")
	if len(parts) != 2 {
		return session{}, errInvalidSession
	}
	signature, err := base64.RawURLEncoding.DecodeString(parts[1])
	if err != nil {
		return session{}, errInvalidSessionSignature
	}
	mac := hmac.New(sha256.New, h.cookieKey)
	_, _ = mac.Write([]byte(parts[0]))
	if !hmac.Equal(signature, mac.Sum(nil)) {
		return session{}, errInvalidSessionSignature
	}
	payload, err := base64.RawURLEncoding.DecodeString(parts[0])
	if err != nil {
		return session{}, errInvalidSessionPayload
	}
	var sess session
	if err := json.Unmarshal(payload, &sess); err != nil {
		return session{}, errInvalidSessionPayload
	}
	return sess, nil
}

func (h *Handler) clearSessionCookie(w http.ResponseWriter) {
	//nolint:gosec // Cookie удаления сохраняет HttpOnly, SameSite и Secure из конфигурации.
	http.SetCookie(w, &http.Cookie{Name: sessionCookieName, Value: "", Path: "/", HttpOnly: true, Secure: h.secureCookie, SameSite: http.SameSiteLaxMode, MaxAge: -1})
}

func randomCSRF() string {
	return rand.Text()
}

func parseRosterLine(line string) (name, email string, err error) {
	line = strings.TrimSpace(line)
	start := strings.LastIndex(line, "<")
	end := strings.LastIndex(line, ">")
	if start <= 0 || end != len(line)-1 || end < start {
		return "", "", errInvalidRosterRow
	}
	name = strings.TrimSpace(line[:start])
	email = app.NormalizeEmail(line[start+1 : end])
	if name == "" || !app.ValidEmail(email) {
		return "", "", errInvalidRosterRow
	}
	return name, email, nil
}

func rosterLineError(line int, message string) string {
	return "Строка " + strconv.Itoa(line) + ": " + message
}

func formatAddedMessage(count int) string {
	return "Добавлено участников: " + strconv.Itoa(count)
}

func languageFromAcceptLanguage(header string) string {
	for _, value := range strings.Split(header, ",") {
		language := strings.ToLower(strings.TrimSpace(strings.SplitN(value, ";", 2)[0]))
		if strings.HasPrefix(language, "ru") {
			return "ru"
		}
		if strings.HasPrefix(language, "en") {
			return "en"
		}
	}
	return "en"
}

func supportedLanguage(language string) string {
	if strings.EqualFold(language, "ru") {
		return "ru"
	}
	return "en"
}

func genericLoginMessage(language string) string {
	if language == "ru" {
		return "Если адрес есть в команде, письмо отправлено."
	}
	return "If the address belongs to a team, an email has been sent."
}

func clientIP(r *http.Request) string {
	address, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		return r.RemoteAddr
	}
	return address
}

func loginPathForRole(role string) string {
	if role == "participant" {
		return "/login"
	}
	return "/admin/login"
}
