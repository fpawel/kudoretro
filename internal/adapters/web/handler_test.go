package web_test

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"fmt"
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
	deadline := time.After(3 * time.Second)
	for len(m.snapshotCalls()) < count {
		select {
		case <-m.callCh:
		case <-deadline:
			require.FailNowf(t, "fake mailer got %d calls, want %d", "", len(m.snapshotCalls()), count)
		}
	}
	return m.snapshotCalls()
}

func (m *fakeMailer) snapshotCalls() []mailCall {
	m.mu.Lock()
	defer m.mu.Unlock()
	return append([]mailCall(nil), m.calls...)
}

const testCookieSecret = "01234567890123456789012345678901"

func TestHandlerServesLandingAndLoginPages(t *testing.T) {
	h := newHarness(t, &fakeMailer{enabled: true})
	response := serve(t, h.handler, http.MethodGet, "/", "", nil)
	if response.Code != http.StatusOK || !strings.Contains(response.Body.String(), "<h1>KudoRetro</h1>") || strings.Contains(response.Body.String(), `class="brand"`) || !strings.Contains(response.Body.String(), `action="/login"`) || !strings.Contains(response.Body.String(), "Получить ссылку для входа") || !strings.Contains(response.Body.String(), `href="/admin/login"`) {
		require.FailNowf(t, "landing page response = %d %q", "", response.Code, response.Body.String())
	}
	login := httptest.NewRequest(http.MethodGet, "/login", nil)
	login.Header.Set("Accept-Language", "en")
	loginResponse := httptest.NewRecorder()
	h.handler.ServeHTTP(loginResponse, login)
	loginBody := loginResponse.Body.String()
	if loginResponse.Code != http.StatusOK || !strings.Contains(loginBody, `name="email"`) || strings.Count(loginBody, `data-theme-toggle`) != 1 || !strings.Contains(loginBody, `/static/theme.js`) || strings.Contains(loginBody, `class="site-brand"`) {
		require.FailNowf(t, "participant login page response = %d %q", "", loginResponse.Code, loginResponse.Body.String())
	}
	if strings.Index(loginBody, `localStorage.getItem("kudoretro-theme")`) > strings.Index(loginBody, `/static/pico.min.css`) {
		require.FailNow(t, "saved theme should be applied before stylesheets load")
	}
	themeScript := serve(t, h.handler, http.MethodGet, "/static/theme.js", "", nil)
	if themeScript.Code != http.StatusOK || !strings.Contains(themeScript.Body.String(), `localStorage.setItem(storageKey, theme)`) {
		require.FailNowf(t, "theme script response = %d %q", "", themeScript.Code, themeScript.Body.String())
	}
	disabled := newHarness(t, &fakeMailer{})
	disabledLogin := httptest.NewRequest(http.MethodGet, "/login", nil)
	disabledLogin.Header.Set("Accept-Language", "en")
	disabledResponse := httptest.NewRecorder()
	disabled.handler.ServeHTTP(disabledResponse, disabledLogin)
	if !strings.Contains(disabledResponse.Body.String(), "Email sign-in is disabled") || strings.Contains(disabledResponse.Body.String(), `name="email"`) {
		require.FailNowf(t, "disabled participant login page response = %d %q", "", disabledResponse.Code, disabledResponse.Body.String())
	}
}

func TestHeaderShowsProfileAndLogoutWithoutDropdown(t *testing.T) {
	h := newHarness(t, &fakeMailer{})
	participant, _ := participantSession(t, h, h.team.ID, h.member.ID)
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
			response := serve(t, h.handler, http.MethodGet, test.path, "", []*http.Cookie{test.cookie})
			body := response.Body.String()
			for _, expected := range []string{
				`<form method="post" action="/logout">`,
				`class="nav-logout-link" type="submit">Выйти</button>`,
				`name="csrf"`,
				`data-theme-toggle`,
			} {
				if !strings.Contains(body, expected) {
					assert.Failf(t, "header is missing %q", "", expected)
				}
			}
			if strings.Contains(body, `details class="dropdown user-menu"`) {
				assert.Fail(t, "user dropdown should not appear in the site header")
			}
			if test.name == "participant" && (!strings.Contains(body, `class="site-user-name" href="/profile" title="Alice"`) || !strings.Contains(body, "Alice</a>")) {
				assert.Fail(t, "participant name should link to the profile")
			}
			if test.name == "admin" && !strings.Contains(body, `<span class="site-user-name">Администратор</span>`) {
				assert.Fail(t, "admin name should be plain text")
			}
		})
	}
}

func TestProfileIsParticipantOnlyAndEmailFormRequiresSMTP(t *testing.T) {
	h := newHarness(t, &fakeMailer{})
	participant, _ := participantSession(t, h, h.team.ID, h.member.ID)
	admin := loginAdmin(t, h.handler, h.team.Name, h.password)
	page := serve(t, h.handler, http.MethodGet, "/profile", "", []*http.Cookie{participant})
	if page.Code != http.StatusOK || !strings.Contains(page.Body.String(), "Профиль") || !strings.Contains(page.Body.String(), `value="Alice"`) || !strings.Contains(page.Body.String(), `value="alice@example.com"`) {
		require.FailNowf(t, "participant profile = %d: %s", "", page.Code, page.Body.String())
	}
	if strings.Contains(page.Body.String(), `action="/profile/email"`) || !strings.Contains(page.Body.String(), "Email меняет администратор команды") || !strings.Contains(page.Body.String(), `action="/profile"`) || !strings.Contains(page.Body.String(), `readonly`) || strings.Count(page.Body.String(), `<form method="post" action="/profile"`) != 1 {
		require.FailNow(t, "email form should be hidden when SMTP is disabled")
	}
	if response := serve(t, h.handler, http.MethodGet, "/profile", "", []*http.Cookie{admin}); response.Code != http.StatusNotFound {
		require.FailNowf(t, "admin profile status = %d, want 404", "", response.Code)
	}
	if response := serve(t, h.handler, http.MethodPost, "/profile", url.Values{"display_name": {"Alice"}}.Encode(), []*http.Cookie{participant}); response.Code != http.StatusForbidden {
		require.FailNowf(t, "profile POST without CSRF status = %d, want 403", "", response.Code)
	}
	if response := serve(t, h.handler, http.MethodPost, "/profile/email/cancel", "", []*http.Cookie{participant}); response.Code != http.StatusForbidden {
		require.FailNowf(t, "profile email cancel without CSRF status = %d, want 403", "", response.Code)
	}
	for _, oldRoute := range []string{"/profile/name", "/profile/email"} {
		if response := serve(t, h.handler, http.MethodPost, oldRoute, "", []*http.Cookie{participant}); response.Code != http.StatusMethodNotAllowed && response.Code != http.StatusNotFound {
			assert.Failf(t, "removed profile route %s status = %d", "", oldRoute, response.Code)
		}
	}
}

func TestProfileNameUpdateValidatesAndKeepsDraftOnError(t *testing.T) {
	h := newHarness(t, &fakeMailer{})
	bob, err := h.teams.AddMember(context.Background(), h.team.ID, "Bob Example", "bob@example.com")
	if err != nil {
		require.NoError(t, err)
	}
	participant, csrf := participantSession(t, h, h.team.ID, h.member.ID)
	update := func(name string) *httptest.ResponseRecorder {
		return serve(t, h.handler, http.MethodPost, "/profile", url.Values{"csrf": {csrf}, "display_name": {name}, "email": {h.member.Email}}.Encode(), []*http.Cookie{participant})
	}
	if response := update("  Алиса Смирнова  "); response.Code != http.StatusSeeOther || response.Header().Get("Location") != "/profile?message=saved" {
		require.FailNowf(t, "valid profile name update = %d, redirect %q", "", response.Code, response.Header().Get("Location"))
	}
	nameNotice := serve(t, h.handler, http.MethodGet, "/profile?message=saved", "", []*http.Cookie{participant})
	if !strings.Contains(nameNotice.Body.String(), "Сохранено") || !strings.Contains(nameNotice.Body.String(), `value="Алиса Смирнова"`) {
		require.FailNowf(t, "profile after name redirect = %d: %s", "", nameNotice.Code, nameNotice.Body.String())
	}
	if response := update(" bOB example "); response.Code != http.StatusConflict || !strings.Contains(response.Body.String(), "Такое имя уже есть в команде") || !strings.Contains(response.Body.String(), `value=" bOB example "`) {
		require.FailNowf(t, "duplicate profile name response = %d: %s", "", response.Code, response.Body.String())
	}
	if response := update(" "); response.Code != http.StatusBadRequest || !strings.Contains(response.Body.String(), "Имя должно содержать") || !strings.Contains(response.Body.String(), `value=" "`) {
		require.FailNowf(t, "invalid profile name response = %d: %s", "", response.Code, response.Body.String())
	}
	board, err := h.retros.Create(context.Background(), h.team.ID, "Name check", h.member.ID)
	if err != nil {
		require.NoError(t, err)
	}
	other, _ := participantSession(t, h, h.team.ID, bob.ID)
	response := serve(t, h.handler, http.MethodGet, "/retrospectives/"+string(board.ID), "", []*http.Cookie{other})
	if response.Code != http.StatusOK || !strings.Contains(response.Body.String(), "Алиса Смирнова") || strings.Contains(response.Body.String(), "Alice") {
		require.FailNowf(t, "updated profile name was not used on the board: %d %s", "", response.Code, response.Body.String())
	}
	fragment := serve(t, h.handler, http.MethodGet, "/retrospectives/"+string(board.ID)+"/fragment", "", []*http.Cookie{other})
	for _, page := range []*httptest.ResponseRecorder{response, fragment} {
		if strings.Contains(page.Body.String(), "alice@example.com") || strings.Contains(page.Body.String(), "bob@example.com") {
			require.FailNowf(t, "participant email appeared on a board page or fragment: %s", "", page.Body.String())
		}
	}
}

func TestProfileFormShowsBothFieldErrorsWithoutSavingEitherField(t *testing.T) {
	mailer := &fakeMailer{enabled: true, callCh: make(chan struct{}, 4)}
	h := newHarness(t, mailer)
	if _, err := h.teams.AddMember(context.Background(), h.team.ID, "Bob Example", "bob@example.com"); err != nil {
		require.NoError(t, err)
	}
	participant, csrf := participantSession(t, h, h.team.ID, h.member.ID)
	form := url.Values{"csrf": {csrf}, "display_name": {" "}, "email": {"bob@example.com"}}
	response := serve(t, h.handler, http.MethodPost, "/profile", form.Encode(), []*http.Cookie{participant})
	body := response.Body.String()
	if response.Code != http.StatusConflict || !strings.Contains(body, "Имя должно содержать от 1 до 100 символов") || !strings.Contains(body, "Этот email уже используется в команде") {
		require.FailNowf(t, "combined profile validation response = %d: %s", "", response.Code, body)
	}
	if strings.Count(body, `aria-invalid="true"`) != 2 || !strings.Contains(body, `value=" "`) || !strings.Contains(body, `value="bob@example.com"`) {
		require.FailNowf(t, "profile field errors or drafts are missing: %s", "", body)
	}
	if strings.Contains(body, `class="feedback feedback--error"`) {
		require.FailNowf(t, "field validation should not be repeated in the page banner: %s", "", body)
	}
	member, err := h.teams.ValidateMemberSession(context.Background(), h.team.ID, h.member.ID)
	require.NoError(t, err)
	assert.Equal(t, "Alice", member.DisplayName)
	assert.Equal(t, "alice@example.com", member.Email)
	assert.Empty(t, mailer.snapshotCalls())
}

func TestProfileEmailChangeRequiresCSRFAndConfirmationPOST(t *testing.T) {
	mailer := &fakeMailer{enabled: true, callCh: make(chan struct{}, 8)}
	h := newHarness(t, mailer)
	bob, err := h.teams.AddMember(context.Background(), h.team.ID, "Bob Example", "bob@example.com")
	if err != nil {
		require.NoError(t, err)
	}
	participant, csrf := participantSession(t, h, h.team.ID, h.member.ID)
	admin := loginAdmin(t, h.handler, h.team.Name, h.password)
	oldLink, err := h.logins.CreateManualLoginLink(context.Background(), h.team.ID, h.member.ID, "http://example.test")
	if err != nil {
		require.NoError(t, err)
	}
	oldToken := tokenFromLink(t, oldLink)
	if response := serve(t, h.handler, http.MethodPost, "/profile", url.Values{"email": {"new@example.com"}}.Encode(), []*http.Cookie{participant}); response.Code != http.StatusForbidden {
		require.FailNowf(t, "email request without CSRF status = %d, want 403", "", response.Code)
	}
	form := url.Values{"csrf": {csrf}, "display_name": {h.member.DisplayName}, "email": {" NEW@EXAMPLE.COM "}}
	response := serve(t, h.handler, http.MethodPost, "/profile", form.Encode(), []*http.Cookie{participant})
	if response.Code != http.StatusSeeOther || response.Header().Get("Location") != "/profile?message=saved-email" {
		require.FailNowf(t, "request profile email change = %d, redirect %q", "", response.Code, response.Header().Get("Location"))
	}
	profileAfterRequest := serve(t, h.handler, http.MethodGet, response.Header().Get("Location"), "", []*http.Cookie{participant})
	if !strings.Contains(profileAfterRequest.Body.String(), "Сохранено. Подтвердите новый email по ссылке из письма") || !strings.Contains(profileAfterRequest.Body.String(), "Ждёт подтверждения: new@example.com") {
		require.FailNowf(t, "profile after email request redirect = %d: %s", "", profileAfterRequest.Code, profileAfterRequest.Body.String())
	}
	calls := mailer.waitCalls(t, 1)
	confirmation := calls[0]
	if confirmation.Kind != "email-change-confirmation" || confirmation.Recipient != "new@example.com" || !strings.HasPrefix(confirmation.Link, "http://example.test/profile/email/confirm/") {
		require.FailNowf(t, "confirmation mail = %+v", "", confirmation)
	}
	token := tokenFromLink(t, confirmation.Link)
	var tokenHash, savedEmail string
	if err := h.db.QueryRow(`SELECT token_hash, new_email FROM email_change_requests WHERE member_id = ?`, h.member.ID).Scan(&tokenHash, &savedEmail); err != nil {
		require.NoError(t, err)
	}
	if tokenHash == token || savedEmail != "new@example.com" {
		require.FailNowf(t, "stored confirmation token or email = %q, %q", "", tokenHash, savedEmail)
	}
	confirmPath := "/profile/email/confirm/" + token
	confirmPage := serve(t, h.handler, http.MethodGet, confirmPath, "", nil)
	if confirmPage.Code != http.StatusOK || !strings.Contains(confirmPage.Body.String(), "Подтвердить новый email?") || !strings.Contains(confirmPage.Body.String(), "new@example.com") {
		require.FailNowf(t, "GET email confirmation = %d: %s", "", confirmPage.Code, confirmPage.Body.String())
	}
	var currentEmail string
	if err := h.db.QueryRow(`SELECT email FROM team_members WHERE id = ?`, h.member.ID).Scan(&currentEmail); err != nil || currentEmail != "alice@example.com" {
		require.FailNowf(t, "GET confirmation changed email to %q, err=%v", "", currentEmail, err)
	}
	csrfCookie := findCookie(t, confirmPage, "kudoretro_email_confirm_csrf")
	confirmCSRF := csrfValueFrom(t, confirmPage.Body.String())
	confirmForm := url.Values{"csrf": {confirmCSRF}, "token": {token}}
	if failed := serve(t, h.handler, http.MethodPost, confirmPath, confirmForm.Encode(), nil); failed.Code != http.StatusForbidden {
		require.FailNowf(t, "confirmation POST without CSRF cookie = %d, want 403", "", failed.Code)
	}
	confirmed := serve(t, h.handler, http.MethodPost, confirmPath, confirmForm.Encode(), []*http.Cookie{csrfCookie, participant})
	if confirmed.Code != http.StatusSeeOther || confirmed.Header().Get("Location") != "/profile?message=email-changed" {
		require.FailNowf(t, "confirm profile email = %d %q", "", confirmed.Code, confirmed.Header().Get("Location"))
	}
	if err := h.db.QueryRow(`SELECT email FROM team_members WHERE id = ?`, h.member.ID).Scan(&currentEmail); err != nil || currentEmail != "new@example.com" {
		require.FailNowf(t, "confirmed email = %q, err=%v", "", currentEmail, err)
	}
	var requests, unusedLoginTokens int
	if err := h.db.QueryRow(`SELECT count(*) FROM email_change_requests WHERE member_id = ?`, h.member.ID).Scan(&requests); err != nil {
		require.NoError(t, err)
	}
	if err := h.db.QueryRow(`SELECT count(*) FROM login_tokens WHERE member_id = ? AND used_at IS NULL`, h.member.ID).Scan(&unusedLoginTokens); err != nil {
		require.NoError(t, err)
	}
	if requests != 0 || unusedLoginTokens != 0 {
		require.FailNowf(t, "requests=%d unused login tokens=%d after confirmation", "", requests, unusedLoginTokens)
	}
	if response := postLoginConsume(t, h.handler, oldToken); response.Code != http.StatusNotFound {
		require.FailNowf(t, "pre-change login link status = %d, want 404", "", response.Code)
	}
	profile := serve(t, h.handler, http.MethodGet, "/profile?message=email-changed", "", []*http.Cookie{participant})
	if !strings.Contains(profile.Body.String(), `value="new@example.com"`) || !strings.Contains(profile.Body.String(), "Email изменён") {
		require.FailNowf(t, "updated profile page = %d: %s", "", profile.Code, profile.Body.String())
	}
	notifications := mailer.waitCalls(t, 2)
	if notifications[1].Kind != "email-changed-notification" || notifications[1].Recipient != "alice@example.com" || notifications[1].NewEmail != "new@example.com" {
		require.FailNowf(t, "old email notification = %+v", "", notifications[1])
	}
	if err := h.logins.RequestEmailLogin(context.Background(), h.team.Name, "new@example.com", "192.0.2.11", "http://example.test", "ru"); err != nil {
		require.NoError(t, err)
	}
	loginCalls := mailer.waitCalls(t, 3)
	newLogin := loginCalls[2]
	if newLogin.Kind != "login" || newLogin.Recipient != "new@example.com" {
		require.FailNowf(t, "login at new email = %+v", "", newLogin)
	}
	newLoginToken := tokenFromLink(t, newLogin.Link)
	if response := postLoginConsume(t, h.handler, newLoginToken); response.Code != http.StatusSeeOther {
		require.FailNowf(t, "new email login token status = %d", "", response.Code)
	}
	if page := serve(t, h.handler, http.MethodGet, "/retrospectives", "", []*http.Cookie{mustParticipantCookie(t, h, bob.ID)}); strings.Contains(page.Body.String(), "new@example.com") || strings.Contains(page.Body.String(), "alice@example.com") {
		require.FailNowf(t, "another participant can see a profile email: %s", "", page.Body.String())
	}
	_ = admin
}

func TestProfileEmailChangeRequestAndCancelUsePostRedirectGet(t *testing.T) {
	mailer := &fakeMailer{enabled: true, callCh: make(chan struct{}, 4)}
	h := newHarness(t, mailer)
	participant, csrf := participantSession(t, h, h.team.ID, h.member.ID)
	requested := serve(t, h.handler, http.MethodPost, "/profile", url.Values{
		"csrf": {csrf}, "display_name": {h.member.DisplayName}, "email": {"next@example.com"},
	}.Encode(), []*http.Cookie{participant})
	if requested.Code != http.StatusSeeOther || requested.Header().Get("Location") != "/profile?message=saved-email" {
		require.FailNowf(t, "email request response = %d, redirect %q", "", requested.Code, requested.Header().Get("Location"))
	}
	mailer.waitCalls(t, 1)
	form := url.Values{"csrf": {csrf}}
	cancelled := serve(t, h.handler, http.MethodPost, "/profile/email/cancel", form.Encode(), []*http.Cookie{participant})
	if cancelled.Code != http.StatusSeeOther || cancelled.Header().Get("Location") != "/profile?message=email-change-cancelled" {
		require.FailNowf(t, "email cancellation response = %d, redirect %q", "", cancelled.Code, cancelled.Header().Get("Location"))
	}
	page := serve(t, h.handler, http.MethodGet, cancelled.Header().Get("Location"), "", []*http.Cookie{participant})
	if !strings.Contains(page.Body.String(), "Запрос смены email отменён") || strings.Contains(page.Body.String(), "Ждёт подтверждения:") {
		require.FailNowf(t, "profile after cancellation redirect = %d: %s", "", page.Code, page.Body.String())
	}
}

func mustParticipantCookie(t *testing.T, h harness, memberID domain.ID) *http.Cookie {
	t.Helper()
	cookie, _ := participantSession(t, h, h.team.ID, memberID)
	return cookie
}

func TestEmailLoginRateLimitIsGeneric(t *testing.T) {
	mailer := &fakeMailer{enabled: true, callCh: make(chan struct{}, 32)}
	h := newHarness(t, mailer)
	var firstBody string
	for i := 0; i < 6; i++ {
		response := requestEmailLogin(t, h.handler, h.team.Name, h.member.Email, "en")
		if response.Code != http.StatusOK {
			require.FailNowf(t, "login request %d status = %d, want 200", "", i+1, response.Code)
		}
		if i == 0 {
			firstBody = response.Body.String()
		} else if response.Body.String() != firstBody {
			require.FailNow(t, "rate-limited login response differs from normal response")
		}
	}
	calls := mailer.waitCalls(t, 5)
	if len(calls) != 5 {
		assert.Failf(t, "email sent %d times, want 5 per-email limit", "", len(calls))
	}
}

func TestEmailLoginRateLimitByIP(t *testing.T) {
	mailer := &fakeMailer{enabled: true}
	h := newHarness(t, mailer)
	for i := 0; i < 30; i++ {
		response := requestEmailLogin(t, h.handler, h.team.Name, fmt.Sprintf("unknown%d@example.com", i), "en")
		if response.Code != http.StatusOK || !strings.Contains(response.Body.String(), "If the address belongs to a team") {
			require.FailNowf(t, "unknown email request %d response = %d %q", "", i+1, response.Code, response.Body.String())
		}
	}
	response := requestEmailLogin(t, h.handler, h.team.Name, h.member.Email, "en")
	if response.Code != http.StatusOK || !strings.Contains(response.Body.String(), "If the address belongs to a team") {
		require.FailNowf(t, "IP-limited response = %d %q", "", response.Code, response.Body.String())
	}
	if len(mailer.snapshotCalls()) != 0 {
		assert.Failf(t, "rate-limited IP triggered %d emails, want 0", "", len(mailer.snapshotCalls()))
	}
}

func TestEmailLoginUsesLanguageFromLoginPage(t *testing.T) {
	mailer := &fakeMailer{enabled: true, callCh: make(chan struct{}, 32)}
	h := newHarness(t, mailer)
	_ = requestEmailLogin(t, h.handler, h.team.Name, h.member.Email, "en")
	calls := mailer.waitCalls(t, 1)
	if len(calls) != 1 || calls[0].Language != "en" {
		require.FailNowf(t, "email language calls = %#v, want English", "", calls)
	}
}

func TestEmailLoginRequestDoesNotWaitForSender(t *testing.T) {
	mailer := &blockingMailer{entered: make(chan struct{}, 1), release: make(chan struct{})}
	h := newHarness(t, mailer)
	form := url.Values{"team": {h.team.Name}, "email": {h.member.Email}, "language": {"en"}}
	response := make(chan *httptest.ResponseRecorder, 1)
	go func() {
		response <- serve(t, h.handler, http.MethodPost, "/login", form.Encode(), nil)
	}()
	select {
	case got := <-response:
		if got.Code != http.StatusOK {
			require.FailNowf(t, "login request status = %d", "", got.Code)
		}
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
	mailer := &fakeMailer{enabled: true, callCh: make(chan struct{}, 2)}
	h := newHarness(t, mailer)
	form := url.Values{"team": {h.team.Name}, "email": {h.member.Email}, "language": {"en"}}
	request := httptest.NewRequest(http.MethodPost, "/login", strings.NewReader(form.Encode()))
	request.Host = "attacker.example"
	request.RemoteAddr = "192.0.2.10:12345"
	request.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	response := httptest.NewRecorder()
	h.handler.ServeHTTP(response, request)
	if response.Code != http.StatusOK {
		require.FailNowf(t, "login request status = %d", "", response.Code)
	}
	call := mailer.waitCalls(t, 1)[0]
	parsed, err := url.Parse(call.Link)
	if err != nil {
		require.FailNowf(t, "parse login link: %v", "", err)
	}
	if parsed.Host != "example.test" || strings.Contains(call.Link, "attacker.example") {
		assert.Failf(t, "login link used request Host header: %q", "", call.Link)
	}
}

func TestAdminPasswordResetInvalidatesExistingSession(t *testing.T) {
	h := newHarness(t, &fakeMailer{})
	oldCookie := loginAdmin(t, h.handler, h.team.Name, h.password)
	newPassword, err := h.teams.ResetAdminPassword(context.Background(), h.team.Name)
	if err != nil {
		require.FailNowf(t, "reset admin password: %v", "", err)
	}
	if response := serve(t, h.handler, http.MethodGet, "/admin", "", []*http.Cookie{oldCookie}); response.Code != http.StatusSeeOther || response.Header().Get("Location") != "/admin/login" {
		assert.Failf(t, "old admin session response = %d, location %q", "", response.Code, response.Header().Get("Location"))
	}
	page := serve(t, h.handler, http.MethodGet, "/admin/login", "", nil)
	loginCookie := findCookie(t, page, "kudoretro_session")
	form := url.Values{"team": {h.team.Name}, "password": {newPassword}, "csrf": {csrfValueFrom(t, page.Body.String())}}
	response := serve(t, h.handler, http.MethodPost, "/admin/login", form.Encode(), []*http.Cookie{loginCookie})
	if response.Code != http.StatusSeeOther || response.Header().Get("Location") != "/admin" {
		assert.Failf(t, "login with reset password = %d, location %q", "", response.Code, response.Header().Get("Location"))
	}
}

func TestEmailLoginResponseIsGenericAndTokenIsSingleUse(t *testing.T) {
	mailer := &fakeMailer{enabled: true, callCh: make(chan struct{}, 32)}
	h := newHarness(t, mailer)
	known := requestEmailLogin(t, h.handler, h.team.Name, "  ALICE@EXAMPLE.COM  ", "ru")
	unknown := requestEmailLogin(t, h.handler, h.team.Name, "nobody@example.com", "ru")
	if known.Code != http.StatusOK || unknown.Code != http.StatusOK || known.Body.String() != unknown.Body.String() {
		require.FailNowf(t, "known and unknown email responses differ: known=%d %q unknown=%d %q", "", known.Code, known.Body.String(), unknown.Code, unknown.Body.String())
	}
	if !strings.Contains(known.Body.String(), "Если адрес есть в команде, письмо отправлено.") {
		require.FailNow(t, "generic Russian sign-in response was not shown")
	}
	calls := mailer.waitCalls(t, 1)
	call := calls[0]
	if call.Recipient != "alice@example.com" || call.Language != "ru" {
		require.FailNowf(t, "mail call = %#v", "", call)
	}
	token := tokenFromLink(t, call.Link)
	hash := sha256.Sum256([]byte(token))
	var storedHash string
	if err := h.db.QueryRow(`SELECT token_hash FROM login_tokens WHERE member_id = ?`, h.member.ID).Scan(&storedHash); err != nil {
		require.FailNowf(t, "read stored token hash: %v", "", err)
	}
	if storedHash != hex.EncodeToString(hash[:]) {
		require.FailNow(t, "login token was not stored only as its SHA-256 hash")
	}
	var expiresAt string
	if err := h.db.QueryRow(`SELECT expires_at FROM login_tokens WHERE token_hash = ?`, storedHash).Scan(&expiresAt); err != nil {
		require.FailNowf(t, "read token expiry: %v", "", err)
	}
	expires, err := time.Parse(time.RFC3339Nano, expiresAt)
	if err != nil {
		require.FailNowf(t, "parse token expiry: %v", "", err)
	}
	if remaining := time.Until(expires); remaining < 14*time.Minute || remaining > 15*time.Minute {
		assert.Failf(t, "token lifetime remaining = %s, want approximately 15 minutes", "", remaining)
	}

	consumed := serve(t, h.handler, http.MethodGet, "/login/consume/"+token, "", nil)
	if consumed.Code != http.StatusOK || !strings.Contains(consumed.Body.String(), `method="post"`) {
		require.FailNowf(t, "GET consume page response = %d %q", "", consumed.Code, consumed.Body.String())
	}
	var beforeUse sql.NullString
	if err := h.db.QueryRow(`SELECT used_at FROM login_tokens WHERE token_hash = ?`, storedHash).Scan(&beforeUse); err != nil {
		require.FailNowf(t, "read used_at after GET: %v", "", err)
	}
	if beforeUse.Valid {
		require.FailNow(t, "GET consumed login token")
	}
	consumed = postLoginConsume(t, h.handler, token)
	if consumed.Code != http.StatusSeeOther || consumed.Header().Get("Location") != "/team" {
		require.FailNowf(t, "consume token response = %d %q", "", consumed.Code, consumed.Header().Get("Location"))
	}
	participantCookie := findCookie(t, consumed, "kudoretro_session")
	if participantCookie.MaxAge < int((89 * 24 * time.Hour).Seconds()) {
		assert.Failf(t, "participant cookie MaxAge = %d, want approximately 90 days", "", participantCookie.MaxAge)
	}
	page := serve(t, h.handler, http.MethodGet, "/team", "", []*http.Cookie{participantCookie})
	if page.Code != http.StatusOK || !strings.Contains(page.Body.String(), "Alice") || strings.Contains(page.Body.String(), "alice@example.com") {
		require.FailNowf(t, "participant page leaks email or failed: %d %s", "", page.Code, page.Body.String())
	}
	if repeat := postLoginConsume(t, h.handler, token); repeat.Code != http.StatusNotFound {
		assert.Failf(t, "second token use status = %d, want %d", "", repeat.Code, http.StatusNotFound)
	}
	var usedAt sql.NullString
	if err := h.db.QueryRow(`SELECT used_at FROM login_tokens WHERE token_hash = ?`, storedHash).Scan(&usedAt); err != nil {
		require.FailNowf(t, "read used_at: %v", "", err)
	}
	if !usedAt.Valid {
		assert.Fail(t, "consumed token was not marked used")
	}
}

func TestExpiredAndArchivedLoginTokensAreRejected(t *testing.T) {
	t.Run("expired", func(t *testing.T) {
		mailer := &fakeMailer{enabled: true, callCh: make(chan struct{}, 4)}
		h := newHarness(t, mailer)
		_ = requestEmailLogin(t, h.handler, h.team.Name, h.member.Email, "en")
		token := tokenFromLink(t, mailer.waitCalls(t, 1)[0].Link)
		hash := sha256.Sum256([]byte(token))
		if _, err := h.db.Exec(`UPDATE login_tokens SET expires_at = ? WHERE token_hash = ?`, time.Now().Add(-time.Minute).UTC().Format(time.RFC3339Nano), hex.EncodeToString(hash[:])); err != nil {
			require.FailNowf(t, "expire token: %v", "", err)
		}
		if response := postLoginConsume(t, h.handler, token); response.Code != http.StatusNotFound {
			assert.Failf(t, "expired token status = %d, want %d", "", response.Code, http.StatusNotFound)
		}
	})

	t.Run("archived member", func(t *testing.T) {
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
		if err := h.teams.ArchiveMember(context.Background(), h.team.ID, h.member.ID); err != nil {
			require.FailNowf(t, "archive member: %v", "", err)
		}
		if response := postLoginConsume(t, h.handler, unusedToken); response.Code != http.StatusNotFound {
			assert.Failf(t, "archived member token status = %d, want %d", "", response.Code, http.StatusNotFound)
		}
		if response := serve(t, h.handler, http.MethodGet, "/team", "", []*http.Cookie{participantCookie}); response.Code != http.StatusUnauthorized {
			assert.Failf(t, "archived member session status = %d, want %d", "", response.Code, http.StatusUnauthorized)
		}
		var email sql.NullString
		var archived sql.NullString
		if err := h.db.QueryRow(`SELECT email, archived_at FROM team_members WHERE id = ?`, h.member.ID).Scan(&email, &archived); err != nil {
			require.FailNowf(t, "read archived member: %v", "", err)
		}
		if email.Valid {
			assert.Failf(t, "archived member email = %q, want NULL", "", email.String)
		}
		if !archived.Valid {
			assert.Fail(t, "archived member lost its archive timestamp")
		}
		var usedAt sql.NullString
		if err := h.db.QueryRow(`SELECT used_at FROM login_tokens WHERE member_id = ?`, h.member.ID).Scan(&usedAt); err != nil {
			require.FailNowf(t, "read archived token: %v", "", err)
		}
		if !usedAt.Valid {
			assert.Fail(t, "archiving member did not invalidate the unused token")
		}
	})
}

func TestAdminBulkRosterAndManualLoginLink(t *testing.T) {
	h := newHarness(t, &fakeMailer{enabled: true})
	adminCookie := loginAdmin(t, h.handler, h.team.Name, h.password)
	form := url.Values{
		"csrf":    {csrfFrom(t, h.handler, adminCookie)},
		"members": {"Carol <CAROL@EXAMPLE.COM>\ninvalid row\nDuplicate <carol@example.com>\nBob <bob@example.com>"},
	}
	response := serve(t, h.handler, http.MethodPost, "/admin/members", form.Encode(), []*http.Cookie{adminCookie})
	for _, want := range []string{"Добавлено участников: 2", "Строка 2:", "Строка 3:"} {
		if !strings.Contains(response.Body.String(), want) {
			assert.Failf(t, "bulk roster response does not contain %q: %s", "", want, response.Body.String())
		}
	}
	var emails string
	if err := h.db.QueryRow(`SELECT group_concat(email, ',') FROM (SELECT email FROM team_members WHERE team_id = ? ORDER BY email)`, h.team.ID).Scan(&emails); err != nil {
		require.FailNowf(t, "read normalized emails: %v", "", err)
	}
	if emails != "alice@example.com,bob@example.com,carol@example.com" {
		assert.Failf(t, "stored emails = %q", "", emails)
	}
	if !strings.Contains(response.Body.String(), "alice@example.com") {
		assert.Fail(t, "admin roster does not show member email")
	}
	if !strings.Contains(response.Body.String(), "Ссылка входа") || !strings.Contains(response.Body.String(), "Архивировать") {
		assert.Fail(t, "manual login link action is missing when email is enabled")
	}

	var memberID string
	if err := h.db.QueryRow(`SELECT id FROM team_members WHERE team_id = ? AND email = 'carol@example.com'`, h.team.ID).Scan(&memberID); err != nil {
		require.FailNowf(t, "find member id: %v", "", err)
	}
	confirmation := serve(t, h.handler, http.MethodGet, "/admin/members/"+memberID+"/archive/confirm", "", []*http.Cookie{adminCookie})
	if confirmation.Code != http.StatusOK || !strings.Contains(confirmation.Body.String(), "Carol") || !strings.Contains(confirmation.Body.String(), "Подтвердить архивирование") {
		require.FailNowf(t, "archive confirmation page = %d: %s", "", confirmation.Code, confirmation.Body.String())
	}
	manualForm := url.Values{"csrf": {csrfFrom(t, h.handler, adminCookie)}}
	manual := serve(t, h.handler, http.MethodPost, "/admin/members/"+memberID+"/login-link", manualForm.Encode(), []*http.Cookie{adminCookie})
	link := adminLinkFromBody(t, manual.Body.String())
	token := tokenFromLink(t, link)
	if joined := postLoginConsume(t, h.handler, token); joined.Code != http.StatusSeeOther {
		assert.Failf(t, "manual login link status = %d, want redirect", "", joined.Code)
	}
}

func TestAdminCanEditMembersAndEmailChangeInvalidatesLoginLinks(t *testing.T) {
	mailer := &fakeMailer{enabled: true, callCh: make(chan struct{}, 2)}
	h := newHarness(t, mailer)
	bob, err := h.teams.AddMember(context.Background(), h.team.ID, "Bob", "bob@example.com")
	if err != nil {
		require.NoError(t, err)
	}
	admin := loginAdmin(t, h.handler, h.team.Name, h.password)
	if response := requestEmailLogin(t, h.handler, h.team.Name, h.member.Email, "en"); response.Code != http.StatusOK {
		require.FailNowf(t, "request login link: %d %s", "", response.Code, response.Body.String())
	}
	calls := mailer.waitCalls(t, 1)
	token := tokenFromLink(t, calls[0].Link)
	editPage := serve(t, h.handler, http.MethodGet, "/admin/members/"+string(h.member.ID)+"/edit", "", []*http.Cookie{admin})
	if editPage.Code != http.StatusOK || !strings.Contains(editPage.Body.String(), `value="alice@example.com"`) {
		require.FailNowf(t, "member edit page = %d: %s", "", editPage.Code, editPage.Body.String())
	}
	form := url.Values{
		"csrf": {csrfFrom(t, h.handler, admin)}, "display_name": {"Alice Updated"}, "email": {" ALICE.NEW@EXAMPLE.COM "},
	}
	updated := serve(t, h.handler, http.MethodPost, "/admin/members/"+string(h.member.ID)+"/edit", form.Encode(), []*http.Cookie{admin})
	if updated.Code != http.StatusOK || !strings.Contains(updated.Body.String(), "Изменения участника сохранены") {
		require.FailNowf(t, "update member = %d: %s", "", updated.Code, updated.Body.String())
	}
	var name, email string
	if err := h.db.QueryRow(`SELECT display_name, email FROM team_members WHERE id=?`, h.member.ID).Scan(&name, &email); err != nil {
		require.NoError(t, err)
	}
	if name != "Alice Updated" || email != "alice.new@example.com" {
		require.FailNowf(t, "updated member = %q <%q>", "", name, email)
	}
	var tokenCount int
	if err := h.db.QueryRow(`SELECT count(*) FROM login_tokens WHERE member_id=? AND used_at IS NULL`, h.member.ID).Scan(&tokenCount); err != nil {
		require.NoError(t, err)
	}
	if tokenCount != 0 {
		require.FailNowf(t, "unused login token count after email change = %d, want 0", "", tokenCount)
	}
	if response := postLoginConsume(t, h.handler, token); response.Code != http.StatusNotFound {
		require.FailNowf(t, "old email login token status = %d, want 404", "", response.Code)
	}
	duplicate := url.Values{
		"csrf": {csrfFrom(t, h.handler, admin)}, "display_name": {"Alice Updated"}, "email": {"alice.new@example.com"},
	}
	if response := serve(t, h.handler, http.MethodPost, "/admin/members/"+string(h.member.ID)+"/edit", duplicate.Encode(), []*http.Cookie{admin}); response.Code != http.StatusOK {
		require.FailNowf(t, "saving unchanged normalized email status = %d, want 200", "", response.Code)
	}
	conflict := url.Values{
		"csrf": {csrfFrom(t, h.handler, admin)}, "display_name": {"Alice Updated"}, "email": {bob.Email},
	}
	if response := serve(t, h.handler, http.MethodPost, "/admin/members/"+string(h.member.ID)+"/edit", conflict.Encode(), []*http.Cookie{admin}); response.Code != http.StatusConflict || !strings.Contains(response.Body.String(), "Этот email уже используется") {
		require.FailNowf(t, "duplicate email update = %d: %s", "", response.Code, response.Body.String())
	}
	invalidName := url.Values{"csrf": {csrfFrom(t, h.handler, admin)}, "display_name": {" "}, "email": {"valid@example.com"}}
	if response := serve(t, h.handler, http.MethodPost, "/admin/members/"+string(h.member.ID)+"/edit", invalidName.Encode(), []*http.Cookie{admin}); response.Code != http.StatusBadRequest || !strings.Contains(response.Body.String(), "Имя должно содержать") {
		require.FailNowf(t, "invalid member name = %d: %s", "", response.Code, response.Body.String())
	}
	invalidEmail := url.Values{"csrf": {csrfFrom(t, h.handler, admin)}, "display_name": {"Alice"}, "email": {"not-an-email"}}
	if response := serve(t, h.handler, http.MethodPost, "/admin/members/"+string(h.member.ID)+"/edit", invalidEmail.Encode(), []*http.Cookie{admin}); response.Code != http.StatusBadRequest || !strings.Contains(response.Body.String(), "Укажите корректный email") {
		require.FailNowf(t, "invalid member email = %d: %s", "", response.Code, response.Body.String())
	}
}

func TestAdminCanRestoreArchivedMemberWithEmail(t *testing.T) {
	h := newHarness(t, &fakeMailer{})
	bob, err := h.teams.AddMember(context.Background(), h.team.ID, "Bob", "bob@example.com")
	if err != nil {
		require.NoError(t, err)
	}
	admin := loginAdmin(t, h.handler, h.team.Name, h.password)
	if err := h.teams.ArchiveMember(context.Background(), h.team.ID, h.member.ID); err != nil {
		require.NoError(t, err)
	}
	if _, err := h.db.Exec(`INSERT INTO login_tokens (token_hash, member_id, expires_at) VALUES (?, ?, ?)`, "unused-before-restore", h.member.ID, time.Now().Add(time.Hour).UTC().Format(time.RFC3339Nano)); err != nil {
		require.FailNowf(t, "insert pending token for restoration check: %v", "", err)
	}
	page := serve(t, h.handler, http.MethodGet, "/admin/members/"+string(h.member.ID)+"/restore", "", []*http.Cookie{admin})
	if page.Code != http.StatusOK || !strings.Contains(page.Body.String(), "Восстановить участника") {
		require.FailNowf(t, "restore page = %d: %s", "", page.Code, page.Body.String())
	}
	roster := serve(t, h.handler, http.MethodGet, "/admin/members", "", []*http.Cookie{admin})
	if !strings.Contains(roster.Body.String(), `href="/admin/members/`+string(h.member.ID)+`/restore"`) {
		require.FailNow(t, "archived roster row does not offer a restore action")
	}
	conflict := url.Values{
		"csrf": {csrfFrom(t, h.handler, admin)}, "display_name": {"Alice Restored"}, "email": {bob.Email},
	}
	if response := serve(t, h.handler, http.MethodPost, "/admin/members/"+string(h.member.ID)+"/restore", conflict.Encode(), []*http.Cookie{admin}); response.Code != http.StatusConflict {
		require.FailNowf(t, "restore with duplicate email = %d: %s", "", response.Code, response.Body.String())
	}
	form := url.Values{
		"csrf": {csrfFrom(t, h.handler, admin)}, "display_name": {"Alice Restored"}, "email": {" ALICE.RESTORED@EXAMPLE.COM "},
	}
	response := serve(t, h.handler, http.MethodPost, "/admin/members/"+string(h.member.ID)+"/restore", form.Encode(), []*http.Cookie{admin})
	if response.Code != http.StatusOK || !strings.Contains(response.Body.String(), "Участник восстановлен") {
		require.FailNowf(t, "restore member = %d: %s", "", response.Code, response.Body.String())
	}
	var name, email string
	var archived sql.NullString
	if err := h.db.QueryRow(`SELECT display_name, email, archived_at FROM team_members WHERE id=?`, h.member.ID).Scan(&name, &email, &archived); err != nil {
		require.NoError(t, err)
	}
	if name != "Alice Restored" || email != "alice.restored@example.com" || archived.Valid {
		require.FailNowf(t, "restored member = %q <%q>, archived_at=%v", "", name, email, archived)
	}
	var tokenCount int
	if err := h.db.QueryRow(`SELECT count(*) FROM login_tokens WHERE member_id=? AND used_at IS NULL`, h.member.ID).Scan(&tokenCount); err != nil {
		require.NoError(t, err)
	}
	if tokenCount != 0 {
		require.FailNowf(t, "unused login token count after restore = %d, want 0", "", tokenCount)
	}
}

func TestLogoutClearsSessionWithoutEditTokenCookies(t *testing.T) {
	h := newHarness(t, &fakeMailer{})
	admin := loginAdmin(t, h.handler, h.team.Name, h.password)
	create := url.Values{"csrf": {csrfFrom(t, h.handler, admin)}, "title": {"Logout"}, "facilitator_member_id": {string(h.member.ID)}}
	created := serve(t, h.handler, http.MethodPost, "/admin/retrospectives", create.Encode(), []*http.Cookie{admin})
	if created.Code != http.StatusSeeOther {
		require.FailNowf(t, "create retrospective status = %d", "", created.Code)
	}
	retroID := strings.TrimPrefix(created.Header().Get("Location"), "/retrospectives/")
	participant, csrf := participantSession(t, h, h.team.ID, h.member.ID)
	var columnID string
	if err := h.db.QueryRow(`SELECT id FROM retro_columns WHERE retro_id=? AND kind='regular' LIMIT 1`, retroID).Scan(&columnID); err != nil {
		require.NoError(t, err)
	}
	added := serve(t, h.handler, http.MethodPost, "/retrospectives/"+retroID+"/cards", url.Values{
		"csrf": {csrf}, "column_id": {columnID}, "body": {"Logout card"},
	}.Encode(), []*http.Cookie{participant})
	if added.Code != http.StatusSeeOther {
		require.FailNowf(t, "add card before logout: %d %s", "", added.Code, added.Body.String())
	}
	assertNoEditTokenCookie(t, added)
	form := url.Values{"csrf": {csrf}}
	response := serve(t, h.handler, http.MethodPost, "/logout", form.Encode(), []*http.Cookie{participant})
	if response.Code != http.StatusSeeOther || response.Header().Get("Location") != "/" {
		require.FailNowf(t, "logout response = %d, location %q", "", response.Code, response.Header().Get("Location"))
	}
	if cookie := findCookie(t, response, "kudoretro_session"); cookie.MaxAge != -1 {
		assert.Failf(t, "session cookie MaxAge = %d, want -1", "", cookie.MaxAge)
	}
	assertNoEditTokenCookie(t, response)
}

type harness struct {
	db       *sql.DB
	teams    *app.TeamService
	logins   *app.LoginService
	profiles *app.ProfileService
	retros   *app.RetroService
	events   *sseadapter.Hub
	team     app.Team
	password string
	member   app.Member
	handler  http.Handler
	advance  func(time.Duration)
	now      func() time.Time
}

func newHarness(t *testing.T, mailer app.LoginMailer) harness {
	t.Helper()
	ctx := context.Background()
	db, err := sqlite.Open(ctx, t.TempDir()+"/web.db")
	if err != nil {
		require.FailNowf(t, "open database: %v", "", err)
	}
	t.Cleanup(func() { _ = db.Close() })
	if err := sqlite.Migrate(ctx, db); err != nil {
		require.FailNowf(t, "migrate database: %v", "", err)
	}
	repository := sqlite.NewTeamRepository(db)
	teams := app.NewTeamService(repository)
	team, password, err := teams.CreateTeam(ctx, "Example Team")
	if err != nil {
		require.FailNowf(t, "create team: %v", "", err)
	}
	member, err := teams.AddMember(ctx, team.ID, "Alice", " Alice@Example.com ")
	if err != nil {
		require.FailNowf(t, "create member: %v", "", err)
	}
	logins := app.NewLoginService(repository, mailer, app.NewLoginRateLimiter())
	profiles := app.NewProfileService(teams, repository, logins, app.NewEmailChangeRateLimiter())
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 4*time.Second)
		defer cancel()
		if err := logins.Shutdown(ctx); err != nil {
			assert.Failf(t, "shutdown login service: %v", "", err)
		}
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
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 4*time.Second)
		defer cancel()
		if err := events.Shutdown(ctx); err != nil {
			assert.Failf(t, "shutdown SSE hub: %v", "", err)
		}
	})
	handler, err := webadapter.NewHandler(teams, logins, profiles, retros, events, testCookieSecret, "http://example.test")
	if err != nil {
		require.FailNowf(t, "NewHandler() error = %v", "", err)
	}
	return harness{db: db, teams: teams, logins: logins, profiles: profiles, retros: retros, events: events, team: team, password: password, member: member, handler: handler, advance: advance, now: now}
}

func requestEmailLogin(t *testing.T, handler http.Handler, team, email, language string) *httptest.ResponseRecorder {
	t.Helper()
	loginPage := httptest.NewRequest(http.MethodGet, "/login", nil)
	loginPage.Header.Set("Accept-Language", language)
	loginPageResponse := httptest.NewRecorder()
	handler.ServeHTTP(loginPageResponse, loginPage)
	if loginPageResponse.Code != http.StatusOK {
		require.FailNowf(t, "login page status = %d", "", loginPageResponse.Code)
	}
	match := regexp.MustCompile(`name="language" value="([^"]+)"`).FindStringSubmatch(loginPageResponse.Body.String())
	if len(match) != 2 {
		require.FailNow(t, "language field not found on login page")
	}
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
	if response.Code != http.StatusSeeOther {
		require.FailNowf(t, "admin login status = %d, want redirect", "", response.Code)
	}
	return findCookie(t, response, "kudoretro_session")
}

func serve(t *testing.T, handler http.Handler, method, target, body string, cookies []*http.Cookie) *httptest.ResponseRecorder {
	return serveWithHeaders(t, handler, method, target, body, cookies, nil)
}

func serveWithHeaders(t *testing.T, handler http.Handler, method, target, body string, cookies []*http.Cookie, headers http.Header) *httptest.ResponseRecorder {
	t.Helper()
	request := httptest.NewRequest(method, target, strings.NewReader(body))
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
	require.FailNowf(t, "response did not set cookie %q", "", name)
	return nil
}

func csrfFrom(t *testing.T, handler http.Handler, cookie *http.Cookie) string {
	t.Helper()
	response := serve(t, handler, http.MethodGet, "/admin", "", []*http.Cookie{cookie})
	if response.Code != http.StatusOK {
		require.FailNowf(t, "admin roster status = %d", "", response.Code)
	}
	return csrfValueFrom(t, response.Body.String())
}

func csrfValueFrom(t *testing.T, body string) string {
	t.Helper()
	match := regexp.MustCompile(`name="csrf" value="([^"]+)"`).FindStringSubmatch(body)
	if len(match) != 2 {
		require.FailNow(t, "CSRF token not found in form")
	}
	return match[1]
}

func tokenFromLink(t *testing.T, link string) string {
	t.Helper()
	parsed, err := url.Parse(link)
	if err != nil {
		require.FailNowf(t, "parse login link: %v", "", err)
	}
	return path.Base(parsed.Path)
}

func adminLinkFromBody(t *testing.T, body string) string {
	t.Helper()
	match := regexp.MustCompile(`value="(http://example\.test/login/consume/[A-Za-z0-9_-]+)"`).FindStringSubmatch(body)
	if len(match) != 2 {
		require.FailNowf(t, "manual login link not found: %s", "", body)
	}
	return match[1]
}
