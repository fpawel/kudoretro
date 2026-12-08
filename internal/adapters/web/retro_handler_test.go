package web_test

import (
	"bufio"
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/fpawel/kudoretro/internal/adapters/sqlite"
	webadapter "github.com/fpawel/kudoretro/internal/adapters/web"
	"github.com/fpawel/kudoretro/internal/app"
	"github.com/fpawel/kudoretro/internal/domain"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func ownerTagForTest(retroID string, memberID, entryID domain.ID) string {
	mac := hmac.New(sha256.New, []byte(testCookieSecret))
	_, _ = mac.Write([]byte("owner-tag|" + retroID + "|" + string(memberID) + "|" + string(entryID)))
	return hex.EncodeToString(mac.Sum(nil))
}

func hasBoardColumnCount(markup string, columnID domain.ID, count int) bool {
	pattern := regexp.MustCompile(`(?s)<button\s+class="board-tab"[^>]*data-column-id="` + string(columnID) + `"[^>]*>.*?<span\s+class="board-tab-count"[^>]*>\s*` + fmt.Sprint(count) + `\s*</span>`)
	return pattern.MatchString(markup)
}

func boardTabSelected(markup, key string) bool {
	key = regexp.QuoteMeta(key)
	tab := regexp.MustCompile(`(?s)<button\s+class="board-tab"\s+id="tab-` + key + `"[^>]*aria-selected="true"`)
	panel := regexp.MustCompile(`(?s)<section\s+class="board-tab-panel"\s+id="panel-` + key + `"[^>]*>`)
	match := panel.FindString(markup)
	return tab.MatchString(markup) && match != "" && !strings.Contains(match, " hidden")
}

func assertNoEditTokenCookie(t *testing.T, response *httptest.ResponseRecorder) {
	t.Helper()
	for _, cookie := range response.Result().Cookies() {
		if strings.HasPrefix(cookie.Name, "kudoretro_cards_") {
			assert.Failf(t, "response set obsolete edit-token cookie %q", "", cookie.Name)
		}
	}
}

func TestOwnerTagsAllowCrossDeviceEditsAndIsolateParticipants(t *testing.T) {
	h := newHarness(t, &fakeMailer{})
	bob, err := h.teams.AddMember(context.Background(), h.team.ID, "Bob", "bob@example.com")
	if err != nil {
		require.NoError(t, err)
	}
	carol, err := h.teams.AddMember(context.Background(), h.team.ID, "Carol", "carol@example.com")
	if err != nil {
		require.NoError(t, err)
	}
	admin := loginAdmin(t, h.handler, h.team.Name, h.password)
	created := serve(t, h.handler, http.MethodPost, "/admin/retrospectives", url.Values{
		"csrf": {csrfFrom(t, h.handler, admin)}, "title": {"Owner tag isolation"}, "facilitator_member_id": {string(h.member.ID)},
	}.Encode(), []*http.Cookie{admin})
	if created.Code != http.StatusSeeOther {
		require.FailNowf(t, "create retro: %d %s", "", created.Code, created.Body.String())
	}
	retroID := strings.TrimPrefix(created.Header().Get("Location"), "/retrospectives/")
	path := "/retrospectives/" + retroID
	var cardColumn, kudosColumn string
	if err := h.db.QueryRow(`SELECT id FROM retro_columns WHERE retro_id=? AND kind='regular' LIMIT 1`, retroID).Scan(&cardColumn); err != nil {
		require.NoError(t, err)
	}
	if err := h.db.QueryRow(`SELECT id FROM retro_columns WHERE retro_id=? AND kind='kudos'`, retroID).Scan(&kudosColumn); err != nil {
		require.NoError(t, err)
	}
	aliceSession, aliceCSRF := participantSession(t, h, h.team.ID, h.member.ID)
	bobSession, bobCSRF := participantSession(t, h, h.team.ID, bob.ID)
	aliceBrowserA := []*http.Cookie{aliceSession}
	aliceCard := serve(t, h.handler, http.MethodPost, path+"/cards", url.Values{
		"csrf": {aliceCSRF}, "column_id": {cardColumn}, "body": {"Alice private card"},
	}.Encode(), aliceBrowserA)
	if aliceCard.Code != http.StatusSeeOther {
		require.FailNowf(t, "Alice creates card: %d %s", "", aliceCard.Code, aliceCard.Body.String())
	}
	assertNoEditTokenCookie(t, aliceCard)
	h.advance(app.CreationInterval)
	aliceKudos := serve(t, h.handler, http.MethodPost, path+"/kudos", url.Values{
		"csrf": {aliceCSRF}, "column_id": {kudosColumn}, "recipient_member_id": {string(bob.ID)}, "message": {"Alice private kudos"},
	}.Encode(), aliceBrowserA)
	if aliceKudos.Code != http.StatusSeeOther {
		require.FailNowf(t, "Alice creates kudos: %d %s", "", aliceKudos.Code, aliceKudos.Body.String())
	}
	assertNoEditTokenCookie(t, aliceKudos)
	var aliceCardID, aliceCardOwnerTag, aliceKudosID, aliceKudosOwnerTag string
	if err := h.db.QueryRow(`SELECT id, owner_tag FROM cards WHERE retro_id=? AND body='Alice private card'`, retroID).Scan(&aliceCardID, &aliceCardOwnerTag); err != nil {
		require.NoError(t, err)
	}
	if err := h.db.QueryRow(`SELECT id, owner_tag FROM kudos WHERE retro_id=? AND message='Alice private kudos'`, retroID).Scan(&aliceKudosID, &aliceKudosOwnerTag); err != nil {
		require.NoError(t, err)
	}
	if aliceCardOwnerTag != ownerTagForTest(retroID, h.member.ID, domain.ID(aliceCardID)) || aliceKudosOwnerTag != ownerTagForTest(retroID, h.member.ID, domain.ID(aliceKudosID)) {
		require.FailNow(t, "entry owner tags do not match the HMAC over retro, member, and entry IDs")
	}
	if aliceCardOwnerTag == aliceKudosOwnerTag {
		require.FailNow(t, "different entries by the same participant have linked owner tags")
	}

	// A second browser for Alice carries the same signed member session and no entry token cookie.
	aliceBrowserB := []*http.Cookie{aliceSession}
	aliceBoard := serve(t, h.handler, http.MethodGet, path, "", aliceBrowserB)
	if !strings.Contains(aliceBoard.Body.String(), "Alice private card") || !strings.Contains(aliceBoard.Body.String(), "Alice private kudos") {
		require.FailNow(t, "Alice cannot see her entries from another browser")
	}
	for _, entryID := range []string{aliceCardID, aliceKudosID} {
		ownEditPage := serve(t, h.handler, http.MethodGet, path+"?edit="+entryID, "", aliceBrowserB)
		if ownEditPage.Code != http.StatusOK || !strings.Contains(ownEditPage.Body.String(), `class="owned-entry-edit"`) {
			require.FailNowf(t, "Alice cannot open owned entry %q: %d", "", entryID, ownEditPage.Code)
		}
	}

	legacyCookie := &http.Cookie{Name: "kudoretro_cards_" + retroID, Value: aliceCardOwnerTag + "," + aliceKudosOwnerTag, Path: path}
	bobJar := []*http.Cookie{bobSession, legacyCookie}
	bobBoard := serve(t, h.handler, http.MethodGet, path, "", bobJar)
	if strings.Contains(bobBoard.Body.String(), "Alice private card") || strings.Contains(bobBoard.Body.String(), "Alice private kudos") {
		require.FailNow(t, "Bob can see Alice's entries from the same browser jar")
	}
	for _, entryID := range []string{aliceCardID, aliceKudosID, "missing-entry"} {
		foreignEditPage := serve(t, h.handler, http.MethodGet, path+"?edit="+entryID, "", bobJar)
		if foreignEditPage.Code != http.StatusOK || strings.Contains(foreignEditPage.Body.String(), `class="owned-entry-edit"`) {
			require.FailNowf(t, "foreign or unknown edit id %q opened an editor: %d", "", entryID, foreignEditPage.Code)
		}
	}
	for _, test := range []struct {
		endpoint string
		form     url.Values
	}{
		{path + "/cards/" + aliceCardID + "/edit", url.Values{"csrf": {bobCSRF}, "body": {"Unauthorized edit"}}},
		{path + "/cards/" + aliceCardID + "/delete", url.Values{"csrf": {bobCSRF}}},
		{path + "/kudos/" + aliceKudosID + "/edit", url.Values{"csrf": {bobCSRF}, "recipient_member_id": {string(carol.ID)}, "message": {"Unauthorized edit"}}},
		{path + "/kudos/" + aliceKudosID + "/delete", url.Values{"csrf": {bobCSRF}}},
	} {
		response := serve(t, h.handler, http.MethodPost, test.endpoint, test.form.Encode(), bobJar)
		if response.Code != http.StatusNotFound {
			assert.Failf(t, "Bob action against Alice entry %s status = %d, want 404", "", test.endpoint, response.Code)
		}
	}
	bobCard := serve(t, h.handler, http.MethodPost, path+"/cards", url.Values{
		"csrf": {bobCSRF}, "column_id": {cardColumn}, "body": {"Bob private card"},
	}.Encode(), bobJar)
	if bobCard.Code != http.StatusSeeOther {
		require.FailNowf(t, "Bob creates own card: %d %s", "", bobCard.Code, bobCard.Body.String())
	}
	h.advance(app.CreationInterval)
	bobKudos := serve(t, h.handler, http.MethodPost, path+"/kudos", url.Values{
		"csrf": {bobCSRF}, "column_id": {kudosColumn}, "recipient_member_id": {string(carol.ID)}, "message": {"Bob private kudos"},
	}.Encode(), bobJar)
	if bobKudos.Code != http.StatusSeeOther {
		require.FailNowf(t, "Bob creates own kudos: %d %s", "", bobKudos.Code, bobKudos.Body.String())
	}
	assertNoEditTokenCookie(t, bobCard)
	assertNoEditTokenCookie(t, bobKudos)
	bobBoard = serve(t, h.handler, http.MethodGet, path, "", bobJar)
	if !strings.Contains(bobBoard.Body.String(), "Bob private card") || !strings.Contains(bobBoard.Body.String(), "Bob private kudos") || strings.Contains(bobBoard.Body.String(), "Alice private card") || strings.Contains(bobBoard.Body.String(), "Alice private kudos") {
		require.FailNow(t, "Bob cannot see only his own records")
	}

	aliceBoard = serve(t, h.handler, http.MethodGet, path, "", aliceBrowserB)
	if !strings.Contains(aliceBoard.Body.String(), "Alice private card") || !strings.Contains(aliceBoard.Body.String(), "Alice private kudos") || strings.Contains(aliceBoard.Body.String(), "Bob private card") || strings.Contains(aliceBoard.Body.String(), "Bob private kudos") {
		require.FailNow(t, "Alice did not recover only her own entries after switching back")
	}
	if response := serve(t, h.handler, http.MethodPost, path+"/cards/"+aliceCardID+"/edit", url.Values{
		"csrf": {aliceCSRF}, "body": {"Alice edited card from another browser"},
	}.Encode(), aliceBrowserB); response.Code != http.StatusSeeOther {
		require.FailNowf(t, "Alice edits own card from another browser: %d %s", "", response.Code, response.Body.String())
	}
	if response := serve(t, h.handler, http.MethodPost, path+"/kudos/"+aliceKudosID+"/edit", url.Values{
		"csrf": {aliceCSRF}, "recipient_member_id": {string(carol.ID)}, "message": {"Alice edited kudos from another browser"},
	}.Encode(), aliceBrowserB); response.Code != http.StatusSeeOther || !strings.HasSuffix(response.Header().Get("Location"), "#tab-kudos") {
		require.FailNowf(t, "Alice edits own kudos from another browser: %d %s", "", response.Code, response.Body.String())
	}
	if response := serve(t, h.handler, http.MethodPost, path+"/cards/"+aliceCardID+"/delete", url.Values{"csrf": {aliceCSRF}}.Encode(), aliceBrowserB); response.Code != http.StatusSeeOther || response.Header().Get("Location") != path+"#tab-"+string(cardColumn) {
		require.FailNowf(t, "Alice deletes own card from another browser: %d %s", "", response.Code, response.Body.String())
	}
	if response := serve(t, h.handler, http.MethodPost, path+"/kudos/"+aliceKudosID+"/delete", url.Values{"csrf": {aliceCSRF}}.Encode(), aliceBrowserB); response.Code != http.StatusSeeOther || response.Header().Get("Location") != path+"#tab-kudos" {
		require.FailNowf(t, "Alice deletes own kudos from another browser: %d %s", "", response.Code, response.Body.String())
	}
}

func kudosPairKey(secret, retroID string, senderID, recipientID domain.ID) string {
	mac := hmac.New(sha256.New, []byte(secret))
	_, _ = mac.Write([]byte("kudos-pair|" + retroID + "|" + string(senderID) + "|" + string(recipientID)))
	return hex.EncodeToString(mac.Sum(nil))
}

func TestBlindCardCollectionAndReveal(t *testing.T) {
	h := newHarness(t, &fakeMailer{})
	secondMember, err := h.teams.AddMember(context.Background(), h.team.ID, "Bob", "bob@example.com")
	if err != nil {
		require.FailNowf(t, "add second participant: %v", "", err)
	}
	adminCookie := loginAdmin(t, h.handler, h.team.Name, h.password)
	adminCSRF := csrfFrom(t, h.handler, adminCookie)
	createForm := url.Values{"csrf": {adminCSRF}, "title": {"Retro 1"}, "facilitator_member_id": {string(h.member.ID)}}
	created := serve(t, h.handler, http.MethodPost, "/admin/retrospectives", createForm.Encode(), []*http.Cookie{adminCookie})
	if created.Code != http.StatusSeeOther {
		require.FailNowf(t, "create retrospective response = %d: %s", "", created.Code, created.Body.String())
	}
	retroID := strings.TrimPrefix(created.Header().Get("Location"), "/retrospectives/")
	var columnID string
	if err := h.db.QueryRow(`SELECT id FROM retro_columns WHERE retro_id = ? AND kind = 'regular' ORDER BY position LIMIT 1`, retroID).Scan(&columnID); err != nil {
		require.FailNowf(t, "find first regular column: %v", "", err)
	}
	participantCookie, participantCSRF := participantSession(t, h, h.team.ID, h.member.ID)
	otherCookie, _ := participantSession(t, h, h.team.ID, secondMember.ID)
	boardPath := "/retrospectives/" + retroID
	initialBoard := serve(t, h.handler, http.MethodGet, boardPath, "", []*http.Cookie{participantCookie})
	if initialBoard.Code != http.StatusOK || !strings.Contains(initialBoard.Body.String(), `class="is-current"`) || strings.Contains(initialBoard.Body.String(), `class="phase-badge phase-badge--collect">Сбор</span>`) || strings.Contains(initialBoard.Body.String(), "0 карточек") || strings.Contains(initialBoard.Body.String(), "Карточек собрано:") || !strings.Contains(initialBoard.Body.String(), "Пока ничего нет") || strings.Contains(initialBoard.Body.String(), `class="breadcrumbs"`) {
		require.FailNowf(t, "initial board = %d: %s", "", initialBoard.Code, initialBoard.Body.String())
	}
	if !strings.Contains(initialBoard.Body.String(), `role="tablist"`) || strings.Count(initialBoard.Body.String(), `role="tab"`) != 3 || strings.Count(initialBoard.Body.String(), `role="tabpanel"`) != 3 || !strings.Contains(initialBoard.Body.String(), `id="tab-kudos"`) || !strings.Contains(initialBoard.Body.String(), `data-tab-hash="tab-kudos"`) || !strings.Contains(initialBoard.Body.String(), `class="board-tab-count"`) || !strings.Contains(initialBoard.Body.String(), `class="board-column board-column--kudos"`) || strings.Contains(initialBoard.Body.String(), "0 kudos") {
		require.FailNow(t, "empty kudos column should hide its zero count")
	}
	englishRequest := httptest.NewRequest(http.MethodGet, boardPath, nil)
	englishRequest.Header.Set("Accept-Language", "en")
	englishRequest.AddCookie(participantCookie)
	englishResponse := httptest.NewRecorder()
	h.handler.ServeHTTP(englishResponse, englishRequest)
	if !strings.Contains(englishResponse.Body.String(), `lang="en"`) || !strings.Contains(englishResponse.Body.String(), "Collecting") || strings.Contains(englishResponse.Body.String(), ">collect<") {
		require.FailNowf(t, "English phase label was not rendered: %s", "", englishResponse.Body.String())
	}
	fragment := serve(t, h.handler, http.MethodGet, boardPath+"/fragment", "", []*http.Cookie{participantCookie})
	if fragment.Code != http.StatusOK || strings.Contains(fragment.Body.String(), "<textarea") || strings.Contains(fragment.Body.String(), `name="body"`) || strings.Contains(fragment.Body.String(), `name="message"`) {
		require.FailNowf(t, "board fragment must not replace entry forms: %d %s", "", fragment.Code, fragment.Body.String())
	}
	if got := strings.Count(initialBoard.Body.String(), `sse:board-change`); got != 1 {
		require.FailNowf(t, "board should make one request per SSE event, got %d listeners", "", got)
	}
	for _, target := range []string{`id="board-column-live-`, `id="retro-phase-live"`, `id="retro-board-action"`} {
		if !strings.Contains(fragment.Body.String(), target) {
			assert.Failf(t, "board update fragment does not include %q", "", target)
		}
	}
	if got := strings.Count(fragment.Body.String(), `hx-swap-oob="outerHTML"`); got != 9 {
		assert.Failf(t, "board update fragment should swap all column headings and contents, phase, and action, got %d OOB elements", "", got)
	}
	body := "Скрытый текст обратной связи"
	cardForm := url.Values{"csrf": {participantCSRF}, "column_id": {columnID}, "body": {body}}
	added := serve(t, h.handler, http.MethodPost, boardPath+"/cards", cardForm.Encode(), []*http.Cookie{participantCookie})
	if added.Code != http.StatusSeeOther {
		require.FailNowf(t, "add card response = %d: %s", "", added.Code, added.Body.String())
	}
	if !strings.HasSuffix(added.Header().Get("Location"), "#tab-"+columnID) {
		require.FailNowf(t, "add card Location = %q, want column tab", "", added.Header().Get("Location"))
	}
	assertNoEditTokenCookie(t, added)
	ownCookies := []*http.Cookie{participantCookie}
	ownerBoard := serve(t, h.handler, http.MethodGet, boardPath, "", ownCookies)
	if !strings.Contains(ownerBoard.Body.String(), body) || strings.Contains(strings.ToLower(ownerBoard.Body.String()), "сохраните его") {
		require.FailNowf(t, "owner did not receive own-card controls or leaked token UI: %s", "", ownerBoard.Body.String())
	}
	for _, expected := range []string{`class="column-owned"`, "Видно только вам", `aria-label="Изменить карточку"`, `aria-label="Удалить карточку"`, `hx-confirm="Удалить карточку?"`} {
		if !strings.Contains(ownerBoard.Body.String(), expected) {
			assert.Failf(t, "owned cards markup does not contain %q", "", expected)
		}
	}
	if strings.Contains(ownerBoard.Body.String(), "Текст карточки</label>") || strings.Contains(ownerBoard.Body.String(), "Колонка: Что прошло хорошо?") {
		assert.Fail(t, "owned card editor should use an accessible textarea label and show its column only as a group heading")
	}
	var cardID string
	if err := h.db.QueryRow(`SELECT id FROM cards WHERE retro_id=? AND body=?`, retroID, body).Scan(&cardID); err != nil {
		require.NoError(t, err)
	}
	cardEditPage := serve(t, h.handler, http.MethodGet, boardPath+"?edit="+cardID, "", ownCookies)
	if cardEditPage.Code != http.StatusOK || !strings.Contains(cardEditPage.Body.String(), `class="owned-entry-edit"`) || !strings.Contains(cardEditPage.Body.String(), `aria-label="Текст карточки"`) {
		require.FailNowf(t, "owned card edit page did not render the full-width editor: %d %s", "", cardEditPage.Code, cardEditPage.Body.String())
	}
	emptyEdit := serve(t, h.handler, http.MethodPost, boardPath+"/cards/"+cardID+"/edit", url.Values{
		"csrf": {participantCSRF}, "body": {"  \n  "},
	}.Encode(), ownCookies)
	if emptyEdit.Code != http.StatusBadRequest || !boardTabSelected(emptyEdit.Body.String(), columnID) || !strings.Contains(emptyEdit.Body.String(), `class="owned-entry-error"`) {
		require.FailNowf(t, "empty card edit should rerender with its tab selected and field error: %d %s", "", emptyEdit.Code, emptyEdit.Body.String())
	}
	secondBody := "Ещё один скрытый текст"
	secondCardForm := url.Values{"csrf": {participantCSRF}, "column_id": {columnID}, "body": {secondBody}}
	rateLimited := serve(t, h.handler, http.MethodPost, boardPath+"/cards", secondCardForm.Encode(), ownCookies)
	if rateLimited.Code != http.StatusTooManyRequests || !strings.Contains(rateLimited.Body.String(), secondBody) {
		require.FailNowf(t, "rapid card submission = %d, draft not preserved: %s", "", rateLimited.Code, rateLimited.Body.String())
	}
	h.advance(app.CreationInterval)
	secondAdded := serve(t, h.handler, http.MethodPost, boardPath+"/cards", secondCardForm.Encode(), ownCookies)
	if secondAdded.Code != http.StatusSeeOther {
		require.FailNowf(t, "add second card response = %d: %s", "", secondAdded.Code, secondAdded.Body.String())
	}
	assertNoEditTokenCookie(t, secondAdded)
	h.advance(app.CreationInterval)
	thirdCardForm := url.Values{"csrf": {participantCSRF}, "column_id": {columnID}, "body": {"Карточка для удаления"}}
	thirdAdded := serve(t, h.handler, http.MethodPost, boardPath+"/cards", thirdCardForm.Encode(), ownCookies)
	if thirdAdded.Code != http.StatusSeeOther {
		require.FailNowf(t, "add third card response = %d", "", thirdAdded.Code)
	}
	assertNoEditTokenCookie(t, thirdAdded)
	var thirdID string
	if err := h.db.QueryRow(`SELECT id FROM cards WHERE retro_id=? AND body=?`, retroID, "Карточка для удаления").Scan(&thirdID); err != nil {
		require.NoError(t, err)
	}
	deleted := serveWithHeaders(t, h.handler, http.MethodPost, boardPath+"/cards/"+thirdID+"/delete", url.Values{"csrf": {participantCSRF}}.Encode(), ownCookies, http.Header{"HX-Request": {"true"}})
	require.Equal(t, http.StatusNoContent, deleted.Code)
	require.Equal(t, "true", deleted.Header().Get("HX-Refresh"))
	require.Empty(t, deleted.Header().Get("HX-Redirect"))
	var storedOwnerTag string
	if err := h.db.QueryRow(`SELECT owner_tag FROM cards WHERE retro_id = ? AND body = ?`, retroID, body).Scan(&storedOwnerTag); err != nil {
		require.FailNowf(t, "read card owner tag: %v", "", err)
	}
	if storedOwnerTag != ownerTagForTest(retroID, h.member.ID, domain.ID(cardID)) {
		require.FailNow(t, "card owner tag does not match the HMAC over retro, member, and entry IDs")
	}
	otherBoard := serve(t, h.handler, http.MethodGet, boardPath, "", []*http.Cookie{otherCookie})
	if otherBoard.Code != http.StatusOK || strings.Contains(otherBoard.Body.String(), body) || strings.Contains(otherBoard.Body.String(), secondBody) || !hasBoardColumnCount(otherBoard.Body.String(), domain.ID(columnID), 2) {
		require.FailNowf(t, "blind collection leaked card text or missed its count: %d %s", "", otherBoard.Code, otherBoard.Body.String())
	}
	editForm := url.Values{"csrf": {participantCSRF}, "body": {"Обновлённый текст"}}
	if response := serve(t, h.handler, http.MethodPost, boardPath+"/cards/"+cardID+"/edit", editForm.Encode(), ownCookies); response.Code != http.StatusSeeOther {
		require.FailNowf(t, "edit with valid token response = %d: %s", "", response.Code, response.Body.String())
	} else if !strings.HasSuffix(response.Header().Get("Location"), "#tab-"+columnID) {
		require.FailNowf(t, "edit card Location = %q, want column tab", "", response.Header().Get("Location"))
	}
	revealForm := url.Values{"csrf": {adminCSRF}}
	revealed := serveWithHeaders(t, h.handler, http.MethodPost, "/admin/retrospectives/"+retroID+"/reveal", revealForm.Encode(), []*http.Cookie{adminCookie}, http.Header{"HX-Request": {"true"}})
	if revealed.Code != http.StatusNoContent || revealed.Header().Get("HX-Refresh") != "true" || revealed.Header().Get("HX-Redirect") != "" {
		require.FailNowf(t, "reveal response = %d: %s", "", revealed.Code, revealed.Body.String())
	}
	assertNoEditTokenCookie(t, revealed)
	for _, query := range []string{
		`SELECT count(*) FROM cards WHERE retro_id=? AND owner_tag IS NOT NULL`,
		`SELECT count(*) FROM kudos WHERE retro_id=? AND owner_tag IS NOT NULL`,
	} {
		var remaining int
		if err := h.db.QueryRow(query, retroID).Scan(&remaining); err != nil || remaining != 0 {
			assert.Failf(t, "reveal left %d owner tags for query %q (err=%v)", "", remaining, query, err)
		}
	}
	visibleBoard := serve(t, h.handler, http.MethodGet, boardPath, "", []*http.Cookie{otherCookie})
	if visibleBoard.Code != http.StatusOK || !strings.Contains(visibleBoard.Body.String(), "Обновлённый текст") || !strings.Contains(visibleBoard.Body.String(), "Группировка") || strings.Contains(visibleBoard.Body.String(), ">grouping<") {
		require.FailNowf(t, "revealed board did not show updated card: %d %s", "", visibleBoard.Code, visibleBoard.Body.String())
	}
	var phase string
	var positions string
	var cardCount int
	if err := h.db.QueryRow(`SELECT r.phase, group_concat(c.position, ','), count(c.id) FROM retrospectives r JOIN cards c ON c.retro_id = r.id WHERE r.id = ? GROUP BY r.id`, retroID).Scan(&phase, &positions, &cardCount); err != nil {
		require.FailNowf(t, "read revealed phase and positions: %v", "", err)
	}
	if phase != "grouping" || cardCount != 2 || !strings.Contains(positions, "0") || !strings.Contains(positions, "1") {
		assert.Failf(t, "revealed phase=%q positions=%q cardCount=%d, want grouping and positions 0 and 1", "", phase, positions, cardCount)
	}
	if !strings.Contains(visibleBoard.Body.String(), secondBody) {
		assert.Fail(t, "revealed board is missing the second card")
	}
	revealedFragment := serve(t, h.handler, http.MethodGet, boardPath+"/fragment", "", []*http.Cookie{participantCookie})
	if strings.Contains(revealedFragment.Body.String(), "<textarea") || strings.Contains(revealedFragment.Body.String(), `class="column-owned"`) {
		require.FailNowf(t, "revealed board update must remove participant inputs and owned entries: %s", "", revealedFragment.Body.String())
	}
	if got := strings.Count(revealedFragment.Body.String(), `hx-swap-oob="outerHTML"`); got != 11 {
		assert.Failf(t, "revealed board update should replace all columns, phase, action, and input containers, got %d OOB elements", "", got)
	}
	if response := serve(t, h.handler, http.MethodPost, boardPath+"/cards", cardForm.Encode(), ownCookies); response.Code != http.StatusNotFound {
		assert.Failf(t, "card submission after reveal status = %d, want 404", "", response.Code)
	}
}

func TestFacilitatorCanRevealButOrdinaryParticipantCannot(t *testing.T) {
	h := newHarness(t, &fakeMailer{})
	member, err := h.teams.AddMember(context.Background(), h.team.ID, "Bob", "bob@example.com")
	if err != nil {
		require.NoError(t, err)
	}
	admin := loginAdmin(t, h.handler, h.team.Name, h.password)
	form := url.Values{"csrf": {csrfFrom(t, h.handler, admin)}, "title": {"Facilitator"}, "facilitator_member_id": {string(h.member.ID)}}
	created := serve(t, h.handler, http.MethodPost, "/admin/retrospectives", form.Encode(), []*http.Cookie{admin})
	if created.Code != http.StatusSeeOther {
		require.FailNowf(t, "create status %d", "", created.Code)
	}
	id := strings.TrimPrefix(created.Header().Get("Location"), "/retrospectives/")
	facilitator, facilitatorCSRF := participantSession(t, h, h.team.ID, h.member.ID)
	ordinary, ordinaryCSRF := participantSession(t, h, h.team.ID, member.ID)
	facilitatorBoard := serve(t, h.handler, http.MethodGet, "/retrospectives/"+id, "", []*http.Cookie{facilitator})
	ordinaryBoard := serve(t, h.handler, http.MethodGet, "/retrospectives/"+id, "", []*http.Cookie{ordinary})
	if !strings.Contains(facilitatorBoard.Body.String(), `id="collection-summary"`) || !strings.Contains(facilitatorBoard.Body.String(), "<summary>Ход сбора</summary>") || !strings.Contains(facilitatorBoard.Body.String(), `id="board-columns"`) || !strings.Contains(facilitatorBoard.Body.String(), "Написали участников: 0 из 2") {
		require.FailNow(t, "facilitator should see the collapsed collection table above their board columns")
	}
	if strings.Contains(ordinaryBoard.Body.String(), `id="collection-summary"`) || !strings.Contains(ordinaryBoard.Body.String(), `id="board-columns"`) {
		require.FailNow(t, "ordinary participants should see the columns without the facilitator summary")
	}
	adminBoard := serve(t, h.handler, http.MethodGet, "/retrospectives/"+id, "", []*http.Cookie{admin})
	if !strings.Contains(adminBoard.Body.String(), `id="collection-summary"`) || !strings.Contains(adminBoard.Body.String(), "Идёт сбор. Карточки и kudos откроются после раскрытия.") || !strings.Contains(adminBoard.Body.String(), `class="collection-summary-metrics"`) || !strings.Contains(adminBoard.Body.String(), `class="collection-summary-value"`) || !strings.Contains(adminBoard.Body.String(), "Написали участников: 0 из 2") || !strings.Contains(adminBoard.Body.String(), "<progress") || !strings.Contains(adminBoard.Body.String(), `id="board-columns"`) || strings.Contains(adminBoard.Body.String(), `role="tablist"`) || strings.Contains(adminBoard.Body.String(), `role="tabpanel"`) || strings.Contains(adminBoard.Body.String(), `data-role="admin"`) {
		require.FailNow(t, "administrator should see the collection summary without rendered board tabs or panels")
	}
	adminFragment := serve(t, h.handler, http.MethodGet, "/retrospectives/"+id+"/fragment", "", []*http.Cookie{admin})
	if !strings.Contains(adminFragment.Body.String(), `id="collection-summary-stats"`) || !strings.Contains(adminFragment.Body.String(), `hx-swap-oob="outerHTML"`) || !strings.Contains(adminFragment.Body.String(), `id="board-columns"`) || strings.Contains(adminFragment.Body.String(), `role="tablist"`) || strings.Contains(adminFragment.Body.String(), `role="tabpanel"`) {
		require.FailNow(t, "admin collection fragment should update the summary without rendering tabs or panels")
	}
	if strings.Contains(facilitatorBoard.Body.String(), `class="breadcrumbs"`) || !strings.Contains(facilitatorBoard.Body.String(), `href="/retrospectives"`) || !strings.Contains(facilitatorBoard.Body.String(), `aria-current="page"`) {
		require.FailNow(t, "board should use the active header navigation without duplicate breadcrumbs")
	}
	boardMarkup := facilitatorBoard.Body.String()
	if strings.Index(boardMarkup, "<h1>") > strings.Index(boardMarkup, `class="retro-facilitator service-note"`) || strings.Index(boardMarkup, `class="retro-facilitator service-note"`) > strings.Index(boardMarkup, `id="retro-phase-live"`) {
		require.FailNow(t, "board heading should show title, facilitator, and phase steps in that order")
	}
	if !strings.Contains(facilitatorBoard.Body.String(), `class="retro-facilitator-separator" aria-hidden="true">·</span>`) || !strings.Contains(facilitatorBoard.Body.String(), "Ведёт Alice") || strings.Contains(facilitatorBoard.Body.String(), "Ведущий:") || strings.Contains(facilitatorBoard.Body.String(), "Фасилитатор") {
		require.FailNow(t, "board should use the Russian UI term for the facilitator")
	}
	if !strings.Contains(facilitatorBoard.Body.String(), "Завершить сбор") || strings.Contains(ordinaryBoard.Body.String(), "Завершить сбор") {
		require.FailNow(t, "phase button visibility does not match facilitator permissions")
	}
	path := "/admin/retrospectives/" + id + "/reveal"
	if res := serve(t, h.handler, http.MethodPost, path, url.Values{"csrf": {ordinaryCSRF}}.Encode(), []*http.Cookie{ordinary}); res.Code != http.StatusForbidden {
		require.FailNowf(t, "ordinary participant reveal status %d, want 403", "", res.Code)
	}
	if res := serve(t, h.handler, http.MethodPost, path, url.Values{"csrf": {facilitatorCSRF}}.Encode(), []*http.Cookie{facilitator}); res.Code != http.StatusSeeOther {
		require.FailNowf(t, "facilitator reveal status %d: %s", "", res.Code, res.Body.String())
	}
	adminBoard = serve(t, h.handler, http.MethodGet, "/retrospectives/"+id, "", []*http.Cookie{admin})
	if strings.Contains(adminBoard.Body.String(), "Идёт сбор. Карточки и kudos откроются после раскрытия.") || !strings.Contains(adminBoard.Body.String(), `class="board-column`) {
		require.FailNow(t, "after reveal, administrator should see the normal board and no collection summary")
	}
	if !strings.Contains(adminBoard.Body.String(), `class="is-current"`) || !strings.Contains(adminBoard.Body.String(), `class="phase-step-check"`) {
		require.FailNow(t, "after reveal, phase steps should mark the current phase and completed phases")
	}
	adminFragment = serve(t, h.handler, http.MethodGet, "/retrospectives/"+id+"/fragment", "", []*http.Cookie{admin})
	if !strings.Contains(adminFragment.Body.String(), `role="tablist"`) || !strings.Contains(adminFragment.Body.String(), `role="tabpanel"`) || !strings.Contains(adminFragment.Body.String(), `id="board-columns"`) || !strings.Contains(adminFragment.Body.String(), `hx-swap-oob="outerHTML"`) {
		require.FailNow(t, "after reveal, the admin SSE fragment should OOB-render the board tabs and panels")
	}
	facilitatorBoard = serve(t, h.handler, http.MethodGet, "/retrospectives/"+id, "", []*http.Cookie{facilitator})
	if strings.Contains(facilitatorBoard.Body.String(), "Создать следующее ретро") || strings.Contains(facilitatorBoard.Body.String(), "href=\"/retrospectives/new?after=") {
		require.FailNowf(t, "board should not offer creation of the next retrospective: %s", "", facilitatorBoard.Body.String())
	}
	if !strings.Contains(facilitatorBoard.Body.String(), `id="retro-board-action"`) {
		require.FailNow(t, "board action slot should remain present for phase-specific controls")
	}
	newRetroPage := serve(t, h.handler, http.MethodGet, "/retrospectives/new?after="+id, "", []*http.Cookie{facilitator})
	if !strings.Contains(newRetroPage.Body.String(), `name="facilitator_member_id" value="`+string(h.member.ID)+`"`) || !strings.Contains(newRetroPage.Body.String(), "Ведущий") || strings.Contains(newRetroPage.Body.String(), "Фасилитатор") {
		require.FailNow(t, "new retrospective form did not default to the previous facilitator")
	}
	for _, test := range []struct {
		cookie *http.Cookie
		csrf   string
	}{{ordinary, ordinaryCSRF}, {facilitator, facilitatorCSRF}} {
		res := serve(t, h.handler, http.MethodPost, "/retrospectives/"+id+"/next", url.Values{"csrf": {test.csrf}}.Encode(), []*http.Cookie{test.cookie})
		if res.Code != http.StatusNotFound {
			assert.Failf(t, "legacy next-retro route status %d, want 404", "", res.Code)
		}
	}
}

func TestCollectionProgressExcludesParticipantsAfterDeletingLastEntry(t *testing.T) {
	h := newHarness(t, &fakeMailer{})
	admin := loginAdmin(t, h.handler, h.team.Name, h.password)
	created := serve(t, h.handler, http.MethodPost, "/admin/retrospectives", url.Values{
		"csrf": {csrfFrom(t, h.handler, admin)}, "title": {"Collection progress"}, "facilitator_member_id": {string(h.member.ID)},
	}.Encode(), []*http.Cookie{admin})
	if created.Code != http.StatusSeeOther {
		require.FailNowf(t, "create retro: %d %s", "", created.Code, created.Body.String())
	}
	retroID := strings.TrimPrefix(created.Header().Get("Location"), "/retrospectives/")
	path := "/retrospectives/" + retroID
	var columnID string
	if err := h.db.QueryRow(`SELECT id FROM retro_columns WHERE retro_id=? AND kind='regular' LIMIT 1`, retroID).Scan(&columnID); err != nil {
		require.NoError(t, err)
	}
	participant, csrf := participantSession(t, h, h.team.ID, h.member.ID)
	added := serve(t, h.handler, http.MethodPost, path+"/cards", url.Values{
		"csrf": {csrf}, "column_id": {columnID}, "body": {"Only card"},
	}.Encode(), []*http.Cookie{participant})
	if added.Code != http.StatusSeeOther {
		require.FailNowf(t, "create card: %d %s", "", added.Code, added.Body.String())
	}
	adminBoard := serve(t, h.handler, http.MethodGet, path, "", []*http.Cookie{admin})
	if !strings.Contains(adminBoard.Body.String(), "Написали участников: 1 из 1") {
		require.FailNowf(t, "progress after card creation should count participant: %s", "", adminBoard.Body.String())
	}
	var cardID string
	if err := h.db.QueryRow(`SELECT id FROM cards WHERE retro_id=? AND body='Only card'`, retroID).Scan(&cardID); err != nil {
		require.NoError(t, err)
	}
	deleted := serve(t, h.handler, http.MethodPost, path+"/cards/"+cardID+"/delete", url.Values{"csrf": {csrf}}.Encode(), []*http.Cookie{participant})
	if deleted.Code != http.StatusSeeOther {
		require.FailNowf(t, "delete card: %d %s", "", deleted.Code, deleted.Body.String())
	}
	adminBoard = serve(t, h.handler, http.MethodGet, path, "", []*http.Cookie{admin})
	if !strings.Contains(adminBoard.Body.String(), "Написали участников: 0 из 1") {
		require.FailNowf(t, "progress after deleting participant's only entry should return to zero: %s", "", adminBoard.Body.String())
	}
}

func TestEntryQuotasPersistAndEnforceAllLimits(t *testing.T) {
	h := newHarness(t, &fakeMailer{})
	bob, err := h.teams.AddMember(context.Background(), h.team.ID, "Bob Example", "bob@example.com")
	if err != nil {
		require.NoError(t, err)
	}
	carol, err := h.teams.AddMember(context.Background(), h.team.ID, "Carol Example", "carol@example.com")
	if err != nil {
		require.NoError(t, err)
	}
	dave, err := h.teams.AddMember(context.Background(), h.team.ID, "Dave Example", "dave@example.com")
	if err != nil {
		require.NoError(t, err)
	}
	eve, err := h.teams.AddMember(context.Background(), h.team.ID, "Eve Example", "eve@example.com")
	if err != nil {
		require.NoError(t, err)
	}
	admin := loginAdmin(t, h.handler, h.team.Name, h.password)
	csrf := csrfFrom(t, h.handler, admin)
	created := serve(t, h.handler, http.MethodPost, "/admin/retrospectives", url.Values{
		"csrf": {csrf}, "title": {"Quota test"}, "facilitator_member_id": {string(h.member.ID)},
	}.Encode(), []*http.Cookie{admin})
	if created.Code != http.StatusSeeOther {
		require.FailNowf(t, "create retro: %d %s", "", created.Code, created.Body.String())
	}
	retroID := strings.TrimPrefix(created.Header().Get("Location"), "/retrospectives/")
	path := "/retrospectives/" + retroID
	var cardColumn, kudosColumn string
	if err := h.db.QueryRow(`SELECT id FROM retro_columns WHERE retro_id=? AND kind='regular' ORDER BY position LIMIT 1`, retroID).Scan(&cardColumn); err != nil {
		require.NoError(t, err)
	}
	if err := h.db.QueryRow(`SELECT id FROM retro_columns WHERE retro_id=? AND kind='kudos'`, retroID).Scan(&kudosColumn); err != nil {
		require.NoError(t, err)
	}
	participant, participantCSRF := participantSession(t, h, h.team.ID, h.member.ID)
	addCard := func(body string) *httptest.ResponseRecorder {
		return serve(t, h.handler, http.MethodPost, path+"/cards", url.Values{"csrf": {participantCSRF}, "column_id": {cardColumn}, "body": {body}}.Encode(), []*http.Cookie{participant})
	}
	for i := 1; i <= app.MaxCardsPerMemberPerColumn; i++ {
		if i > 1 {
			h.advance(app.CreationInterval)
		}
		response := addCard(fmt.Sprintf("Card %d", i))
		if response.Code != http.StatusSeeOther {
			require.FailNowf(t, "create card %d: %d %s", "", i, response.Code, response.Body.String())
		}
		assertNoEditTokenCookie(t, response)
	}
	var ownerKey string
	var used int
	if err := h.db.QueryRow(`SELECT owner_key, used FROM entry_quota WHERE retro_id=? AND column_id=?`, retroID, cardColumn).Scan(&ownerKey, &used); err != nil {
		require.NoError(t, err)
	}
	if used != app.MaxCardsPerMemberPerColumn || ownerKey == string(h.member.ID) {
		require.FailNowf(t, "quota owner=%q used=%d, expected opaque owner key and used=%d", "", ownerKey, used, app.MaxCardsPerMemberPerColumn)
	}
	columns, err := h.db.Query(`PRAGMA table_info(entry_quota)`)
	if err != nil {
		require.NoError(t, err)
	}
	for columns.Next() {
		var cid, notNull, primaryKey int
		var name, dataType string
		var defaultValue sql.NullString
		if err := columns.Scan(&cid, &name, &dataType, &notNull, &defaultValue, &primaryKey); err != nil {
			require.NoError(t, err)
		}
		if strings.Contains(strings.ToLower(name), "member") || name == "sender_id" {
			require.FailNowf(t, "entry_quota contains participant identity column %q", "", name)
		}
	}
	if err := columns.Close(); err != nil {
		require.NoError(t, err)
	}
	if err := h.db.QueryRow(`SELECT count(*) FROM entry_quota WHERE retro_id=? AND owner_key=? AND column_id=?`, retroID, ownerKey, cardColumn).Scan(&used); err != nil || used != 1 {
		require.FailNowf(t, "quota row count=%d, err=%v", "", used, err)
	}

	// Simulate a process restart: persistent quota must still reject a fourth card.
	restarted := app.NewRetroService(sqlite.NewRetroRepository(h.db), h.teams, h.events, testCookieSecret, app.NewCreationRateLimiter(h.now))
	h.retros = restarted
	h.handler, err = webadapter.NewHandler(h.teams, h.logins, h.profiles, restarted, h.events, testCookieSecret, "http://example.test")
	if err != nil {
		require.NoError(t, err)
	}
	h.advance(app.CreationInterval)
	limited := addCard("Card after restart")
	if limited.Code != http.StatusConflict || !strings.Contains(limited.Body.String(), "Card after restart") {
		require.FailNowf(t, "card quota after restart = %d, draft not preserved: %s", "", limited.Code, limited.Body.String())
	}
	ownedLimitBoard := serve(t, h.handler, http.MethodGet, path, "", []*http.Cookie{participant})
	if strings.Count(ownedLimitBoard.Body.String(), "Card ") < app.MaxCardsPerMemberPerColumn {
		require.FailNow(t, "owner tags should keep all own cards visible after restart")
	}
	var cardID string
	if err := h.db.QueryRow(`SELECT id FROM cards WHERE retro_id=? LIMIT 1`, retroID).Scan(&cardID); err != nil {
		require.NoError(t, err)
	}
	deleted := serve(t, h.handler, http.MethodPost, path+"/cards/"+cardID+"/delete", url.Values{"csrf": {participantCSRF}}.Encode(), []*http.Cookie{participant})
	if deleted.Code != http.StatusSeeOther {
		require.FailNowf(t, "delete card to free quota: %d %s", "", deleted.Code, deleted.Body.String())
	}
	if err := h.db.QueryRow(`SELECT used FROM entry_quota WHERE retro_id=? AND owner_key=? AND column_id=?`, retroID, ownerKey, cardColumn).Scan(&used); err != nil || used != 2 {
		require.FailNowf(t, "quota after deletion=%d, err=%v", "", used, err)
	}
	h.advance(app.CreationInterval)
	responseAfterDelete := addCard("Card after deletion")
	if responseAfterDelete.Code != http.StatusSeeOther {
		require.FailNowf(t, "card creation after freeing quota = %d: %s", "", responseAfterDelete.Code, responseAfterDelete.Body.String())
	}
	assertNoEditTokenCookie(t, responseAfterDelete)

	addKudos := func(recipient domain.ID, message string) *httptest.ResponseRecorder {
		return serve(t, h.handler, http.MethodPost, path+"/kudos", url.Values{"csrf": {participantCSRF}, "column_id": {kudosColumn}, "recipient_member_id": {string(recipient)}, "message": {message}}.Encode(), []*http.Cookie{participant})
	}
	recipients := []domain.ID{bob.ID, carol.ID, dave.ID}
	for i := 1; i <= app.MaxKudosPerMember; i++ {
		h.advance(app.CreationInterval)
		response := addKudos(recipients[i-1], fmt.Sprintf("Kudos %d", i))
		if response.Code != http.StatusSeeOther {
			require.FailNowf(t, "create kudos %d: %d %s", "", i, response.Code, response.Body.String())
		}
		assertNoEditTokenCookie(t, response)
	}
	h.advance(app.CreationInterval)
	limited = addKudos(eve.ID, "Kudos over personal limit")
	if limited.Code != http.StatusConflict || !strings.Contains(limited.Body.String(), "Kudos over personal limit") {
		require.FailNowf(t, "kudos limit = %d, draft not preserved: %s", "", limited.Code, limited.Body.String())
	}
	if err := h.db.QueryRow(`SELECT used FROM entry_quota WHERE retro_id=? AND owner_key=? AND column_id=?`, retroID, ownerKey, kudosColumn).Scan(&used); err != nil || used != app.MaxKudosPerMember {
		require.FailNowf(t, "kudos quota=%d, err=%v", "", used, err)
	}
	ownedKudosLimitBoard := serve(t, h.handler, http.MethodGet, path, "", []*http.Cookie{participant})
	if !strings.Contains(ownedKudosLimitBoard.Body.String(), `id="kudos-entry"`) || !strings.Contains(ownedKudosLimitBoard.Body.String(), `class="limit-note"`) {
		assert.Fail(t, "kudos destination should remain focusable after the participant quota is exhausted")
	}
	for _, message := range []string{"Kudos 1", "Kudos 2", "Kudos 3"} {
		if !strings.Contains(ownedKudosLimitBoard.Body.String(), message) {
			assert.Failf(t, "owner tags should keep own kudos visible after restart; missing %q", "", message)
		}
	}

	cardCount := app.MaxCardsPerRetro
	for i := app.MaxCardsPerMemberPerColumn; i < cardCount; i++ {
		if _, err := h.db.Exec(`INSERT INTO cards (id, retro_id, column_id, body) VALUES (?, ?, ?, ?)`, domain.NewID(), retroID, cardColumn, "capacity fixture"); err != nil {
			require.NoError(t, err)
		}
	}
	h.advance(app.CreationInterval)
	limited = addCard("Card over retro limit")
	if limited.Code != http.StatusConflict || !strings.Contains(limited.Body.String(), "Card over retro limit") {
		require.FailNowf(t, "retro card capacity = %d, draft not preserved: %s", "", limited.Code, limited.Body.String())
	}
	for i := app.MaxKudosPerMember; i < app.MaxKudosPerRetro; i++ {
		if _, err := h.db.Exec(`INSERT INTO kudos (id, team_id, retro_id, column_id, recipient_member_id, message) VALUES (?, ?, ?, ?, ?, ?)`, domain.NewID(), h.team.ID, retroID, kudosColumn, bob.ID, "capacity fixture"); err != nil {
			require.NoError(t, err)
		}
	}
	h.advance(app.CreationInterval)
	limited = addKudos(eve.ID, "Kudos over retro limit")
	if limited.Code != http.StatusConflict || !strings.Contains(limited.Body.String(), "Kudos over retro limit") {
		require.FailNowf(t, "retro kudos capacity = %d, draft not preserved: %s", "", limited.Code, limited.Body.String())
	}
}

func TestAnonymousKudosCollectionEditingRevealAndSummary(t *testing.T) {
	h := newHarness(t, &fakeMailer{})
	bob, err := h.teams.AddMember(context.Background(), h.team.ID, "Bob Example", "bob@example.com")
	if err != nil {
		require.NoError(t, err)
	}
	carol, err := h.teams.AddMember(context.Background(), h.team.ID, "Carol Example", "carol@example.com")
	if err != nil {
		require.NoError(t, err)
	}
	if _, err := h.teams.AddMember(context.Background(), h.team.ID, "Dave Example", "dave@example.com"); err != nil {
		require.NoError(t, err)
	}
	otherTeam, _, err := h.teams.CreateTeam(context.Background(), "Other Team")
	if err != nil {
		require.NoError(t, err)
	}
	otherMember, err := h.teams.AddMember(context.Background(), otherTeam.ID, "Other Person", "other@example.com")
	if err != nil {
		require.NoError(t, err)
	}
	admin := loginAdmin(t, h.handler, h.team.Name, h.password)
	created := serve(t, h.handler, http.MethodPost, "/admin/retrospectives", url.Values{"csrf": {csrfFrom(t, h.handler, admin)}, "title": {"Kudos retro"}, "facilitator_member_id": {string(h.member.ID)}}.Encode(), []*http.Cookie{admin})
	if created.Code != http.StatusSeeOther {
		require.FailNowf(t, "create retro: %d %s", "", created.Code, created.Body.String())
	}
	retroID := strings.TrimPrefix(created.Header().Get("Location"), "/retrospectives/")
	path := "/retrospectives/" + retroID
	var kudosColumn string
	if err := h.db.QueryRow(`SELECT id FROM retro_columns WHERE retro_id=? AND kind='kudos'`, retroID).Scan(&kudosColumn); err != nil {
		require.NoError(t, err)
	}
	aliceCookie, aliceCSRF := participantSession(t, h, h.team.ID, h.member.ID)
	bobCookie, bobCSRF := participantSession(t, h, h.team.ID, bob.ID)
	carolCookie, carolCSRF := participantSession(t, h, h.team.ID, carol.ID)
	emptyBoard := serve(t, h.handler, http.MethodGet, path, "", []*http.Cookie{aliceCookie})
	for _, expected := range []string{
		`<option value="" disabled selected>Выберите, кого отметить</option>`,
		`<label for="kudos-entry">Кого отметить</label>`,
		`<label for="kudos-message">За что</label>`,
		`rows="3"`,
		`type="submit"`,
		`>Отправить kudos</button>`,
		`<small class="service-note">Можно ещё 3</small>`,
	} {
		if !strings.Contains(emptyBoard.Body.String(), expected) {
			assert.Failf(t, "empty kudos form is missing %q", "", expected)
		}
	}
	postKudos := func(cookie *http.Cookie, csrf string, recipient domain.ID, message string) *httptest.ResponseRecorder {
		return serve(t, h.handler, http.MethodPost, path+"/kudos", url.Values{"csrf": {csrf}, "column_id": {kudosColumn}, "recipient_member_id": {string(recipient)}, "message": {message}}.Encode(), []*http.Cookie{cookie})
	}
	if response := postKudos(aliceCookie, aliceCSRF, otherMember.ID, "Другой команде"); response.Code != http.StatusNotFound {
		require.FailNowf(t, "cross-team recipient status %d", "", response.Code)
	}
	cardInKudos := url.Values{"csrf": {aliceCSRF}, "column_id": {kudosColumn}, "body": {"card in kudos"}}
	if response := serve(t, h.handler, http.MethodPost, path+"/cards", cardInKudos.Encode(), []*http.Cookie{aliceCookie}); response.Code != http.StatusNotFound {
		require.FailNowf(t, "card in kudos column status %d", "", response.Code)
	}
	first := postKudos(aliceCookie, aliceCSRF, bob.ID, "Спасибо за помощь с релизом")
	if first.Code != http.StatusSeeOther {
		require.FailNowf(t, "create kudos: %d %s", "", first.Code, first.Body.String())
	}
	if !strings.HasSuffix(first.Header().Get("Location"), "#tab-kudos") {
		require.FailNowf(t, "create kudos Location = %q, want kudos tab", "", first.Header().Get("Location"))
	}
	assertNoEditTokenCookie(t, first)
	var firstKudosID string
	if err := h.db.QueryRow(`SELECT id FROM kudos WHERE retro_id=? AND message=?`, retroID, "Спасибо за помощь с релизом").Scan(&firstKudosID); err != nil {
		require.NoError(t, err)
	}
	currentRecipientEdit := serve(t, h.handler, http.MethodGet, path+"?edit="+firstKudosID, "", []*http.Cookie{aliceCookie})
	currentSelect := regexp.MustCompile(`(?s)<select[^>]*id="kudos-recipient-` + firstKudosID + `"[^>]*>(.*?)</select>`).FindStringSubmatch(currentRecipientEdit.Body.String())
	if len(currentSelect) != 2 {
		require.FailNowf(t, "kudos edit recipient select is missing: %d %s", "", currentRecipientEdit.Code, currentRecipientEdit.Body.String())
	}
	currentRecipientOption := regexp.MustCompile(`(?s)<option[^>]*value="` + string(bob.ID) + `"[^>]*>(.*?)</option>`).FindStringSubmatch(currentSelect[1])
	if len(currentRecipientOption) != 2 || strings.Contains(currentRecipientOption[0], "disabled") || strings.Contains(currentRecipientOption[1], "уже отмечен") {
		require.FailNowf(t, "current kudos recipient should remain enabled and unmarked: %q", "", currentRecipientOption)
	}
	emptyKudosEdit := serve(t, h.handler, http.MethodPost, path+"/kudos/"+firstKudosID+"/edit", url.Values{
		"csrf": {aliceCSRF}, "recipient_member_id": {string(bob.ID)}, "message": {"  \n  "},
	}.Encode(), []*http.Cookie{aliceCookie})
	if emptyKudosEdit.Code != http.StatusBadRequest || !boardTabSelected(emptyKudosEdit.Body.String(), "kudos") || !strings.Contains(emptyKudosEdit.Body.String(), `class="owned-entry-error"`) {
		require.FailNowf(t, "empty kudos edit should rerender with its tab selected and field error: %d %s", "", emptyKudosEdit.Code, emptyKudosEdit.Body.String())
	}
	tooSoon := postKudos(aliceCookie, aliceCSRF, bob.ID, "Черновик при ограничении частоты")
	if tooSoon.Code != http.StatusTooManyRequests || !strings.Contains(tooSoon.Body.String(), "Черновик при ограничении частоты") {
		require.FailNowf(t, "rapid kudos submission = %d, draft not preserved: %s", "", tooSoon.Code, tooSoon.Body.String())
	}
	h.advance(app.CreationInterval)
	duplicate := serve(t, h.handler, http.MethodPost, path+"/kudos", url.Values{
		"csrf": {aliceCSRF}, "column_id": {kudosColumn}, "recipient_member_id": {string(bob.ID)}, "message": {"Повторный kudos тому же человеку"},
	}.Encode(), []*http.Cookie{aliceCookie})
	if duplicate.Code != http.StatusConflict || !strings.Contains(duplicate.Body.String(), "уже отправили kudos этому участнику") || !strings.Contains(duplicate.Body.String(), "Повторный kudos тому же человеку") {
		require.FailNowf(t, "duplicate recipient response = %d, draft or message lost: %s", "", duplicate.Code, duplicate.Body.String())
	}
	if !strings.Contains(duplicate.Body.String(), `value="`+string(bob.ID)+`"`) || !strings.Contains(duplicate.Body.String(), `disabled`) || !strings.Contains(duplicate.Body.String(), `Bob Example (уже отмечен)`) {
		require.FailNow(t, "already noted recipient was not disabled with an explanation")
	}
	var aliceKudosID, storedOwnerTag string
	if err := h.db.QueryRow(`SELECT id, owner_tag FROM kudos WHERE retro_id=? AND message=?`, retroID, "Спасибо за помощь с релизом").Scan(&aliceKudosID, &storedOwnerTag); err != nil {
		require.NoError(t, err)
	}
	if storedOwnerTag != ownerTagForTest(retroID, h.member.ID, domain.ID(aliceKudosID)) {
		require.FailNow(t, "kudos owner tag does not match the HMAC over retro, member, and entry IDs")
	}
	rows, err := h.db.Query(`SELECT * FROM kudos WHERE id=?`, aliceKudosID)
	if err != nil {
		require.NoError(t, err)
	}
	columns, _ := rows.Columns()
	values := make([]any, len(columns))
	dest := make([]any, len(columns))
	for i := range values {
		dest[i] = &values[i]
	}
	if !rows.Next() {
		require.FailNow(t, "created kudos row missing")
	}
	if err := rows.Scan(dest...); err != nil {
		require.NoError(t, err)
	}
	for i, v := range values {
		if text, ok := v.(string); ok && text == string(h.member.ID) {
			require.FailNowf(t, "sender ID is persisted in column %s", "", columns[i])
		}
	}
	_ = rows.Close()
	for _, column := range columns {
		if column == "sender_member_id" || column == "author_member_id" {
			require.FailNow(t, "kudos schema contains sender column")
		}
	}
	second := postKudos(bobCookie, bobCSRF, h.member.ID, "Спасибо за поддержку")
	third := postKudos(carolCookie, carolCSRF, bob.ID, "Спасибо за ревью")
	if second.Code != http.StatusSeeOther || third.Code != http.StatusSeeOther {
		require.FailNowf(t, "other participant kudos responses = %d, %d", "", second.Code, third.Code)
	}
	var pairColumns *sql.Rows
	pairColumns, err = h.db.Query(`PRAGMA table_info(kudos_pair)`)
	if err != nil {
		require.NoError(t, err)
	}
	for pairColumns.Next() {
		var cid, notNull, primaryKey int
		var name, dataType string
		var defaultValue sql.NullString
		if err := pairColumns.Scan(&cid, &name, &dataType, &notNull, &defaultValue, &primaryKey); err != nil {
			require.NoError(t, err)
		}
		if strings.Contains(strings.ToLower(name), "member") || name == "sender_id" || name == "recipient_id" {
			require.FailNowf(t, "kudos_pair contains identity column %q", "", name)
		}
	}
	if err := pairColumns.Close(); err != nil {
		require.NoError(t, err)
	}
	var pairCount, distinctPairCount int
	if err := h.db.QueryRow(`SELECT count(*), count(DISTINCT pair_key) FROM kudos_pair WHERE retro_id=?`, retroID).Scan(&pairCount, &distinctPairCount); err != nil {
		require.NoError(t, err)
	}
	if pairCount != 3 || distinctPairCount != 3 {
		require.FailNowf(t, "kudos pair count=%d, distinct keys=%d; want three unique sender-recipient pairs", "", pairCount, distinctPairCount)
	}
	keyRows, err := h.db.Query(`SELECT pair_key FROM kudos_pair WHERE retro_id=?`, retroID)
	if err != nil {
		require.NoError(t, err)
	}
	var pairKeys []string
	for keyRows.Next() {
		var pairKey string
		if err := keyRows.Scan(&pairKey); err != nil {
			require.NoError(t, err)
		}
		pairKeys = append(pairKeys, pairKey)
	}
	if err := keyRows.Close(); err != nil {
		require.NoError(t, err)
	}
	expectedPairKeys := []string{
		kudosPairKey(testCookieSecret, retroID, h.member.ID, bob.ID),
		kudosPairKey(testCookieSecret, retroID, bob.ID, h.member.ID),
		kudosPairKey(testCookieSecret, retroID, carol.ID, bob.ID),
	}
	for _, expected := range expectedPairKeys {
		if !slices.Contains(pairKeys, expected) {
			assert.Failf(t, "kudos_pair does not contain expected HMAC key %q", "", expected)
		}
	}
	assertNoEditTokenCookie(t, second)
	blind := serve(t, h.handler, http.MethodGet, path, "", []*http.Cookie{bobCookie})
	fragment := serve(t, h.handler, http.MethodGet, path+"/fragment", "", []*http.Cookie{bobCookie})
	adminBoard := serve(t, h.handler, http.MethodGet, path, "", []*http.Cookie{admin})
	if strings.Contains(adminBoard.Body.String(), `id="kudos-entry"`) {
		require.FailNow(t, "administrator without participant session received a kudos form")
	}
	if !strings.Contains(adminBoard.Body.String(), "Написали участников: 3 из 4") {
		require.FailNow(t, "admin collection table should count distinct quota owner keys and active team members")
	}
	recipientSelect := regexp.MustCompile(`(?s)<select\s+id="kudos-entry"[^>]*>(.*?)</select>`).FindStringSubmatch(blind.Body.String())
	if len(recipientSelect) != 2 || strings.Contains(recipientSelect[1], string(bob.ID)) || strings.Contains(recipientSelect[1], "bob@example.com") {
		require.FailNowf(t, "kudos recipient select includes the sender or exposes email: %q", "", recipientSelect)
	}
	if strings.Contains(blind.Body.String(), "Спасибо за помощь с релизом") || strings.Contains(blind.Body.String(), "Спасибо за ревью") {
		require.FailNow(t, "another participant's kudos message leaked during collection")
	}
	if strings.Contains(fragment.Body.String(), "Спасибо за помощь с релизом") || strings.Contains(fragment.Body.String(), "Спасибо за поддержку") || strings.Contains(fragment.Body.String(), "Спасибо за ревью") {
		require.FailNow(t, "kudos message leaked in the shared board fragment during collection")
	}
	updatedFragment := serve(t, h.handler, http.MethodGet, path+"/fragment", "", []*http.Cookie{bobCookie})
	if !hasBoardColumnCount(blind.Body.String(), domain.ID(kudosColumn), 3) ||
		!hasBoardColumnCount(updatedFragment.Body.String(), domain.ID(kudosColumn), 3) ||
		strings.Contains(blind.Body.String(), `class="board-count"`) {
		require.FailNow(t, "collection views must show the bare kudos count in the column heading and SSE fragment")
	}
	if !strings.Contains(blind.Body.String(), "Отправить kudos") || !strings.Contains(blind.Body.String(), `id="kudos-entry"`) {
		require.FailNow(t, "participant board lacks the focusable kudos form")
	}
	ownKudosBoard := serve(t, h.handler, http.MethodGet, path, "", []*http.Cookie{aliceCookie})
	if !strings.Contains(ownKudosBoard.Body.String(), "Спасибо за помощь с релизом") {
		require.FailNow(t, "author cannot see own kudos during collection")
	}
	if !strings.Contains(ownKudosBoard.Body.String(), `class="owned-kudos-recipient"`) || strings.Contains(ownKudosBoard.Body.String(), `class="owned-recipient-title"`) || !strings.Contains(ownKudosBoard.Body.String(), `aria-label="Изменить kudos"`) || !strings.Contains(ownKudosBoard.Body.String(), `aria-label="Удалить kudos"`) {
		assert.Fail(t, "owned kudos should show the recipient beside its compact actions")
	}
	editForm := url.Values{"csrf": {aliceCSRF}, "recipient_member_id": {string(carol.ID)}, "message": {"Спасибо за архитектуру"}}
	if response := serve(t, h.handler, http.MethodPost, path+"/kudos/"+aliceKudosID+"/edit", editForm.Encode(), []*http.Cookie{aliceCookie}); response.Code != http.StatusSeeOther || !strings.HasSuffix(response.Header().Get("Location"), "#tab-kudos") {
		require.FailNowf(t, "edit own kudos: %d %s", "", response.Code, response.Body.String())
	}
	foreignEditForm := url.Values{"csrf": {bobCSRF}, "recipient_member_id": {string(carol.ID)}, "message": {"Unauthorized"}}
	if response := serve(t, h.handler, http.MethodPost, path+"/kudos/"+aliceKudosID+"/edit", foreignEditForm.Encode(), []*http.Cookie{bobCookie}); response.Code != http.StatusNotFound {
		require.FailNowf(t, "edit with another participant session status %d", "", response.Code)
	}
	// Добавить и удалить ещё один собственный kudos.
	h.advance(app.CreationInterval)
	extra := postKudos(aliceCookie, aliceCSRF, bob.ID, "Удалить эту запись")
	assertNoEditTokenCookie(t, extra)
	var extraID string
	if err := h.db.QueryRow(`SELECT id FROM kudos WHERE message='Удалить эту запись'`).Scan(&extraID); err != nil {
		require.NoError(t, err)
	}
	duplicateEdit := url.Values{"csrf": {aliceCSRF}, "recipient_member_id": {string(carol.ID)}, "message": {"Черновик изменения получателя"}}
	conflictEdit := serve(t, h.handler, http.MethodPost, path+"/kudos/"+extraID+"/edit", duplicateEdit.Encode(), []*http.Cookie{aliceCookie})
	if conflictEdit.Code != http.StatusConflict || !strings.Contains(conflictEdit.Body.String(), "Черновик изменения получателя") || !strings.Contains(conflictEdit.Body.String(), "уже отправили kudos этому участнику") {
		require.FailNowf(t, "edit to already noted recipient = %d, draft or message lost: %s", "", conflictEdit.Code, conflictEdit.Body.String())
	}
	if !strings.Contains(conflictEdit.Body.String(), `class="owned-entry-edit"`) || !boardTabSelected(conflictEdit.Body.String(), "kudos") {
		require.FailNow(t, "conflicting kudos edit draft was not rendered in the selected kudos tab")
	}
	foreignDelete := serveWithHeaders(t, h.handler, http.MethodPost, path+"/kudos/"+extraID+"/delete", url.Values{"csrf": {bobCSRF}}.Encode(), []*http.Cookie{bobCookie}, http.Header{"HX-Request": {"true"}})
	if foreignDelete.Code != http.StatusNotFound || foreignDelete.Header().Get("HX-Refresh") != "true" {
		require.FailNowf(t, "delete with foreign participant session status %d", "", foreignDelete.Code)
	}
	boardAfterDeleteError := serve(t, h.handler, http.MethodGet, path, "", append([]*http.Cookie{bobCookie}, foreignDelete.Result().Cookies()...))
	if !strings.Contains(boardAfterDeleteError.Body.String(), "Не удалось удалить запись: она уже недоступна.") {
		require.FailNow(t, "board did not show a message after an htmx delete error")
	}
	deleted := serveWithHeaders(t, h.handler, http.MethodPost, path+"/kudos/"+extraID+"/delete", url.Values{"csrf": {aliceCSRF}}.Encode(), []*http.Cookie{aliceCookie}, http.Header{"HX-Request": {"true"}})
	require.Equal(t, http.StatusNoContent, deleted.Code)
	require.Equal(t, "true", deleted.Header().Get("HX-Refresh"))
	require.Empty(t, deleted.Header().Get("HX-Redirect"))
	h.advance(app.CreationInterval)
	finalKudos := postKudos(aliceCookie, aliceCSRF, bob.ID, "Ещё спасибо Бобу")
	if finalKudos.Code != http.StatusSeeOther {
		require.FailNowf(t, "create final kudos: %d", "", finalKudos.Code)
	}
	assertNoEditTokenCookie(t, finalKudos)
	if response := postKudos(aliceCookie, aliceCSRF, h.member.ID, "Самому себе"); response.Code != http.StatusNotFound {
		require.FailNowf(t, "self kudos status %d", "", response.Code)
	}
	if err := h.teams.ArchiveMember(context.Background(), h.team.ID, carol.ID); err != nil {
		require.NoError(t, err)
	}
	h.advance(app.CreationInterval)
	if response := postKudos(aliceCookie, aliceCSRF, carol.ID, "Архивированному"); response.Code != http.StatusNotFound {
		require.FailNowf(t, "archived recipient status %d", "", response.Code)
	}
	var regularColumn string
	if err := h.db.QueryRow(`SELECT id FROM retro_columns WHERE retro_id=? AND kind='regular' LIMIT 1`, retroID).Scan(&regularColumn); err != nil {
		require.NoError(t, err)
	}
	wrongColumn := url.Values{"csrf": {aliceCSRF}, "column_id": {regularColumn}, "recipient_member_id": {string(bob.ID)}, "message": {"Неправильная колонка"}}
	if response := serve(t, h.handler, http.MethodPost, path+"/kudos", wrongColumn.Encode(), []*http.Cookie{aliceCookie}); response.Code != http.StatusNotFound {
		require.FailNowf(t, "kudos in regular column status %d", "", response.Code)
	}
	reveal := serve(t, h.handler, http.MethodPost, "/admin/retrospectives/"+retroID+"/reveal", url.Values{"csrf": {aliceCSRF}}.Encode(), []*http.Cookie{aliceCookie})
	if reveal.Code != http.StatusSeeOther {
		require.FailNowf(t, "reveal response %d: %s", "", reveal.Code, reveal.Body.String())
	}
	assertNoEditTokenCookie(t, reveal)
	for _, query := range []string{
		`SELECT count(*) FROM cards WHERE retro_id=? AND owner_tag IS NOT NULL`,
		`SELECT count(*) FROM kudos WHERE retro_id=? AND owner_tag IS NOT NULL`,
		`SELECT count(*) FROM entry_quota WHERE retro_id=?`,
		`SELECT count(*) FROM kudos_pair WHERE retro_id=?`,
	} {
		var remaining int
		if err := h.db.QueryRow(query, retroID).Scan(&remaining); err != nil {
			require.NoError(t, err)
		}
		if remaining != 0 {
			assert.Failf(t, "reveal left %d private token or quota rows for query %q", "", remaining, query)
		}
	}
	if late := postKudos(aliceCookie, aliceCSRF, bob.ID, "После раскрытия"); late.Code != http.StatusNotFound {
		require.FailNowf(t, "kudos after reveal status %d", "", late.Code)
	}
	if err := h.teams.ArchiveMember(context.Background(), h.team.ID, bob.ID); err != nil {
		require.NoError(t, err)
	}
	visible := serve(t, h.handler, http.MethodGet, path, "", []*http.Cookie{aliceCookie})
	if !hasBoardColumnCount(visible.Body.String(), domain.ID(kudosColumn), 4) || strings.Contains(visible.Body.String(), `class="board-count"`) {
		require.FailNow(t, "revealed kudos column heading should include the bare total count")
	}
	groupMatches := regexp.MustCompile(`(?s)<article class="kudos-recipient">.*?<h3>(.*?)</h3>.*?<span class="recipient-kudos-count">(.*?)</span>.*?<ul class="kudos-messages">(.*?)</ul>.*?</article>`).FindAllStringSubmatch(visible.Body.String(), -1)
	if len(groupMatches) != 3 || strings.Contains(visible.Body.String(), "Dave Example") {
		require.FailNowf(t, "revealed board should have one grouped card per recipient with kudos: %s", "", visible.Body.String())
	}
	wantCounts := map[string]string{"Alice": "1 kudos", "Bob Example": "2 kudos", "Carol Example": "1 kudos"}
	gotNames := make([]string, 0, len(groupMatches))
	groupMessages := make(map[string]string, len(groupMatches))
	for _, group := range groupMatches {
		name, count, messages := group[1], group[2], group[3]
		gotNames = append(gotNames, name)
		groupMessages[name] = messages
		if wantCounts[name] != count {
			assert.Failf(t, "recipient %q count label = %q, want %q", "", name, count, wantCounts[name])
		}
	}
	if !strings.Contains(groupMessages["Bob Example"], "Спасибо за ревью") || !strings.Contains(groupMessages["Bob Example"], "Ещё спасибо Бобу") || !strings.Contains(groupMessages["Carol Example"], "Спасибо за архитектуру") || !strings.Contains(groupMessages["Alice"], "Спасибо за поддержку") {
		require.FailNowf(t, "kudos texts were not grouped under the correct recipients: %#v", "", groupMatches)
	}
	rows, err = h.db.Query(`SELECT m.display_name FROM kudos k JOIN team_members m ON m.id=k.recipient_member_id WHERE k.retro_id=? GROUP BY k.recipient_member_id,m.display_name ORDER BY min(k.position),m.display_name`, retroID)
	if err != nil {
		require.NoError(t, err)
	}
	var persistedRecipientOrder []string
	for rows.Next() {
		var name string
		if err := rows.Scan(&name); err != nil {
			require.NoError(t, err)
		}
		persistedRecipientOrder = append(persistedRecipientOrder, name)
	}
	if err := rows.Close(); err != nil {
		require.NoError(t, err)
	}
	if strings.Join(gotNames, ",") != strings.Join(persistedRecipientOrder, ",") {
		require.FailNowf(t, "recipient card order %v differs from order persisted by first kudos position %v", "", gotNames, persistedRecipientOrder)
	}
	repeated := serve(t, h.handler, http.MethodGet, path, "", []*http.Cookie{aliceCookie})
	repeatedGroups := regexp.MustCompile(`(?s)<article class="kudos-recipient">.*?<h3>(.*?)</h3>`).FindAllStringSubmatch(repeated.Body.String(), -1)
	repeatedNames := make([]string, 0, len(repeatedGroups))
	for _, group := range repeatedGroups {
		repeatedNames = append(repeatedNames, group[1])
	}
	if strings.Join(repeatedNames, ",") != strings.Join(gotNames, ",") {
		require.FailNowf(t, "recipient card order changed between requests: first %v, repeated %v", "", gotNames, repeatedNames)
	}
	if !strings.Contains(visible.Body.String(), "Carol Example") {
		require.FailNow(t, "archived kudos recipient disappeared from revealed history")
	}
	var orderBefore, orderAfter string
	if err := h.db.QueryRow(`SELECT group_concat(id, ',') FROM (SELECT id FROM kudos WHERE retro_id=? ORDER BY position,id)`, retroID).Scan(&orderBefore); err != nil {
		require.NoError(t, err)
	}
	_ = serve(t, h.handler, http.MethodGet, path, "", []*http.Cookie{aliceCookie})
	if err := h.db.QueryRow(`SELECT group_concat(id, ',') FROM (SELECT id FROM kudos WHERE retro_id=? ORDER BY position,id)`, retroID).Scan(&orderAfter); err != nil {
		require.NoError(t, err)
	}
	if orderBefore != orderAfter {
		require.FailNowf(t, "kudos reveal order changed: %q != %q", "", orderBefore, orderAfter)
	}
	var positioned int
	if err := h.db.QueryRow(`SELECT count(*) FROM kudos WHERE retro_id=? AND position IS NOT NULL`, retroID).Scan(&positioned); err != nil || positioned != 4 {
		require.FailNowf(t, "revealed kudos positions count %d, err=%v", "", positioned, err)
	}
}

func TestParticipantKudosActionUsesCurrentCollectingRetroCard(t *testing.T) {
	h := newHarness(t, &fakeMailer{})
	participant, _ := participantSession(t, h, h.team.ID, h.member.ID)
	noRetro := serve(t, h.handler, http.MethodGet, "/team", "", []*http.Cookie{participant})
	if strings.Contains(noRetro.Body.String(), `class="current-retro"`) || strings.Contains(noRetro.Body.String(), "Отправить kudos") {
		require.FailNow(t, "participant without a collecting retro should not see a current-retro card or kudos action")
	}
	admin := loginAdmin(t, h.handler, h.team.Name, h.password)
	create := func(title string) string {
		response := serve(t, h.handler, http.MethodPost, "/admin/retrospectives", url.Values{"csrf": {csrfFrom(t, h.handler, admin)}, "title": {title}, "facilitator_member_id": {string(h.member.ID)}}.Encode(), []*http.Cookie{admin})
		if response.Code != http.StatusSeeOther {
			require.FailNowf(t, "create %s: %d %s", "", title, response.Code, response.Body.String())
		}
		return strings.TrimPrefix(response.Header().Get("Location"), "/retrospectives/")
	}
	older, newer := create("Older"), create("Newer")
	if _, err := h.db.Exec(`UPDATE retrospectives SET created_at='2026-01-01T00:00:00Z' WHERE id=?`, older); err != nil {
		require.NoError(t, err)
	}
	if _, err := h.db.Exec(`UPDATE retrospectives SET created_at='2026-02-01T00:00:00Z' WHERE id=?`, newer); err != nil {
		require.NoError(t, err)
	}
	page := serve(t, h.handler, http.MethodGet, "/team", "", []*http.Cookie{participant})
	if !strings.Contains(page.Body.String(), "href=\"/retrospectives/"+older+"#tab-kudos\"") {
		require.FailNowf(t, "current retro card did not link to the earliest collecting retro's kudos form: %s", "", page.Body.String())
	}
	if !strings.Contains(page.Body.String(), `class="current-retro-actions"`) || strings.Contains(page.Body.String(), `class="kudos-nav-action`) {
		require.FailNow(t, "current retro card should contain the kudos action and the header should not")
	}
	board := serve(t, h.handler, http.MethodGet, "/retrospectives/"+older, "", []*http.Cookie{participant})
	if !regexp.MustCompile(`(?s)<select\s+id="kudos-entry"`).MatchString(board.Body.String()) {
		require.FailNowf(t, "current retro kudos link should target the recipient field: status %d, body %s", "", board.Code, board.Body.String())
	}
	adminPage := serve(t, h.handler, http.MethodGet, "/retrospectives", "", []*http.Cookie{admin})
	if strings.Contains(adminPage.Body.String(), "Отправить kudos") {
		require.FailNow(t, "administrator should not see the participant kudos action")
	}
}

func TestRetroBoardAndSSERequireTeamSession(t *testing.T) {
	h := newHarness(t, &fakeMailer{})
	adminCookie := loginAdmin(t, h.handler, h.team.Name, h.password)
	create := url.Values{"csrf": {csrfFrom(t, h.handler, adminCookie)}, "title": {"Access"}, "facilitator_member_id": {string(h.member.ID)}}
	response := serve(t, h.handler, http.MethodPost, "/admin/retrospectives", create.Encode(), []*http.Cookie{adminCookie})
	if response.Code != http.StatusSeeOther {
		require.FailNowf(t, "create retrospective response = %d", "", response.Code)
	}
	retroID := strings.TrimPrefix(response.Header().Get("Location"), "/retrospectives/")
	if board := serve(t, h.handler, http.MethodGet, "/retrospectives/"+retroID, "", nil); board.Code != http.StatusSeeOther {
		assert.Failf(t, "board without session status = %d, want redirect", "", board.Code)
	}
	if stream := serve(t, h.handler, http.MethodGet, "/retrospectives/"+retroID+"/events", "", nil); stream.Code != http.StatusUnauthorized {
		assert.Failf(t, "SSE without session status = %d, want 401", "", stream.Code)
	}
	otherTeam, _, err := h.teams.CreateTeam(context.Background(), "Other Team")
	if err != nil {
		require.FailNowf(t, "create other team: %v", "", err)
	}
	otherMember, err := h.teams.AddMember(context.Background(), otherTeam.ID, "Other", "other@example.com")
	if err != nil {
		require.FailNowf(t, "create other member: %v", "", err)
	}
	otherCookie, _ := participantSession(t, h, otherTeam.ID, otherMember.ID)
	if board := serve(t, h.handler, http.MethodGet, "/retrospectives/"+retroID, "", []*http.Cookie{otherCookie}); board.Code != http.StatusNotFound {
		assert.Failf(t, "board from another team status = %d, want 404", "", board.Code)
	}
	if stream := serve(t, h.handler, http.MethodGet, "/retrospectives/"+retroID+"/events", "", []*http.Cookie{otherCookie}); stream.Code != http.StatusNotFound {
		assert.Failf(t, "SSE from another team status = %d, want 404", "", stream.Code)
	}
}

func TestSSEPublishesGenericBoardChange(t *testing.T) {
	h := newHarness(t, &fakeMailer{})
	recipient, err := h.teams.AddMember(context.Background(), h.team.ID, "Recipient", "recipient@example.com")
	if err != nil {
		require.NoError(t, err)
	}
	adminCookie := loginAdmin(t, h.handler, h.team.Name, h.password)
	create := url.Values{"csrf": {csrfFrom(t, h.handler, adminCookie)}, "title": {"Live"}, "facilitator_member_id": {string(h.member.ID)}}
	response := serve(t, h.handler, http.MethodPost, "/admin/retrospectives", create.Encode(), []*http.Cookie{adminCookie})
	if response.Code != http.StatusSeeOther {
		require.FailNowf(t, "create retrospective response = %d", "", response.Code)
	}
	retroID := strings.TrimPrefix(response.Header().Get("Location"), "/retrospectives/")
	var kudosColumn string
	if err := h.db.QueryRow(`SELECT id FROM retro_columns WHERE retro_id=? AND kind='kudos'`, retroID).Scan(&kudosColumn); err != nil {
		require.NoError(t, err)
	}
	participantCookie, _ := participantSession(t, h, h.team.ID, h.member.ID)
	server := httptest.NewServer(h.handler)
	defer server.Close()
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, server.URL+"/retrospectives/"+retroID+"/events", nil)
	if err != nil {
		require.FailNowf(t, "create SSE request: %v", "", err)
	}
	request.AddCookie(participantCookie)
	type eventResult struct {
		status      int
		contentType string
		data        string
		err         error
	}
	eventRead := make(chan eventResult, 1)
	connected := make(chan struct{})
	go func() {
		responseStream, err := http.DefaultClient.Do(request)
		if err != nil {
			eventRead <- eventResult{err: err}
			return
		}
		defer func() { _ = responseStream.Body.Close() }()
		close(connected)
		reader := bufio.NewReader(responseStream.Body)
		for {
			line, err := reader.ReadString('\n')
			if err != nil {
				eventRead <- eventResult{status: responseStream.StatusCode, contentType: responseStream.Header.Get("Content-Type"), err: err}
				return
			}
			if strings.TrimSpace(line) == "data: refresh" {
				eventRead <- eventResult{status: responseStream.StatusCode, contentType: responseStream.Header.Get("Content-Type"), data: strings.TrimSpace(line)}
				return
			}
		}
	}()
	timer := time.NewTimer(2 * time.Second)
	defer timer.Stop()
	for {
		select {
		case <-connected:
			time.Sleep(50 * time.Millisecond)
			if _, addErr := h.retros.AddKudos(context.Background(), h.member.ID, domain.ID(retroID), domain.ID(kudosColumn), recipient.ID, "Скрытый текст SSE"); addErr != nil {
				eventRead <- eventResult{err: addErr}
				return
			}
			connected = nil
		default:
		}
		h.events.PublishBoardChanged(context.Background(), domain.ID(retroID))
		select {
		case result := <-eventRead:
			if result.err != nil {
				require.FailNowf(t, "read board event: %v", "", result.err)
			}
			if result.status != http.StatusOK || !strings.Contains(result.contentType, "text/event-stream") {
				require.FailNowf(t, "SSE response = %d, content type %q", "", result.status, result.contentType)
			}
			if result.data != "data: refresh" || strings.Contains(result.data, "Скрытый текст SSE") || strings.Contains(result.data, string(recipient.ID)) || strings.Contains(result.data, "@example.com") {
				require.FailNowf(t, "SSE exposed kudos data: %q", "", result.data)
			}
			return
		case <-time.After(20 * time.Millisecond):
		case <-timer.C:
			require.FailNow(t, "SSE client did not receive board-change event")
		}
	}
}

func participantSession(t *testing.T, h harness, teamID, memberID domain.ID) (*http.Cookie, string) {
	t.Helper()
	link, err := h.logins.CreateManualLoginLink(context.Background(), teamID, memberID, "http://example.test")
	if err != nil {
		require.FailNowf(t, "create participant login link: %v", "", err)
	}
	token := tokenFromLink(t, link)
	if confirmation := serve(t, h.handler, http.MethodGet, "/login/consume/"+token, "", nil); confirmation.Code != http.StatusOK {
		require.FailNowf(t, "participant confirmation page = %d", "", confirmation.Code)
	}
	joined := postLoginConsume(t, h.handler, token)
	cookie := findCookie(t, joined, "kudoretro_session")
	teamPage := serve(t, h.handler, http.MethodGet, "/team", "", []*http.Cookie{cookie})
	match := regexp.MustCompile(`name="csrf-token" content="([^"]+)"`).FindStringSubmatch(teamPage.Body.String())
	if len(match) != 2 {
		require.FailNowf(t, "participant CSRF token is missing: %s", "", teamPage.Body.String())
	}
	return cookie, match[1]
}
