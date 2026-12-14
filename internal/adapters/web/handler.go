package web

import (
	"context"
	"crypto/aes"
	"crypto/cipher"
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
	"net/url"
	"os"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	sseadapter "github.com/fpawel/kudoretro/internal/adapters/sse"
	"github.com/fpawel/kudoretro/internal/app"
	"github.com/fpawel/kudoretro/internal/domain"
)

var (
	errInvalidSession        = errors.New("invalid session")
	errInvalidSessionPayload = errors.New("invalid session payload")
	errInvalidRosterRow      = errors.New("invalid roster row")
	//go:embed templates/*.html templates/partials/*.html static/*
	templateFiles embed.FS
)

const sessionCookieName = "kudoretro_session"
const boardFlashCookieName = "kudoretro_board_flash"
const languageCookieName = "kudoretro_language"
const participantSessionLifetime = 8 * time.Hour
const loginFormLifetime = 10 * time.Minute

type Handler struct {
	teams         app.TeamService
	mailer        app.CredentialMailer
	passwordAuth  *app.PasswordAuthService
	avatars       app.AvatarService
	retros        app.RetroService
	events        *sseadapter.Hub
	page          map[string]*template.Template
	sessionCipher cipher.AEAD
	baseURL       string
	secureCookie  bool
}

type session struct {
	Role        string           `json:"r"`
	Language    string           `json:"l,omitempty"`
	AccountID   domain.ID        `json:"a,omitempty"`
	TeamID      domain.ID        `json:"t"`
	MemberID    domain.ID        `json:"m,omitempty"`
	TeamName    string           `json:"n,omitempty"`
	CSRF        string           `json:"c,omitempty"`
	Expires     int64            `json:"e"`
	AuthVersion int64            `json:"v,omitempty"`
	PersonalKey *app.PersonalKey `json:"k,omitempty"`
	Member      app.Member       `json:"-"`
}

type adminPageData struct {
	TeamName         string
	Members          []app.Member
	ActiveMembers    []app.Member
	ArchivedMembers  []app.Member
	CurrentMemberID  domain.ID
	ActiveAdminCount int
	CSRF             string
	Messages         []string
	NewMember        bool
	RosterDraft      string
}

type archiveConfirmPageData struct {
	TeamName          string
	Member            app.Member
	FacilitatedRetros []app.RetrospectiveListItem
	CSRF              string
}

type profileNotice struct {
	Text    string
	IsError bool
}

type profilePageData struct {
	TeamName     string
	Member       app.Member
	NameDraft    string
	HasNameDraft bool
	CSRF         string
	Messages     []profileNotice
	NameError    string
	AvatarError  string
	NewEmail     string
	EmailError   string
}

type emailChangeConfirmPageData struct {
	Token       string
	MaskedEmail string
	Message     string
}

type rosterRowData struct {
	Member           app.Member
	CurrentMemberID  domain.ID
	ActiveAdminCount int
	CSRF             string
}

type loginPageData struct {
	Language   string
	Title      string
	Message    string
	Error      string
	EmailValue string
	CSRF       string
}

type teamSelectionPageData struct {
	Email           string
	Memberships     []app.Member
	CurrentMemberID domain.ID
	CSRF            string
}

type privacyPageData struct {
	BackHref   string
	TeamName   string
	CSRF       string
	UserName   string
	UserAvatar app.Member
}

type credentialPageData struct {
	ID            string
	Activation    bool
	CodeStep      bool
	Message       string
	CodeError     string
	PasswordError string
	ConfirmError  string
	Email         string
	CSRF          string
}

type credentialErrorField uint8

const (
	credentialErrorNone credentialErrorField = iota
	credentialErrorCode
	credentialErrorPassword
	credentialErrorConfirmation
)

type pageMessage struct {
	Text string
	Kind string
	Role string
}

type pageView struct {
	Language        string
	Title           string
	TeamName        string
	HasSession      bool
	CanManageTeam   bool
	Memberships     []app.Member
	CurrentMemberID domain.ID
	CSRF            string
	CSRFMeta        string
	WithHTMX        bool
	WithSSE         bool
	Messages        []pageMessage
	UserName        string
	UserAvatar      app.Member
	ActiveNav       string
	RetroTitle      string
	Auth            bool
	Document        bool
	PrivacyPage     bool
	PrivacyGuest    bool
	Data            any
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

func NewHandler(teams app.TeamService, mailer app.CredentialMailer, passwordAuth *app.PasswordAuthService, avatars app.AvatarService, retros app.RetroService, events *sseadapter.Hub, cookieSecret, baseURL string) (http.Handler, error) {
	if mailer == nil {
		panic("web: credential mailer is required")
	}
	if passwordAuth == nil {
		panic("web: password auth service is required")
	}
	if events == nil {
		panic("web: event hub is required")
	}
	sessionCipher, err := newSessionAEAD([]byte(cookieSecret))
	if err != nil {
		return nil, fmt.Errorf("initialize session cookie encryption: %w", err)
	}
	functions := template.FuncMap{
		"text":          text,
		"hintAttrs":     hintAttrs,
		"formTextLimit": formTextLimit,
		"phase":         presentPhase,
		"phaseStep":     phaseStepClass,
		"phaseStepLabel": func(phase domain.RetroPhase, language string) string {
			key := "common.phase_unknown"
			switch phase {
			case domain.PhaseCollect:
				key = "common.phase_collect"
			case domain.PhaseGrouping:
				key = "common.phase_grouping"
			case domain.RetroPhase("voting"):
				key = "common.phase_voting"
			case domain.RetroPhase("discussion"):
				key = "common.phase_discussion"
			case domain.RetroPhase("results"):
				key = "common.phase_results"
			}
			return text(language, key)
		},
		"heading": newPageHeading,
		"headingCount": func(title, action, actionURL string, count int) pageHeadingData {
			return pageHeadingData{Title: title, Action: action, ActionURL: actionURL, Count: count, ShowCount: true}
		},
		"headingSubmit": func(title, action, formID string) pageHeadingData {
			return pageHeadingData{Title: title, Action: action, FormID: formID}
		},
		"boardColumn": func(data boardPageData, column domain.RetroColumn) boardColumnTemplateData {
			return boardColumnTemplateData{Data: data, Column: column}
		},
		"tabKey": boardTabKey,
		"isSelectedBoardColumn": func(data boardPageData, column domain.RetroColumn) bool {
			return data.SelectedTab == boardTabKey(column)
		},
		"boardCount": boardColumnCount,
		"add1":       func(value int) int { return value + 1 },
		"actionItemToggle": func(item domain.ActionItem, canToggle bool, csrf, source string, retroID domain.ID, status string) actionItemToggleData {
			return actionItemToggleData{Item: item, CanToggle: canToggle, CSRF: csrf, Source: source, RetroID: retroID, Status: status}
		},
		"entryDeleteConfirmation": func(text, locale string) string {
			runes := []rune(text)
			if len(runes) > 60 {
				text = string(runes[:60]) + "…"
			}
			if locale == "en" {
				return "Delete entry “" + text + "”? This cannot be undone."
			}
			return "Удалить запись «" + text + "»? Восстановить нельзя."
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
		"count":      cardCountLabel,
		"voteLabel":  voteCountLabel,
		"date":       formatDate,
		"dateOnly":   formatDateOnly,
		"kudosCount": kudosCountLabel,
		"memberIsActive": func(members []app.Member, memberID domain.ID) bool {
			for index := range members {
				member := &members[index]
				if member.ID == memberID && member.ArchivedAt == nil {
					return true
				}
			}
			return false
		},
		"initials":    memberInitials,
		"avatarColor": avatarColor,
		"avatar": func(member app.Member, size, alt string) avatarView {
			return avatarTemplateData(&member, size, alt)
		},
		"rosterRow": func(member app.Member, currentMemberID domain.ID, activeAdminCount int, csrf string) rosterRowData {
			return rosterRowData{Member: member, CurrentMemberID: currentMemberID, ActiveAdminCount: activeAdminCount, CSRF: csrf}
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
	}
	pages := make(map[string]*template.Template, 2)
	for _, locale := range []string{string(languageRussian), string(languageEnglish)} {
		page, parseErr := parsePageTemplate(functions, locale)
		if parseErr != nil {
			return nil, fmt.Errorf("parse %s web templates: %w", locale, parseErr)
		}
		pages[locale] = page
	}
	handler := &Handler{
		teams: teams, mailer: mailer, passwordAuth: passwordAuth, avatars: avatars, retros: retros, events: events, page: pages, sessionCipher: sessionCipher, baseURL: strings.TrimRight(baseURL, "/"),
		secureCookie: strings.HasPrefix(strings.ToLower(baseURL), "https://"),
	}
	mux := http.NewServeMux()
	staticFiles, err := fs.Sub(templateFiles, "static")
	if err != nil {
		return nil, fmt.Errorf("open embedded static files: %w", err)
	}
	mux.Handle("GET /static/", http.StripPrefix("/static/", http.FileServer(http.FS(staticFiles))))
	mux.HandleFunc("GET /{$}", handler.landing)
	mux.HandleFunc("POST /logout", handler.logout)
	mux.HandleFunc("POST /language", handler.setLanguage)
	mux.HandleFunc("GET /profile", handler.profilePage)
	mux.HandleFunc("POST /profile/email", handler.requestProfileEmailChange)
	mux.HandleFunc("GET /profile/email/confirm", handler.confirmProfileEmailChange)
	mux.HandleFunc("POST /profile/email/confirm", handler.postConfirmProfileEmailChange)
	mux.HandleFunc("POST /profile/avatar", handler.uploadAvatar)
	mux.HandleFunc("POST /profile/avatar/delete", handler.deleteOwnAvatar)
	mux.HandleFunc("GET /avatars/{file}", handler.avatarImage)
	mux.HandleFunc("GET /admin", handler.adminRoster)
	mux.HandleFunc("GET /admin/members", handler.adminRoster)
	mux.HandleFunc("GET /admin/members/new", handler.newMemberPage)
	mux.HandleFunc("POST /admin/members", handler.addMembers)
	mux.HandleFunc("POST /admin/members/{id}/name", handler.updateMemberName)
	mux.HandleFunc("POST /admin/members/{id}/activation", handler.resendActivation)
	mux.HandleFunc("POST /admin/members/{id}/admin", handler.setMemberAdmin)
	mux.HandleFunc("POST /admin/members/{id}/archive", handler.archiveMember)
	mux.HandleFunc("GET /admin/members/{id}/archive/confirm", handler.confirmArchiveMemberPage)
	mux.HandleFunc("GET /retrospectives/new", handler.newRetrospectivePage)
	mux.HandleFunc("POST /retrospectives", handler.createRetrospective)
	mux.HandleFunc("POST /retrospectives/{id}/reveal", handler.revealRetrospective)
	mux.HandleFunc("POST /retrospectives/{id}/facilitator", handler.reassignFacilitator)
	mux.HandleFunc("POST /retrospectives/{id}/voting/start", handler.startVoting)
	mux.HandleFunc("POST /retrospectives/{id}/voting/finish", handler.finishVoting)
	mux.HandleFunc("POST /retrospectives/{id}/votes/add", handler.changeVote)
	mux.HandleFunc("POST /retrospectives/{id}/votes/remove", handler.changeVote)
	mux.HandleFunc("POST /retrospectives/{id}/reactions/add", handler.changeKudosReaction)
	mux.HandleFunc("POST /retrospectives/{id}/reactions/remove", handler.changeKudosReaction)
	mux.HandleFunc("POST /retrospectives/{id}/voting/done", handler.setVotingDone)
	mux.HandleFunc("POST /retrospectives/{id}/voting/continue", handler.setVotingDone)
	mux.HandleFunc("POST /retrospectives/{id}/action-items", handler.addActionItem)
	mux.HandleFunc("POST /retrospectives/{id}/action-items/edit", handler.openActionItemEdit)
	mux.HandleFunc("POST /retrospectives/{id}/action-items/update", handler.updateActionItem)
	mux.HandleFunc("POST /retrospectives/{id}/action-items/delete", handler.deleteActionItem)
	mux.HandleFunc("POST /action-items/toggle", handler.toggleTeamActionItem)
	mux.HandleFunc("POST /retrospectives/{id}/discussion/finish", handler.finishDiscussion)
	mux.HandleFunc("GET /login", handler.participantLoginPage)
	mux.HandleFunc("GET /privacy", handler.privacyPage)
	mux.HandleFunc("POST /login", handler.requestEmailLogin)
	mux.HandleFunc("GET /teams", handler.teamsPage)
	mux.HandleFunc("POST /teams/select", handler.selectTeam)
	mux.HandleFunc("GET /activate", handler.activatePage)
	mux.HandleFunc("POST /activate", handler.activateAccount)
	mux.HandleFunc("GET /password/recover", handler.recoveryPage)
	mux.HandleFunc("POST /password/recover", handler.passwordRecovery)
	mux.HandleFunc("GET /team", handler.participantHome)
	mux.HandleFunc("GET /retrospectives", handler.retrospectivesPage)
	mux.HandleFunc("GET /action-items", handler.teamActionItemsPage)
	mux.HandleFunc("GET /retrospectives/{id}", handler.retroBoard)
	mux.HandleFunc("GET /retrospectives/{id}/fragment", handler.boardFragment)
	mux.HandleFunc("GET /retrospectives/{id}/export.md", handler.exportRetroResults)
	mux.HandleFunc("POST /retrospectives/{id}/cards", handler.addRetroCard)
	mux.HandleFunc("POST /retrospectives/{id}/cards/edit", handler.openRetroCardEdit)
	mux.HandleFunc("POST /retrospectives/{id}/cards/update", handler.editRetroCard)
	mux.HandleFunc("POST /retrospectives/{id}/cards/delete", handler.deleteRetroCard)
	mux.HandleFunc("POST /retrospectives/{id}/entries/delete", handler.deleteModeratedEntry)
	mux.HandleFunc("POST /retrospectives/{id}/kudos", handler.addRetroKudos)
	mux.HandleFunc("POST /retrospectives/{id}/kudos/edit", handler.openRetroKudosEdit)
	mux.HandleFunc("POST /retrospectives/{id}/kudos/update", handler.editRetroKudos)
	mux.HandleFunc("POST /retrospectives/{id}/kudos/delete", handler.deleteRetroKudos)
	mux.HandleFunc("POST /retrospectives/{id}/group", handler.groupRetroEntries)
	mux.HandleFunc("POST /retrospectives/{id}/groups/{theme_id}/title", handler.updateGroupTitle)
	mux.HandleFunc("POST /retrospectives/{id}/groups/{theme_id}/cards/{card_id}/remove", handler.removeCardFromGroup)
	mux.HandleFunc("GET /retrospectives/{id}/events", handler.retroEvents)
	return withRequestLanguage(validateFormSubmissions(mux)), nil
}

func parsePageTemplate(functions template.FuncMap, locale string) (*template.Template, error) {
	localizedFunctions := make(template.FuncMap, len(functions))
	for name, function := range functions {
		localizedFunctions[name] = function
	}
	localizedFunctions["hintAttrs"] = func(key string, arguments ...any) (template.HTMLAttr, error) {
		return hintAttrsLanguage(locale, key, arguments...)
	}
	localizedFunctions["heading"] = func(title, action, actionURL string) pageHeadingData {
		return pageHeadingData{Title: translatePhrase(locale, title), Action: translatePhrase(locale, action), ActionURL: actionURL}
	}
	localizedFunctions["headingCount"] = func(title, action, actionURL string, count int) pageHeadingData {
		return pageHeadingData{Title: translatePhrase(locale, title), Action: translatePhrase(locale, action), ActionURL: actionURL, Count: count, ShowCount: true}
	}
	localizedFunctions["headingSubmit"] = func(title, action, formID string) pageHeadingData {
		return pageHeadingData{Title: translatePhrase(locale, title), Action: translatePhrase(locale, action), FormID: formID}
	}
	page := template.New("pages").Funcs(localizedFunctions)
	paths, err := fs.Glob(templateFiles, "templates/*.html")
	if err != nil {
		return nil, fmt.Errorf("find page templates: %w", err)
	}
	partials, err := fs.Glob(templateFiles, "templates/partials/*.html")
	if err != nil {
		return nil, fmt.Errorf("find partial templates: %w", err)
	}
	paths = append(paths, partials...)
	for _, name := range paths {
		source, readErr := templateFiles.ReadFile(name)
		if readErr != nil {
			return nil, fmt.Errorf("read template %s: %w", name, readErr)
		}
		base := name[strings.LastIndex(name, "/")+1:]
		_, parseErr := page.New(base).Parse(localizeTemplateSource(string(source), locale))
		if parseErr != nil {
			return nil, fmt.Errorf("parse template %s: %w", name, parseErr)
		}
	}
	return page, nil
}

func (h *Handler) landing(w http.ResponseWriter, r *http.Request) { h.participantLoginPage(w, r) }

func (h *Handler) logout(w http.ResponseWriter, r *http.Request) {
	if err := r.ParseForm(); err != nil {
		writeFormError(w, formErrorMessage)
		return
	}
	cookie, err := r.Cookie(sessionCookieName)
	if err != nil {
		http.Error(w, "Недостаточно прав для этого действия.", http.StatusForbidden)
		return
	}
	sess, err := h.verifySession(cookie.Value)
	if err != nil || sess.Expires <= time.Now().Unix() || !validFormCSRF(r, sess.CSRF) {
		http.Error(w, "Недостаточно прав для этого действия.", http.StatusForbidden)
		return
	}
	h.clearSessionCookie(w)
	http.Redirect(w, r, "/", http.StatusSeeOther)
}

func (h *Handler) teamsPage(w http.ResponseWriter, r *http.Request) {
	sess, ok := h.accountSession(w, r)
	if !ok {
		return
	}
	memberships, err := h.passwordAuth.ActiveMemberships(r.Context(), sess.AccountID)
	if err != nil {
		internalError(w, r, "Failed to load account memberships", err)
		return
	}
	if len(memberships) == 0 {
		h.clearSessionCookie(w)
		http.Redirect(w, r, "/login", http.StatusSeeOther)
		return
	}
	if len(memberships) == 1 {
		account, accountErr := h.passwordAuth.ValidateAccountSession(r.Context(), sess.AccountID, sess.AuthVersion)
		if accountErr != nil {
			h.clearSessionCookie(w)
			http.Redirect(w, r, "/login", http.StatusSeeOther)
			return
		}
		if sessionErr := h.setMemberSession(w, r, &account, &memberships[0]); sessionErr != nil {
			internalError(w, r, "Failed to create session cookie", sessionErr)
			return
		}
		http.Redirect(w, r, "/team", http.StatusSeeOther)
		return
	}
	account, err := h.passwordAuth.ValidateAccountSession(r.Context(), sess.AccountID, sess.AuthVersion)
	if err != nil {
		h.clearSessionCookie(w)
		http.Redirect(w, r, "/login", http.StatusSeeOther)
		return
	}
	if _, cookieErr := r.Cookie(languageCookieName); cookieErr != nil {
		preferredLanguage := account.Language
		if preferredLanguage == "" && len(memberships) > 0 {
			preferredLanguage = memberships[0].TeamLanguage
		}
		if preferredLanguage != "" {
			*r = *r.WithContext(context.WithValue(r.Context(), requestLanguageContextKey{}, preferredLanguage))
		}
	}
	csrf := sess.CSRF
	if csrf == "" {
		csrf = randomCSRF()
		sess.CSRF = csrf
		if err := h.setSessionCookie(w, r, &sess); err != nil {
			internalError(w, r, "Failed to create session cookie", err)
			return
		}
	}
	currentMemberID := sess.MemberID
	h.render(r.Context(), w, "teams.html", teamSelectionPageData{Email: account.Email, Memberships: memberships, CurrentMemberID: currentMemberID, CSRF: csrf})
}

func (h *Handler) selectTeam(w http.ResponseWriter, r *http.Request) {
	if err := r.ParseForm(); err != nil {
		writeFormError(w, formErrorMessage)
		return
	}
	sess, ok := h.accountSession(w, r)
	if !ok {
		return
	}
	if !validFormCSRF(r, sess.CSRF) {
		http.Error(w, "Недостаточно прав для этого действия.", http.StatusForbidden)
		return
	}
	account, err := h.passwordAuth.ValidateAccountSession(r.Context(), sess.AccountID, sess.AuthVersion)
	if err != nil {
		h.clearSessionCookie(w)
		http.Redirect(w, r, "/login", http.StatusSeeOther)
		return
	}
	memberships, err := h.passwordAuth.ActiveMemberships(r.Context(), account.AccountID)
	if err != nil {
		internalError(w, r, "Failed to load account memberships", err)
		return
	}
	memberID, valid := requireFormID(w, r, "member_id")
	if !valid {
		return
	}
	for i := range memberships {
		member := &memberships[i]
		if member.ID == memberID {
			if sess.PersonalKey == nil {
				h.clearSessionCookie(w)
				http.Redirect(w, r, "/login", http.StatusSeeOther)
				return
			}
			account.PersonalKey = *sess.PersonalKey
			if err := h.setMemberSession(w, r, &account, member); err != nil {
				internalError(w, r, "Failed to create session cookie", err)
				return
			}
			http.Redirect(w, r, "/retrospectives", http.StatusSeeOther)
			return
		}
	}
	writeNotFound(w, "Не найдено. Обновите страницу и попробуйте ещё раз.")
}

func (h *Handler) accountSession(w http.ResponseWriter, r *http.Request) (session, bool) {
	cookie, err := r.Cookie(sessionCookieName)
	if err != nil {
		http.Redirect(w, r, "/login", http.StatusSeeOther)
		return session{}, false
	}
	sess, err := h.verifySession(cookie.Value)
	if err != nil || sess.Expires <= time.Now().Unix() || sess.AccountID == "" || sess.PersonalKey == nil || (sess.Role != "team-selection" && sess.Role != "participant") {
		h.clearSessionCookie(w)
		http.Redirect(w, r, "/login", http.StatusSeeOther)
		return session{}, false
	}
	return sess, true
}

func (h *Handler) setMemberSession(w http.ResponseWriter, r *http.Request, account *app.PasswordAccount, member *app.Member) error {
	key := account.PersonalKey
	language := member.Language
	if language == "" {
		language = member.TeamLanguage
	}
	return h.setSessionCookie(w, r, &session{Role: "participant", Language: language, AccountID: account.AccountID, TeamID: member.TeamID, MemberID: member.ID, TeamName: member.TeamName, AuthVersion: account.AuthVersion, PersonalKey: &key, CSRF: randomCSRF(), Expires: time.Now().Add(participantSessionLifetime).Unix()})
}

func (h *Handler) profilePage(w http.ResponseWriter, r *http.Request) {
	sess, member, ok := h.authorizeProfile(w, r)
	if !ok {
		return
	}
	data := profilePageData{TeamName: sess.TeamName, Member: member, CSRF: sess.CSRF}
	switch r.URL.Query().Get("message") {
	case "email-change-requested":
		data.Messages = append(data.Messages, profileNotice{Text: "Проверьте новый адрес и перейдите по ссылке из письма."})
	case "email-updated":
		data.Messages = append(data.Messages, profileNotice{Text: "Email изменён. Войдите снова с новым адресом."})
	}
	if message := avatarMessage(r); message != "" {
		data.Messages = append(data.Messages, profileNotice{Text: message})
	}
	h.renderWithSession(r.Context(), w, "profile.html", data, &sess)
}

func (h *Handler) requestProfileEmailChange(w http.ResponseWriter, r *http.Request) {
	sess, member, ok := h.authorizeProfilePost(w, r)
	if !ok {
		return
	}
	newEmail, valid := requireFormTextAllowEmpty(w, r, "new_email", maxEmailRunes)
	if !valid {
		return
	}
	currentPassword, valid := requireFormValue(w, r, "current_password")
	if !valid {
		return
	}
	err := h.passwordAuth.RequestEmailChange(r.Context(), member.AccountID, newEmail, currentPassword, clientIP(r), h.baseURL)
	if err != nil {
		data := profilePageData{TeamName: sess.TeamName, Member: member, CSRF: sess.CSRF, NewEmail: newEmail, EmailError: emailChangeMessage(err)}
		status := http.StatusBadRequest
		if errors.Is(err, app.ErrRateLimited) {
			status = http.StatusTooManyRequests
			w.Header().Set("Retry-After", "60")
		}
		h.renderStatusWithSession(r.Context(), w, "profile.html", data, status, &sess)
		return
	}
	http.Redirect(w, r, "/profile?message=email-change-requested", http.StatusSeeOther)
}

func (h *Handler) confirmProfileEmailChange(w http.ResponseWriter, r *http.Request) {
	token := r.URL.Query().Get("token")
	data := emailChangeConfirmPageData{Token: token}
	preview, err := h.passwordAuth.PreviewEmailChange(r.Context(), token)
	status := http.StatusOK
	switch {
	case errors.Is(err, app.ErrEmailAlreadyInUse):
		data.MaskedEmail = preview.MaskedEmail
		data.Message = "Этот адрес уже используется. Запросите смену email ещё раз."
		status = http.StatusConflict
	case errors.Is(err, app.ErrEmailChangeLinkInvalid):
		data.Message = "Ссылка недействительна или срок её действия истёк. Запросите смену email ещё раз."
		status = http.StatusBadRequest
	case err != nil:
		internalError(w, r, "Failed to preview account email change", err)
		return
	default:
		data.MaskedEmail = preview.MaskedEmail
	}
	h.renderStatus(r.Context(), w, "email_change_confirm.html", data, status)
}

func (h *Handler) postConfirmProfileEmailChange(w http.ResponseWriter, r *http.Request) {
	token, valid := requireFormText(w, r, "token", maxEmailTokenRunes)
	if !valid {
		return
	}
	result, err := h.passwordAuth.ConfirmEmailChange(r.Context(), token)
	if errors.Is(err, app.ErrEmailAlreadyInUse) || errors.Is(err, app.ErrEmailChangeLinkInvalid) {
		data := emailChangeConfirmPageData{Token: token}
		if errors.Is(err, app.ErrEmailAlreadyInUse) {
			data.Message = "Этот адрес уже используется. Запросите смену email ещё раз."
			preview, previewErr := h.passwordAuth.PreviewEmailChange(r.Context(), token)
			if errors.Is(previewErr, app.ErrEmailAlreadyInUse) {
				data.MaskedEmail = preview.MaskedEmail
			}
		} else {
			data.Message = "Ссылка недействительна или срок её действия истёк. Запросите смену email ещё раз."
		}
		status := http.StatusBadRequest
		if errors.Is(err, app.ErrEmailAlreadyInUse) {
			status = http.StatusConflict
		}
		h.renderStatus(r.Context(), w, "email_change_confirm.html", data, status)
		return
	}
	if err != nil && result.Account.AccountID == "" {
		internalError(w, r, "Failed to confirm account email change", err)
		return
	}
	if err != nil {
		slog.WarnContext(r.Context(), "Email changed but notification to previous address failed", "reason", err)
	}
	http.Redirect(w, r, "/login?message=email-updated", http.StatusSeeOther)
}
func (h *Handler) authorizeProfile(w http.ResponseWriter, r *http.Request) (session, app.Member, bool) {
	sess, ok := h.authorizeMember(w, r)
	if !ok {
		return session{}, app.Member{}, false
	}
	return sess, sess.Member, true
}
func (h *Handler) validateAccountSession(ctx context.Context, sess *session) error {
	if sess.Role != "team-selection" && sess.PersonalKey == nil {
		return errInvalidSession
	}
	member, err := h.passwordAuth.ValidateSession(ctx, sess.AccountID, sess.TeamID, sess.MemberID, sess.AuthVersion)
	if err != nil {
		return err
	}
	sess.Role = "participant"
	sess.Member = member
	sess.Language = member.Language
	sess.TeamName = member.TeamName
	return nil
}

func (h *Handler) authorizeProfilePost(w http.ResponseWriter, r *http.Request) (session, app.Member, bool) {
	sess, member, ok := h.authorizeProfile(w, r)
	if !ok {
		return session{}, app.Member{}, false
	}
	if err := r.ParseForm(); err != nil {
		writeFormError(w, formErrorMessage)
		return session{}, app.Member{}, false
	}
	if !validFormCSRF(r, sess.CSRF) {
		http.Error(w, "Недостаточно прав для этого действия.", http.StatusForbidden)
		return session{}, app.Member{}, false
	}
	return sess, member, true
}

func (h *Handler) authorizeAuthenticatedMemberPost(w http.ResponseWriter, r *http.Request) (session, bool) {
	sess, ok := h.authorizeMember(w, r)
	if !ok {
		return session{}, false
	}
	if err := r.ParseForm(); err != nil {
		writeFormError(w, formErrorMessage)
		return session{}, false
	}
	if !validFormCSRF(r, sess.CSRF) {
		http.Error(w, "Недостаточно прав для этого действия.", http.StatusForbidden)
		return session{}, false
	}
	return sess, true
}

func (h *Handler) adminRoster(w http.ResponseWriter, r *http.Request) {
	sess, ok := h.authorizeTeamManager(w, r)
	if !ok {
		return
	}
	h.renderAdmin(w, r, &sess, &adminPageData{})
}

func (h *Handler) newMemberPage(w http.ResponseWriter, r *http.Request) {
	sess, ok := h.authorizeTeamManager(w, r)
	if !ok {
		return
	}
	h.renderAdmin(w, r, &sess, &adminPageData{NewMember: true})
}

func (h *Handler) rosterMember(w http.ResponseWriter, r *http.Request, sess *session, archived bool) (app.Member, bool) {
	memberID, valid := requirePathID(w, r, "id")
	if !valid {
		return app.Member{}, false
	}
	members, err := h.teams.ListMembers(r.Context(), sess.TeamID)
	if err != nil {
		internalError(w, r, "Failed to load team member", err)
		return app.Member{}, false
	}
	for i := range members {
		member := &members[i]
		if member.ID == memberID && (member.ArchivedAt != nil) == archived {
			return *member, true
		}
	}
	writeNotFound(w, "Не найдено. Обновите страницу и попробуйте ещё раз.")
	return app.Member{}, false
}

func (h *Handler) updateMemberName(w http.ResponseWriter, r *http.Request) {
	sess, ok := h.authorizeTeamManagerPost(w, r)
	if !ok {
		return
	}
	member, ok := h.rosterMember(w, r, &sess, false)
	if !ok {
		return
	}
	displayName, valid := requireFormTextAllowEmpty(w, r, "display_name", maxMemberNameRunes)
	if !valid {
		return
	}
	if err := h.teams.UpdateMemberName(r.Context(), sess.TeamID, member.ID, displayName); err != nil {
		switch {
		case errors.Is(err, app.ErrDisplayNameTaken):
			http.Error(w, "Такое имя уже есть в команде", http.StatusConflict)
		case errors.Is(err, app.ErrInvalidDisplayName):
			http.Error(w, "Имя должно содержать от 1 до 100 символов", http.StatusBadRequest)
		case errors.Is(err, app.ErrNotFound):
			http.Error(w, "Участник не найден", http.StatusNotFound)
		default:
			internalError(w, r, "Failed to update team member name", err)
		}
		return
	}
	members, err := h.teams.ListMembers(r.Context(), sess.TeamID)
	if err != nil {
		internalError(w, r, "Failed to reload team roster", err)
		return
	}
	for i := range members {
		if members[i].ID == member.ID {
			member = members[i]
			break
		}
	}
	adminCount := 0
	for i := range members {
		if members[i].ArchivedAt == nil && members[i].IsAdmin {
			adminCount++
		}
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	if err := h.page[pageLanguage(r)].ExecuteTemplate(w, "active-roster-row-response", rosterRowData{Member: member, CurrentMemberID: sess.MemberID, ActiveAdminCount: adminCount, CSRF: sess.CSRF}); err != nil {
		slog.ErrorContext(r.Context(), "Failed to render updated roster row", "reason", err)
	}
}

func (h *Handler) addMembers(w http.ResponseWriter, r *http.Request) {
	sess, ok := h.authorizeTeamManagerPost(w, r)
	if !ok {
		return
	}
	memberLines, valid := requireFormTextAllowEmpty(w, r, "members", maxRosterFormRunes)
	if !valid {
		return
	}
	type memberRow struct {
		lineNumber int
		name       string
		email      string
	}
	var rows []memberRow
	var messages []string
	for lineNumber, line := range strings.Split(memberLines, "\n") {
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		name, email, err := parseRosterLine(line)
		if err != nil || utf8.RuneCountInString(name) > maxMemberNameRunes {
			messages = append(messages, rosterLineError(lineNumber+1, "укажите строку в формате Имя <email@example.com>"))
			continue
		}
		rows = append(rows, memberRow{lineNumber: lineNumber + 1, name: name, email: email})
	}
	if len(messages) > 0 {
		h.renderAdminStatusMessages(w, r, &sess, messages, http.StatusBadRequest)
		return
	}
	if len(rows) == 0 {
		h.renderAdminStatusMessages(w, r, &sess, []string{"Введите хотя бы одного участника в формате Имя <email@example.com>"}, http.StatusBadRequest)
		return
	}
	added := 0
	for _, row := range rows {
		member, err := h.teams.AddMember(r.Context(), sess.TeamID, row.name, row.email)
		if err != nil {
			switch {
			case errors.Is(err, app.ErrDuplicateEmail):
				messages = append(messages, rosterLineError(row.lineNumber, "email уже есть в ростере"))
			case errors.Is(err, app.ErrDisplayNameTaken):
				messages = append(messages, rosterLineError(row.lineNumber, "такое имя уже есть в команде"))
			default:
				messages = append(messages, rosterLineError(row.lineNumber, "проверьте имя и email"))
			}
			continue
		}
		if err := h.passwordAuth.CreateActivation(r.Context(), &member, h.baseURL); err != nil && !errors.Is(err, app.ErrPasswordAuthUnavailable) {
			slog.ErrorContext(r.Context(), "Failed to send member activation", "member_id", member.ID, "reason", err)
			messages = append(messages, rosterLineError(row.lineNumber, "участник добавлен, но письмо активации не отправлено"))
		}
		added++
	}
	if added > 0 {
		messages = append([]string{formatAddedMessage(added, pageLanguage(r))}, messages...)
	}
	h.renderAdminStatusMessages(w, r, &sess, messages, http.StatusOK)
}

func (h *Handler) resendActivation(w http.ResponseWriter, r *http.Request) {
	sess, ok := h.authorizeTeamManagerPost(w, r)
	if !ok {
		return
	}
	memberID, valid := requirePathID(w, r, "id")
	if !valid {
		return
	}
	member, err := h.teams.ValidateMemberSession(r.Context(), sess.TeamID, memberID)
	if err != nil {
		if errors.Is(err, app.ErrNotFound) {
			writeNotFound(w, "Не найдено. Обновите страницу и попробуйте ещё раз.")
		} else {
			internalError(w, r, "Failed to validate member before resending activation", err)
		}
		return
	}
	if member.EmailConfirmedAt != "" {
		h.renderAdminStatus(w, r, &sess, "Аккаунт уже активирован", http.StatusConflict)
		return
	}
	if !h.mailer.Enabled() {
		h.renderAdminStatus(w, r, &sess, "Отправка почты не настроена", http.StatusServiceUnavailable)
		return
	}
	if err := h.passwordAuth.CreateActivation(r.Context(), &member, h.baseURL); err != nil {
		slog.ErrorContext(r.Context(), "Failed to send member activation", "member_id", member.ID, "reason", err)
		h.renderAdminStatus(w, r, &sess, "Не удалось отправить письмо активации", http.StatusServiceUnavailable)
		return
	}
	h.renderAdminStatus(w, r, &sess, "Письмо активации отправлено", http.StatusOK)
}

func (h *Handler) archiveMember(w http.ResponseWriter, r *http.Request) {
	sess, ok := h.authorizeTeamManagerPost(w, r)
	if !ok {
		return
	}
	memberID, valid := requirePathID(w, r, "id")
	if !valid {
		return
	}
	if memberID == sess.MemberID {
		h.renderAdminStatus(w, r, &sess, "Нельзя архивировать свою учётную запись", http.StatusConflict)
		return
	}
	if err := h.teams.ArchiveMember(r.Context(), sess.TeamID, memberID); err != nil {
		switch {
		case errors.Is(err, app.ErrLastActiveAdministrator):
			h.renderAdminStatus(w, r, &sess, "В команде должен остаться хотя бы один администратор", http.StatusConflict)
		case errors.Is(err, app.ErrNotFound):
			h.renderAdminStatus(w, r, &sess, "Не удалось архивировать участника", http.StatusNotFound)
		default:
			internalError(w, r, "Failed to archive team member", err)
		}
		return
	}
	h.events.CloseMembership(sess.TeamID, memberID)
	h.renderAdminStatus(w, r, &sess, "Участник архивирован", http.StatusOK)
}

func (h *Handler) setMemberAdmin(w http.ResponseWriter, r *http.Request) {
	sess, ok := h.authorizeTeamManagerPost(w, r)
	if !ok {
		return
	}
	memberID, valid := requirePathID(w, r, "id")
	if !valid {
		return
	}
	isAdmin, valid := requireFormBool(w, r, "is_admin")
	if !valid {
		return
	}
	if err := h.teams.SetMemberAdmin(r.Context(), sess.TeamID, memberID, isAdmin); err != nil {
		switch {
		case errors.Is(err, app.ErrLastActiveAdministrator):
			h.renderAdminStatus(w, r, &sess, "В команде должен остаться хотя бы один администратор", http.StatusConflict)
		case errors.Is(err, app.ErrNotFound):
			writeNotFound(w, "Не найдено. Обновите страницу и попробуйте ещё раз.")
		default:
			internalError(w, r, "Failed to update team member administrator status", err)
		}
		return
	}
	message := "Права администратора сняты"
	if isAdmin {
		message = "Права администратора выданы"
	}
	h.renderAdminStatus(w, r, &sess, message, http.StatusOK)
}

func (h *Handler) confirmArchiveMemberPage(w http.ResponseWriter, r *http.Request) {
	sess, ok := h.authorizeTeamManager(w, r)
	if !ok {
		return
	}
	memberID, valid := requirePathID(w, r, "id")
	if !valid {
		return
	}
	members, err := h.teams.ListMembers(r.Context(), sess.TeamID)
	if err != nil {
		internalError(w, r, "Failed to handle request", err)
		return
	}
	for i := range members {
		member := &members[i]
		if member.ID == memberID && member.ArchivedAt == nil {
			retros, listErr := h.retros.List(r.Context(), sess.TeamID)
			if listErr != nil {
				internalError(w, r, "Failed to list retrospectives before member archive", listErr)
				return
			}
			var facilitatedRetros []app.RetrospectiveListItem
			for i := range retros {
				item := &retros[i]
				if item.Retro.FacilitatorMemberID == member.ID && item.Retro.Phase != domain.PhaseResults {
					facilitatedRetros = append(facilitatedRetros, *item)
				}
			}
			h.renderWithSession(r.Context(), w, "archive_confirm.html", archiveConfirmPageData{TeamName: sess.TeamName, Member: *member, FacilitatedRetros: facilitatedRetros, CSRF: sess.CSRF}, &sess)
			return
		}
	}
	writeNotFound(w, "Не найдено. Обновите страницу и попробуйте ещё раз.")
}

func (h *Handler) participantLoginPage(w http.ResponseWriter, r *http.Request) {
	csrf := randomCSRF()
	if err := h.setSessionCookie(w, r, &session{Role: "login", CSRF: csrf, Expires: time.Now().Add(loginFormLifetime).Unix()}); err != nil {
		internalError(w, r, "Failed to create session cookie", err)
		return
	}
	message := ""
	if r.URL.Query().Get("message") == "email-updated" {
		message = "Email изменён. Войдите снова с новым адресом."
	}
	data := loginData(pageLanguage(r), message)
	data.CSRF = csrf
	w.Header().Set("Cache-Control", "no-store")
	h.render(r.Context(), w, "login.html", data)
}

func (h *Handler) setLanguage(w http.ResponseWriter, r *http.Request) {
	if err := r.ParseForm(); err != nil {
		writeFormError(w, formErrorMessage)
		return
	}
	selected, ok := requireFormEnum(w, r, "language", string(languageRussian), string(languageEnglish))
	if !ok {
		return
	}
	if cookie, err := r.Cookie(sessionCookieName); err == nil {
		if sess, verifyErr := h.verifySession(cookie.Value); verifyErr == nil && sess.AccountID != "" && (sess.Role == "participant" || sess.Role == "team-selection") {
			if !validFormCSRF(r, sess.CSRF) {
				http.Error(w, "Недостаточно прав для этого действия.", http.StatusForbidden)
				return
			}
			if err := h.passwordAuth.SetLanguage(r.Context(), sess.AccountID, selected); err != nil {
				internalError(w, r, "Failed to save account language", err)
				return
			}
			sess.Language = selected
			if err := h.setSessionCookie(w, r, &sess); err != nil {
				internalError(w, r, "Failed to update session language", err)
				return
			}
		}
	}
	secure := h.secureCookie || r.TLS != nil
	//nolint:gosec // Secure is enabled for HTTPS deployments; HTTP is supported for local development.
	http.SetCookie(w, &http.Cookie{Name: languageCookieName, Value: selected, Path: "/", HttpOnly: true, SameSite: http.SameSiteLaxMode, Secure: secure, MaxAge: 365 * 24 * 60 * 60})
	location := "/"
	if referrer, err := url.Parse(r.Header.Get("Referer")); err == nil && referrer.IsAbs() && referrer.Host == r.Host {
		location = referrer.RequestURI()
	}
	//nolint:gosec // The destination is accepted only from an absolute same-host referrer.
	http.Redirect(w, r, location, http.StatusSeeOther)
}

func (h *Handler) privacyPage(w http.ResponseWriter, r *http.Request) {
	backHref := "/login"
	cookie, err := r.Cookie(sessionCookieName)
	if err == nil {
		sess, verifyErr := h.verifySession(cookie.Value)
		if verifyErr == nil && sess.Expires > time.Now().Unix() && sess.AccountID != "" {
			if sess.Role == "team-selection" {
				http.Redirect(w, r, "/teams", http.StatusSeeOther)
				return
			}
			if h.validateAccountSession(r.Context(), &sess) == nil && sess.Role == "participant" {
				if _, languageErr := r.Cookie(languageCookieName); languageErr != nil && sess.Language != "" {
					*r = *r.WithContext(context.WithValue(r.Context(), requestLanguageContextKey{}, sess.Language))
				}
				data := privacyPageData{BackHref: "/retrospectives", TeamName: sess.TeamName, CSRF: sess.CSRF}
				if sess.MemberID != "" {
					member, memberErr := h.teams.ValidateMemberSession(r.Context(), sess.TeamID, sess.MemberID)
					if memberErr != nil {
						internalError(w, r, "Failed to load privacy page member", memberErr)
						return
					}
					data.UserName, data.UserAvatar = member.DisplayName, member
				}
				h.renderWithSession(r.Context(), w, "privacy.html", data, &sess)
				return
			}
		}
		h.clearSessionCookie(w)
	}
	h.render(r.Context(), w, "privacy.html", privacyPageData{BackHref: backHref})
}
func (h *Handler) requestEmailLogin(w http.ResponseWriter, r *http.Request) {
	if err := r.ParseForm(); err != nil {
		writeFormError(w, formErrorMessage)
		return
	}
	loginSession, ok := h.loginFormSession(w, r)
	if !ok {
		return
	}
	email, valid := requireFormText(w, r, "email", maxEmailRunes)
	if !valid {
		return
	}
	password, valid := requireFormValue(w, r, "password")
	if !valid {
		return
	}
	account, err := h.passwordAuth.Authenticate(r.Context(), email, password, clientIP(r))
	if err != nil {
		message, status := "Неверный email или пароль", http.StatusUnauthorized
		if errors.Is(err, app.ErrRateLimited) {
			message, status = "Слишком много попыток, попробуйте позже", http.StatusTooManyRequests
		} else if !errors.Is(err, app.ErrInvalidCredentials) {
			internalError(w, r, "Failed to authenticate account", err)
			return
		}
		h.renderLoginStatus(r.Context(), w, pageLanguage(r), message, status, email, loginSession.CSRF)
		return
	}
	if len(account.Memberships) == 1 {
		if err := h.setMemberSession(w, r, &account, &account.Memberships[0]); err != nil {
			internalError(w, r, "Failed to create session cookie", err)
			return
		}
		http.Redirect(w, r, "/team", http.StatusSeeOther)
		return
	}
	key := account.PersonalKey
	if err := h.setSessionCookie(w, r, &session{Role: "team-selection", AccountID: account.AccountID, AuthVersion: account.AuthVersion, PersonalKey: &key, CSRF: randomCSRF(), Expires: time.Now().Add(participantSessionLifetime).Unix()}); err != nil {
		internalError(w, r, "Failed to create session cookie", err)
		return
	}
	http.Redirect(w, r, "/teams", http.StatusSeeOther)
}
func (h *Handler) loginFormSession(w http.ResponseWriter, r *http.Request) (session, bool) {
	cookie, err := r.Cookie(sessionCookieName)
	if err != nil {
		http.Error(w, "Недостаточно прав для этого действия.", http.StatusForbidden)
		return session{}, false
	}
	sess, err := h.verifySession(cookie.Value)
	if err != nil || sess.Role != "login" || sess.Expires <= time.Now().Unix() || !validFormCSRF(r, sess.CSRF) {
		http.Error(w, "Недостаточно прав для этого действия.", http.StatusForbidden)
		return session{}, false
	}
	return sess, true
}
func (h *Handler) recoveryPage(w http.ResponseWriter, r *http.Request) {
	id := r.URL.Query().Get("request")
	h.renderCredentialPage(w, r, false, id, "", http.StatusOK, id != "", credentialErrorNone)
}
func (h *Handler) activatePage(w http.ResponseWriter, r *http.Request) {
	h.renderCredentialPage(w, r, true, r.URL.Query().Get("request"), "", http.StatusOK, false, credentialErrorNone)
}
func (h *Handler) passwordRecovery(w http.ResponseWriter, r *http.Request) {
	if err := r.ParseForm(); err != nil {
		writeFormError(w, formErrorMessage)
		return
	}
	if !h.validCredentialForm(w, r) {
		return
	}
	rawID, valid := optionalFormValue(w, r, "request")
	if !valid {
		return
	}
	id := strings.TrimSpace(rawID)
	email, valid := optionalFormText(w, r, "email", maxEmailRunes)
	if !valid {
		return
	}
	codeStep, valid := optionalFormBool(w, r, "code_step")
	if !valid {
		return
	}
	if id == "" && !codeStep {
		if email == "" {
			writeFormError(w, formErrorMessage)
			return
		}
		if err := h.passwordAuth.RequestRecovery(r.Context(), email, clientIP(r), h.baseURL); err != nil {
			slog.ErrorContext(r.Context(), "Failed to request password recovery", "reason", err)
		}
		h.renderCredentialPage(w, r, false, "", "Если аккаунт существует и активирован, код отправлен на его подтверждённый email.", http.StatusOK, true, credentialErrorNone)
		return
	}
	if id == "" && email == "" {
		writeFormError(w, formErrorMessage)
		return
	}
	h.redeemCredentialCode(w, r, app.CredentialRecovery, id, email)
}
func (h *Handler) activateAccount(w http.ResponseWriter, r *http.Request) {
	if err := r.ParseForm(); err != nil {
		writeFormError(w, formErrorMessage)
		return
	}
	if !h.validCredentialForm(w, r) {
		return
	}
	rawID, valid := optionalFormValue(w, r, "request")
	if !valid {
		return
	}
	id := strings.TrimSpace(rawID)
	email, valid := optionalFormText(w, r, "email", maxEmailRunes)
	if !valid {
		return
	}
	if id == "" && email == "" {
		writeFormError(w, formErrorMessage)
		return
	}
	h.redeemCredentialCode(w, r, app.CredentialActivation, id, email)
}
func (h *Handler) validCredentialForm(w http.ResponseWriter, r *http.Request) bool {
	cookie, err := r.Cookie(sessionCookieName)
	if err != nil {
		http.Error(w, "Недостаточно прав для этого действия.", http.StatusForbidden)
		return false
	}
	sess, err := h.verifySession(cookie.Value)
	if err != nil || sess.Role != "credential" || sess.Expires <= time.Now().Unix() || !validFormCSRF(r, sess.CSRF) {
		http.Error(w, "Недостаточно прав для этого действия.", http.StatusForbidden)
		return false
	}
	return true
}
func (h *Handler) renderCredentialPage(w http.ResponseWriter, r *http.Request, activation bool, id, message string, status int, codeStep bool, errorField credentialErrorField) {
	csrf := randomCSRF()
	if err := h.setSessionCookie(w, r, &session{Role: "credential", CSRF: csrf, Expires: time.Now().Add(loginFormLifetime).Unix()}); err != nil {
		internalError(w, r, "Failed to create session cookie", err)
		return
	}
	data := credentialPageData{ID: id, CodeStep: codeStep, Message: message, Email: formValue(r, "email"), CSRF: csrf}
	switch errorField {
	case credentialErrorNone:
	case credentialErrorCode:
		data.CodeError = message
	case credentialErrorPassword:
		data.PasswordError = message
	case credentialErrorConfirmation:
		data.ConfirmError = message
	}
	if errorField != credentialErrorNone {
		data.Message = ""
	}
	data.Activation = activation
	name := "password_recovery.html"
	if activation {
		name = "activate.html"
	}
	w.Header().Set("Cache-Control", "no-store")
	h.renderStatus(r.Context(), w, name, data, status)
}
func (h *Handler) redeemCredentialCode(w http.ResponseWriter, r *http.Request, purpose app.CredentialPurpose, id, email string) {
	code, valid := requireFormText(w, r, "code", maxCredentialCodeRunes)
	if !valid {
		return
	}
	password, valid := requireFormValue(w, r, "password")
	if !valid {
		return
	}
	passwordConfirm, valid := requireFormValue(w, r, "password_confirm")
	if !valid {
		return
	}
	if password != passwordConfirm {
		h.renderCredentialPage(w, r, purpose == app.CredentialActivation, id, "Пароли не совпадают.", http.StatusBadRequest, purpose == app.CredentialRecovery, credentialErrorConfirmation)
		return
	}
	var account app.PasswordAccount
	var err error
	switch {
	case id == "":
		account, err = h.passwordAuth.RedeemByIdentity(r.Context(), email, clientIP(r), purpose, code, password)
	case purpose == app.CredentialActivation:
		account, err = h.passwordAuth.Activate(r.Context(), id, code, password)
	default:
		account, err = h.passwordAuth.Recover(r.Context(), id, code, password)
	}
	if err != nil {
		message := "Код неверный, просрочен или уже использован."
		status := http.StatusBadRequest
		errorField := credentialErrorCode
		switch {
		case errors.Is(err, app.ErrPasswordTooShort):
			message = "Пароль должен содержать не менее 12 символов."
			errorField = credentialErrorPassword
		case errors.Is(err, app.ErrCommonPassword):
			message = "Выберите пароль, которого нет в списке распространённых паролей."
			errorField = credentialErrorPassword
		case errors.Is(err, app.ErrRateLimited):
			message = "Слишком много попыток, попробуйте позже"
			status = http.StatusTooManyRequests
		case !errors.Is(err, app.ErrCredentialCodeInvalid) && !errors.Is(err, app.ErrCredentialCodeExhausted):
			internalError(w, r, "Failed to redeem account credential code", err)
			return
		}
		h.renderCredentialPage(w, r, purpose == app.CredentialActivation, id, message, status, purpose == app.CredentialRecovery, errorField)
		return
	}
	if len(account.Memberships) == 1 {
		if err := h.setMemberSession(w, r, &account, &account.Memberships[0]); err != nil {
			internalError(w, r, "Failed to create session cookie", err)
			return
		}
		http.Redirect(w, r, "/team", http.StatusSeeOther)
		return
	}
	key := account.PersonalKey
	if err := h.setSessionCookie(w, r, &session{Role: "team-selection", AccountID: account.AccountID, AuthVersion: account.AuthVersion, PersonalKey: &key, CSRF: randomCSRF(), Expires: time.Now().Add(participantSessionLifetime).Unix()}); err != nil {
		internalError(w, r, "Failed to create session cookie", err)
		return
	}
	http.Redirect(w, r, "/teams", http.StatusSeeOther)
}

func (h *Handler) participantHome(w http.ResponseWriter, r *http.Request) {
	h.retrospectivesPage(w, r)
}

func (h *Handler) authorizeTeamManagerPost(w http.ResponseWriter, r *http.Request) (session, bool) {
	sess, ok := h.authorizeTeamManager(w, r)
	if !ok {
		return session{}, false
	}
	if err := r.ParseForm(); err != nil {
		writeFormError(w, formErrorMessage)
		return session{}, false
	}
	if !validFormCSRF(r, sess.CSRF) {
		http.Error(w, "Недостаточно прав для этого действия.", http.StatusForbidden)
		return session{}, false
	}
	return sess, true
}

func (h *Handler) authorizeMember(w http.ResponseWriter, r *http.Request) (session, bool) {
	cookie, err := r.Cookie(sessionCookieName)
	if err != nil {
		http.Redirect(w, r, "/login", http.StatusSeeOther)
		return session{}, false
	}
	sess, err := h.verifySession(cookie.Value)
	if err != nil || sess.Expires <= time.Now().Unix() {
		h.clearSessionCookie(w)
		http.Redirect(w, r, "/login", http.StatusSeeOther)
		return session{}, false
	}
	if sess.Role == "team-selection" {
		http.Redirect(w, r, "/teams", http.StatusSeeOther)
		return session{}, false
	}
	if err := h.validateAccountSession(r.Context(), &sess); err != nil {
		h.clearSessionCookie(w)
		http.Redirect(w, r, "/login", http.StatusSeeOther)
		return session{}, false
	}
	if _, err := r.Cookie(languageCookieName); err != nil && sess.Language != "" {
		*r = *r.WithContext(context.WithValue(r.Context(), requestLanguageContextKey{}, sess.Language))
	}
	return sess, true
}

func (h *Handler) authorizeTeamManager(w http.ResponseWriter, r *http.Request) (session, bool) {
	sess, ok := h.authorizeMember(w, r)
	if !ok {
		return session{}, false
	}
	if !canManageTeam(&sess.Member) {
		http.Error(w, "Недостаточно прав для этого действия.", http.StatusForbidden)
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
	pageData.TeamName, pageData.Members, pageData.CSRF, pageData.CurrentMemberID = sess.TeamName, members, sess.CSRF, sess.MemberID
	pageData.ActiveMembers, pageData.ArchivedMembers = make([]app.Member, 0, len(members)), make([]app.Member, 0, len(members))
	for i := range members {
		m := &members[i]
		if m.ArchivedAt == nil {
			pageData.ActiveMembers = append(pageData.ActiveMembers, *m)
			if m.IsAdmin {
				pageData.ActiveAdminCount++
			}
		} else {
			pageData.ArchivedMembers = append(pageData.ArchivedMembers, *m)
		}
	}
	h.renderWithSession(r.Context(), w, "admin.html", pageData, sess)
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
	data := adminPageData{TeamName: sess.TeamName, Members: members, CSRF: sess.CSRF, Messages: messages, CurrentMemberID: sess.MemberID, ActiveMembers: make([]app.Member, 0, len(members)), ArchivedMembers: make([]app.Member, 0, len(members))}
	for i := range members {
		m := &members[i]
		if m.ArchivedAt == nil {
			data.ActiveMembers = append(data.ActiveMembers, *m)
			if m.IsAdmin {
				data.ActiveAdminCount++
			}
		} else {
			data.ArchivedMembers = append(data.ArchivedMembers, *m)
		}
	}
	h.renderStatusWithSession(r.Context(), w, "admin.html", data, status, sess)
}
func (h *Handler) renderLoginStatus(ctx context.Context, w http.ResponseWriter, language, message string, status int, email, csrf string) {
	data := loginData(language, "")
	data.Error, data.EmailValue, data.CSRF = message, email, csrf
	w.Header().Set("Cache-Control", "no-store")
	h.renderStatus(ctx, w, "login.html", data, status)
}
func loginData(language, message string) loginPageData {
	d := loginPageData{Language: language, Message: message, Title: "Вход"}
	if language == "en" {
		d.Title = "Sign in"
	}
	return d
}

func emailChangeMessage(err error) string {
	switch {
	case errors.Is(err, app.ErrInvalidCredentials):
		return "Текущий пароль неверен"
	case errors.Is(err, app.ErrEmailAlreadyInUse):
		return "Этот адрес уже используется"
	case errors.Is(err, app.ErrInvalidEmail):
		return "Введите корректный email"
	case errors.Is(err, app.ErrRateLimited):
		return "Слишком много попыток. Попробуйте позже."
	default:
		return "Не удалось отправить письмо. Попробуйте позже."
	}
}

func (h *Handler) render(ctx context.Context, w http.ResponseWriter, name string, data any) {
	h.renderStatus(ctx, w, name, data, http.StatusOK)
}

func (h *Handler) renderWithSession(ctx context.Context, w http.ResponseWriter, name string, data any, sess *session) {
	h.renderStatusWithSession(ctx, w, name, data, http.StatusOK, sess)
}

func internalError(w http.ResponseWriter, r *http.Request, message string, err error) {
	slog.ErrorContext(r.Context(), message, "path", r.URL.Path, "reason", err)
	http.Error(w, text(pageLanguage(r), "error.internal"), http.StatusInternalServerError)
}

func (h *Handler) renderStatus(ctx context.Context, w http.ResponseWriter, name string, data any, status int) {
	h.renderStatusWithSession(ctx, w, name, data, status, nil)
}

func (h *Handler) renderStatusWithSession(ctx context.Context, w http.ResponseWriter, name string, data any, status int, sess *session) {
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	if name == "retro_board_fragment.html" {
		locale := requestLanguageFromContext(ctx)
		if board, ok := data.(*boardPageData); ok && board.Language != "" {
			locale = board.Language
		}
		data = localizedPageData(locale, data)
		w.WriteHeader(status)
		if err := h.page[locale].ExecuteTemplate(w, name, data); err != nil {
			slog.ErrorContext(ctx, "Failed to render HTML template", "template", name, "reason", err)
		}
		return
	}
	view := makePageView(name, data, status)
	view.Language = requestLanguageFromContext(ctx)
	view.Title = translatePhrase(view.Language, view.Title)
	view.Data = localizedPageData(view.Language, view.Data)
	for index := range view.Messages {
		view.Messages[index].Text = translatePhrase(view.Language, view.Messages[index].Text)
	}
	if sess != nil && sess.AccountID != "" {
		memberships, err := h.passwordAuth.ActiveMemberships(ctx, sess.AccountID)
		if err != nil {
			slog.ErrorContext(ctx, "Failed to load account memberships for page header", "reason", err)
			http.Error(w, text(requestLanguageFromContext(ctx), "error.internal"), http.StatusInternalServerError)
			return
		}
		view.Memberships = memberships
		view.CurrentMemberID = sess.MemberID
		view.HasSession = sess.MemberID != ""
		view.CanManageTeam = canManageTeam(&sess.Member)
		if sess.MemberID != "" {
			view.UserName, view.UserAvatar = sess.Member.DisplayName, sess.Member
		}
	}
	w.WriteHeader(status)
	if err := h.page[view.Language].ExecuteTemplate(w, name, view); err != nil {
		slog.ErrorContext(ctx, "Failed to render HTML template", "template", name, "reason", err)
		return
	}
}

func localizedPageData(language string, value any) any {
	localize := func(text string) string { return translatePhrase(language, text) }
	switch page := value.(type) {
	case *boardPageData:
		localized := *page
		localized.Language = language
		for index := range localized.Messages {
			localized.Messages[index] = localize(localized.Messages[index])
		}
		localized.ActionItemError, localized.KudosRecipientError, localized.FacilitatorError, localized.ModerationMessage = localize(localized.ActionItemError), localize(localized.KudosRecipientError), localize(localized.FacilitatorError), localize(localized.ModerationMessage)
		return &localized
	case boardPageData:
		localized := page
		localized.Language = language
		for index := range localized.Messages {
			localized.Messages[index] = localize(localized.Messages[index])
		}
		localized.ActionItemError, localized.KudosRecipientError, localized.FacilitatorError, localized.ModerationMessage = localize(localized.ActionItemError), localize(localized.KudosRecipientError), localize(localized.FacilitatorError), localize(localized.ModerationMessage)
		return localized
	case adminPageData:
		for index := range page.Messages {
			page.Messages[index] = localize(page.Messages[index])
		}
		return page
	case retrospectivesPageData:
		for index := range page.Messages {
			page.Messages[index] = localize(page.Messages[index])
		}
		page.TitleError, page.FacilitatorError = localize(page.TitleError), localize(page.FacilitatorError)
		return page
	case profilePageData:
		for index := range page.Messages {
			page.Messages[index].Text = localize(page.Messages[index].Text)
		}
		page.NameError, page.AvatarError, page.EmailError = localize(page.NameError), localize(page.AvatarError), localize(page.EmailError)
		return page
	case loginPageData:
		page.Message, page.Error = localize(page.Message), localize(page.Error)
		return page
	case credentialPageData:
		page.Message, page.CodeError, page.PasswordError, page.ConfirmError = localize(page.Message), localize(page.CodeError), localize(page.PasswordError), localize(page.ConfirmError)
		return page
	case emailChangeConfirmPageData:
		page.Message = localize(page.Message)
		return page
	case teamActionItemsPageData:
		page.FilterTabs.Label = localize(page.FilterTabs.Label)
		for index := range page.FilterTabs.Tabs {
			page.FilterTabs.Tabs[index].Label = localize(page.FilterTabs.Tabs[index].Label)
		}
		return page
	case pageView:
		for index := range page.Messages {
			page.Messages[index].Text = localize(page.Messages[index].Text)
		}
		return page
	default:
		return value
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
	case *profilePageData:
		data = *page
	case *teamSelectionPageData:
		data = *page
	case *privacyPageData:
		data = *page
	case *teamActionItemsPageData:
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
		view.Title, view.TeamName = "Участники · KudoRetro", page.TeamName
		view.CSRF = page.CSRF
		view.WithHTMX = true
		view.ActiveNav, view.HasSession, view.CanManageTeam = "members", true, true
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
		view.Title, view.TeamName, view.Language = "Ретроспективы · KudoRetro", page.TeamName, page.Language
		view.CSRF = page.CSRF
		view.CSRFMeta = page.CSRF
		view.UserAvatar = page.UserAvatar
		if !page.New {
			view.ActiveNav = "retrospectives"
		} else {
			view.Title = "Новое ретро · KudoRetro"
		}
		view.UserName = page.UserName
		for _, message := range page.Messages {
			addMessage(message, true)
		}
	case teamActionItemsPageData:
		view.Title, view.TeamName, view.ActiveNav = "Договорённости · KudoRetro", page.TeamName, "action-items"
		view.CSRF = page.CSRF
		view.WithHTMX = true
	case boardPageData:
		view.Title, view.CSRFMeta, view.WithHTMX, view.WithSSE, view.Language = page.Board.Retro.Title+" · KudoRetro", page.CSRF, true, true, page.Language
		view.CSRF, view.TeamName = page.CSRF, page.TeamName
		view.RetroTitle = page.Board.Retro.Title
		view.UserAvatar = page.UserAvatar
		view.UserName = page.UserName
		for _, message := range page.Messages {
			addMessage(message, true)
		}
	case archiveConfirmPageData:
		view.Title, view.TeamName, view.CSRF = "Архивировать участника · KudoRetro", page.TeamName, page.CSRF
		view.ActiveNav, view.HasSession, view.CanManageTeam = "members", true, true
	case profilePageData:
		view.Title, view.TeamName, view.CSRF = "Профиль · KudoRetro", page.TeamName, page.CSRF
		view.CSRFMeta, view.WithHTMX = page.CSRF, true
		view.UserName = page.Member.DisplayName
		view.UserAvatar = page.Member
		for _, message := range page.Messages {
			addMessage(message.Text, message.IsError)
		}
	case emailChangeConfirmPageData:
		view.Title = "Подтверждение email · KudoRetro"
	case teamSelectionPageData:
		view.Title, view.Auth, view.CSRF = "Выберите команду · KudoRetro", true, page.CSRF
		view.Memberships, view.CurrentMemberID = page.Memberships, page.CurrentMemberID
		view.HasSession = true
	case privacyPageData:
		view.Title, view.PrivacyPage = "О приватности · KudoRetro", true
		view.Document = true
		view.PrivacyGuest = page.BackHref == "/login"
		view.TeamName, view.CSRF = page.TeamName, page.CSRF
		view.UserName, view.UserAvatar = page.UserName, page.UserAvatar
	}
	if name == "archive_confirm.html" {
		view.Language = "ru"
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
		case domain.PhaseResults:
			return phasePresentation{Label: "Results", Class: "phase-badge--results"}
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
	case domain.PhaseResults:
		return phasePresentation{Label: "Итоги", Class: "phase-badge--results"}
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
	return strconv.Itoa(count) + " " + languagePlural(language, "count.card", count)
}

func voteCountLabel(count int, language string) string {
	return strconv.Itoa(count) + " " + languagePlural(language, "count.vote", count)
}

func formatDate(date time.Time, language string) string {
	date = date.In(displayLocation())
	if language == "en" {
		return date.Format("Jan 2, 2006 15:04")
	}
	return date.Format("02.01.2006 15:04")
}

func formatDateOnly(date time.Time, language string) string {
	date = date.In(displayLocation())
	if language == "en" {
		return date.Format("Jan 2, 2006")
	}
	return date.Format("02.01.2006")
}

func kudosCountLabel(count int, language string) string {
	return strconv.Itoa(count) + " " + languagePlural(language, "count.kudos", count)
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

func (h *Handler) setSessionCookie(w http.ResponseWriter, r *http.Request, sess *session) error {
	data, err := json.Marshal(sess)
	if err != nil {
		return fmt.Errorf("marshal session cookie: %w", err)
	}
	aead := h.sessionCipher
	nonce := make([]byte, aead.NonceSize())
	if _, err := rand.Read(nonce); err != nil {
		return fmt.Errorf("generate session cookie nonce: %w", err)
	}
	sealed := aead.Seal(nonce, nonce, data, []byte(sessionCookieName))
	value := base64.RawURLEncoding.EncodeToString(sealed)
	expires := time.Unix(sess.Expires, 0)
	maxAge := int(time.Until(expires).Seconds())
	//nolint:gosec // Secure включается для HTTPS или при явной конфигурации прокси.
	http.SetCookie(w, &http.Cookie{Name: sessionCookieName, Value: value, Path: "/", HttpOnly: true, Secure: h.secureCookie || r.TLS != nil, SameSite: http.SameSiteLaxMode, Expires: expires, MaxAge: maxAge})
	return nil
}

func (h *Handler) verifySession(value string) (session, error) {
	sealed, err := base64.RawURLEncoding.DecodeString(value)
	if err != nil {
		return session{}, errInvalidSessionPayload
	}
	aead := h.sessionCipher
	if len(sealed) < aead.NonceSize()+aead.Overhead() {
		return session{}, errInvalidSession
	}
	nonce, ciphertext := sealed[:aead.NonceSize()], sealed[aead.NonceSize():]
	payload, err := aead.Open(nil, nonce, ciphertext, []byte(sessionCookieName))
	if err != nil {
		return session{}, errInvalidSession
	}
	var sess session
	if err := json.Unmarshal(payload, &sess); err != nil {
		return session{}, errInvalidSessionPayload
	}
	return sess, nil
}

func newSessionAEAD(cookieKey []byte) (cipher.AEAD, error) {
	mac := hmac.New(sha256.New, cookieKey)
	_, _ = mac.Write([]byte("kudoretro/session-cookie/aes-256-gcm/v1"))
	block, err := aes.NewCipher(mac.Sum(nil))
	if err != nil {
		return nil, fmt.Errorf("create session cookie cipher: %w", err)
	}
	aead, err := cipher.NewGCM(block)
	if err != nil {
		return nil, fmt.Errorf("create session cookie AEAD: %w", err)
	}
	return aead, nil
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

func formatAddedMessage(count int, language string) string {
	return fmt.Sprintf(text(language, "common.roster_added"), count)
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

func clientIP(r *http.Request) string {
	address, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		return r.RemoteAddr
	}
	return address
}
