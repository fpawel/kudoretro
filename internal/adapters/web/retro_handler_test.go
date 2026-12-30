package web_test

import (
	"bufio"
	"bytes"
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
	"strings"
	"testing"
	"time"

	"github.com/fpawel/kudoretro/internal/adapters/sqlite"
	webadapter "github.com/fpawel/kudoretro/internal/adapters/web"
	"github.com/fpawel/kudoretro/internal/app"
	"github.com/fpawel/kudoretro/internal/domain"
	"github.com/fpawel/kudoretro/internal/i18n"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const testPersonalKeyChangedMessage = "Пароль изменён во время голосования. Ваши голоса учтены, но доголосовать в этом раунде нельзя."

func personalKeyForTest(t *testing.T, h *harness, memberID domain.ID) app.PersonalKey {
	t.Helper()
	member, err := h.teams.ValidateMemberSession(context.Background(), h.team.ID, memberID)
	require.NoError(t, err)
	account, err := sqlite.NewTeamRepository(h.db).FindPasswordAccountByMembership(context.Background(), member.TeamID, member.ID)
	require.NoError(t, err)
	key, err := (testPasswordHasher{}).DerivePersonalKey(h.credentials[memberID], account.KeySalt)
	require.NoError(t, err)
	return key
}

func ownerTagForTest(t *testing.T, h *harness, retroID string, memberID, entryID domain.ID) string {
	t.Helper()
	key := personalKeyForTest(t, h, memberID)
	mac := hmac.New(sha256.New, key[:])
	_, _ = mac.Write([]byte("owner-tag|" + retroID + "|" + string(memberID) + "|" + string(entryID)))
	return hex.EncodeToString(mac.Sum(nil))
}

func hasBoardColumnCount(markup string, columnID domain.ID, count int) bool {
	pattern := regexp.MustCompile(`(?s)<button\s+class="board-tab"[^>]*data-column-id="` + string(columnID) + `"[^>]*>.*?<span\s+class="board-tab-count"[^>]*>\s*` + fmt.Sprint(count) + `\s*</span>`)
	return pattern.MatchString(markup)
}

func boardTabSelected(markup, key string) bool {
	key = regexp.QuoteMeta(key)
	tab := regexp.MustCompile(`(?s)<button\s+class="board-tab[^"]*"\s+id="tab-` + key + `"[^>]*aria-selected="true"`)
	panel := regexp.MustCompile(`(?s)<section\s+class="board-tab-panel[^"]*"\s+id="panel-` + key + `"[^>]*>`)
	match := panel.FindString(markup)
	return tab.MatchString(markup) && match != "" && !strings.Contains(match, " hidden")
}

func TestCollectionTabCountersShowOnlyCurrentMemberEntries(t *testing.T) {
	t.Parallel()
	h := newHarness(t, nil)
	ctx := context.Background()
	retro, err := h.retros.Create(ctx, h.team.ID, "Collection own counters", h.admin.ID)
	require.NoError(t, err)
	board, err := h.retros.Board(ctx, h.team.ID, retro.ID)
	require.NoError(t, err)
	regularColumn := board.Columns[0]
	kudosColumn := board.Columns[2]

	adminKey := personalKeyForTest(t, &h, h.admin.ID)
	memberKey := personalKeyForTest(t, &h, h.member.ID)
	_, err = h.retros.AddCard(ctx, adminKey, h.admin.ID, retro.ID, regularColumn.ID, "Admin card")
	require.NoError(t, err)
	_, err = h.retros.AddCard(ctx, memberKey, h.member.ID, retro.ID, regularColumn.ID, "Member card")
	require.NoError(t, err)
	h.advance(3 * time.Second)
	_, err = h.retros.AddKudos(ctx, adminKey, h.admin.ID, retro.ID, kudosColumn.ID, h.member.ID, "Admin kudos")
	require.NoError(t, err)
	h.advance(3 * time.Second)
	_, err = h.retros.AddKudos(ctx, memberKey, h.member.ID, retro.ID, kudosColumn.ID, h.admin.ID, "Member kudos")
	require.NoError(t, err)

	adminCookie, _ := participantSession(t, &h, h.team.ID, h.admin.ID)
	memberCookie, _ := participantSession(t, &h, h.team.ID, h.member.ID)
	for _, cookie := range []*http.Cookie{adminCookie, memberCookie} {
		page := serve(t, h.handler, http.MethodGet, "/retrospectives/"+string(retro.ID), "", []*http.Cookie{cookie})
		require.Equal(t, http.StatusOK, page.Code)
		markup := page.Body.String()
		assert.True(t, hasBoardColumnCount(markup, regularColumn.ID, 1), "regular collection tab should count only this member's card")
		assert.True(t, hasBoardColumnCount(markup, kudosColumn.ID, 1), "kudos collection tab should count only this member's kudos")
		assert.Contains(t, markup, `data-hint-title="Ваших записей: 1"`)
		assert.NotContains(t, markup, `data-hint-title="Ваших записей: 2"`)
	}
}

func TestPersonalSummaryUsesOnlySessionMemberAndRevealedTeamData(t *testing.T) {
	t.Parallel()
	h := newHarness(t, nil)
	ctx := context.Background()
	recipient, err := h.teams.AddMember(ctx, h.team.ID, "Carol Summary", "carol-summary@example.test")
	require.NoError(t, err)
	adminCookie, _ := participantSession(t, &h, h.team.ID, h.admin.ID)
	adminEmpty := serve(t, h.handler, http.MethodGet, "/profile/summary?member_id="+string(recipient.ID), "", []*http.Cookie{adminCookie})
	require.Equal(t, http.StatusOK, adminEmpty.Code)
	assert.Contains(t, adminEmpty.Body.String(), i18n.Text("ru", "profile.summary_empty"))
	assert.NotContains(t, adminEmpty.Body.String(), string(recipient.ID))
	assert.NotContains(t, adminEmpty.Body.String(), "member-summary-retro")

	retro, err := h.retros.Create(ctx, h.team.ID, "Summary retro", h.admin.ID)
	require.NoError(t, err)
	board, err := h.retros.Board(ctx, h.team.ID, retro.ID)
	require.NoError(t, err)
	var kudosColumn domain.ID
	for _, column := range board.Columns {
		if column.Kind == domain.ColumnKudos {
			kudosColumn = column.ID
		}
	}
	adminKey := personalKeyForTest(t, &h, h.admin.ID)
	memberKey := personalKeyForTest(t, &h, h.member.ID)
	firstMessage, secondMessage := "Thanks for the clear plan", "Thanks for spotting the issue"
	_, err = h.retros.AddKudos(ctx, adminKey, h.admin.ID, retro.ID, kudosColumn, recipient.ID, firstMessage)
	require.NoError(t, err)
	_, err = h.retros.AddKudos(ctx, memberKey, h.member.ID, retro.ID, kudosColumn, recipient.ID, secondMessage)
	require.NoError(t, err)
	recipientCookie, _ := participantSession(t, &h, h.team.ID, recipient.ID)
	collectionSummary := serve(t, h.handler, http.MethodGet, "/profile/summary?member_id="+string(h.admin.ID), "", []*http.Cookie{recipientCookie})
	require.Equal(t, http.StatusOK, collectionSummary.Code)
	assert.NotContains(t, collectionSummary.Body.String(), firstMessage)
	assert.NotContains(t, collectionSummary.Body.String(), secondMessage)
	assert.Contains(t, collectionSummary.Body.String(), i18n.Text("ru", "profile.summary_empty"))

	require.NoError(t, h.retros.Reveal(ctx, h.team.ID, retro.ID))
	require.NoError(t, h.retros.StartVoting(ctx, h.team.ID, retro.ID, 1))
	require.NoError(t, h.retros.FinishVoting(ctx, h.team.ID, retro.ID))
	actionBody := "Prepare a rollout checklist"
	_, err = h.retros.AddActionItem(ctx, h.team.ID, retro.ID, actionBody, recipient.ID)
	require.NoError(t, err)
	visibleSummary := serve(t, h.handler, http.MethodGet, "/profile/summary?member_id="+string(h.admin.ID), "", []*http.Cookie{recipientCookie})
	require.Equal(t, http.StatusOK, visibleSummary.Code)
	assert.Contains(t, visibleSummary.Body.String(), firstMessage)
	assert.Contains(t, visibleSummary.Body.String(), secondMessage)
	assert.Contains(t, visibleSummary.Body.String(), "2 kudos")
	assert.Contains(t, visibleSummary.Body.String(), actionBody)
	assert.Contains(t, visibleSummary.Body.String(), i18n.Text("ru", "action_items.open"))
	assert.NotContains(t, visibleSummary.Body.String(), h.admin.DisplayName)
	assert.NotContains(t, visibleSummary.Body.String(), h.member.DisplayName)
	assert.NotContains(t, visibleSummary.Body.String(), "owner_tag")
	assert.NotContains(t, visibleSummary.Body.String(), "name=\"member_id\"")

	noOtherMemberRoute := serve(t, h.handler, http.MethodGet, "/profile/summary/"+string(h.admin.ID), "", []*http.Cookie{adminCookie})
	assert.Equal(t, http.StatusNotFound, noOtherMemberRoute.Code)
}

func TestPostHandlersReturnBadRequestForMalformedIDsAndNotFoundForMissingObjects(t *testing.T) {
	t.Parallel()
	h := newHarness(t, nil)
	ctx := context.Background()
	retro, err := h.retros.Create(ctx, h.team.ID, "Request validation", h.admin.ID)
	require.NoError(t, err)
	adminCookie, csrf := participantSession(t, &h, h.team.ID, h.admin.ID)
	board, err := h.retros.Board(ctx, h.team.ID, retro.ID)
	require.NoError(t, err)
	regularColumn := board.Columns[0].ID
	adminCookiePath := "/retrospectives/" + string(retro.ID)

	invalidIDCases := []struct {
		path string
		form url.Values
	}{
		{path: adminCookiePath + "/cards", form: url.Values{"column_id": {"bad-id"}, "body": {"text"}}},
		{path: adminCookiePath + "/kudos", form: url.Values{"column_id": {"bad-id"}, "recipient_member_id": {string(h.member.ID)}, "message": {"text"}}},
		{path: adminCookiePath + "/cards/edit", form: url.Values{"entry_id": {"bad-id"}}},
		{path: adminCookiePath + "/cards/update", form: url.Values{"entry_id": {"bad-id"}, "body": {"text"}}},
		{path: adminCookiePath + "/cards/delete", form: url.Values{"entry_id": {"bad-id"}}},
		{path: adminCookiePath + "/kudos/edit", form: url.Values{"entry_id": {"bad-id"}}},
		{path: adminCookiePath + "/kudos/update", form: url.Values{"entry_id": {"bad-id"}, "recipient_member_id": {string(h.member.ID)}, "message": {"text"}}},
		{path: adminCookiePath + "/kudos/delete", form: url.Values{"entry_id": {"bad-id"}}},
		{path: adminCookiePath + "/entries/delete", form: url.Values{"entry_type": {"card"}, "entry_id": {"bad-id"}}},
		{path: adminCookiePath + "/votes/add", form: url.Values{"kind": {"card"}, "entry_id": {"bad-id"}}},
		{path: adminCookiePath + "/reactions/add", form: url.Values{"kind": {"clap"}, "kudos_id": {"bad-id"}}},
		{path: adminCookiePath + "/group", form: url.Values{"source_kind": {"card"}, "source_id": {"bad-id"}, "target_kind": {"card"}, "target_id": {string(domain.NewID())}}},
		{path: adminCookiePath + "/groups/title", form: url.Values{"theme_id": {"bad-id"}, "title": {"title"}}},
		{path: adminCookiePath + "/groups/remove-card", form: url.Values{"theme_id": {"bad-id"}, "card_id": {string(domain.NewID())}}},
		{path: adminCookiePath + "/action-items", form: url.Values{"body": {"text"}, "responsible_member_id": {"bad-id"}}},
		{path: adminCookiePath + "/action-items/edit", form: url.Values{"action_item_id": {"bad-id"}}},
		{path: adminCookiePath + "/action-items/update", form: url.Values{"action_item_id": {"bad-id"}, "body": {"text"}}},
		{path: adminCookiePath + "/action-items/delete", form: url.Values{"action_item_id": {"bad-id"}}},
		{path: "/action-items/toggle", form: url.Values{"source": {"team"}, "action_item_id": {"bad-id"}}},
		{path: "/admin/members/bad-id/name", form: url.Values{"display_name": {"Changed"}}},
		{path: "/admin/members/bad-id/archive", form: url.Values{}},
		{path: "/admin/members/bad-id/activation", form: url.Values{}},
		{path: "/admin/members/bad-id/admin", form: url.Values{"is_admin": {"true"}}},
	}
	for _, test := range invalidIDCases {
		test.form.Set("csrf", csrf)
		response := serve(t, h.handler, http.MethodPost, test.path, test.form.Encode(), []*http.Cookie{adminCookie})
		assert.Equal(t, http.StatusBadRequest, response.Code, test.path)
	}

	invalidValueCases := []struct {
		path string
		form url.Values
	}{
		{path: "/retrospectives", form: url.Values{"title": {"Title"}, "facilitator_member_id": {"invalid"}}},
		{path: adminCookiePath + "/facilitator", form: url.Values{"facilitator_member_id": {"invalid"}}},
		{path: adminCookiePath + "/votes/add", form: url.Values{"kind": {"invalid"}, "entry_id": {string(domain.NewID())}}},
		{path: adminCookiePath + "/reactions/add", form: url.Values{"kind": {"invalid"}, "kudos_id": {string(domain.NewID())}}},
		{path: adminCookiePath + "/group", form: url.Values{"source_kind": {"invalid"}, "source_id": {string(domain.NewID())}, "target_kind": {"card"}, "target_id": {string(domain.NewID())}}},
		{path: "/admin/members/" + string(h.member.ID) + "/admin", form: url.Values{"is_admin": {"sometimes"}}},
		{path: "/admin/members", form: url.Values{"members": {"invalid roster row"}}},
		{path: "/action-items/toggle", form: url.Values{"source": {"team"}, "action_item_id": {string(domain.NewID())}, "completed": {"yes"}}},
		{path: adminCookiePath + "/voting/start", form: url.Values{"budget": {"invalid"}}},
	}
	for _, test := range invalidValueCases {
		test.form.Set("csrf", csrf)
		response := serve(t, h.handler, http.MethodPost, test.path, test.form.Encode(), []*http.Cookie{adminCookie})
		assert.Equal(t, http.StatusBadRequest, response.Code, test.path)
	}
	_, err = h.db.ExecContext(context.Background(), `UPDATE retrospectives SET phase = 'discussion', votes_per_column = 3 WHERE id = ?`, retro.ID)
	require.NoError(t, err)
	invalidActionItem := serve(t, h.handler, http.MethodPost, adminCookiePath+"/action-items", url.Values{"csrf": {csrf}, "body": {""}}.Encode(), []*http.Cookie{adminCookie})
	assert.Equal(t, http.StatusBadRequest, invalidActionItem.Code, adminCookiePath+"/action-items")

	missingCases := []struct {
		path string
		form url.Values
	}{
		{path: "/retrospectives/" + string(domain.NewID()) + "/cards", form: url.Values{"column_id": {string(regularColumn)}, "body": {"text"}}},
		{path: adminCookiePath + "/cards/delete", form: url.Values{"entry_id": {string(domain.NewID())}}},
		{path: adminCookiePath + "/action-items/delete", form: url.Values{"action_item_id": {string(domain.NewID())}}},
		{path: "/admin/members/" + string(domain.NewID()) + "/archive", form: url.Values{}},
	}
	for _, test := range missingCases {
		test.form.Set("csrf", csrf)
		response := serve(t, h.handler, http.MethodPost, test.path, test.form.Encode(), []*http.Cookie{adminCookie})
		assert.Equal(t, http.StatusNotFound, response.Code, test.path)
	}
	missingToggle := url.Values{
		"csrf": {csrf}, "source": {"team"}, "action_item_id": {string(domain.NewID())}, "completed": {"false"},
	}
	missingToggleResponse := serve(t, h.handler, http.MethodPost, "/action-items/toggle", missingToggle.Encode(), []*http.Cookie{adminCookie})
	assert.Equal(t, http.StatusNotFound, missingToggleResponse.Code)
	assert.Contains(t, missingToggleResponse.Body.String(), "Договорённость уже удалена.")
}

type retroBoardErrorRepository struct {
	app.RetroRepository
	err error
}

func (r retroBoardErrorRepository) GetRetroBoard(context.Context, domain.ID, domain.ID) (domain.RetroBoard, error) {
	return domain.RetroBoard{}, r.err
}

func handlerWithRetroRepository(t *testing.T, h *harness, repository app.RetroRepository) http.Handler {
	t.Helper()
	retros := app.NewRetroService(repository, h.teams, h.events, app.NewCreationRateLimiter(time.Now))
	handler, err := webadapter.NewHandler(h.teams, app.DisabledMailer{}, h.passwordAuth,
		app.NewAvatarService(h.teams, sqlite.NewTeamRepository(h.db)), retros, h.events, testCookieSecret, "http://example.test")
	require.NoError(t, err)
	return handler
}

func TestVotingMutationDistinguishesPermissionAndBoardErrors(t *testing.T) {
	t.Parallel()
	h := newHarness(t, &fakeMailer{})
	bob, err := h.teams.AddMember(context.Background(), h.team.ID, "Bob Voter", "bob-voter@example.com")
	require.NoError(t, err)
	retro, err := h.retros.Create(context.Background(), h.team.ID, "Voting authorization", h.member.ID)
	require.NoError(t, err)

	facilitatorCookie, facilitatorCSRF := participantSession(t, &h, h.team.ID, h.member.ID)
	bobCookie, bobCSRF := participantSession(t, &h, h.team.ID, bob.ID)
	paths := []struct {
		path string
		form url.Values
	}{
		{path: "/retrospectives/" + string(retro.ID) + "/voting/start", form: url.Values{"csrf": {facilitatorCSRF}, "budget": {"3"}}},
		{path: "/retrospectives/" + string(retro.ID) + "/voting/finish", form: url.Values{"csrf": {facilitatorCSRF}}},
	}

	failingHandler := handlerWithRetroRepository(t, &h, retroBoardErrorRepository{
		RetroRepository: sqlite.NewRetroRepository(h.db),
		err:             sql.ErrConnDone,
	})
	for _, test := range paths {
		response := serve(t, failingHandler, http.MethodPost, test.path, test.form.Encode(), []*http.Cookie{facilitatorCookie})
		assert.Equal(t, http.StatusInternalServerError, response.Code, test.path)
	}

	for _, test := range paths {
		form := url.Values{"csrf": {bobCSRF}}
		if strings.HasSuffix(test.path, "/start") {
			form.Set("budget", "3")
		}
		response := serve(t, h.handler, http.MethodPost, test.path, form.Encode(), []*http.Cookie{bobCookie})
		assert.Equal(t, http.StatusForbidden, response.Code, test.path)
	}

	for _, action := range []struct {
		path string
		form url.Values
	}{
		{path: "/retrospectives/" + string(domain.NewID()) + "/voting/start", form: url.Values{"csrf": {facilitatorCSRF}, "budget": {"3"}}},
		{path: "/retrospectives/" + string(domain.NewID()) + "/voting/finish", form: url.Values{"csrf": {facilitatorCSRF}}},
	} {
		response := serve(t, h.handler, http.MethodPost, action.path, action.form.Encode(), []*http.Cookie{facilitatorCookie})
		assert.Equal(t, http.StatusNotFound, response.Code, action.path)
	}
}

func TestFacilitatorReassignmentRefreshesPermissionsAndRejectsParticipants(t *testing.T) {
	t.Parallel()
	h := newHarness(t, nil)
	bob, err := h.teams.AddMember(context.Background(), h.team.ID, "Bob Facilitator", "bob-facilitator@example.test")
	require.NoError(t, err)
	carol, err := h.teams.AddMember(context.Background(), h.team.ID, "Carol Participant", "carol-facilitator@example.test")
	require.NoError(t, err)
	retro, err := h.retros.Create(context.Background(), h.team.ID, "Facilitator transfer", h.member.ID)
	require.NoError(t, err)
	oldCookie, oldCSRF := participantSession(t, &h, h.team.ID, h.member.ID)
	bobCookie, bobCSRF := participantSession(t, &h, h.team.ID, bob.ID)
	carolCookie, carolCSRF := participantSession(t, &h, h.team.ID, carol.ID)
	path := "/retrospectives/" + string(retro.ID)

	transfer := url.Values{"csrf": {oldCSRF}, "facilitator_member_id": {string(bob.ID)}}
	response := serveWithHeaders(t, h.handler, http.MethodPost, path+"/facilitator", transfer.Encode(), []*http.Cookie{oldCookie}, http.Header{"HX-Request": {"true"}})
	require.Equal(t, http.StatusNoContent, response.Code)

	oldBoard := serve(t, h.handler, http.MethodGet, path, "", []*http.Cookie{oldCookie})
	require.Equal(t, http.StatusOK, oldBoard.Code)
	assert.NotContains(t, oldBoard.Body.String(), `data-facilitator-reassignment-toggle`, "former facilitator should lose facilitator controls on the next request")
	assert.NotContains(t, oldBoard.Body.String(), "Раскрыть карточки")
	newBoard := serve(t, h.handler, http.MethodGet, path, "", []*http.Cookie{bobCookie})
	require.Equal(t, http.StatusOK, newBoard.Code)
	assert.Contains(t, newBoard.Body.String(), `data-facilitator-reassignment-toggle`, "new facilitator should immediately receive facilitator controls")
	assert.Contains(t, newBoard.Body.String(), "Раскрыть карточки")
	sameFacilitator := url.Values{"csrf": {bobCSRF}, "facilitator_member_id": {string(bob.ID)}}
	sameResponse := serveWithHeaders(t, h.handler, http.MethodPost, path+"/facilitator", sameFacilitator.Encode(), []*http.Cookie{bobCookie}, http.Header{"HX-Request": {"true"}})
	assert.Equal(t, http.StatusNoContent, sameResponse.Code, "keeping the current facilitator should be a successful no-op")

	unauthorized := url.Values{"csrf": {carolCSRF}, "facilitator_member_id": {string(carol.ID)}}
	forbidden := serve(t, h.handler, http.MethodPost, path+"/facilitator", unauthorized.Encode(), []*http.Cookie{carolCookie})
	assert.Equal(t, http.StatusForbidden, forbidden.Code)
	oldPhaseAction := serve(t, h.handler, http.MethodPost, path+"/reveal", url.Values{"csrf": {oldCSRF}}.Encode(), []*http.Cookie{oldCookie})
	assert.Equal(t, http.StatusForbidden, oldPhaseAction.Code, "former facilitator must lose phase permissions immediately")

	adminCookie, _ := participantSession(t, &h, h.team.ID, h.admin.ID)
	adminTransfer := url.Values{"csrf": {csrfFrom(t, h.handler, adminCookie)}, "facilitator_member_id": {string(carol.ID)}}
	adminResponse := serveWithHeaders(t, h.handler, http.MethodPost, path+"/facilitator", adminTransfer.Encode(), []*http.Cookie{adminCookie}, http.Header{"HX-Request": {"true"}})
	assert.Equal(t, http.StatusNoContent, adminResponse.Code, "an administrator who is not the facilitator can reassign the role")
	archiveWarning := serve(t, h.handler, http.MethodGet, "/admin/members/"+string(carol.ID)+"/archive/confirm", "", []*http.Cookie{adminCookie})
	require.Equal(t, http.StatusOK, archiveWarning.Code)
	assert.Contains(t, archiveWarning.Body.String(), "Facilitator transfer")
	_, err = h.db.ExecContext(context.Background(), `UPDATE retrospectives SET phase = 'results', votes_per_column = 3 WHERE id = ?`, retro.ID)
	require.NoError(t, err)
	resultsTransfer := url.Values{"csrf": {carolCSRF}, "facilitator_member_id": {string(bob.ID)}}
	resultsResponse := serveWithHeaders(t, h.handler, http.MethodPost, path+"/facilitator", resultsTransfer.Encode(), []*http.Cookie{carolCookie}, http.Header{"HX-Request": {"true"}})
	require.Equal(t, http.StatusConflict, resultsResponse.Code)
	assert.Contains(t, resultsResponse.Body.String(), "В итогах нельзя сменить ведущего.")
}

func TestArchiveConfirmationListsOnlyNonResultsRetrosLedByMember(t *testing.T) {
	t.Parallel()
	h := newHarness(t, nil)
	resultsRetro, err := h.retros.Create(context.Background(), h.team.ID, "Finished retro", h.member.ID)
	require.NoError(t, err)
	_, err = h.db.ExecContext(context.Background(), `UPDATE retrospectives SET phase = 'results', votes_per_column = 3 WHERE id = ?`, resultsRetro.ID)
	require.NoError(t, err)
	_, err = h.retros.Create(context.Background(), h.team.ID, "Still active retro", h.member.ID)
	require.NoError(t, err)
	adminCookie, _ := participantSession(t, &h, h.team.ID, h.admin.ID)
	response := serve(t, h.handler, http.MethodGet, "/admin/members/"+string(h.member.ID)+"/archive/confirm", "", []*http.Cookie{adminCookie})
	require.Equal(t, http.StatusOK, response.Code)
	assert.Contains(t, response.Body.String(), "Still active retro")
	assert.NotContains(t, response.Body.String(), "Finished retro")
}

func TestModeratedEntryDeletionAllowedOnlyForFacilitatorBeforeVoting(t *testing.T) {
	t.Parallel()
	h := newHarness(t, nil)
	bob, err := h.teams.AddMember(context.Background(), h.team.ID, "Bob Participant", "bob-moderation@example.test")
	require.NoError(t, err)
	retro, err := h.retros.Create(context.Background(), h.team.ID, "Moderation", h.member.ID)
	require.NoError(t, err)
	board, err := h.retros.Board(context.Background(), h.team.ID, retro.ID)
	require.NoError(t, err)
	var columnID domain.ID
	for _, column := range board.Columns {
		if column.Kind == domain.ColumnRegular {
			columnID = column.ID
			break
		}
	}
	require.NotEmpty(t, columnID)
	card, err := h.retros.AddCard(context.Background(), personalKeyForTest(t, &h, h.member.ID), h.member.ID, retro.ID, columnID, "Inappropriate card text")
	require.NoError(t, err)
	secondCard, err := h.retros.AddCard(context.Background(), personalKeyForTest(t, &h, bob.ID), bob.ID, retro.ID, columnID, "Another card")
	require.NoError(t, err)
	managerCookie, managerCSRF := participantSession(t, &h, h.team.ID, h.member.ID)
	bobCookie, bobCSRF := participantSession(t, &h, h.team.ID, bob.ID)
	require.NoError(t, h.retros.Reveal(context.Background(), h.team.ID, retro.ID))
	boardPage := serve(t, h.handler, http.MethodGet, "/retrospectives/"+string(retro.ID), "", []*http.Cookie{managerCookie})
	require.Equal(t, http.StatusOK, boardPage.Code)
	assert.Contains(t, boardPage.Body.String(), `class="moderated-entry-delete`)
	deleteCard := url.Values{"csrf": {managerCSRF}, "entry_type": {"card"}, "entry_id": {string(card.ID)}}
	deleted := serveWithHeaders(t, h.handler, http.MethodPost, "/retrospectives/"+string(retro.ID)+"/entries/delete", deleteCard.Encode(), []*http.Cookie{managerCookie}, http.Header{"HX-Request": {"true"}})
	require.Equal(t, http.StatusNoContent, deleted.Code)
	participantDelete := url.Values{"csrf": {bobCSRF}, "entry_type": {"card"}, "entry_id": {string(secondCard.ID)}}
	forbidden := serveWithHeaders(t, h.handler, http.MethodPost, "/retrospectives/"+string(retro.ID)+"/entries/delete", participantDelete.Encode(), []*http.Cookie{bobCookie}, http.Header{"HX-Request": {"true"}})
	assert.Equal(t, http.StatusForbidden, forbidden.Code)

	_, err = h.db.ExecContext(context.Background(), `UPDATE retrospectives SET phase = 'voting', votes_per_column = 3 WHERE id = ?`, retro.ID)
	require.NoError(t, err)
	boardPage = serve(t, h.handler, http.MethodGet, "/retrospectives/"+string(retro.ID), "", []*http.Cookie{managerCookie})
	require.Equal(t, http.StatusOK, boardPage.Code)
	assert.NotContains(t, boardPage.Body.String(), `aria-label="Удалить запись"`)
	lateDelete := url.Values{"csrf": {managerCSRF}, "entry_type": {"card"}, "entry_id": {string(secondCard.ID)}}
	refused := serveWithHeaders(t, h.handler, http.MethodPost, "/retrospectives/"+string(retro.ID)+"/entries/delete", lateDelete.Encode(), []*http.Cookie{managerCookie}, http.Header{"HX-Request": {"true"}})
	assert.Equal(t, http.StatusConflict, refused.Code)
	var cardCount int
	require.NoError(t, h.db.QueryRowContext(context.Background(), "SELECT count(*) FROM cards WHERE id = ?", secondCard.ID).Scan(&cardCount))
	assert.Equal(t, 1, cardCount)
}

func TestRetroListShowsFacilitatorsAndLatestNonResultsRetro(t *testing.T) {
	t.Parallel()
	h := newHarness(t, nil)
	archivedFacilitator, err := h.teams.AddMember(context.Background(), h.team.ID, "Archived Facilitator", "archived-facilitator@example.test")
	require.NoError(t, err)
	older, err := h.retros.Create(context.Background(), h.team.ID, "Older results", archivedFacilitator.ID)
	require.NoError(t, err)
	_, err = h.db.ExecContext(context.Background(), `UPDATE retrospectives SET phase = 'results', votes_per_column = 3, created_at = ? WHERE id = ?`, "2025-01-01T10:00:00.000000000Z", older.ID)
	require.NoError(t, err)
	newest, err := h.retros.Create(context.Background(), h.team.ID, "Newest collecting", h.admin.ID)
	require.NoError(t, err)
	_, err = h.db.ExecContext(context.Background(), `UPDATE retrospectives SET created_at = ? WHERE id = ?`, "2025-01-03T10:00:00.000000000Z", newest.ID)
	require.NoError(t, err)
	require.NoError(t, h.teams.ArchiveMember(context.Background(), h.team.ID, archivedFacilitator.ID))

	cookie, _ := participantSession(t, &h, h.team.ID, h.admin.ID)
	page := serve(t, h.handler, http.MethodGet, "/retrospectives", "", []*http.Cookie{cookie})
	require.Equal(t, http.StatusOK, page.Code)
	body := page.Body.String()
	assert.Contains(t, body, "retro-list-facilitator--archived")
	assert.Contains(t, body, "Archived Facilitator")
	assert.Contains(t, body, `class="member-avatar member-avatar--sm"`)
	assert.Contains(t, body, "01.01.2025")
	assert.NotContains(t, body, "10:00")
	assert.Contains(t, body, `class="current-retro"`)
	assert.Contains(t, body, "Newest collecting")
	assert.Contains(t, body, `class="current-retro-title-link" href="/retrospectives/`+string(newest.ID)+`"`)
	assert.Contains(t, body, `aria-label="Текущее ретро: Newest collecting"`)
	assert.Contains(t, body, `data-hint-title="Текущее ретро"`)
	assert.Contains(t, body, `current-retro-delete-form`)
	tableMarkup := strings.SplitN(body, `<table class="retro-table">`, 2)
	require.Len(t, tableMarkup, 2)
	tableMarkup = strings.SplitN(tableMarkup[1], `</table>`, 2)
	require.Len(t, tableMarkup, 2)
	assert.Contains(t, tableMarkup[0], "Older results")
	assert.NotContains(t, tableMarkup[0], "Newest collecting")
	assert.Contains(t, tableMarkup[0], "Прошлые ретро")

	memberCookie, _ := participantSession(t, &h, h.team.ID, h.member.ID)
	memberPage := serve(t, h.handler, http.MethodGet, "/retrospectives", "", []*http.Cookie{memberCookie})
	require.Equal(t, http.StatusOK, memberPage.Code)
	assert.NotContains(t, memberPage.Body.String(), `current-retro-delete-form`, "ordinary participants cannot delete the current retro")

	_, err = h.db.ExecContext(context.Background(), `UPDATE retrospectives SET phase = 'results', votes_per_column = 3 WHERE id = ?`, newest.ID)
	require.NoError(t, err)
	page = serve(t, h.handler, http.MethodGet, "/retrospectives", "", []*http.Cookie{cookie})
	require.Equal(t, http.StatusOK, page.Code)
	assert.NotContains(t, page.Body.String(), "class=\"current-retro\"", "all-results teams have no current retrospective")
	assert.NotContains(t, page.Body.String(), "Отправить kudos", "kudos action only appears while collecting")

	page = serve(t, h.handler, http.MethodGet, "/retrospectives", "", []*http.Cookie{cookie})
	require.Equal(t, http.StatusOK, page.Code)
	assert.NotContains(t, page.Body.String(), `class="current-retro"`)
}

func TestRetroListHidesPastRetrosTableWhenNothingIsFinished(t *testing.T) {
	t.Parallel()
	h := newHarness(t, nil)
	_, err := h.retros.Create(context.Background(), h.team.ID, "Current only", h.admin.ID)
	require.NoError(t, err)
	cookie, _ := participantSession(t, &h, h.team.ID, h.admin.ID)
	page := serve(t, h.handler, http.MethodGet, "/retrospectives", "", []*http.Cookie{cookie})
	require.Equal(t, http.StatusOK, page.Code)
	assert.Contains(t, page.Body.String(), `<h1 class="visually-hidden">Ретроспективы</h1>`)
	assert.NotContains(t, page.Body.String(), `class="retro-table"`)
}

func TestCurrentRetroDeleteButtonRequiresAdminAndEligibleRetro(t *testing.T) {
	t.Parallel()
	h := newHarness(t, nil)
	ctx := context.Background()
	retro, err := h.retros.Create(ctx, h.team.ID, "Current deletion visibility", h.admin.ID)
	require.NoError(t, err)
	adminCookie, _ := participantSession(t, &h, h.team.ID, h.admin.ID)
	memberCookie, _ := participantSession(t, &h, h.team.ID, h.member.ID)
	adminPage := func() *httptest.ResponseRecorder {
		t.Helper()
		return serve(t, h.handler, http.MethodGet, "/retrospectives", "", []*http.Cookie{adminCookie})
	}
	memberPage := func() *httptest.ResponseRecorder {
		t.Helper()
		return serve(t, h.handler, http.MethodGet, "/retrospectives", "", []*http.Cookie{memberCookie})
	}
	assertAdminCanDelete := func(expected bool) {
		t.Helper()
		page := adminPage()
		require.Equal(t, http.StatusOK, page.Code)
		button := strings.Contains(page.Body.String(), `class="owned-icon-button owned-delete"`)
		assert.Equal(t, expected, button)
		member := memberPage()
		require.Equal(t, http.StatusOK, member.Code)
		assert.NotContains(t, member.Body.String(), `class="owned-icon-button owned-delete"`)
	}
	assertAdminCanDelete(true)

	_, err = h.db.ExecContext(ctx, `UPDATE retrospectives SET phase='grouping' WHERE id=?`, retro.ID)
	require.NoError(t, err)
	assertAdminCanDelete(true)

	_, err = h.db.ExecContext(ctx, `UPDATE retrospectives SET phase='voting', votes_per_column=1 WHERE id=?`, retro.ID)
	require.NoError(t, err)
	assertAdminCanDelete(false)

	_, err = h.db.ExecContext(ctx, `UPDATE retrospectives SET phase='collect', votes_per_column=NULL WHERE id=?`, retro.ID)
	require.NoError(t, err)
	board, err := h.retros.Board(ctx, h.team.ID, retro.ID)
	require.NoError(t, err)
	key := personalKeyForTest(t, &h, h.admin.ID)
	card, err := h.retros.AddCard(ctx, key, h.admin.ID, retro.ID, board.Columns[0].ID, "Card with a vote")
	require.NoError(t, err)
	_, err = h.db.ExecContext(ctx, `INSERT INTO votes (retro_id, voter_key, column_id, card_id) VALUES (?, 'test-voter', ?, ?)`, retro.ID, board.Columns[0].ID, card.ID)
	require.NoError(t, err)
	assertAdminCanDelete(false)
	_, err = h.db.ExecContext(ctx, `DELETE FROM votes WHERE retro_id=?`, retro.ID)
	require.NoError(t, err)

	_, err = h.db.ExecContext(ctx, `INSERT INTO action_items (id, team_id, retro_id, body, created_at) VALUES (?, ?, ?, 'Keep this', ?)`, domain.NewID(), h.team.ID, retro.ID, time.Now().UTC().Format(time.RFC3339Nano))
	require.NoError(t, err)
	assertAdminCanDelete(false)
}

func TestOnlyOneUnfinishedRetroAndCreationResumesAfterResults(t *testing.T) {
	t.Parallel()
	h := newHarness(t, nil)
	ctx := context.Background()
	first, err := h.retros.Create(ctx, h.team.ID, "Current retro", h.admin.ID)
	require.NoError(t, err)
	_, err = h.retros.Create(ctx, h.team.ID, "Duplicate retro", h.admin.ID)
	require.ErrorIs(t, err, app.ErrUnfinishedRetro)

	cookie, csrf := participantSession(t, &h, h.team.ID, h.admin.ID)
	post := serve(t, h.handler, http.MethodPost, "/retrospectives", url.Values{
		"csrf": {csrf}, "title": {"Duplicate retro"}, "facilitator_member_id": {string(h.admin.ID)},
	}.Encode(), []*http.Cookie{cookie})
	require.Equal(t, http.StatusConflict, post.Code)
	require.Contains(t, post.Body.String(), "Сначала завершите текущее ретро.")
	englishPost := serve(t, h.handler, http.MethodPost, "/retrospectives", url.Values{
		"csrf": {csrf}, "title": {"Duplicate retro"}, "facilitator_member_id": {string(h.admin.ID)},
	}.Encode(), []*http.Cookie{cookie, {Name: "kudoretro_language", Value: "en", Path: "/", HttpOnly: true, Secure: true, SameSite: http.SameSiteLaxMode}})
	require.Equal(t, http.StatusConflict, englishPost.Code)
	require.Contains(t, englishPost.Body.String(), "Finish the current retro before starting another one.")

	for _, query := range []string{"", "?after=" + string(first.ID)} {
		response := serve(t, h.handler, http.MethodGet, "/retrospectives/new"+query, "", []*http.Cookie{cookie})
		require.Equal(t, http.StatusSeeOther, response.Code)
		require.Equal(t, "/retrospectives/"+string(first.ID), response.Header().Get("Location"))
	}
	require.NoError(t, h.retros.Reveal(ctx, h.team.ID, first.ID))
	require.NoError(t, h.retros.StartVoting(ctx, h.team.ID, first.ID, 1))
	require.NoError(t, h.retros.FinishVoting(ctx, h.team.ID, first.ID))
	require.NoError(t, h.retros.FinishDiscussion(ctx, h.team.ID, first.ID))

	created := serve(t, h.handler, http.MethodPost, "/retrospectives", url.Values{
		"csrf": {csrf}, "title": {"Next retro"}, "facilitator_member_id": {string(h.admin.ID)},
	}.Encode(), []*http.Cookie{cookie})
	require.Equal(t, http.StatusSeeOther, created.Code, "creation should work once the previous retro reaches results")
}

func TestRetrospectiveDeletionPermissionsPhasesAndCleanup(t *testing.T) {
	t.Parallel()
	h := newHarness(t, nil)
	ctx := context.Background()
	facilitator, err := h.teams.AddMember(ctx, h.team.ID, "Facilitator", "facilitator@example.test")
	require.NoError(t, err)
	participant, err := h.teams.AddMember(ctx, h.team.ID, "Participant", "participant@example.test")
	require.NoError(t, err)
	adminCookie, adminCSRF := participantSession(t, &h, h.team.ID, h.admin.ID)
	facilitatorCookie, facilitatorCSRF := participantSession(t, &h, h.team.ID, facilitator.ID)
	participantCookie, participantCSRF := participantSession(t, &h, h.team.ID, participant.ID)

	create := func(title string, facilitatorID domain.ID) domain.Retrospective {
		t.Helper()
		retro, createErr := h.retros.Create(ctx, h.team.ID, title, facilitatorID)
		require.NoError(t, createErr)
		return retro
	}
	removeRetro := func(retroID domain.ID, cookie *http.Cookie, csrf string) *httptest.ResponseRecorder {
		t.Helper()
		return serve(t, h.handler, http.MethodPost, "/retrospectives/"+string(retroID)+"/delete", url.Values{"csrf": {csrf}}.Encode(), []*http.Cookie{cookie})
	}
	collect := create("Collect delete", h.admin.ID)
	assert.Equal(t, http.StatusForbidden, removeRetro(collect.ID, facilitatorCookie, facilitatorCSRF).Code, "non-admin facilitator cannot delete")
	assert.Equal(t, http.StatusForbidden, removeRetro(collect.ID, participantCookie, participantCSRF).Code, "ordinary participant cannot delete")
	allowed := removeRetro(collect.ID, adminCookie, adminCSRF)
	require.Equal(t, http.StatusSeeOther, allowed.Code, allowed.Body.String())
	assertRetroRowsRemoved(t, h.db, collect.ID)

	grouping := create("Grouping delete", h.admin.ID)
	groupingBoard, err := h.retros.Board(ctx, h.team.ID, grouping.ID)
	require.NoError(t, err)
	personalKey := personalKeyForTest(t, &h, h.admin.ID)
	cardA, err := h.retros.AddCard(ctx, personalKey, h.admin.ID, grouping.ID, groupingBoard.Columns[0].ID, "First card")
	require.NoError(t, err)
	h.advance(3 * time.Second)
	cardB, err := h.retros.AddCard(ctx, personalKey, h.admin.ID, grouping.ID, groupingBoard.Columns[0].ID, "Second card")
	require.NoError(t, err)
	h.advance(3 * time.Second)
	kudos, err := h.retros.AddKudos(ctx, personalKey, h.admin.ID, grouping.ID, groupingBoard.Columns[2].ID, participant.ID, "Thanks")
	require.NoError(t, err)
	require.NoError(t, h.retros.Reveal(ctx, h.team.ID, grouping.ID))
	require.NoError(t, h.retros.Group(ctx, h.team.ID, grouping.ID,
		app.GroupingEntry{Kind: app.GroupingCard, ID: cardA.ID}, app.GroupingEntry{Kind: app.GroupingCard, ID: cardB.ID}))
	_, err = h.db.ExecContext(ctx, `INSERT INTO retro_member_keys (retro_id, member_id, key_check) VALUES (?, ?, 'test-key')`, grouping.ID, h.admin.ID)
	require.NoError(t, err)
	_, err = h.db.ExecContext(ctx, `INSERT INTO kudos_reactions (retro_id, kudos_id, kind, reaction_key) VALUES (?, ?, 'heart', 'reaction-key')`, grouping.ID, kudos.ID)
	require.NoError(t, err)
	_, err = h.db.ExecContext(ctx, `INSERT INTO kudos_reaction_totals (retro_id, kudos_id, kind, reaction_count) VALUES (?, ?, 'heart', 1)`, grouping.ID, kudos.ID)
	require.NoError(t, err)
	allowed = removeRetro(grouping.ID, adminCookie, adminCSRF)
	require.Equal(t, http.StatusSeeOther, allowed.Code, allowed.Body.String())
	assertRetroRowsRemoved(t, h.db, grouping.ID)

	for _, phase := range []string{"voting", "discussion", "results"} {
		retro := create("Cannot delete "+phase, h.admin.ID)
		_, execErr := h.db.ExecContext(ctx, `UPDATE retrospectives SET phase=?, votes_per_column=1 WHERE id=?`, phase, retro.ID)
		require.NoError(t, execErr)
		response := removeRetro(retro.ID, adminCookie, adminCSRF)
		require.Equal(t, http.StatusConflict, response.Code, phase)
		require.NotEmpty(t, response.Body.String(), phase)
		_, err = h.db.ExecContext(ctx, `UPDATE retrospectives SET phase='results' WHERE id=?`, retro.ID)
		require.NoError(t, err)
	}

	withActionItem := create("Action item prevents delete", h.admin.ID)
	_, err = h.db.ExecContext(ctx, `INSERT INTO action_items (id, team_id, retro_id, body, created_at) VALUES (?, ?, ?, 'Keep this', ?)`, domain.NewID(), h.team.ID, withActionItem.ID, time.Now().UTC().Format(time.RFC3339Nano))
	require.NoError(t, err)
	blocked := removeRetro(withActionItem.ID, adminCookie, adminCSRF)
	require.Equal(t, http.StatusConflict, blocked.Code)
	require.Contains(t, blocked.Body.String(), "Сначала удалите договорённости")
	_, err = h.db.ExecContext(ctx, `DELETE FROM action_items WHERE retro_id=?`, withActionItem.ID)
	require.NoError(t, err)
	_, err = h.db.ExecContext(ctx, `UPDATE retrospectives SET phase='results', votes_per_column=1 WHERE id=?`, withActionItem.ID)
	require.NoError(t, err)

	withVote := create("Vote prevents delete", h.admin.ID)
	voteBoard, err := h.retros.Board(ctx, h.team.ID, withVote.ID)
	require.NoError(t, err)
	votedCard, err := h.retros.AddCard(ctx, personalKey, h.admin.ID, withVote.ID, voteBoard.Columns[0].ID, "Voted card")
	require.NoError(t, err)
	_, err = h.db.ExecContext(ctx, `INSERT INTO votes (retro_id, voter_key, column_id, card_id) VALUES (?, 'voter-key', ?, ?)`, withVote.ID, voteBoard.Columns[0].ID, votedCard.ID)
	require.NoError(t, err)
	blocked = removeRetro(withVote.ID, adminCookie, adminCSRF)
	require.Equal(t, http.StatusConflict, blocked.Code)
	require.Contains(t, blocked.Body.String(), "Нельзя удалить ретро, в котором уже есть голоса.")
	_, err = h.db.ExecContext(ctx, `UPDATE retrospectives SET phase='results', votes_per_column=1 WHERE id=?`, withVote.ID)
	require.NoError(t, err)

	withKudosVote := create("Kudos vote prevents delete", h.admin.ID)
	_, err = h.db.ExecContext(ctx, `INSERT INTO kudos_votes (retro_id, voter_key, recipient_member_id) VALUES (?, 'kudos-voter-key', ?)`, withKudosVote.ID, participant.ID)
	require.NoError(t, err)
	blocked = removeRetro(withKudosVote.ID, adminCookie, adminCSRF)
	require.Equal(t, http.StatusConflict, blocked.Code)
	require.Contains(t, blocked.Body.String(), "Нельзя удалить ретро, в котором уже есть голоса.")
}

func assertRetroRowsRemoved(t *testing.T, db *sql.DB, retroID domain.ID) {
	t.Helper()
	var retroCount int
	err := db.QueryRowContext(context.Background(), "SELECT count(*) FROM retrospectives WHERE id=?", retroID).Scan(&retroCount)
	require.NoError(t, err)
	assert.Zero(t, retroCount, "retrospectives")
	for _, table := range []string{
		"retro_columns", "cards", "themes", "theme_cards", "kudos", "votes", "kudos_votes",
		"kudos_vote_totals", "voting_done", "retro_member_keys", "kudos_reactions", "kudos_reaction_totals",
		"entry_quota", "kudos_pair", "action_items",
	} {
		var count int
		err := db.QueryRowContext(context.Background(), "SELECT count(*) FROM "+table+" WHERE retro_id=?", retroID).Scan(&count)
		require.NoError(t, err, table)
		assert.Zero(t, count, table)
	}
}

func TestActionItemsRequireFacilitatorAndFinishDiscussion(t *testing.T) {
	t.Parallel()
	h := newHarness(t, nil)
	bob, err := h.teams.AddMember(context.Background(), h.team.ID, "Bob Action", "bob-action@example.test")
	require.NoError(t, err)
	retro, err := h.retros.Create(context.Background(), h.team.ID, "Action items", h.member.ID)
	require.NoError(t, err)
	_, err = h.db.ExecContext(context.Background(), `UPDATE retrospectives SET phase = 'discussion', votes_per_column = 3 WHERE id = ?`, retro.ID)
	require.NoError(t, err)
	facilitatorCookie, facilitatorCSRF := participantSession(t, &h, h.team.ID, h.member.ID)
	bobCookie, bobCSRF := participantSession(t, &h, h.team.ID, bob.ID)
	base := "/retrospectives/" + string(retro.ID)
	hxHeaders := http.Header{"HX-Request": {"true"}}

	add := url.Values{"csrf": {facilitatorCSRF}, "body": {"Write a release checklist"}, "responsible_member_id": {string(bob.ID)}}
	added := serveWithHeaders(t, h.handler, http.MethodPost, base+"/action-items", add.Encode(), []*http.Cookie{facilitatorCookie}, hxHeaders)
	require.Equal(t, http.StatusNoContent, added.Code)
	board, err := h.retros.Board(context.Background(), h.team.ID, retro.ID)
	require.NoError(t, err)
	require.Len(t, board.ActionItems, 1)
	itemID := board.ActionItems[0].ID

	fragment := serve(t, h.handler, http.MethodGet, base+"/fragment", "", []*http.Cookie{bobCookie})
	require.Equal(t, http.StatusOK, fragment.Code)
	assert.Contains(t, fragment.Body.String(), "Write a release checklist", "the other participant should receive a new action item through the fragment")
	assert.Contains(t, fragment.Body.String(), "Bob Action")
	assert.Contains(t, fragment.Body.String(), `id="tab-action-items"`)
	assert.Contains(t, fragment.Body.String(), `id="panel-action-items"`)
	assert.NotContains(t, fragment.Body.String(), `data-action-item-quick-toggle`)
	assert.NotContains(t, fragment.Body.String(), "action-item-create-form")
	assert.NotContains(t, fragment.Body.String(), "action-item-edit-form")

	for _, test := range []struct {
		path string
		form url.Values
	}{
		{path: base + "/action-items", form: url.Values{"csrf": {bobCSRF}, "body": {"Unauthorized"}}},
		{path: base + "/action-items/update", form: url.Values{"csrf": {bobCSRF}, "action_item_id": {string(itemID)}, "body": {"Unauthorized"}}},
		{path: base + "/action-items/delete", form: url.Values{"csrf": {bobCSRF}, "action_item_id": {string(itemID)}}},
		{path: base + "/discussion/finish", form: url.Values{"csrf": {bobCSRF}}},
	} {
		response := serve(t, h.handler, http.MethodPost, test.path, test.form.Encode(), []*http.Cookie{bobCookie})
		assert.Equal(t, http.StatusForbidden, response.Code, test.path)
	}

	editForm := url.Values{"csrf": {facilitatorCSRF}, "action_item_id": {string(itemID)}}
	editPage := serve(t, h.handler, http.MethodPost, base+"/action-items/edit", editForm.Encode(), []*http.Cookie{facilitatorCookie})
	require.Equal(t, http.StatusOK, editPage.Code)
	assert.Contains(t, editPage.Body.String(), `id="action-item-body-`+string(itemID)+`"`)
	update := url.Values{"csrf": {facilitatorCSRF}, "action_item_id": {string(itemID)}, "body": {"Keep the release checklist current"}, "responsible_member_id": {string(bob.ID)}}
	updated := serveWithHeaders(t, h.handler, http.MethodPost, base+"/action-items/update", update.Encode(), []*http.Cookie{facilitatorCookie}, hxHeaders)
	require.Equal(t, http.StatusNoContent, updated.Code)
	archived, err := h.teams.AddMember(context.Background(), h.team.ID, "Archived Action Owner", "archived-action-owner@example.test")
	require.NoError(t, err)
	require.NoError(t, h.teams.ArchiveMember(context.Background(), h.team.ID, archived.ID))
	invalidAssignee := url.Values{"csrf": {facilitatorCSRF}, "action_item_id": {string(itemID)}, "body": {"Draft survives assignee error"}, "responsible_member_id": {string(archived.ID)}}
	assigneeError := serveWithHeaders(t, h.handler, http.MethodPost, base+"/action-items/update", invalidAssignee.Encode(), []*http.Cookie{facilitatorCookie}, hxHeaders)
	require.Equal(t, http.StatusBadRequest, assigneeError.Code)
	assert.Contains(t, assigneeError.Body.String(), "Этого участника нет в команде, выберите другого")
	assert.Contains(t, assigneeError.Body.String(), "Draft survives assignee error")
	assert.Contains(t, assigneeError.Body.String(), "Участник не в активном составе")

	participantBoard := serve(t, h.handler, http.MethodGet, base, "", []*http.Cookie{bobCookie})
	require.Equal(t, http.StatusOK, participantBoard.Code)
	assert.Contains(t, participantBoard.Body.String(), "Keep the release checklist current", "action items should remain after a full page reload")
	assert.Contains(t, participantBoard.Body.String(), `id="tab-action-items"`)
	assert.NotContains(t, participantBoard.Body.String(), `data-action-item-quick-toggle`)
	assert.NotContains(t, participantBoard.Body.String(), "finish-discussion-form")
	assert.NotContains(t, participantBoard.Body.String(), "action-item-create-form")
	facilitatorBoard := serve(t, h.handler, http.MethodGet, base, "", []*http.Cookie{facilitatorCookie})
	require.Equal(t, http.StatusOK, facilitatorBoard.Code)
	assert.NotContains(t, facilitatorBoard.Body.String(), `data-action-item-quick-toggle`)
	assert.Contains(t, facilitatorBoard.Body.String(), "finish-discussion-form", "facilitator finishes discussion from the board action area")

	deleteForm := url.Values{"csrf": {facilitatorCSRF}, "action_item_id": {string(itemID)}}
	deleted := serveWithHeaders(t, h.handler, http.MethodPost, base+"/action-items/delete", deleteForm.Encode(), []*http.Cookie{facilitatorCookie}, hxHeaders)
	require.Equal(t, http.StatusNoContent, deleted.Code)
	fragment = serve(t, h.handler, http.MethodGet, base+"/fragment", "", []*http.Cookie{bobCookie})
	assert.NotContains(t, fragment.Body.String(), "Keep the release checklist current", "the deleted action item should disappear from the participant fragment")
	assert.Contains(t, fragment.Body.String(), "Пока нет договорённостей")

	_, err = h.retros.AddActionItem(context.Background(), h.team.ID, retro.ID, "Send release notes", bob.ID)
	require.NoError(t, err)
	finish := url.Values{"csrf": {facilitatorCSRF}}
	finished := serveWithHeaders(t, h.handler, http.MethodPost, base+"/discussion/finish", finish.Encode(), []*http.Cookie{facilitatorCookie}, hxHeaders)
	require.Equal(t, http.StatusNoContent, finished.Code)
	for _, cookie := range []*http.Cookie{facilitatorCookie, bobCookie} {
		result := serve(t, h.handler, http.MethodGet, base+"/fragment", "", []*http.Cookie{cookie})
		require.Equal(t, http.StatusOK, result.Code)
		assert.Contains(t, result.Body.String(), `data-phase="results"`)
		assert.Contains(t, result.Body.String(), "Send release notes")
		assert.NotContains(t, result.Body.String(), "action-item-create-form")
		assert.NotContains(t, result.Body.String(), "finish-discussion-form")
	}
	closedDiscussion := url.Values{"csrf": {facilitatorCSRF}, "body": {"Late action"}}
	phaseError := serveWithHeaders(t, h.handler, http.MethodPost, base+"/action-items", closedDiscussion.Encode(), []*http.Cookie{facilitatorCookie}, hxHeaders)
	require.Equal(t, http.StatusConflict, phaseError.Code)
	assert.Contains(t, phaseError.Body.String(), "Обсуждение уже завершено. Доска доступна только для чтения.")
	err = h.retros.FinishDiscussion(context.Background(), h.team.ID, retro.ID)
	require.ErrorIs(t, err, app.ErrDiscussionUnavailable, "a repeated phase transition must be rejected")

	emptyRetro, err := h.retros.Create(context.Background(), h.team.ID, "Empty discussion", h.member.ID)
	require.NoError(t, err)
	_, err = h.db.ExecContext(context.Background(), `UPDATE retrospectives SET phase = 'discussion', votes_per_column = 3 WHERE id = ?`, emptyRetro.ID)
	require.NoError(t, err)
	emptyFinish := serveWithHeaders(t, h.handler, http.MethodPost, "/retrospectives/"+string(emptyRetro.ID)+"/discussion/finish", finish.Encode(), []*http.Cookie{facilitatorCookie}, hxHeaders)
	assert.Equal(t, http.StatusNoContent, emptyFinish.Code, "discussion can finish without any action items")
}

func TestActionItemCompletionPermissionsAndTeamPage(t *testing.T) {
	t.Parallel()
	h := newHarness(t, nil)
	owner, err := h.teams.AddMember(context.Background(), h.team.ID, "Action Owner", "action-owner@example.test")
	require.NoError(t, err)
	sourceFacilitator, err := h.teams.AddMember(context.Background(), h.team.ID, "Source Facilitator", "source-facilitator@example.test")
	require.NoError(t, err)
	currentFacilitator, err := h.teams.AddMember(context.Background(), h.team.ID, "Current Facilitator", "current-facilitator@example.test")
	require.NoError(t, err)
	plain, err := h.teams.AddMember(context.Background(), h.team.ID, "Plain Member", "plain-member@example.test")
	require.NoError(t, err)

	sourceRetro, err := h.retros.Create(context.Background(), h.team.ID, "Previous retro", sourceFacilitator.ID)
	require.NoError(t, err)
	_, err = h.db.ExecContext(context.Background(), `UPDATE retrospectives SET phase='discussion', votes_per_column=3, created_at='2025-01-01T00:00:00Z' WHERE id=?`, sourceRetro.ID)
	require.NoError(t, err)
	item, err := h.retros.AddActionItem(context.Background(), h.team.ID, sourceRetro.ID, "Keep the release checklist", owner.ID)
	require.NoError(t, err)
	require.NoError(t, h.retros.FinishDiscussion(context.Background(), h.team.ID, sourceRetro.ID))

	currentRetro, err := h.retros.Create(context.Background(), h.team.ID, "Current retro", currentFacilitator.ID)
	require.NoError(t, err)
	_, err = h.db.ExecContext(context.Background(), `UPDATE retrospectives SET phase='grouping', votes_per_column=NULL WHERE id=?`, currentRetro.ID)
	require.NoError(t, err)

	adminCookie, adminCSRF := participantSession(t, &h, h.team.ID, h.admin.ID)
	ownerCookie, ownerCSRF := participantSession(t, &h, h.team.ID, owner.ID)
	sourceCookie, sourceCSRF := participantSession(t, &h, h.team.ID, sourceFacilitator.ID)
	currentCookie, currentCSRF := participantSession(t, &h, h.team.ID, currentFacilitator.ID)
	plainCookie, plainCSRF := participantSession(t, &h, h.team.ID, plain.ID)
	post := func(cookie *http.Cookie, csrf string, completed bool, status int) {
		t.Helper()
		completedValues := []string{"false"}
		if completed {
			completedValues = []string{"true", "false"}
		}
		form := url.Values{"csrf": {csrf}, "action_item_id": {string(item.ID)}, "completed": completedValues, "source": {"team"}, "status": {"all"}}
		response := serveWithHeaders(t, h.handler, http.MethodPost, "/action-items/toggle", form.Encode(), []*http.Cookie{cookie}, http.Header{"HX-Request": {"true"}})
		assert.Equal(t, status, response.Code)
	}

	page := serve(t, h.handler, http.MethodGet, "/action-items?status=open", "", []*http.Cookie{adminCookie})
	require.Equal(t, http.StatusOK, page.Code)
	assert.Contains(t, page.Body.String(), `<h1>Договорённости</h1>`)
	assert.Contains(t, page.Body.String(), "Keep the release checklist")
	assert.Contains(t, page.Body.String(), `href="/action-items?status=open" aria-current="page"`)
	assert.Contains(t, page.Body.String(), `class="board-tab-count">1</span>`)
	assert.Contains(t, page.Body.String(), `id="team-action-items-list"`)

	post(plainCookie, plainCSRF, true, http.StatusForbidden)
	post(adminCookie, adminCSRF, true, http.StatusOK)
	stored, err := h.retros.TeamActionItem(context.Background(), h.team.ID, item.ID)
	require.NoError(t, err)
	assert.True(t, stored.Completed, "explicit target state marks the item completed")
	post(ownerCookie, ownerCSRF, false, http.StatusOK)
	stored, err = h.retros.TeamActionItem(context.Background(), h.team.ID, item.ID)
	require.NoError(t, err)
	assert.False(t, stored.Completed, "explicit false target clears completion")
	post(sourceCookie, sourceCSRF, true, http.StatusOK)
	post(currentCookie, currentCSRF, false, http.StatusOK)

	noScriptForm := url.Values{"csrf": {adminCSRF}, "action_item_id": {string(item.ID)}, "completed": {"true", "false"}, "source": {"team"}, "status": {"all"}}
	noScriptMarked := serve(t, h.handler, http.MethodPost, "/action-items/toggle", noScriptForm.Encode(), []*http.Cookie{adminCookie})
	assert.Equal(t, http.StatusSeeOther, noScriptMarked.Code, "a regular form submission redirects after marking complete")
	stored, err = h.retros.TeamActionItem(context.Background(), h.team.ID, item.ID)
	require.NoError(t, err)
	assert.True(t, stored.Completed)
	noScriptForm.Set("completed", "false")
	noScriptUnmarked := serve(t, h.handler, http.MethodPost, "/action-items/toggle", noScriptForm.Encode(), []*http.Cookie{adminCookie})
	assert.Equal(t, http.StatusSeeOther, noScriptUnmarked.Code, "a regular form submission redirects after clearing completion")

	missingCompletion := url.Values{"csrf": {adminCSRF}, "action_item_id": {string(item.ID)}, "source": {"team"}, "status": {"all"}}
	missingResponse := serve(t, h.handler, http.MethodPost, "/action-items/toggle", missingCompletion.Encode(), []*http.Cookie{adminCookie})
	assert.Equal(t, http.StatusBadRequest, missingResponse.Code, "a missing completion target is invalid")
	stored, err = h.retros.TeamActionItem(context.Background(), h.team.ID, item.ID)
	require.NoError(t, err)
	assert.False(t, stored.Completed, "an invalid request leaves completion unchanged")

	boardPage := serve(t, h.handler, http.MethodGet, "/retrospectives/"+string(currentRetro.ID), "", []*http.Cookie{plainCookie})
	require.Equal(t, http.StatusOK, boardPage.Code)
	assert.NotContains(t, boardPage.Body.String(), `phase-open-action-items-toggle`, "the phase bar no longer has the previous-items popover")
	assert.NotContains(t, boardPage.Body.String(), `data-open-action-items-toggle`, "the phase bar no longer exposes previous-item actions")

	otherTeam, err := h.teams.CreateTeam(context.Background(), "Other team")
	require.NoError(t, err)
	foreignAdminMembership, err := h.teams.AddMember(context.Background(), otherTeam.ID, "Foreign Member", "foreign-member@example.test")
	require.NoError(t, err)
	foreignCookie, foreignCSRF := participantSession(t, &h, otherTeam.ID, foreignAdminMembership.ID)
	foreignForm := url.Values{"csrf": {foreignCSRF}, "action_item_id": {string(item.ID)}, "completed": {"true"}, "source": {"team"}, "status": {"all"}}
	foreignResponse := serve(t, h.handler, http.MethodPost, "/action-items/toggle", foreignForm.Encode(), []*http.Cookie{foreignCookie})
	assert.Equal(t, http.StatusNotFound, foreignResponse.Code, "an item from another team is not addressable")

	stored, err = h.retros.TeamActionItem(context.Background(), h.team.ID, item.ID)
	require.NoError(t, err)
	assert.False(t, stored.Completed)
	assert.Equal(t, "Keep the release checklist", stored.Body, "completion only changes the status")
	assert.Equal(t, owner.ID, stored.ResponsibleMemberID, "completion preserves the responsible member")
}

func TestResultsTabAndMarkdownExportAreAvailableOnlyAfterDiscussion(t *testing.T) {
	t.Parallel()
	h := newHarness(t, nil)
	bob, err := h.teams.AddMember(context.Background(), h.team.ID, "Bob Results", "bob-results@example.test")
	require.NoError(t, err)
	retro, err := h.retros.Create(context.Background(), h.team.ID, "Sprint 42 / Results", h.admin.ID)
	require.NoError(t, err)
	path := "/retrospectives/" + string(retro.ID)
	adminCookie := loginAdmin(t, h.handler, h.adminPassword)
	validatedAdmin, err := h.teams.ValidateMemberSession(context.Background(), h.team.ID, h.admin.ID)
	require.NoError(t, err)
	require.True(t, validatedAdmin.IsAdmin)
	participantCookie, _ := participantSession(t, &h, h.team.ID, bob.ID)

	beforeResults := serve(t, h.handler, http.MethodGet, path+"/export.md", "", []*http.Cookie{participantCookie})
	assert.Equal(t, http.StatusNotFound, beforeResults.Code)

	_, err = h.db.ExecContext(context.Background(), `UPDATE retrospectives SET phase='results', votes_per_column=3 WHERE id=?`, retro.ID)
	require.NoError(t, err)

	facilitatorBoard := serve(t, h.handler, http.MethodGet, path, "", []*http.Cookie{adminCookie})
	require.Equal(t, http.StatusOK, facilitatorBoard.Code)
	assert.True(t, boardTabSelected(facilitatorBoard.Body.String(), "results"), "results tab should be selected by default")
	assert.Contains(t, facilitatorBoard.Body.String(), "Главные темы")
	assert.Contains(t, facilitatorBoard.Body.String(), "Kudos спринта")
	assert.Contains(t, facilitatorBoard.Body.String(), "Договорённости")
	assert.Contains(t, facilitatorBoard.Body.String(), "next-retro-action")
	assert.Contains(t, facilitatorBoard.Body.String(), `aria-label="Скопировать итоги"`)
	assert.Contains(t, facilitatorBoard.Body.String(), `aria-label="Скачать .md"`)
	assert.NotContains(t, facilitatorBoard.Body.String(), "results.copy_confluence")
	assert.NotContains(t, facilitatorBoard.Body.String(), `aria-label="Скопировать для Confluence"`)
	confluenceOff := serve(t, h.handler, http.MethodGet, path+"/export.confluence", "", []*http.Cookie{participantCookie})
	assert.Equal(t, http.StatusNotFound, confluenceOff.Code)

	participantBoard := serve(t, h.handler, http.MethodGet, path, "", []*http.Cookie{participantCookie})
	require.Equal(t, http.StatusOK, participantBoard.Code)
	assert.NotContains(t, participantBoard.Body.String(), "next-retro-action")
	assert.Contains(t, participantBoard.Body.String(), `aria-label="Скопировать итоги"`)
	assert.Contains(t, participantBoard.Body.String(), `aria-label="Скачать .md"`)

	export := serve(t, h.handler, http.MethodGet, path+"/export.md", "", []*http.Cookie{participantCookie})
	require.Equal(t, http.StatusOK, export.Code)
	assert.Equal(t, "text/markdown; charset=utf-8", export.Header().Get("Content-Type"))
	assert.Contains(t, export.Header().Get("Content-Disposition"), "filename*=")
	assert.Contains(t, export.Body.String(), "# Sprint 42 / Results")
	assert.Contains(t, export.Body.String(), "Ведущий:")

	require.NoError(t, h.teams.UpdateTeamConfluenceMode(context.Background(), h.team.ID, h.admin.ID, app.ConfluenceModeServer))
	require.NoError(t, h.teams.UpdateMemberConfluenceUser(context.Background(), h.team.ID, h.admin.ID, h.admin.ID, "admin"+".user"))
	serverBoard := serve(t, h.handler, http.MethodGet, path, "", []*http.Cookie{participantCookie})
	require.Equal(t, http.StatusOK, serverBoard.Code)
	assert.Contains(t, serverBoard.Body.String(), `aria-label="Скопировать для Confluence"`)
	assert.Contains(t, serverBoard.Body.String(), `aria-label="Скачать для Confluence"`)
	serverExport := serve(t, h.handler, http.MethodGet, path+"/export.confluence", "", []*http.Cookie{participantCookie})
	require.Equal(t, http.StatusOK, serverExport.Code, serverExport.Body.String())
	assert.Equal(t, "text/plain; charset=utf-8", serverExport.Header().Get("Content-Type"))
	assert.Contains(t, serverExport.Body.String(), "[~admin.user]")
	require.NoError(t, h.teams.UpdateTeamConfluenceMode(context.Background(), h.team.ID, h.admin.ID, app.ConfluenceModeCloud))
	cloudExport := serve(t, h.handler, http.MethodGet, path+"/export.confluence", "", []*http.Cookie{participantCookie})
	require.Equal(t, http.StatusOK, cloudExport.Code)
	assert.Contains(t, cloudExport.Body.String(), "[~accountid:admin.user]")
}

func TestKudosReactionsArePrivateInVotingAndSummedInDiscussion(t *testing.T) {
	t.Parallel()
	h := newHarness(t, &fakeMailer{})
	ctx := context.Background()
	bob, err := h.teams.AddMember(ctx, h.team.ID, "Bob Reaction", "bob-reaction@example.test")
	require.NoError(t, err)
	retro, err := h.retros.Create(ctx, h.team.ID, "Reaction privacy", h.admin.ID)
	require.NoError(t, err)
	board, err := h.retros.Board(ctx, h.team.ID, retro.ID)
	require.NoError(t, err)
	var kudosColumn domain.ID
	for _, column := range board.Columns {
		if column.Kind == domain.ColumnKudos {
			kudosColumn = column.ID
		}
	}
	kudos, err := h.retros.AddKudos(ctx, personalKeyForTest(t, &h, h.admin.ID), h.admin.ID, retro.ID, kudosColumn, h.member.ID, "Реакция относится к этому сообщению")
	require.NoError(t, err)
	unreactedKudos, err := h.retros.AddKudos(ctx, personalKeyForTest(t, &h, bob.ID), bob.ID, retro.ID, kudosColumn, h.member.ID, "Это сообщение без реакций")
	require.NoError(t, err)
	require.NoError(t, h.retros.Reveal(ctx, h.team.ID, retro.ID))
	require.NoError(t, h.retros.StartVoting(ctx, h.team.ID, retro.ID, 2))

	adminCookie, adminCSRF := participantSession(t, &h, h.team.ID, h.admin.ID)
	bobCookie, _ := participantSession(t, &h, h.team.ID, bob.ID)
	recipientCookie, recipientCSRF := participantSession(t, &h, h.team.ID, h.member.ID)
	path := "/retrospectives/" + string(retro.ID)
	for _, cookie := range []*http.Cookie{adminCookie, bobCookie, recipientCookie} {
		opened := serve(t, h.handler, http.MethodGet, path, "", []*http.Cookie{cookie})
		require.Equal(t, http.StatusOK, opened.Code)
	}

	reactionForm := func(csrf string) url.Values {
		return url.Values{"csrf": {csrf}, "kudos_id": {string(kudos.ID)}, "kind": {string(app.KudosReactionClap)}}
	}
	addPath := path + "/reactions/add"
	request := httptest.NewRequestWithContext(ctx, http.MethodPost, addPath, strings.NewReader(url.Values{"kudos_id": {string(kudos.ID)}, "kind": {string(app.KudosReactionClap)}}.Encode()))
	request.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	request.Header.Set("HX-Request", "true")
	request.AddCookie(bobCookie)
	response := httptest.NewRecorder()
	h.handler.ServeHTTP(response, request)
	assert.Equal(t, http.StatusForbidden, response.Code, "reaction POST without CSRF must be rejected")

	request = httptest.NewRequestWithContext(ctx, http.MethodPost, addPath, strings.NewReader(reactionForm(adminCSRF).Encode()))
	request.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	request.Header.Set("HX-Request", "true")
	request.AddCookie(adminCookie)
	response = httptest.NewRecorder()
	h.handler.ServeHTTP(response, request)
	assert.Equal(t, http.StatusNoContent, response.Code)
	assert.Equal(t, "kudos-reaction-changed", response.Header().Get("HX-Trigger"), "voting updates only the current browser through the fragment")
	assert.Empty(t, response.Body.String())
	assert.NotContains(t, request.URL.Path, string(kudos.ID), "kudos id belongs in the POST body, not the route")

	request = httptest.NewRequestWithContext(ctx, http.MethodPost, addPath, strings.NewReader(reactionForm(recipientCSRF).Encode()))
	request.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	request.Header.Set("HX-Request", "true")
	request.AddCookie(recipientCookie)
	response = httptest.NewRecorder()
	h.handler.ServeHTTP(response, request)
	assert.Equal(t, http.StatusConflict, response.Code, "a recipient cannot react to their own kudos")
	assert.Equal(t, "true", response.Header().Get("HX-Refresh"))

	var storedReactions int
	require.NoError(t, h.db.QueryRowContext(ctx, "SELECT count(*) FROM kudos_reactions WHERE retro_id=?", retro.ID).Scan(&storedReactions))
	assert.Equal(t, 1, storedReactions)
	adminVotingPage := serve(t, h.handler, http.MethodGet, path+"/fragment", "", []*http.Cookie{adminCookie})
	bobVotingPage := serve(t, h.handler, http.MethodGet, path+"/fragment", "", []*http.Cookie{bobCookie})
	recipientVotingPage := serve(t, h.handler, http.MethodGet, path+"/fragment", "", []*http.Cookie{recipientCookie})
	for _, result := range []*httptest.ResponseRecorder{adminVotingPage, bobVotingPage, recipientVotingPage} {
		require.Equal(t, http.StatusOK, result.Code)
		assert.NotContains(t, result.Body.String(), `class="kudos-reaction-total"`, "voting must not expose reaction totals")
	}
	assert.Contains(t, adminVotingPage.Body.String(), `aria-pressed="true"`, "the voter sees their own reaction")
	assert.Contains(t, adminVotingPage.Body.String(), `class="kudos-reaction-picker"`, "eligible members can open the picker")
	assert.NotContains(t, bobVotingPage.Body.String(), `class="kudos-reactions"`, "voting does not show another member's reaction")
	assert.Contains(t, bobVotingPage.Body.String(), `class="kudos-reaction-picker"`, "another eligible member can open the picker")
	assert.NotContains(t, recipientVotingPage.Body.String(), `class="kudos-reaction-picker"`, "recipients cannot react to kudos addressed to themselves")

	removePath := path + "/reactions/remove"
	doneResponse := serve(t, h.handler, http.MethodPost, path+"/voting/done", url.Values{"csrf": {adminCSRF}}.Encode(), []*http.Cookie{adminCookie})
	require.Equal(t, http.StatusSeeOther, doneResponse.Code)
	adminDonePage := serve(t, h.handler, http.MethodGet, path+"/fragment", "", []*http.Cookie{adminCookie})
	require.Equal(t, http.StatusOK, adminDonePage.Code)
	assert.NotContains(t, adminDonePage.Body.String(), `class="kudos-reaction-picker"`, "a finished voter cannot choose reactions")
	assert.Contains(t, adminDonePage.Body.String(), `class="kudos-reaction-pill is-selected"`, "a finished voter can still see their selected reaction")
	doneMessageStart := strings.Index(adminDonePage.Body.String(), `data-kudos-id="`+string(kudos.ID)+`"`)
	require.NotEqual(t, -1, doneMessageStart)
	doneMessageEnd := strings.Index(adminDonePage.Body.String()[doneMessageStart:], "</li>")
	require.NotEqual(t, -1, doneMessageEnd)
	doneMessageHTML := adminDonePage.Body.String()[doneMessageStart : doneMessageStart+doneMessageEnd]
	assert.Contains(t, doneMessageHTML, `aria-label="👏"`, "a finished voter sees their reaction without a count")
	assert.NotContains(t, doneMessageHTML, `aria-label="👏:`, "a finished voter does not get a reaction count in the accessible name")
	assert.NotContains(t, doneMessageHTML, ">👏 0<", "a finished voter does not see a zero reaction count")

	request = httptest.NewRequestWithContext(ctx, http.MethodPost, path+"/reactions/add", strings.NewReader(reactionForm(adminCSRF).Encode()))
	request.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	request.Header.Set("HX-Request", "true")
	request.AddCookie(adminCookie)
	response = httptest.NewRecorder()
	h.handler.ServeHTTP(response, request)
	assert.Equal(t, http.StatusConflict, response.Code, "a finished voter cannot add a reaction")
	assert.Equal(t, "true", response.Header().Get("HX-Refresh"))
	require.NoError(t, h.db.QueryRowContext(ctx, "SELECT count(*) FROM kudos_reactions WHERE retro_id=?", retro.ID).Scan(&storedReactions))
	assert.Equal(t, 1, storedReactions, "a rejected reaction addition leaves stored rows unchanged")

	request = httptest.NewRequestWithContext(ctx, http.MethodPost, removePath, strings.NewReader(reactionForm(adminCSRF).Encode()))
	request.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	request.Header.Set("HX-Request", "true")
	request.AddCookie(adminCookie)
	response = httptest.NewRecorder()
	h.handler.ServeHTTP(response, request)
	assert.Equal(t, http.StatusConflict, response.Code, "a finished voter cannot remove a reaction")
	assert.Equal(t, "true", response.Header().Get("HX-Refresh"))
	require.NoError(t, h.db.QueryRowContext(ctx, "SELECT count(*) FROM kudos_reactions WHERE retro_id=?", retro.ID).Scan(&storedReactions))
	assert.Equal(t, 1, storedReactions, "a rejected reaction removal leaves the stored row unchanged")

	continueResponse := serve(t, h.handler, http.MethodPost, path+"/voting/continue", url.Values{"csrf": {adminCSRF}}.Encode(), []*http.Cookie{adminCookie})
	require.Equal(t, http.StatusSeeOther, continueResponse.Code)
	request = httptest.NewRequestWithContext(ctx, http.MethodPost, removePath, strings.NewReader(reactionForm(adminCSRF).Encode()))
	request.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	request.Header.Set("HX-Request", "true")
	request.AddCookie(adminCookie)
	response = httptest.NewRecorder()
	h.handler.ServeHTTP(response, request)
	assert.Equal(t, http.StatusNoContent, response.Code, "reactions are available again after continuing voting")
	require.NoError(t, h.db.QueryRowContext(ctx, "SELECT count(*) FROM kudos_reactions WHERE retro_id=?", retro.ID).Scan(&storedReactions))
	assert.Zero(t, storedReactions)

	request = httptest.NewRequestWithContext(ctx, http.MethodPost, addPath, strings.NewReader(reactionForm(adminCSRF).Encode()))
	request.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	request.Header.Set("HX-Request", "true")
	request.AddCookie(adminCookie)
	response = httptest.NewRecorder()
	h.handler.ServeHTTP(response, request)
	assert.Equal(t, http.StatusNoContent, response.Code)

	require.NoError(t, h.retros.FinishVoting(ctx, h.team.ID, retro.ID))
	adminDiscussionPage := serve(t, h.handler, http.MethodGet, path+"/fragment", "", []*http.Cookie{adminCookie})
	bobDiscussionPage := serve(t, h.handler, http.MethodGet, path+"/fragment", "", []*http.Cookie{bobCookie})
	recipientDiscussionPage := serve(t, h.handler, http.MethodGet, path+"/fragment", "", []*http.Cookie{recipientCookie})
	for _, result := range []*httptest.ResponseRecorder{adminDiscussionPage, bobDiscussionPage, recipientDiscussionPage} {
		require.Equal(t, http.StatusOK, result.Code)
		assert.Contains(t, result.Body.String(), "👏", "discussion exposes the nonzero reaction total")
	}
	noReactionHTML := adminDiscussionPage.Body.String()
	messageStart := strings.Index(noReactionHTML, `data-kudos-id="`+string(unreactedKudos.ID)+`"`)
	require.NotEqual(t, -1, messageStart, "unreacted kudos message should be rendered")
	messageEnd := strings.Index(noReactionHTML[messageStart:], "</li>")
	require.NotEqual(t, -1, messageEnd, "unreacted kudos message should have a closing list item")
	assert.NotContains(t, noReactionHTML[messageStart:messageStart+messageEnd], `class="kudos-reaction-pill`, "messages without reactions should not render a reaction pill")
	assert.Contains(t, adminDiscussionPage.Body.String(), `aria-pressed="true"`)
	assert.Contains(t, bobDiscussionPage.Body.String(), `aria-pressed="false"`)
	assert.Contains(t, adminDiscussionPage.Body.String(), `class="kudos-reaction-pill`, "discussion shows reaction pills")
	assert.Contains(t, adminDiscussionPage.Body.String(), `<span>1</span>`, "non-self total is shown beside the emoji")
	assert.Contains(t, adminDiscussionPage.Body.String(), `aria-label="Убрать реакцию 👏: 1"`, "discussion reaction pill announces its positive count")
	assert.Contains(t, bobDiscussionPage.Body.String(), `<span>1</span>`)
	assert.Contains(t, recipientDiscussionPage.Body.String(), `class="kudos-reaction-pill"`, "recipients still see discussion totals on kudos addressed to them")
	assert.NotContains(t, recipientDiscussionPage.Body.String(), `class="kudos-reaction-picker"`, "recipients never get reaction controls on their kudos")
	assert.Equal(t, addPath, request.URL.Path, "reaction identifier must not be added to the URL")
}

func assertNoEditTokenCookie(t *testing.T, response *httptest.ResponseRecorder) {
	t.Helper()
	for _, cookie := range response.Result().Cookies() {
		assert.False(t, strings.HasPrefix(cookie.Name, "kudoretro_cards_"), "response set obsolete edit-token cookie %s", cookie.Name)
	}
}

func TestLegacyPrivateActionIDRoutesReturnNotFound(t *testing.T) {
	t.Parallel()
	h := newHarness(t, &fakeMailer{})
	paths := []string{
		"/retrospectives/retro/votes/card/entry/add",
		"/retrospectives/retro/votes/theme/entry/remove",
		"/retrospectives/retro/votes/recipient/member/add",
		"/retrospectives/retro/cards/card/edit",
		"/retrospectives/retro/cards/card/delete",
		"/retrospectives/retro/kudos/kudos/edit",
		"/retrospectives/retro/kudos/kudos/delete",
	}
	for _, path := range paths {
		response := serve(t, h.handler, http.MethodPost, path, "", nil)
		assert.Equal(t, http.StatusNotFound, response.Code, path)
	}
}

func TestPasswordRecoveryRotatesPersonalKeyForCurrentRound(t *testing.T) {
	t.Parallel()
	mailer := &fakeMailer{enabled: true, callCh: make(chan struct{}, 16)}
	h := newHarness(t, mailer)
	ctx := context.Background()
	oldAccount, err := h.passwordAuth.Authenticate(ctx, h.admin.Email, h.adminPassword, "127.0.0.8")
	require.NoError(t, err)

	collecting, err := h.retros.Create(ctx, h.team.ID, "Ownership reset", h.admin.ID)
	require.NoError(t, err)
	collectingBoard, err := h.retros.Board(ctx, h.team.ID, collecting.ID)
	require.NoError(t, err)
	columnID := collectingBoard.Columns[0].ID
	_, err = h.retros.AddCard(ctx, oldAccount.PersonalKey, h.admin.ID, collecting.ID, columnID, "before reset")
	require.NoError(t, err)
	h.advance(3 * time.Second)
	_, err = h.retros.AddKudos(ctx, oldAccount.PersonalKey, h.admin.ID, collecting.ID, collectingBoard.Columns[2].ID, h.member.ID, "before reset")
	require.NoError(t, err)
	var keyRows int
	require.NoError(t, h.db.QueryRowContext(ctx, "SELECT count(*) FROM retro_member_keys WHERE retro_id=?", collecting.ID).Scan(&keyRows))
	assert.Zero(t, keyRows, "collection actions must not create personal key rows")
	_, err = h.db.ExecContext(ctx, `UPDATE retrospectives SET phase='results', votes_per_column=3 WHERE id=?`, collecting.ID)
	require.NoError(t, err)

	grouping, err := h.retros.Create(ctx, h.team.ID, "Grouping key check", h.admin.ID)
	require.NoError(t, err)
	require.NoError(t, h.retros.Reveal(ctx, h.team.ID, grouping.ID))
	groupingSession := loginPassword(t, h.handler, h.admin.Email, h.adminPassword)
	groupingPage := serve(t, h.handler, http.MethodGet, "/retrospectives/"+string(grouping.ID), "", []*http.Cookie{groupingSession})
	require.Equal(t, http.StatusOK, groupingPage.Code)
	require.NoError(t, h.db.QueryRowContext(ctx, "SELECT count(*) FROM retro_member_keys WHERE retro_id=?", grouping.ID).Scan(&keyRows))
	assert.Zero(t, keyRows, "grouping board opens must not create personal key rows")
	_, err = h.db.ExecContext(ctx, `UPDATE retrospectives SET phase='results', votes_per_column=3 WHERE id=?`, grouping.ID)
	require.NoError(t, err)

	voting, err := h.retros.Create(ctx, h.team.ID, "Vote reset", h.admin.ID)
	require.NoError(t, err)
	votingBoard, err := h.retros.Board(ctx, h.team.ID, voting.ID)
	require.NoError(t, err)
	card, err := h.retros.AddCard(ctx, oldAccount.PersonalKey, h.admin.ID, voting.ID, votingBoard.Columns[0].ID, "vote before reset")
	require.NoError(t, err)
	require.NoError(t, h.retros.Reveal(ctx, h.team.ID, voting.ID))
	require.NoError(t, h.retros.StartVoting(ctx, h.team.ID, voting.ID, 1))
	adminOldSession := loginPassword(t, h.handler, h.admin.Email, h.adminPassword)
	openedAdminBoard := serve(t, h.handler, http.MethodGet, "/retrospectives/"+string(voting.ID), "", []*http.Cookie{adminOldSession})
	require.Equal(t, http.StatusOK, openedAdminBoard.Code)
	memberSession := loginPassword(t, h.handler, h.member.Email, h.memberPassword)
	openedMemberBoard := serve(t, h.handler, http.MethodGet, "/retrospectives/"+string(voting.ID)+"/fragment", "", []*http.Cookie{memberSession})
	require.Equal(t, http.StatusOK, openedMemberBoard.Code)
	require.NoError(t, h.db.QueryRowContext(ctx, "SELECT count(*) FROM retro_member_keys WHERE retro_id=?", voting.ID).Scan(&keyRows))
	assert.Equal(t, 2, keyRows, "opening the voting board records every viewer, whether they voted or not")
	require.NoError(t, h.retros.Vote(ctx, oldAccount.PersonalKey, h.team.ID, voting.ID, h.admin.ID, app.VoteEntry{Kind: app.VoteCard, ID: card.ID}, true))

	require.NoError(t, h.passwordAuth.RequestRecovery(ctx, h.admin.Email, "127.0.0.9", "http://example.test"))
	calls := mailer.snapshotCalls()
	require.NotEmpty(t, calls)
	recovery := calls[len(calls)-1]
	require.Equal(t, string(app.CredentialRecovery), recovery.Kind)
	newAccount, err := h.passwordAuth.RedeemByIdentity(ctx, h.admin.Email, "127.0.0.10", app.CredentialRecovery, recovery.Code, "Replacement-Password-2026!")
	require.NoError(t, err)
	assert.NotEqual(t, oldAccount.PersonalKey, newAccount.PersonalKey)
	changed, err := h.retros.EnsureVotingMemberKey(ctx, newAccount.PersonalKey, h.team.ID, voting.ID, h.admin.ID)
	require.NoError(t, err)
	assert.True(t, changed, "the key recorded when the board was opened must differ after password reset")
	newSession := loginPassword(t, h.handler, h.admin.Email, "Replacement-Password-2026!")

	require.ErrorIs(t, h.retros.Vote(ctx, newAccount.PersonalKey, h.team.ID, voting.ID, h.admin.ID, app.VoteEntry{Kind: app.VoteCard, ID: card.ID}, false), app.ErrPersonalKeyChanged)
	require.ErrorIs(t, h.retros.Vote(ctx, newAccount.PersonalKey, h.team.ID, voting.ID, h.admin.ID, app.VoteEntry{Kind: app.VoteCard, ID: card.ID}, true), app.ErrPersonalKeyChanged)
	newStatus, err := h.retros.VotingStatus(ctx, newAccount.PersonalKey, h.team.ID, voting.ID, h.admin.ID, true, false)
	require.NoError(t, err)
	assert.Empty(t, newStatus.OwnVotes)
	var storedVotes int
	require.NoError(t, h.db.QueryRowContext(ctx, `SELECT count(*) FROM votes WHERE retro_id=?`, voting.ID).Scan(&storedVotes))
	assert.Equal(t, 1, storedVotes, "new personal key must not remove the previous key's vote")

	votingPage := serve(t, h.handler, http.MethodGet, "/retrospectives/"+string(voting.ID), "", []*http.Cookie{newSession})
	require.Equal(t, http.StatusOK, votingPage.Code)
	assert.Contains(t, votingPage.Body.String(), testPersonalKeyChangedMessage)
	assert.NotContains(t, votingPage.Body.String(), "board-vote-controls")
	assert.NotContains(t, votingPage.Body.String(), "kudos-vote-control")
	assert.Contains(t, votingPage.Body.String(), "Я закончил")
	require.NoError(t, h.retros.FinishVoting(ctx, h.team.ID, voting.ID))
	finishedBoard, err := h.retros.Board(ctx, h.team.ID, voting.ID)
	require.NoError(t, err)
	var retainedVote bool
	for _, entry := range finishedBoard.Cards {
		if entry.ID == card.ID {
			require.NotNil(t, entry.VoteCount)
			retainedVote = *entry.VoteCount == 1
		}
	}
	assert.True(t, retainedVote, "the vote cast before password reset is included in discussion totals")
}

func TestVoteRequiresOpeningVotingBoardAndShowsRefreshMessage(t *testing.T) {
	t.Parallel()
	h := newHarness(t, &fakeMailer{})
	ctx := context.Background()
	retro, err := h.retros.Create(ctx, h.team.ID, "Open board before voting", h.admin.ID)
	require.NoError(t, err)
	board, err := h.retros.Board(ctx, h.team.ID, retro.ID)
	require.NoError(t, err)
	card, err := h.retros.AddCard(ctx, app.PersonalKey{}, h.admin.ID, retro.ID, board.Columns[0].ID, "Vote target")
	require.NoError(t, err)
	require.NoError(t, h.retros.Reveal(ctx, h.team.ID, retro.ID))
	require.NoError(t, h.retros.StartVoting(ctx, h.team.ID, retro.ID, 1))
	participant := loginPassword(t, h.handler, h.member.Email, h.memberPassword)
	page := serve(t, h.handler, http.MethodGet, "/retrospectives", "", []*http.Cookie{participant})
	require.Equal(t, http.StatusOK, page.Code)
	form := url.Values{
		"csrf":     {csrfValueFrom(t, page.Body.String())},
		"kind":     {"card"},
		"entry_id": {string(card.ID)},
	}
	response := serve(t, h.handler, http.MethodPost, "/retrospectives/"+string(retro.ID)+"/votes/add", form.Encode(), []*http.Cookie{participant})
	assert.Equal(t, http.StatusSeeOther, response.Code)
	var votes, keyRows int
	require.NoError(t, h.db.QueryRowContext(ctx, "SELECT count(*) FROM votes WHERE retro_id=?", retro.ID).Scan(&votes))
	require.NoError(t, h.db.QueryRowContext(ctx, "SELECT count(*) FROM retro_member_keys WHERE retro_id=?", retro.ID).Scan(&keyRows))
	assert.Zero(t, votes, "a vote without an opened voting board must not be stored")
	assert.Zero(t, keyRows, "the rejected vote must not create a key check")
	cookies := []*http.Cookie{participant}
	for _, cookie := range response.Result().Cookies() {
		if cookie.Name == "kudoretro_board_flash" {
			cookies = append(cookies, cookie)
		}
	}
	opened := serve(t, h.handler, http.MethodGet, "/retrospectives/"+string(retro.ID), "", cookies)
	require.Equal(t, http.StatusOK, opened.Code)
	assert.Contains(t, opened.Body.String(), "Обновите страницу доски")
}

func TestOwnerTagsAllowCrossDeviceEditsAndIsolateParticipants(t *testing.T) {
	t.Parallel()
	h := newHarness(t, &fakeMailer{})
	bob, err := h.teams.AddMember(context.Background(), h.team.ID, "Bob", "bob@example.com")
	if err != nil {
		require.NoError(t, err)
	}
	carol, err := h.teams.AddMember(context.Background(), h.team.ID, "Carol", "carol@example.com")
	if err != nil {
		require.NoError(t, err)
	}
	admin := loginAdmin(t, h.handler, h.password)
	created := serve(t, h.handler, http.MethodPost, "/retrospectives", url.Values{
		"csrf": {csrfFrom(t, h.handler, admin)}, "title": {"Owner tag isolation"}, "facilitator_member_id": {string(h.member.ID)},
	}.Encode(), []*http.Cookie{admin})
	require.Equal(t, http.StatusSeeOther, created.Code, "create retro: %s", created.Body.String())
	retroID := strings.TrimPrefix(created.Header().Get("Location"), "/retrospectives/")
	path := "/retrospectives/" + retroID
	var cardColumn, kudosColumn string
	if err := h.db.QueryRowContext(context.Background(), `SELECT id FROM retro_columns WHERE retro_id=? AND kind='regular' LIMIT 1`, retroID).Scan(&cardColumn); err != nil {
		require.NoError(t, err)
	}
	if err := h.db.QueryRowContext(context.Background(), `SELECT id FROM retro_columns WHERE retro_id=? AND kind='kudos'`, retroID).Scan(&kudosColumn); err != nil {
		require.NoError(t, err)
	}
	aliceSession, aliceCSRF := participantSession(t, &h, h.team.ID, h.member.ID)
	bobSession, bobCSRF := participantSession(t, &h, h.team.ID, bob.ID)
	aliceBrowserA := []*http.Cookie{aliceSession}
	aliceCard := serve(t, h.handler, http.MethodPost, path+"/cards", url.Values{
		"csrf": {aliceCSRF}, "column_id": {cardColumn}, "body": {"Alice private card"},
	}.Encode(), aliceBrowserA)
	require.Equal(t, http.StatusSeeOther, aliceCard.Code, "Alice creates card: %s", aliceCard.Body.String())
	assertNoEditTokenCookie(t, aliceCard)
	h.advance(app.CreationInterval)
	aliceKudos := serve(t, h.handler, http.MethodPost, path+"/kudos", url.Values{
		"csrf": {aliceCSRF}, "column_id": {kudosColumn}, "recipient_member_id": {string(bob.ID)}, "message": {"Alice private kudos"},
	}.Encode(), aliceBrowserA)
	require.Equal(t, http.StatusSeeOther, aliceKudos.Code, "Alice creates kudos: %s", aliceKudos.Body.String())
	assertNoEditTokenCookie(t, aliceKudos)
	var aliceCardID, aliceCardOwnerTag, aliceKudosID, aliceKudosOwnerTag string
	if err := h.db.QueryRowContext(context.Background(), `SELECT id, owner_tag FROM cards WHERE retro_id=? AND body='Alice private card'`, retroID).Scan(&aliceCardID, &aliceCardOwnerTag); err != nil {
		require.NoError(t, err)
	}
	if err := h.db.QueryRowContext(context.Background(), `SELECT id, owner_tag FROM kudos WHERE retro_id=? AND message='Alice private kudos'`, retroID).Scan(&aliceKudosID, &aliceKudosOwnerTag); err != nil {
		require.NoError(t, err)
	}
	require.Equal(t, aliceCardOwnerTag, ownerTagForTest(t, &h, retroID, h.member.ID, domain.ID(aliceCardID)), "entry owner tags do not match the HMAC over retro, member, and entry IDs")
	require.Equal(t, aliceKudosOwnerTag, ownerTagForTest(t, &h, retroID, h.member.ID, domain.ID(aliceKudosID)), "entry owner tags do not match the HMAC over retro, member, and entry IDs")
	require.NotEqual(t, aliceCardOwnerTag, aliceKudosOwnerTag, "different entries by the same participant have linked owner tags")

	// Вторая сессия Alice содержит тот же зашифрованный ключ и не использует cookie с ID записей.
	aliceBrowserB := []*http.Cookie{aliceSession}
	aliceBoard := serve(t, h.handler, http.MethodGet, path, "", aliceBrowserB)
	require.Contains(t, aliceBoard.Body.String(), "Alice private card", "Alice cannot see her entries from another browser")
	require.Contains(t, aliceBoard.Body.String(), "Alice private kudos", "Alice cannot see her entries from another browser")
	for _, edit := range []struct{ route, entryID string }{{"cards", aliceCardID}, {"kudos", aliceKudosID}} {
		ownEditPage := serve(t, h.handler, http.MethodPost, path+"/"+edit.route+"/edit", url.Values{"csrf": {aliceCSRF}, "entry_id": {edit.entryID}}.Encode(), aliceBrowserB)
		require.Equal(t, http.StatusOK, ownEditPage.Code, "Alice can open owned entry %s", edit.entryID)
		require.Contains(t, ownEditPage.Body.String(), `class="owned-entry-edit"`)
	}

	legacyCookie := &http.Cookie{Name: "kudoretro_cards_" + retroID, Value: aliceCardOwnerTag + "," + aliceKudosOwnerTag, Path: path, HttpOnly: true, Secure: true, SameSite: http.SameSiteLaxMode}
	bobJar := []*http.Cookie{bobSession, legacyCookie}
	bobBoard := serve(t, h.handler, http.MethodGet, path, "", bobJar)
	require.NotContains(t, bobBoard.Body.String(), "Alice private card", "Bob can see Alice's entries from the same browser jar")
	require.NotContains(t, bobBoard.Body.String(), "Alice private kudos", "Bob can see Alice's entries from the same browser jar")
	for _, edit := range []struct{ route, entryID string }{{"cards", aliceCardID}, {"kudos", aliceKudosID}, {"cards", string(domain.NewID())}} {
		foreignEditPage := serve(t, h.handler, http.MethodPost, path+"/"+edit.route+"/edit", url.Values{"csrf": {bobCSRF}, "entry_id": {edit.entryID}}.Encode(), bobJar)
		require.Equal(t, http.StatusNotFound, foreignEditPage.Code, "foreign or unknown edit id %s", edit.entryID)
		assert.NotContains(t, foreignEditPage.Body.String(), `class="owned-entry-edit"`)
	}
	for _, test := range []struct {
		endpoint string
		form     url.Values
	}{
		{path + "/cards/update", url.Values{"csrf": {bobCSRF}, "entry_id": {aliceCardID}, "body": {"Unauthorized edit"}}},
		{path + "/cards/delete", url.Values{"csrf": {bobCSRF}, "entry_id": {aliceCardID}}},
		{path + "/kudos/update", url.Values{"csrf": {bobCSRF}, "entry_id": {aliceKudosID}, "recipient_member_id": {string(carol.ID)}, "message": {"Unauthorized edit"}}},
		{path + "/kudos/delete", url.Values{"csrf": {bobCSRF}, "entry_id": {aliceKudosID}}},
	} {
		response := serve(t, h.handler, http.MethodPost, test.endpoint, test.form.Encode(), bobJar)
		assert.Equal(t, http.StatusNotFound, response.Code, "Bob action against Alice entry %s", test.endpoint)
	}
	bobCard := serve(t, h.handler, http.MethodPost, path+"/cards", url.Values{
		"csrf": {bobCSRF}, "column_id": {cardColumn}, "body": {"Bob private card"},
	}.Encode(), bobJar)
	require.Equal(t, http.StatusSeeOther, bobCard.Code, "Bob creates own card: %s", bobCard.Body.String())
	h.advance(app.CreationInterval)
	bobKudos := serve(t, h.handler, http.MethodPost, path+"/kudos", url.Values{
		"csrf": {bobCSRF}, "column_id": {kudosColumn}, "recipient_member_id": {string(carol.ID)}, "message": {"Bob private kudos"},
	}.Encode(), bobJar)
	require.Equal(t, http.StatusSeeOther, bobKudos.Code, "Bob creates own kudos: %s", bobKudos.Body.String())
	assertNoEditTokenCookie(t, bobCard)
	assertNoEditTokenCookie(t, bobKudos)
	bobBoard = serve(t, h.handler, http.MethodGet, path, "", bobJar)
	require.Contains(t, bobBoard.Body.String(), "Bob private card", "Bob cannot see only his own records")
	require.Contains(t, bobBoard.Body.String(), "Bob private kudos", "Bob cannot see only his own records")
	require.NotContains(t, bobBoard.Body.String(), "Alice private card", "Bob cannot see only his own records")
	require.NotContains(t, bobBoard.Body.String(), "Alice private kudos", "Bob cannot see only his own records")

	aliceBoard = serve(t, h.handler, http.MethodGet, path, "", aliceBrowserB)
	require.Contains(t, aliceBoard.Body.String(), "Alice private card", "Alice did not recover only her own entries after switching back")
	require.Contains(t, aliceBoard.Body.String(), "Alice private kudos", "Alice did not recover only her own entries after switching back")
	require.NotContains(t, aliceBoard.Body.String(), "Bob private card", "Alice did not recover only her own entries after switching back")
	require.NotContains(t, aliceBoard.Body.String(), "Bob private kudos", "Alice did not recover only her own entries after switching back")
	response := serve(t, h.handler, http.MethodPost, path+"/cards/update", url.Values{
		"csrf": {aliceCSRF}, "entry_id": {aliceCardID}, "body": {"Alice edited card from another browser"},
	}.Encode(), aliceBrowserB)
	require.Equal(t, http.StatusSeeOther, response.Code, "Alice edits own card from another browser: %s", response.Body.String())
	response = serve(t, h.handler, http.MethodPost, path+"/kudos/update", url.Values{
		"csrf": {aliceCSRF}, "entry_id": {aliceKudosID}, "recipient_member_id": {string(carol.ID)}, "message": {"Alice edited kudos from another browser"},
	}.Encode(), aliceBrowserB)
	require.Equal(t, http.StatusSeeOther, response.Code, "Alice edits own kudos from another browser: %s", response.Body.String())
	assert.True(t, strings.HasSuffix(response.Header().Get("Location"), "#tab-kudos"))
	response = serve(t, h.handler, http.MethodPost, path+"/cards/delete", url.Values{"csrf": {aliceCSRF}, "entry_id": {aliceCardID}}.Encode(), aliceBrowserB)
	require.Equal(t, http.StatusSeeOther, response.Code, "Alice deletes own card: %s", response.Body.String())
	assert.Equal(t, path+"#tab-"+cardColumn, response.Header().Get("Location"))
	response = serve(t, h.handler, http.MethodPost, path+"/kudos/delete", url.Values{"csrf": {aliceCSRF}, "entry_id": {aliceKudosID}}.Encode(), aliceBrowserB)
	require.Equal(t, http.StatusSeeOther, response.Code, "Alice deletes own kudos: %s", response.Body.String())
	assert.Equal(t, path+"#tab-kudos", response.Header().Get("Location"))
}

func TestVotingIsPrivateUntilDiscussionAndTracksCompletion(t *testing.T) {
	t.Parallel()
	h := newHarness(t, &fakeMailer{})
	bob, err := h.teams.AddMember(context.Background(), h.team.ID, "Bob Voter", "bob-voter@example.com")
	require.NoError(t, err)
	carol, err := h.teams.AddMember(context.Background(), h.team.ID, "Carol Voter", "carol-voter@example.com")
	require.NoError(t, err)
	admin := loginAdmin(t, h.handler, h.password)
	retro, err := h.retros.Create(context.Background(), h.team.ID, "Voting phase", h.member.ID)
	require.NoError(t, err)
	board, err := h.retros.Board(context.Background(), h.team.ID, retro.ID)
	require.NoError(t, err)
	var column, kudosColumn domain.ID
	for _, candidate := range board.Columns {
		if candidate.Kind == domain.ColumnRegular && column == "" {
			column = candidate.ID
		}
		if candidate.Kind == domain.ColumnKudos {
			kudosColumn = candidate.ID
		}
	}
	var cards []domain.Card
	memberKey := personalKeyForTest(t, &h, h.member.ID)
	for _, body := range []string{"grouped A", "grouped B", "standalone"} {
		card, addErr := h.retros.AddCard(context.Background(), memberKey, h.member.ID, retro.ID, column, body)
		require.NoError(t, addErr)
		cards = append(cards, card)
		h.advance(app.CreationInterval)
	}
	_, err = h.retros.AddKudos(context.Background(), memberKey, h.member.ID, retro.ID, kudosColumn, bob.ID, "Thanks for the review")
	require.NoError(t, err)
	h.advance(app.CreationInterval)
	_, err = h.retros.AddKudos(context.Background(), memberKey, h.member.ID, retro.ID, kudosColumn, carol.ID, "Thanks for the support")
	require.NoError(t, err)
	require.NoError(t, h.retros.Reveal(context.Background(), h.team.ID, retro.ID))
	require.NoError(t, h.retros.Group(context.Background(), h.team.ID, retro.ID,
		app.GroupingEntry{Kind: app.GroupingCard, ID: cards[0].ID},
		app.GroupingEntry{Kind: app.GroupingCard, ID: cards[1].ID}))
	grouped, err := h.retros.Board(context.Background(), h.team.ID, retro.ID)
	require.NoError(t, err)
	require.Len(t, grouped.Themes, 1)
	groupingPage := serve(t, h.handler, http.MethodGet, "/retrospectives/"+string(retro.ID), "", []*http.Cookie{admin})
	assert.Contains(t, groupingPage.Body.String(), "option value=\"3\" selected")

	facilitatorCookie, facilitatorCSRF := participantSession(t, &h, h.team.ID, h.member.ID)
	start := serve(t, h.handler, http.MethodPost, "/retrospectives/"+string(retro.ID)+"/voting/start",
		url.Values{"csrf": {facilitatorCSRF}, "budget": {"1"}}.Encode(), []*http.Cookie{facilitatorCookie})
	require.Equal(t, http.StatusSeeOther, start.Code)
	votingOpen := serve(t, h.handler, http.MethodGet, "/retrospectives/"+string(retro.ID), "", []*http.Cookie{facilitatorCookie})
	require.Equal(t, http.StatusOK, votingOpen.Code)
	require.ErrorIs(t, h.retros.Group(context.Background(), h.team.ID, retro.ID,
		app.GroupingEntry{Kind: app.GroupingCard, ID: cards[0].ID},
		app.GroupingEntry{Kind: app.GroupingCard, ID: cards[2].ID}), app.ErrGroupingUnavailable)
	require.ErrorIs(t, h.retros.UpdateGroupTitle(context.Background(), h.team.ID, retro.ID, grouped.Themes[0].ID, "Frozen"), app.ErrGroupingUnavailable)
	votePath := "/retrospectives/" + string(retro.ID) + "/votes/add"
	vote := serve(t, h.handler, http.MethodPost, votePath, url.Values{"csrf": {facilitatorCSRF}, "kind": {"theme"}, "entry_id": {string(grouped.Themes[0].ID)}}.Encode(), []*http.Cookie{facilitatorCookie})
	require.Equal(t, http.StatusSeeOther, vote.Code)
	var voterKey string
	require.NoError(t, h.db.QueryRowContext(context.Background(), "SELECT voter_key FROM votes WHERE retro_id=?", retro.ID).Scan(&voterKey))
	voteKey := memberKey
	assert.NotEqual(t, hex.EncodeToString(voteKey[:]), voterKey, "database must not store the personal key as a voter key")
	voteMAC := hmac.New(sha256.New, voteKey[:])
	_, err = voteMAC.Write([]byte("vote|" + string(retro.ID) + "|" + string(h.member.ID)))
	require.NoError(t, err)
	assert.Equal(t, hex.EncodeToString(voteMAC.Sum(nil)), voterKey)
	assert.NotContains(t, voterKey, string(h.member.ID))
	kudosVotePath := "/retrospectives/" + string(retro.ID) + "/votes/add"
	recipientVoteResponse := serve(t, h.handler, http.MethodPost, kudosVotePath, url.Values{"csrf": {facilitatorCSRF}, "kind": {"recipient"}, "entry_id": {string(bob.ID)}}.Encode(), []*http.Cookie{facilitatorCookie})
	require.Equal(t, http.StatusSeeOther, recipientVoteResponse.Code)

	facilitatorBoard := serve(t, h.handler, http.MethodGet, "/retrospectives/"+string(retro.ID), "", []*http.Cookie{facilitatorCookie})
	require.Equal(t, http.StatusOK, facilitatorBoard.Code)
	assert.Contains(t, facilitatorBoard.Body.String(), "осталось 0")
	assert.Contains(t, facilitatorBoard.Body.String(), `data-hint-title="Голоса закончились"`)
	assert.Contains(t, facilitatorBoard.Body.String(), `data-hint-title="Осталось голосов"`)
	assert.Contains(t, facilitatorBoard.Body.String(), `data-hint-title="Убрать голос"`)
	assert.NotContains(t, facilitatorBoard.Body.String(), "recipient-vote-total")
	assert.NotContains(t, facilitatorBoard.Body.String(), "board-vote-total")
	assert.NotContains(t, facilitatorBoard.Body.String(), "grouping-submit-form")
	adminBoard := serve(t, h.handler, http.MethodGet, "/retrospectives/"+string(retro.ID), "", []*http.Cookie{admin})
	require.Equal(t, http.StatusOK, adminBoard.Code)
	assert.NotContains(t, adminBoard.Body.String(), "board-vote-total")
	assert.NotContains(t, adminBoard.Body.String(), `title="Убрать голос"`)
	assert.NotContains(t, adminBoard.Body.String(), "recipient-vote-total")
	assert.Contains(t, adminBoard.Body.String(), `data-hint-title="Осталось голосов"`)
	adminFragment := serve(t, h.handler, http.MethodGet, "/retrospectives/"+string(retro.ID)+"/fragment", "", []*http.Cookie{admin})
	assert.NotContains(t, adminFragment.Body.String(), "board-vote-total")
	assert.NotContains(t, adminFragment.Body.String(), `title="Убрать голос"`)
	assert.NotContains(t, adminFragment.Body.String(), "recipient-vote-total")
	adminVote := serve(t, h.handler, http.MethodPost, votePath, url.Values{"csrf": {csrfFrom(t, h.handler, admin)}, "kind": {"theme"}, "entry_id": {string(grouped.Themes[0].ID)}}.Encode(), []*http.Cookie{admin})
	assert.Equal(t, http.StatusSeeOther, adminVote.Code, "administrator should vote as a roster member")
	adminFragment = serve(t, h.handler, http.MethodGet, "/retrospectives/"+string(retro.ID)+"/fragment", "", []*http.Cookie{admin})
	assert.Contains(t, adminFragment.Body.String(), `data-hint-title="Убрать голос"`, "administrator should see their own vote in the fragment")
	foreignTeam := createTeam(t, h.teams, "Foreign Voting Team")
	foreignMember, err := h.teams.AddMember(context.Background(), foreignTeam.ID, "Foreign Voter", "foreign-voter@example.com")
	require.NoError(t, err)
	require.ErrorIs(t, h.retros.Vote(context.Background(), app.PersonalKey{}, foreignTeam.ID, retro.ID, foreignMember.ID,
		app.VoteEntry{Kind: app.VoteTheme, ID: grouped.Themes[0].ID}, true), app.ErrNotFound)
	invalidKudosVote := serve(t, h.handler, http.MethodPost, "/retrospectives/"+string(retro.ID)+"/votes/add",
		url.Values{"csrf": {facilitatorCSRF}, "kind": {"kudos"}, "entry_id": {string(bob.ID)}}.Encode(), []*http.Cookie{facilitatorCookie})
	assert.Equal(t, http.StatusBadRequest, invalidKudosVote.Code)
	bobCookie, _ := participantSession(t, &h, h.team.ID, bob.ID)
	bobBoard := serve(t, h.handler, http.MethodGet, "/retrospectives/"+string(retro.ID), "", []*http.Cookie{bobCookie})
	assert.Contains(t, bobBoard.Body.String(), `data-hint-title="Нравится"`)
	assert.NotContains(t, bobBoard.Body.String(), "board-vote-total")
	bobKudosBoard := bobBoard.Body.String()
	kudosPanelStart := strings.Index(bobKudosBoard, `id="panel-kudos"`)
	require.NotEqual(t, -1, kudosPanelStart)
	bobRecipientOffset := strings.Index(bobKudosBoard[kudosPanelStart:], "<h3>Bob Voter</h3>")
	require.NotEqual(t, -1, bobRecipientOffset)
	bobArticleOffset := strings.LastIndex(bobKudosBoard[kudosPanelStart:kudosPanelStart+bobRecipientOffset], `<article class="kudos-recipient">`)
	require.NotEqual(t, -1, bobArticleOffset)
	bobRecipientStart := bobArticleOffset + kudosPanelStart
	bobRecipientEnd := strings.Index(bobKudosBoard[bobRecipientStart:], "</article>") + bobRecipientStart
	require.Greater(t, bobRecipientEnd, bobRecipientStart)
	assert.NotContains(t, bobKudosBoard[bobRecipientStart:bobRecipientEnd], `class="kudos-vote-control`)
	bobFragment := serve(t, h.handler, http.MethodGet, "/retrospectives/"+string(retro.ID)+"/fragment", "", []*http.Cookie{bobCookie})
	assert.NotContains(t, bobFragment.Body.String(), "board-vote-total")
	assert.Contains(t, bobFragment.Body.String(), `data-hint-title="Нравится"`)

	done := serve(t, h.handler, http.MethodPost, "/retrospectives/"+string(retro.ID)+"/voting/done",
		url.Values{"csrf": {facilitatorCSRF}}.Encode(), []*http.Cookie{facilitatorCookie})
	require.Equal(t, http.StatusSeeOther, done.Code)
	managerAfterDone := serve(t, h.handler, http.MethodGet, "/retrospectives/"+string(retro.ID), "", []*http.Cookie{facilitatorCookie})
	assert.Contains(t, managerAfterDone.Body.String(), "Кто ещё не закончил (3)")
	assert.Contains(t, managerAfterDone.Body.String(), "Administrator")
	assert.Contains(t, managerAfterDone.Body.String(), "Bob Voter")
	assert.Contains(t, managerAfterDone.Body.String(), "Carol Voter")
	assert.Contains(t, managerAfterDone.Body.String(), `class="member-avatar member-avatar--sm"`)
	bobBoard = serve(t, h.handler, http.MethodGet, "/retrospectives/"+string(retro.ID), "", []*http.Cookie{bobCookie})
	assert.NotContains(t, bobBoard.Body.String(), "Кто ещё не закончил")
	assert.Contains(t, bobBoard.Body.String(), "Закончили 1 из 4")
	continueVoting := serve(t, h.handler, http.MethodPost, "/retrospectives/"+string(retro.ID)+"/voting/continue",
		url.Values{"csrf": {facilitatorCSRF}}.Encode(), []*http.Cookie{facilitatorCookie})
	require.Equal(t, http.StatusSeeOther, continueVoting.Code)
	managerAfterContinue := serve(t, h.handler, http.MethodGet, "/retrospectives/"+string(retro.ID), "", []*http.Cookie{facilitatorCookie})
	assert.Contains(t, managerAfterContinue.Body.String(), "Закончили 0 из 4")
	assert.Contains(t, managerAfterContinue.Body.String(), "Я закончил")

	finish := serve(t, h.handler, http.MethodPost, "/retrospectives/"+string(retro.ID)+"/voting/finish",
		url.Values{"csrf": {facilitatorCSRF}}.Encode(), []*http.Cookie{facilitatorCookie})
	require.Equal(t, http.StatusSeeOther, finish.Code)
	discussion := serve(t, h.handler, http.MethodGet, "/retrospectives/"+string(retro.ID), "", []*http.Cookie{admin})
	assert.Contains(t, discussion.Body.String(), "board-vote-total")
	assert.NotContains(t, discussion.Body.String(), `board-vote-total--empty`)
	assert.Contains(t, discussion.Body.String(), "recipient-vote-total")
	assert.NotContains(t, discussion.Body.String(), `recipient-vote-total--empty`)
	assert.Regexp(t, `class="recipient-vote-total" aria-label="Голоса"[^>]*>(?s:.*?)1\s*</span>`, discussion.Body.String())
	assert.Less(t, strings.Index(discussion.Body.String(), "class=\"board-theme\""), strings.Index(discussion.Body.String(), "standalone"))
	var votes int
	require.NoError(t, h.db.QueryRowContext(context.Background(), "SELECT count(*) FROM votes WHERE retro_id=?", retro.ID).Scan(&votes))
	assert.Zero(t, votes)
	assert.NotContains(t, discussion.Body.String(), "Осталось голосов")
}

func kudosPairKey(t *testing.T, h *harness, retroID string, senderID, recipientID domain.ID) string {
	t.Helper()
	key := personalKeyForTest(t, h, senderID)
	mac := hmac.New(sha256.New, key[:])
	_, _ = mac.Write([]byte("kudos-pair|" + retroID + "|" + string(senderID) + "|" + string(recipientID)))
	return hex.EncodeToString(mac.Sum(nil))
}

func TestBlindCardCollectionAndReveal(t *testing.T) {
	t.Parallel()
	h := newHarness(t, &fakeMailer{})
	secondMember, err := h.teams.AddMember(context.Background(), h.team.ID, "Bob", "bob@example.com")
	require.NoError(t, err, "add second participant")
	adminCookie := loginAdmin(t, h.handler, h.password)
	adminCSRF := csrfFrom(t, h.handler, adminCookie)
	createForm := url.Values{"csrf": {adminCSRF}, "title": {"Retro 1"}, "facilitator_member_id": {string(h.member.ID)}}
	created := serve(t, h.handler, http.MethodPost, "/retrospectives", createForm.Encode(), []*http.Cookie{adminCookie})
	require.Equal(t, http.StatusSeeOther, created.Code, "create retrospective: %s", created.Body.String())
	retroID := strings.TrimPrefix(created.Header().Get("Location"), "/retrospectives/")
	var columnID string
	require.NoError(t, h.db.QueryRowContext(context.Background(), `SELECT id FROM retro_columns WHERE retro_id = ? AND kind = 'regular' ORDER BY position LIMIT 1`, retroID).Scan(&columnID), "find first regular column")
	participantCookie, participantCSRF := participantSession(t, &h, h.team.ID, h.member.ID)
	otherCookie, _ := participantSession(t, &h, h.team.ID, secondMember.ID)
	require.NoError(t, app.NewAvatarService(h.teams, sqlite.NewTeamRepository(h.db)).Upload(context.Background(), h.team.ID, h.member.ID, bytes.NewReader(testPNG(t)), app.AvatarCrop{}))
	boardPath := "/retrospectives/" + retroID
	initialBoard := serve(t, h.handler, http.MethodGet, boardPath, "", []*http.Cookie{participantCookie})
	require.Equal(t, http.StatusOK, initialBoard.Code, "initial board")
	assert.Contains(t, initialBoard.Body.String(), `class="is-current"`)
	assert.NotContains(t, initialBoard.Body.String(), `class="phase-badge phase-badge--collect">Сбор</span>`)
	assert.NotContains(t, initialBoard.Body.String(), "0 карточек")
	assert.NotContains(t, initialBoard.Body.String(), "Карточек собрано:")
	assert.Contains(t, initialBoard.Body.String(), "Видно только вам: пока пусто")
	assert.NotContains(t, initialBoard.Body.String(), "grouping-submit-form")
	assert.NotContains(t, initialBoard.Body.String(), `class="breadcrumbs"`)
	require.Contains(t, initialBoard.Body.String(), `role="tablist"`, "empty kudos column should hide its zero count")
	require.Equal(t, 3, strings.Count(initialBoard.Body.String(), `role="tab"`), "empty kudos column should hide its zero count")
	require.Equal(t, 3, strings.Count(initialBoard.Body.String(), `role="tabpanel"`), "empty kudos column should hide its zero count")
	require.Contains(t, initialBoard.Body.String(), `id="tab-kudos"`, "empty kudos column should hide its zero count")
	require.Contains(t, initialBoard.Body.String(), `data-tab-hash="tab-kudos"`, "empty kudos column should hide its zero count")
	require.Contains(t, initialBoard.Body.String(), `class="board-tab-count"`, "empty kudos column should hide its zero count")
	require.Contains(t, initialBoard.Body.String(), `class="board-column board-column--kudos"`, "empty kudos column should hide its zero count")
	require.NotContains(t, initialBoard.Body.String(), "0 kudos", "empty kudos column should hide its zero count")
	englishRequest := httptest.NewRequestWithContext(context.Background(), http.MethodGet, boardPath, http.NoBody)
	englishRequest.Header.Set("Accept-Language", "en")
	englishRequest.AddCookie(participantCookie)
	englishRequest.AddCookie(&http.Cookie{Name: "kudoretro_language", Value: "en", Path: "/", HttpOnly: true, Secure: true, SameSite: http.SameSiteLaxMode})
	englishResponse := httptest.NewRecorder()
	h.handler.ServeHTTP(englishResponse, englishRequest)
	assert.Contains(t, englishResponse.Body.String(), `lang="en"`)
	assert.Contains(t, englishResponse.Body.String(), "Collecting")
	assert.NotContains(t, englishResponse.Body.String(), ">collect<")
	fragment := serve(t, h.handler, http.MethodGet, boardPath+"/fragment", "", []*http.Cookie{participantCookie})
	assert.Equal(t, http.StatusOK, fragment.Code)
	assert.NotContains(t, fragment.Body.String(), "<textarea")
	assert.NotContains(t, fragment.Body.String(), `name="body"`)
	assert.NotContains(t, fragment.Body.String(), `name="message"`)
	assert.Equal(t, 1, strings.Count(initialBoard.Body.String(), `sse:board-change`))
	for _, target := range []string{`id="board-column-live-`, `id="retro-phase-live"`, `id="retro-board-action"`} {
		assert.Contains(t, fragment.Body.String(), target, "board update fragment")
	}
	assert.Equal(t, 16, strings.Count(fragment.Body.String(), `hx-swap-oob="outerHTML"`), "board update fragment OOB elements")
	body := "Скрытый текст обратной связи"
	cardForm := url.Values{"csrf": {participantCSRF}, "column_id": {columnID}, "body": {body}}
	added := serve(t, h.handler, http.MethodPost, boardPath+"/cards", cardForm.Encode(), []*http.Cookie{participantCookie})
	require.Equal(t, http.StatusSeeOther, added.Code, "add card: %s", added.Body.String())
	assert.True(t, strings.HasSuffix(added.Header().Get("Location"), "#tab-"+columnID), "add card Location")
	assertNoEditTokenCookie(t, added)
	ownCookies := []*http.Cookie{participantCookie}
	var kudosColumnID string
	require.NoError(t, h.db.QueryRowContext(context.Background(), `SELECT id FROM retro_columns WHERE retro_id=? AND kind='kudos'`, retroID).Scan(&kudosColumnID))
	h.advance(app.CreationInterval)
	kudosAdded := serve(t, h.handler, http.MethodPost, boardPath+"/kudos", url.Values{
		"csrf": {participantCSRF}, "column_id": {kudosColumnID}, "recipient_member_id": {string(secondMember.ID)}, "message": {"Спасибо за помощь"},
	}.Encode(), ownCookies)
	require.Equal(t, http.StatusSeeOther, kudosAdded.Code, "add kudos: %s", kudosAdded.Body.String())
	assertNoEditTokenCookie(t, kudosAdded)
	ownerBoard := serve(t, h.handler, http.MethodGet, boardPath, "", ownCookies)
	assert.Contains(t, ownerBoard.Body.String(), body)
	assert.NotRegexp(t, `(?s)<div class="board-card[^>]*>.*?/avatars/`, ownerBoard.Body.String(), "anonymous cards must not include an author avatar")
	ownerFragment := serve(t, h.handler, http.MethodGet, boardPath+"/fragment", "", ownCookies)
	assert.NotRegexp(t, `(?s)<div class="board-card[^>]*>.*?/avatars/`, ownerFragment.Body.String(), "collection updates must not associate avatars with anonymous entries")
	assert.NotContains(t, strings.ToLower(ownerBoard.Body.String()), "сохраните его")
	for _, expected := range []string{`class="column-owned"`, "Видно только вам", `aria-label="Изменить карточку"`, `aria-label="Удалить карточку"`, `hx-confirm="Удалить карточку?"`} {
		assert.Contains(t, ownerBoard.Body.String(), expected, "owned cards markup")
	}
	assert.NotContains(t, ownerBoard.Body.String(), "Текст карточки</label>", "owned card editor should use an accessible textarea label and show its column only as a group heading")
	assert.NotContains(t, ownerBoard.Body.String(), "Колонка: Что прошло хорошо?", "owned card editor should use an accessible textarea label and show its column only as a group heading")
	var cardID string
	if err := h.db.QueryRowContext(context.Background(), `SELECT id FROM cards WHERE retro_id=? AND body=?`, retroID, body).Scan(&cardID); err != nil {
		require.NoError(t, err)
	}
	cardEditPage := serve(t, h.handler, http.MethodPost, boardPath+"/cards/edit", url.Values{"csrf": {participantCSRF}, "entry_id": {cardID}}.Encode(), ownCookies)
	assert.Equal(t, http.StatusOK, cardEditPage.Code)
	assert.Contains(t, cardEditPage.Body.String(), `class="owned-entry-edit"`)
	assert.Contains(t, cardEditPage.Body.String(), `class="owned-entry-edit-actions"`)
	assert.Contains(t, cardEditPage.Body.String(), `aria-label="Сохранить"`)
	assert.Contains(t, cardEditPage.Body.String(), `title="Сохранить"`)
	assert.Contains(t, cardEditPage.Body.String(), `aria-label="Отмена"`)
	assert.Contains(t, cardEditPage.Body.String(), `title="Отмена"`)
	assert.Contains(t, cardEditPage.Body.String(), `aria-label="Текст карточки"`)
	emptyEdit := serve(t, h.handler, http.MethodPost, boardPath+"/cards/update", url.Values{
		"csrf": {participantCSRF}, "entry_id": {cardID}, "body": {"  \n  "},
	}.Encode(), ownCookies)
	assert.Equal(t, http.StatusBadRequest, emptyEdit.Code)
	assert.True(t, boardTabSelected(emptyEdit.Body.String(), columnID))
	assert.Contains(t, emptyEdit.Body.String(), `class="owned-entry-error"`)
	secondBody := "Ещё один скрытый текст"
	secondCardForm := url.Values{"csrf": {participantCSRF}, "column_id": {columnID}, "body": {secondBody}}
	rateLimited := serve(t, h.handler, http.MethodPost, boardPath+"/cards", secondCardForm.Encode(), ownCookies)
	assert.Equal(t, http.StatusTooManyRequests, rateLimited.Code)
	assert.Contains(t, rateLimited.Body.String(), secondBody)
	h.advance(app.CreationInterval)
	secondAdded := serve(t, h.handler, http.MethodPost, boardPath+"/cards", secondCardForm.Encode(), ownCookies)
	require.Equal(t, http.StatusSeeOther, secondAdded.Code, "add second card response = %d: %s", secondAdded.Code, secondAdded.Body.String())
	assertNoEditTokenCookie(t, secondAdded)
	h.advance(app.CreationInterval)
	thirdCardForm := url.Values{"csrf": {participantCSRF}, "column_id": {columnID}, "body": {"Карточка для удаления"}}
	thirdAdded := serve(t, h.handler, http.MethodPost, boardPath+"/cards", thirdCardForm.Encode(), ownCookies)
	require.Equal(t, http.StatusSeeOther, thirdAdded.Code, "add third card response = %d", thirdAdded.Code)
	assertNoEditTokenCookie(t, thirdAdded)
	var thirdID string
	if err := h.db.QueryRowContext(context.Background(), `SELECT id FROM cards WHERE retro_id=? AND body=?`, retroID, "Карточка для удаления").Scan(&thirdID); err != nil {
		require.NoError(t, err)
	}
	deleted := serveWithHeaders(t, h.handler, http.MethodPost, boardPath+"/cards/delete", url.Values{"csrf": {participantCSRF}, "entry_id": {thirdID}}.Encode(), ownCookies, http.Header{"HX-Request": {"true"}})
	require.Equal(t, http.StatusNoContent, deleted.Code)
	require.Equal(t, "true", deleted.Header().Get("HX-Refresh"))
	require.Empty(t, deleted.Header().Get("HX-Redirect"))
	var storedOwnerTag string
	require.NoError(t, h.db.QueryRowContext(context.Background(), `SELECT owner_tag FROM cards WHERE retro_id = ? AND body = ?`, retroID, body).Scan(&storedOwnerTag), "read card owner tag")
	require.Equal(t, ownerTagForTest(t, &h, retroID, h.member.ID, domain.ID(cardID)), storedOwnerTag, "card owner tag does not match the HMAC over retro, member, and entry IDs")
	otherBoard := serve(t, h.handler, http.MethodGet, boardPath, "", []*http.Cookie{otherCookie})
	require.Equal(t, http.StatusOK, otherBoard.Code, "blind collection leaked card text or missed its count: %d %s", otherBoard.Code, otherBoard.Body.String())
	require.NotContains(t, otherBoard.Body.String(), body, "blind collection leaked card text or missed its count: %d %s", otherBoard.Code, otherBoard.Body.String())
	require.NotContains(t, otherBoard.Body.String(), secondBody, "blind collection leaked card text or missed its count: %d %s", otherBoard.Code, otherBoard.Body.String())
	require.Contains(t, otherBoard.Body.String(), `data-hint-title="Ваших записей: 0"`, "blind collection tab should show an empty personal count")
	editForm := url.Values{"csrf": {participantCSRF}, "entry_id": {cardID}, "body": {"Обновлённый текст"}}
	editResponse := serve(t, h.handler, http.MethodPost, boardPath+"/cards/update", editForm.Encode(), ownCookies)
	require.Equal(t, http.StatusSeeOther, editResponse.Code, "edit with valid token: %s", editResponse.Body.String())
	assert.True(t, strings.HasSuffix(editResponse.Header().Get("Location"), "#tab-"+columnID), "edit card Location = %q, want column tab", editResponse.Header().Get("Location"))
	revealForm := url.Values{"csrf": {adminCSRF}}
	revealed := serveWithHeaders(t, h.handler, http.MethodPost, "/retrospectives/"+retroID+"/reveal", revealForm.Encode(), []*http.Cookie{adminCookie}, http.Header{"HX-Request": {"true"}})
	require.Equal(t, http.StatusNoContent, revealed.Code, "reveal response = %d: %s", revealed.Code, revealed.Body.String())
	require.Equal(t, "true", revealed.Header().Get("HX-Refresh"), "reveal response = %d: %s", revealed.Code, revealed.Body.String())
	require.Empty(t, revealed.Header().Get("HX-Redirect"), "reveal response = %d: %s", revealed.Code, revealed.Body.String())
	assertNoEditTokenCookie(t, revealed)
	for _, query := range []string{
		`SELECT count(*) FROM cards WHERE retro_id=? AND owner_tag IS NOT NULL`,
		`SELECT count(*) FROM kudos WHERE retro_id=? AND owner_tag IS NOT NULL`,
	} {
		var remaining int
		require.NoError(t, h.db.QueryRowContext(context.Background(), query, retroID).Scan(&remaining))
		assert.Zero(t, remaining, "reveal left owner tags for query %q", query)
	}
	visibleBoard := serve(t, h.handler, http.MethodGet, boardPath, "", []*http.Cookie{otherCookie})
	require.Equal(t, http.StatusOK, visibleBoard.Code, "revealed board did not show updated card: %d %s", visibleBoard.Code, visibleBoard.Body.String())
	require.Contains(t, visibleBoard.Body.String(), "Обновлённый текст", "revealed board did not show updated card: %d %s", visibleBoard.Code, visibleBoard.Body.String())
	require.Contains(t, visibleBoard.Body.String(), "Группировка", "revealed board did not show updated card: %d %s", visibleBoard.Code, visibleBoard.Body.String())
	require.NotContains(t, visibleBoard.Body.String(), ">grouping<", "revealed board did not show updated card: %d %s", visibleBoard.Code, visibleBoard.Body.String())
	var phase string
	var positions string
	var cardCount int
	require.NoError(t, h.db.QueryRowContext(context.Background(), `SELECT r.phase, group_concat(c.position, ','), count(c.id) FROM retrospectives r JOIN cards c ON c.retro_id = r.id WHERE r.id = ? GROUP BY r.id`, retroID).Scan(&phase, &positions, &cardCount), "read revealed phase and positions")
	assert.Equal(t, "grouping", phase, "revealed phase=%q positions=%q cardCount=%d, want grouping and positions 0 and 1", phase, positions, cardCount)
	assert.Equal(t, 2, cardCount, "revealed phase=%q positions=%q cardCount=%d, want grouping and positions 0 and 1", phase, positions, cardCount)
	assert.Contains(t, positions, "0", "revealed phase=%q positions=%q cardCount=%d, want grouping and positions 0 and 1", phase, positions, cardCount)
	assert.Contains(t, positions, "1", "revealed phase=%q positions=%q cardCount=%d, want grouping and positions 0 and 1", phase, positions, cardCount)
	assert.Contains(t, visibleBoard.Body.String(), secondBody, "revealed board is missing the second card")
	revealedFragment := serve(t, h.handler, http.MethodGet, boardPath+"/fragment", "", []*http.Cookie{participantCookie})
	require.NotContains(t, revealedFragment.Body.String(), "<textarea", "revealed board update must remove participant inputs and owned entries: %s", revealedFragment.Body.String())
	require.NotContains(t, revealedFragment.Body.String(), `class="column-owned"`, "revealed board update must remove participant inputs and owned entries: %s", revealedFragment.Body.String())
	assert.Equal(t, 19, strings.Count(revealedFragment.Body.String(), `hx-swap-oob="outerHTML"`), "revealed board OOB element count")
	assert.Contains(t, revealedFragment.Body.String(), "grouping-submit-form")
	response := serve(t, h.handler, http.MethodPost, boardPath+"/cards", cardForm.Encode(), ownCookies)
	assert.Equal(t, http.StatusNotFound, response.Code, "card submission after reveal")
}

func TestFacilitatorCanRevealButOrdinaryParticipantCannot(t *testing.T) {
	t.Parallel()
	h := newHarness(t, &fakeMailer{})
	member, err := h.teams.AddMember(context.Background(), h.team.ID, "Bob", "bob@example.com")
	if err != nil {
		require.NoError(t, err)
	}
	admin := loginAdmin(t, h.handler, h.password)
	form := url.Values{"csrf": {csrfFrom(t, h.handler, admin)}, "title": {"Facilitator"}, "facilitator_member_id": {string(h.member.ID)}}
	created := serve(t, h.handler, http.MethodPost, "/retrospectives", form.Encode(), []*http.Cookie{admin})
	require.Equal(t, http.StatusSeeOther, created.Code, "create status %d", created.Code)
	id := strings.TrimPrefix(created.Header().Get("Location"), "/retrospectives/")
	facilitator, facilitatorCSRF := participantSession(t, &h, h.team.ID, h.member.ID)
	ordinary, ordinaryCSRF := participantSession(t, &h, h.team.ID, member.ID)
	retrospectivesList := serve(t, h.handler, http.MethodGet, "/retrospectives", "", []*http.Cookie{facilitator})
	require.Equal(t, http.StatusOK, retrospectivesList.Code)
	require.Contains(t, retrospectivesList.Body.String(), `class="brand" aria-label="Ретроспективы"`)
	require.NotContains(t, retrospectivesList.Body.String(), `>Ретро</a>`)
	require.NotContains(t, retrospectivesList.Body.String(), `class="site-nav"`)
	facilitatorBoard := serve(t, h.handler, http.MethodGet, "/retrospectives/"+id, "", []*http.Cookie{facilitator})
	ordinaryBoard := serve(t, h.handler, http.MethodGet, "/retrospectives/"+id, "", []*http.Cookie{ordinary})
	require.Contains(t, facilitatorBoard.Body.String(), `id="retro-board-action"`, "facilitator should see the phase panel")
	require.Contains(t, facilitatorBoard.Body.String(), "Написали 0 из 3", "facilitator should see collection progress in the phase panel")
	require.Contains(t, facilitatorBoard.Body.String(), "Карточек 0 · kudos 0", "facilitator should see collection counts in the phase panel")
	require.Contains(t, facilitatorBoard.Body.String(), `<progress`, "facilitator should see collection progress bar")
	require.NotContains(t, facilitatorBoard.Body.String(), `collection-summary`, "collection summary tiles should be removed")
	require.Contains(t, ordinaryBoard.Body.String(), `id="retro-board-action"`, "ordinary participants should see the phase panel")
	require.Contains(t, ordinaryBoard.Body.String(), "Написали 0 из 3", "ordinary participants should see aggregate collection progress")
	require.Contains(t, ordinaryBoard.Body.String(), `id="board-columns"`, "ordinary participants should see the board columns")
	require.Contains(t, ordinaryBoard.Body.String(), `id="grouping-submit-container"`, "participant grouping container should be ready for an SSE transition after reveal")
	require.NotContains(t, ordinaryBoard.Body.String(), `id="grouping-submit-form"`, "grouping form must not render before reveal")
	adminBoard := serve(t, h.handler, http.MethodGet, "/retrospectives/"+id, "", []*http.Cookie{admin})
	require.Contains(t, adminBoard.Body.String(), `id="retro-board-action"`, "administrator should see the phase panel")
	require.Contains(t, adminBoard.Body.String(), "Написали 0 из 3", "administrator should see collection progress")
	require.Contains(t, adminBoard.Body.String(), "Карточек 0 · kudos 0", "administrator should see collection entry counts")
	require.NotContains(t, adminBoard.Body.String(), `collection-summary`, "collection summary tiles should be removed")
	require.Contains(t, adminBoard.Body.String(), `id="board-columns"`, "administrator should see the collection summary without rendered board tabs or panels")
	require.Contains(t, adminBoard.Body.String(), `role="tablist"`, "administrator should use the participant board during collection")
	require.Contains(t, adminBoard.Body.String(), `role="tabpanel"`, "administrator should use the participant board during collection")
	require.Contains(t, adminBoard.Body.String(), `action="/retrospectives/`+id+`/cards"`, "administrator should be able to add cards during collection")
	require.NotContains(t, adminBoard.Body.String(), `data-role="admin"`, "administrator identity must not add board metadata")
	adminFragment := serve(t, h.handler, http.MethodGet, "/retrospectives/"+id+"/fragment", "", []*http.Cookie{admin})
	require.Contains(t, adminFragment.Body.String(), `id="retro-board-action"`, "admin collection fragment should update the phase panel")
	require.Contains(t, adminFragment.Body.String(), `hx-swap-oob="outerHTML"`, "admin collection fragment should update the phase panel")
	require.Contains(t, adminFragment.Body.String(), `role="tab"`, "admin collection fragment should update the participant tabs")
	require.Contains(t, adminFragment.Body.String(), `role="tab"`, "admin collection fragment should update the regular participant board")
	require.Contains(t, adminFragment.Body.String(), `id="board-column-live-`, "admin collection fragment should update the regular participant board")
	require.NotContains(t, facilitatorBoard.Body.String(), `class="breadcrumbs"`, "board should use the active header navigation without duplicate breadcrumbs")
	require.Contains(t, facilitatorBoard.Body.String(), `class="site-brand"`, "board should use the brand as the only retrospectives list link")
	require.NotContains(t, facilitatorBoard.Body.String(), `>Ретро</a>`, "board should not show a duplicate retrospectives link")
	require.Contains(t, facilitatorBoard.Body.String(), `aria-current="page"`, "board should use the active header navigation without duplicate breadcrumbs")
	boardMarkup := facilitatorBoard.Body.String()
	require.Contains(t, boardMarkup, `class="site-retro-title" aria-current="page"`, "board title should be the current page heading in navigation")
	require.LessOrEqual(t, strings.Index(boardMarkup, `id="retro-phase-live"`), strings.Index(boardMarkup, `class="retro-facilitator service-note"`), "board heading should show phase steps before the facilitator")
	require.Contains(t, boardMarkup, `class="board-phase-leader"`, "board should group phase steps and facilitator in one row")
	require.NotContains(t, boardMarkup, `retro-facilitator-separator`, "board should not show a dot before the facilitator")
	require.Contains(t, facilitatorBoard.Body.String(), "Ведёт", "board should use the Russian UI term for the facilitator")
	require.Contains(t, facilitatorBoard.Body.String(), ">Alice</span>", "board should use the Russian UI term for the facilitator")
	require.NotContains(t, facilitatorBoard.Body.String(), "Ведущий:", "board should use the Russian UI term for the facilitator")
	require.NotContains(t, facilitatorBoard.Body.String(), "Фасилитатор", "board should use the Russian UI term for the facilitator")
	require.Contains(t, facilitatorBoard.Body.String(), "Завершить сбор", "phase button visibility does not match facilitator permissions")
	require.NotContains(t, ordinaryBoard.Body.String(), "Завершить сбор", "phase button visibility does not match facilitator permissions")
	for _, oldPath := range []string{"/admin/retrospectives", "/admin/retrospectives/" + id + "/reveal"} {
		assert.Equal(t, http.StatusNotFound, serve(t, h.handler, http.MethodPost, oldPath, "", []*http.Cookie{admin}).Code)
	}
	path := "/retrospectives/" + id + "/reveal"
	res := serve(t, h.handler, http.MethodPost, path, url.Values{"csrf": {ordinaryCSRF}}.Encode(), []*http.Cookie{ordinary})
	assert.Equal(t, http.StatusForbidden, res.Code, "ordinary participant reveal")
	res = serve(t, h.handler, http.MethodPost, path, url.Values{"csrf": {facilitatorCSRF}}.Encode(), []*http.Cookie{facilitator})
	assert.Equal(t, http.StatusSeeOther, res.Code, "facilitator reveal: %s", res.Body.String())
	adminBoard = serve(t, h.handler, http.MethodGet, "/retrospectives/"+id, "", []*http.Cookie{admin})
	require.NotContains(t, adminBoard.Body.String(), "Идёт сбор. Карточки и kudos откроются после раскрытия.", "after reveal, administrator should see the normal board and no collection summary")
	require.Contains(t, adminBoard.Body.String(), `class="board-column`, "after reveal, administrator should see the normal board and no collection summary")
	require.Contains(t, adminBoard.Body.String(), `class="is-current"`, "after reveal, phase steps should mark the current phase and completed phases")
	require.Contains(t, adminBoard.Body.String(), `class="phase-step-check"`, "after reveal, phase steps should mark the current phase and completed phases")
	adminFragment = serve(t, h.handler, http.MethodGet, "/retrospectives/"+id+"/fragment", "", []*http.Cookie{admin})
	require.Contains(t, adminFragment.Body.String(), `role="tab"`, "after reveal, the admin SSE fragment should OOB-render the participant tabs")
	require.Contains(t, adminFragment.Body.String(), `id="board-column-live-`, "after reveal, the admin SSE fragment should OOB-render board panels")
	require.Contains(t, adminFragment.Body.String(), `role="tab"`, "after reveal, the admin SSE fragment should OOB-render the participant tabs")
	require.Contains(t, adminFragment.Body.String(), `hx-swap-oob="outerHTML"`, "after reveal, the admin SSE fragment should OOB-render the board tabs and panels")
	facilitatorBoard = serve(t, h.handler, http.MethodGet, "/retrospectives/"+id, "", []*http.Cookie{facilitator})
	require.NotContains(t, facilitatorBoard.Body.String(), "Создать следующее ретро", "board should not offer creation of the next retrospective: %s", facilitatorBoard.Body.String())
	require.NotContains(t, facilitatorBoard.Body.String(), "href=\"/retrospectives/new?after=", "board should not offer creation of the next retrospective: %s", facilitatorBoard.Body.String())
	require.Contains(t, facilitatorBoard.Body.String(), `id="retro-board-action"`, "board action slot should remain present for phase-specific controls")
	newRetroPage := serve(t, h.handler, http.MethodGet, "/retrospectives/new?after="+id, "", []*http.Cookie{facilitator})
	require.Equal(t, http.StatusSeeOther, newRetroPage.Code, "creation must return to the unfinished retro")
	require.Equal(t, "/retrospectives/"+id, newRetroPage.Header().Get("Location"))
	for _, test := range []struct {
		cookie *http.Cookie
		csrf   string
	}{{ordinary, ordinaryCSRF}, {facilitator, facilitatorCSRF}} {
		res := serve(t, h.handler, http.MethodPost, "/retrospectives/"+id+"/next", url.Values{"csrf": {test.csrf}}.Encode(), []*http.Cookie{test.cookie})
		assert.Equal(t, http.StatusNotFound, res.Code, "legacy next-retro route status %d, want 404", res.Code)
	}
	nextRetro := serve(t, h.handler, http.MethodPost, "/retrospectives", url.Values{
		"csrf": {facilitatorCSRF}, "title": {"Facilitator next retro"}, "after": {id},
	}.Encode(), []*http.Cookie{facilitator})
	require.Equal(t, http.StatusConflict, nextRetro.Code, "facilitator cannot create another retro before finishing the current one")
	assert.Contains(t, nextRetro.Body.String(), "Сначала завершите текущее ретро.")
}

func TestParticipantsCanGroupCardsAndForeignTeamsCannot(t *testing.T) {
	t.Parallel()
	h := newHarness(t, &fakeMailer{})
	bob, err := h.teams.AddMember(context.Background(), h.team.ID, "Bob", "bob@example.com")
	require.NoError(t, err, "create second participant")
	admin := loginAdmin(t, h.handler, h.password)
	created := serve(t, h.handler, http.MethodPost, "/retrospectives", url.Values{
		"csrf": {csrfFrom(t, h.handler, admin)}, "title": {"Grouping controls"}, "facilitator_member_id": {string(h.member.ID)},
	}.Encode(), []*http.Cookie{admin})
	require.Equal(t, http.StatusSeeOther, created.Code, "create retro: %d %s", created.Code, created.Body.String())
	retroID := strings.TrimPrefix(created.Header().Get("Location"), "/retrospectives/")
	path := "/retrospectives/" + retroID
	var columnID string
	require.NoError(t, h.db.QueryRowContext(context.Background(), `SELECT id FROM retro_columns WHERE retro_id=? AND kind='regular' ORDER BY position LIMIT 1`, retroID).Scan(&columnID), "find regular column")
	alice, aliceCSRF := participantSession(t, &h, h.team.ID, h.member.ID)
	bobCookie, bobCSRF := participantSession(t, &h, h.team.ID, bob.ID)
	for _, item := range []struct {
		csrf   string
		cookie *http.Cookie
		body   string
	}{{aliceCSRF, alice, "First grouped card"}, {bobCSRF, bobCookie, "Second grouped card"}} {
		response := serve(t, h.handler, http.MethodPost, path+"/cards", url.Values{
			"csrf": {item.csrf}, "column_id": {columnID}, "body": {item.body},
		}.Encode(), []*http.Cookie{item.cookie})
		require.Equal(t, http.StatusSeeOther, response.Code, "add card %q: %d %s", item.body, response.Code, response.Body.String())
	}
	collectionBoard := serve(t, h.handler, http.MethodGet, path, "", []*http.Cookie{bobCookie})
	require.Contains(t, collectionBoard.Body.String(), `id="grouping-submit-container"`, "collect-phase board should retain the OOB grouping container")
	require.NotContains(t, collectionBoard.Body.String(), `id="grouping-submit-form"`, "collect-phase board should not render grouping controls")
	require.NotContains(t, collectionBoard.Body.String(), `data-group-drag=`, "grouping must not be enabled before reveal")
	var firstID, secondID string
	require.NoError(t, h.db.QueryRowContext(context.Background(), `SELECT id FROM cards WHERE retro_id=? AND body='First grouped card'`, retroID).Scan(&firstID), "find first card")
	require.NoError(t, h.db.QueryRowContext(context.Background(), `SELECT id FROM cards WHERE retro_id=? AND body='Second grouped card'`, retroID).Scan(&secondID), "find second card")
	err = h.retros.Reveal(context.Background(), h.team.ID, domain.ID(retroID))
	require.NoError(t, err, "reveal retro")
	revealedFragment := serve(t, h.handler, http.MethodGet, path+"/fragment", "", []*http.Cookie{bobCookie})
	require.Contains(t, revealedFragment.Body.String(), `data-group-drag="card"`, "grouping controls should appear in the OOB fragment after reveal")
	require.Contains(t, revealedFragment.Body.String(), `hx-swap-oob="outerHTML"`, "grouping board should update through the shared OOB fragment")

	groupForm := url.Values{
		"csrf": {bobCSRF}, "source_kind": {"card"}, "source_id": {firstID}, "target_kind": {"card"}, "target_id": {secondID},
	}.Encode()
	grouped := serveWithHeaders(t, h.handler, http.MethodPost, path+"/group", groupForm, []*http.Cookie{bobCookie}, http.Header{"HX-Request": {"true"}})
	require.Equal(t, http.StatusNoContent, grouped.Code, "participant grouping response: %d %s", grouped.Code, grouped.Body.String())
	var themeID string
	require.NoError(t, h.db.QueryRowContext(context.Background(), `SELECT theme_id FROM theme_cards WHERE retro_id=? AND card_id=?`, retroID, firstID).Scan(&themeID), "find created group")
	adminGroup := serve(t, h.handler, http.MethodPost, path+"/group", url.Values{
		"csrf": {csrfFrom(t, h.handler, admin)}, "source_kind": {"card"}, "source_id": {firstID}, "target_kind": {"card"}, "target_id": {secondID},
	}.Encode(), []*http.Cookie{admin})
	assert.NotEqual(t, http.StatusForbidden, adminGroup.Code, "admin should pass member authorization for grouping")

	board := serve(t, h.handler, http.MethodGet, path, "", []*http.Cookie{bobCookie})
	require.Equal(t, http.StatusOK, board.Code, "load board from second participant")
	assert.Contains(t, board.Body.String(), `data-group-drop="theme"`, "group should be a drop target for the second participant")
	assert.Contains(t, board.Body.String(), `class="board-card board-card--draggable board-card--grouped"`, "grouped cards should remain draggable as complete cards")
	assert.Contains(t, board.Body.String(), `aria-label="Сохранить название"`, "group title should have an accessible compact save action")
	assert.Contains(t, board.Body.String(), `data-saved-title=""`, "untitled groups should retain the saved value for dirty-state handling")
	assert.Contains(t, board.Body.String(), `autocomplete="off"`, "group title should disable browser autocomplete")
	assert.Contains(t, board.Body.String(), `aria-label="Убрать из группы"`, "grouped cards should have an accessible remove action")
	assert.Contains(t, board.Body.String(), "First grouped card", "group should show its first card")
	assert.Contains(t, board.Body.String(), "Second grouped card", "group should show its second card")
	fragment := serve(t, h.handler, http.MethodGet, path+"/fragment", "", []*http.Cookie{bobCookie})
	assert.Contains(t, fragment.Body.String(), `id="board-column-live-`+columnID+`"`, "group changes should be rendered by the shared board fragment")

	updateTitle := serve(t, h.handler, http.MethodPost, path+"/groups/title", url.Values{"csrf": {aliceCSRF}, "theme_id": {themeID}, "title": {"  Delivery  "}}.Encode(), []*http.Cookie{alice})
	require.Equal(t, http.StatusSeeOther, updateTitle.Code, "update title: %d %s", updateTitle.Code, updateTitle.Body.String())
	board = serve(t, h.handler, http.MethodGet, path, "", []*http.Cookie{alice})
	assert.Contains(t, board.Body.String(), `value="Delivery"`, "group title should be trimmed and displayed")
	assert.Contains(t, board.Body.String(), `placeholder="Без названия"`, "untitled groups should have a readable placeholder")
	adminBoard := serve(t, h.handler, http.MethodGet, path, "", []*http.Cookie{admin})
	assert.Contains(t, adminBoard.Body.String(), "Delivery", "administrator should see the group title")
	assert.Contains(t, adminBoard.Body.String(), `data-group-drop=`, "administrator should receive grouping targets as a participant")
	assert.Contains(t, adminBoard.Body.String(), `data-group-drag=`, "administrator should receive grouping drag handles as a participant")
	assert.Contains(t, adminBoard.Body.String(), `class="board-theme-title-form"`, "administrator should be able to edit group titles as a participant")
	assert.Contains(t, adminBoard.Body.String(), `class="compact-actions group-card-actions"`, "administrator should receive group removal actions as a participant")

	_, err = h.db.ExecContext(context.Background(), `UPDATE retrospectives SET phase='voting', votes_per_column=3 WHERE id=?`, retroID)
	require.NoError(t, err, "move fixture to a non-grouping revealed phase")
	readOnlyBoard := serve(t, h.handler, http.MethodGet, path, "", []*http.Cookie{alice})
	assert.Contains(t, readOnlyBoard.Body.String(), `class="board-theme-title-readonly"`, "participant should see a read-only group title outside grouping")
	assert.Contains(t, readOnlyBoard.Body.String(), "Delivery", "participant should see the group title outside grouping")
	assert.NotContains(t, readOnlyBoard.Body.String(), `data-group-drop=`, "participant outside grouping should not receive grouping targets")
	assert.NotContains(t, readOnlyBoard.Body.String(), `data-group-drag=`, "participant outside grouping should not receive grouping drag handles")
	assert.NotContains(t, readOnlyBoard.Body.String(), `data-group-title`, "participant outside grouping should not receive group title forms")
	_, err = h.db.ExecContext(context.Background(), `UPDATE retrospectives SET phase='grouping', votes_per_column=NULL WHERE id=?`, retroID)
	require.NoError(t, err, "restore fixture grouping phase")

	otherTeam := createTeam(t, h.teams, "Other Grouping Team")
	otherMember, err := h.teams.AddMember(context.Background(), otherTeam.ID, "Other", "other@example.com")
	require.NoError(t, err, "create other-team member")
	otherCookie, otherCSRF := participantSession(t, &h, otherTeam.ID, otherMember.ID)
	foreign := serve(t, h.handler, http.MethodPost, path+"/groups/title", url.Values{
		"csrf": {otherCSRF}, "theme_id": {themeID}, "title": {"Foreign"},
	}.Encode(), []*http.Cookie{otherCookie})
	assert.Equal(t, http.StatusNotFound, foreign.Code, "another team must not update this group's title")

	removed := serve(t, h.handler, http.MethodPost, path+"/groups/remove-card", url.Values{"csrf": {aliceCSRF}, "theme_id": {themeID}, "card_id": {firstID}}.Encode(), []*http.Cookie{alice})
	require.Equal(t, http.StatusSeeOther, removed.Code, "remove grouped card: %d %s", removed.Code, removed.Body.String())
	board = serve(t, h.handler, http.MethodGet, path, "", []*http.Cookie{bobCookie})
	assert.NotContains(t, board.Body.String(), `data-group-drop="theme"`, "a one-card group should collapse into a standalone card")
	assert.Contains(t, board.Body.String(), "First grouped card", "removed card should be standalone after singleton cleanup")
	assert.Contains(t, board.Body.String(), "Second grouped card", "remaining card should be standalone after singleton cleanup")
	_, err = h.db.ExecContext(context.Background(), `UPDATE retrospectives SET phase='results', votes_per_column=3 WHERE id=?`, retroID)
	require.NoError(t, err)

	collectCreated := serve(t, h.handler, http.MethodPost, "/retrospectives", url.Values{
		"csrf": {csrfFrom(t, h.handler, admin)}, "title": {"Still collecting"}, "facilitator_member_id": {string(h.member.ID)},
	}.Encode(), []*http.Cookie{admin})
	require.Equal(t, http.StatusSeeOther, collectCreated.Code, "create collection-phase retro")
	collectID := strings.TrimPrefix(collectCreated.Header().Get("Location"), "/retrospectives/")
	collectForm := url.Values{
		"csrf": {aliceCSRF}, "source_kind": {"card"}, "source_id": {firstID}, "target_kind": {"card"}, "target_id": {secondID},
	}.Encode()
	denied := serve(t, h.handler, http.MethodPost, "/retrospectives/"+collectID+"/group", collectForm, []*http.Cookie{alice})
	assert.Equal(t, http.StatusConflict, denied.Code, "collection phase must reject grouping")
}

func TestCollectionProgressExcludesParticipantsAfterDeletingLastEntry(t *testing.T) {
	t.Parallel()
	h := newHarness(t, &fakeMailer{})
	admin := loginAdmin(t, h.handler, h.password)
	created := serve(t, h.handler, http.MethodPost, "/retrospectives", url.Values{
		"csrf": {csrfFrom(t, h.handler, admin)}, "title": {"Collection progress"}, "facilitator_member_id": {string(h.member.ID)},
	}.Encode(), []*http.Cookie{admin})
	require.Equal(t, http.StatusSeeOther, created.Code, "create retro: %d %s", created.Code, created.Body.String())
	retroID := strings.TrimPrefix(created.Header().Get("Location"), "/retrospectives/")
	path := "/retrospectives/" + retroID
	var columnID string
	if err := h.db.QueryRowContext(context.Background(), `SELECT id FROM retro_columns WHERE retro_id=? AND kind='regular' LIMIT 1`, retroID).Scan(&columnID); err != nil {
		require.NoError(t, err)
	}
	participant, csrf := participantSession(t, &h, h.team.ID, h.member.ID)
	added := serve(t, h.handler, http.MethodPost, path+"/cards", url.Values{
		"csrf": {csrf}, "column_id": {columnID}, "body": {"Only card"},
	}.Encode(), []*http.Cookie{participant})
	require.Equal(t, http.StatusSeeOther, added.Code, "create card: %d %s", added.Code, added.Body.String())
	adminBoard := serve(t, h.handler, http.MethodGet, path, "", []*http.Cookie{admin})
	require.Contains(t, adminBoard.Body.String(), "Написали 1 из 2", "progress after card creation should count participant: %s", adminBoard.Body.String())
	var cardID string
	if err := h.db.QueryRowContext(context.Background(), `SELECT id FROM cards WHERE retro_id=? AND body='Only card'`, retroID).Scan(&cardID); err != nil {
		require.NoError(t, err)
	}
	deleted := serve(t, h.handler, http.MethodPost, path+"/cards/delete", url.Values{"csrf": {csrf}, "entry_id": {cardID}}.Encode(), []*http.Cookie{participant})
	require.Equal(t, http.StatusSeeOther, deleted.Code, "delete card: %d %s", deleted.Code, deleted.Body.String())
	adminBoard = serve(t, h.handler, http.MethodGet, path, "", []*http.Cookie{admin})
	require.Contains(t, adminBoard.Body.String(), "Написали 0 из 2", "progress after deleting participant's only entry should return to zero: %s", adminBoard.Body.String())
}

func TestEntryQuotasPersistAndEnforceAllLimits(t *testing.T) {
	t.Parallel()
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
	admin := loginAdmin(t, h.handler, h.password)
	csrf := csrfFrom(t, h.handler, admin)
	created := serve(t, h.handler, http.MethodPost, "/retrospectives", url.Values{
		"csrf": {csrf}, "title": {"Quota test"}, "facilitator_member_id": {string(h.member.ID)},
	}.Encode(), []*http.Cookie{admin})
	require.Equal(t, http.StatusSeeOther, created.Code, "create retro: %d %s", created.Code, created.Body.String())
	retroID := strings.TrimPrefix(created.Header().Get("Location"), "/retrospectives/")
	path := "/retrospectives/" + retroID
	var cardColumn, kudosColumn string
	if operationErr := h.db.QueryRowContext(context.Background(), `SELECT id FROM retro_columns WHERE retro_id=? AND kind='regular' ORDER BY position LIMIT 1`, retroID).Scan(&cardColumn); operationErr != nil {
		require.NoError(t, operationErr)
	}
	if operationErr := h.db.QueryRowContext(context.Background(), `SELECT id FROM retro_columns WHERE retro_id=? AND kind='kudos'`, retroID).Scan(&kudosColumn); operationErr != nil {
		require.NoError(t, operationErr)
	}
	participant, participantCSRF := participantSession(t, &h, h.team.ID, h.member.ID)
	addCard := func(body string) *httptest.ResponseRecorder {
		return serve(t, h.handler, http.MethodPost, path+"/cards", url.Values{"csrf": {participantCSRF}, "column_id": {cardColumn}, "body": {body}}.Encode(), []*http.Cookie{participant})
	}
	for i := 1; i <= app.MaxCardsPerMemberPerColumn; i++ {
		if i > 1 {
			h.advance(app.CreationInterval)
		}
		response := addCard(fmt.Sprintf("Card %d", i))
		require.Equal(t, http.StatusSeeOther, response.Code, "create card %d: %d %s", i, response.Code, response.Body.String())
		assertNoEditTokenCookie(t, response)
	}
	var ownerKey string
	var used int
	if operationErr := h.db.QueryRowContext(context.Background(), `SELECT owner_key, used FROM entry_quota WHERE retro_id=? AND column_id=?`, retroID, cardColumn).Scan(&ownerKey, &used); operationErr != nil {
		require.NoError(t, operationErr)
	}
	require.Equal(t, app.MaxCardsPerMemberPerColumn, used, "quota owner=%q used=%d, expected opaque owner key and used=%d", ownerKey, used, app.MaxCardsPerMemberPerColumn)
	require.NotEqual(t, ownerKey, string(h.member.ID), "quota owner=%q used=%d, expected opaque owner key and used=%d", ownerKey, used, app.MaxCardsPerMemberPerColumn)
	columns, err := h.db.QueryContext(context.Background(), `PRAGMA table_info(entry_quota)`)
	require.NoError(t, err)
	defer columns.Close()
	for columns.Next() {
		var cid, notNull, primaryKey int
		var name, dataType string
		var defaultValue sql.NullString
		if shadowErr565 := columns.Scan(&cid, &name, &dataType, &notNull, &defaultValue, &primaryKey); shadowErr565 != nil {
			require.NoError(t, shadowErr565)
		}
		require.NotContains(t, strings.ToLower(name), "member", "entry_quota contains participant identity column %q", name)
		require.NotEqual(t, "sender_id", name, "entry_quota contains participant identity column %q", name)
	}
	if shadowErr572 := columns.Err(); shadowErr572 != nil {
		require.NoError(t, shadowErr572)
	}
	require.NoError(t, h.db.QueryRowContext(context.Background(), `SELECT count(*) FROM entry_quota WHERE retro_id=? AND owner_key=? AND column_id=?`, retroID, ownerKey, cardColumn).Scan(&used))
	require.Equal(t, 1, used, "quota row count")

	// Simulate a process restart: persistent quota must still reject a fourth card.
	restarted := app.NewRetroService(sqlite.NewRetroRepository(h.db), h.teams, h.events, app.NewCreationRateLimiter(h.now))
	h.retros = restarted
	h.handler, err = webadapter.NewHandler(h.teams, app.DisabledMailer{}, h.passwordAuth, app.NewAvatarService(h.teams, sqlite.NewTeamRepository(h.db)), restarted, h.events, testCookieSecret, "http://example.test")
	if err != nil {
		require.NoError(t, err)
	}
	h.advance(app.CreationInterval)
	limited := addCard("Card after restart")
	require.Equal(t, http.StatusConflict, limited.Code, "card quota after restart = %d, draft not preserved: %s", limited.Code, limited.Body.String())
	require.Contains(t, limited.Body.String(), "Card after restart", "card quota after restart = %d, draft not preserved: %s", limited.Code, limited.Body.String())
	ownedLimitBoard := serve(t, h.handler, http.MethodGet, path, "", []*http.Cookie{participant})
	require.GreaterOrEqual(t, strings.Count(ownedLimitBoard.Body.String(), "Card "), app.MaxCardsPerMemberPerColumn, "owner tags should keep all own cards visible after restart")
	var cardID string
	if err := h.db.QueryRowContext(context.Background(), `SELECT id FROM cards WHERE retro_id=? LIMIT 1`, retroID).Scan(&cardID); err != nil {
		require.NoError(t, err)
	}
	deleted := serve(t, h.handler, http.MethodPost, path+"/cards/delete", url.Values{"csrf": {participantCSRF}, "entry_id": {cardID}}.Encode(), []*http.Cookie{participant})
	require.Equal(t, http.StatusSeeOther, deleted.Code, "delete card to free quota: %d %s", deleted.Code, deleted.Body.String())
	require.NoError(t, h.db.QueryRowContext(context.Background(), `SELECT used FROM entry_quota WHERE retro_id=? AND owner_key=? AND column_id=?`, retroID, ownerKey, cardColumn).Scan(&used))
	require.Equal(t, 2, used, "quota after deletion")
	h.advance(app.CreationInterval)
	responseAfterDelete := addCard("Card after deletion")
	require.Equal(t, http.StatusSeeOther, responseAfterDelete.Code, "card creation after freeing quota = %d: %s", responseAfterDelete.Code, responseAfterDelete.Body.String())
	assertNoEditTokenCookie(t, responseAfterDelete)

	addKudos := func(recipient domain.ID, message string) *httptest.ResponseRecorder {
		return serve(t, h.handler, http.MethodPost, path+"/kudos", url.Values{"csrf": {participantCSRF}, "column_id": {kudosColumn}, "recipient_member_id": {string(recipient)}, "message": {message}}.Encode(), []*http.Cookie{participant})
	}
	recipients := []domain.ID{bob.ID, carol.ID, dave.ID}
	for i := 1; i <= app.MaxKudosPerMember; i++ {
		h.advance(app.CreationInterval)
		response := addKudos(recipients[i-1], fmt.Sprintf("Kudos %d", i))
		require.Equal(t, http.StatusSeeOther, response.Code, "create kudos %d: %d %s", i, response.Code, response.Body.String())
		assertNoEditTokenCookie(t, response)
	}
	h.advance(app.CreationInterval)
	limited = addKudos(eve.ID, "Kudos over personal limit")
	require.Equal(t, http.StatusConflict, limited.Code, "kudos limit = %d, draft not preserved: %s", limited.Code, limited.Body.String())
	require.Contains(t, limited.Body.String(), "Kudos over personal limit", "kudos limit = %d, draft not preserved: %s", limited.Code, limited.Body.String())
	require.NoError(t, h.db.QueryRowContext(context.Background(), `SELECT used FROM entry_quota WHERE retro_id=? AND owner_key=? AND column_id=?`, retroID, ownerKey, kudosColumn).Scan(&used))
	require.Equal(t, app.MaxKudosPerMember, used, "kudos quota")
	ownedKudosLimitBoard := serve(t, h.handler, http.MethodGet, path, "", []*http.Cookie{participant})
	assert.Contains(t, ownedKudosLimitBoard.Body.String(), `id="kudos-entry"`, "kudos destination should remain focusable after the participant quota is exhausted")
	assert.Contains(t, ownedKudosLimitBoard.Body.String(), `class="limit-note"`, "kudos destination should remain focusable after the participant quota is exhausted")
	for _, message := range []string{"Kudos 1", "Kudos 2", "Kudos 3"} {
		assert.Contains(t, ownedKudosLimitBoard.Body.String(), message, "owner tags should keep own kudos visible after restart; missing %q", message)
	}

	cardCount := app.MaxCardsPerRetro
	for i := app.MaxCardsPerMemberPerColumn; i < cardCount; i++ {
		if _, err := h.db.ExecContext(context.Background(), `INSERT INTO cards (id, retro_id, column_id, body) VALUES (?, ?, ?, ?)`, domain.NewID(), retroID, cardColumn, "capacity fixture"); err != nil {
			require.NoError(t, err)
		}
	}
	h.advance(app.CreationInterval)
	limited = addCard("Card over retro limit")
	require.Equal(t, http.StatusConflict, limited.Code, "retro card capacity = %d, draft not preserved: %s", limited.Code, limited.Body.String())
	require.Contains(t, limited.Body.String(), "Card over retro limit", "retro card capacity = %d, draft not preserved: %s", limited.Code, limited.Body.String())
	for i := app.MaxKudosPerMember; i < app.MaxKudosPerRetro; i++ {
		if _, err := h.db.ExecContext(context.Background(), `INSERT INTO kudos (id, team_id, retro_id, column_id, recipient_member_id, message) VALUES (?, ?, ?, ?, ?, ?)`, domain.NewID(), h.team.ID, retroID, kudosColumn, bob.ID, "capacity fixture"); err != nil {
			require.NoError(t, err)
		}
	}
	h.advance(app.CreationInterval)
	limited = addKudos(eve.ID, "Kudos over retro limit")
	require.Equal(t, http.StatusConflict, limited.Code, "retro kudos capacity = %d, draft not preserved: %s", limited.Code, limited.Body.String())
	require.Contains(t, limited.Body.String(), "Kudos over retro limit", "retro kudos capacity = %d, draft not preserved: %s", limited.Code, limited.Body.String())
}

func TestAnonymousKudosCollectionEditingRevealAndSummary(t *testing.T) {
	t.Parallel()
	h := newHarness(t, &fakeMailer{})
	bob, err := h.teams.AddMember(context.Background(), h.team.ID, "Bob Example", "bob@example.com")
	if err != nil {
		require.NoError(t, err)
	}
	carol, err := h.teams.AddMember(context.Background(), h.team.ID, "Carol Example", "carol@example.com")
	if err != nil {
		require.NoError(t, err)
	}
	dave, operationErr := h.teams.AddMember(context.Background(), h.team.ID, "Dave Example", "dave@example.com")
	if operationErr != nil {
		require.NoError(t, operationErr)
	}
	otherTeam := createTeam(t, h.teams, "Other Team")
	otherMember, err := h.teams.AddMember(context.Background(), otherTeam.ID, "Other Person", "other@example.com")
	if err != nil {
		require.NoError(t, err)
	}
	admin := loginAdmin(t, h.handler, h.password)
	created := serve(t, h.handler, http.MethodPost, "/retrospectives", url.Values{"csrf": {csrfFrom(t, h.handler, admin)}, "title": {"Kudos retro"}, "facilitator_member_id": {string(h.member.ID)}}.Encode(), []*http.Cookie{admin})
	require.Equal(t, http.StatusSeeOther, created.Code, "create retro: %d %s", created.Code, created.Body.String())
	retroID := strings.TrimPrefix(created.Header().Get("Location"), "/retrospectives/")
	path := "/retrospectives/" + retroID
	var kudosColumn string
	if operationErr := h.db.QueryRowContext(context.Background(), `SELECT id FROM retro_columns WHERE retro_id=? AND kind='kudos'`, retroID).Scan(&kudosColumn); operationErr != nil {
		require.NoError(t, operationErr)
	}
	aliceCookie, aliceCSRF := participantSession(t, &h, h.team.ID, h.member.ID)
	bobCookie, bobCSRF := participantSession(t, &h, h.team.ID, bob.ID)
	carolCookie, carolCSRF := participantSession(t, &h, h.team.ID, carol.ID)
	emptyBoard := serve(t, h.handler, http.MethodGet, path, "", []*http.Cookie{aliceCookie})
	recipientOptions := regexp.MustCompile(`<option\s+value="([^"]+)"`).FindAllStringSubmatch(emptyBoard.Body.String(), -1)
	require.Len(t, recipientOptions, 4, "one option for each active member except the sender")
	optionValues := make(map[string]bool, len(recipientOptions))
	for _, option := range recipientOptions {
		optionValues[option[1]] = true
	}
	assert.False(t, optionValues[string(h.member.ID)], "the sender must not be a kudos recipient option")
	assert.True(t, optionValues[string(bob.ID)])
	assert.True(t, optionValues[string(carol.ID)])
	assert.True(t, optionValues[string(dave.ID)])
	for _, expected := range []string{
		`id="kudos-entry" class="recipient-select-control"`,
		`<label for="kudos-entry-select">Кому</label>`,
		`value="" disabled selected>Выберите, кого отметить</option>`,
		`name="recipient_member_id"`,
		`<label for="kudos-message">За что</label>`,
		`rows="3"`,
		`type="submit"`,
		`aria-label="Отправить kudos"`,
		`<small class="service-note">Можно ещё 3</small>`,
	} {
		assert.Contains(t, emptyBoard.Body.String(), expected, "empty kudos form is missing %q", expected)
	}
	postKudos := func(cookie *http.Cookie, csrf string, recipient domain.ID, message string) *httptest.ResponseRecorder {
		return serve(t, h.handler, http.MethodPost, path+"/kudos", url.Values{"csrf": {csrf}, "column_id": {kudosColumn}, "recipient_member_id": {string(recipient)}, "message": {message}}.Encode(), []*http.Cookie{cookie})
	}
	response := postKudos(aliceCookie, aliceCSRF, otherMember.ID, "Другой команде")
	require.Equal(t, http.StatusNotFound, response.Code, "cross-team recipient")
	cardInKudos := url.Values{"csrf": {aliceCSRF}, "column_id": {kudosColumn}, "body": {"card in kudos"}}
	response = serve(t, h.handler, http.MethodPost, path+"/cards", cardInKudos.Encode(), []*http.Cookie{aliceCookie})
	require.Equal(t, http.StatusNotFound, response.Code, "card in kudos column")
	first := postKudos(aliceCookie, aliceCSRF, bob.ID, "Спасибо за помощь с релизом")
	require.Equal(t, http.StatusSeeOther, first.Code, "create kudos: %d %s", first.Code, first.Body.String())
	require.True(t, strings.HasSuffix(first.Header().Get("Location"), "#tab-kudos"), "create kudos Location = %q, want kudos tab", first.Header().Get("Location"))
	assertNoEditTokenCookie(t, first)
	var firstKudosID string
	if operationErr := h.db.QueryRowContext(context.Background(), `SELECT id FROM kudos WHERE retro_id=? AND message=?`, retroID, "Спасибо за помощь с релизом").Scan(&firstKudosID); operationErr != nil {
		require.NoError(t, operationErr)
	}
	currentRecipientEdit := serve(t, h.handler, http.MethodPost, path+"/kudos/edit", url.Values{"csrf": {aliceCSRF}, "entry_id": {firstKudosID}}.Encode(), []*http.Cookie{aliceCookie})
	currentRecipientOption := regexp.MustCompile(`<option[^>]*value="` + string(bob.ID) + `"[^>]*>`).FindString(currentRecipientEdit.Body.String())
	require.NotEmpty(t, currentRecipientOption, "current kudos recipient should remain enabled and selected: %q", currentRecipientOption)
	require.NotContains(t, currentRecipientOption, "disabled", "current kudos recipient should remain enabled and selected: %q", currentRecipientOption)
	require.Contains(t, currentRecipientOption, "selected", "current kudos recipient should remain enabled and selected: %q", currentRecipientOption)
	emptyKudosEdit := serve(t, h.handler, http.MethodPost, path+"/kudos/update", url.Values{
		"csrf": {aliceCSRF}, "entry_id": {firstKudosID}, "recipient_member_id": {string(bob.ID)}, "message": {"  \n  "},
	}.Encode(), []*http.Cookie{aliceCookie})
	require.Equal(t, http.StatusBadRequest, emptyKudosEdit.Code, "empty kudos edit should rerender with its tab selected and field error: %d %s", emptyKudosEdit.Code, emptyKudosEdit.Body.String())
	require.True(t, boardTabSelected(emptyKudosEdit.Body.String(), "kudos"), "empty kudos edit should rerender with its tab selected and field error: %d %s", emptyKudosEdit.Code, emptyKudosEdit.Body.String())
	require.Contains(t, emptyKudosEdit.Body.String(), `class="owned-entry-error"`, "empty kudos edit should rerender with its tab selected and field error: %d %s", emptyKudosEdit.Code, emptyKudosEdit.Body.String())
	tooSoon := postKudos(aliceCookie, aliceCSRF, bob.ID, "Черновик при ограничении частоты")
	require.Equal(t, http.StatusTooManyRequests, tooSoon.Code, "rapid kudos submission = %d, draft not preserved: %s", tooSoon.Code, tooSoon.Body.String())
	require.Contains(t, tooSoon.Body.String(), "Черновик при ограничении частоты", "rapid kudos submission = %d, draft not preserved: %s", tooSoon.Code, tooSoon.Body.String())
	h.advance(app.CreationInterval)
	duplicate := serve(t, h.handler, http.MethodPost, path+"/kudos", url.Values{
		"csrf": {aliceCSRF}, "column_id": {kudosColumn}, "recipient_member_id": {string(bob.ID)}, "message": {"Повторный kudos тому же человеку"},
	}.Encode(), []*http.Cookie{aliceCookie})
	require.Equal(t, http.StatusConflict, duplicate.Code, "duplicate recipient response = %d, draft or message lost: %s", duplicate.Code, duplicate.Body.String())
	require.Contains(t, duplicate.Body.String(), "уже отправили kudos этому участнику", "duplicate recipient response = %d, draft or message lost: %s", duplicate.Code, duplicate.Body.String())
	require.Contains(t, duplicate.Body.String(), "Повторный kudos тому же человеку", "duplicate recipient response = %d, draft or message lost: %s", duplicate.Code, duplicate.Body.String())
	duplicateRecipientOption := regexp.MustCompile(`<option[^>]*value="` + string(bob.ID) + `"[^>]*>[^<]*</option>`).FindString(duplicate.Body.String())
	require.Contains(t, duplicateRecipientOption, `disabled`, "already noted recipient was not disabled with an explanation: %q", duplicateRecipientOption)
	require.Contains(t, duplicateRecipientOption, `уже отмечен`, "already noted recipient was not disabled with an explanation: %q", duplicateRecipientOption)
	var aliceKudosID, storedOwnerTag string
	if shadowErr767 := h.db.QueryRowContext(context.Background(), `SELECT id, owner_tag FROM kudos WHERE retro_id=? AND message=?`, retroID, "Спасибо за помощь с релизом").Scan(&aliceKudosID, &storedOwnerTag); shadowErr767 != nil {
		require.NoError(t, shadowErr767)
	}
	require.Equal(t, ownerTagForTest(t, &h, retroID, h.member.ID, domain.ID(aliceKudosID)), storedOwnerTag, "kudos owner tag does not match the HMAC over retro, member, and entry IDs")
	var columns []string
	func() {
		rows, queryErr := h.db.QueryContext(context.Background(), `SELECT * FROM kudos WHERE id=?`, aliceKudosID)
		require.NoError(t, queryErr)
		defer rows.Close()
		var columnsErr error
		columns, columnsErr = rows.Columns()
		require.NoError(t, columnsErr)
		values := make([]any, len(columns))
		dest := make([]any, len(columns))
		for i := range values {
			dest[i] = &values[i]
		}
		require.True(t, rows.Next(), "created kudos row missing")
		require.NoError(t, rows.Scan(dest...))
		for i, value := range values {
			assert.NotEqual(t, string(h.member.ID), value, "sender ID is persisted in column %s", columns[i])
		}
		require.NoError(t, rows.Err())
	}()
	for _, column := range columns {
		require.NotEqual(t, "sender_member_id", column, "kudos schema contains sender column")
		require.NotEqual(t, "author_member_id", column, "kudos schema contains sender column")
	}
	second := postKudos(bobCookie, bobCSRF, h.member.ID, "Спасибо за поддержку")
	third := postKudos(carolCookie, carolCSRF, bob.ID, "Спасибо за ревью")
	require.Equal(t, http.StatusSeeOther, second.Code, "other participant kudos responses = %d, %d", second.Code, third.Code)
	require.Equal(t, http.StatusSeeOther, third.Code, "other participant kudos responses = %d, %d", second.Code, third.Code)
	var pairColumns *sql.Rows
	pairColumns, err = h.db.QueryContext(context.Background(), `PRAGMA table_info(kudos_pair)`)
	require.NoError(t, err)
	defer pairColumns.Close()
	for pairColumns.Next() {
		var cid, notNull, primaryKey int
		var name, dataType string
		var defaultValue sql.NullString
		if shadowErr816 := pairColumns.Scan(&cid, &name, &dataType, &notNull, &defaultValue, &primaryKey); shadowErr816 != nil {
			require.NoError(t, shadowErr816)
		}
		require.NotContains(t, strings.ToLower(name), "member", "kudos_pair contains identity column %q", name)
		require.NotEqual(t, "sender_id", name, "kudos_pair contains identity column %q", name)
		require.NotEqual(t, "recipient_id", name, "kudos_pair contains identity column %q", name)
	}
	require.NoError(t, pairColumns.Err())
	var pairCount, distinctPairCount int
	if shadowErr828 := h.db.QueryRowContext(context.Background(), `SELECT count(*), count(DISTINCT pair_key) FROM kudos_pair WHERE retro_id=?`, retroID).Scan(&pairCount, &distinctPairCount); shadowErr828 != nil {
		require.NoError(t, shadowErr828)
	}
	require.Equal(t, 3, pairCount, "kudos pair count=%d, distinct keys=%d; want three unique sender-recipient pairs", pairCount, distinctPairCount)
	require.Equal(t, 3, distinctPairCount, "kudos pair count=%d, distinct keys=%d; want three unique sender-recipient pairs", pairCount, distinctPairCount)
	keyRows, err := h.db.QueryContext(context.Background(), `SELECT pair_key FROM kudos_pair WHERE retro_id=?`, retroID)
	require.NoError(t, err)
	defer keyRows.Close()
	var pairKeys []string
	for keyRows.Next() {
		var pairKey string
		if shadowErr841 := keyRows.Scan(&pairKey); shadowErr841 != nil {
			require.NoError(t, shadowErr841)
		}
		pairKeys = append(pairKeys, pairKey)
	}
	require.NoError(t, keyRows.Err())
	expectedPairKeys := []string{
		kudosPairKey(t, &h, retroID, h.member.ID, bob.ID),
		kudosPairKey(t, &h, retroID, bob.ID, h.member.ID),
		kudosPairKey(t, &h, retroID, carol.ID, bob.ID),
	}
	for _, expected := range expectedPairKeys {
		assert.Contains(t, pairKeys, expected, "kudos_pair does not contain expected HMAC key")
	}
	assertNoEditTokenCookie(t, second)
	blind := serve(t, h.handler, http.MethodGet, path, "", []*http.Cookie{bobCookie})
	fragment := serve(t, h.handler, http.MethodGet, path+"/fragment", "", []*http.Cookie{bobCookie})
	adminBoard := serve(t, h.handler, http.MethodGet, path, "", []*http.Cookie{admin})
	require.Contains(t, adminBoard.Body.String(), `id="kudos-entry"`, "administrator should receive the regular participant kudos form")
	require.Contains(t, adminBoard.Body.String(), "Написали 3 из 5", "phase panel should count distinct quota owner keys and active team members")
	recipientSelects := regexp.MustCompile(`(?s)<select[^>]*name="recipient_member_id".*?</select>`).FindAllString(blind.Body.String(), -1)
	require.NotEmpty(t, recipientSelects, "kudos recipient selects include the sender or expose email: %q", recipientSelects)
	require.NotContains(t, strings.Join(recipientSelects, ""), `value="`+string(bob.ID)+`"`, "kudos recipient selects include the sender or expose email: %q", recipientSelects)
	require.NotContains(t, strings.Join(recipientSelects, ""), "bob@example.com", "kudos recipient selects include the sender or expose email: %q", recipientSelects)
	require.NotContains(t, blind.Body.String(), "Спасибо за помощь с релизом", "another participant's kudos message leaked during collection")
	require.NotContains(t, blind.Body.String(), "Спасибо за ревью", "another participant's kudos message leaked during collection")
	require.NotContains(t, fragment.Body.String(), "Спасибо за помощь с релизом", "kudos message leaked in the shared board fragment during collection")
	require.NotContains(t, fragment.Body.String(), "Спасибо за поддержку", "kudos message leaked in the shared board fragment during collection")
	require.NotContains(t, fragment.Body.String(), "Спасибо за ревью", "kudos message leaked in the shared board fragment during collection")
	updatedFragment := serve(t, h.handler, http.MethodGet, path+"/fragment", "", []*http.Cookie{bobCookie})
	require.True(t, hasBoardColumnCount(blind.Body.String(), domain.ID(kudosColumn), 1), "collection tab should count only Bob's kudos")
	require.True(t, hasBoardColumnCount(updatedFragment.Body.String(), domain.ID(kudosColumn), 1), "collection fragment should count only Bob's kudos")
	require.NotContains(t, blind.Body.String(), `class="board-count"`, "collection views must show the bare kudos count in the column heading and SSE fragment")
	require.Contains(t, blind.Body.String(), "Отправить kudos", "participant board lacks the focusable kudos form")
	require.Contains(t, blind.Body.String(), `id="kudos-entry"`, "participant board lacks the focusable kudos form")
	ownKudosBoard := serve(t, h.handler, http.MethodGet, path, "", []*http.Cookie{aliceCookie})
	require.Contains(t, ownKudosBoard.Body.String(), "Спасибо за помощь с релизом", "author cannot see own kudos during collection")
	assert.Contains(t, ownKudosBoard.Body.String(), `class="owned-kudos-recipient"`, "owned kudos should show the recipient beside its compact actions")
	assert.NotContains(t, ownKudosBoard.Body.String(), `class="owned-recipient-title"`, "owned kudos should show the recipient beside its compact actions")
	assert.Contains(t, ownKudosBoard.Body.String(), `aria-label="Изменить kudos"`, "owned kudos should show the recipient beside its compact actions")
	assert.Contains(t, ownKudosBoard.Body.String(), `aria-label="Удалить kudos"`, "owned kudos should show the recipient beside its compact actions")
	editForm := url.Values{"csrf": {aliceCSRF}, "entry_id": {firstKudosID}, "recipient_member_id": {string(carol.ID)}, "message": {"Спасибо за архитектуру"}}
	response = serve(t, h.handler, http.MethodPost, path+"/kudos/update", editForm.Encode(), []*http.Cookie{aliceCookie})
	require.Equal(t, http.StatusSeeOther, response.Code, "edit own kudos: %s", response.Body.String())
	assert.True(t, strings.HasSuffix(response.Header().Get("Location"), "#tab-kudos"))
	foreignEditForm := url.Values{"csrf": {bobCSRF}, "entry_id": {firstKudosID}, "recipient_member_id": {string(carol.ID)}, "message": {"Unauthorized"}}
	response = serve(t, h.handler, http.MethodPost, path+"/kudos/update", foreignEditForm.Encode(), []*http.Cookie{bobCookie})
	require.Equal(t, http.StatusNotFound, response.Code, "edit with another participant session")
	// Добавить и удалить ещё один собственный kudos.
	h.advance(app.CreationInterval)
	extra := postKudos(aliceCookie, aliceCSRF, bob.ID, "Удалить эту запись")
	assertNoEditTokenCookie(t, extra)
	var extraID string
	if shadowErr897 := h.db.QueryRowContext(context.Background(), `SELECT id FROM kudos WHERE message='Удалить эту запись'`).Scan(&extraID); shadowErr897 != nil {
		require.NoError(t, shadowErr897)
	}
	duplicateEdit := url.Values{"csrf": {aliceCSRF}, "entry_id": {extraID}, "recipient_member_id": {string(carol.ID)}, "message": {"Черновик изменения получателя"}}
	conflictEdit := serve(t, h.handler, http.MethodPost, path+"/kudos/update", duplicateEdit.Encode(), []*http.Cookie{aliceCookie})
	require.Equal(t, http.StatusConflict, conflictEdit.Code, "edit to already noted recipient = %d, draft or message lost: %s", conflictEdit.Code, conflictEdit.Body.String())
	require.Contains(t, conflictEdit.Body.String(), "Черновик изменения получателя", "edit to already noted recipient = %d, draft or message lost: %s", conflictEdit.Code, conflictEdit.Body.String())
	require.Contains(t, conflictEdit.Body.String(), "уже отправили kudos этому участнику", "edit to already noted recipient = %d, draft or message lost: %s", conflictEdit.Code, conflictEdit.Body.String())
	require.Contains(t, conflictEdit.Body.String(), `class="owned-entry-edit"`, "conflicting kudos edit draft was not rendered in the selected kudos tab")
	require.Contains(t, conflictEdit.Body.String(), `class="owned-entry-edit-actions"`, "kudos edit should use compact icon actions")
	require.Contains(t, conflictEdit.Body.String(), `aria-label="Сохранить"`, "kudos edit should have an accessible save action")
	require.Contains(t, conflictEdit.Body.String(), `aria-label="Отмена"`, "kudos edit should have an accessible cancel action")
	require.True(t, boardTabSelected(conflictEdit.Body.String(), "kudos"), "conflicting kudos edit draft was not rendered in the selected kudos tab")
	foreignDelete := serveWithHeaders(t, h.handler, http.MethodPost, path+"/kudos/delete", url.Values{"csrf": {bobCSRF}, "entry_id": {extraID}}.Encode(), []*http.Cookie{bobCookie}, http.Header{"HX-Request": {"true"}})
	require.Equal(t, http.StatusNotFound, foreignDelete.Code, "delete with foreign participant session status %d", foreignDelete.Code)
	require.Equal(t, "true", foreignDelete.Header().Get("HX-Refresh"), "delete with foreign participant session status %d", foreignDelete.Code)
	boardAfterDeleteError := serve(t, h.handler, http.MethodGet, path, "", append([]*http.Cookie{bobCookie}, foreignDelete.Result().Cookies()...))
	require.Contains(t, boardAfterDeleteError.Body.String(), "Не удалось удалить запись: она уже недоступна.", "board did not show a message after an htmx delete error")
	deleted := serveWithHeaders(t, h.handler, http.MethodPost, path+"/kudos/delete", url.Values{"csrf": {aliceCSRF}, "entry_id": {extraID}}.Encode(), []*http.Cookie{aliceCookie}, http.Header{"HX-Request": {"true"}})
	require.Equal(t, http.StatusNoContent, deleted.Code)
	require.Equal(t, "true", deleted.Header().Get("HX-Refresh"))
	require.Empty(t, deleted.Header().Get("HX-Redirect"))
	h.advance(app.CreationInterval)
	finalKudos := postKudos(aliceCookie, aliceCSRF, bob.ID, "Ещё спасибо Бобу")
	require.Equal(t, http.StatusSeeOther, finalKudos.Code, "create final kudos: %d", finalKudos.Code)
	assertNoEditTokenCookie(t, finalKudos)
	response = postKudos(aliceCookie, aliceCSRF, h.member.ID, "Самому себе")
	require.Equal(t, http.StatusBadRequest, response.Code, "self kudos is invalid form data")
	if shadowErr929 := h.teams.ArchiveMember(context.Background(), h.team.ID, carol.ID); shadowErr929 != nil {
		require.NoError(t, shadowErr929)
	}
	h.advance(app.CreationInterval)
	response = postKudos(aliceCookie, aliceCSRF, carol.ID, "Архивированному")
	require.Equal(t, http.StatusNotFound, response.Code, "archived recipient")
	var regularColumn string
	if shadowErr937 := h.db.QueryRowContext(context.Background(), `SELECT id FROM retro_columns WHERE retro_id=? AND kind='regular' LIMIT 1`, retroID).Scan(&regularColumn); shadowErr937 != nil {
		require.NoError(t, shadowErr937)
	}
	wrongColumn := url.Values{"csrf": {aliceCSRF}, "column_id": {regularColumn}, "recipient_member_id": {string(bob.ID)}, "message": {"Неправильная колонка"}}
	response = serve(t, h.handler, http.MethodPost, path+"/kudos", wrongColumn.Encode(), []*http.Cookie{aliceCookie})
	require.Equal(t, http.StatusNotFound, response.Code, "kudos in regular column")
	reveal := serve(t, h.handler, http.MethodPost, "/retrospectives/"+retroID+"/reveal", url.Values{"csrf": {aliceCSRF}}.Encode(), []*http.Cookie{aliceCookie})
	require.Equal(t, http.StatusSeeOther, reveal.Code, "reveal response %d: %s", reveal.Code, reveal.Body.String())
	assertNoEditTokenCookie(t, reveal)
	for _, query := range []string{
		`SELECT count(*) FROM cards WHERE retro_id=? AND owner_tag IS NOT NULL`,
		`SELECT count(*) FROM kudos WHERE retro_id=? AND owner_tag IS NOT NULL`,
		`SELECT count(*) FROM entry_quota WHERE retro_id=?`,
		`SELECT count(*) FROM kudos_pair WHERE retro_id=?`,
	} {
		var remaining int
		if shadowErr956 := h.db.QueryRowContext(context.Background(), query, retroID).Scan(&remaining); shadowErr956 != nil {
			require.NoError(t, shadowErr956)
		}
		assert.Equal(t, 0, remaining, "reveal left %d private token or quota rows for query %q", remaining, query)
	}
	late := postKudos(aliceCookie, aliceCSRF, bob.ID, "После раскрытия")
	require.Equal(t, http.StatusNotFound, late.Code, "kudos after reveal")
	if shadowErr966 := h.teams.ArchiveMember(context.Background(), h.team.ID, bob.ID); shadowErr966 != nil {
		require.NoError(t, shadowErr966)
	}
	visible := serve(t, h.handler, http.MethodGet, path, "", []*http.Cookie{aliceCookie})
	require.True(t, hasBoardColumnCount(visible.Body.String(), domain.ID(kudosColumn), 4), "revealed kudos column heading should include the bare total count")
	require.NotContains(t, visible.Body.String(), `class="board-count"`, "revealed kudos column heading should include the bare total count")
	groupMatches := regexp.MustCompile(`(?s)<article class="kudos-recipient">.*?<h3>(.*?)</h3>.*?<span class="recipient-kudos-count"[^>]*>(.*?)</span>.*?<ul class="kudos-messages">(.*?)</ul>.*?</article>`).FindAllStringSubmatch(visible.Body.String(), -1)
	require.Len(t, groupMatches, 3, "revealed board should have one grouped card per recipient with kudos: %s", visible.Body.String())
	require.Contains(t, visible.Body.String(), `class="kudos-message-marker"`, "kudos messages should use the decorative star marker")
	require.Contains(t, visible.Body.String(), `aria-hidden="true"`, "decorative kudos star should be hidden from screen readers")
	kudosMessageTexts := regexp.MustCompile(`(?s)<span class="kudos-message-text">(.*?)</span>`).FindAllStringSubmatch(visible.Body.String(), -1)
	require.NotEmpty(t, kudosMessageTexts)
	for _, match := range kudosMessageTexts {
		assert.Equal(t, match[1], strings.TrimSpace(match[1]), "kudos text must not contain template whitespace at its edges")
	}
	assert.Contains(t, visible.Body.String(), `class="privacy-nav-link"`)
	assert.NotContains(t, visible.Body.String(), `<footer`)
	wantCounts := map[string]string{"Alice": "1 kudos", "Bob Example": "2 kudos", "Carol Example": "1 kudos"}
	gotNames := make([]string, 0, len(groupMatches))
	groupMessages := make(map[string]string, len(groupMatches))
	for _, group := range groupMatches {
		name, count, messages := group[1], group[2], group[3]
		assert.NotEqual(t, "Dave Example", name, "members without kudos should not have recipient cards")
		gotNames = append(gotNames, name)
		groupMessages[name] = messages
		assert.Equal(t, count, wantCounts[name], "recipient %q count label = %q, want %q", name, count, wantCounts[name])
	}
	require.Contains(t, groupMessages["Bob Example"], "Спасибо за ревью", "kudos texts were not grouped under the correct recipients: %#v", groupMatches)
	require.Contains(t, groupMessages["Bob Example"], "Ещё спасибо Бобу", "kudos texts were not grouped under the correct recipients: %#v", groupMatches)
	require.Contains(t, groupMessages["Carol Example"], "Спасибо за архитектуру", "kudos texts were not grouped under the correct recipients: %#v", groupMatches)
	require.Contains(t, groupMessages["Alice"], "Спасибо за поддержку", "kudos texts were not grouped under the correct recipients: %#v", groupMatches)
	rows, err := h.db.QueryContext(context.Background(), `SELECT m.display_name FROM kudos k JOIN team_members m ON m.id=k.recipient_member_id WHERE k.retro_id=? GROUP BY k.recipient_member_id,m.display_name ORDER BY min(k.position),m.display_name`, retroID)
	require.NoError(t, err)
	defer rows.Close()
	var persistedRecipientOrder []string
	for rows.Next() {
		var name string
		if err := rows.Scan(&name); err != nil {
			require.NoError(t, err)
		}
		persistedRecipientOrder = append(persistedRecipientOrder, name)
	}
	require.NoError(t, rows.Err())
	require.Equal(t, strings.Join(persistedRecipientOrder, ","), strings.Join(gotNames, ","), "recipient card order %v differs from order persisted by first kudos position %v", gotNames, persistedRecipientOrder)
	repeated := serve(t, h.handler, http.MethodGet, path, "", []*http.Cookie{aliceCookie})
	repeatedGroups := regexp.MustCompile(`(?s)<article class="kudos-recipient">.*?<h3>(.*?)</h3>`).FindAllStringSubmatch(repeated.Body.String(), -1)
	repeatedNames := make([]string, 0, len(repeatedGroups))
	for _, group := range repeatedGroups {
		repeatedNames = append(repeatedNames, group[1])
	}
	require.Equal(t, strings.Join(gotNames, ","), strings.Join(repeatedNames, ","), "recipient card order changed between requests: first %v, repeated %v", gotNames, repeatedNames)
	require.Contains(t, visible.Body.String(), "Carol Example", "archived kudos recipient disappeared from revealed history")
	var orderBefore, orderAfter string
	if err := h.db.QueryRowContext(context.Background(), `SELECT group_concat(id, ',') FROM (SELECT id FROM kudos WHERE retro_id=? ORDER BY position,id)`, retroID).Scan(&orderBefore); err != nil {
		require.NoError(t, err)
	}
	_ = serve(t, h.handler, http.MethodGet, path, "", []*http.Cookie{aliceCookie})
	if err := h.db.QueryRowContext(context.Background(), `SELECT group_concat(id, ',') FROM (SELECT id FROM kudos WHERE retro_id=? ORDER BY position,id)`, retroID).Scan(&orderAfter); err != nil {
		require.NoError(t, err)
	}
	require.Equal(t, orderAfter, orderBefore, "kudos reveal order changed: %q != %q", orderBefore, orderAfter)
	var positioned int
	require.NoError(t, h.db.QueryRowContext(context.Background(), `SELECT count(*) FROM kudos WHERE retro_id=? AND position IS NOT NULL`, retroID).Scan(&positioned))
	require.Equal(t, 4, positioned, "revealed kudos positions count")
}

func TestParticipantKudosActionUsesCurrentCollectingRetroCard(t *testing.T) {
	t.Parallel()
	h := newHarness(t, &fakeMailer{})
	if _, err := h.teams.AddMember(context.Background(), h.team.ID, "Bob Example", "bob@example.com"); err != nil {
		require.NoError(t, err)
	}
	participant, _ := participantSession(t, &h, h.team.ID, h.member.ID)
	noRetro := serve(t, h.handler, http.MethodGet, "/team", "", []*http.Cookie{participant})
	require.NotContains(t, noRetro.Body.String(), `class="current-retro"`, "participant without a collecting retro should not see a current-retro card or kudos action")
	require.NotContains(t, noRetro.Body.String(), "Отправить kudos", "participant without a collecting retro should not see a current-retro card or kudos action")
	admin := loginAdmin(t, h.handler, h.password)
	create := func(title string) string {
		response := serve(t, h.handler, http.MethodPost, "/retrospectives", url.Values{"csrf": {csrfFrom(t, h.handler, admin)}, "title": {title}, "facilitator_member_id": {string(h.member.ID)}}.Encode(), []*http.Cookie{admin})
		require.Equal(t, http.StatusSeeOther, response.Code, "create %s: %d %s", title, response.Code, response.Body.String())
		return strings.TrimPrefix(response.Header().Get("Location"), "/retrospectives/")
	}
	older := create("Older")
	_, err := h.db.ExecContext(context.Background(), `UPDATE retrospectives SET phase='results', votes_per_column=3 WHERE id=?`, older)
	require.NoError(t, err)
	newer := create("Newer")
	if _, err := h.db.ExecContext(context.Background(), `UPDATE retrospectives SET created_at='2026-01-01T00:00:00Z' WHERE id=?`, older); err != nil {
		require.NoError(t, err)
	}
	if _, err := h.db.ExecContext(context.Background(), `UPDATE retrospectives SET created_at='2026-02-01T00:00:00Z' WHERE id=?`, newer); err != nil {
		require.NoError(t, err)
	}
	if _, err := h.db.ExecContext(context.Background(), `UPDATE retrospectives SET phase='voting', votes_per_column=3 WHERE id=?`, newer); err != nil {
		require.NoError(t, err)
	}
	page := serve(t, h.handler, http.MethodGet, "/team", "", []*http.Cookie{participant})
	require.Contains(t, page.Body.String(), "href=\"/retrospectives/"+newer+"\"", "latest non-results retro should be current even while voting")
	require.NotContains(t, page.Body.String(), "Отправить kudos", "kudos action is only shown during collection")
	if _, err := h.db.ExecContext(context.Background(), `UPDATE retrospectives SET phase='results', votes_per_column=3 WHERE id=?`, newer); err != nil {
		require.NoError(t, err)
	}
	page = serve(t, h.handler, http.MethodGet, "/team", "", []*http.Cookie{participant})
	require.NotContains(t, page.Body.String(), `class="current-retro"`, "all-results teams have no current retro")
	require.Contains(t, page.Body.String(), "Сейчас нет ретро в работе")
	require.NotContains(t, page.Body.String(), `class="current-retro-actions"`)
	adminPage := serve(t, h.handler, http.MethodGet, "/retrospectives", "", []*http.Cookie{admin})
	require.Contains(t, adminPage.Body.String(), "Начать новое ретро", "administrator should be offered creation when no retro is active")
}

func TestRetroBoardAndSSERequireTeamSession(t *testing.T) {
	t.Parallel()
	h := newHarness(t, &fakeMailer{})
	adminCookie := loginAdmin(t, h.handler, h.password)
	create := url.Values{"csrf": {csrfFrom(t, h.handler, adminCookie)}, "title": {"Access"}, "facilitator_member_id": {string(h.member.ID)}}
	response := serve(t, h.handler, http.MethodPost, "/retrospectives", create.Encode(), []*http.Cookie{adminCookie})
	require.Equal(t, http.StatusSeeOther, response.Code, "create retrospective response = %d", response.Code)
	retroID := strings.TrimPrefix(response.Header().Get("Location"), "/retrospectives/")
	board := serve(t, h.handler, http.MethodGet, "/retrospectives/"+retroID, "", nil)
	assert.Equal(t, http.StatusSeeOther, board.Code, "board without session")
	stream := serve(t, h.handler, http.MethodGet, "/retrospectives/"+retroID+"/events", "", nil)
	assert.Equal(t, http.StatusUnauthorized, stream.Code, "SSE without session")
	otherTeam := createTeam(t, h.teams, "Other Team")
	otherMember, err := h.teams.AddMember(context.Background(), otherTeam.ID, "Other", "other@example.com")
	require.NoError(t, err, "create other member")
	otherCookie, _ := participantSession(t, &h, otherTeam.ID, otherMember.ID)
	board = serve(t, h.handler, http.MethodGet, "/retrospectives/"+retroID, "", []*http.Cookie{otherCookie})
	assert.Equal(t, http.StatusNotFound, board.Code, "board from another team")
	stream = serve(t, h.handler, http.MethodGet, "/retrospectives/"+retroID+"/events", "", []*http.Cookie{otherCookie})
	assert.Equal(t, http.StatusNotFound, stream.Code, "SSE from another team")
}

func TestSSEPublishesGenericBoardChange(t *testing.T) {
	t.Parallel()
	h := newHarness(t, &fakeMailer{})
	recipient, err := h.teams.AddMember(context.Background(), h.team.ID, "Recipient", "recipient@example.com")
	if err != nil {
		require.NoError(t, err)
	}
	adminCookie := loginAdmin(t, h.handler, h.password)
	create := url.Values{"csrf": {csrfFrom(t, h.handler, adminCookie)}, "title": {"Live"}, "facilitator_member_id": {string(h.member.ID)}}
	response := serve(t, h.handler, http.MethodPost, "/retrospectives", create.Encode(), []*http.Cookie{adminCookie})
	require.Equal(t, http.StatusSeeOther, response.Code, "create retrospective response = %d", response.Code)
	retroID := strings.TrimPrefix(response.Header().Get("Location"), "/retrospectives/")
	var kudosColumn string
	if operationErr := h.db.QueryRowContext(context.Background(), `SELECT id FROM retro_columns WHERE retro_id=? AND kind='kudos'`, retroID).Scan(&kudosColumn); operationErr != nil {
		require.NoError(t, operationErr)
	}
	participantCookie, _ := participantSession(t, &h, h.team.ID, h.member.ID)
	server := httptest.NewServer(h.handler)
	defer server.Close()
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, server.URL+"/retrospectives/"+retroID+"/events", http.NoBody)
	require.NoError(t, err, "create SSE request")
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
			if _, addErr := h.retros.AddKudos(context.Background(), app.PersonalKey{}, h.member.ID, domain.ID(retroID), domain.ID(kudosColumn), recipient.ID, "Скрытый текст SSE"); addErr != nil {
				eventRead <- eventResult{err: addErr}
				return
			}
			connected = nil
		default:
		}
		h.events.PublishBoardChanged(context.Background(), domain.ID(retroID))
		select {
		case result := <-eventRead:
			require.NoError(t, result.err, "read board event")
			require.Equal(t, http.StatusOK, result.status, "SSE response = %d, content type %q", result.status, result.contentType)
			require.Contains(t, result.contentType, "text/event-stream", "SSE response = %d, content type %q", result.status, result.contentType)
			require.Equal(t, "data: refresh", result.data, "SSE exposed kudos data: %q", result.data)
			require.NotContains(t, result.data, "Скрытый текст SSE", "SSE exposed kudos data: %q", result.data)
			require.NotContains(t, result.data, string(recipient.ID), "SSE exposed kudos data: %q", result.data)
			require.NotContains(t, result.data, "@example.com", "SSE exposed kudos data: %q", result.data)
			return
		case <-time.After(20 * time.Millisecond):
		case <-timer.C:
			require.FailNow(t, "SSE client did not receive board-change event")
		}
	}
}

func participantSession(t *testing.T, h *harness, teamID, memberID domain.ID) (cookie *http.Cookie, csrf string) {
	t.Helper()
	member, err := h.teams.ValidateMemberSession(context.Background(), teamID, memberID)
	require.NoError(t, err)
	password := h.credentials[memberID]
	if password == "" {
		password = "Password-Test-" + string(memberID[:8]) + "-2026!"
		require.NoError(t, h.passwordAuth.CreateActivation(context.Background(), &member, "http://example.test"))
		calls := h.setupMailer.snapshotCalls()
		activation := calls[len(calls)-1]
		_, err = h.passwordAuth.Activate(context.Background(), latestRequestID(t, calls), activation.Code, password)
		require.NoError(t, err)
		h.credentials[memberID] = password
	}
	cookie = loginPassword(t, h.handler, member.Email, password)
	teamPage := serve(t, h.handler, http.MethodGet, "/team", "", []*http.Cookie{cookie})
	require.Equal(t, http.StatusOK, teamPage.Code)
	match := regexp.MustCompile(`name="csrf-token" content="([^"]+)"`).FindStringSubmatch(teamPage.Body.String())
	require.Len(t, match, 2, "participant CSRF token is missing: %s", teamPage.Body.String())
	return cookie, match[1]
}
