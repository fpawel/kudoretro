package web_test

import (
	"bytes"
	"context"
	"crypto/aes"
	"crypto/cipher"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"database/sql"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"image"
	"image/color"
	"image/png"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"net/url"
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
	"github.com/fpawel/kudoretro/internal/i18n"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

type mailCall struct {
	Kind      string
	Recipient string
	Link      string
	NewEmail  string
	Code      string
	Language  string
}

type fakeMailer struct {
	mu      sync.Mutex
	enabled bool
	calls   []mailCall
	callCh  chan struct{}
}

func (m *fakeMailer) Enabled() bool { return m.enabled }

func (m *fakeMailer) EnqueueCredentialCode(_ context.Context, _ domain.ID, recipient, link, code string, purpose app.CredentialPurpose, language string) error {
	m.mu.Lock()
	m.calls = append(m.calls, mailCall{Kind: string(purpose), Recipient: recipient, Link: link, Code: code, Language: language})
	m.mu.Unlock()
	if m.callCh != nil {
		m.callCh <- struct{}{}
	}
	return nil
}

func (m *fakeMailer) EnqueueEmailChange(_ context.Context, _ domain.ID, newEmail, link, language string) error {
	m.mu.Lock()
	m.calls = append(m.calls, mailCall{Kind: "email-change", Recipient: newEmail, Link: link, NewEmail: newEmail, Language: language})
	m.mu.Unlock()
	return nil
}

func (m *fakeMailer) EnqueueEmailChangedNotice(_ context.Context, _ domain.ID, oldEmail, newEmail, language string) error {
	m.mu.Lock()
	m.calls = append(m.calls, mailCall{Kind: "email-changed-notice", Recipient: oldEmail, NewEmail: newEmail, Language: language})
	m.mu.Unlock()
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

func TestSessionCookieIsEncryptedAndRejectsTampering(t *testing.T) {
	t.Parallel()
	h := newHarness(t, &fakeMailer{})
	cookie := loginPassword(t, h.handler, h.member.Email, h.memberPassword)
	sealed, err := base64.RawURLEncoding.DecodeString(cookie.Value)
	require.NoError(t, err)
	assert.NotContains(t, string(sealed), `"r":"participant"`)
	assert.NotContains(t, string(sealed), h.member.Email)
	personalKey := personalKeyForTest(t, &h, h.member.ID)
	assert.False(t, bytes.Contains(sealed, personalKey[:]), "personal key must not appear in plaintext in the cookie")

	loginPage := serve(t, h.handler, http.MethodGet, "/login", "", nil)
	require.Equal(t, http.StatusOK, loginPage.Code)
	loginCookies := loginPage.Result().Cookies()
	require.NotEmpty(t, loginCookies)
	loginSealed, err := base64.RawURLEncoding.DecodeString(loginCookies[0].Value)
	require.NoError(t, err)
	mac := hmac.New(sha256.New, []byte(testCookieSecret))
	_, err = mac.Write([]byte("kudoretro/session-cookie/aes-256-gcm/v1"))
	require.NoError(t, err)
	block, err := aes.NewCipher(mac.Sum(nil))
	require.NoError(t, err)
	aead, err := cipher.NewGCM(block)
	require.NoError(t, err)
	loginPayload, err := aead.Open(nil, loginSealed[:aead.NonceSize()], loginSealed[aead.NonceSize():], []byte("kudoretro_session"))
	require.NoError(t, err)
	var loginSession map[string]json.RawMessage
	require.NoError(t, json.Unmarshal(loginPayload, &loginSession))
	assert.NotContains(t, loginSession, "k", "temporary login sessions must not contain a personal key")

	replacement := byte('A')
	if cookie.Value[len(cookie.Value)/2] == replacement {
		replacement = 'B'
	}
	tampered := &http.Cookie{
		Name: cookie.Name, Value: cookie.Value[:len(cookie.Value)/2] + string(replacement) + cookie.Value[len(cookie.Value)/2+1:],
		Path: "/", HttpOnly: true, Secure: true, SameSite: http.SameSiteLaxMode,
	}
	response := serve(t, h.handler, http.MethodGet, "/team", "", []*http.Cookie{tampered})
	assert.Equal(t, http.StatusSeeOther, response.Code)
	assert.Equal(t, "/login", response.Header().Get("Location"))
}

func TestHintBearingPagesRender(t *testing.T) {
	t.Parallel()
	h := newHarness(t, nil)
	ctx := context.Background()
	retro, err := h.retros.Create(ctx, h.team.ID, "Hint page rendering", h.admin.ID)
	require.NoError(t, err)
	admin := loginAdmin(t, h.handler, h.adminPassword)

	for _, path := range []string{"/login", "/privacy", "/activate", "/password/recover"} {
		response := serve(t, h.handler, http.MethodGet, path, "", nil)
		require.Equal(t, http.StatusOK, response.Code, "%s: %s", path, response.Body.String())
	}
	for _, path := range []string{
		"/retrospectives", "/action-items", "/profile", "/admin/members", "/admin/members/new", "/admin/members/" + string(h.member.ID),
		"/admin/members/" + string(h.member.ID) + "/archive/confirm",
		"/admin/members/" + string(h.member.ID) + "/archive/confirm",
		"/retrospectives/" + string(retro.ID),
	} {
		response := serve(t, h.handler, http.MethodGet, path, "", []*http.Cookie{admin})
		require.Equal(t, http.StatusOK, response.Code, "%s: %s", path, response.Body.String())
	}
	newPage := serve(t, h.handler, http.MethodGet, "/retrospectives/new?after="+string(retro.ID), "", []*http.Cookie{admin})
	require.Equal(t, http.StatusSeeOther, newPage.Code)
	assert.Equal(t, "/retrospectives/"+string(retro.ID), newPage.Header().Get("Location"))
}

func TestPrivacyPageExplainsServiceOperatorLimit(t *testing.T) {
	t.Parallel()
	h := newHarness(t, &fakeMailer{})
	for _, testCase := range []struct {
		cookies  []*http.Cookie
		backHref string
	}{
		{backHref: "/login"},
		{cookies: []*http.Cookie{loginPassword(t, h.handler, h.member.Email, h.memberPassword)}, backHref: "/retrospectives"},
	} {
		privacy := serve(t, h.handler, http.MethodGet, "/privacy", "", testCase.cookies)
		require.Equal(t, http.StatusOK, privacy.Code)
		body := privacy.Body.String()
		assert.Contains(t, body, "Границы анонимности")
		assert.Contains(t, body, "Чтение базы, резервных копий и логов задним числом не раскрывает авторов карточек и kudos")
		assert.Contains(t, body, "после завершения раунда голоса и реакции остаются только в виде сумм")
		assert.Contains(t, body, "ADR 0002")
		assert.Contains(t, body, "root-доступом к серверу")
		assert.Contains(t, body, "подменить приложение или JavaScript")
		assert.Contains(t, body, "читать память процесса, перехватить пароль при входе и получить личный ключ")
		assert.Contains(t, body, "Хэш или номер сборки, который показывает сервер, ничего не доказывает")
		assert.Contains(t, body, "сервер должна держать сама команда")
		assert.Contains(t, body, `href="`+testCase.backHref+`">← Назад</a>`)
		assert.Contains(t, body, `class="privacy-nav-link"`)
		assert.Contains(t, body, `href="/privacy"`)
		assert.Contains(t, body, `aria-current="page"`)
		assert.NotContains(t, body, `<footer`)
	}
	login := serve(t, h.handler, http.MethodGet, "/login", "", nil)
	assert.Contains(t, login.Body.String(), `class="privacy-nav-link"`)
	assert.NotContains(t, login.Body.String(), `<footer`)
	assert.Equal(t, 1, strings.Count(login.Body.String(), `href="/privacy"`), "privacy should have one header link on login")
	for _, path := range []string{"/activate", "/password/recover"} {
		page := serve(t, h.handler, http.MethodGet, path, "", nil)
		require.Equal(t, http.StatusOK, page.Code, path)
		assert.Contains(t, page.Body.String(), `class="privacy-nav-link"`, path)
		assert.NotContains(t, page.Body.String(), `<footer`, path)
	}
}

func TestEnglishGuestPagesUseSelectedLanguage(t *testing.T) {
	t.Parallel()
	h := newHarness(t, &fakeMailer{})
	for _, path := range []string{"/", "/login", "/activate", "/password/recover", "/privacy"} {
		recorder := serveWithHeaders(t, h.handler, http.MethodGet, path, "", []*http.Cookie{{Name: "kudoretro_language", Value: "en", Path: "/", HttpOnly: true, Secure: true, SameSite: http.SameSiteLaxMode}}, http.Header{"Accept-Language": []string{"ru-RU,ru;q=0.9"}})
		require.Equal(t, http.StatusOK, recorder.Code, path)
		assert.Contains(t, recorder.Body.String(), `<html lang="en">`, path)
		if matches := regexp.MustCompile(`[А-Яа-яЁё][А-Яа-яЁё0-9 ·:,.!?«»()<>/&-]*`).FindAllString(recorder.Body.String(), -1); len(matches) > 0 {
			unique := map[string]bool{}
			var filtered []string
			for _, match := range matches {
				if !unique[match] {
					unique[match] = true
					filtered = append(filtered, match)
				}
			}
			t.Logf("English page %s remaining Russian snippets: %q", path, filtered)
			assert.Empty(t, filtered, "English page %s contains Russian text: %v", path, filtered)
		}
	}
	ctx := context.Background()
	otherTeam, err := h.teams.CreateTeam(ctx, "Other Team")
	require.NoError(t, err)
	_, err = h.teams.AddMember(ctx, otherTeam.ID, "Other Administrator", h.admin.Email)
	require.NoError(t, err)
	selectionCookie := loginPassword(t, h.handler, h.admin.Email, h.adminPassword)
	teamsPage := serveWithHeaders(t, h.handler, http.MethodGet, "/teams", "", []*http.Cookie{selectionCookie, {Name: "kudoretro_language", Value: "en", Path: "/", HttpOnly: true, Secure: true, SameSite: http.SameSiteLaxMode}}, http.Header{"Accept-Language": []string{"ru"}})
	require.Equal(t, http.StatusOK, teamsPage.Code)
	assert.Contains(t, teamsPage.Body.String(), `<html lang="en">`)
	assert.Contains(t, teamsPage.Body.String(), "Choose a team")
	selectedTeam := serve(t, h.handler, http.MethodPost, "/teams/select", url.Values{
		"csrf":      {csrfValueFrom(t, teamsPage.Body.String())},
		"member_id": {string(h.admin.ID)},
	}.Encode(), []*http.Cookie{selectionCookie, {Name: "kudoretro_language", Value: "en", Path: "/", HttpOnly: true, Secure: true, SameSite: http.SameSiteLaxMode}})
	require.Equal(t, http.StatusSeeOther, selectedTeam.Code)
	memberCookie := findCookie(t, selectedTeam)

	retro, err := h.retros.Create(ctx, h.team.ID, "Release retrospective", h.admin.ID)
	require.NoError(t, err)
	retroIDs := []domain.ID{retro.ID}
	board, err := h.retros.Board(ctx, h.team.ID, retro.ID)
	require.NoError(t, err)
	_, err = h.retros.AddCard(ctx, app.PersonalKey{}, h.admin.ID, retro.ID, board.Columns[0].ID, "Test card")
	require.NoError(t, err)
	phasePages := map[string]string{}
	readBoard := func() string {
		page := serveWithHeaders(t, h.handler, http.MethodGet, "/retrospectives/"+string(retro.ID), "", []*http.Cookie{memberCookie, {Name: "kudoretro_language", Value: "en", Path: "/", HttpOnly: true, Secure: true, SameSite: http.SameSiteLaxMode}}, http.Header{"Accept-Language": []string{"ru"}})
		require.Equal(t, http.StatusOK, page.Code)
		return page.Body.String()
	}
	phasePages["collect"] = readBoard()
	require.NoError(t, h.retros.Reveal(ctx, h.team.ID, retro.ID))
	phasePages["grouping"] = readBoard()
	require.NoError(t, h.retros.StartVoting(ctx, h.team.ID, retro.ID, 3))
	phasePages["voting"] = readBoard()
	require.NoError(t, h.retros.FinishVoting(ctx, h.team.ID, retro.ID))
	phasePages["discussion"] = readBoard()
	require.NoError(t, h.retros.FinishDiscussion(ctx, h.team.ID, retro.ID))
	phasePages["results"] = readBoard()
	paths := []string{
		"/retrospectives", "/retrospectives/new", "/admin/members", "/admin/members/new",
		"/admin/members/" + string(h.member.ID) + "/archive/confirm", "/profile", "/action-items", "/privacy",
	}
	for _, path := range paths {
		cookies := []*http.Cookie{memberCookie, {Name: "kudoretro_language", Value: "en", Path: "/", HttpOnly: true, Secure: true, SameSite: http.SameSiteLaxMode}}
		recorder := serve(t, h.handler, http.MethodGet, path, "", cookies)
		require.Equal(t, http.StatusOK, recorder.Code, path)
		assert.Contains(t, recorder.Body.String(), `<html lang="en">`, path)
		matches := regexp.MustCompile(`[А-Яа-яЁё][А-Яа-яЁё0-9 ·:,.!?«»()<>/&-]*`).FindAllString(recorder.Body.String(), -1)
		unique := map[string]bool{}
		var filtered []string
		for _, match := range matches {
			if !unique[match] {
				unique[match] = true
				filtered = append(filtered, match)
			}
		}
		t.Logf("English page %s remaining Russian snippets: %q", path, filtered)
		assert.Empty(t, filtered, "English page %s contains Russian text", path)
	}
	for _, retroID := range retroIDs {
		recorder := serve(t, h.handler, http.MethodGet, "/retrospectives/"+string(retroID), "", []*http.Cookie{memberCookie, {Name: "kudoretro_language", Value: "en", Path: "/", HttpOnly: true, Secure: true, SameSite: http.SameSiteLaxMode}})
		require.Equal(t, http.StatusOK, recorder.Code, retroID)
		assert.Contains(t, recorder.Body.String(), `<html lang="en">`, retroID)
		assert.NotRegexp(t, `[А-Яа-яЁё]`, recorder.Body.String(), retroID)
	}
	for phase, body := range phasePages {
		assert.NotRegexp(t, `[А-Яа-яЁё]`, body, "English %s board contains Russian UI text", phase)
	}
	invalidEmailConfirmation := serveWithHeaders(t, h.handler, http.MethodGet, "/profile/email/confirm?token=invalid", "", []*http.Cookie{memberCookie, {Name: "kudoretro_language", Value: "en", Path: "/", HttpOnly: true, Secure: true, SameSite: http.SameSiteLaxMode}}, http.Header{"Accept-Language": []string{"ru"}})
	assert.Equal(t, http.StatusBadRequest, invalidEmailConfirmation.Code)
	assert.Contains(t, invalidEmailConfirmation.Body.String(), `<html lang="en">`)
	assert.Contains(t, invalidEmailConfirmation.Body.String(), "This link is invalid")
	for _, retroID := range retroIDs {
		for _, suffix := range []string{"", "/fragment"} {
			recorder := serveWithHeaders(t, h.handler, http.MethodGet, "/retrospectives/"+string(retroID)+suffix, "", []*http.Cookie{memberCookie, {Name: "kudoretro_language", Value: "en", Path: "/", HttpOnly: true, Secure: true, SameSite: http.SameSiteLaxMode}}, http.Header{"Accept-Language": []string{"ru"}})
			require.Equal(t, http.StatusOK, recorder.Code)
			matches := regexp.MustCompile(`[А-Яа-яЁё]`).FindAllString(recorder.Body.String(), -1)
			assert.Empty(t, matches, "English board %s contains Russian UI text", retroID)
		}
	}
	csrf := csrfFrom(t, h.handler, memberCookie)
	selected := serve(t, h.handler, http.MethodPost, "/language", url.Values{"csrf": {csrf}, "language": {"en"}}.Encode(), []*http.Cookie{memberCookie})
	require.Equal(t, http.StatusSeeOther, selected.Code)
	var accountLanguage string
	require.NoError(t, h.db.QueryRowContext(ctx, `SELECT language FROM accounts WHERE id=?`, h.admin.AccountID).Scan(&accountLanguage))
	assert.Equal(t, "en", accountLanguage)
	var updatedSessionCookie *http.Cookie
	for _, cookie := range selected.Result().Cookies() {
		if cookie.Name == "kudoretro_session" {
			updatedSessionCookie = cookie
		}
	}
	require.NotNil(t, updatedSessionCookie)
	withoutLanguageCookie := serveWithHeaders(t, h.handler, http.MethodGet, "/privacy", "", []*http.Cookie{updatedSessionCookie}, http.Header{"Accept-Language": []string{"ru-RU,ru;q=0.9"}})
	assert.Contains(t, withoutLanguageCookie.Body.String(), `<html lang="en">`, "account language should be used when the preference cookie is absent")
}

func TestEnglishInterfacePreservesRussianRetroAndEntryTitles(t *testing.T) {
	t.Parallel()
	h := newHarness(t, &fakeMailer{})
	ctx := context.Background()
	retro, err := h.retros.Create(ctx, h.team.ID, "Договорённости Q4", h.admin.ID)
	require.NoError(t, err)
	board, err := h.retros.Board(ctx, h.team.ID, retro.ID)
	require.NoError(t, err)
	var columnID domain.ID
	for _, column := range board.Columns {
		if column.Kind == domain.ColumnRegular {
			columnID = column.ID
			break
		}
	}
	require.NotEmpty(t, columnID)
	memberCookie := loginAdmin(t, h.handler, h.adminPassword)
	languageCookie := &http.Cookie{Name: "kudoretro_language", Value: "en", Path: "/", HttpOnly: true, Secure: true, SameSite: http.SameSiteLaxMode}
	cookies := []*http.Cookie{memberCookie, languageCookie}
	boardPage := serve(t, h.handler, http.MethodGet, "/retrospectives/"+string(retro.ID), "", cookies)
	require.Equal(t, http.StatusOK, boardPage.Code, boardPage.Body.String())
	assert.Contains(t, boardPage.Body.String(), `<title>Договорённости Q4 · KudoRetro</title>`)
	assert.Contains(t, boardPage.Body.String(), "Договорённости Q4")
	assert.Contains(t, boardPage.Body.String(), "What went well?")
	assert.Contains(t, boardPage.Body.String(), "What could be improved?")
	created := serve(t, h.handler, http.MethodPost, "/retrospectives/"+string(retro.ID)+"/cards", url.Values{
		"csrf": {csrfValueFrom(t, boardPage.Body.String())}, "column_id": {string(columnID)}, "body": {"Новое ретро"},
	}.Encode(), cookies)
	require.Equal(t, http.StatusSeeOther, created.Code, created.Body.String())
	for _, transition := range []func() error{
		func() error { return h.retros.Reveal(ctx, h.team.ID, retro.ID) },
		func() error { return h.retros.StartVoting(ctx, h.team.ID, retro.ID, 2) },
		func() error { return h.retros.FinishVoting(ctx, h.team.ID, retro.ID) },
		func() error { return h.retros.FinishDiscussion(ctx, h.team.ID, retro.ID) },
	} {
		require.NoError(t, transition())
	}
	retrospectiveList := serve(t, h.handler, http.MethodGet, "/retrospectives", "", cookies)
	require.Equal(t, http.StatusOK, retrospectiveList.Code, retrospectiveList.Body.String())
	assert.Contains(t, retrospectiveList.Body.String(), "Договорённости Q4")
	resultsBoard := serve(t, h.handler, http.MethodGet, "/retrospectives/"+string(retro.ID), "", cookies)
	require.Equal(t, http.StatusOK, resultsBoard.Code, resultsBoard.Body.String())
	assert.Contains(t, resultsBoard.Body.String(), "Договорённости Q4")
	assert.Contains(t, resultsBoard.Body.String(), "Новое ретро")
	assert.Contains(t, resultsBoard.Body.String(), "What went well?")
	export := serve(t, h.handler, http.MethodGet, "/retrospectives/"+string(retro.ID)+"/export.md", "", cookies)
	require.Equal(t, http.StatusOK, export.Code, export.Body.String())
	assert.Contains(t, export.Body.String(), "Договорённости Q4")
	assert.Contains(t, export.Body.String(), "Новое ретро")
	assert.Contains(t, export.Body.String(), "## What went well?")
	russianCookies := []*http.Cookie{memberCookie, {Name: "kudoretro_language", Value: "ru", Path: "/", HttpOnly: true, Secure: true, SameSite: http.SameSiteLaxMode}}
	russianBoard := serve(t, h.handler, http.MethodGet, "/retrospectives/"+string(retro.ID), "", russianCookies)
	require.Equal(t, http.StatusOK, russianBoard.Code)
	assert.Contains(t, russianBoard.Body.String(), "Что прошло хорошо?")
	assert.Contains(t, russianBoard.Body.String(), "Что можно улучшить?")
	russianExport := serve(t, h.handler, http.MethodGet, "/retrospectives/"+string(retro.ID)+"/export.md", "", russianCookies)
	require.Equal(t, http.StatusOK, russianExport.Code)
	assert.Contains(t, russianExport.Body.String(), "## Что прошло хорошо?")
}

func TestStandardRetroColumnsFollowViewingLanguageAndCopyKeys(t *testing.T) {
	t.Parallel()
	h := newHarness(t, &fakeMailer{})
	ctx := context.Background()
	memberCookie := loginAdmin(t, h.handler, h.adminPassword)
	englishCookie := &http.Cookie{Name: "kudoretro_language", Value: "en", Path: "/", HttpOnly: true, Secure: true, SameSite: http.SameSiteLaxMode}
	cookies := []*http.Cookie{memberCookie, englishCookie}
	newPage := serve(t, h.handler, http.MethodGet, "/retrospectives/new", "", cookies)
	require.Equal(t, http.StatusOK, newPage.Code)
	created := serve(t, h.handler, http.MethodPost, "/retrospectives", url.Values{
		"csrf":                  {csrfValueFrom(t, newPage.Body.String())},
		"title":                 {"Locale columns"},
		"facilitator_member_id": {string(h.admin.ID)},
	}.Encode(), cookies)
	require.Equal(t, http.StatusSeeOther, created.Code, created.Body.String())
	retroID := domain.ID(strings.TrimPrefix(created.Header().Get("Location"), "/retrospectives/"))
	board, err := h.retros.Board(ctx, h.team.ID, retroID)
	require.NoError(t, err)
	require.Len(t, board.Columns, 3)
	for index, key := range []string{"column.went_well", "column.improve", "column.kudos"} {
		assert.Equal(t, key, board.Columns[index].TitleKey)
		assert.Empty(t, board.Columns[index].Title)
	}
	englishBoard := serve(t, h.handler, http.MethodGet, "/retrospectives/"+string(retroID), "", cookies)
	require.Equal(t, http.StatusOK, englishBoard.Code)
	assert.Contains(t, englishBoard.Body.String(), "What went well?")
	assert.Contains(t, englishBoard.Body.String(), "What could be improved?")
	russianCookies := []*http.Cookie{memberCookie, {Name: "kudoretro_language", Value: "ru", Path: "/", HttpOnly: true, Secure: true, SameSite: http.SameSiteLaxMode}}
	russianBoard := serve(t, h.handler, http.MethodGet, "/retrospectives/"+string(retroID), "", russianCookies)
	require.Equal(t, http.StatusOK, russianBoard.Code)
	assert.Contains(t, russianBoard.Body.String(), "Что прошло хорошо?")
	assert.Contains(t, russianBoard.Body.String(), "Что можно улучшить?")
	for _, transition := range []func() error{
		func() error { return h.retros.Reveal(ctx, h.team.ID, retroID) },
		func() error { return h.retros.StartVoting(ctx, h.team.ID, retroID, 3) },
		func() error { return h.retros.FinishVoting(ctx, h.team.ID, retroID) },
		func() error { return h.retros.FinishDiscussion(ctx, h.team.ID, retroID) },
	} {
		require.NoError(t, transition())
	}
	copiedRetro, err := h.retros.CreateWithColumns(ctx, h.team.ID, "Copied columns", h.admin.ID, board.Columns)
	require.NoError(t, err)
	copiedBoard, err := h.retros.Board(ctx, h.team.ID, copiedRetro.ID)
	require.NoError(t, err)
	require.Len(t, copiedBoard.Columns, len(board.Columns))
	for index := range board.Columns {
		assert.Equal(t, board.Columns[index].TitleKey, copiedBoard.Columns[index].TitleKey)
		assert.Equal(t, board.Columns[index].Title, copiedBoard.Columns[index].Title)
	}
	englishExport := serve(t, h.handler, http.MethodGet, "/retrospectives/"+string(retroID)+"/export.md", "", cookies)
	require.Equal(t, http.StatusOK, englishExport.Code)
	assert.Contains(t, englishExport.Body.String(), "## What went well?")
	russianExport := serve(t, h.handler, http.MethodGet, "/retrospectives/"+string(retroID)+"/export.md", "", russianCookies)
	require.Equal(t, http.StatusOK, russianExport.Code)
	assert.Contains(t, russianExport.Body.String(), "## Что прошло хорошо?")
}

func TestCredentialEmailUsesAccountLanguageThenTeamLanguage(t *testing.T) {
	t.Parallel()
	h := newHarness(t, &fakeMailer{})
	_, _, _, err := h.passwordAuth.CreateFirstAdminWithLanguage(context.Background(), "English Mail Team", "Jordan Lee", "jordan@example.test", "http://example.test", "en")
	require.NoError(t, err)
	calls := h.setupMailer.snapshotCalls()
	require.NotEmpty(t, calls)
	assert.Equal(t, "en", calls[len(calls)-1].Language, "new account uses its team's language until the member chooses one")
}

func TestPrivacyPageUsesSessionLayoutAndBackLink(t *testing.T) {
	t.Parallel()
	h := newHarness(t, &fakeMailer{})

	for _, account := range []struct {
		email    string
		password string
	}{
		{email: h.member.Email, password: h.memberPassword},
		{email: h.admin.Email, password: h.adminPassword},
	} {
		cookie := loginPassword(t, h.handler, account.email, account.password)
		privacy := serve(t, h.handler, http.MethodGet, "/privacy", "", []*http.Cookie{cookie})
		require.Equal(t, http.StatusOK, privacy.Code)
		body := privacy.Body.String()
		assert.Contains(t, body, `href="/retrospectives">← Назад</a>`)
		assert.NotContains(t, body, `class="site-nav"`)
		assert.NotContains(t, body, `>Ретро</a>`)
		assert.Contains(t, body, `class="team-name"`)
		assert.Contains(t, body, `class="site-user-name"`)
		assert.Contains(t, body, `action="/logout"`)
		assert.Contains(t, body, `data-theme-toggle`)
		assert.Contains(t, body, `class="privacy-nav-link"`)
		assert.Contains(t, body, `href="/privacy"`)
		assert.Contains(t, body, `aria-current="page"`)
		assert.NotContains(t, body, `<footer`)
	}
}

func TestPrivacyPageClearsInvalidSessionCookie(t *testing.T) {
	t.Parallel()
	h := newHarness(t, nil)
	cookie := &http.Cookie{
		Name: "kudoretro_session", Value: "invalid-session-cookie", Path: "/", HttpOnly: true, Secure: true, SameSite: http.SameSiteLaxMode,
	}

	response := serve(t, h.handler, http.MethodGet, "/privacy", "", []*http.Cookie{cookie})
	require.Equal(t, http.StatusOK, response.Code)
	assert.Contains(t, response.Body.String(), `href="/login">← Назад</a>`)
	assert.NotContains(t, response.Body.String(), `class="site-user-name"`)

	var clearedCookie *http.Cookie
	for _, candidate := range response.Result().Cookies() {
		if candidate.Name == cookie.Name {
			clearedCookie = candidate
			break
		}
	}
	require.NotNil(t, clearedCookie, "privacy page should expire an invalid session cookie")
	assert.Equal(t, -1, clearedCookie.MaxAge)
	assert.Empty(t, clearedCookie.Value)
}

func TestHandlerServesLandingAndSingleLoginPage(t *testing.T) {
	t.Parallel()
	h := newHarness(t, &fakeMailer{enabled: true})
	page := serve(t, h.handler, http.MethodGet, "/login", "", nil)
	require.Equal(t, http.StatusOK, page.Code)
	body := page.Body.String()
	assert.NotContains(t, body, `name="team"`)
	assert.Contains(t, body, `name="email"`)
	assert.Contains(t, body, `name="password"`)
	assert.Contains(t, body, `action="/login"`)
	assert.Contains(t, body, `href="/password/recover"`)
	assert.Contains(t, body, `href="/activate"`)
	assert.NotContains(t, body, "Получить ссылку для входа")
	assert.NotContains(t, body, `href="/admin/login"`)
	assert.Equal(t, 1, strings.Count(body, `<form method="post" action="/login">`))
	assert.Equal(t, 2, strings.Count(body, `type="submit"`)) // Login form and language switch.
	assert.Equal(t, 1, strings.Count(body, `data-theme-toggle`))

	for _, oldRoute := range []string{"/admin/login", "/login/consume/previous-token"} {
		assert.Equal(t, http.StatusNotFound, serve(t, h.handler, http.MethodGet, oldRoute, "", nil).Code)
	}
}

func TestMissingFormFieldsReturnVisibleValidationErrors(t *testing.T) {
	t.Parallel()
	const expectedMessage = "Проверьте данные формы и попробуйте ещё раз."
	h := newHarness(t, &fakeMailer{})
	admin := loginAdmin(t, h.handler, h.adminPassword)
	adminCSRF := csrfFrom(t, h.handler, admin)
	created := serve(t, h.handler, http.MethodPost, "/retrospectives", url.Values{
		"csrf": {adminCSRF}, "title": {"Form validation"}, "facilitator_member_id": {string(h.admin.ID)},
	}.Encode(), []*http.Cookie{admin})
	require.Equal(t, http.StatusSeeOther, created.Code, created.Body.String())
	retroID := strings.TrimPrefix(created.Header().Get("Location"), "/retrospectives/")
	var columnID string
	require.NoError(t, h.db.QueryRowContext(context.Background(), `SELECT id FROM retro_columns WHERE retro_id = ? AND kind = 'regular' LIMIT 1`, retroID).Scan(&columnID))
	member, memberCSRF := participantSession(t, &h, h.team.ID, h.member.ID)

	boardError := serve(t, h.handler, http.MethodPost, "/retrospectives/"+retroID+"/cards", url.Values{
		"csrf": {memberCSRF}, "column_id": {columnID},
	}.Encode(), []*http.Cookie{member})
	require.Equal(t, http.StatusBadRequest, boardError.Code)
	assert.Contains(t, boardError.Body.String(), expectedMessage)

	_, err := h.db.ExecContext(context.Background(), `UPDATE retrospectives SET phase='discussion', votes_per_column=3 WHERE id=?`, retroID)
	require.NoError(t, err)
	popoverError := serve(t, h.handler, http.MethodPost, "/retrospectives/"+retroID+"/action-items", url.Values{
		"csrf": {adminCSRF},
	}.Encode(), []*http.Cookie{admin})
	require.Equal(t, http.StatusBadRequest, popoverError.Code)
	assert.Contains(t, popoverError.Body.String(), expectedMessage)

	pageError := serve(t, h.handler, http.MethodPost, "/profile/email", url.Values{
		"csrf": {memberCSRF}, "current_password": {h.memberPassword},
	}.Encode(), []*http.Cookie{member})
	require.Equal(t, http.StatusBadRequest, pageError.Code)
	assert.Contains(t, pageError.Body.String(), expectedMessage)

	var themeID string
	require.NoError(t, h.db.QueryRowContext(context.Background(), `SELECT id FROM retro_columns WHERE retro_id = ? AND kind = 'regular' LIMIT 1`, retroID).Scan(&themeID))
	for _, test := range []struct {
		path string
		form url.Values
	}{
		{path: "/retrospectives", form: url.Values{"csrf": {adminCSRF}, "facilitator_member_id": {string(h.admin.ID)}}},
		{path: "/retrospectives/" + retroID + "/facilitator", form: url.Values{"csrf": {adminCSRF}}},
		{path: "/retrospectives/" + retroID + "/voting/start", form: url.Values{"csrf": {adminCSRF}}},
		{path: "/retrospectives/" + retroID + "/votes/add", form: url.Values{"csrf": {adminCSRF}}},
		{path: "/retrospectives/" + retroID + "/reactions/add", form: url.Values{"csrf": {adminCSRF}}},
		{path: "/retrospectives/" + retroID + "/action-items", form: url.Values{"csrf": {adminCSRF}}},
		{path: "/retrospectives/" + retroID + "/action-items/edit", form: url.Values{"csrf": {adminCSRF}}},
		{path: "/retrospectives/" + retroID + "/action-items/update", form: url.Values{"csrf": {adminCSRF}}},
		{path: "/retrospectives/" + retroID + "/action-items/delete", form: url.Values{"csrf": {adminCSRF}}},
		{path: "/action-items/toggle", form: url.Values{"csrf": {adminCSRF}}},
		{path: "/retrospectives/" + retroID + "/entries/delete", form: url.Values{"csrf": {adminCSRF}}},
		{path: "/retrospectives/" + retroID + "/groups/title", form: url.Values{"csrf": {adminCSRF}, "theme_id": {themeID}}},
		{path: "/retrospectives/" + retroID + "/group", form: url.Values{"csrf": {adminCSRF}}},
		{path: "/retrospectives/" + retroID + "/cards", form: url.Values{"csrf": {adminCSRF}}},
		{path: "/retrospectives/" + retroID + "/cards/edit", form: url.Values{"csrf": {adminCSRF}}},
		{path: "/retrospectives/" + retroID + "/cards/update", form: url.Values{"csrf": {adminCSRF}}},
		{path: "/retrospectives/" + retroID + "/cards/delete", form: url.Values{"csrf": {adminCSRF}}},
		{path: "/retrospectives/" + retroID + "/kudos", form: url.Values{"csrf": {adminCSRF}}},
		{path: "/retrospectives/" + retroID + "/kudos/edit", form: url.Values{"csrf": {adminCSRF}}},
		{path: "/retrospectives/" + retroID + "/kudos/update", form: url.Values{"csrf": {adminCSRF}}},
		{path: "/retrospectives/" + retroID + "/kudos/delete", form: url.Values{"csrf": {adminCSRF}}},
		{path: "/admin/members", form: url.Values{"csrf": {adminCSRF}}},
		{path: "/admin/members/" + string(h.member.ID) + "/profile", form: url.Values{"csrf": {adminCSRF}}},
		{path: "/admin/members/" + string(h.member.ID) + "/admin", form: url.Values{"csrf": {adminCSRF}}},
	} {
		response := serve(t, h.handler, http.MethodPost, test.path, test.form.Encode(), []*http.Cookie{admin})
		assert.Equal(t, http.StatusBadRequest, response.Code, "%s: %s", test.path, response.Body.String())
		assert.NotEmpty(t, strings.TrimSpace(response.Body.String()), test.path)
	}

	loginPage := serve(t, h.handler, http.MethodGet, "/login", "", nil)
	assert.Contains(t, loginPage.Body.String(), `id="email" name="email" type="email"`)
	assert.Contains(t, loginPage.Body.String(), `autocomplete="username"`)
	loginError := serve(t, h.handler, http.MethodPost, "/login", url.Values{
		"csrf": {csrfValueFrom(t, loginPage.Body.String())}, "password": {"unused"},
	}.Encode(), []*http.Cookie{findCookie(t, loginPage)})
	assert.Equal(t, http.StatusBadRequest, loginError.Code)
	assert.Contains(t, loginError.Body.String(), expectedMessage)

	activationPage := serve(t, h.handler, http.MethodGet, "/activate", "", nil)
	assert.Contains(t, activationPage.Body.String(), `id="email" name="email" type="email"`)
	assert.Contains(t, activationPage.Body.String(), `autocomplete="username"`)
	activationError := serve(t, h.handler, http.MethodPost, "/activate", url.Values{
		"csrf": {csrfValueFrom(t, activationPage.Body.String())}, "email": {h.member.Email},
	}.Encode(), []*http.Cookie{findCookie(t, activationPage)})
	assert.Equal(t, http.StatusBadRequest, activationError.Code)
	assert.Contains(t, activationError.Body.String(), expectedMessage)

	recoveryPage := serve(t, h.handler, http.MethodGet, "/password/recover", "", nil)
	recoveryError := serve(t, h.handler, http.MethodPost, "/password/recover", url.Values{
		"csrf": {csrfValueFrom(t, recoveryPage.Body.String())}, "email": {h.member.Email}, "code_step": {"true"},
	}.Encode(), []*http.Cookie{findCookie(t, recoveryPage)})
	assert.Equal(t, http.StatusBadRequest, recoveryError.Code)
	assert.Contains(t, recoveryError.Body.String(), expectedMessage)

	confirmError := serve(t, h.handler, http.MethodPost, "/profile/email/confirm", url.Values{}.Encode(), nil)
	assert.Equal(t, http.StatusBadRequest, confirmError.Code)
	assert.Contains(t, confirmError.Body.String(), expectedMessage)
}

func TestNewHandlerRequiresMailer(t *testing.T) {
	t.Parallel()
	assert.PanicsWithValue(t, "web: credential mailer is required", func() {
		_, err := webadapter.NewHandler(app.TeamService{}, nil, &app.PasswordAuthService{}, app.AvatarService{}, app.RetroService{}, nil, testCookieSecret, "http://example.test")
		assert.NoError(t, err)
	})
}

func TestNewHandlerRequiresEventHub(t *testing.T) {
	t.Parallel()
	assert.PanicsWithValue(t, "web: event hub is required", func() {
		_, err := webadapter.NewHandler(app.TeamService{}, app.DisabledMailer{}, &app.PasswordAuthService{}, app.AvatarService{}, app.RetroService{}, nil, testCookieSecret, "http://example.test")
		assert.NoError(t, err)
	})
}

func TestNewHandlerRequiresPasswordAuth(t *testing.T) {
	t.Parallel()
	assert.PanicsWithValue(t, "web: password auth service is required", func() {
		_, err := webadapter.NewHandler(app.TeamService{}, app.DisabledMailer{}, nil, app.AvatarService{}, app.RetroService{}, nil, testCookieSecret, "http://example.test")
		assert.NoError(t, err)
	})
}

func TestPasswordLoginRecoveryAndArchivedMember(t *testing.T) {
	t.Parallel()
	mailer := &fakeMailer{enabled: true, callCh: make(chan struct{}, 16)}
	h := newHarness(t, mailer)

	admin := loginPassword(t, h.handler, h.admin.Email, h.adminPassword)
	member := loginPassword(t, h.handler, h.member.Email, h.memberPassword)
	assert.Equal(t, http.StatusOK, serve(t, h.handler, http.MethodGet, "/admin", "", []*http.Cookie{admin}).Code)
	assert.Equal(t, http.StatusOK, serve(t, h.handler, http.MethodGet, "/team", "", []*http.Cookie{member}).Code)
	invalid := loginPasswordResponse(t, h.handler, h.member.Email, "incorrect-password")
	assert.Equal(t, http.StatusUnauthorized, invalid.Code)
	assert.Contains(t, invalid.Body.String(), "Неверный email или пароль")

	profile := serve(t, h.handler, http.MethodGet, "/profile", "", []*http.Cookie{member})
	assert.Equal(t, http.StatusOK, profile.Code)
	assert.Contains(t, profile.Body.String(), `<p id="profile-name" class="profile-readonly-value">`)
	assert.Contains(t, profile.Body.String(), `<p id="profile-email" class="profile-readonly-value">alice@example.test</p>`)
	post := serve(t, h.handler, http.MethodPost, "/profile", url.Values{"display_name": {"Changed"}}.Encode(), []*http.Cookie{member})
	assert.Equal(t, http.StatusMethodNotAllowed, post.Code)

	recoveryPage := serve(t, h.handler, http.MethodGet, "/password/recover", "", nil)
	recoveryCookie := findCookie(t, recoveryPage)
	csrf := csrfValueFrom(t, recoveryPage.Body.String())
	unknownForm := url.Values{"csrf": {csrf}, "email": {"unknown@example.test"}}
	knownForm := url.Values{"csrf": {csrf}, "email": {h.admin.Email}}
	unknown := serve(t, h.handler, http.MethodPost, "/password/recover", unknownForm.Encode(), []*http.Cookie{recoveryCookie})
	known := serve(t, h.handler, http.MethodPost, "/password/recover", knownForm.Encode(), []*http.Cookie{recoveryCookie})
	assert.Equal(t, http.StatusOK, unknown.Code)
	assert.Contains(t, unknown.Body.String(), "Если аккаунт существует и активирован", "unknown account response should remain generic")
	assert.Contains(t, known.Body.String(), "Если аккаунт существует и активирован", "known account response should remain generic")
	calls := mailer.waitCalls(t, 3) // Two setup activation messages and this recovery message.
	recovery := calls[len(calls)-1]
	assert.Equal(t, string(app.CredentialRecovery), recovery.Kind)
	recoveryID := tokenFromLink(t, recovery.Link)
	oldSession := loginPassword(t, h.handler, h.admin.Email, h.adminPassword)
	csrfPage := serve(t, h.handler, http.MethodGet, recovery.Link[len("http://example.test"):], "", nil)
	resetForm := url.Values{"csrf": {csrfValueFrom(t, csrfPage.Body.String())}, "request": {recoveryID}, "code": {recovery.Code}, "password": {"Replacement-Password-2026!"}, "password_confirm": {"Replacement-Password-2026!"}}
	reset := serve(t, h.handler, http.MethodPost, "/password/recover", resetForm.Encode(), []*http.Cookie{findCookie(t, csrfPage)})
	assert.Equal(t, http.StatusSeeOther, reset.Code)
	assert.Equal(t, http.StatusSeeOther, serve(t, h.handler, http.MethodGet, "/admin", "", []*http.Cookie{oldSession}).Code)
	assert.Equal(t, http.StatusBadRequest, serve(t, h.handler, http.MethodPost, "/password/recover", resetForm.Encode(), []*http.Cookie{findCookie(t, csrfPage)}).Code)
	assert.Equal(t, http.StatusUnauthorized, loginPasswordResponse(t, h.handler, h.admin.Email, h.adminPassword).Code)
	newAdminSession := loginPassword(t, h.handler, h.admin.Email, "Replacement-Password-2026!")
	assert.Equal(t, http.StatusOK, serve(t, h.handler, http.MethodGet, "/admin", "", []*http.Cookie{newAdminSession}).Code)

	require.NoError(t, h.teams.ArchiveMember(context.Background(), h.team.ID, h.member.ID))
	assert.Equal(t, http.StatusUnauthorized, loginPasswordResponse(t, h.handler, h.member.Email, h.memberPassword).Code)
}

func TestStalePreLoginFormsRedirectToFreshFormsOrSignedInPage(t *testing.T) {
	t.Parallel()
	h := newHarness(t, &fakeMailer{enabled: true})
	tests := []struct {
		name, path, messageKey, role string
		form                         url.Values
	}{
		{name: "login", path: "/login", messageKey: "status.login_form_expired", role: "login", form: url.Values{"email": {h.member.Email}, "password": {"not-submitted"}}},
		{name: "activation", path: "/activate", messageKey: "status.activation_form_expired", role: "credential", form: url.Values{"request": {"activation-request-id"}, "email": {h.member.Email}, "code": {"unused"}, "password": {"unused"}, "password_confirm": {"unused"}}},
		{name: "recovery", path: "/password/recover", messageKey: "status.recovery_form_expired", role: "credential", form: url.Values{"request": {"recovery-request-id"}, "email": {h.member.Email}, "code_step": {"true"}}},
	}
	memberSession := loginPassword(t, h.handler, h.member.Email, h.memberPassword)
	secondTeam, err := h.teams.CreateTeam(context.Background(), "Another Team")
	require.NoError(t, err)
	_, err = h.teams.AddMember(context.Background(), secondTeam.ID, "Alice", h.member.Email)
	require.NoError(t, err)
	teamSelectionSession := loginPassword(t, h.handler, h.member.Email, h.memberPassword)
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()
			post := func(form url.Values, cookies ...*http.Cookie) *httptest.ResponseRecorder {
				return serve(t, h.handler, http.MethodPost, test.path, form.Encode(), cookies)
			}
			checkFreshForm := func(response *httptest.ResponseRecorder) {
				require.Equal(t, http.StatusSeeOther, response.Code)
				location := response.Header().Get("Location")
				require.Contains(t, location, "message=")
				parsedLocation, err := url.Parse(location)
				require.NoError(t, err)
				assert.Empty(t, parsedLocation.Query().Get("email"))
				assert.Equal(t, test.form.Get("request"), parsedLocation.Query().Get("request"))
				assert.Equal(t, test.form.Get("code_step"), parsedLocation.Query().Get("code_step"))
				page := serve(t, h.handler, http.MethodGet, location, "", nil)
				require.Equal(t, http.StatusOK, page.Code)
				assert.Contains(t, page.Body.String(), i18n.Text("ru", test.messageKey))
				assert.NotContains(t, page.Body.String(), `value="`+h.member.Email+`"`, "email should not be restored from the stale form")
				assert.NotContains(t, page.Body.String(), "not-submitted")
				if test.path == "/login" {
					assert.Contains(t, page.Body.String(), `class="container page-messages"`)
				}
				assert.NotEmpty(t, findCookie(t, page).Value, "the GET should issue a fresh form session")
			}

			checkFreshForm(post(test.form))
			checkFreshForm(post(test.form, expiredAuthCookie(t, test.role)))

			page := serve(t, h.handler, http.MethodGet, test.path, "", nil)
			form := url.Values{}
			for key, values := range test.form {
				form[key] = append([]string(nil), values...)
			}
			form.Set("csrf", "different-csrf")
			checkFreshForm(post(form, findCookie(t, page)))

			alreadySignedIn := post(form, memberSession)
			require.Equal(t, http.StatusSeeOther, alreadySignedIn.Code)
			assert.Equal(t, "/team", alreadySignedIn.Header().Get("Location"))
			selectTeam := post(form, teamSelectionSession)
			require.Equal(t, http.StatusSeeOther, selectTeam.Code)
			assert.Equal(t, "/teams", selectTeam.Header().Get("Location"))
		})
	}
}

func TestAccountSelectsAndSwitchesTeamMemberships(t *testing.T) {
	t.Parallel()
	h := newHarness(t, &fakeMailer{enabled: true})
	mailCount := len(h.setupMailer.snapshotCalls())
	secondTeam, err := h.teams.CreateTeam(context.Background(), "Second Team")
	require.NoError(t, err)
	secondMembership, err := h.teams.AddMember(context.Background(), secondTeam.ID, "Admin As Participant", h.admin.Email)
	require.NoError(t, err)
	assert.Equal(t, h.admin.AccountID, secondMembership.AccountID)
	assert.False(t, secondMembership.IsAdmin)
	assert.Len(t, h.setupMailer.snapshotCalls(), mailCount, "adding an activated account to another team must not send an activation email")

	login := loginPasswordResponse(t, h.handler, h.admin.Email, h.adminPassword)
	require.Equal(t, http.StatusSeeOther, login.Code)
	assert.Equal(t, "/teams", login.Header().Get("Location"))
	selectionCookie := findCookie(t, login)
	teamsPage := serve(t, h.handler, http.MethodGet, "/teams", "", []*http.Cookie{selectionCookie})
	require.Equal(t, http.StatusOK, teamsPage.Code)
	assert.Contains(t, teamsPage.Body.String(), "Example Team")
	assert.Contains(t, teamsPage.Body.String(), "Second Team")
	assert.Contains(t, teamsPage.Body.String(), `action="/logout"`)
	assert.Contains(t, teamsPage.Body.String(), "Выйти")

	selectMembership := func(member app.Member, cookie *http.Cookie) *http.Cookie {
		t.Helper()
		page := serve(t, h.handler, http.MethodGet, "/teams", "", []*http.Cookie{cookie})
		require.Equal(t, http.StatusOK, page.Code)
		form := url.Values{"csrf": {csrfValueFrom(t, page.Body.String())}, "member_id": {string(member.ID)}}
		response := serve(t, h.handler, http.MethodPost, "/teams/select", form.Encode(), []*http.Cookie{cookie})
		require.Equal(t, http.StatusSeeOther, response.Code, response.Body.String())
		return findCookie(t, response)
	}
	participantSession := selectMembership(secondMembership, selectionCookie)
	participantPage := serve(t, h.handler, http.MethodGet, "/team", "", []*http.Cookie{participantSession})
	require.Equal(t, http.StatusOK, participantPage.Code)
	assert.Contains(t, participantPage.Body.String(), "Second Team")
	assert.Contains(t, participantPage.Body.String(), `class="team-switcher"`)
	assert.Equal(t, http.StatusForbidden, serve(t, h.handler, http.MethodGet, "/admin", "", []*http.Cookie{participantSession}).Code)

	adminSession := selectMembership(h.admin, participantSession)
	assert.Equal(t, http.StatusOK, serve(t, h.handler, http.MethodGet, "/admin", "", []*http.Cookie{adminSession}).Code)
	require.NoError(t, h.passwordAuth.RequestRecovery(context.Background(), h.admin.Email, "192.0.2.10", "http://example.test"))
	recovery := h.setupMailer.snapshotCalls()[len(h.setupMailer.snapshotCalls())-1]
	_, err = h.passwordAuth.Recover(context.Background(), tokenFromLink(t, recovery.Link), recovery.Code, "Account-Recovery-Password-2026")
	require.NoError(t, err)
	assert.Equal(t, http.StatusSeeOther, serve(t, h.handler, http.MethodGet, "/admin", "", []*http.Cookie{adminSession}).Code, "password recovery revokes the admin-team session")
	assert.Equal(t, http.StatusSeeOther, serve(t, h.handler, http.MethodGet, "/team", "", []*http.Cookie{participantSession}).Code, "password recovery revokes the second-team session")
}

func TestActivationFormAcceptsCodeAndShowsFieldErrors(t *testing.T) {
	t.Parallel()
	mailer := &fakeMailer{enabled: true}
	h := newHarness(t, mailer)
	member, err := h.teams.AddMember(context.Background(), h.team.ID, "New Person", "new-person@example.test")
	require.NoError(t, err)
	require.NoError(t, h.passwordAuth.CreateActivation(context.Background(), &member, "http://example.test"))
	activation := mailer.snapshotCalls()[len(mailer.snapshotCalls())-1]
	requestID := tokenFromLink(t, activation.Link)

	page := serve(t, h.handler, http.MethodGet, "/activate?request="+requestID, "", nil)
	require.Equal(t, http.StatusOK, page.Code)
	assert.NotContains(t, page.Body.String(), `name="team"`, "identity fields are not shown when the email link contains a request ID")
	assert.NotContains(t, page.Body.String(), `name="email"`, "identity fields are not shown when the email link contains a request ID")
	assert.Contains(t, page.Body.String(), "Код активации")
	assert.Contains(t, page.Body.String(), `name="code"`)
	assert.Contains(t, page.Body.String(), `name="password_confirm"`)
	assert.Contains(t, page.Body.String(), "Не короче 12 символов")
	csrfCookie := findCookie(t, page)
	csrf := csrfValueFrom(t, page.Body.String())

	badCode := url.Values{"csrf": {csrf}, "request": {requestID}, "code": {"WRONG-CODE"}, "password": {"Good-Long-Password-2026"}, "password_confirm": {"Good-Long-Password-2026"}}
	badCodePage := serve(t, h.handler, http.MethodPost, "/activate", badCode.Encode(), []*http.Cookie{csrfCookie})
	require.Equal(t, http.StatusBadRequest, badCodePage.Code)
	assert.Contains(t, badCodePage.Body.String(), `id="code-error"`)
	assert.Contains(t, badCodePage.Body.String(), `aria-describedby="code-error"`)

	activationPage := serve(t, h.handler, http.MethodGet, "/activate?request="+requestID, "", nil)
	activationCookie := findCookie(t, activationPage)
	validCode := url.Values{"csrf": {csrfValueFrom(t, activationPage.Body.String())}, "request": {requestID}, "code": {activation.Code}, "password": {"Good-Long-Password-2026"}, "password_confirm": {"Good-Long-Password-2026"}}
	activated := serve(t, h.handler, http.MethodPost, "/activate", validCode.Encode(), []*http.Cookie{activationCookie})
	require.Equal(t, http.StatusSeeOther, activated.Code, activated.Body.String())
	assert.Equal(t, http.StatusSeeOther, loginPasswordResponse(t, h.handler, member.Email, "Good-Long-Password-2026").Code)
}

func TestActivationAndRecoveryAcceptIdentityWithoutEmailLinks(t *testing.T) {
	t.Parallel()
	mailer := &fakeMailer{enabled: true}
	h := newHarness(t, mailer)

	offlineAuth := app.NewPasswordAuthService(sqlite.NewTeamRepository(h.db), testPasswordHasher{}, app.DisabledMailer{}, app.NewLoginRateLimiter(), h.now)
	_, admin, code, err := offlineAuth.CreateFirstAdmin(context.Background(), "Offline Admin Team", "Offline Admin", "offline-admin@example.test", "http://example.test")
	require.NoError(t, err)
	require.NotEmpty(t, code)
	activationPage := serve(t, h.handler, http.MethodGet, "/activate", "", nil)
	assert.NotContains(t, activationPage.Body.String(), `name="team"`)
	assert.Contains(t, activationPage.Body.String(), `name="email"`)
	activationForm := url.Values{
		"csrf": {csrfValueFrom(t, activationPage.Body.String())}, "email": {admin.Email},
		"code": {code}, "password": {"Offline-Admin-Password-2026"}, "password_confirm": {"Offline-Admin-Password-2026"},
	}
	activated := serve(t, h.handler, http.MethodPost, "/activate", activationForm.Encode(), []*http.Cookie{findCookie(t, activationPage)})
	require.Equal(t, http.StatusSeeOther, activated.Code, activated.Body.String())
	adminSession := findCookie(t, activated)
	assert.Equal(t, http.StatusOK, serve(t, h.handler, http.MethodGet, "/admin", "", []*http.Cookie{adminSession}).Code)

	recoveryPage := serve(t, h.handler, http.MethodGet, "/password/recover", "", nil)
	request := url.Values{"csrf": {csrfValueFrom(t, recoveryPage.Body.String())}, "email": {h.member.Email}}
	requested := serve(t, h.handler, http.MethodPost, "/password/recover", request.Encode(), []*http.Cookie{findCookie(t, recoveryPage)})
	require.Equal(t, http.StatusOK, requested.Code)
	assert.Contains(t, requested.Body.String(), `name="code_step" value="true"`)
	assert.NotContains(t, requested.Body.String(), `name="team"`)
	assert.Contains(t, requested.Body.String(), `name="email" value="alice@example.test"`)
	assert.NotContains(t, requested.Header().Get("Location"), h.member.Email, "email must not be added to a URL")
	calls := mailer.waitCalls(t, 3)
	recoveryMail := calls[len(calls)-1]
	require.Equal(t, string(app.CredentialRecovery), recoveryMail.Kind)
	assert.NotContains(t, recoveryMail.Link, h.member.Email, "email must not be included in the recovery link")
	assert.NotContains(t, recoveryMail.Link, h.team.Name, "team must not be included in the recovery link")
	resetForm := url.Values{
		"csrf": {csrfValueFrom(t, requested.Body.String())}, "code_step": {"true"}, "email": {h.member.Email},
		"code": {recoveryMail.Code}, "password": {"Identity-Recovery-Password-2026"}, "password_confirm": {"Identity-Recovery-Password-2026"},
	}
	reset := serve(t, h.handler, http.MethodPost, "/password/recover", resetForm.Encode(), []*http.Cookie{findCookie(t, requested)})
	require.Equal(t, http.StatusSeeOther, reset.Code, reset.Body.String())
	assert.Equal(t, http.StatusUnauthorized, loginPasswordResponse(t, h.handler, h.member.Email, h.memberPassword).Code)
	assert.Equal(t, http.StatusSeeOther, loginPasswordResponse(t, h.handler, h.member.Email, "Identity-Recovery-Password-2026").Code)
}

func TestActivationUnknownIdentityAndWrongCodeShowSameError(t *testing.T) {
	t.Parallel()
	mailer := &fakeMailer{enabled: true}
	h := newHarness(t, mailer)
	member, err := h.teams.AddMember(context.Background(), h.team.ID, "Activation Target", "activation-target@example.test")
	require.NoError(t, err)
	require.NoError(t, h.passwordAuth.CreateActivation(context.Background(), &member, "http://example.test"))
	activation := mailer.snapshotCalls()[len(mailer.snapshotCalls())-1]

	postCode := func(email, code string) *httptest.ResponseRecorder {
		t.Helper()
		page := serve(t, h.handler, http.MethodGet, "/activate", "", nil)
		form := url.Values{
			"csrf": {csrfValueFrom(t, page.Body.String())}, "team": {h.team.Name}, "email": {email}, "code": {code},
			"password": {"Activation-Target-Password-2026"}, "password_confirm": {"Activation-Target-Password-2026"},
		}
		return serve(t, h.handler, http.MethodPost, "/activate", form.Encode(), []*http.Cookie{findCookie(t, page)})
	}
	unknown := postCode("unknown@example.test", activation.Code)
	wrongCode := postCode(member.Email, "WRONG-CODE")
	assert.Equal(t, http.StatusBadRequest, unknown.Code)
	assert.Equal(t, http.StatusBadRequest, wrongCode.Code)
	assert.Contains(t, unknown.Body.String(), "Код неверный, просрочен или уже использован.")
	assert.Contains(t, wrongCode.Body.String(), "Код неверный, просрочен или уже использован.")
}

func TestCredentialRedemptionReturnsInternalErrorWhenRepositoryFails(t *testing.T) {
	t.Parallel()
	h := newHarness(t, &fakeMailer{})
	page := serve(t, h.handler, http.MethodGet, "/activate", "", nil)
	form := url.Values{
		"csrf": {csrfValueFrom(t, page.Body.String())}, "email": {h.member.Email}, "code": {"ANY-CODE"},
		"password": {"Internal-Error-Password-2026"}, "password_confirm": {"Internal-Error-Password-2026"},
	}
	require.NoError(t, h.db.Close())
	response := serve(t, h.handler, http.MethodPost, "/activate", form.Encode(), []*http.Cookie{findCookie(t, page)})
	assert.Equal(t, http.StatusInternalServerError, response.Code)
	assert.NotContains(t, response.Body.String(), "Код неверный")
}

func TestActivationIdentityRateLimitShowsLoginMessage(t *testing.T) {
	t.Parallel()
	h := newHarness(t, &fakeMailer{})
	var response *httptest.ResponseRecorder
	for range 6 {
		page := serve(t, h.handler, http.MethodGet, "/activate", "", nil)
		form := url.Values{
			"csrf": {csrfValueFrom(t, page.Body.String())}, "team": {h.team.Name}, "email": {h.member.Email}, "code": {"WRONG-CODE"},
			"password": {"Activation-Rate-Limit-Password-2026"}, "password_confirm": {"Activation-Rate-Limit-Password-2026"},
		}
		response = serve(t, h.handler, http.MethodPost, "/activate", form.Encode(), []*http.Cookie{findCookie(t, page)})
	}
	require.NotNil(t, response)
	assert.Equal(t, http.StatusTooManyRequests, response.Code)
	assert.Contains(t, response.Body.String(), "Слишком много попыток, попробуйте позже")
	assert.NotContains(t, response.Body.String(), "Код неверный, просрочен или уже использован.")
}

func TestHeaderShowsProfileAndLogoutWithoutDropdown(t *testing.T) {
	t.Parallel()
	h := newHarness(t, &fakeMailer{})
	participant, _ := participantSession(t, &h, h.team.ID, h.member.ID)
	admin := loginAdmin(t, h.handler, h.password)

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
				`class="site-header-icon-link site-logout-button" type="submit" aria-label="Выйти" data-hint-key="logout"`,
				`data-hint-title="Выйти"`,
				`name="csrf"`,
				`data-theme-toggle`,
			} {
				assert.Contains(t, body, expected)
			}
			assert.NotContains(t, body, `details class="dropdown user-menu"`, "user dropdown should not appear in the site header")
			if test.name == "participant" {
				assert.Contains(t, body, `class="site-user-name" href="/profile" title="Alice"`, "participant name should link to the profile")
				assert.Contains(t, body, "Alice</a>", "participant name should link to the profile")
				assert.Contains(t, body, `<h1 class="visually-hidden">`+i18n.Text("ru", "retros.page_title")+`</h1>`, "/team should render the retro catalog directly")
				assert.NotContains(t, body, "Вход выполнен. Доски ретро появятся здесь")
			}
			if test.name == "admin" {
				assert.Contains(t, body, `class="site-user-name" href="/profile" title="Administrator"`, "administrator should have a normal participant profile link")
				assert.Contains(t, body, `href="/admin/members"`)
				assert.Contains(t, body, `aria-current="page"`)
				assert.Less(t, strings.Index(body, `href="/admin/members"`), strings.Index(body, `data-theme-toggle`))
				assert.Less(t, strings.Index(body, `data-theme-toggle`), strings.Index(body, `class="site-user-name" href="/profile"`))
				assert.Less(t, strings.Index(body, `Administrator</a>`), strings.Index(body, `class="site-header-icon-link site-logout-button"`))
			}
		})
	}
}

func TestBrowserErrorsUseLayoutAndKeepStatus(t *testing.T) {
	t.Parallel()
	h := newHarness(t, nil)
	participant, _ := participantSession(t, &h, h.team.ID, h.member.ID)
	adminPath := "/admin/members"
	cases := []struct {
		name   string
		method string
		path   string
		cookie *http.Cookie
		status int
		text   string
	}{
		{name: "forbidden with session", method: http.MethodGet, path: adminPath, cookie: participant, status: http.StatusForbidden, text: "Недостаточно прав"},
		{name: "not found as guest", method: http.MethodGet, path: "/missing-page", status: http.StatusNotFound, text: "Не найдено"},
		{name: "method not allowed", method: http.MethodGet, path: "/logout", status: http.StatusMethodNotAllowed, text: "Этот способ запроса не поддерживается"},
	}
	for _, test := range cases {
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()
			var cookies []*http.Cookie
			if test.cookie != nil {
				cookies = []*http.Cookie{test.cookie}
			}
			response := serve(t, h.handler, test.method, test.path, "", cookies)
			require.Equal(t, test.status, response.Code)
			assert.Contains(t, response.Header().Get("Content-Type"), "text/html")
			assert.Contains(t, response.Body.String(), "<!doctype html>")
			assert.Contains(t, response.Body.String(), test.text)
			assert.Contains(t, response.Body.String(), `href="/"`)
			if test.cookie != nil {
				assert.Contains(t, response.Body.String(), `class="site-user-name" href="/profile"`)
			} else {
				assert.Contains(t, response.Body.String(), `class="auth-page"`)
			}
		})
	}
}

func TestProfileAllowsOnlySelfServiceEmailChange(t *testing.T) {
	t.Parallel()
	h := newHarness(t, &fakeMailer{})
	participant, _ := participantSession(t, &h, h.team.ID, h.member.ID)
	admin := loginAdmin(t, h.handler, h.adminPassword)
	page := serve(t, h.handler, http.MethodGet, "/profile", "", []*http.Cookie{participant})
	require.Equal(t, http.StatusOK, page.Code)
	assert.Contains(t, page.Body.String(), `<p id="profile-name" class="profile-readonly-value">`)
	assert.Contains(t, page.Body.String(), `<p id="profile-email" class="profile-readonly-value">alice@example.test</p>`)
	assert.Contains(t, page.Body.String(), `action="/profile/email"`)
	adminProfile := serve(t, h.handler, http.MethodGet, "/profile", "", []*http.Cookie{admin})
	assert.Equal(t, http.StatusOK, adminProfile.Code)
	assert.Contains(t, adminProfile.Body.String(), `<p id="profile-name" class="profile-readonly-value">`)
	assert.Contains(t, adminProfile.Body.String(), `<p id="profile-email" class="profile-readonly-value">admin@example.test</p>`)
	assert.Equal(t, http.StatusMethodNotAllowed, serve(t, h.handler, http.MethodPost, "/profile", "display_name=Changed", []*http.Cookie{participant}).Code)
	for _, oldRoute := range []string{"/profile/name"} {
		assert.Equal(t, http.StatusNotFound, serve(t, h.handler, http.MethodPost, oldRoute, "display_name=Changed&email=changed@example.test", []*http.Cookie{participant}).Code)
	}
}

func TestSelfServiceEmailChangeConfirmationAndSessionRevocation(t *testing.T) {
	t.Parallel()
	h := newHarness(t, &fakeMailer{enabled: true})
	firstSession := loginPassword(t, h.handler, h.member.Email, h.memberPassword)
	secondSession := loginPassword(t, h.handler, h.member.Email, h.memberPassword)
	profile := serve(t, h.handler, http.MethodGet, "/profile", "", []*http.Cookie{firstSession})
	require.Equal(t, http.StatusOK, profile.Code)
	csrf := csrfValueFrom(t, profile.Body.String())
	change := func(email, password string) *httptest.ResponseRecorder {
		form := url.Values{"csrf": {csrf}, "new_email": {email}, "current_password": {password}}
		return serve(t, h.handler, http.MethodPost, "/profile/email", form.Encode(), []*http.Cookie{firstSession})
	}
	wrongPassword := change("alice.new@example.test", "wrong-password-2026")
	assert.Equal(t, http.StatusBadRequest, wrongPassword.Code)
	assert.Contains(t, wrongPassword.Body.String(), "Текущий пароль неверен")
	occupiedAddress := change("admin@example.test", h.memberPassword)
	assert.Equal(t, http.StatusBadRequest, occupiedAddress.Code)
	assert.Contains(t, occupiedAddress.Body.String(), "Этот адрес уже используется")
	requested := change("alice.new@example.test", h.memberPassword)
	require.Equal(t, http.StatusSeeOther, requested.Code)
	assert.Equal(t, "/profile?message=email-change-requested", requested.Header().Get("Location"))
	mailCalls := h.setupMailer.snapshotCalls()
	var confirmationMail mailCall
	for _, call := range mailCalls {
		if call.Kind == "email-change" {
			confirmationMail = call
		}
	}
	require.NotEmpty(t, confirmationMail.Link)
	assert.Equal(t, "alice.new@example.test", confirmationMail.Recipient)
	assert.Equal(t, "alice@example.test", h.member.Email, "the old address remains current until confirmation")
	assert.Equal(t, http.StatusSeeOther, loginPasswordResponse(t, h.handler, h.member.Email, h.memberPassword).Code)
	assert.Equal(t, http.StatusUnauthorized, loginPasswordResponse(t, h.handler, "alice.new@example.test", h.memberPassword).Code)

	var keySaltBefore []byte
	require.NoError(t, h.db.QueryRowContext(context.Background(), `SELECT key_salt FROM accounts WHERE id = ?`, h.member.AccountID).Scan(&keySaltBefore))
	linkToken := func(link string) string {
		t.Helper()
		parsed, err := url.Parse(link)
		require.NoError(t, err)
		return parsed.Query().Get("token")
	}
	token := linkToken(confirmationMail.Link)
	confirmationURL := "/profile/email/confirm?token=" + url.QueryEscape(token)
	confirmation := serve(t, h.handler, http.MethodGet, confirmationURL, "", nil)
	require.Equal(t, http.StatusOK, confirmation.Code)
	assert.Contains(t, confirmation.Body.String(), "a***@example.test")
	assert.Contains(t, confirmation.Body.String(), `action="/profile/email/confirm"`)
	assert.NotContains(t, confirmation.Body.String(), "alice.new@example.test")
	var emailBeforePost string
	var pendingBeforePost int
	require.NoError(t, h.db.QueryRowContext(context.Background(), `SELECT email FROM accounts WHERE id = ?`, h.member.AccountID).Scan(&emailBeforePost))
	require.NoError(t, h.db.QueryRowContext(context.Background(), `SELECT count(*) FROM email_change_requests WHERE account_id = ?`, h.member.AccountID).Scan(&pendingBeforePost))
	assert.Equal(t, "alice@example.test", emailBeforePost)
	assert.Equal(t, 1, pendingBeforePost, "GET must not consume the email change request")
	postConfirm := serve(t, h.handler, http.MethodPost, "/profile/email/confirm", url.Values{"token": {token}}.Encode(), nil)
	require.Equal(t, http.StatusSeeOther, postConfirm.Code)
	assert.Equal(t, "/login?message=email-updated", postConfirm.Header().Get("Location"))
	updatedCalls := h.setupMailer.snapshotCalls()
	require.Len(t, updatedCalls, 4)
	var notice mailCall
	for _, call := range updatedCalls {
		if call.Kind == "email-changed-notice" {
			notice = call
		}
	}
	assert.Equal(t, "alice@example.test", notice.Recipient)
	assert.Equal(t, "alice.new@example.test", notice.NewEmail)
	assert.Equal(t, http.StatusUnauthorized, loginPasswordResponse(t, h.handler, h.member.Email, h.memberPassword).Code, "login with old address fails after confirmation")
	newLogin := loginPasswordResponse(t, h.handler, "alice.new@example.test", h.memberPassword)
	require.Equal(t, http.StatusSeeOther, newLogin.Code, newLogin.Body.String())
	for _, stale := range []*http.Cookie{firstSession, secondSession} {
		response := serve(t, h.handler, http.MethodGet, "/profile", "", []*http.Cookie{stale})
		assert.Equal(t, http.StatusSeeOther, response.Code, "previous session must be revoked")
		assert.Equal(t, "/login", response.Header().Get("Location"))
	}
	var keySaltAfter []byte
	require.NoError(t, h.db.QueryRowContext(context.Background(), `SELECT key_salt FROM accounts WHERE id = ?`, h.member.AccountID).Scan(&keySaltAfter))
	assert.Equal(t, keySaltBefore, keySaltAfter, "email changes must not rotate the anonymity key salt")
	personalKeyBefore, err := h.passwordAuth.Authenticate(context.Background(), "alice.new@example.test", h.memberPassword, "192.0.2.10")
	require.NoError(t, err)
	assert.Equal(t, keySaltBefore, personalKeyBefore.KeySalt)
	key, err := testPasswordHasher{}.DerivePersonalKey(h.memberPassword, keySaltBefore)
	require.NoError(t, err)
	assert.Equal(t, key, personalKeyBefore.PersonalKey)
	reused := serve(t, h.handler, http.MethodPost, "/profile/email/confirm", url.Values{"token": {token}}.Encode(), nil)
	assert.Equal(t, http.StatusBadRequest, reused.Code)
	assert.Contains(t, reused.Body.String(), "Ссылка недействительна")
}

func TestSelfServiceEmailChangeLinkExpires(t *testing.T) {
	t.Parallel()
	h := newHarness(t, &fakeMailer{enabled: true})
	cookie := loginPassword(t, h.handler, h.member.Email, h.memberPassword)
	profile := serve(t, h.handler, http.MethodGet, "/profile", "", []*http.Cookie{cookie})
	form := url.Values{"csrf": {csrfValueFrom(t, profile.Body.String())}, "new_email": {"alice.new@example.test"}, "current_password": {h.memberPassword}}
	requested := serve(t, h.handler, http.MethodPost, "/profile/email", form.Encode(), []*http.Cookie{cookie})
	require.Equal(t, http.StatusSeeOther, requested.Code)
	var link string
	for _, call := range h.setupMailer.snapshotCalls() {
		if call.Kind == "email-change" {
			link = call.Link
		}
	}
	require.NotEmpty(t, link)
	parsed, err := url.Parse(link)
	require.NoError(t, err)
	h.advance(time.Hour + time.Second)
	response := serve(t, h.handler, http.MethodGet, "/profile/email/confirm?token="+url.QueryEscape(parsed.Query().Get("token")), "", nil)
	assert.Equal(t, http.StatusBadRequest, response.Code)
	assert.Contains(t, response.Body.String(), "Ссылка недействительна")
	assert.Contains(t, response.Body.String(), "Подтверждение нового email")
}

func TestEmailChangeConfirmationShowsOccupiedAddressInPage(t *testing.T) {
	t.Parallel()
	h := newHarness(t, &fakeMailer{enabled: true})
	cookie := loginPassword(t, h.handler, h.member.Email, h.memberPassword)
	profile := serve(t, h.handler, http.MethodGet, "/profile", "", []*http.Cookie{cookie})
	form := url.Values{"csrf": {csrfValueFrom(t, profile.Body.String())}, "new_email": {"alice.new@example.test"}, "current_password": {h.memberPassword}}
	requested := serve(t, h.handler, http.MethodPost, "/profile/email", form.Encode(), []*http.Cookie{cookie})
	require.Equal(t, http.StatusSeeOther, requested.Code)
	var link string
	for _, call := range h.setupMailer.snapshotCalls() {
		if call.Kind == "email-change" {
			link = call.Link
		}
	}
	require.NotEmpty(t, link)
	parsed, err := url.Parse(link)
	require.NoError(t, err)
	token := parsed.Query().Get("token")
	_, err = h.db.ExecContext(context.Background(), `UPDATE accounts SET email = ? WHERE id = (SELECT id FROM accounts WHERE email = 'admin@example.test')`, "alice.new@example.test")
	require.NoError(t, err)
	get := serve(t, h.handler, http.MethodGet, "/profile/email/confirm?token="+url.QueryEscape(token), "", nil)
	assert.Equal(t, http.StatusConflict, get.Code)
	assert.Contains(t, get.Body.String(), "Этот адрес уже используется")
	assert.Contains(t, get.Body.String(), "a***@example.test")
	post := serve(t, h.handler, http.MethodPost, "/profile/email/confirm", url.Values{"token": {token}}.Encode(), nil)
	assert.Equal(t, http.StatusConflict, post.Code)
	assert.Contains(t, post.Body.String(), "Этот адрес уже используется")
}

func TestAdminRosterAndMemberProfileEditing(t *testing.T) {
	t.Parallel()
	h := newHarness(t, &fakeMailer{})
	adminCookie := loginAdmin(t, h.handler, h.adminPassword)

	roster := serve(t, h.handler, http.MethodGet, "/admin/members", "", []*http.Cookie{adminCookie})
	require.Equal(t, http.StatusOK, roster.Code)
	assert.Contains(t, roster.Body.String(), `<h1 id="active-roster-title">Активные участники (2)</h1>`)
	assert.Contains(t, roster.Body.String(), `href="/admin/members/new"`)
	assert.Contains(t, roster.Body.String(), `<caption class="visually-hidden">Участники</caption>`)
	assert.NotContains(t, roster.Body.String(), `<table class="roster-table" aria-label=`)
	assert.Contains(t, roster.Body.String(), `href="/admin/members/`+string(h.admin.ID)+`"`)
	assert.Contains(t, roster.Body.String(), `href="/admin/members/`+string(h.member.ID)+`"`)
	assert.NotContains(t, roster.Body.String(), h.admin.Email)
	assert.NotContains(t, roster.Body.String(), h.member.Email)
	assert.NotContains(t, roster.Body.String(), `action="/admin/members/`)
	assert.NotContains(t, roster.Body.String(), `data-roster-name-popover`)

	memberPath := "/admin/members/" + string(h.member.ID)
	detail := serve(t, h.handler, http.MethodGet, memberPath, "", []*http.Cookie{adminCookie})
	require.Equal(t, http.StatusOK, detail.Code)
	assert.Contains(t, detail.Body.String(), `name="display_name" value="Alice"`)
	assert.Contains(t, detail.Body.String(), `name="job_title" value=""`)
	assert.Contains(t, detail.Body.String(), `name="confluence_user" value=""`)
	assert.Contains(t, detail.Body.String(), `data-member-email>alice@example.test</span>`)
	assert.Contains(t, detail.Body.String(), `action="`+memberPath+`/profile"`)
	assert.Contains(t, detail.Body.String(), `>Сохранить</button>`)
	assert.NotContains(t, detail.Body.String(), `>Отправить письмо ещё раз</button>`)
	assert.Contains(t, detail.Body.String(), `>Сделать администратором</button>`)
	assert.Contains(t, detail.Body.String(), `>Переместить в архив</a>`)
	assert.Contains(t, detail.Body.String(), `class="site-user-name" href="/profile" title="`+h.admin.DisplayName+`">`+h.admin.DisplayName+`</a>`)
	assert.NotContains(t, detail.Body.String(), `class="site-user-name" href="/profile" title="Alice">Alice</a>`)

	form := url.Values{
		"csrf":         {csrfValueFrom(t, detail.Body.String())},
		"display_name": {"Alice Updated"}, "job_title": {"Quality engineer"}, "confluence_user": {"alice.user"},
	}
	updated := serve(t, h.handler, http.MethodPost, memberPath+"/profile", form.Encode(), []*http.Cookie{adminCookie})
	require.Equal(t, http.StatusSeeOther, updated.Code)
	assert.Equal(t, memberPath+"?notice=profile-updated", updated.Header().Get("Location"))
	updatedPage := serve(t, h.handler, http.MethodGet, updated.Header().Get("Location"), "", []*http.Cookie{adminCookie})
	assert.Contains(t, updatedPage.Body.String(), "Alice Updated")
	assert.Contains(t, updatedPage.Body.String(), "Данные участника обновлены")
	assert.Contains(t, updatedPage.Body.String(), `name="job_title" value="Quality engineer"`)
	assert.Contains(t, updatedPage.Body.String(), `name="confluence_user" value="alice.user"`)
	var name, email, jobTitle, confluenceUser string
	require.NoError(t, h.db.QueryRowContext(context.Background(), `SELECT m.display_name, a.email, m.job_title, m.confluence_user FROM team_members m JOIN accounts a ON a.id=m.account_id WHERE m.id = ?`, h.member.ID).Scan(&name, &email, &jobTitle, &confluenceUser))
	assert.Equal(t, "Alice Updated", name)
	assert.Equal(t, "alice@example.test", email, "administrator must not change a member email")
	assert.Equal(t, "Quality engineer", jobTitle)
	assert.Equal(t, "alice.user", confluenceUser)

	invalidTitle := url.Values{"csrf": {csrfValueFrom(t, updatedPage.Body.String())}, "display_name": {"Alice Preserved"}, "job_title": {strings.Repeat("x", app.MaxMemberJobTitleRunes+1)}, "confluence_user": {"valid.user"}}
	invalid := serve(t, h.handler, http.MethodPost, memberPath+"/profile", invalidTitle.Encode(), []*http.Cookie{adminCookie})
	assert.Equal(t, http.StatusBadRequest, invalid.Code)
	assert.Contains(t, invalid.Body.String(), `name="display_name" value="Alice Preserved"`)
	assert.Contains(t, invalid.Body.String(), `name="job_title" value="`+strings.Repeat("x", app.MaxMemberJobTitleRunes+1)+`"`)
	assert.Contains(t, invalid.Body.String(), `name="confluence_user" value="valid.user"`)
	assert.Contains(t, invalid.Body.String(), `id="admin-member-job-title" name="job_title"`)
	assert.Contains(t, invalid.Body.String(), `aria-invalid="true" aria-describedby="admin-member-job-title-error"`)
	assert.Contains(t, invalid.Body.String(), `id="admin-member-job-title-error" class="field-error" role="alert"`)
	invalidConfluence := url.Values{"csrf": {csrfValueFrom(t, updatedPage.Body.String())}, "display_name": {"Alice Preserved"}, "job_title": {"Engineer"}, "confluence_user": {"bad+login"}}
	invalidLogin := serve(t, h.handler, http.MethodPost, memberPath+"/profile", invalidConfluence.Encode(), []*http.Cookie{adminCookie})
	assert.Equal(t, http.StatusBadRequest, invalidLogin.Code)
	assert.Contains(t, invalidLogin.Body.String(), "bad&#43;login")

	participant, participantCSRF := participantSession(t, &h, h.team.ID, h.member.ID)
	forbidden := serve(t, h.handler, http.MethodPost, memberPath+"/profile", url.Values{
		"csrf": {participantCSRF}, "display_name": {"Alice"}, "job_title": {"Writer"}, "confluence_user": {"alice"},
	}.Encode(), []*http.Cookie{participant})
	assert.Equal(t, http.StatusForbidden, forbidden.Code)
	for _, oldRoute := range []string{memberPath + "/name", memberPath + "/job-title"} {
		assert.Equal(t, http.StatusNotFound, serve(t, h.handler, http.MethodPost, oldRoute, "", []*http.Cookie{adminCookie}).Code)
	}
	assert.Equal(t, http.StatusNotFound, serve(t, h.handler, http.MethodGet, memberPath+"/edit", "", []*http.Cookie{adminCookie}).Code)
}

func TestAdminMemberPageAccessAndRoleRedirects(t *testing.T) {
	t.Parallel()
	h := newHarness(t, &fakeMailer{})
	adminCookie := loginAdmin(t, h.handler, h.adminPassword)
	memberCookie, _ := participantSession(t, &h, h.team.ID, h.member.ID)
	memberPath := "/admin/members/" + string(h.member.ID)
	require.Equal(t, http.StatusOK, serve(t, h.handler, http.MethodGet, memberPath, "", []*http.Cookie{adminCookie}).Code)
	assert.Equal(t, http.StatusNotFound, serve(t, h.handler, http.MethodGet, memberPath, "", []*http.Cookie{memberCookie}).Code)

	otherTeam, err := h.teams.CreateTeam(context.Background(), "Other Admin Team")
	require.NoError(t, err)
	foreignAdmin, err := h.teams.AddMember(context.Background(), otherTeam.ID, "Foreign Admin", "foreign-admin@example.test")
	require.NoError(t, err)
	require.NoError(t, h.teams.SetMemberAdmin(context.Background(), otherTeam.ID, foreignAdmin.ID, true))
	foreignSession, _ := participantSession(t, &h, otherTeam.ID, foreignAdmin.ID)
	assert.Equal(t, http.StatusNotFound, serve(t, h.handler, http.MethodGet, memberPath, "", []*http.Cookie{foreignSession}).Code)
	assert.Equal(t, http.StatusNotFound, serve(t, h.handler, http.MethodGet, "/admin/members/"+string(foreignAdmin.ID), "", []*http.Cookie{adminCookie}).Code)
	assert.Equal(t, http.StatusNotFound, serve(t, h.handler, http.MethodGet, "/admin/members/"+string(domain.NewID()), "", []*http.Cookie{adminCookie}).Code)

	csrf := csrfFrom(t, h.handler, adminCookie)
	grant := serve(t, h.handler, http.MethodPost, memberPath+"/admin", url.Values{
		"csrf": {csrf}, "is_admin": {"true"},
	}.Encode(), []*http.Cookie{adminCookie})
	require.Equal(t, http.StatusSeeOther, grant.Code)
	assert.Equal(t, memberPath+"?notice=admin-granted", grant.Header().Get("Location"))
	grantedPage := serve(t, h.handler, http.MethodGet, grant.Header().Get("Location"), "", []*http.Cookie{adminCookie})
	assert.Contains(t, grantedPage.Body.String(), "Права администратора выданы")

	revoke := serve(t, h.handler, http.MethodPost, memberPath+"/admin", url.Values{
		"csrf": {csrf}, "is_admin": {"false"},
	}.Encode(), []*http.Cookie{adminCookie})
	require.Equal(t, http.StatusSeeOther, revoke.Code)
	assert.Equal(t, memberPath+"?notice=admin-removed", revoke.Header().Get("Location"))
	assert.Contains(t, serve(t, h.handler, http.MethodGet, revoke.Header().Get("Location"), "", []*http.Cookie{adminCookie}).Body.String(), "Права администратора сняты")

	lastAdmin := serve(t, h.handler, http.MethodPost, "/admin/members/"+string(h.admin.ID)+"/admin", url.Values{
		"csrf": {csrf}, "is_admin": {"false"},
	}.Encode(), []*http.Cookie{adminCookie})
	assert.Equal(t, http.StatusConflict, lastAdmin.Code)
	assert.Contains(t, lastAdmin.Body.String(), "В команде должен остаться хотя бы один администратор")
	assert.Contains(t, lastAdmin.Body.String(), `class="admin-member-page"`)
	selfArchive := serve(t, h.handler, http.MethodPost, "/admin/members/"+string(h.admin.ID)+"/archive", url.Values{"csrf": {csrf}}.Encode(), []*http.Cookie{adminCookie})
	assert.Equal(t, http.StatusConflict, selfArchive.Code)

	archived := serve(t, h.handler, http.MethodPost, memberPath+"/archive", url.Values{"csrf": {csrf}}.Encode(), []*http.Cookie{adminCookie})
	require.Equal(t, http.StatusSeeOther, archived.Code)
	assert.Equal(t, "/admin/members?notice=member-archived", archived.Header().Get("Location"))
	rosterAfterArchive := serve(t, h.handler, http.MethodGet, archived.Header().Get("Location"), "", []*http.Cookie{adminCookie})
	assert.Contains(t, rosterAfterArchive.Body.String(), "Участник архивирован")
	assert.Equal(t, http.StatusNotFound, serve(t, h.handler, http.MethodGet, memberPath, "", []*http.Cookie{adminCookie}).Code)
}

func TestAdminMemberActivationResendVisibilityAndArchivedGuard(t *testing.T) {
	t.Parallel()
	mailer := &fakeMailer{enabled: true}
	h := newHarness(t, mailer)
	adminCookie := loginAdmin(t, h.handler, h.adminPassword)

	member, err := h.teams.AddMember(context.Background(), h.team.ID, "Pending Activation", "pending-activation@example.test")
	require.NoError(t, err)
	require.NoError(t, h.passwordAuth.CreateActivation(context.Background(), &member, "http://example.test"))
	memberPath := "/admin/members/" + string(member.ID)
	page := serve(t, h.handler, http.MethodGet, memberPath, "", []*http.Cookie{adminCookie})
	require.Equal(t, http.StatusOK, page.Code)
	assert.Contains(t, page.Body.String(), `action="`+memberPath+`/activation"`)
	assert.Contains(t, page.Body.String(), `>Отправить письмо ещё раз</button>`)
	assert.Contains(t, page.Body.String(), `>Не подтверждена</span>`)

	beforeResend := len(mailer.snapshotCalls())
	resend := serve(t, h.handler, http.MethodPost, memberPath+"/activation", url.Values{
		"csrf": {csrfFrom(t, h.handler, adminCookie)},
	}.Encode(), []*http.Cookie{adminCookie})
	require.Equal(t, http.StatusOK, resend.Code)
	assert.Contains(t, resend.Body.String(), "Письмо активации отправлено")
	assert.Len(t, mailer.snapshotCalls(), beforeResend+1)
	assert.Equal(t, member.Email, mailer.snapshotCalls()[len(mailer.snapshotCalls())-1].Recipient)

	activation := mailer.snapshotCalls()[len(mailer.snapshotCalls())-1]
	_, err = h.passwordAuth.Activate(context.Background(), latestRequestID(t, mailer.snapshotCalls()), activation.Code, "Pending-Activation-Password-2026!")
	require.NoError(t, err)
	activePage := serve(t, h.handler, http.MethodGet, memberPath, "", []*http.Cookie{adminCookie})
	require.Equal(t, http.StatusOK, activePage.Code)
	assert.NotContains(t, activePage.Body.String(), `action="`+memberPath+`/activation"`)
	activeResend := serve(t, h.handler, http.MethodPost, memberPath+"/activation", url.Values{
		"csrf": {csrfFrom(t, h.handler, adminCookie)},
	}.Encode(), []*http.Cookie{adminCookie})
	assert.Equal(t, http.StatusConflict, activeResend.Code)
	assert.Contains(t, activeResend.Body.String(), "Аккаунт уже активирован")

	archived, err := h.teams.AddMember(context.Background(), h.team.ID, "Archived Pending", "archived-pending@example.test")
	require.NoError(t, err)
	require.NoError(t, h.passwordAuth.CreateActivation(context.Background(), &archived, "http://example.test"))
	require.NoError(t, h.teams.ArchiveMember(context.Background(), h.team.ID, archived.ID))
	archivedPath := "/admin/members/" + string(archived.ID)
	assert.Equal(t, http.StatusNotFound, serve(t, h.handler, http.MethodGet, archivedPath, "", []*http.Cookie{adminCookie}).Code)
	beforeArchivedResend := len(mailer.snapshotCalls())
	archivedResend := serve(t, h.handler, http.MethodPost, archivedPath+"/activation", url.Values{
		"csrf": {csrfFrom(t, h.handler, adminCookie)},
	}.Encode(), []*http.Cookie{adminCookie})
	assert.Equal(t, http.StatusNotFound, archivedResend.Code)
	assert.Len(t, mailer.snapshotCalls(), beforeArchivedResend, "archived members must not receive activation emails")
}

func TestMemberTitleAndAboutPermissions(t *testing.T) {
	t.Parallel()
	h := newHarness(t, &fakeMailer{})
	admin := loginAdmin(t, h.handler, h.adminPassword)
	memberCookie, memberCSRF := participantSession(t, &h, h.team.ID, h.member.ID)
	memberPath := "/admin/members/" + string(h.member.ID)
	adminCSRF := csrfFrom(t, h.handler, admin)
	title := serve(t, h.handler, http.MethodPost, memberPath+"/profile", url.Values{
		"csrf": {adminCSRF}, "display_name": {"Alice"}, "job_title": {"  QA\nEngineer  "}, "confluence_user": {""},
	}.Encode(), []*http.Cookie{admin})
	require.Equal(t, http.StatusSeeOther, title.Code)
	memberPage := serve(t, h.handler, http.MethodGet, memberPath, "", []*http.Cookie{admin})
	assert.Contains(t, memberPage.Body.String(), "QA Engineer")
	assert.Equal(t, http.StatusNotFound, serve(t, h.handler, http.MethodGet, memberPath, "", []*http.Cookie{memberCookie}).Code)
	assert.Equal(t, http.StatusForbidden, serve(t, h.handler, http.MethodPost, memberPath+"/profile", url.Values{
		"csrf": {memberCSRF}, "display_name": {"Alice"}, "job_title": {"Writer"}, "confluence_user": {""},
	}.Encode(), []*http.Cookie{memberCookie}).Code)
	about := serve(t, h.handler, http.MethodPost, "/profile/about", url.Values{
		"csrf": {memberCSRF}, "about": {"  I like\nclear notes.  "},
	}.Encode(), []*http.Cookie{memberCookie})
	require.Equal(t, http.StatusSeeOther, about.Code)
	profile := serve(t, h.handler, http.MethodGet, "/profile", "", []*http.Cookie{memberCookie})
	assert.Contains(t, profile.Body.String(), "I like clear notes.")
	assert.Contains(t, profile.Body.String(), "QA Engineer")
	invalidAbout := serve(t, h.handler, http.MethodPost, "/profile/about", url.Values{
		"csrf": {memberCSRF}, "about": {strings.Repeat("x", app.MaxMemberAboutRunes+1)},
	}.Encode(), []*http.Cookie{memberCookie})
	assert.Equal(t, http.StatusBadRequest, invalidAbout.Code)
	assert.Contains(t, invalidAbout.Body.String(), `class="feedback feedback--error" role="alert"`)
	assert.Contains(t, invalidAbout.Body.String(), `aria-invalid="true" aria-describedby="profile-about-error"`)
	assert.Contains(t, invalidAbout.Body.String(), `id="profile-about-error" class="field-error" role="alert"`)
	adminWriteAbout := serve(t, h.handler, http.MethodPost, memberPath+"/about/clear", url.Values{
		"csrf": {adminCSRF}, "about": {"must not be accepted"},
	}.Encode(), []*http.Cookie{admin})
	assert.Equal(t, http.StatusForbidden, adminWriteAbout.Code)
	clearAbout := serve(t, h.handler, http.MethodPost, memberPath+"/about/clear", url.Values{"csrf": {adminCSRF}}.Encode(), []*http.Cookie{admin})
	require.Equal(t, http.StatusSeeOther, clearAbout.Code)
	assert.Equal(t, "about-cleared", strings.TrimPrefix(clearAbout.Header().Get("Location"), memberPath+"?notice="))
	cleared := serve(t, h.handler, http.MethodGet, memberPath, "", []*http.Cookie{admin})
	assert.Contains(t, cleared.Body.String(), "Не указано")
}

func TestConfluenceUserIsAdminOnlyAndValidated(t *testing.T) {
	t.Parallel()
	h := newHarness(t, &fakeMailer{})
	adminCookie := loginAdmin(t, h.handler, h.adminPassword)
	memberCookie, memberCSRF := participantSession(t, &h, h.team.ID, h.member.ID)
	memberPath := "/admin/members/" + string(h.member.ID)
	page := serve(t, h.handler, http.MethodGet, memberPath, "", []*http.Cookie{adminCookie})
	require.Equal(t, http.StatusOK, page.Code)
	assert.Contains(t, page.Body.String(), "name=\"confluence_user\"")
	profile := serve(t, h.handler, http.MethodGet, "/profile", "", []*http.Cookie{adminCookie})
	require.Equal(t, http.StatusOK, profile.Code)
	assert.NotContains(t, profile.Body.String(), "Confluence")
	settingsUpdate := serve(t, h.handler, http.MethodPost, memberPath+"/profile", url.Values{
		"csrf": {csrfFrom(t, h.handler, adminCookie)}, "display_name": {h.member.DisplayName}, "job_title": {""}, "confluence_user": {"alice.user"},
	}.Encode(), []*http.Cookie{adminCookie})
	require.Equal(t, http.StatusSeeOther, settingsUpdate.Code)
	settingsPage := serve(t, h.handler, http.MethodGet, memberPath, "", []*http.Cookie{adminCookie})
	assert.Contains(t, settingsPage.Body.String(), `name="confluence_user" value="alice.user"`)
	profile = serve(t, h.handler, http.MethodGet, "/profile", "", []*http.Cookie{adminCookie})
	require.Equal(t, http.StatusOK, profile.Code)
	assert.NotContains(t, profile.Body.String(), "alice.user")
	invalid := serve(t, h.handler, http.MethodPost, memberPath+"/profile", url.Values{
		"csrf": {csrfFrom(t, h.handler, adminCookie)}, "display_name": {h.member.DisplayName}, "job_title": {""}, "confluence_user": {"alice+user"},
	}.Encode(), []*http.Cookie{adminCookie})
	assert.Equal(t, http.StatusBadRequest, invalid.Code)
	assert.Contains(t, invalid.Body.String(), "alice&#43;user")
	settingsForbidden := serve(t, h.handler, http.MethodPost, memberPath+"/profile", url.Values{
		"csrf": {memberCSRF}, "display_name": {h.member.DisplayName}, "job_title": {""}, "confluence_user": {"alice.user"},
	}.Encode(), []*http.Cookie{memberCookie})
	assert.Equal(t, http.StatusForbidden, settingsForbidden.Code)
}

func TestLogoutClearsSessionWithoutEditTokenCookies(t *testing.T) {
	t.Parallel()
	h := newHarness(t, &fakeMailer{})
	admin := loginAdmin(t, h.handler, h.password)
	create := url.Values{"csrf": {csrfFrom(t, h.handler, admin)}, "title": {"Logout"}, "facilitator_member_id": {string(h.member.ID)}}
	created := serve(t, h.handler, http.MethodPost, "/retrospectives", create.Encode(), []*http.Cookie{admin})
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
	assert.Equal(t, -1, findCookie(t, response).MaxAge)
	assertNoEditTokenCookie(t, response)
}

type harness struct {
	db             *sql.DB
	teams          app.TeamService
	passwordAuth   *app.PasswordAuthService
	retros         app.RetroService
	events         *sseadapter.Hub
	team           app.Team
	admin          app.Member
	member         app.Member
	password       string
	adminPassword  string
	memberPassword string
	setupMailer    *fakeMailer
	credentials    map[domain.ID]string
	handler        http.Handler
	advance        func(time.Duration)
	now            func() time.Time
}

func newTestTeamService(repository app.TeamRepository) app.TeamService {
	return app.NewTeamService(repository)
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

func (testPasswordHasher) DerivePersonalKey(password string, salt []byte) (app.PersonalKey, error) {
	input := append(append([]byte(nil), salt...), []byte(password)...)
	return app.PersonalKey(sha256.Sum256(input)), nil
}

func testPasswordDigest(salt []byte, password string) [sha256.Size]byte {
	input := make([]byte, len(salt)+len(password))
	copy(input, salt)
	copy(input[len(salt):], password)
	return sha256.Sum256(input)
}

func createTeam(t *testing.T, teams app.TeamService, name string) app.Team {
	t.Helper()
	team, err := teams.CreateTeam(context.Background(), name)
	require.NoError(t, err, "create test team through team service")
	return team
}

func newHarness(t *testing.T, mailer *fakeMailer) harness {
	t.Helper()
	ctx := context.Background()
	db, err := sqlite.Open(ctx, t.TempDir()+"/web.db")
	require.NoError(t, err)
	t.Cleanup(func() { _ = db.Close() })
	require.NoError(t, sqlite.Migrate(ctx, db))
	repository := sqlite.NewTeamRepository(db)
	teams := newTestTeamService(repository)
	setupMailer := mailer
	if setupMailer == nil || !setupMailer.enabled {
		setupMailer = &fakeMailer{enabled: true}
	}
	clockMu := sync.Mutex{}
	clockNow := time.Now().UTC()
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
	passwordAuth := app.NewPasswordAuthService(repository, testPasswordHasher{}, setupMailer, app.NewLoginRateLimiter(), now)
	team, admin, adminCode, err := passwordAuth.CreateFirstAdmin(ctx, "Example Team", "Administrator", "admin@example.test", "http://example.test")
	require.NoError(t, err)
	adminPassword := "Password-Admin-Test-2026!"
	_, err = passwordAuth.Activate(ctx, latestRequestID(t, setupMailer.snapshotCalls()), adminCode, adminPassword)
	require.NoError(t, err)
	member, err := teams.AddMember(ctx, team.ID, "Alice", " Alice@Example.test ")
	require.NoError(t, err)
	require.NoError(t, passwordAuth.CreateActivation(ctx, &member, "http://example.test"))
	activation := setupMailer.snapshotCalls()[len(setupMailer.snapshotCalls())-1]
	memberPassword := "Password-Member-Test-2026!"
	_, err = passwordAuth.Activate(ctx, latestRequestID(t, setupMailer.snapshotCalls()), activation.Code, memberPassword)
	require.NoError(t, err)

	events := sseadapter.NewHub()
	retros := app.NewRetroService(sqlite.NewRetroRepository(db), teams, events, app.NewCreationRateLimiter(now))
	var handlerMailer app.CredentialMailer = app.DisabledMailer{}
	if mailer != nil {
		handlerMailer = mailer
	}
	handler, err := webadapter.NewHandler(teams, handlerMailer, passwordAuth, app.NewAvatarService(teams, repository), retros, events, testCookieSecret, "http://example.test")
	require.NoError(t, err, "NewHandler")
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 4*time.Second)
		defer cancel()
		assert.NoError(t, events.Shutdown(ctx))
	})
	return harness{db: db, teams: teams, passwordAuth: passwordAuth, retros: retros, events: events, team: team, admin: admin, member: member, password: adminPassword, adminPassword: adminPassword, memberPassword: memberPassword, setupMailer: setupMailer, credentials: map[domain.ID]string{admin.ID: adminPassword, member.ID: memberPassword}, handler: handler, advance: advance, now: now}
}

func latestRequestID(t *testing.T, calls []mailCall) string {
	t.Helper()
	require.NotEmpty(t, calls)
	return tokenFromLink(t, calls[len(calls)-1].Link)
}

func loginPasswordResponse(t *testing.T, handler http.Handler, email, password string) *httptest.ResponseRecorder {
	t.Helper()
	page := serve(t, handler, http.MethodGet, "/login", "", nil)
	cookie := findCookie(t, page)
	form := url.Values{"csrf": {csrfValueFrom(t, page.Body.String())}, "email": {email}, "password": {password}}
	return serve(t, handler, http.MethodPost, "/login", form.Encode(), []*http.Cookie{cookie})
}

func loginPassword(t *testing.T, handler http.Handler, email, password string) *http.Cookie {
	t.Helper()
	response := loginPasswordResponse(t, handler, email, password)
	require.Equal(t, http.StatusSeeOther, response.Code, response.Body.String())
	return findCookie(t, response)
}

func loginAdmin(t *testing.T, handler http.Handler, password string) *http.Cookie {
	t.Helper()
	return loginPassword(t, handler, "admin@example.test", password)
}

func authCookie(t *testing.T, role string, expires time.Time, csrf string) *http.Cookie {
	t.Helper()
	payload, err := json.Marshal(map[string]any{"r": role, "c": csrf, "e": expires.Unix()})
	require.NoError(t, err)
	mac := hmac.New(sha256.New, []byte(testCookieSecret))
	_, err = mac.Write([]byte("kudoretro/session-cookie/aes-256-gcm/v1"))
	require.NoError(t, err)
	block, err := aes.NewCipher(mac.Sum(nil))
	require.NoError(t, err)
	aead, err := cipher.NewGCM(block)
	require.NoError(t, err)
	nonce := make([]byte, aead.NonceSize())
	_, err = rand.Read(nonce)
	require.NoError(t, err)
	sealed := aead.Seal(nonce, nonce, payload, []byte("kudoretro_session"))
	return &http.Cookie{Name: "kudoretro_session", Value: base64.RawURLEncoding.EncodeToString(sealed), Path: "/", HttpOnly: true, Secure: true, SameSite: http.SameSiteLaxMode}
}

func expiredAuthCookie(t *testing.T, role string) *http.Cookie {
	t.Helper()
	return authCookie(t, role, time.Now().Add(-time.Minute), "stale-csrf")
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

func findCookie(t *testing.T, response *httptest.ResponseRecorder) *http.Cookie {
	t.Helper()
	for _, cookie := range response.Result().Cookies() {
		if cookie.Name == "kudoretro_session" {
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
	return parsed.Query().Get("request")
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
	assert.Contains(t, profile.Body.String(), `>Удалить фото</button>`)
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
	otherTeam := createTeam(t, h.teams, "Other avatar team")
	otherMember, err := h.teams.AddMember(context.Background(), otherTeam.ID, "Other Person", "other@example.com")
	require.NoError(t, err)
	otherCookie, _ := participantSession(t, &h, otherTeam.ID, otherMember.ID)
	assert.Equal(t, http.StatusNotFound, serve(t, h.handler, http.MethodGet, avatarPath, "", []*http.Cookie{otherCookie}).Code)
	admin := loginAdmin(t, h.handler, h.password)
	adminDelete := serve(t, h.handler, http.MethodPost, "/admin/members/"+string(h.member.ID)+"/avatar/delete", url.Values{"csrf": {csrfFrom(t, h.handler, admin)}}.Encode(), []*http.Cookie{admin})
	assert.Equal(t, http.StatusNotFound, adminDelete.Code, "administrator avatar deletion route must be removed")
	assert.Equal(t, http.StatusOK, serve(t, h.handler, http.MethodGet, avatarPath, "", []*http.Cookie{participant}).Code, "removed admin route must leave the avatar unchanged")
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

func TestTeamManagerPrivilegesFollowActiveMembershipAndKeepLastAdmin(t *testing.T) {
	t.Parallel()
	h := newHarness(t, &fakeMailer{})
	adminSession := loginAdmin(t, h.handler, h.password)
	secondAdminSession := loginAdmin(t, h.handler, h.password)
	participantSessionCookie, _ := participantSession(t, &h, h.team.ID, h.member.ID)
	adminCSRF := csrfFrom(t, h.handler, adminSession)

	lastAdmin := serve(t, h.handler, http.MethodPost, "/admin/members/"+string(h.admin.ID)+"/admin", url.Values{
		"csrf": {adminCSRF}, "is_admin": {"false"},
	}.Encode(), []*http.Cookie{adminSession})
	require.Equal(t, http.StatusConflict, lastAdmin.Code)
	assert.Contains(t, lastAdmin.Body.String(), "В команде должен остаться хотя бы один администратор")
	lastAdminArchive := serve(t, h.handler, http.MethodPost, "/admin/members/"+string(h.admin.ID)+"/archive", url.Values{
		"csrf": {adminCSRF},
	}.Encode(), []*http.Cookie{adminSession})
	require.Equal(t, http.StatusConflict, lastAdminArchive.Code)
	assert.Contains(t, lastAdminArchive.Body.String(), "Нельзя архивировать свою учётную запись")

	ordinaryPage := serve(t, h.handler, http.MethodGet, "/team", "", []*http.Cookie{participantSessionCookie})
	require.Equal(t, http.StatusOK, ordinaryPage.Code)
	ordinaryCSRFMatch := regexp.MustCompile(`name="csrf-token" content="([^"]+)"`).FindStringSubmatch(ordinaryPage.Body.String())
	require.Len(t, ordinaryCSRFMatch, 2)
	ordinaryCSRF := ordinaryCSRFMatch[1]
	ordinaryResponse := serve(t, h.handler, http.MethodPost, "/admin/members", url.Values{
		"csrf": {ordinaryCSRF}, "members": {"Someone <someone@example.test>"},
	}.Encode(), []*http.Cookie{participantSessionCookie})
	assert.Equal(t, http.StatusForbidden, ordinaryResponse.Code, "ordinary participant must be denied direct team-management POST")

	createRetro := url.Values{"csrf": {adminCSRF}, "title": {"Membership permissions"}, "facilitator_member_id": {string(h.member.ID)}}
	created := serve(t, h.handler, http.MethodPost, "/retrospectives", createRetro.Encode(), []*http.Cookie{adminSession})
	require.Equal(t, http.StatusSeeOther, created.Code)
	retroID := strings.TrimPrefix(created.Header().Get("Location"), "/retrospectives/")

	promote := serve(t, h.handler, http.MethodPost, "/admin/members/"+string(h.member.ID)+"/admin", url.Values{
		"csrf": {adminCSRF}, "is_admin": {"true"},
	}.Encode(), []*http.Cookie{adminSession})
	require.Equal(t, http.StatusSeeOther, promote.Code)
	ownMemberPage := serve(t, h.handler, http.MethodGet, "/admin/members/"+string(h.admin.ID), "", []*http.Cookie{adminSession})
	require.Equal(t, http.StatusOK, ownMemberPage.Code)
	assert.Contains(t, ownMemberPage.Body.String(), `hx-post="/admin/members/`+string(h.admin.ID)+`/admin"`)
	assert.Contains(t, ownMemberPage.Body.String(), `hx-confirm="Снять права администратора у `+h.admin.DisplayName+`?"`)
	selfArchive := serve(t, h.handler, http.MethodPost, "/admin/members/"+string(h.admin.ID)+"/archive", url.Values{
		"csrf": {adminCSRF},
	}.Encode(), []*http.Cookie{adminSession})
	require.Equal(t, http.StatusConflict, selfArchive.Code)
	assert.Contains(t, selfArchive.Body.String(), "Нельзя архивировать свою учётную запись")
	demote := serve(t, h.handler, http.MethodPost, "/admin/members/"+string(h.admin.ID)+"/admin", url.Values{
		"csrf": {adminCSRF}, "is_admin": {"false"},
	}.Encode(), []*http.Cookie{adminSession})
	require.Equal(t, http.StatusSeeOther, demote.Code)
	assert.Equal(t, "/team?notice=admin-removed", demote.Header().Get("Location"))
	teamPage := serve(t, h.handler, http.MethodGet, demote.Header().Get("Location"), "", []*http.Cookie{adminSession})
	assert.Contains(t, teamPage.Body.String(), "Права администратора сняты")

	assert.Equal(t, http.StatusForbidden, serve(t, h.handler, http.MethodGet, "/admin/members", "", []*http.Cookie{secondAdminSession}).Code,
		"a second already-open session must lose team management access immediately")
	profile := serve(t, h.handler, http.MethodGet, "/profile", "", []*http.Cookie{secondAdminSession})
	assert.Equal(t, http.StatusOK, profile.Code, "demotion must not remove participant access")

	startVoting := url.Values{"csrf": {adminCSRF}, "budget": {"3"}}
	for _, action := range []struct {
		path string
		form url.Values
	}{
		{path: "/retrospectives", form: url.Values{"csrf": {adminCSRF}, "title": {"Unauthorized"}, "facilitator_member_id": {string(h.member.ID)}}},
		{path: "/retrospectives/" + retroID + "/reveal", form: url.Values{"csrf": {adminCSRF}}},
		{path: "/retrospectives/" + retroID + "/voting/start", form: startVoting},
		{path: "/retrospectives/" + retroID + "/voting/finish", form: startVoting},
	} {
		response := serve(t, h.handler, http.MethodPost, action.path, action.form.Encode(), []*http.Cookie{secondAdminSession})
		assert.Equal(t, http.StatusForbidden, response.Code, "demoted member must not retain leading rights at %s", action.path)
	}
}
