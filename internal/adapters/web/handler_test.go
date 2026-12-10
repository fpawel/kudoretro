package web_test

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"fmt"
	"image"
	"image/color"
	"image/png"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"net/url"
	"path"
	"regexp"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/fpawel/kudoretro/internal/adapters/sqlite"
	sseadapter "github.com/fpawel/kudoretro/internal/adapters/sse"
	webadapter "github.com/fpawel/kudoretro/internal/adapters/web"
	"github.com/fpawel/kudoretro/internal/app"
	"github.com/fpawel/kudoretro/internal/domain"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

type mailCall struct {
	Kind      string
	Recipient string
	Link      string
	Language  string
	NewEmail  string
	Code      string
}

type fakeMailer struct {
	mu      sync.Mutex
	enabled bool
	calls   []mailCall
	callCh  chan struct{}
}

type blockingMailer struct {
	entered chan struct{}
	release chan struct{}
}

func (*blockingMailer) Enabled() bool { return true }

func (m *blockingMailer) SendLoginLink(context.Context, string, string, string) error {
	m.entered <- struct{}{}
	<-m.release
	return nil
}
func (m *blockingMailer) SendCredentialCode(context.Context, string, string, string, app.CredentialPurpose) error {
	m.entered <- struct{}{}
	<-m.release
	return nil
}
func (m *blockingMailer) SendEmailChangeConfirmation(context.Context, string, string) error {
	m.entered <- struct{}{}
	<-m.release
	return nil
}
func (m *blockingMailer) SendEmailChangedNotification(context.Context, string, string) error {
	m.entered <- struct{}{}
	<-m.release
	return nil
}

func (m *fakeMailer) Enabled() bool { return m.enabled }

func (m *fakeMailer) SendLoginLink(_ context.Context, recipient, link, language string) error {
	m.mu.Lock()
	m.calls = append(m.calls, mailCall{Kind: "login", Recipient: recipient, Link: link, Language: language})
	m.mu.Unlock()
	if m.callCh != nil {
		m.callCh <- struct{}{}
	}
	return nil
}

func (m *fakeMailer) SendCredentialCode(_ context.Context, recipient, link, code string, purpose app.CredentialPurpose) error {
	m.mu.Lock()
	m.calls = append(m.calls, mailCall{Kind: string(purpose), Recipient: recipient, Link: link, Code: code})
	m.mu.Unlock()
	if m.callCh != nil {
		m.callCh <- struct{}{}
	}
	return nil
}

func (m *fakeMailer) SendEmailChangeConfirmation(_ context.Context, recipient, link string) error {
	m.mu.Lock()
	m.calls = append(m.calls, mailCall{Kind: "email-change-confirmation", Recipient: recipient, Link: link})
	m.mu.Unlock()
	if m.callCh != nil {
		m.callCh <- struct{}{}
	}
	return nil
}

func (m *fakeMailer) SendEmailChangedNotification(_ context.Context, recipient, newEmail string) error {
	m.mu.Lock()
	m.calls = append(m.calls, mailCall{Kind: "email-changed-notification", Recipient: recipient, NewEmail: newEmail})
	m.mu.Unlock()
	if m.callCh != nil {
		m.callCh <- struct{}{}
	}
	return nil
}

func (m *fakeMailer) waitCalls(t *testing.T, count int) []mailCall {
	t.Helper()
	require.Eventually(t, func() bool { return len(m.snapshotCalls()) >= count }, 3*time.Second, time.Millisecond, "fake mailer call count: got %d, want %d", len(m.snapshotCalls()), count)
	return m.snapshotCalls()
}

func (m *fakeMailer) snapshotCalls() []mailCall {
	m.mu.Lock()
	defer m.mu.Unlock()
	return append([]mailCall(nil), m.calls...)
}

const testCookieSecret = "01234567890123456789012345678901"

func TestHandlerServesLandingAndLoginPages(t *testing.T) {
	t.Parallel()
	h := newHarness(t, &fakeMailer{enabled: true})
	response := serve(t, h.handler, http.MethodGet, "/", "", nil)
	require.Equal(t, http.StatusOK, response.Code)
	assert.Contains(t, response.Body.String(), "<h1>KudoRetro</h1>")
	assert.NotContains(t, response.Body.String(), `class="brand"`)
	assert.Contains(t, response.Body.String(), `action="/login"`)
	assert.Contains(t, response.Body.String(), "Получить ссылку для входа")
	assert.Contains(t, response.Body.String(), `href="/admin/login"`)
	login := httptest.NewRequestWithContext(context.Background(), http.MethodGet, "/login", http.NoBody)
	login.Header.Set("Accept-Language", "en")
	loginResponse := httptest.NewRecorder()
	h.handler.ServeHTTP(loginResponse, login)
	loginBody := loginResponse.Body.String()
	assert.Equal(t, http.StatusOK, loginResponse.Code)
	assert.Contains(t, loginBody, `name="email"`)
	assert.Equal(t, 1, strings.Count(loginBody, `data-theme-toggle`))
	assert.Contains(t, loginBody, `/static/theme.js`)
	assert.Contains(t, loginBody, `/static/copy-link.js`)
	assert.NotContains(t, loginBody, `class="site-brand"`)
	require.LessOrEqual(t, strings.Index(loginBody, `localStorage.getItem("kudoretro-theme")`), strings.Index(loginBody, `/static/pico.min.css`), "saved theme should be applied before stylesheets load")
	themeScript := serve(t, h.handler, http.MethodGet, "/static/theme.js", "", nil)
	assert.Equal(t, http.StatusOK, themeScript.Code)
	assert.Contains(t, themeScript.Body.String(), `localStorage.setItem(storageKey, theme)`)
	copyLinkScript := serve(t, h.handler, http.MethodGet, "/static/copy-link.js", "", nil)
	assert.Equal(t, http.StatusOK, copyLinkScript.Code)
	disabled := newHarness(t, &fakeMailer{})
	disabledLogin := httptest.NewRequestWithContext(context.Background(), http.MethodGet, "/login", http.NoBody)
	disabledLogin.Header.Set("Accept-Language", "en")
	disabledResponse := httptest.NewRecorder()
	disabled.handler.ServeHTTP(disabledResponse, disabledLogin)
	assert.Contains(t, disabledResponse.Body.String(), `name="password"`)
	assert.Contains(t, disabledResponse.Body.String(), "Вход по паролю работает без почты")
	disabledLanding := serve(t, disabled.handler, http.MethodGet, "/", "", nil)
	assert.Contains(t, disabledLanding.Body.String(), `action="/login"`)
	assert.Contains(t, disabledLanding.Body.String(), `name="password"`)
	assert.Contains(t, disabledLanding.Body.String(), "Вход по паролю работает без почты")
}

func TestPasswordLoginRecoveryRevokesSessionsAndProfileIsReadOnly(t *testing.T) {
	t.Parallel()
	mailer := &fakeMailer{enabled: true, callCh: make(chan struct{}, 16)}
	h := newHarness(t, mailer)
	team, administrator, err := h.passwordAuth.CreateFirstAdmin(context.Background(), "Password Team", "Admin", "admin@example.test", "http://example.test")
	require.NoError(t, err)
	activation := mailer.waitCalls(t, 1)[0]
	assert.Equal(t, string(app.CredentialActivation), activation.Kind)
	activationPage := serve(t, h.handler, http.MethodGet, strings.TrimPrefix(activation.Link, "http://example.test"), "", nil)
	require.Equal(t, http.StatusOK, activationPage.Code)
	assert.Contains(t, activationPage.Body.String(), `id="code"`)
	assert.Contains(t, activationPage.Body.String(), "Оператор сервера технически может его установить")
	adminCookie := activateWithCode(t, h.handler, &activation, "admin-password-123")
	admin := loginPassword(t, h.handler, team.Name, administrator.Email, "admin-password-123")
	assert.Equal(t, http.StatusOK, serve(t, h.handler, http.MethodGet, "/admin", "", []*http.Cookie{admin}).Code)
	retro, err := h.retros.Create(context.Background(), team.ID, "Admin voting identity", administrator.ID)
	require.NoError(t, err)
	board, err := h.retros.Board(context.Background(), team.ID, retro.ID)
	require.NoError(t, err)
	var columnID domain.ID
	for _, column := range board.Columns {
		if column.Kind == domain.ColumnRegular {
			columnID = column.ID
			break
		}
	}
	_, err = h.retros.AddCard(context.Background(), administrator.ID, retro.ID, columnID, "Administrator's own card")
	require.NoError(t, err)
	require.NoError(t, h.retros.Reveal(context.Background(), team.ID, retro.ID))
	require.NoError(t, h.retros.StartVoting(context.Background(), team.ID, retro.ID, 1))
	board, err = h.retros.Board(context.Background(), team.ID, retro.ID)
	require.NoError(t, err)
	adminBoard := serve(t, h.handler, http.MethodGet, "/retrospectives/"+string(retro.ID), "", []*http.Cookie{admin})
	require.Equal(t, http.StatusOK, adminBoard.Code)
	assert.Contains(t, adminBoard.Body.String(), "own card")
	assert.Contains(t, adminBoard.Body.String(), `aria-label="Нравится"`, "password administrator must vote as a roster member")
	var cardID domain.ID
	for _, card := range board.Cards {
		cardID = card.ID
	}
	adminVote := serve(t, h.handler, http.MethodPost, "/retrospectives/"+string(retro.ID)+"/votes/card/"+string(cardID)+"/add", url.Values{
		"csrf": {csrfValueFrom(t, adminBoard.Body.String())},
	}.Encode(), []*http.Cookie{admin})
	assert.Equal(t, http.StatusSeeOther, adminVote.Code, adminVote.Body.String())
	votingStatus, err := h.retros.VotingStatus(context.Background(), team.ID, retro.ID, administrator.ID, true, true)
	require.NoError(t, err)
	assert.Len(t, votingStatus.OwnVotes, 1)

	member, err := h.teams.AddMember(context.Background(), team.ID, "Участник", "member@example.test")
	require.NoError(t, err)
	adminRoster := serve(t, h.handler, http.MethodGet, "/admin/members", "", []*http.Cookie{admin})
	assert.NotContains(t, adminRoster.Body.String(), "Ссылка входа")
	assert.NotContains(t, adminRoster.Body.String(), activation.Code, "administrator must not see an activation code")
	manualLink := serve(t, h.handler, http.MethodPost, "/admin/members/"+string(member.ID)+"/login-link", url.Values{
		"csrf": {csrfValueFrom(t, adminRoster.Body.String())},
	}.Encode(), []*http.Cookie{admin})
	assert.Equal(t, http.StatusBadRequest, manualLink.Code, "password accounts cannot receive manual sign-in links")
	assert.NotContains(t, manualLink.Body.String(), "/login/consume/")
	require.NoError(t, h.passwordAuth.CreateActivation(context.Background(), &member, "http://example.test"))
	memberActivation := mailer.waitCalls(t, 2)[1]
	participant := activateWithCode(t, h.handler, &memberActivation, "member-password-123")
	profile := serve(t, h.handler, http.MethodGet, "/profile", "", []*http.Cookie{participant})
	require.Equal(t, http.StatusOK, profile.Code)
	assert.Contains(t, profile.Body.String(), `id="profile-name"`)
	assert.Regexp(t, `(?s)id="profile-name"[^>]*readonly`, profile.Body.String())
	assert.Contains(t, profile.Body.String(), "Имя и email меняет администратор команды")
	adminProfile := serve(t, h.handler, http.MethodGet, "/profile", "", []*http.Cookie{admin})
	require.Equal(t, http.StatusOK, adminProfile.Code)
	assert.Contains(t, adminProfile.Body.String(), `id="profile-avatar-file"`)
	assert.Contains(t, adminProfile.Body.String(), `id="profile-name"`)
	assert.Regexp(t, `(?s)id="profile-name"[^>]*readonly`, adminProfile.Body.String())
	assert.Contains(t, adminProfile.Body.String(), "Имя и email меняет администратор команды")
	profileCSRF := csrfValueFrom(t, profile.Body.String())
	blocked := serve(t, h.handler, http.MethodPost, "/profile", url.Values{
		"csrf": {profileCSRF}, "display_name": {"Changed Name"}, "email": {"changed@example.test"},
	}.Encode(), []*http.Cookie{participant})
	assert.Equal(t, http.StatusNotFound, blocked.Code, "legacy profile mutation route must be disabled for password accounts")
	refreshedProfile := serve(t, h.handler, http.MethodGet, "/profile", "", []*http.Cookie{participant})
	assert.Contains(t, refreshedProfile.Body.String(), "Участник")
	assert.NotContains(t, refreshedProfile.Body.String(), "Changed Name")

	secondAdminSession := loginPassword(t, h.handler, team.Name, administrator.Email, "admin-password-123")
	unknownRecovery := serve(t, h.handler, http.MethodPost, "/login/recovery", url.Values{
		"team": {team.Name}, "email": {"nobody@example.test"}, "language": {"ru"},
	}.Encode(), nil)
	knownRecovery := serve(t, h.handler, http.MethodPost, "/login/recovery", url.Values{
		"team": {team.Name}, "email": {administrator.Email}, "language": {"ru"},
	}.Encode(), nil)
	assert.Equal(t, unknownRecovery.Body.String(), knownRecovery.Body.String(), "recovery response must not disclose whether the member exists")
	recovery := mailer.waitCalls(t, 3)[2]
	assert.Equal(t, string(app.CredentialRecovery), recovery.Kind)
	recoveryID := tokenFromLink(t, recovery.Link)
	recoveryPage := serve(t, h.handler, http.MethodGet, "/recover/"+recoveryID, "", nil)
	require.Equal(t, http.StatusOK, recoveryPage.Code)
	assert.Contains(t, recoveryPage.Body.String(), "Восстановление пароля")
	reset := serve(t, h.handler, http.MethodPost, "/recover/"+recoveryID, url.Values{
		"code": {recovery.Code}, "password": {"admin-password-456"},
	}.Encode(), nil)
	require.Equal(t, http.StatusSeeOther, reset.Code)
	for _, sessionCookie := range []*http.Cookie{adminCookie, admin, secondAdminSession} {
		response := serve(t, h.handler, http.MethodGet, "/admin", "", []*http.Cookie{sessionCookie})
		assert.Equal(t, http.StatusSeeOther, response.Code, "old session must be rejected after password reset")
	}
	oldPassword := serve(t, h.handler, http.MethodPost, "/login", url.Values{
		"team": {team.Name}, "email": {administrator.Email}, "password": {"admin-password-123"},
	}.Encode(), nil)
	assert.Equal(t, http.StatusUnauthorized, oldPassword.Code)
	reuse := serve(t, h.handler, http.MethodPost, "/recover/"+recoveryID, url.Values{
		"code": {recovery.Code}, "password": {"admin-password-789"},
	}.Encode(), nil)
	assert.Equal(t, http.StatusBadRequest, reuse.Code)
	newAdminSession := loginPassword(t, h.handler, team.Name, administrator.Email, "admin-password-456")
	assert.Equal(t, http.StatusOK, serve(t, h.handler, http.MethodGet, "/admin", "", []*http.Cookie{newAdminSession}).Code)
}

func activateWithCode(t *testing.T, handler http.Handler, message *mailCall, password string) *http.Cookie {
	t.Helper()
	id := tokenFromLink(t, message.Link)
	response := serve(t, handler, http.MethodPost, "/activate/"+id, url.Values{"code": {message.Code}, "password": {password}}.Encode(), nil)
	require.Equal(t, http.StatusSeeOther, response.Code, response.Body.String())
	return findCookie(t, response, "kudoretro_session")
}

func loginPassword(t *testing.T, handler http.Handler, team, email, password string) *http.Cookie {
	t.Helper()
	response := serve(t, handler, http.MethodPost, "/login", url.Values{"team": {team}, "email": {email}, "password": {password}}.Encode(), nil)
	require.Equal(t, http.StatusSeeOther, response.Code, response.Body.String())
	return findCookie(t, response, "kudoretro_session")
}

func TestHeaderShowsProfileAndLogoutWithoutDropdown(t *testing.T) {
	t.Parallel()
	h := newHarness(t, &fakeMailer{})
	participant, _ := participantSession(t, &h, h.team.ID, h.member.ID)
	admin := loginAdmin(t, h.handler, h.team.Name, h.password)

	for _, test := range []struct {
		name   string
		path   string
		cookie *http.Cookie
	}{
		{name: "participant", path: "/team", cookie: participant},
		{name: "admin", path: "/admin/members", cookie: admin},
	} {
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()
			response := serve(t, h.handler, http.MethodGet, test.path, "", []*http.Cookie{test.cookie})
			body := response.Body.String()
			for _, expected := range []string{
				`<form method="post" action="/logout">`,
				`class="nav-logout-link" type="submit">Выйти</button>`,
				`name="csrf"`,
				`data-theme-toggle`,
			} {
				assert.Contains(t, body, expected)
			}
			assert.NotContains(t, body, `details class="dropdown user-menu"`, "user dropdown should not appear in the site header")
			if test.name == "participant" {
				assert.Contains(t, body, `class="site-user-name" href="/profile" title="Alice"`, "participant name should link to the profile")
				assert.Contains(t, body, "Alice</a>", "participant name should link to the profile")
				assert.Contains(t, body, "Все ретро", "/team should render the retro catalog directly")
				assert.NotContains(t, body, "Вход выполнен. Доски ретро появятся здесь")
			}
			if test.name == "admin" {
				assert.Contains(t, body, `<span class="site-user-name">Администратор</span>`, "admin name should be plain text")
				assert.Contains(t, body, `href="/admin/members"`)
				assert.Contains(t, body, `aria-current="page"`)
				assert.Less(t, strings.Index(body, `href="/admin/members"`), strings.Index(body, `data-theme-toggle`))
				assert.Less(t, strings.Index(body, `data-theme-toggle`), strings.Index(body, `Администратор</span>`))
				assert.Less(t, strings.Index(body, `Администратор</span>`), strings.Index(body, `class="nav-logout-link"`))
			}
		})
	}
}

func TestProfileIsParticipantOnlyAndEmailFormRequiresSMTP(t *testing.T) {
	t.Parallel()
	h := newHarness(t, &fakeMailer{})
	participant, _ := participantSession(t, &h, h.team.ID, h.member.ID)
	admin := loginAdmin(t, h.handler, h.team.Name, h.password)
	page := serve(t, h.handler, http.MethodGet, "/profile", "", []*http.Cookie{participant})
	require.Equal(t, http.StatusOK, page.Code)
	assert.Contains(t, page.Body.String(), "Профиль")
	assert.Contains(t, page.Body.String(), `<h1 class="visually-hidden">Профиль</h1>`)
	assert.NotContains(t, page.Body.String(), `<h1>Профиль</h1>`)
	assert.Contains(t, page.Body.String(), `value="Alice"`)
	assert.Contains(t, page.Body.String(), `value="alice@example.com"`)
	assert.Contains(t, page.Body.String(), `class="profile-avatar-picker"`)
	assert.Contains(t, page.Body.String(), `for="profile-avatar-file"`)
	assert.Contains(t, page.Body.String(), `class="member-avatar member-avatar--md"`)
	assert.Contains(t, page.Body.String(), `<script src="/static/htmx.min.js"></script>`)
	assert.NotContains(t, page.Body.String(), `aria-label="Удалить фото"`)
	assert.Contains(t, page.Body.String(), `id="profile-avatar-save" class="primary" type="submit">Загрузить фото</button>`)
	require.NotContains(t, page.Body.String(), `action="/profile/email"`, "email form should be hidden when SMTP is disabled")
	require.Contains(t, page.Body.String(), "Email меняет администратор команды", "email form should be hidden when SMTP is disabled")
	require.Contains(t, page.Body.String(), `action="/profile"`, "email form should be hidden when SMTP is disabled")
	require.Contains(t, page.Body.String(), `readonly`, "email form should be hidden when SMTP is disabled")
	require.Equal(t, 1, strings.Count(page.Body.String(), `<form method="post" action="/profile"`), "email form should be hidden when SMTP is disabled")
	assert.Equal(t, http.StatusNotFound, serve(t, h.handler, http.MethodGet, "/profile", "", []*http.Cookie{admin}).Code)
	assert.Equal(t, http.StatusForbidden, serve(t, h.handler, http.MethodPost, "/profile", url.Values{"display_name": {"Alice"}}.Encode(), []*http.Cookie{participant}).Code)
	assert.Equal(t, http.StatusForbidden, serve(t, h.handler, http.MethodPost, "/profile/email/cancel", "", []*http.Cookie{participant}).Code)
	for _, oldRoute := range []string{"/profile/name", "/profile/email"} {
		response := serve(t, h.handler, http.MethodPost, oldRoute, "", []*http.Cookie{participant})
		assert.Contains(t, []int{http.StatusMethodNotAllowed, http.StatusNotFound}, response.Code, "removed profile route %s status = %d", oldRoute, response.Code)
	}
}

func TestProfileNameUpdateValidatesAndKeepsDraftOnError(t *testing.T) {
	t.Parallel()
	h := newHarness(t, &fakeMailer{})
	bob, err := h.teams.AddMember(context.Background(), h.team.ID, "Bob Example", "bob@example.com")
	if err != nil {
		require.NoError(t, err)
	}
	participant, csrf := participantSession(t, &h, h.team.ID, h.member.ID)
	update := func(name string) *httptest.ResponseRecorder {
		return serve(t, h.handler, http.MethodPost, "/profile", url.Values{"csrf": {csrf}, "display_name": {name}, "email": {h.member.Email}}.Encode(), []*http.Cookie{participant})
	}
	response := update("  Алиса Смирнова  ")
	assert.Equal(t, http.StatusSeeOther, response.Code)
	assert.Equal(t, "/profile?message=saved", response.Header().Get("Location"))
	nameNotice := serve(t, h.handler, http.MethodGet, "/profile?message=saved", "", []*http.Cookie{participant})
	assert.Contains(t, nameNotice.Body.String(), "Сохранено")
	assert.Contains(t, nameNotice.Body.String(), `value="Алиса Смирнова"`)
	response = update(" bOB example ")
	assert.Equal(t, http.StatusConflict, response.Code)
	assert.Contains(t, response.Body.String(), "Такое имя уже есть в команде")
	assert.Contains(t, response.Body.String(), `value=" bOB example "`)
	response = update(" ")
	assert.Equal(t, http.StatusBadRequest, response.Code)
	assert.Contains(t, response.Body.String(), "Имя должно содержать")
	assert.Contains(t, response.Body.String(), `value=" "`)
	board, err := h.retros.Create(context.Background(), h.team.ID, "Name check", h.member.ID)
	if err != nil {
		require.NoError(t, err)
	}
	other, _ := participantSession(t, &h, h.team.ID, bob.ID)
	response = serve(t, h.handler, http.MethodGet, "/retrospectives/"+string(board.ID), "", []*http.Cookie{other})
	assert.Equal(t, http.StatusOK, response.Code)
	assert.Contains(t, response.Body.String(), "Алиса Смирнова")
	assert.NotContains(t, response.Body.String(), "Alice")
	fragment := serve(t, h.handler, http.MethodGet, "/retrospectives/"+string(board.ID)+"/fragment", "", []*http.Cookie{other})
	for _, page := range []*httptest.ResponseRecorder{response, fragment} {
		assert.NotContains(t, page.Body.String(), "alice@example.com")
		assert.NotContains(t, page.Body.String(), "bob@example.com")
	}
}

func TestProfileFormShowsBothFieldErrorsWithoutSavingEitherField(t *testing.T) {
	t.Parallel()
	mailer := &fakeMailer{enabled: true, callCh: make(chan struct{}, 4)}
	h := newHarness(t, mailer)
	if _, err := h.teams.AddMember(context.Background(), h.team.ID, "Bob Example", "bob@example.com"); err != nil {
		require.NoError(t, err)
	}
	participant, csrf := participantSession(t, &h, h.team.ID, h.member.ID)
	form := url.Values{"csrf": {csrf}, "display_name": {" "}, "email": {"bob@example.com"}}
	response := serve(t, h.handler, http.MethodPost, "/profile", form.Encode(), []*http.Cookie{participant})
	body := response.Body.String()
	assert.Equal(t, http.StatusConflict, response.Code)
	assert.Contains(t, body, "Имя должно содержать от 1 до 100 символов")
	assert.Contains(t, body, "Этот email уже используется в команде")
	assert.Equal(t, 2, strings.Count(body, `aria-invalid="true"`))
	assert.Contains(t, body, `value=" "`)
	assert.Contains(t, body, `value="bob@example.com"`)
	assert.NotContains(t, body, `class="feedback feedback--error"`)
	member, err := h.teams.ValidateMemberSession(context.Background(), h.team.ID, h.member.ID)
	require.NoError(t, err)
	assert.Equal(t, "Alice", member.DisplayName)
	assert.Equal(t, "alice@example.com", member.Email)
	assert.Empty(t, mailer.snapshotCalls())
}

func TestProfileEmailChangeRequiresCSRFAndConfirmationPOST(t *testing.T) {
	t.Parallel()
	mailer := &fakeMailer{enabled: true, callCh: make(chan struct{}, 8)}
	h := newHarness(t, mailer)
	bob, err := h.teams.AddMember(context.Background(), h.team.ID, "Bob Example", "bob@example.com")
	if err != nil {
		require.NoError(t, err)
	}
	participant, csrf := participantSession(t, &h, h.team.ID, h.member.ID)
	admin := loginAdmin(t, h.handler, h.team.Name, h.password)
	oldLink, err := h.logins.CreateManualLoginLink(context.Background(), h.team.ID, h.member.ID, "http://example.test")
	if err != nil {
		require.NoError(t, err)
	}
	oldToken := tokenFromLink(t, oldLink)
	assert.Equal(t, http.StatusForbidden, serve(t, h.handler, http.MethodPost, "/profile", url.Values{"email": {"new@example.com"}}.Encode(), []*http.Cookie{participant}).Code)
	form := url.Values{"csrf": {csrf}, "display_name": {h.member.DisplayName}, "email": {" NEW@EXAMPLE.COM "}}
	response := serve(t, h.handler, http.MethodPost, "/profile", form.Encode(), []*http.Cookie{participant})
	assert.Equal(t, http.StatusSeeOther, response.Code)
	assert.Equal(t, "/profile?message=saved-email", response.Header().Get("Location"))
	profileAfterRequest := serve(t, h.handler, http.MethodGet, response.Header().Get("Location"), "", []*http.Cookie{participant})
	assert.Contains(t, profileAfterRequest.Body.String(), "Сохранено. Подтвердите новый email по ссылке из письма")
	assert.Contains(t, profileAfterRequest.Body.String(), "Ждёт подтверждения: new@example.com")
	calls := mailer.waitCalls(t, 1)
	confirmation := calls[0]
	assert.Equal(t, "email-change-confirmation", confirmation.Kind)
	assert.Equal(t, "new@example.com", confirmation.Recipient)
	assert.True(t, strings.HasPrefix(confirmation.Link, "http://example.test/profile/email/confirm/"))
	token := tokenFromLink(t, confirmation.Link)
	var tokenHash, savedEmail string
	err = h.db.QueryRowContext(context.Background(), `SELECT token_hash, new_email FROM email_change_requests WHERE member_id = ?`, h.member.ID).Scan(&tokenHash, &savedEmail)
	require.NoError(t, err)
	assert.NotEqual(t, token, tokenHash)
	assert.Equal(t, "new@example.com", savedEmail)
	confirmPath := "/profile/email/confirm/" + token
	confirmPage := serve(t, h.handler, http.MethodGet, confirmPath, "", nil)
	assert.Equal(t, http.StatusOK, confirmPage.Code)
	assert.Contains(t, confirmPage.Body.String(), "Подтвердить новый email?")
	assert.Contains(t, confirmPage.Body.String(), "new@example.com")
	var currentEmail string
	err = h.db.QueryRowContext(context.Background(), `SELECT email FROM team_members WHERE id = ?`, h.member.ID).Scan(&currentEmail)
	require.NoError(t, err)
	assert.Equal(t, "alice@example.com", currentEmail)
	csrfCookie := findCookie(t, confirmPage, "kudoretro_email_confirm_csrf")
	confirmCSRF := csrfValueFrom(t, confirmPage.Body.String())
	confirmForm := url.Values{"csrf": {confirmCSRF}, "token": {token}}
	assert.Equal(t, http.StatusForbidden, serve(t, h.handler, http.MethodPost, confirmPath, confirmForm.Encode(), nil).Code)
	confirmed := serve(t, h.handler, http.MethodPost, confirmPath, confirmForm.Encode(), []*http.Cookie{csrfCookie, participant})
	assert.Equal(t, http.StatusSeeOther, confirmed.Code)
	assert.Equal(t, "/profile?message=email-changed", confirmed.Header().Get("Location"))
	err = h.db.QueryRowContext(context.Background(), `SELECT email FROM team_members WHERE id = ?`, h.member.ID).Scan(&currentEmail)
	require.NoError(t, err)
	assert.Equal(t, "new@example.com", currentEmail)
	var requests, unusedLoginTokens int
	if err := h.db.QueryRowContext(context.Background(), `SELECT count(*) FROM email_change_requests WHERE member_id = ?`, h.member.ID).Scan(&requests); err != nil {
		require.NoError(t, err)
	}
	if err := h.db.QueryRowContext(context.Background(), `SELECT count(*) FROM login_tokens WHERE member_id = ? AND used_at IS NULL`, h.member.ID).Scan(&unusedLoginTokens); err != nil {
		require.NoError(t, err)
	}
	assert.Zero(t, requests)
	assert.Zero(t, unusedLoginTokens)
	assert.Equal(t, http.StatusNotFound, postLoginConsume(t, h.handler, oldToken).Code)
	profile := serve(t, h.handler, http.MethodGet, "/profile?message=email-changed", "", []*http.Cookie{participant})
	assert.Contains(t, profile.Body.String(), `value="new@example.com"`)
	assert.Contains(t, profile.Body.String(), "Email изменён")
	notifications := mailer.waitCalls(t, 2)
	assert.Equal(t, "email-changed-notification", notifications[1].Kind)
	assert.Equal(t, "alice@example.com", notifications[1].Recipient)
	assert.Equal(t, "new@example.com", notifications[1].NewEmail)
	require.NoError(t, h.logins.RequestEmailLogin(context.Background(), h.team.Name, "new@example.com", "192.0.2.11", "http://example.test", "ru"))
	loginCalls := mailer.waitCalls(t, 3)
	newLogin := loginCalls[2]
	assert.Equal(t, "login", newLogin.Kind)
	assert.Equal(t, "new@example.com", newLogin.Recipient)
	newLoginToken := tokenFromLink(t, newLogin.Link)
	assert.Equal(t, http.StatusSeeOther, postLoginConsume(t, h.handler, newLoginToken).Code)
	page := serve(t, h.handler, http.MethodGet, "/retrospectives", "", []*http.Cookie{mustParticipantCookie(t, &h, bob.ID)})
	assert.NotContains(t, page.Body.String(), "new@example.com")
	assert.NotContains(t, page.Body.String(), "alice@example.com")
	_ = admin
}

func TestProfileEmailChangeRequestAndCancelUsePostRedirectGet(t *testing.T) {
	t.Parallel()
	mailer := &fakeMailer{enabled: true, callCh: make(chan struct{}, 4)}
	h := newHarness(t, mailer)
	participant, csrf := participantSession(t, &h, h.team.ID, h.member.ID)
	requested := serve(t, h.handler, http.MethodPost, "/profile", url.Values{
		"csrf": {csrf}, "display_name": {h.member.DisplayName}, "email": {"next@example.com"},
	}.Encode(), []*http.Cookie{participant})
	assert.Equal(t, http.StatusSeeOther, requested.Code)
	assert.Equal(t, "/profile?message=saved-email", requested.Header().Get("Location"))
	mailer.waitCalls(t, 1)
	form := url.Values{"csrf": {csrf}}
	cancelled := serve(t, h.handler, http.MethodPost, "/profile/email/cancel", form.Encode(), []*http.Cookie{participant})
	assert.Equal(t, http.StatusSeeOther, cancelled.Code)
	assert.Equal(t, "/profile?message=email-change-cancelled", cancelled.Header().Get("Location"))
	page := serve(t, h.handler, http.MethodGet, cancelled.Header().Get("Location"), "", []*http.Cookie{participant})
	assert.Contains(t, page.Body.String(), "Запрос смены email отменён")
	assert.NotContains(t, page.Body.String(), "Ждёт подтверждения:")
}

func mustParticipantCookie(t *testing.T, h *harness, memberID domain.ID) *http.Cookie {
	t.Helper()
	cookie, _ := participantSession(t, h, h.team.ID, memberID)
	return cookie
}

func TestEmailLoginRateLimitIsGeneric(t *testing.T) {
	t.Parallel()
	mailer := &fakeMailer{enabled: true, callCh: make(chan struct{}, 32)}
	h := newHarness(t, mailer)
	var firstBody string
	for i := 0; i < 6; i++ {
		response := requestEmailLogin(t, h.handler, h.team.Name, h.member.Email, "en")
		assert.Equal(t, http.StatusOK, response.Code, "login request %d", i+1)
		if i == 0 {
			firstBody = response.Body.String()
		}
		assert.Equal(t, firstBody, response.Body.String(), "rate-limited login response differs from normal response")
	}
	calls := mailer.waitCalls(t, 5)
	assert.Len(t, calls, 5, "per-email rate limit should enqueue five messages")
}

func TestEmailLoginRateLimitByIP(t *testing.T) {
	t.Parallel()
	mailer := &fakeMailer{enabled: true}
	h := newHarness(t, mailer)
	for i := 0; i < 30; i++ {
		response := requestEmailLogin(t, h.handler, h.team.Name, fmt.Sprintf("unknown%d@example.com", i), "en")
		assert.Equal(t, http.StatusOK, response.Code, "unknown email request %d", i+1)
		assert.Contains(t, response.Body.String(), "If the address belongs to a team")
	}
	response := requestEmailLogin(t, h.handler, h.team.Name, h.member.Email, "en")
	assert.Equal(t, http.StatusOK, response.Code)
	assert.Contains(t, response.Body.String(), "If the address belongs to a team")
	assert.Empty(t, mailer.snapshotCalls(), "rate-limited IP should not trigger email")
}

func TestEmailLoginUsesLanguageFromLoginPage(t *testing.T) {
	t.Parallel()
	mailer := &fakeMailer{enabled: true, callCh: make(chan struct{}, 32)}
	h := newHarness(t, mailer)
	_ = requestEmailLogin(t, h.handler, h.team.Name, h.member.Email, "en")
	calls := mailer.waitCalls(t, 1)
	require.Len(t, calls, 1)
	assert.Equal(t, "en", calls[0].Language)
}

func TestEmailLoginRequestDoesNotWaitForSender(t *testing.T) {
	t.Parallel()
	mailer := &blockingMailer{entered: make(chan struct{}, 1), release: make(chan struct{})}
	h := newHarness(t, mailer)
	form := url.Values{"team": {h.team.Name}, "email": {h.member.Email}, "language": {"en"}}
	response := make(chan *httptest.ResponseRecorder, 1)
	go func() {
		response <- serve(t, h.handler, http.MethodPost, "/login", form.Encode(), nil)
	}()
	select {
	case got := <-response:
		assert.Equal(t, http.StatusOK, got.Code)
	case <-time.After(300 * time.Millisecond):
		require.FailNow(t, "login handler waited for the SMTP sender")
	}
	select {
	case <-mailer.entered:
	case <-time.After(3 * time.Second):
		require.FailNow(t, "queued email was not sent")
	}
	close(mailer.release)
}

func TestEmailLoginLinkUsesBaseURLWhenHostIsSpoofed(t *testing.T) {
	t.Parallel()
	mailer := &fakeMailer{enabled: true, callCh: make(chan struct{}, 2)}
	h := newHarness(t, mailer)
	form := url.Values{"team": {h.team.Name}, "email": {h.member.Email}, "language": {"en"}}
	request := httptest.NewRequestWithContext(context.Background(), http.MethodPost, "/login", strings.NewReader(form.Encode()))
	request.Host = "attacker.example"
	request.RemoteAddr = "192.0.2.10:12345"
	request.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	response := httptest.NewRecorder()
	h.handler.ServeHTTP(response, request)
	assert.Equal(t, http.StatusOK, response.Code)
	call := mailer.waitCalls(t, 1)[0]
	parsed, err := url.Parse(call.Link)
	require.NoError(t, err, "parse login link")
	assert.Equal(t, "example.test", parsed.Host)
	assert.NotContains(t, call.Link, "attacker.example")
}

func TestAdminPasswordResetInvalidatesExistingSession(t *testing.T) {
	t.Parallel()
	h := newHarness(t, &fakeMailer{})
	oldCookie := loginAdmin(t, h.handler, h.team.Name, h.password)
	newPassword, err := h.teams.ResetAdminPassword(context.Background(), h.team.Name)
	require.NoError(t, err, "reset admin password")
	response := serve(t, h.handler, http.MethodGet, "/admin", "", []*http.Cookie{oldCookie})
	assert.Equal(t, http.StatusSeeOther, response.Code)
	assert.Equal(t, "/admin/login", response.Header().Get("Location"))
	page := serve(t, h.handler, http.MethodGet, "/admin/login", "", nil)
	loginCookie := findCookie(t, page, "kudoretro_session")
	form := url.Values{"team": {h.team.Name}, "password": {newPassword}, "csrf": {csrfValueFrom(t, page.Body.String())}}
	response = serve(t, h.handler, http.MethodPost, "/admin/login", form.Encode(), []*http.Cookie{loginCookie})
	assert.Equal(t, http.StatusSeeOther, response.Code)
	assert.Equal(t, "/admin", response.Header().Get("Location"))
}

func TestEmailLoginResponseIsGenericAndTokenIsSingleUse(t *testing.T) {
	t.Parallel()
	mailer := &fakeMailer{enabled: true, callCh: make(chan struct{}, 32)}
	h := newHarness(t, mailer)
	known := requestEmailLogin(t, h.handler, h.team.Name, "  ALICE@EXAMPLE.COM  ", "ru")
	unknown := requestEmailLogin(t, h.handler, h.team.Name, "nobody@example.com", "ru")
	assert.Equal(t, http.StatusOK, known.Code)
	assert.Equal(t, http.StatusOK, unknown.Code)
	assert.Equal(t, known.Body.String(), unknown.Body.String())
	require.Contains(t, known.Body.String(), "Если адрес есть в команде, письмо отправлено.", "generic Russian sign-in response was not shown")
	calls := mailer.waitCalls(t, 1)
	call := calls[0]
	assert.Equal(t, "alice@example.com", call.Recipient)
	assert.Equal(t, "ru", call.Language)
	token := tokenFromLink(t, call.Link)
	hash := sha256.Sum256([]byte(token))
	var storedHash string
	require.NoError(t, h.db.QueryRowContext(context.Background(), `SELECT token_hash FROM login_tokens WHERE member_id = ?`, h.member.ID).Scan(&storedHash), "read stored token hash")
	require.Equal(t, hex.EncodeToString(hash[:]), storedHash, "login token was not stored only as its SHA-256 hash")
	var expiresAt string
	require.NoError(t, h.db.QueryRowContext(context.Background(), `SELECT expires_at FROM login_tokens WHERE token_hash = ?`, storedHash).Scan(&expiresAt), "read token expiry")
	expires, err := time.Parse(time.RFC3339Nano, expiresAt)
	require.NoError(t, err, "parse token expiry")
	remaining := time.Until(expires)
	assert.GreaterOrEqual(t, remaining, 14*time.Minute)
	assert.LessOrEqual(t, remaining, 15*time.Minute)

	consumed := serve(t, h.handler, http.MethodGet, "/login/consume/"+token, "", nil)
	assert.Equal(t, http.StatusOK, consumed.Code)
	assert.Contains(t, consumed.Body.String(), `method="post"`)
	var beforeUse sql.NullString
	require.NoError(t, h.db.QueryRowContext(context.Background(), `SELECT used_at FROM login_tokens WHERE token_hash = ?`, storedHash).Scan(&beforeUse), "read used_at after GET")
	require.False(t, beforeUse.Valid, "GET consumed login token")
	consumed = postLoginConsume(t, h.handler, token)
	assert.Equal(t, http.StatusSeeOther, consumed.Code)
	assert.Equal(t, "/team", consumed.Header().Get("Location"))
	participantCookie := findCookie(t, consumed, "kudoretro_session")
	assert.GreaterOrEqual(t, participantCookie.MaxAge, int((89 * 24 * time.Hour).Seconds()))
	page := serve(t, h.handler, http.MethodGet, "/team", "", []*http.Cookie{participantCookie})
	assert.Equal(t, http.StatusOK, page.Code)
	assert.Contains(t, page.Body.String(), "Alice")
	assert.NotContains(t, page.Body.String(), "alice@example.com")
	assert.Equal(t, http.StatusNotFound, postLoginConsume(t, h.handler, token).Code)
	var usedAt sql.NullString
	require.NoError(t, h.db.QueryRowContext(context.Background(), `SELECT used_at FROM login_tokens WHERE token_hash = ?`, storedHash).Scan(&usedAt), "read used_at")
	assert.True(t, usedAt.Valid, "consumed token was not marked used")
}

func TestExpiredAndArchivedLoginTokensAreRejected(t *testing.T) {
	t.Parallel()
	t.Run("expired", func(t *testing.T) {
		t.Parallel()
		mailer := &fakeMailer{enabled: true, callCh: make(chan struct{}, 4)}
		h := newHarness(t, mailer)
		_ = requestEmailLogin(t, h.handler, h.team.Name, h.member.Email, "en")
		token := tokenFromLink(t, mailer.waitCalls(t, 1)[0].Link)
		hash := sha256.Sum256([]byte(token))
		_, err := h.db.ExecContext(context.Background(), `UPDATE login_tokens SET expires_at = ? WHERE token_hash = ?`, time.Now().Add(-time.Minute).UTC().Format(time.RFC3339Nano), hex.EncodeToString(hash[:]))
		require.NoError(t, err, "expire token")
		assert.Equal(t, http.StatusNotFound, postLoginConsume(t, h.handler, token).Code)
	})

	t.Run("archived member", func(t *testing.T) {
		t.Parallel()
		mailer := &fakeMailer{enabled: true, callCh: make(chan struct{}, 4)}
		h := newHarness(t, mailer)
		_ = requestEmailLogin(t, h.handler, h.team.Name, h.member.Email, "en")
		calls := mailer.waitCalls(t, 1)
		usedToken := tokenFromLink(t, calls[0].Link)
		_ = serve(t, h.handler, http.MethodGet, "/login/consume/"+usedToken, "", nil)
		login := postLoginConsume(t, h.handler, usedToken)
		participantCookie := findCookie(t, login, "kudoretro_session")
		_ = requestEmailLogin(t, h.handler, h.team.Name, h.member.Email, "en")
		calls = mailer.waitCalls(t, 2)
		unusedToken := tokenFromLink(t, calls[1].Link)
		require.NoError(t, h.teams.ArchiveMember(context.Background(), h.team.ID, h.member.ID), "archive member")
		assert.Equal(t, http.StatusNotFound, postLoginConsume(t, h.handler, unusedToken).Code)
		assert.Equal(t, http.StatusSeeOther, serve(t, h.handler, http.MethodGet, "/team", "", []*http.Cookie{participantCookie}).Code)
		var email sql.NullString
		var archived sql.NullString
		require.NoError(t, h.db.QueryRowContext(context.Background(), `SELECT email, archived_at FROM team_members WHERE id = ?`, h.member.ID).Scan(&email, &archived), "read archived member")
		assert.False(t, email.Valid)
		assert.True(t, archived.Valid, "archived member lost its archive timestamp")
		var usedAt sql.NullString
		require.NoError(t, h.db.QueryRowContext(context.Background(), `SELECT used_at FROM login_tokens WHERE member_id = ?`, h.member.ID).Scan(&usedAt), "read archived token")
		assert.True(t, usedAt.Valid, "archiving member did not invalidate the unused token")
	})
}

func TestAdminBulkRosterAndManualLoginLink(t *testing.T) {
	t.Parallel()
	h := newHarness(t, &fakeMailer{enabled: true})
	adminCookie := loginAdmin(t, h.handler, h.team.Name, h.password)
	form := url.Values{
		"csrf":    {csrfFrom(t, h.handler, adminCookie)},
		"members": {"Carol <CAROL@EXAMPLE.COM>\ninvalid row\nDuplicate <carol@example.com>\nBob <bob@example.com>"},
	}
	response := serve(t, h.handler, http.MethodPost, "/admin/members", form.Encode(), []*http.Cookie{adminCookie})
	for _, want := range []string{"Добавлено участников: 2", "Строка 2:", "Строка 3:"} {
		assert.Contains(t, response.Body.String(), want)
	}
	var emails string
	require.NoError(t, h.db.QueryRowContext(context.Background(), `SELECT group_concat(email, ',') FROM (SELECT email FROM team_members WHERE team_id = ? ORDER BY email)`, h.team.ID).Scan(&emails), "read normalized emails")
	assert.Equal(t, "alice@example.com,bob@example.com,carol@example.com", emails)
	assert.Contains(t, response.Body.String(), "alice@example.com", "admin roster does not show member email")
	assert.Contains(t, response.Body.String(), "Ссылка входа", "manual login link action is missing when email is enabled")
	assert.Contains(t, response.Body.String(), "Архивировать", "manual login link action is missing when email is enabled")

	var memberID string
	require.NoError(t, h.db.QueryRowContext(context.Background(), `SELECT id FROM team_members WHERE team_id = ? AND email = 'carol@example.com'`, h.team.ID).Scan(&memberID), "find member id")
	confirmation := serve(t, h.handler, http.MethodGet, "/admin/members/"+memberID+"/archive/confirm", "", []*http.Cookie{adminCookie})
	assert.Equal(t, http.StatusOK, confirmation.Code)
	assert.Contains(t, confirmation.Body.String(), "Carol")
	assert.Contains(t, confirmation.Body.String(), "Подтвердить архивирование")
	manualForm := url.Values{"csrf": {csrfFrom(t, h.handler, adminCookie)}}
	manual := serve(t, h.handler, http.MethodPost, "/admin/members/"+memberID+"/login-link", manualForm.Encode(), []*http.Cookie{adminCookie})
	link := adminLinkFromBody(t, manual.Body.String())
	assert.Contains(t, manual.Body.String(), `aria-live="polite"`)
	assert.Contains(t, manual.Body.String(), `data-copy-link`)
	assert.NotContains(t, manual.Body.String(), `onclick=`)
	token := tokenFromLink(t, link)
	assert.Equal(t, http.StatusSeeOther, postLoginConsume(t, h.handler, token).Code)
}

func TestAdminRosterHeadingAndEmptyState(t *testing.T) {
	t.Parallel()
	h := newHarness(t, &fakeMailer{})
	adminCookie := loginAdmin(t, h.handler, h.team.Name, h.password)

	filled := serve(t, h.handler, http.MethodGet, "/admin/members", "", []*http.Cookie{adminCookie})
	require.Equal(t, http.StatusOK, filled.Code)
	assert.Contains(t, filled.Body.String(), `<h1 id="active-roster-title">Активные участники (1)</h1>`)
	assert.Contains(t, filled.Body.String(), `aria-label="Добавить участников"`)
	assert.Contains(t, filled.Body.String(), `title="Добавить участников"`)
	assert.Contains(t, filled.Body.String(), `href="/admin/members/new"`)
	assert.Regexp(t, `(?s)<header class="roster-heading">.*?href="/admin/members/new".*?</header>`, filled.Body.String())
	assert.Equal(t, 1, strings.Count(filled.Body.String(), `href="/admin/members/new"`))

	newMember := serve(t, h.handler, http.MethodGet, "/admin/members/new", "", []*http.Cookie{adminCookie})
	formBody := newMember.Body.String()
	assert.Equal(t, http.StatusOK, newMember.Code)
	require.Contains(t, formBody, `<form id="add-members-form"`)
	require.Contains(t, formBody, `<h1>Добавить участников</h1>`)
	require.Contains(t, formBody, `type="submit">Добавить</button>`)
	assert.Less(t, strings.Index(formBody, `<form id="add-members-form"`), strings.Index(formBody, `<h1>Добавить участников</h1>`))
	assert.Less(t, strings.Index(formBody, `<h1>Добавить участников</h1>`), strings.Index(formBody, `type="submit">Добавить</button>`))

	require.NoError(t, h.teams.ArchiveMember(context.Background(), h.team.ID, h.member.ID))
	empty := serve(t, h.handler, http.MethodGet, "/admin/members", "", []*http.Cookie{adminCookie})
	assert.Contains(t, empty.Body.String(), `<h1 id="active-roster-title">Активные участники (0)</h1>`)
	assert.Contains(t, empty.Body.String(), "Нет активных участников")
	assert.NotContains(t, empty.Body.String(), "Участников ещё нет")
	assert.Contains(t, empty.Body.String(), `aria-label="Добавить участников"`)
	assert.Contains(t, empty.Body.String(), `href="/admin/members/new"`)
	assert.Regexp(t, `(?s)<header class="roster-heading">.*?href="/admin/members/new".*?</header>`, empty.Body.String())
	assert.Equal(t, 1, strings.Count(empty.Body.String(), `href="/admin/members/new"`))
	assert.Contains(t, empty.Body.String(), "Архив (1)")

	newTeam, newTeamPassword := createTeam(t, h.teams, "Empty roster team")
	newTeamAdmin := loginAdmin(t, h.handler, newTeam.Name, newTeamPassword)
	newTeamRoster := serve(t, h.handler, http.MethodGet, "/admin/members", "", []*http.Cookie{newTeamAdmin})
	assert.Contains(t, newTeamRoster.Body.String(), `<h1 id="active-roster-title">Активные участники (0)</h1>`)
	assert.Contains(t, newTeamRoster.Body.String(), "Участников ещё нет")
	assert.NotContains(t, newTeamRoster.Body.String(), "Нет активных участников")
	assert.NotContains(t, newTeamRoster.Body.String(), "Архив (")
	assert.Regexp(t, `(?s)<header class="roster-heading">.*?href="/admin/members/new".*?</header>`, newTeamRoster.Body.String())
	assert.Equal(t, 1, strings.Count(newTeamRoster.Body.String(), `href="/admin/members/new"`))
}

func TestAdminCanEditMembersAndEmailChangeInvalidatesLoginLinks(t *testing.T) {
	t.Parallel()
	mailer := &fakeMailer{enabled: true, callCh: make(chan struct{}, 2)}
	h := newHarness(t, mailer)
	bob, err := h.teams.AddMember(context.Background(), h.team.ID, "Bob", "bob@example.com")
	if err != nil {
		require.NoError(t, err)
	}
	admin := loginAdmin(t, h.handler, h.team.Name, h.password)
	assert.Equal(t, http.StatusOK, requestEmailLogin(t, h.handler, h.team.Name, h.member.Email, "en").Code)
	calls := mailer.waitCalls(t, 1)
	token := tokenFromLink(t, calls[0].Link)
	editPage := serve(t, h.handler, http.MethodGet, "/admin/members/"+string(h.member.ID)+"/edit", "", []*http.Cookie{admin})
	assert.Equal(t, http.StatusOK, editPage.Code)
	assert.Contains(t, editPage.Body.String(), `value="alice@example.com"`)
	form := url.Values{
		"csrf": {csrfFrom(t, h.handler, admin)}, "display_name": {"Alice Updated"}, "email": {" ALICE.NEW@EXAMPLE.COM "},
	}
	updated := serve(t, h.handler, http.MethodPost, "/admin/members/"+string(h.member.ID)+"/edit", form.Encode(), []*http.Cookie{admin})
	assert.Equal(t, http.StatusOK, updated.Code)
	assert.Contains(t, updated.Body.String(), "Изменения участника сохранены")
	var name, email string
	if err := h.db.QueryRowContext(context.Background(), `SELECT display_name, email FROM team_members WHERE id=?`, h.member.ID).Scan(&name, &email); err != nil {
		require.NoError(t, err)
	}
	assert.Equal(t, "Alice Updated", name)
	assert.Equal(t, "alice.new@example.com", email)
	var tokenCount int
	if err := h.db.QueryRowContext(context.Background(), `SELECT count(*) FROM login_tokens WHERE member_id=? AND used_at IS NULL`, h.member.ID).Scan(&tokenCount); err != nil {
		require.NoError(t, err)
	}
	assert.Zero(t, tokenCount)
	assert.Equal(t, http.StatusNotFound, postLoginConsume(t, h.handler, token).Code)
	duplicate := url.Values{
		"csrf": {csrfFrom(t, h.handler, admin)}, "display_name": {"Alice Updated"}, "email": {"alice.new@example.com"},
	}
	assert.Equal(t, http.StatusOK, serve(t, h.handler, http.MethodPost, "/admin/members/"+string(h.member.ID)+"/edit", duplicate.Encode(), []*http.Cookie{admin}).Code)
	conflict := url.Values{
		"csrf": {csrfFrom(t, h.handler, admin)}, "display_name": {"Alice Updated"}, "email": {bob.Email},
	}
	response := serve(t, h.handler, http.MethodPost, "/admin/members/"+string(h.member.ID)+"/edit", conflict.Encode(), []*http.Cookie{admin})
	assert.Equal(t, http.StatusConflict, response.Code)
	assert.Contains(t, response.Body.String(), "Этот email уже используется")
	invalidName := url.Values{"csrf": {csrfFrom(t, h.handler, admin)}, "display_name": {" "}, "email": {"valid@example.com"}}
	response = serve(t, h.handler, http.MethodPost, "/admin/members/"+string(h.member.ID)+"/edit", invalidName.Encode(), []*http.Cookie{admin})
	assert.Equal(t, http.StatusBadRequest, response.Code)
	assert.Contains(t, response.Body.String(), "Имя должно содержать")
	invalidEmail := url.Values{"csrf": {csrfFrom(t, h.handler, admin)}, "display_name": {"Alice"}, "email": {"not-an-email"}}
	response = serve(t, h.handler, http.MethodPost, "/admin/members/"+string(h.member.ID)+"/edit", invalidEmail.Encode(), []*http.Cookie{admin})
	assert.Equal(t, http.StatusBadRequest, response.Code)
	assert.Contains(t, response.Body.String(), "Укажите корректный email")
}

func TestAdminCanRestoreArchivedMemberWithEmail(t *testing.T) {
	t.Parallel()
	h := newHarness(t, &fakeMailer{})
	bob, err := h.teams.AddMember(context.Background(), h.team.ID, "Bob", "bob@example.com")
	if err != nil {
		require.NoError(t, err)
	}
	admin := loginAdmin(t, h.handler, h.team.Name, h.password)
	require.NoError(t, h.teams.ArchiveMember(context.Background(), h.team.ID, h.member.ID), "archive member")
	_, err = h.db.ExecContext(context.Background(), `INSERT INTO login_tokens (token_hash, member_id, expires_at) VALUES (?, ?, ?)`, "unused-before-restore", h.member.ID, time.Now().Add(time.Hour).UTC().Format(time.RFC3339Nano))
	require.NoError(t, err, "insert pending token for restoration check")
	page := serve(t, h.handler, http.MethodGet, "/admin/members/"+string(h.member.ID)+"/restore", "", []*http.Cookie{admin})
	assert.Equal(t, http.StatusOK, page.Code)
	assert.Contains(t, page.Body.String(), "Восстановить участника")
	roster := serve(t, h.handler, http.MethodGet, "/admin/members", "", []*http.Cookie{admin})
	require.Contains(t, roster.Body.String(), `href="/admin/members/`+string(h.member.ID)+`/restore"`, "archived roster row does not offer a restore action")
	conflict := url.Values{
		"csrf": {csrfFrom(t, h.handler, admin)}, "display_name": {"Alice Restored"}, "email": {bob.Email},
	}
	assert.Equal(t, http.StatusConflict, serve(t, h.handler, http.MethodPost, "/admin/members/"+string(h.member.ID)+"/restore", conflict.Encode(), []*http.Cookie{admin}).Code)
	form := url.Values{
		"csrf": {csrfFrom(t, h.handler, admin)}, "display_name": {"Alice Restored"}, "email": {" ALICE.RESTORED@EXAMPLE.COM "},
	}
	response := serve(t, h.handler, http.MethodPost, "/admin/members/"+string(h.member.ID)+"/restore", form.Encode(), []*http.Cookie{admin})
	assert.Equal(t, http.StatusOK, response.Code)
	assert.Contains(t, response.Body.String(), "Участник восстановлен")
	var name, email string
	var archived sql.NullString
	require.NoError(t, h.db.QueryRowContext(context.Background(), `SELECT display_name, email, archived_at FROM team_members WHERE id=?`, h.member.ID).Scan(&name, &email, &archived))
	assert.Equal(t, "Alice Restored", name)
	assert.Equal(t, "alice.restored@example.com", email)
	assert.False(t, archived.Valid)
	var tokenCount int
	require.NoError(t, h.db.QueryRowContext(context.Background(), `SELECT count(*) FROM login_tokens WHERE member_id=? AND used_at IS NULL`, h.member.ID).Scan(&tokenCount))
	assert.Zero(t, tokenCount)
}

func TestLogoutClearsSessionWithoutEditTokenCookies(t *testing.T) {
	t.Parallel()
	h := newHarness(t, &fakeMailer{})
	admin := loginAdmin(t, h.handler, h.team.Name, h.password)
	create := url.Values{"csrf": {csrfFrom(t, h.handler, admin)}, "title": {"Logout"}, "facilitator_member_id": {string(h.member.ID)}}
	created := serve(t, h.handler, http.MethodPost, "/admin/retrospectives", create.Encode(), []*http.Cookie{admin})
	require.Equal(t, http.StatusSeeOther, created.Code, "create retrospective")
	retroID := strings.TrimPrefix(created.Header().Get("Location"), "/retrospectives/")
	participant, csrf := participantSession(t, &h, h.team.ID, h.member.ID)
	var columnID string
	if err := h.db.QueryRowContext(context.Background(), `SELECT id FROM retro_columns WHERE retro_id=? AND kind='regular' LIMIT 1`, retroID).Scan(&columnID); err != nil {
		require.NoError(t, err)
	}
	added := serve(t, h.handler, http.MethodPost, "/retrospectives/"+retroID+"/cards", url.Values{
		"csrf": {csrf}, "column_id": {columnID}, "body": {"Logout card"},
	}.Encode(), []*http.Cookie{participant})
	require.Equal(t, http.StatusSeeOther, added.Code, "add card before logout: %s", added.Body.String())
	assertNoEditTokenCookie(t, added)
	form := url.Values{"csrf": {csrf}}
	response := serve(t, h.handler, http.MethodPost, "/logout", form.Encode(), []*http.Cookie{participant})
	require.Equal(t, http.StatusSeeOther, response.Code)
	require.Equal(t, "/", response.Header().Get("Location"))
	assert.Equal(t, -1, findCookie(t, response, "kudoretro_session").MaxAge)
	assertNoEditTokenCookie(t, response)
}

type harness struct {
	db           *sql.DB
	teams        app.TeamService
	logins       *app.LoginService
	passwordAuth app.PasswordAuthService
	profiles     app.ProfileService
	retros       app.RetroService
	events       *sseadapter.Hub
	team         app.Team
	password     string
	member       app.Member
	handler      http.Handler
	advance      func(time.Duration)
	now          func() time.Time
}

func newTestTeamService(repository app.TeamRepository) app.TeamService {
	return app.NewTeamService(repository, testPasswordHasher{})
}

type testPasswordHasher struct{}

func (testPasswordHasher) Hash(password string) (string, error) {
	salt := make([]byte, 16)
	if _, err := rand.Read(salt); err != nil {
		return "", fmt.Errorf("generate test password salt: %w", err)
	}
	sum := testPasswordDigest(salt, password)
	return "test-sha256$" + hex.EncodeToString(salt) + "$" + hex.EncodeToString(sum[:]), nil
}

func (testPasswordHasher) Verify(encoded, password string) bool {
	parts := strings.Split(encoded, "$")
	if len(parts) != 3 || parts[0] != "test-sha256" {
		return false
	}
	salt, err := hex.DecodeString(parts[1])
	if err != nil || len(salt) != 16 {
		return false
	}
	want, err := hex.DecodeString(parts[2])
	if err != nil || len(want) != sha256.Size {
		return false
	}
	sum := testPasswordDigest(salt, password)
	return hmac.Equal(sum[:], want)
}

func testPasswordDigest(salt []byte, password string) [sha256.Size]byte {
	input := make([]byte, len(salt)+len(password))
	copy(input, salt)
	copy(input[len(salt):], password)
	return sha256.Sum256(input)
}

func createTeam(t *testing.T, teams app.TeamService, name string) (team app.Team, password string) {
	t.Helper()
	returnValue, password, err := teams.CreateTeam(context.Background(), name)
	require.NoError(t, err, "create test team through team service")
	return returnValue, password
}

func newHarness(t *testing.T, mailer app.LoginMailer) harness {
	t.Helper()
	ctx := context.Background()
	db, err := sqlite.Open(ctx, t.TempDir()+"/web.db")
	require.NoError(t, err, "open database")
	t.Cleanup(func() { _ = db.Close() })
	require.NoError(t, sqlite.Migrate(ctx, db), "migrate database")
	repository := sqlite.NewTeamRepository(db)
	teams := newTestTeamService(repository)
	team, password, err := teams.CreateTeam(ctx, "Example Team")
	require.NoError(t, err, "create team through team service")
	member, err := teams.AddMember(ctx, team.ID, "Alice", " Alice@Example.com ")
	require.NoError(t, err, "create member")
	logins := app.NewLoginService(repository, mailer, app.NewLoginRateLimiter())
	loginDone := make(chan error, 1)
	go func() { loginDone <- logins.Run(context.Background()) }()
	profiles := app.NewProfileService(teams, repository, logins, app.NewEmailChangeRateLimiter())
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 4*time.Second)
		defer cancel()
		assert.NoError(t, logins.Stop(ctx), "stop login service")
		assert.NoError(t, <-loginDone, "run login service")
	})
	events := sseadapter.NewHub()
	clockMu := sync.Mutex{}
	clockNow := time.Now()
	now := func() time.Time {
		clockMu.Lock()
		defer clockMu.Unlock()
		return clockNow
	}
	advance := func(d time.Duration) {
		clockMu.Lock()
		defer clockMu.Unlock()
		clockNow = clockNow.Add(d)
	}
	retros := app.NewRetroService(sqlite.NewRetroRepository(db), teams, events, testCookieSecret, app.NewCreationRateLimiter(now))
	passwordAuth := app.NewPasswordAuthService(repository, testPasswordHasher{}, logins, app.NewLoginRateLimiter(), now)
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 4*time.Second)
		defer cancel()
		assert.NoError(t, events.Shutdown(ctx), "shutdown SSE hub")
	})
	handler, err := webadapter.NewHandler(teams, logins, passwordAuth, profiles, app.NewAvatarService(teams, repository), retros, events, testCookieSecret, "http://example.test")
	require.NoError(t, err, "NewHandler")
	return harness{db: db, teams: teams, logins: logins, passwordAuth: passwordAuth, profiles: profiles, retros: retros, events: events, team: team, password: password, member: member, handler: handler, advance: advance, now: now}
}

func requestEmailLogin(t *testing.T, handler http.Handler, team, email, language string) *httptest.ResponseRecorder {
	t.Helper()
	loginPage := httptest.NewRequestWithContext(context.Background(), http.MethodGet, "/login", http.NoBody)
	loginPage.Header.Set("Accept-Language", language)
	loginPageResponse := httptest.NewRecorder()
	handler.ServeHTTP(loginPageResponse, loginPage)
	require.Equal(t, http.StatusOK, loginPageResponse.Code, "login page")
	match := regexp.MustCompile(`name="language" value="([^"]+)"`).FindStringSubmatch(loginPageResponse.Body.String())
	require.Len(t, match, 2, "language field not found on login page")
	form := url.Values{"team": {team}, "email": {email}, "language": {match[1]}}
	return serve(t, handler, http.MethodPost, "/login", form.Encode(), nil)
}

func postLoginConsume(t *testing.T, handler http.Handler, token string) *httptest.ResponseRecorder {
	t.Helper()
	form := url.Values{"token": {token}}
	return serve(t, handler, http.MethodPost, "/login/consume/"+token, form.Encode(), nil)
}

func loginAdmin(t *testing.T, handler http.Handler, team, password string) *http.Cookie {
	t.Helper()
	page := serve(t, handler, http.MethodGet, "/admin/login", "", nil)
	cookie := findCookie(t, page, "kudoretro_session")
	form := url.Values{"team": {team}, "password": {password}, "csrf": {csrfValueFrom(t, page.Body.String())}}
	response := serve(t, handler, http.MethodPost, "/admin/login", form.Encode(), []*http.Cookie{cookie})
	require.Equal(t, http.StatusSeeOther, response.Code, "admin login")
	return findCookie(t, response, "kudoretro_session")
}

func serve(t *testing.T, handler http.Handler, method, target, body string, cookies []*http.Cookie) *httptest.ResponseRecorder {
	return serveWithHeaders(t, handler, method, target, body, cookies, nil)
}

func serveWithHeaders(t *testing.T, handler http.Handler, method, target, body string, cookies []*http.Cookie, headers http.Header) *httptest.ResponseRecorder {
	t.Helper()
	request := httptest.NewRequestWithContext(context.Background(), method, target, strings.NewReader(body))
	request.RemoteAddr = "192.0.2.10:12345"
	if body != "" {
		request.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	}
	for name, values := range headers {
		for _, value := range values {
			request.Header.Add(name, value)
		}
	}
	for _, cookie := range cookies {
		request.AddCookie(cookie)
	}
	response := httptest.NewRecorder()
	handler.ServeHTTP(response, request)
	return response
}

func findCookie(t *testing.T, response *httptest.ResponseRecorder, name string) *http.Cookie {
	t.Helper()
	for _, cookie := range response.Result().Cookies() {
		if cookie.Name == name {
			return cookie
		}
	}
	require.FailNow(t, "response did not set expected cookie")
	return nil
}

func csrfFrom(t *testing.T, handler http.Handler, cookie *http.Cookie) string {
	t.Helper()
	response := serve(t, handler, http.MethodGet, "/admin", "", []*http.Cookie{cookie})
	require.Equal(t, http.StatusOK, response.Code, "admin roster")
	return csrfValueFrom(t, response.Body.String())
}

func csrfValueFrom(t *testing.T, body string) string {
	t.Helper()
	match := regexp.MustCompile(`name="csrf" value="([^"]+)"`).FindStringSubmatch(body)
	require.Len(t, match, 2, "CSRF token not found in form")
	return match[1]
}

func tokenFromLink(t *testing.T, link string) string {
	t.Helper()
	parsed, err := url.Parse(link)
	require.NoError(t, err, "parse login link")
	return path.Base(parsed.Path)
}

func adminLinkFromBody(t *testing.T, body string) string {
	t.Helper()
	match := regexp.MustCompile(`value="(http://example\.test/login/consume/[A-Za-z0-9_-]+)"`).FindStringSubmatch(body)
	require.Len(t, match, 2, "manual login link")
	return match[1]
}

func TestAvatarUploadAuthorizationAndDeletion(t *testing.T) {
	t.Parallel()
	h := newHarness(t, &fakeMailer{})
	participant, csrf := participantSession(t, &h, h.team.ID, h.member.ID)
	imageBytes := testPNG(t)
	upload := func(cookie *http.Cookie, token string) *httptest.ResponseRecorder {
		var body bytes.Buffer
		writer := multipart.NewWriter(&body)
		if err := writer.WriteField("csrf", token); err != nil {
			require.NoError(t, err)
		}
		part, err := writer.CreateFormFile("avatar", "profile.png")
		require.NoError(t, err)
		_, err = part.Write(imageBytes)
		require.NoError(t, err)
		require.NoError(t, writer.Close())
		request := httptest.NewRequestWithContext(context.Background(), http.MethodPost, "/profile/avatar", &body)
		request.Header.Set("Content-Type", writer.FormDataContentType())
		request.AddCookie(cookie)
		response := httptest.NewRecorder()
		h.handler.ServeHTTP(response, request)
		return response
	}
	response := upload(participant, csrf)
	require.Equal(t, http.StatusSeeOther, response.Code, "avatar upload: %s", response.Body.String())
	require.Equal(t, "/profile?message=avatar-updated", response.Header().Get("Location"))
	profile := serve(t, h.handler, http.MethodGet, "/profile", "", []*http.Cookie{participant})
	assert.Contains(t, profile.Body.String(), `aria-label="Удалить фото"`)
	assert.Contains(t, profile.Body.String(), `title="Удалить фото"`)
	assert.Contains(t, profile.Body.String(), `hx-confirm="Удалить фото?"`)
	assert.Contains(t, profile.Body.String(), `class="profile-avatar-picker"`)
	assert.Contains(t, profile.Body.String(), `for="profile-avatar-file"`)
	match := regexp.MustCompile(`/avatars/([^"?]+\.jpg)\?v=(\d+)`).FindStringSubmatch(profile.Body.String())
	require.Len(t, match, 3, "profile renders versioned avatar URL")
	avatarPath := "/avatars/" + match[1] + "?v=" + match[2]
	imageResponse := serve(t, h.handler, http.MethodGet, avatarPath, "", []*http.Cookie{participant})
	require.Equal(t, http.StatusOK, imageResponse.Code)
	assert.Equal(t, "image/jpeg", imageResponse.Header().Get("Content-Type"))
	assert.Equal(t, "nosniff", imageResponse.Header().Get("X-Content-Type-Options"))
	assert.Equal(t, "private, max-age=31536000, immutable", imageResponse.Header().Get("Cache-Control"))
	config, format, err := image.DecodeConfig(bytes.NewReader(imageResponse.Body.Bytes()))
	require.NoError(t, err)
	assert.Equal(t, "jpeg", format)
	assert.Equal(t, image.Point{X: 256, Y: 256}, image.Point{X: config.Width, Y: config.Height})
	assert.Equal(t, http.StatusNotFound, serve(t, h.handler, http.MethodGet, avatarPath, "", nil).Code)
	otherTeam, _ := createTeam(t, h.teams, "Other avatar team")
	otherMember, err := h.teams.AddMember(context.Background(), otherTeam.ID, "Other Person", "other@example.com")
	require.NoError(t, err)
	otherCookie, _ := participantSession(t, &h, otherTeam.ID, otherMember.ID)
	assert.Equal(t, http.StatusNotFound, serve(t, h.handler, http.MethodGet, avatarPath, "", []*http.Cookie{otherCookie}).Code)
	admin := loginAdmin(t, h.handler, h.team.Name, h.password)
	adminDelete := serve(t, h.handler, http.MethodPost, "/admin/members/"+string(h.member.ID)+"/avatar/delete", url.Values{"csrf": {csrfFrom(t, h.handler, admin)}}.Encode(), []*http.Cookie{admin})
	assert.Equal(t, http.StatusSeeOther, adminDelete.Code, "administrator avatar deletion: %s", adminDelete.Body.String())
	assert.Equal(t, http.StatusNotFound, serve(t, h.handler, http.MethodGet, avatarPath, "", []*http.Cookie{participant}).Code)
	assert.Equal(t, http.StatusSeeOther, upload(participant, csrf).Code, "second avatar upload")
	deleteOwnHTMX := serveWithHeaders(t, h.handler, http.MethodPost, "/profile/avatar/delete", url.Values{"csrf": {csrf}}.Encode(), []*http.Cookie{participant}, http.Header{"HX-Request": {"true"}})
	assert.Equal(t, http.StatusNoContent, deleteOwnHTMX.Code)
	assert.Equal(t, "/profile?message=avatar-deleted", deleteOwnHTMX.Header().Get("HX-Redirect"))
	assert.Empty(t, deleteOwnHTMX.Body.String())
	assert.Empty(t, deleteOwnHTMX.Header().Get("Location"))
	deletedProfile := serve(t, h.handler, http.MethodGet, "/profile?message=avatar-deleted", "", []*http.Cookie{participant})
	assert.Contains(t, deletedProfile.Body.String(), "Фото удалено")
	assert.Contains(t, deletedProfile.Body.String(), `class="member-avatar member-avatar--md"`)
	assert.NotContains(t, deletedProfile.Body.String(), "/avatars/")
	assert.NotContains(t, deletedProfile.Body.String(), `aria-label="Удалить фото"`)
	assert.Equal(t, http.StatusSeeOther, upload(participant, csrf).Code, "third avatar upload")
	deleteOwn := serve(t, h.handler, http.MethodPost, "/profile/avatar/delete", url.Values{"csrf": {csrf}}.Encode(), []*http.Cookie{participant})
	assert.Equal(t, http.StatusSeeOther, deleteOwn.Code)
	assert.Equal(t, "/profile?message=avatar-deleted", deleteOwn.Header().Get("Location"))
	assert.Equal(t, http.StatusSeeOther, upload(participant, csrf).Code, "fourth avatar upload")
	require.NoError(t, h.teams.ArchiveMember(context.Background(), h.team.ID, h.member.ID))
	var avatarCount int
	require.NoError(t, h.db.QueryRowContext(context.Background(), `SELECT count(*) FROM member_avatars WHERE team_id=? AND member_id=?`, h.team.ID, h.member.ID).Scan(&avatarCount))
	assert.Zero(t, avatarCount)
}

func TestAvatarUploadInvalidCropKeepsAvatarUnchanged(t *testing.T) {
	t.Parallel()
	h := newHarness(t, &fakeMailer{})
	participant, csrf := participantSession(t, &h, h.team.ID, h.member.ID)
	var body bytes.Buffer
	writer := multipart.NewWriter(&body)
	require.NoError(t, writer.WriteField("csrf", csrf))
	require.NoError(t, writer.WriteField("crop_x", "NaN"))
	require.NoError(t, writer.WriteField("crop_y", "0"))
	require.NoError(t, writer.WriteField("crop_size", "0.5"))
	part, err := writer.CreateFormFile("avatar", "profile.png")
	require.NoError(t, err)
	_, err = part.Write(testPNG(t))
	require.NoError(t, err)
	require.NoError(t, writer.Close())
	request := httptest.NewRequestWithContext(context.Background(), http.MethodPost, "/profile/avatar", &body)
	request.Header.Set("Content-Type", writer.FormDataContentType())
	request.AddCookie(participant)
	response := httptest.NewRecorder()
	h.handler.ServeHTTP(response, request)
	assert.Equal(t, http.StatusBadRequest, response.Code)
	assert.Contains(t, response.Body.String(), "Не удалось применить выбранную область")
	var avatarCount int
	require.NoError(t, h.db.QueryRowContext(context.Background(), `SELECT count(*) FROM member_avatars WHERE team_id=? AND member_id=?`, h.team.ID, h.member.ID).Scan(&avatarCount))
	assert.Zero(t, avatarCount, "invalid crop must not save the image")
}

func TestAvatarUploadTooLargeBodyRendersFieldError(t *testing.T) {
	t.Parallel()
	h := newHarness(t, &fakeMailer{})
	participant, _ := participantSession(t, &h, h.team.ID, h.member.ID)
	var body bytes.Buffer
	writer := multipart.NewWriter(&body)
	part, err := writer.CreateFormFile("avatar", "large.jpg")
	require.NoError(t, err)
	_, err = part.Write(bytes.Repeat([]byte("x"), (25<<20)+1))
	require.NoError(t, err)
	require.NoError(t, writer.Close())
	request := httptest.NewRequestWithContext(context.Background(), http.MethodPost, "/profile/avatar", &body)
	request.Header.Set("Content-Type", writer.FormDataContentType())
	request.AddCookie(participant)
	response := httptest.NewRecorder()
	h.handler.ServeHTTP(response, request)
	assert.Equal(t, http.StatusBadRequest, response.Code)
	assert.Contains(t, response.Body.String(), "Файл слишком большой")
	assert.Contains(t, response.Body.String(), `id="profile-avatar-error"`)
}

func testPNG(t *testing.T) []byte {
	t.Helper()
	imageData := image.NewRGBA(image.Rect(0, 0, 32, 24))
	for y := 0; y < 24; y++ {
		for x := 0; x < 32; x++ {
			imageData.Set(x, y, color.RGBA{R: uint8(x * 7), G: uint8(y * 8), B: 90, A: 255})
		}
	}
	var output bytes.Buffer
	require.NoError(t, png.Encode(&output, imageData))
	return output.Bytes()
}
