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
	if initialBoard.Code != http.StatusOK || !strings.Contains(initialBoard.Body.String(), "Карточек собрано: 0") {
		t.Fatalf("initial board = %d: %s", initialBoard.Code, initialBoard.Body.String())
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
	cardCookie := findCookie(t, added, "kudoretro_edit_tokens_"+retroID)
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
	cardCookie = findCookie(t, secondAdded, "kudoretro_edit_tokens_"+retroID)
	ownCookies = []*http.Cookie{participantCookie, cardCookie}
	thirdCardForm := url.Values{"csrf": {participantCSRF}, "column_id": {columnID}, "body": {"Карточка для удаления"}}
	thirdAdded := serve(t, h.handler, http.MethodPost, boardPath+"/cards", thirdCardForm.Encode(), ownCookies)
	if thirdAdded.Code != http.StatusSeeOther {
		t.Fatalf("add third card response = %d", thirdAdded.Code)
	}
	cardCookie = findCookie(t, thirdAdded, "kudoretro_edit_tokens_"+retroID)
	ownCookies = []*http.Cookie{participantCookie, cardCookie}
	var thirdID string
	if err := h.db.QueryRow(`SELECT id FROM cards WHERE retro_id=? AND body=?`, retroID, "Карточка для удаления").Scan(&thirdID); err != nil {
		t.Fatal(err)
	}
	deleted := serve(t, h.handler, http.MethodPost, boardPath+"/cards/"+thirdID+"/delete", url.Values{"csrf": {participantCSRF}}.Encode(), ownCookies)
	if deleted.Code != http.StatusSeeOther {
		t.Fatalf("delete card response = %d: %s", deleted.Code, deleted.Body.String())
	}
	cardCookie = findCookie(t, deleted, "kudoretro_edit_tokens_"+retroID)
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
	if otherBoard.Code != http.StatusOK || strings.Contains(otherBoard.Body.String(), body) || strings.Contains(otherBoard.Body.String(), secondBody) || !strings.Contains(otherBoard.Body.String(), "Карточек собрано: 2") {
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
	if visibleBoard.Code != http.StatusOK || !strings.Contains(visibleBoard.Body.String(), "Обновлённый текст") {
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

func TestKudosUseActiveRecipientsAndSavedOrderWithRetroCookie(t *testing.T) {
	h := newHarness(t, &fakeMailer{})
	bob, err := h.teams.AddMember(context.Background(), h.team.ID, "Bob", "bob@example.com")
	if err != nil {
		t.Fatal(err)
	}
	carol, err := h.teams.AddMember(context.Background(), h.team.ID, "Carol", "carol@example.com")
	if err != nil {
		t.Fatal(err)
	}
	dave, err := h.teams.AddMember(context.Background(), h.team.ID, "Dave", "dave@example.com")
	if err != nil {
		t.Fatal(err)
	}
	admin := loginAdmin(t, h.handler, h.team.Name, h.password)
	created := serve(t, h.handler, http.MethodPost, "/admin/retrospectives", url.Values{"csrf": {csrfFrom(t, h.handler, admin)}, "title": {"Kudos"}, "facilitator_member_id": {string(h.member.ID)}}.Encode(), []*http.Cookie{admin})
	if created.Code != http.StatusSeeOther {
		t.Fatalf("create retrospective: %d %s", created.Code, created.Body.String())
	}
	retroID := strings.TrimPrefix(created.Header().Get("Location"), "/retrospectives/")
	var kudosColumn string
	if err := h.db.QueryRow(`SELECT id FROM retro_columns WHERE retro_id=? AND kind='kudos'`, retroID).Scan(&kudosColumn); err != nil {
		t.Fatal(err)
	}
	var regularColumn string
	if err := h.db.QueryRow(`SELECT id FROM retro_columns WHERE retro_id=? AND kind='regular' ORDER BY position LIMIT 1`, retroID).Scan(&regularColumn); err != nil {
		t.Fatal(err)
	}
	participant, csrf := participantSession(t, h, h.team.ID, h.member.ID)
	path := "/retrospectives/" + retroID
	cardAdded := serve(t, h.handler, http.MethodPost, path+"/cards", url.Values{"csrf": {csrf}, "column_id": {regularColumn}, "body": {"Card token shares the cookie"}}.Encode(), []*http.Cookie{participant})
	if cardAdded.Code != http.StatusSeeOther {
		t.Fatalf("add card for shared-cookie check: %d", cardAdded.Code)
	}
	cardEditCookie := findCookie(t, cardAdded, "kudoretro_edit_tokens_"+retroID)
	postKudos := func(recipient domain.ID, message string, cookies []*http.Cookie) *httptest.ResponseRecorder {
		form := url.Values{"csrf": {csrf}, "column_id": {kudosColumn}, "recipient_member_id": {string(recipient)}, "message": {message}}
		return serve(t, h.handler, http.MethodPost, path+"/kudos", form.Encode(), cookies)
	}
	wrongColumn := url.Values{"csrf": {csrf}, "column_id": {regularColumn}, "recipient_member_id": {string(bob.ID)}, "message": {"Wrong column"}}
	if response := serve(t, h.handler, http.MethodPost, path+"/kudos", wrongColumn.Encode(), []*http.Cookie{participant, cardEditCookie}); response.Code != http.StatusNotFound {
		t.Fatalf("kudos into regular column status=%d, want 404", response.Code)
	}
	if response := postKudos(h.member.ID, "Self kudos", []*http.Cookie{participant, cardEditCookie}); response.Code != http.StatusBadRequest {
		t.Fatalf("self kudos status=%d, want 400", response.Code)
	}
	if err := h.teams.ArchiveMember(context.Background(), h.team.ID, dave.ID); err != nil {
		t.Fatal(err)
	}
	if response := postKudos(dave.ID, "Archived recipient", []*http.Cookie{participant, cardEditCookie}); response.Code != http.StatusNotFound {
		t.Fatalf("archived recipient status=%d, want 404", response.Code)
	}
	added := postKudos(bob.ID, "Kudos A", []*http.Cookie{participant, cardEditCookie})
	if added.Code != http.StatusSeeOther {
		t.Fatalf("add kudos A: %d %s", added.Code, added.Body.String())
	}
	editCookie := findCookie(t, added, "kudoretro_edit_tokens_"+retroID)
	if !editCookie.HttpOnly || editCookie.Path != path || editCookie.SameSite != http.SameSiteLaxMode || editCookie.Name != cardEditCookie.Name {
		t.Fatalf("edit cookie attributes=%#v", editCookie)
	}
	if strings.Contains(added.Body.String(), editCookie.Value) {
		t.Fatal("kudos edit token was returned in HTML")
	}
	cookies := []*http.Cookie{participant, editCookie}
	added = postKudos(carol.ID, "Kudos B", cookies)
	if added.Code != http.StatusSeeOther {
		t.Fatalf("add kudos B: %d", added.Code)
	}
	editCookie = findCookie(t, added, "kudoretro_edit_tokens_"+retroID)
	cookies = []*http.Cookie{participant, editCookie}
	added = postKudos(bob.ID, "Kudos C", cookies)
	if added.Code != http.StatusSeeOther {
		t.Fatalf("add kudos C: %d", added.Code)
	}
	editCookie = findCookie(t, added, "kudoretro_edit_tokens_"+retroID)
	cookies = []*http.Cookie{participant, editCookie}
	owner := serve(t, h.handler, http.MethodGet, path, "", cookies)
	if !strings.Contains(owner.Body.String(), "Мои kudos") || !strings.Contains(owner.Body.String(), "Kudos A") || strings.Contains(owner.Body.String(), editCookie.Value) {
		t.Fatalf("own kudos block or cookie-token handling failed: %s", owner.Body.String())
	}
	for _, token := range strings.Split(editCookie.Value, ",") {
		if strings.Contains(owner.Body.String(), token) {
			t.Fatal("raw kudos edit token leaked into the page")
		}
	}
	for _, excluded := range []domain.ID{h.member.ID, dave.ID} {
		if strings.Contains(owner.Body.String(), `value="`+string(excluded)+`"`) {
			t.Fatalf("self or archived member %s is offered as a kudos recipient", excluded)
		}
	}
	var editID, deleteID string
	if err := h.db.QueryRow(`SELECT id FROM kudos WHERE retro_id=? AND message='Kudos C'`, retroID).Scan(&editID); err != nil {
		t.Fatal(err)
	}
	if err := h.db.QueryRow(`SELECT id FROM kudos WHERE retro_id=? AND message='Kudos B'`, retroID).Scan(&deleteID); err != nil {
		t.Fatal(err)
	}
	editForm := url.Values{"csrf": {csrf}, "recipient_member_id": {string(carol.ID)}, "message": {"Kudos C edited"}}
	if response := serve(t, h.handler, http.MethodPost, path+"/kudos/"+editID+"/edit", editForm.Encode(), cookies); response.Code != http.StatusSeeOther {
		t.Fatalf("edit kudos status=%d: %s", response.Code, response.Body.String())
	}
	deleteForm := url.Values{"csrf": {csrf}}
	deleted := serve(t, h.handler, http.MethodPost, path+"/kudos/"+deleteID+"/delete", deleteForm.Encode(), cookies)
	if deleted.Code != http.StatusSeeOther {
		t.Fatalf("delete kudos status=%d", deleted.Code)
	}
	editCookie = findCookie(t, deleted, "kudoretro_edit_tokens_"+retroID)
	if len(strings.Split(editCookie.Value, ",")) != 3 {
		t.Fatalf("edit cookie still contains deleted token: %q", editCookie.Value)
	}
	var tokenHash string
	if err := h.db.QueryRow(`SELECT edit_token_hash FROM kudos WHERE retro_id=? AND message='Kudos A'`, retroID).Scan(&tokenHash); err != nil {
		t.Fatal(err)
	}
	matchedHash := false
	for _, token := range strings.Split(editCookie.Value, ",") {
		digest := sha256.Sum256([]byte(token))
		if tokenHash == hex.EncodeToString(digest[:]) {
			matchedHash = true
		}
	}
	if !matchedHash {
		t.Fatal("kudos token hash does not match the retro cookie")
	}
	other, _ := participantSession(t, h, h.team.ID, bob.ID)
	blind := serve(t, h.handler, http.MethodGet, path, "", []*http.Cookie{other})
	if strings.Contains(blind.Body.String(), "Kudos A") || strings.Contains(blind.Body.String(), "Bob") || !strings.Contains(blind.Body.String(), "Kudos собрано: 2") {
		t.Fatalf("kudos details were disclosed during collection: %s", blind.Body.String())
	}
	facilitator, facilitatorCSRF := participantSession(t, h, h.team.ID, h.member.ID)
	revealed := serve(t, h.handler, http.MethodPost, "/admin/retrospectives/"+retroID+"/reveal", url.Values{"csrf": {facilitatorCSRF}}.Encode(), []*http.Cookie{facilitator})
	if revealed.Code != http.StatusSeeOther {
		t.Fatalf("reveal status=%d", revealed.Code)
	}
	fragment := serve(t, h.handler, http.MethodGet, path+"/fragment", "", []*http.Cookie{other})
	if fragment.Code != http.StatusOK || strings.Contains(strings.ToLower(fragment.Body.String()), "<form") {
		t.Fatalf("revealed board fragment=%d %s", fragment.Code, fragment.Body.String())
	}
	var first, second string
	rows, err := h.db.Query(`SELECT message FROM kudos WHERE retro_id=? ORDER BY position`, retroID)
	if err != nil {
		t.Fatal(err)
	}
	if !rows.Next() || rows.Scan(&first) != nil || !rows.Next() || rows.Scan(&second) != nil {
		t.Fatal("expected two revealed kudos positions")
	}
	if err := rows.Close(); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(fragment.Body.String(), first) || strings.Index(fragment.Body.String(), second) < strings.Index(fragment.Body.String(), first) {
		t.Fatalf("fragment order differs from saved positions: first=%q second=%q body=%s", first, second, fragment.Body.String())
	}
	carolSession, _ := participantSession(t, h, h.team.ID, carol.ID)
	secondClient := serve(t, h.handler, http.MethodGet, path+"/fragment", "", []*http.Cookie{carolSession})
	if !strings.Contains(secondClient.Body.String(), first) || strings.Index(secondClient.Body.String(), second) < strings.Index(secondClient.Body.String(), first) {
		t.Fatalf("second client sees a different kudos order: %s", secondClient.Body.String())
	}
	var authorColumns int
	if err := h.db.QueryRow(`SELECT count(*) FROM pragma_table_info('kudos') WHERE name LIKE '%sender%' OR name LIKE '%author%'`).Scan(&authorColumns); err != nil {
		t.Fatal(err)
	}
	if authorColumns != 0 {
		t.Fatal("kudos schema stores sender identity")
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
