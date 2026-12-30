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
	page          *template.Template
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
	Language         string
	TeamName         string
	Members          []app.Member
	ActiveMembers    []app.Member
	ArchivedMembers  []app.Member
	CurrentMemberID  domain.ID
	ActiveAdminCount int
	CSRF             string
	Messages         []adminNotice
	NewMember        bool
	RosterDraft      string
	ConfluenceMode   string
}

type adminMemberPageData struct {
	Language         string
	TeamName         string
	Member           app.Member
	CurrentMemberID  domain.ID
	ActiveAdminCount int
	CSRF             string
	Message          string
	MessageIsError   bool
}

type rosterMemberRowData struct {
	Language string
	Member   app.Member
}

type adminNotice struct {
	Text    string
	IsError bool
}

type archiveConfirmPageData struct {
	Language          string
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
	Language         string
	TeamName         string
	Member           app.Member
	NameDraft        string
	HasNameDraft     bool
	CSRF             string
	Messages         []profileNotice
	NameError        string
	AvatarError      string
	NewEmail         string
	EmailError       string
	HasMultipleTeams bool
	AboutError       string
	AboutDraft       string
	HasAboutDraft    bool
}

type memberSummaryPageData struct {
	Language string
	TeamName string
	Member   app.Member
	Summary  app.MemberSummary
	CSRF     string
}

type emailChangeConfirmPageData struct {
	Language    string
	Token       string
	MaskedEmail string
	Message     string
}

type errorPageData struct {
	Language string
	Message  string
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
	Language        string
	Email           string
	Memberships     []app.Member
	CurrentMemberID domain.ID
	CSRF            string
}

type privacyPageData struct {
	Language   string
	BackHref   string
	TeamName   string
	CSRF       string
	UserName   string
	UserAvatar app.Member
}

type credentialPageData struct {
	Language      string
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
	Language string
	Data     boardPageData
	Card     domain.Card
}

type ownedKudosTemplateData struct {
	Language string
	Data     boardPageData
	Kudos    domain.Kudos
}

type ownedEntryEditActionsData struct {
	Language string
	Href     string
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
		"columnTitle": columnTitle,
		"tabKey":      boardTabKey,
		"isSelectedBoardColumn": func(data boardPageData, column domain.RetroColumn) bool {
			return data.SelectedTab == boardTabKey(column)
		},
		"boardCount": boardColumnCount,
		"add1":       func(value int) int { return value + 1 },
		"actionItemToggle": func(locale string, item domain.ActionItem, canToggle bool, csrf, source string, retroID domain.ID, status string) actionItemToggleData {
			return actionItemToggleData{Language: locale, Item: item, CanToggle: canToggle, CSRF: csrf, Source: source, RetroID: retroID, Status: status}
		},
		"entryDeleteConfirmation": func(entryText, locale string) string {
			runes := []rune(entryText)
			if len(runes) > 60 {
				entryText = string(runes[:60]) + "…"
			}
			return fmt.Sprintf(text(locale, "entry.delete_confirm"), entryText)
		},
		"ownedCard": func(data boardPageData, card domain.Card) ownedCardTemplateData {
			return ownedCardTemplateData{Language: data.Language, Data: data, Card: card}
		},
		"ownedKudos": func(data boardPageData, kudos domain.Kudos) ownedKudosTemplateData {
			return ownedKudosTemplateData{Language: data.Language, Data: data, Kudos: kudos}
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
		"ownedEntryEditActions": func(locale, href string) ownedEntryEditActionsData {
			return ownedEntryEditActionsData{Language: locale, Href: href}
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
		"rosterMemberRow": func(locale string, member app.Member) rosterMemberRowData {
			return rosterMemberRowData{Language: locale, Member: member}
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
	page, err := parsePageTemplate(functions)
	if err != nil {
		return nil, fmt.Errorf("parse web templates: %w", err)
	}
	handler := &Handler{
		teams: teams, mailer: mailer, passwordAuth: passwordAuth, avatars: avatars, retros: retros, events: events, page: page, sessionCipher: sessionCipher, baseURL: strings.TrimRight(baseURL, "/"),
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
	mux.HandleFunc("GET /profile/summary", handler.memberSummaryPage)
	mux.HandleFunc("POST /profile/email", handler.requestProfileEmailChange)
	mux.HandleFunc("POST /profile/about", handler.updateProfileAbout)
	mux.HandleFunc("GET /profile/email/confirm", handler.confirmProfileEmailChange)
	mux.HandleFunc("POST /profile/email/confirm", handler.postConfirmProfileEmailChange)
	mux.HandleFunc("POST /profile/avatar", handler.uploadAvatar)
	mux.HandleFunc("POST /profile/avatar/delete", handler.deleteOwnAvatar)
	mux.HandleFunc("GET /avatars/{file}", handler.avatarImage)
	mux.HandleFunc("GET /admin", handler.adminRoster)
	mux.HandleFunc("GET /admin/members", handler.adminRoster)
	mux.HandleFunc("GET /admin/members/{id}", handler.adminMemberPage)
	mux.HandleFunc("GET /admin/members/new", handler.newMemberPage)
	mux.HandleFunc("POST /admin/members", handler.addMembers)
	mux.HandleFunc("POST /admin/members/{id}/name", handler.updateMemberName)
	mux.HandleFunc("POST /admin/members/{id}/job-title", handler.updateMemberJobTitle)
	mux.HandleFunc("POST /admin/members/{id}/confluence-user", handler.updateMemberConfluenceUser)
	mux.HandleFunc("POST /admin/members/{id}/about/clear", handler.clearMemberAbout)
	mux.HandleFunc("POST /admin/settings/confluence", handler.updateTeamConfluenceMode)
	mux.HandleFunc("POST /admin/members/{id}/activation", handler.resendActivation)
	mux.HandleFunc("POST /admin/members/{id}/admin", handler.setMemberAdmin)
	mux.HandleFunc("POST /admin/members/{id}/archive", handler.archiveMember)
	mux.HandleFunc("GET /admin/members/{id}/archive/confirm", handler.confirmArchiveMemberPage)
	mux.HandleFunc("GET /retrospectives/new", handler.newRetrospectivePage)
	mux.HandleFunc("POST /retrospectives", handler.createRetrospective)
	mux.HandleFunc("POST /retrospectives/{id}/delete", handler.deleteRetrospective)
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
	mux.HandleFunc("GET /retrospectives/{id}/export.confluence", handler.exportRetroResultsConfluence)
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
	mux.HandleFunc("POST /retrospectives/{id}/groups/title", handler.updateGroupTitle)
	mux.HandleFunc("POST /retrospectives/{id}/groups/remove-card", handler.removeCardFromGroup)
	mux.HandleFunc("GET /retrospectives/{id}/events", handler.retroEvents)
	return handler.withRequestLanguage(handler.errorPages(validateFormSubmissions(mux))), nil
}

func (h *Handler) errorPages(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("HX-Request") == "true" {
			next.ServeHTTP(w, r)
			return
		}
		pageWriter := &errorPageWriter{ResponseWriter: w}
		next.ServeHTTP(pageWriter, r)
		if !pageWriter.suppressed {
			return
		}
		status := pageWriter.status
		messageKey := "error.not_found"
		switch status {
		case http.StatusForbidden:
			messageKey = "error.forbidden"
		case http.StatusMethodNotAllowed:
			messageKey = "error.method_not_allowed"
		}
		message := strings.TrimSpace(pageWriter.body.String())
		if message == "" || message == http.StatusText(status) || message == fmt.Sprintf("%d page not found", status) || message == fmt.Sprintf("%d method not allowed", status) {
			message = text(pageLanguage(r), messageKey)
		}
		data := errorPageData{Language: pageLanguage(r), Message: message}
		var sess *session
		if candidate, ok := h.optionalSession(r); ok && candidate.Role == "participant" {
			sess = &candidate
		}
		w.Header().Del("Content-Length")
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		h.renderStatusWithSession(r.Context(), w, "error.html", data, status, sess)
	})
}

type errorPageWriter struct {
	http.ResponseWriter
	status     int
	suppressed bool
	body       strings.Builder
}

func (w *errorPageWriter) Unwrap() http.ResponseWriter { return w.ResponseWriter }

func (w *errorPageWriter) WriteHeader(status int) {
	if w.status != 0 {
		return
	}
	w.status = status
	if isPageErrorStatus(status) && !strings.HasPrefix(strings.ToLower(w.Header().Get("Content-Type")), "text/html") {
		w.suppressed = true
		return
	}
	w.ResponseWriter.WriteHeader(status)
}

func (w *errorPageWriter) Write(body []byte) (int, error) {
	if w.status == 0 {
		w.WriteHeader(http.StatusOK)
	}
	if w.suppressed {
		const maxErrorBodySize = 4096
		remaining := maxErrorBodySize - w.body.Len()
		written := len(body)
		if remaining > 0 {
			if written > remaining {
				body = body[:remaining]
			}
			_, _ = w.body.Write(body)
		}
		return written, nil
	}
	//nolint:wrapcheck // The wrapper must preserve the underlying writer error.
	return w.ResponseWriter.Write(body)
}

func isPageErrorStatus(status int) bool {
	return status == http.StatusForbidden || status == http.StatusNotFound || status == http.StatusMethodNotAllowed
}

func parsePageTemplate(functions template.FuncMap) (*template.Template, error) {
	functions["hintAttrs"] = hintAttrsLanguage
	page := template.New("pages").Funcs(functions)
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
		_, parseErr := page.New(base).Parse(string(source))
		if parseErr != nil {
			return nil, fmt.Errorf("parse template %s: %w", name, parseErr)
		}
	}
	return page, nil
}

func (h *Handler) landing(w http.ResponseWriter, r *http.Request) { h.participantLoginPage(w, r) }

func (h *Handler) logout(w http.ResponseWriter, r *http.Request) {
	if err := r.ParseForm(); err != nil {
		writeFormError(w, r)
		return
	}
	cookie, err := r.Cookie(sessionCookieName)
	if err != nil {
		http.Error(w, text(pageLanguage(r), "error.forbidden"), http.StatusForbidden)
		return
	}
	sess, err := h.verifySession(cookie.Value)
	if err != nil || sess.Expires <= time.Now().Unix() || !validFormCSRF(r, sess.CSRF) {
		http.Error(w, text(pageLanguage(r), "error.forbidden"), http.StatusForbidden)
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
		writeFormError(w, r)
		return
	}
	sess, ok := h.accountSession(w, r)
	if !ok {
		return
	}
	if !validFormCSRF(r, sess.CSRF) {
		http.Error(w, text(pageLanguage(r), "error.forbidden"), http.StatusForbidden)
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
	writeNotFound(w, r)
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
	memberships, err := h.passwordAuth.ActiveMemberships(r.Context(), sess.AccountID)
	if err != nil {
		internalError(w, r, "Failed to load profile memberships", err)
		return
	}
	data := profilePageData{TeamName: sess.TeamName, Member: member, CSRF: sess.CSRF, HasMultipleTeams: len(memberships) > 1}
	switch r.URL.Query().Get("message") {
	case "email-change-requested":
		data.Messages = append(data.Messages, profileNotice{Text: text(pageLanguage(r), "status.email_change_sent")})
	case "email-updated":
		data.Messages = append(data.Messages, profileNotice{Text: text(pageLanguage(r), "common.email_changed")})
	case "about-updated":
		data.Messages = append(data.Messages, profileNotice{Text: text(pageLanguage(r), "status.about_updated")})
	}
	if message := avatarMessage(r); message != "" {
		data.Messages = append(data.Messages, profileNotice{Text: message})
	}
	h.renderWithSession(r.Context(), w, "profile.html", data, &sess)
}

func (h *Handler) memberSummaryPage(w http.ResponseWriter, r *http.Request) {
	sess, ok := h.authorizeMember(w, r)
	if !ok {
		return
	}
	summary, err := h.retros.MemberSummary(r.Context(), sess.TeamID, sess.MemberID)
	if errors.Is(err, app.ErrNotFound) {
		writeNotFound(w, r)
		return
	}
	if err != nil {
		internalError(w, r, "Failed to load personal summary", err)
		return
	}
	h.renderWithSession(r.Context(), w, "member_summary.html", memberSummaryPageData{
		TeamName: sess.TeamName, Member: sess.Member, Summary: summary, CSRF: sess.CSRF,
	}, &sess)
}

func (h *Handler) updateProfileAbout(w http.ResponseWriter, r *http.Request) {
	sess, member, ok := h.authorizeProfilePost(w, r)
	if !ok {
		return
	}
	about, valid := requireFormValue(w, r, "about")
	if !valid {
		return
	}
	about = strings.TrimSpace(about)
	if !utf8.ValidString(about) || utf8.RuneCountInString(about) > app.MaxMemberAboutRunes {
		memberships, err := h.passwordAuth.ActiveMemberships(r.Context(), sess.AccountID)
		if err != nil {
			internalError(w, r, "Failed to load profile memberships", err)
			return
		}
		data := profilePageData{TeamName: sess.TeamName, Member: member, CSRF: sess.CSRF, HasMultipleTeams: len(memberships) > 1, AboutError: text(pageLanguage(r), "error.about_length"), AboutDraft: about, HasAboutDraft: true}
		h.renderStatusWithSession(r.Context(), w, "profile.html", data, http.StatusBadRequest, &sess)
		return
	}
	if err := h.teams.UpdateMemberAbout(r.Context(), sess.TeamID, member.ID, member.ID, about); err != nil {
		if errors.Is(err, app.ErrInvalidMemberAbout) {
			data := profilePageData{TeamName: sess.TeamName, Member: member, CSRF: sess.CSRF, AboutError: text(pageLanguage(r), "error.about_length"), AboutDraft: about, HasAboutDraft: true}
			h.renderStatusWithSession(r.Context(), w, "profile.html", data, http.StatusBadRequest, &sess)
			return
		}
		if errors.Is(err, app.ErrNotFound) {
			writeNotFound(w, r)
			return
		}
		internalError(w, r, "Failed to update member about text", err)
		return
	}
	http.Redirect(w, r, "/profile?message=about-updated", http.StatusSeeOther)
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
		data := profilePageData{TeamName: sess.TeamName, Member: member, CSRF: sess.CSRF, NewEmail: newEmail, EmailError: emailChangeMessage(err, pageLanguage(r))}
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
		data.Message = text(pageLanguage(r), "error.email_change_in_use")
		status = http.StatusConflict
	case errors.Is(err, app.ErrEmailChangeLinkInvalid):
		data.Message = text(pageLanguage(r), "error.email_change_expired")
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
			data.Message = text(pageLanguage(r), "error.email_change_in_use")
			preview, previewErr := h.passwordAuth.PreviewEmailChange(r.Context(), token)
			if errors.Is(previewErr, app.ErrEmailAlreadyInUse) {
				data.MaskedEmail = preview.MaskedEmail
			}
		} else {
			data.Message = text(pageLanguage(r), "error.email_change_expired")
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
		writeFormError(w, r)
		return session{}, app.Member{}, false
	}
	if !validFormCSRF(r, sess.CSRF) {
		http.Error(w, text(pageLanguage(r), "error.forbidden"), http.StatusForbidden)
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
		writeFormError(w, r)
		return session{}, false
	}
	if !validFormCSRF(r, sess.CSRF) {
		http.Error(w, text(pageLanguage(r), "error.forbidden"), http.StatusForbidden)
		return session{}, false
	}
	return sess, true
}

func (h *Handler) adminRoster(w http.ResponseWriter, r *http.Request) {
	sess, ok := h.authorizeTeamManager(w, r)
	if !ok {
		return
	}
	data := &adminPageData{}
	if r.URL.Query().Get("notice") == "member-archived" {
		data.Messages = []adminNotice{{Text: text(pageLanguage(r), "status.member_archived")}}
	}
	h.renderAdmin(w, r, &sess, data)
}

func (h *Handler) updateTeamConfluenceMode(w http.ResponseWriter, r *http.Request) {
	sess, ok := h.authorizeTeamManagerPost(w, r)
	if !ok {
		return
	}
	mode, valid := requireFormValue(w, r, "confluence_mode")
	if !valid {
		return
	}
	if err := h.teams.UpdateTeamConfluenceMode(r.Context(), sess.TeamID, sess.MemberID, mode); err != nil {
		if errors.Is(err, app.ErrInvalidConfluenceMode) {
			h.renderAdminStatus(w, r, &sess, text(pageLanguage(r), "error.confluence_mode"), http.StatusBadRequest)
			return
		}
		if errors.Is(err, app.ErrMemberProfileForbidden) {
			h.renderAdminStatus(w, r, &sess, text(pageLanguage(r), "error.forbidden"), http.StatusForbidden)
			return
		}
		internalError(w, r, "Failed to update Confluence export mode", err)
		return
	}
	redirectAfterHTMX(w, r, "/admin?notice=confluence-mode-updated")
}

func (h *Handler) adminMemberPage(w http.ResponseWriter, r *http.Request) {
	sess, ok := h.authorizeMember(w, r)
	if !ok {
		return
	}
	if !canManageTeam(&sess.Member) {
		writeNotFound(w, r)
		return
	}
	member, ok := h.rosterMember(w, r, &sess)
	if !ok {
		return
	}
	message := ""
	switch r.URL.Query().Get("notice") {
	case "name-updated":
		message = "status.member_name_updated"
	case "admin-granted":
		message = "status.admin_granted"
	case "admin-removed":
		message = "status.admin_removed"
	case "job-title-updated":
		message = "status.job_title_updated"
	case "confluence-user-updated":
		message = "status.confluence_user_updated"
	case "about-cleared":
		message = "status.about_cleared"
	}
	h.renderAdminMemberPage(w, r, &sess, &member, message, http.StatusOK)
}

func (h *Handler) updateMemberJobTitle(w http.ResponseWriter, r *http.Request) {
	sess, ok := h.authorizeTeamManagerPost(w, r)
	if !ok {
		return
	}
	member, ok := h.rosterMember(w, r, &sess)
	if !ok {
		return
	}
	jobTitle, valid := requireFormValue(w, r, "job_title")
	if !valid {
		return
	}
	jobTitle = strings.TrimSpace(jobTitle)
	if !utf8.ValidString(jobTitle) || utf8.RuneCountInString(jobTitle) > app.MaxMemberJobTitleRunes {
		member.JobTitle = jobTitle
		h.renderAdminMemberPage(w, r, &sess, &member, "error.job_title_length", http.StatusBadRequest)
		return
	}
	if err := h.teams.UpdateMemberJobTitle(r.Context(), sess.TeamID, sess.MemberID, member.ID, jobTitle); err != nil {
		switch {
		case errors.Is(err, app.ErrMemberProfileForbidden):
			http.Error(w, text(pageLanguage(r), "error.forbidden"), http.StatusForbidden)
		case errors.Is(err, app.ErrInvalidMemberJobTitle):
			member.JobTitle = jobTitle
			h.renderAdminMemberPage(w, r, &sess, &member, "error.job_title_length", http.StatusBadRequest)
		case errors.Is(err, app.ErrNotFound):
			writeNotFound(w, r)
		default:
			internalError(w, r, "Failed to update member job title", err)
		}
		return
	}
	redirectAfterHTMX(w, r, "/admin/members/"+string(member.ID)+"?notice=job-title-updated")
}

func (h *Handler) updateMemberConfluenceUser(w http.ResponseWriter, r *http.Request) {
	sess, ok := h.authorizeTeamManagerPost(w, r)
	if !ok {
		return
	}
	member, ok := h.rosterMember(w, r, &sess)
	if !ok {
		return
	}
	username, valid := requireFormTextAllowEmpty(w, r, "confluence_user", app.MaxConfluenceUserRunes)
	if !valid {
		return
	}
	if err := h.teams.UpdateMemberConfluenceUser(r.Context(), sess.TeamID, sess.MemberID, member.ID, username); err != nil {
		switch {
		case errors.Is(err, app.ErrMemberProfileForbidden):
			http.Error(w, text(pageLanguage(r), "error.forbidden"), http.StatusForbidden)
		case errors.Is(err, app.ErrInvalidConfluenceUser):
			member.ConfluenceUser = strings.TrimSpace(username)
			h.renderAdminMemberPage(w, r, &sess, &member, "error.confluence_user", http.StatusBadRequest)
		case errors.Is(err, app.ErrNotFound):
			writeNotFound(w, r)
		default:
			internalError(w, r, "Failed to update member Confluence user", err)
		}
		return
	}
	redirectAfterHTMX(w, r, "/admin/members/"+string(member.ID)+"?notice=confluence-user-updated")
}

func (h *Handler) clearMemberAbout(w http.ResponseWriter, r *http.Request) {
	sess, ok := h.authorizeTeamManagerPost(w, r)
	if !ok {
		return
	}
	member, ok := h.rosterMember(w, r, &sess)
	if !ok {
		return
	}
	about, valid := optionalFormText(w, r, "about", formTextLimit("member-about"))
	if !valid {
		return
	}
	if err := h.teams.UpdateMemberAbout(r.Context(), sess.TeamID, sess.MemberID, member.ID, about); err != nil {
		switch {
		case errors.Is(err, app.ErrMemberProfileForbidden):
			http.Error(w, text(pageLanguage(r), "error.forbidden"), http.StatusForbidden)
		case errors.Is(err, app.ErrNotFound):
			writeNotFound(w, r)
		default:
			internalError(w, r, "Failed to clear member about text", err)
		}
		return
	}
	redirectAfterHTMX(w, r, "/admin/members/"+string(member.ID)+"?notice=about-cleared")
}

func (h *Handler) renderAdminMemberPage(w http.ResponseWriter, r *http.Request, sess *session, member *app.Member, messageKey string, status int) {
	members, err := h.teams.ListMembers(r.Context(), sess.TeamID)
	if err != nil {
		internalError(w, r, "Failed to load team member details", err)
		return
	}
	adminCount := 0
	for i := range members {
		if members[i].ArchivedAt == nil && members[i].IsAdmin {
			adminCount++
		}
	}
	message := ""
	if messageKey != "" {
		message = text(pageLanguage(r), messageKey)
	}
	data := adminMemberPageData{
		TeamName: sess.TeamName, Member: *member, CurrentMemberID: sess.MemberID,
		ActiveAdminCount: adminCount, CSRF: sess.CSRF,
		Message: message, MessageIsError: status >= http.StatusBadRequest,
	}
	h.renderStatusWithSession(r.Context(), w, "admin_member.html", data, status, sess)
}

func (h *Handler) newMemberPage(w http.ResponseWriter, r *http.Request) {
	sess, ok := h.authorizeTeamManager(w, r)
	if !ok {
		return
	}
	h.renderAdmin(w, r, &sess, &adminPageData{NewMember: true})
}

func (h *Handler) rosterMember(w http.ResponseWriter, r *http.Request, sess *session) (app.Member, bool) {
	memberID, valid := requirePathID(w, r)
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
		if member.ID == memberID && member.ArchivedAt == nil {
			return *member, true
		}
	}
	writeNotFound(w, r)
	return app.Member{}, false
}

func (h *Handler) updateMemberName(w http.ResponseWriter, r *http.Request) {
	sess, ok := h.authorizeTeamManagerPost(w, r)
	if !ok {
		return
	}
	member, ok := h.rosterMember(w, r, &sess)
	if !ok {
		return
	}
	displayName, valid := requireFormTextAllowEmpty(w, r, "display_name", app.MaxMemberNameRunes)
	if !valid {
		return
	}
	if err := h.teams.UpdateMemberName(r.Context(), sess.TeamID, member.ID, displayName); err != nil {
		switch {
		case errors.Is(err, app.ErrDisplayNameTaken):
			h.renderAdminMemberPage(w, r, &sess, &member, "error.name_taken", http.StatusConflict)
		case errors.Is(err, app.ErrInvalidDisplayName):
			h.renderAdminMemberPage(w, r, &sess, &member, "error.name_length", http.StatusBadRequest)
		case errors.Is(err, app.ErrNotFound):
			http.Error(w, text(pageLanguage(r), "error.member_missing"), http.StatusNotFound)
		default:
			internalError(w, r, "Failed to update team member name", err)
		}
		return
	}
	redirectAfterHTMX(w, r, "/admin/members/"+string(member.ID)+"?notice=name-updated")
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
	var messages []adminNotice
	for lineNumber, line := range strings.Split(memberLines, "\n") {
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		name, email, err := parseRosterLine(line)
		if err != nil || utf8.RuneCountInString(name) > app.MaxMemberNameRunes {
			messages = append(messages, adminNotice{Text: rosterLineError(pageLanguage(r), lineNumber+1, "error.roster_line"), IsError: true})
			continue
		}
		rows = append(rows, memberRow{lineNumber: lineNumber + 1, name: name, email: email})
	}
	if len(messages) > 0 {
		h.renderAdminStatusMessages(w, r, &sess, messages, http.StatusBadRequest)
		return
	}
	if len(rows) == 0 {
		h.renderAdminStatusMessages(w, r, &sess, []adminNotice{{Text: text(pageLanguage(r), "error.members_empty"), IsError: true}}, http.StatusBadRequest)
		return
	}
	added := 0
	for _, row := range rows {
		member, err := h.teams.AddMember(r.Context(), sess.TeamID, row.name, row.email)
		if err != nil {
			switch {
			case errors.Is(err, app.ErrDuplicateEmail):
				messages = append(messages, adminNotice{Text: rosterLineError(pageLanguage(r), row.lineNumber, "error.roster_email_exists"), IsError: true})
			case errors.Is(err, app.ErrDisplayNameTaken):
				messages = append(messages, adminNotice{Text: rosterLineError(pageLanguage(r), row.lineNumber, "error.roster_name_exists"), IsError: true})
			default:
				messages = append(messages, adminNotice{Text: rosterLineError(pageLanguage(r), row.lineNumber, "error.roster_name_email"), IsError: true})
			}
			continue
		}
		if err := h.passwordAuth.CreateActivation(r.Context(), &member, h.baseURL); err != nil && !errors.Is(err, app.ErrPasswordAuthUnavailable) {
			slog.ErrorContext(r.Context(), "Failed to send member activation", "member_id", member.ID, "reason", err)
			messages = append(messages, adminNotice{Text: rosterLineError(pageLanguage(r), row.lineNumber, "status.member_added_no_email"), IsError: true})
		}
		added++
	}
	if added > 0 {
		messages = append([]adminNotice{{Text: formatAddedMessage(added, pageLanguage(r))}}, messages...)
	}
	h.renderAdminStatusMessages(w, r, &sess, messages, http.StatusOK)
}

func (h *Handler) resendActivation(w http.ResponseWriter, r *http.Request) {
	sess, ok := h.authorizeTeamManagerPost(w, r)
	if !ok {
		return
	}
	memberID, valid := requirePathID(w, r)
	if !valid {
		return
	}
	member, err := h.teams.ValidateMemberSession(r.Context(), sess.TeamID, memberID)
	if err != nil {
		if errors.Is(err, app.ErrNotFound) {
			writeNotFound(w, r)
		} else {
			internalError(w, r, "Failed to validate member before resending activation", err)
		}
		return
	}
	if member.EmailConfirmedAt != "" {
		h.renderAdminStatus(w, r, &sess, text(pageLanguage(r), "common.account_already_active"), http.StatusConflict)
		return
	}
	if !h.mailer.Enabled() {
		h.renderAdminStatus(w, r, &sess, text(pageLanguage(r), "status.mail_disabled"), http.StatusServiceUnavailable)
		return
	}
	if err := h.passwordAuth.CreateActivation(r.Context(), &member, h.baseURL); err != nil {
		slog.ErrorContext(r.Context(), "Failed to send member activation", "member_id", member.ID, "reason", err)
		h.renderAdminStatus(w, r, &sess, text(pageLanguage(r), "status.activation_mail_failed"), http.StatusServiceUnavailable)
		return
	}
	h.renderAdminStatus(w, r, &sess, text(pageLanguage(r), "status.activation_mail_sent"), http.StatusOK)
}

func (h *Handler) archiveMember(w http.ResponseWriter, r *http.Request) {
	sess, ok := h.authorizeTeamManagerPost(w, r)
	if !ok {
		return
	}
	memberID, valid := requirePathID(w, r)
	if !valid {
		return
	}
	if memberID == sess.MemberID {
		h.renderAdminStatus(w, r, &sess, text(pageLanguage(r), "common.archive_self"), http.StatusConflict)
		return
	}
	if err := h.teams.ArchiveMember(r.Context(), sess.TeamID, memberID); err != nil {
		switch {
		case errors.Is(err, app.ErrLastActiveAdministrator):
			h.renderAdminStatus(w, r, &sess, text(pageLanguage(r), "common.last_admin"), http.StatusConflict)
		case errors.Is(err, app.ErrNotFound):
			h.renderAdminStatus(w, r, &sess, text(pageLanguage(r), "error.archive_failed"), http.StatusNotFound)
		default:
			internalError(w, r, "Failed to archive team member", err)
		}
		return
	}
	h.events.CloseMembership(sess.TeamID, memberID)
	redirectAfterHTMX(w, r, "/admin/members?notice=member-archived")
}

func (h *Handler) setMemberAdmin(w http.ResponseWriter, r *http.Request) {
	sess, ok := h.authorizeTeamManagerPost(w, r)
	if !ok {
		return
	}
	member, ok := h.rosterMember(w, r, &sess)
	if !ok {
		return
	}
	memberID := member.ID
	isAdmin, valid := requireFormBool(w, r, "is_admin")
	if !valid {
		return
	}
	if err := h.teams.SetMemberAdmin(r.Context(), sess.TeamID, memberID, isAdmin); err != nil {
		switch {
		case errors.Is(err, app.ErrLastActiveAdministrator):
			h.renderAdminMemberPage(w, r, &sess, &member, "common.last_admin", http.StatusConflict)
		case errors.Is(err, app.ErrNotFound):
			writeNotFound(w, r)
		default:
			internalError(w, r, "Failed to update team member administrator status", err)
		}
		return
	}
	message := "admin-removed"
	if isAdmin {
		message = "admin-granted"
	}
	location := "/admin/members/" + string(memberID) + "?notice=" + message
	if memberID == sess.MemberID {
		location = "/team?notice=" + message
	}
	redirectAfterHTMX(w, r, location)
}

func (h *Handler) confirmArchiveMemberPage(w http.ResponseWriter, r *http.Request) {
	sess, ok := h.authorizeTeamManager(w, r)
	if !ok {
		return
	}
	memberID, valid := requirePathID(w, r)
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
	writeNotFound(w, r)
}

func (h *Handler) participantLoginPage(w http.ResponseWriter, r *http.Request) {
	csrf := randomCSRF()
	if err := h.setSessionCookie(w, r, &session{Role: "login", CSRF: csrf, Expires: time.Now().Add(loginFormLifetime).Unix()}); err != nil {
		internalError(w, r, "Failed to create session cookie", err)
		return
	}
	message := ""
	switch r.URL.Query().Get("message") {
	case "email-updated":
		message = text(pageLanguage(r), "common.email_changed")
	case "login-form-expired":
		message = text(pageLanguage(r), "status.login_form_expired")
	}
	data := loginData(pageLanguage(r), message)
	data.CSRF = csrf
	w.Header().Set("Cache-Control", "no-store")
	h.render(r.Context(), w, "login.html", data)
}

func (h *Handler) setLanguage(w http.ResponseWriter, r *http.Request) {
	if err := r.ParseForm(); err != nil {
		writeFormError(w, r)
		return
	}
	selected, ok := requireFormEnum(w, r, "language", string(languageRussian), string(languageEnglish))
	if !ok {
		return
	}
	if cookie, err := r.Cookie(sessionCookieName); err == nil {
		if sess, verifyErr := h.verifySession(cookie.Value); verifyErr == nil && sess.AccountID != "" && (sess.Role == "participant" || sess.Role == "team-selection") {
			if !validFormCSRF(r, sess.CSRF) {
				http.Error(w, text(pageLanguage(r), "error.forbidden"), http.StatusForbidden)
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
	sess, hasSession := h.optionalSession(r)
	if hasSession {
		if sess.Role == "team-selection" {
			http.Redirect(w, r, "/teams", http.StatusSeeOther)
			return
		}
		if sess.Role == "participant" {
			data := privacyPageData{BackHref: "/retrospectives", TeamName: sess.TeamName, CSRF: sess.CSRF, UserName: sess.Member.DisplayName, UserAvatar: sess.Member}
			h.renderWithSession(r.Context(), w, "privacy.html", data, &sess)
			return
		}
	} else if _, err := r.Cookie(sessionCookieName); err == nil {
		h.clearSessionCookie(w)
	}
	h.render(r.Context(), w, "privacy.html", privacyPageData{BackHref: backHref})
}
func (h *Handler) requestEmailLogin(w http.ResponseWriter, r *http.Request) {
	if err := r.ParseForm(); err != nil {
		writeFormError(w, r)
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
		message, status := text(pageLanguage(r), "common.password_invalid"), http.StatusUnauthorized
		if errors.Is(err, app.ErrRateLimited) {
			message, status = text(pageLanguage(r), "error.too_many_attempts_period"), http.StatusTooManyRequests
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
		h.redirectStaleCredentialForm(w, r, "/login", "login-form-expired", "", false)
		return session{}, false
	}
	sess, err := h.verifySession(cookie.Value)
	if err != nil || sess.Role != "login" || sess.Expires <= time.Now().Unix() || !validFormCSRF(r, sess.CSRF) {
		h.redirectStaleCredentialForm(w, r, "/login", "login-form-expired", "", false)
		return session{}, false
	}
	return sess, true
}

func (h *Handler) redirectStaleCredentialForm(w http.ResponseWriter, r *http.Request, path, message, requestID string, codeStep bool) {
	if sess, ok := h.optionalSession(r); ok {
		location := "/team"
		if sess.Role == "team-selection" {
			location = "/teams"
		}
		http.Redirect(w, r, location, http.StatusSeeOther)
		return
	}
	query := url.Values{"message": {message}}
	if requestID != "" {
		query.Set("request", requestID)
	}
	if codeStep {
		query.Set("code_step", "true")
	}
	http.Redirect(w, r, path+"?"+query.Encode(), http.StatusSeeOther)
}

func (h *Handler) recoveryPage(w http.ResponseWriter, r *http.Request) {
	id := r.URL.Query().Get("request")
	message := ""
	if r.URL.Query().Get("message") == "recovery-form-expired" {
		message = text(pageLanguage(r), "status.recovery_form_expired")
	}
	codeStep := id != "" || r.URL.Query().Get("code_step") == "true"
	h.renderCredentialPage(w, r, false, id, message, http.StatusOK, codeStep, credentialErrorNone)
}
func (h *Handler) activatePage(w http.ResponseWriter, r *http.Request) {
	message := ""
	if r.URL.Query().Get("message") == "activation-form-expired" {
		message = text(pageLanguage(r), "status.activation_form_expired")
	}
	h.renderCredentialPage(w, r, true, r.URL.Query().Get("request"), message, http.StatusOK, false, credentialErrorNone)
}
func (h *Handler) passwordRecovery(w http.ResponseWriter, r *http.Request) {
	if err := r.ParseForm(); err != nil {
		writeFormError(w, r)
		return
	}
	if !h.validCredentialForm(w, r, "/password/recover", "recovery-form-expired") {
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
			writeFormError(w, r)
			return
		}
		if err := h.passwordAuth.RequestRecovery(r.Context(), email, clientIP(r), h.baseURL); err != nil {
			slog.ErrorContext(r.Context(), "Failed to request password recovery", "reason", err)
		}
		h.renderCredentialPage(w, r, false, "", text(pageLanguage(r), "status.recovery_generic"), http.StatusOK, true, credentialErrorNone)
		return
	}
	if id == "" && email == "" {
		writeFormError(w, r)
		return
	}
	h.redeemCredentialCode(w, r, app.CredentialRecovery, id, email)
}
func (h *Handler) activateAccount(w http.ResponseWriter, r *http.Request) {
	if err := r.ParseForm(); err != nil {
		writeFormError(w, r)
		return
	}
	if !h.validCredentialForm(w, r, "/activate", "activation-form-expired") {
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
		writeFormError(w, r)
		return
	}
	h.redeemCredentialCode(w, r, app.CredentialActivation, id, email)
}
func (h *Handler) validCredentialForm(w http.ResponseWriter, r *http.Request, path, message string) bool {
	cookie, err := r.Cookie(sessionCookieName)
	if err != nil {
		h.redirectStaleCredentialForm(w, r, path, message, r.Form.Get("request"), r.Form.Get("code_step") == "true")
		return false
	}
	sess, err := h.verifySession(cookie.Value)
	if err != nil || sess.Role != "credential" || sess.Expires <= time.Now().Unix() || !validFormCSRF(r, sess.CSRF) {
		h.redirectStaleCredentialForm(w, r, path, message, r.Form.Get("request"), r.Form.Get("code_step") == "true")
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
	data := credentialPageData{ID: id, CodeStep: codeStep, Message: message, CSRF: csrf}
	if r.Method == http.MethodPost {
		data.Email = r.PostForm.Get("email")
	}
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
		h.renderCredentialPage(w, r, purpose == app.CredentialActivation, id, text(pageLanguage(r), "error.password_mismatch"), http.StatusBadRequest, purpose == app.CredentialRecovery, credentialErrorConfirmation)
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
		message := text(pageLanguage(r), "common.code_invalid")
		status := http.StatusBadRequest
		errorField := credentialErrorCode
		switch {
		case errors.Is(err, app.ErrPasswordTooShort):
			message = text(pageLanguage(r), "error.password_minimum")
			errorField = credentialErrorPassword
		case errors.Is(err, app.ErrCommonPassword):
			message = text(pageLanguage(r), "error.password_common")
			errorField = credentialErrorPassword
		case errors.Is(err, app.ErrRateLimited):
			message = text(pageLanguage(r), "common.password_too_many_attempts")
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
		writeFormError(w, r)
		return session{}, false
	}
	if !validFormCSRF(r, sess.CSRF) {
		http.Error(w, text(pageLanguage(r), "error.forbidden"), http.StatusForbidden)
		return session{}, false
	}
	return sess, true
}

func (h *Handler) optionalSession(r *http.Request) (session, bool) {
	cookie, err := r.Cookie(sessionCookieName)
	if err != nil {
		return session{}, false
	}
	sess, err := h.verifySession(cookie.Value)
	if err != nil || sess.Expires <= time.Now().Unix() || sess.AccountID == "" || sess.PersonalKey == nil {
		return session{}, false
	}
	switch sess.Role {
	case "participant":
		if err := h.validateAccountSession(r.Context(), &sess); err != nil {
			return session{}, false
		}
	case "team-selection":
		account, accountErr := h.passwordAuth.ValidateAccountSession(r.Context(), sess.AccountID, sess.AuthVersion)
		if accountErr != nil {
			return session{}, false
		}
		sess.Language = account.Language
	default:
		return session{}, false
	}
	return sess, true
}

func (h *Handler) authorizeMember(w http.ResponseWriter, r *http.Request) (session, bool) {
	sess, ok := h.optionalSession(r)
	if !ok {
		if _, err := r.Cookie(sessionCookieName); err == nil {
			h.clearSessionCookie(w)
		}
		http.Redirect(w, r, "/login", http.StatusSeeOther)
		return session{}, false
	}
	if sess.Role == "team-selection" {
		http.Redirect(w, r, "/teams", http.StatusSeeOther)
		return session{}, false
	}
	if sess.Role != "participant" {
		h.clearSessionCookie(w)
		http.Redirect(w, r, "/login", http.StatusSeeOther)
		return session{}, false
	}
	return sess, true
}

func (h *Handler) authorizeTeamManager(w http.ResponseWriter, r *http.Request) (session, bool) {
	sess, ok := h.authorizeMember(w, r)
	if !ok {
		return session{}, false
	}
	if !canManageTeam(&sess.Member) {
		http.Error(w, text(pageLanguage(r), "error.forbidden"), http.StatusForbidden)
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
	team, err := h.teams.FindTeamByID(r.Context(), sess.TeamID)
	if err != nil {
		internalError(w, r, "Failed to load team settings", err)
		return
	}
	pageData.ConfluenceMode = team.ConfluenceMode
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
	if r.URL.Query().Get("notice") == "confluence-mode-updated" {
		pageData.Messages = append(pageData.Messages, adminNotice{Text: text(pageLanguage(r), "status.confluence_mode_updated")})
	}
	h.renderWithSession(r.Context(), w, "admin.html", pageData, sess)
}

func (h *Handler) renderAdminStatus(w http.ResponseWriter, r *http.Request, sess *session, message string, status int) {
	h.renderAdminStatusMessages(w, r, sess, []adminNotice{{Text: message, IsError: status >= http.StatusBadRequest}}, status)
}

func (h *Handler) renderAdminStatusMessages(w http.ResponseWriter, r *http.Request, sess *session, messages []adminNotice, status int) {
	members, err := h.teams.ListMembers(r.Context(), sess.TeamID)
	if err != nil {
		internalError(w, r, "Failed to handle request", err)
		return
	}
	team, err := h.teams.FindTeamByID(r.Context(), sess.TeamID)
	if err != nil {
		internalError(w, r, "Failed to load team settings", err)
		return
	}
	data := adminPageData{TeamName: sess.TeamName, Members: members, CSRF: sess.CSRF, Messages: messages, CurrentMemberID: sess.MemberID, ActiveMembers: make([]app.Member, 0, len(members)), ArchivedMembers: make([]app.Member, 0, len(members)), ConfluenceMode: team.ConfluenceMode}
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
	d := loginPageData{Language: language, Message: message, Title: text(language, "auth.sign_in_title")}
	return d
}

func emailChangeMessage(err error, locale string) string {
	switch {
	case errors.Is(err, app.ErrInvalidCredentials):
		return text(locale, "common.password_wrong")
	case errors.Is(err, app.ErrEmailAlreadyInUse):
		return text(locale, "common.email_in_use")
	case errors.Is(err, app.ErrInvalidEmail):
		return text(locale, "error.email_invalid")
	case errors.Is(err, app.ErrRateLimited):
		return text(locale, "error.too_many_attempts_period")
	default:
		return text(locale, "error.email_send_failed")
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
	locale := requestLanguageFromContext(ctx)
	if name == "retro_board_fragment.html" {
		if board, ok := data.(*boardPageData); ok {
			localized := *board
			localized.Language = locale
			data = localized
		}
		w.WriteHeader(status)
		if err := h.page.ExecuteTemplate(w, name, data); err != nil {
			slog.ErrorContext(ctx, "Failed to render HTML template", "template", name, "reason", err)
		}
		return
	}
	view := makePageView(name, data, status, locale)
	if sess != nil && sess.AccountID != "" {
		memberships, err := h.passwordAuth.ActiveMemberships(ctx, sess.AccountID)
		if err != nil {
			slog.ErrorContext(ctx, "Failed to load account memberships for page header", "reason", err)
			http.Error(w, text(locale, "error.internal"), http.StatusInternalServerError)
			return
		}
		view.Memberships = memberships
		view.CurrentMemberID = sess.MemberID
		view.HasSession = sess.MemberID != ""
		if name == "error.html" && view.HasSession {
			view.Auth = false
		}
		view.CanManageTeam = canManageTeam(&sess.Member)
		if sess.MemberID != "" {
			view.UserName, view.UserAvatar = sess.Member.DisplayName, sess.Member
		}
	}
	w.WriteHeader(status)
	if err := h.page.ExecuteTemplate(w, name, view); err != nil {
		slog.ErrorContext(ctx, "Failed to render HTML template", "template", name, "reason", err)
		return
	}
}

func makePageView(name string, data any, status int, locale string) pageView {
	switch page := data.(type) {
	case *adminMemberPageData:
		page.Language = locale
		data = *page
	case adminMemberPageData:
		page.Language = locale
		data = page
	case *adminPageData:
		page.Language = locale
		data = *page
	case adminPageData:
		page.Language = locale
		data = page
	case *retrospectivesPageData:
		page.Language = locale
		data = *page
	case retrospectivesPageData:
		page.Language = locale
		data = page
	case *boardPageData:
		page.Language = locale
		data = *page
	case boardPageData:
		page.Language = locale
		data = page
	case *archiveConfirmPageData:
		page.Language = locale
		data = *page
	case archiveConfirmPageData:
		page.Language = locale
		data = page
	case *profilePageData:
		page.Language = locale
		data = *page
	case profilePageData:
		page.Language = locale
		data = page
	case memberSummaryPageData:
		page.Language = locale
		data = page
	case emailChangeConfirmPageData:
		page.Language = locale
		data = page
	case errorPageData:
		page.Language = locale
		data = page
	case *teamSelectionPageData:
		page.Language = locale
		data = *page
	case teamSelectionPageData:
		page.Language = locale
		data = page
	case *privacyPageData:
		page.Language = locale
		data = *page
	case privacyPageData:
		page.Language = locale
		data = page
	case credentialPageData:
		page.Language = locale
		data = page
	case *teamActionItemsPageData:
		page.Language = locale
		data = *page
	case teamActionItemsPageData:
		page.Language = locale
		data = page
	}
	view := pageView{Language: locale, Title: text(locale, "page.title_brand"), Data: data}
	if _, ok := data.(errorPageData); ok {
		view.Title = text(locale, "error.page_title")
		view.Auth = true
	}
	addMessage := func(messageText string, isError bool) {
		if messageText == "" {
			return
		}
		message := pageMessage{Text: messageText, Kind: "success", Role: "status"}
		if isError {
			message.Kind, message.Role = "error", "alert"
		}
		view.Messages = append(view.Messages, message)
	}
	switch page := data.(type) {
	case adminMemberPageData:
		view.Title, view.TeamName, view.CSRF, view.CSRFMeta = text(locale, "page.title_member"), page.TeamName, page.CSRF, page.CSRF
		view.ActiveNav, view.HasSession, view.CanManageTeam, view.WithHTMX = "members", true, true, true
		addMessage(page.Message, page.MessageIsError)
	case adminPageData:
		view.Title, view.TeamName = text(locale, "page.title_members"), page.TeamName
		view.CSRF = page.CSRF
		view.WithHTMX = true
		view.ActiveNav, view.HasSession, view.CanManageTeam = "members", true, true
		if page.NewMember {
			view.Title = text(locale, "page.title_add_members")
		}
		for _, message := range page.Messages {
			addMessage(message.Text, message.IsError)
		}
	case loginPageData:
		view.Title = text(locale, "page.title_login")
		view.Auth = true
		addMessage(page.Message, false)
	case retrospectivesPageData:
		view.Title, view.TeamName = text(locale, "page.retrospectives_title"), page.TeamName
		view.CSRF = page.CSRF
		view.CSRFMeta = page.CSRF
		view.UserAvatar = page.UserAvatar
		if !page.New {
			view.ActiveNav = "retrospectives"
		} else {
			view.Title = text(locale, "page.title_new_retro")
		}
		view.UserName = page.UserName
		for _, message := range page.Messages {
			addMessage(message, true)
		}
	case teamActionItemsPageData:
		view.Title, view.TeamName, view.ActiveNav = text(locale, "page.title_action_items"), page.TeamName, "action-items"
		view.CSRF = page.CSRF
		view.WithHTMX = true
	case boardPageData:
		view.Title, view.CSRFMeta, view.WithHTMX, view.WithSSE = fmt.Sprintf(text(locale, "page.title_retro"), page.Board.Retro.Title), page.CSRF, true, true
		view.CSRF, view.TeamName = page.CSRF, page.TeamName
		view.RetroTitle = page.Board.Retro.Title
		view.UserAvatar = page.UserAvatar
		view.UserName = page.UserName
		for _, message := range page.Messages {
			addMessage(message, true)
		}
	case archiveConfirmPageData:
		view.Title, view.TeamName, view.CSRF = text(locale, "page.title_archive"), page.TeamName, page.CSRF
		view.ActiveNav, view.HasSession, view.CanManageTeam = "members", true, true
	case profilePageData:
		view.Title, view.TeamName, view.CSRF = text(locale, "page.title_profile"), page.TeamName, page.CSRF
		view.CSRFMeta, view.WithHTMX = page.CSRF, true
		view.UserName = page.Member.DisplayName
		view.UserAvatar = page.Member
		for _, message := range page.Messages {
			addMessage(message.Text, message.IsError)
		}
	case memberSummaryPageData:
		view.Title, view.TeamName, view.CSRF = text(locale, "page.title_member_summary"), page.TeamName, page.CSRF
		view.ActiveNav, view.UserName, view.UserAvatar = "profile-summary", page.Member.DisplayName, page.Member
	case emailChangeConfirmPageData:
		view.Title = text(locale, "page.title_email_confirm")
	case teamSelectionPageData:
		view.Title, view.Auth, view.CSRF = text(locale, "page.title_teams"), true, page.CSRF
		view.Memberships, view.CurrentMemberID = page.Memberships, page.CurrentMemberID
		view.HasSession = true
	case privacyPageData:
		view.Title, view.PrivacyPage = text(locale, "page.title_privacy"), true
		view.Document = true
		view.PrivacyGuest = page.BackHref == "/login"
		view.TeamName, view.CSRF = page.TeamName, page.CSRF
		view.UserName, view.UserAvatar = page.UserName, page.UserAvatar
	}
	if name == "admin.html" && status >= http.StatusBadRequest {
		for i := range view.Messages {
			view.Messages[i].Kind, view.Messages[i].Role = "error", "alert"
		}
	}
	return view
}

func presentPhase(phase domain.RetroPhase, language string) phasePresentation {
	switch phase {
	case domain.PhaseCollect:
		return phasePresentation{Label: text(language, "common.phase_collect"), Class: "phase-badge--collect"}
	case domain.PhaseGrouping:
		return phasePresentation{Label: text(language, "common.phase_grouping"), Class: "phase-badge--grouping"}
	case domain.PhaseVoting:
		return phasePresentation{Label: text(language, "common.phase_voting"), Class: "phase-badge--voting"}
	case domain.PhaseDiscussion:
		return phasePresentation{Label: text(language, "common.phase_discussion"), Class: "phase-badge--discussion"}
	case domain.PhaseResults:
		return phasePresentation{Label: text(language, "common.phase_results"), Class: "phase-badge--results"}
	default:
		return phasePresentation{Label: text(language, "common.phase_unknown"), Class: "phase-badge--unknown"}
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

func rosterLineError(locale string, line int, messageKey string) string {
	return fmt.Sprintf(text(locale, "error.roster_line_number"), line, text(locale, messageKey))
}

func formatAddedMessage(count int, language string) string {
	return fmt.Sprintf(text(language, "common.roster_added"), count)
}

func clientIP(r *http.Request) string {
	address, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		return r.RemoteAddr
	}
	return address
}
