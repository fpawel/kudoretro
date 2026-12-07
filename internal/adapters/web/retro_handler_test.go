package web_test

import (
	"bufio"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"net/http"
	"net/http/httptest"
	"net/url"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/fpawel/kudoretro/internal/domain"
)

func TestBlindCardCollectionAndReveal(t *testing.T) {
	h := newHarness(t, &fakeMailer{})
	secondMember, err := h.teams.AddMember(context.Background(), h.team.ID, "Bob", "bob@example.com")
	if err != nil {
		t.Fatalf("add second participant: %v", err)
	}
	adminCookie := loginAdmin(t, h.handler, h.team.Name, h.password)
	adminCSRF := csrfFrom(t, h.handler, adminCookie)
	createForm := url.Values{"csrf": {adminCSRF}, "title": {"Retro 1"}, "facilitator_member_id": {string(h.member.ID)}}
	created := serve(t, h.handler, http.MethodPost, "/admin/retrospectives", createForm.Encode(), []*http.Cookie{adminCookie})
	if created.Code != http.StatusSeeOther {
		t.Fatalf("create retrospective response = %d: %s", created.Code, created.Body.String())
	}
	retroID := strings.TrimPrefix(created.Header().Get("Location"), "/retrospectives/")
	var columnID string
	if err := h.db.QueryRow(`SELECT id FROM retro_columns WHERE retro_id = ? AND kind = 'regular' ORDER BY position LIMIT 1`, retroID).Scan(&columnID); err != nil {
		t.Fatalf("find first regular column: %v", err)
	}
	participantCookie, participantCSRF := participantSession(t, h, h.team.ID, h.member.ID)
	otherCookie, _ := participantSession(t, h, h.team.ID, secondMember.ID)
	boardPath := "/retrospectives/" + retroID
	initialBoard := serve(t, h.handler, http.MethodGet, boardPath, "", []*http.Cookie{participantCookie})
	if initialBoard.Code != http.StatusOK || !strings.Contains(initialBoard.Body.String(), `class="phase-badge phase-badge--collect">Сбор</span>`) || !strings.Contains(initialBoard.Body.String(), "0 карточек") || strings.Contains(initialBoard.Body.String(), "Карточек собрано:") || !strings.Contains(initialBoard.Body.String(), "Откроется после завершения сбора") {
		t.Fatalf("initial board = %d: %s", initialBoard.Code, initialBoard.Body.String())
	}
	if !strings.Contains(initialBoard.Body.String(), `class="board-column board-column--kudos"`) || !strings.Contains(initialBoard.Body.String(), "Отправка kudos появится позже") {
		t.Fatal("board does not show the future kudos column")
	}
	englishRequest := httptest.NewRequest(http.MethodGet, boardPath, nil)
	englishRequest.Header.Set("Accept-Language", "en")
	englishRequest.AddCookie(participantCookie)
	englishResponse := httptest.NewRecorder()
	h.handler.ServeHTTP(englishResponse, englishRequest)
	if !strings.Contains(englishResponse.Body.String(), `lang="en"`) || !strings.Contains(englishResponse.Body.String(), "Collecting") || strings.Contains(englishResponse.Body.String(), ">collect<") {
		t.Fatalf("English phase label was not rendered: %s", englishResponse.Body.String())
	}
	fragment := serve(t, h.handler, http.MethodGet, boardPath+"/fragment", "", []*http.Cookie{participantCookie})
	if fragment.Code != http.StatusOK || strings.Contains(strings.ToLower(fragment.Body.String()), "<form") {
		t.Fatalf("board fragment must be served separately without forms: %d %s", fragment.Code, fragment.Body.String())
	}
	body := "Скрытый текст обратной связи"
	cardForm := url.Values{"csrf": {participantCSRF}, "column_id": {columnID}, "body": {body}}
	added := serve(t, h.handler, http.MethodPost, boardPath+"/cards", cardForm.Encode(), []*http.Cookie{participantCookie})
	if added.Code != http.StatusSeeOther {
		t.Fatalf("add card response = %d: %s", added.Code, added.Body.String())
	}
	cardCookie := findCookie(t, added, "kudoretro_cards_"+retroID)
	if !cardCookie.HttpOnly || cardCookie.Path != boardPath {
		t.Fatalf("card cookie attributes = %#v", cardCookie)
	}
	ownCookies := []*http.Cookie{participantCookie, cardCookie}
	ownerBoard := serve(t, h.handler, http.MethodGet, boardPath, "", ownCookies)
	if strings.Contains(ownerBoard.Body.String(), cardCookie.Value) || !strings.Contains(ownerBoard.Body.String(), body) || strings.Contains(strings.ToLower(ownerBoard.Body.String()), "сохраните его") {
		t.Fatalf("owner did not receive own-card controls or leaked token UI: %s", ownerBoard.Body.String())
	}
	secondBody := "Ещё один скрытый текст"
	secondCardForm := url.Values{"csrf": {participantCSRF}, "column_id": {columnID}, "body": {secondBody}}
	secondAdded := serve(t, h.handler, http.MethodPost, boardPath+"/cards", secondCardForm.Encode(), ownCookies)
	if secondAdded.Code != http.StatusSeeOther {
		t.Fatalf("add second card response = %d: %s", secondAdded.Code, secondAdded.Body.String())
	}
	cardCookie = findCookie(t, secondAdded, "kudoretro_cards_"+retroID)
	ownCookies = []*http.Cookie{participantCookie, cardCookie}
	thirdCardForm := url.Values{"csrf": {participantCSRF}, "column_id": {columnID}, "body": {"Карточка для удаления"}}
	thirdAdded := serve(t, h.handler, http.MethodPost, boardPath+"/cards", thirdCardForm.Encode(), ownCookies)
	if thirdAdded.Code != http.StatusSeeOther {
		t.Fatalf("add third card response = %d", thirdAdded.Code)
	}
	cardCookie = findCookie(t, thirdAdded, "kudoretro_cards_"+retroID)
	ownCookies = []*http.Cookie{participantCookie, cardCookie}
	var thirdID string
	if err := h.db.QueryRow(`SELECT id FROM cards WHERE retro_id=? AND body=?`, retroID, "Карточка для удаления").Scan(&thirdID); err != nil {
		t.Fatal(err)
	}
	deleted := serve(t, h.handler, http.MethodPost, boardPath+"/cards/"+thirdID+"/delete", url.Values{"csrf": {participantCSRF}}.Encode(), ownCookies)
	if deleted.Code != http.StatusSeeOther {
		t.Fatalf("delete card response = %d: %s", deleted.Code, deleted.Body.String())
	}
	cardCookie = findCookie(t, deleted, "kudoretro_cards_"+retroID)
	ownCookies = []*http.Cookie{participantCookie, cardCookie}
	editToken := strings.Split(cardCookie.Value, ",")[0]
	digest := sha256.Sum256([]byte(editToken))
	var storedHash string
	if err := h.db.QueryRow(`SELECT edit_token_hash FROM cards WHERE retro_id = ? AND body = ?`, retroID, body).Scan(&storedHash); err != nil {
		t.Fatalf("read card edit token hash: %v", err)
	}
	if storedHash != hex.EncodeToString(digest[:]) {
		t.Fatal("card edit token was stored without hashing")
	}
	otherBoard := serve(t, h.handler, http.MethodGet, boardPath, "", []*http.Cookie{otherCookie})
	if otherBoard.Code != http.StatusOK || strings.Contains(otherBoard.Body.String(), body) || strings.Contains(otherBoard.Body.String(), secondBody) || !strings.Contains(otherBoard.Body.String(), "2 карточки") {
		t.Fatalf("blind collection leaked card text or missed its count: %d %s", otherBoard.Code, otherBoard.Body.String())
	}
	var cardID string
	if err := h.db.QueryRow(`SELECT id FROM cards WHERE retro_id = ? AND body = ?`, retroID, body).Scan(&cardID); err != nil {
		t.Fatalf("read card ID: %v", err)
	}
	editForm := url.Values{"csrf": {participantCSRF}, "body": {"Обновлённый текст"}}
	if response := serve(t, h.handler, http.MethodPost, boardPath+"/cards/"+cardID+"/edit", editForm.Encode(), ownCookies); response.Code != http.StatusSeeOther {
		t.Fatalf("edit with valid token response = %d: %s", response.Code, response.Body.String())
	}
	revealForm := url.Values{"csrf": {adminCSRF}}
	revealed := serve(t, h.handler, http.MethodPost, "/admin/retrospectives/"+retroID+"/reveal", revealForm.Encode(), []*http.Cookie{adminCookie})
	if revealed.Code != http.StatusSeeOther {
		t.Fatalf("reveal response = %d: %s", revealed.Code, revealed.Body.String())
	}
	visibleBoard := serve(t, h.handler, http.MethodGet, boardPath, "", []*http.Cookie{otherCookie})
	if visibleBoard.Code != http.StatusOK || !strings.Contains(visibleBoard.Body.String(), "Обновлённый текст") || !strings.Contains(visibleBoard.Body.String(), "Группировка") || strings.Contains(visibleBoard.Body.String(), ">grouping<") {
		t.Fatalf("revealed board did not show updated card: %d %s", visibleBoard.Code, visibleBoard.Body.String())
	}
	var phase string
	var positions string
	var cardCount int
	if err := h.db.QueryRow(`SELECT r.phase, group_concat(c.position, ','), count(c.id) FROM retrospectives r JOIN cards c ON c.retro_id = r.id WHERE r.id = ? GROUP BY r.id`, retroID).Scan(&phase, &positions, &cardCount); err != nil {
		t.Fatalf("read revealed phase and positions: %v", err)
	}
	if phase != "grouping" || cardCount != 2 || !strings.Contains(positions, "0") || !strings.Contains(positions, "1") {
		t.Errorf("revealed phase=%q positions=%q cardCount=%d, want grouping and positions 0 and 1", phase, positions, cardCount)
	}
	if !strings.Contains(visibleBoard.Body.String(), secondBody) {
		t.Error("revealed board is missing the second card")
	}
	if response := serve(t, h.handler, http.MethodPost, boardPath+"/cards", cardForm.Encode(), ownCookies); response.Code != http.StatusNotFound {
		t.Errorf("card submission after reveal status = %d, want 404", response.Code)
	}
}

func TestFacilitatorCanRevealButOrdinaryParticipantCannot(t *testing.T) {
	h := newHarness(t, &fakeMailer{})
	member, err := h.teams.AddMember(context.Background(), h.team.ID, "Bob", "bob@example.com")
	if err != nil {
		t.Fatal(err)
	}
	admin := loginAdmin(t, h.handler, h.team.Name, h.password)
	form := url.Values{"csrf": {csrfFrom(t, h.handler, admin)}, "title": {"Facilitator"}, "facilitator_member_id": {string(h.member.ID)}}
	created := serve(t, h.handler, http.MethodPost, "/admin/retrospectives", form.Encode(), []*http.Cookie{admin})
	if created.Code != http.StatusSeeOther {
		t.Fatalf("create status %d", created.Code)
	}
	id := strings.TrimPrefix(created.Header().Get("Location"), "/retrospectives/")
	facilitator, facilitatorCSRF := participantSession(t, h, h.team.ID, h.member.ID)
	ordinary, ordinaryCSRF := participantSession(t, h, h.team.ID, member.ID)
	facilitatorBoard := serve(t, h.handler, http.MethodGet, "/retrospectives/"+id, "", []*http.Cookie{facilitator})
	ordinaryBoard := serve(t, h.handler, http.MethodGet, "/retrospectives/"+id, "", []*http.Cookie{ordinary})
	if !strings.Contains(facilitatorBoard.Body.String(), "Завершить сбор") || strings.Contains(ordinaryBoard.Body.String(), "Завершить сбор") {
		t.Fatal("phase button visibility does not match facilitator permissions")
	}
	path := "/admin/retrospectives/" + id + "/reveal"
	if res := serve(t, h.handler, http.MethodPost, path, url.Values{"csrf": {ordinaryCSRF}}.Encode(), []*http.Cookie{ordinary}); res.Code != http.StatusForbidden {
		t.Fatalf("ordinary participant reveal status %d, want 403", res.Code)
	}
	if res := serve(t, h.handler, http.MethodPost, path, url.Values{"csrf": {facilitatorCSRF}}.Encode(), []*http.Cookie{facilitator}); res.Code != http.StatusSeeOther {
		t.Fatalf("facilitator reveal status %d: %s", res.Code, res.Body.String())
	}
}

func TestRetroBoardAndSSERequireTeamSession(t *testing.T) {
	h := newHarness(t, &fakeMailer{})
	adminCookie := loginAdmin(t, h.handler, h.team.Name, h.password)
	create := url.Values{"csrf": {csrfFrom(t, h.handler, adminCookie)}, "title": {"Access"}, "facilitator_member_id": {string(h.member.ID)}}
	response := serve(t, h.handler, http.MethodPost, "/admin/retrospectives", create.Encode(), []*http.Cookie{adminCookie})
	if response.Code != http.StatusSeeOther {
		t.Fatalf("create retrospective response = %d", response.Code)
	}
	retroID := strings.TrimPrefix(response.Header().Get("Location"), "/retrospectives/")
	if board := serve(t, h.handler, http.MethodGet, "/retrospectives/"+retroID, "", nil); board.Code != http.StatusSeeOther {
		t.Errorf("board without session status = %d, want redirect", board.Code)
	}
	if stream := serve(t, h.handler, http.MethodGet, "/retrospectives/"+retroID+"/events", "", nil); stream.Code != http.StatusUnauthorized {
		t.Errorf("SSE without session status = %d, want 401", stream.Code)
	}
	otherTeam, _, err := h.teams.CreateTeam(context.Background(), "Other Team")
	if err != nil {
		t.Fatalf("create other team: %v", err)
	}
	otherMember, err := h.teams.AddMember(context.Background(), otherTeam.ID, "Other", "other@example.com")
	if err != nil {
		t.Fatalf("create other member: %v", err)
	}
	otherCookie, _ := participantSession(t, h, otherTeam.ID, otherMember.ID)
	if board := serve(t, h.handler, http.MethodGet, "/retrospectives/"+retroID, "", []*http.Cookie{otherCookie}); board.Code != http.StatusNotFound {
		t.Errorf("board from another team status = %d, want 404", board.Code)
	}
	if stream := serve(t, h.handler, http.MethodGet, "/retrospectives/"+retroID+"/events", "", []*http.Cookie{otherCookie}); stream.Code != http.StatusNotFound {
		t.Errorf("SSE from another team status = %d, want 404", stream.Code)
	}
}

func TestSSEPublishesGenericBoardChange(t *testing.T) {
	h := newHarness(t, &fakeMailer{})
	adminCookie := loginAdmin(t, h.handler, h.team.Name, h.password)
	create := url.Values{"csrf": {csrfFrom(t, h.handler, adminCookie)}, "title": {"Live"}, "facilitator_member_id": {string(h.member.ID)}}
	response := serve(t, h.handler, http.MethodPost, "/admin/retrospectives", create.Encode(), []*http.Cookie{adminCookie})
	if response.Code != http.StatusSeeOther {
		t.Fatalf("create retrospective response = %d", response.Code)
	}
	retroID := strings.TrimPrefix(response.Header().Get("Location"), "/retrospectives/")
	participantCookie, _ := participantSession(t, h, h.team.ID, h.member.ID)
	server := httptest.NewServer(h.handler)
	defer server.Close()
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, server.URL+"/retrospectives/"+retroID+"/events", nil)
	if err != nil {
		t.Fatalf("create SSE request: %v", err)
	}
	request.AddCookie(participantCookie)
	type eventResult struct {
		status      int
		contentType string
		err         error
	}
	eventRead := make(chan eventResult, 1)
	go func() {
		responseStream, err := http.DefaultClient.Do(request)
		if err != nil {
			eventRead <- eventResult{err: err}
			return
		}
		defer func() { _ = responseStream.Body.Close() }()
		reader := bufio.NewReader(responseStream.Body)
		for {
			line, err := reader.ReadString('\n')
			if err != nil {
				eventRead <- eventResult{status: responseStream.StatusCode, contentType: responseStream.Header.Get("Content-Type"), err: err}
				return
			}
			if strings.TrimSpace(line) == "data: refresh" {
				eventRead <- eventResult{status: responseStream.StatusCode, contentType: responseStream.Header.Get("Content-Type")}
				return
			}
		}
	}()
	timer := time.NewTimer(2 * time.Second)
	defer timer.Stop()
	for {
		h.events.PublishBoardChanged(context.Background(), domain.ID(retroID))
		select {
		case result := <-eventRead:
			if result.err != nil {
				t.Fatalf("read board event: %v", result.err)
			}
			if result.status != http.StatusOK || !strings.Contains(result.contentType, "text/event-stream") {
				t.Fatalf("SSE response = %d, content type %q", result.status, result.contentType)
			}
			return
		case <-time.After(20 * time.Millisecond):
		case <-timer.C:
			t.Fatal("SSE client did not receive board-change event")
		}
	}
}

func participantSession(t *testing.T, h harness, teamID, memberID domain.ID) (*http.Cookie, string) {
	t.Helper()
	link, err := h.logins.CreateManualLoginLink(context.Background(), teamID, memberID, "http://example.test")
	if err != nil {
		t.Fatalf("create participant login link: %v", err)
	}
	token := tokenFromLink(t, link)
	if confirmation := serve(t, h.handler, http.MethodGet, "/login/consume/"+token, "", nil); confirmation.Code != http.StatusOK {
		t.Fatalf("participant confirmation page = %d", confirmation.Code)
	}
	joined := postLoginConsume(t, h.handler, token)
	cookie := findCookie(t, joined, "kudoretro_session")
	teamPage := serve(t, h.handler, http.MethodGet, "/team", "", []*http.Cookie{cookie})
	match := regexp.MustCompile(`name="csrf-token" content="([^"]+)"`).FindStringSubmatch(teamPage.Body.String())
	if len(match) != 2 {
		t.Fatalf("participant CSRF token is missing: %s", teamPage.Body.String())
	}
	return cookie, match[1]
}
