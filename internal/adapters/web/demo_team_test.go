package web_test

import (
	"context"
	"database/sql"
	"fmt"
	"net/http"
	"testing"

	"github.com/fpawel/kudoretro/internal/adapters/sqlite"
	"github.com/fpawel/kudoretro/internal/app"
	"github.com/fpawel/kudoretro/internal/domain"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestDemoTeamSeedContainsPastAndVotingRetros(t *testing.T) {
	t.Parallel()
	h := newHarness(t, &fakeMailer{})
	retros := app.NewRetroService(
		sqlite.NewRetroRepository(h.db),
		h.teams,
		h.events,
		app.NewUnlimitedCreationLimiter(),
	)
	result, err := app.NewDemoTeamService(h.teams, app.NewAvatarService(h.teams, sqlite.NewTeamRepository(h.db)), retros).Create(
		context.Background(), "Seeded Demo", 10,
	)
	require.NoError(t, err, "create seeded demo team")
	require.Len(t, result.Members, 10)

	rows, err := h.db.QueryContext(context.Background(), `SELECT id, title, phase FROM retrospectives WHERE team_id=? ORDER BY title`, result.Team.ID)
	require.NoError(t, err)
	defer rows.Close()
	type retroState struct {
		id    string
		title string
		phase string
	}
	var seeded []retroState
	for rows.Next() {
		var retro retroState
		if operationErr := rows.Scan(&retro.id, &retro.title, &retro.phase); operationErr != nil {
			require.NoError(t, operationErr)
		}
		seeded = append(seeded, retro)
	}
	if operationErr := rows.Err(); operationErr != nil {
		require.NoError(t, operationErr)
	}
	require.Len(t, seeded, 5)
	assert.Equal(t, []string{"Спринт 1", "Спринт 2", "Спринт 3", "Спринт 4", "Спринт 5"}, []string{seeded[0].title, seeded[1].title, seeded[2].title, seeded[3].title, seeded[4].title})
	assert.Equal(t, []string{string(domain.PhaseGrouping), string(domain.PhaseGrouping), string(domain.PhaseCollect), string(domain.PhaseVoting), string(domain.PhaseDiscussion)}, []string{seeded[0].phase, seeded[1].phase, seeded[2].phase, seeded[3].phase, seeded[4].phase})
	var partialVotes, completedVoters, seededKeyChecks int
	require.NoError(t, h.db.QueryRowContext(context.Background(), "SELECT count(*) FROM votes WHERE retro_id=?", seeded[3].id).Scan(&partialVotes))
	require.NoError(t, h.db.QueryRowContext(context.Background(), "SELECT count(*) FROM voting_done WHERE retro_id=?", seeded[3].id).Scan(&completedVoters))
	require.NoError(t, h.db.QueryRowContext(context.Background(), "SELECT count(*) FROM retro_member_keys WHERE retro_id=?", seeded[3].id).Scan(&seededKeyChecks))
	assert.Positive(t, partialVotes, "voting demo retro should contain partial votes")
	assert.Equal(t, 2, completedVoters, "voting demo retro should contain some completion marks")
	assert.Zero(t, seededKeyChecks, "seeded votes do not imply that members opened the voting board")
	var discussionVotes, missingCardTotals, missingThemeTotals int
	require.NoError(t, h.db.QueryRowContext(context.Background(), "SELECT count(*) FROM votes WHERE retro_id=?", seeded[4].id).Scan(&discussionVotes))
	require.NoError(t, h.db.QueryRowContext(context.Background(), "SELECT count(*) FROM cards WHERE retro_id=? AND vote_count IS NULL", seeded[4].id).Scan(&missingCardTotals))
	require.NoError(t, h.db.QueryRowContext(context.Background(), "SELECT count(*) FROM themes WHERE retro_id=? AND vote_count IS NULL", seeded[4].id).Scan(&missingThemeTotals))
	assert.Zero(t, discussionVotes, "discussion retro should remove source vote rows")
	assert.Zero(t, missingCardTotals, "discussion retro should save every card total")
	assert.Zero(t, missingThemeTotals, "discussion retro should save every group total")
	var distinctVoteCounts int
	require.NoError(t, h.db.QueryRowContext(context.Background(), `SELECT count(DISTINCT vote_count) FROM (
		SELECT vote_count FROM cards WHERE retro_id=?
		UNION ALL SELECT vote_count FROM themes WHERE retro_id=?
	) WHERE vote_count > 0`, seeded[4].id, seeded[4].id).Scan(&distinctVoteCounts))
	assert.Equal(t, 5, distinctVoteCounts, "discussion demo should have varied results from one to five votes")
	discussionBoard, err := retros.Board(context.Background(), result.Team.ID, domain.ID(seeded[4].id))
	require.NoError(t, err)
	assert.NotEmpty(t, discussionBoard.Themes, "discussion demo retro should show groups")
	groupingBoard, err := retros.Board(context.Background(), result.Team.ID, domain.ID(seeded[0].id))
	require.NoError(t, err, "load demo grouping board")
	require.Len(t, groupingBoard.Themes, 3, "demo grouping retro should contain three groups")
	seededMembers, err := h.teams.ListMembers(context.Background(), result.Team.ID)
	require.NoError(t, err)
	const demoPassword = "VotingE2E-Password-123" //nolint:gosec // Локальные учётные данные нужны для проверки входа в демо-команду.
	require.NoError(t, h.passwordAuth.ConfigureDemoTeamCredentials(context.Background(), result.Team.ID, seededMembers[0].ID, demoPassword))
	adminCookie := loginPassword(t, h.handler, seededMembers[0].Email, demoPassword)
	adminBoard := serve(t, h.handler, http.MethodGet, "/retrospectives/"+seeded[0].id, "", []*http.Cookie{adminCookie})
	require.Equal(t, http.StatusOK, adminBoard.Code, "administrator should view the demo grouping board")
	assert.Contains(t, adminBoard.Body.String(), `class="board-theme-title-form"`, "administrator should be able to edit group titles as a participant")
	assert.Contains(t, adminBoard.Body.String(), `data-group-drop=`, "administrator should use the normal grouping controls")
	assert.Contains(t, adminBoard.Body.String(), `data-group-drag=`, "administrator should use the normal grouping controls")
	assert.Contains(t, adminBoard.Body.String(), `class="board-theme-title-form"`, "administrator should use the normal grouping controls")
	var namedGroups int
	for _, theme := range groupingBoard.Themes {
		assert.GreaterOrEqual(t, len(theme.Cards), 2, "demo group must contain multiple cards")
		if theme.Title != "" {
			namedGroups++
		}
	}
	assert.Equal(t, len(groupingBoard.Themes), namedGroups, "every demo group should have a useful title")

	for _, past := range seeded[:2] {
		var regularColumns, totalKudos, recipientCount, maxRecipientKudos int
		if shadowErr70 := h.db.QueryRowContext(context.Background(), `SELECT count(*) FROM retro_columns WHERE retro_id=? AND kind='regular'`, past.id).Scan(&regularColumns); shadowErr70 != nil {
			require.NoError(t, shadowErr70)
		}
		assert.Equal(t, 2, regularColumns, "%s regular column count", past.title)
		if shadowErr76 := h.db.QueryRowContext(context.Background(), `SELECT count(*) FROM kudos WHERE retro_id=?`, past.id).Scan(&totalKudos); shadowErr76 != nil {
			require.NoError(t, shadowErr76)
		}
		if shadowErr79 := h.db.QueryRowContext(context.Background(), `SELECT count(DISTINCT recipient_member_id), max(recipient_count) FROM (SELECT recipient_member_id,count(*) AS recipient_count FROM kudos WHERE retro_id=? GROUP BY recipient_member_id)`, past.id).Scan(&recipientCount, &maxRecipientKudos); shadowErr79 != nil {
			require.NoError(t, shadowErr79)
		}
		assert.GreaterOrEqual(t, totalKudos, 6, "%s total kudos", past.title)
		assert.LessOrEqual(t, totalKudos, 10, "%s total kudos", past.title)
		assert.GreaterOrEqual(t, recipientCount, 4, "%s recipients", past.title)
		assert.LessOrEqual(t, recipientCount, 6, "%s recipients", past.title)
		assert.Equal(t, 3, maxRecipientKudos, "%s maximum kudos for one recipient", past.title)
		var taggedEntries, quotas, pairs int
		if shadowErr82 := h.db.QueryRowContext(context.Background(), `SELECT (SELECT count(*) FROM cards WHERE retro_id=? AND owner_tag IS NOT NULL)+(SELECT count(*) FROM kudos WHERE retro_id=? AND owner_tag IS NOT NULL)`, past.id, past.id).Scan(&taggedEntries); shadowErr82 != nil {
			require.NoError(t, shadowErr82)
		}
		if shadowErr85 := h.db.QueryRowContext(context.Background(), `SELECT count(*) FROM entry_quota WHERE retro_id=?`, past.id).Scan(&quotas); shadowErr85 != nil {
			require.NoError(t, shadowErr85)
		}
		if shadowErr88 := h.db.QueryRowContext(context.Background(), `SELECT count(*) FROM kudos_pair WHERE retro_id=?`, past.id).Scan(&pairs); shadowErr88 != nil {
			require.NoError(t, shadowErr88)
		}
		assert.Zero(t, taggedEntries, "%s reveal cleanup owner tags", past.title)
		assert.Zero(t, quotas, "%s reveal cleanup quotas", past.title)
		assert.Zero(t, pairs, "%s reveal cleanup pairs", past.title)
		columnRows, queryErr := h.db.QueryContext(context.Background(), `SELECT rc.id, count(c.id) FROM retro_columns rc LEFT JOIN cards c ON c.retro_id=rc.retro_id AND c.column_id=rc.id WHERE rc.retro_id=? AND rc.kind='regular' GROUP BY rc.id`, past.id)
		require.NoError(t, queryErr)
		func() {
			defer columnRows.Close()
			for columnRows.Next() {
				var columnID string
				var cardCount int
				require.NoError(t, columnRows.Scan(&columnID, &cardCount))
				assert.GreaterOrEqual(t, cardCount, 5, "%s column %s card count", past.title, columnID)
				assert.LessOrEqual(t, cardCount, 12, "%s column %s card count", past.title, columnID)
			}
			require.NoError(t, columnRows.Err())
		}()
	}

	progress, err := retros.CollectionProgress(context.Background(), domain.ID(seeded[2].id))
	if err != nil {
		require.NoError(t, err)
	}
	assert.Equal(t, 6, progress.Contributors)
	assert.Equal(t, 10, progress.Participants)
	board, err := retros.Board(context.Background(), result.Team.ID, domain.ID(seeded[2].id))
	if err != nil {
		require.NoError(t, err)
	}
	var kudosColumn domain.ID
	var regularColumns []domain.ID
	for _, column := range board.Columns {
		if column.Kind == domain.ColumnKudos {
			kudosColumn = column.ID
		} else {
			regularColumns = append(regularColumns, column.ID)
		}
	}
	members, err := h.teams.ListMembers(context.Background(), result.Team.ID)
	if err != nil {
		require.NoError(t, err)
	}
	var fullKudosQuota, fullCardQuota bool
	for _, member := range members {
		usage, usageErr := retros.QuotaUsage(context.Background(), app.PersonalKey{}, domain.ID(seeded[2].id), member.ID)
		if usageErr != nil {
			require.NoError(t, usageErr)
		}
		fullKudosQuota = fullKudosQuota || usage[kudosColumn] == app.MaxKudosPerMember
		for _, columnID := range regularColumns {
			fullCardQuota = fullCardQuota || usage[columnID] == app.MaxCardsPerMemberPerColumn
		}
	}
	assert.True(t, fullKudosQuota, "seeded retro should show an exhausted kudos quota")
	assert.True(t, fullCardQuota, "seeded retro should show an exhausted card quota")
	var activeEntryKeys int
	queryErr := h.db.QueryRowContext(context.Background(), `SELECT count(DISTINCT owner_key) FROM entry_quota WHERE retro_id=? AND used > 0`, seeded[2].id).Scan(&activeEntryKeys)
	require.NoError(t, queryErr)
	assert.Equal(t, 6, activeEntryKeys)

	secondResult, err := app.NewDemoTeamService(h.teams, app.NewAvatarService(h.teams, sqlite.NewTeamRepository(h.db)), retros).Create(
		context.Background(), "Seeded Demo 2", 10,
	)
	require.NoError(t, err, "create second seeded demo team")
	for _, title := range []string{"Спринт 1", "Спринт 2"} {
		firstID, secondID := retroIDByTitle(t, h.db, result.Team.ID, title), retroIDByTitle(t, h.db, secondResult.Team.ID, title)
		assert.Equal(t, cardBodiesByPosition(t, h.db, firstID), cardBodiesByPosition(t, h.db, secondID), "%s card order", title)
		assert.Equal(t, kudosByPosition(t, h.db, firstID), kudosByPosition(t, h.db, secondID), "%s kudos order", title)
	}
	for index := 1; index <= 10; index++ {
		email := fmt.Sprintf("member%02d@kudoretro.test", index)
		var first, second []byte
		err := h.db.QueryRowContext(context.Background(), `SELECT a.image FROM member_avatars a JOIN team_members m ON m.team_id=a.team_id AND m.id=a.member_id JOIN accounts acc ON acc.id=m.account_id WHERE a.team_id=? AND acc.email=?`, result.Team.ID, email).Scan(&first)
		if index%5 == 0 {
			require.ErrorIs(t, err, sql.ErrNoRows, "demo member %d should use initials", index)
			continue
		}
		require.NoError(t, err, "load first seeded avatar")
		secondErr := h.db.QueryRowContext(context.Background(), `SELECT a.image FROM member_avatars a JOIN team_members m ON m.team_id=a.team_id AND m.id=a.member_id JOIN accounts acc ON acc.id=m.account_id WHERE a.team_id=? AND acc.email=?`, secondResult.Team.ID, email).Scan(&second)
		require.NoError(t, secondErr, "load second seeded avatar")
		assert.Equal(t, first, second, "seeded avatar for %s should be deterministic", email)
	}
}

func TestEnglishDemoTeamUsesEnglishSeedContent(t *testing.T) {
	t.Parallel()
	h := newHarness(t, &fakeMailer{})
	retros := app.NewRetroService(sqlite.NewRetroRepository(h.db), h.teams, h.events, app.NewUnlimitedCreationLimiter())
	result, err := app.NewDemoTeamService(h.teams, app.NewAvatarService(h.teams, sqlite.NewTeamRepository(h.db)), retros).CreateWithLanguage(context.Background(), "English Demo", 4, "en")
	require.NoError(t, err)
	assert.Equal(t, "en", result.Team.Language)
	assert.Equal(t, "Anna Smith", result.Members[0].Name)
	items, err := retros.List(context.Background(), result.Team.ID)
	require.NoError(t, err)
	require.NotEmpty(t, items)
	var discussionID domain.ID
	for _, item := range items {
		if item.Retro.Title == "Sprint 5" {
			discussionID = item.Retro.ID
			break
		}
	}
	require.NotEmpty(t, discussionID)
	board, err := retros.Board(context.Background(), result.Team.ID, discussionID)
	require.NoError(t, err)
	require.Len(t, board.Columns, 3)
	for index, key := range []string{"column.went_well", "column.improve", "column.kudos"} {
		assert.Equal(t, key, board.Columns[index].TitleKey)
	}
	for _, column := range board.Columns {
		assert.Empty(t, column.Title)
		assert.NotRegexp(t, `[А-Яа-яЁё]`, column.LocalizedTitle("en"))
	}
	for _, card := range board.Cards {
		assert.NotRegexp(t, `[А-Яа-яЁё]`, card.Body)
	}
	for _, kudos := range board.Kudos {
		assert.NotRegexp(t, `[А-Яа-яЁё]`, kudos.Message)
	}
	var improvementColumn domain.ID
	regularColumnIndex := 0
	for _, column := range board.Columns {
		if column.Kind != domain.ColumnRegular {
			continue
		}
		if regularColumnIndex == 1 {
			improvementColumn = column.ID
		}
		regularColumnIndex++
	}
	require.NotEmpty(t, improvementColumn)
	var improvementCards []string
	for _, card := range board.Cards {
		if card.ColumnID == improvementColumn {
			improvementCards = append(improvementCards, card.Body)
		}
	}
	assert.NotEmpty(t, improvementCards)
	for _, body := range improvementCards {
		assert.NotContains(t, body, "onboarding", "positive examples belong in the well-done column")
		assert.NotContains(t, body, "smoothly", "positive examples belong in the well-done column")
		assert.NotContains(t, body, "shorter", "positive examples belong in the well-done column")
	}
	assert.Contains(t, improvementCards, "Reviews of large changes took several days")
}

func retroIDByTitle(t *testing.T, db *sql.DB, teamID domain.ID, title string) domain.ID {
	t.Helper()
	var id domain.ID
	if err := db.QueryRowContext(context.Background(), `SELECT id FROM retrospectives WHERE team_id=? AND title=?`, teamID, title).Scan(&id); err != nil {
		require.NoError(t, err)
	}
	return id
}

func cardBodiesByPosition(t *testing.T, db *sql.DB, retroID domain.ID) []string {
	t.Helper()
	rows, err := db.QueryContext(context.Background(), `SELECT body FROM cards WHERE retro_id=? ORDER BY position`, retroID)
	if err != nil {
		require.NoError(t, err)
	}
	defer func() { _ = rows.Close() }()
	var values []string
	for rows.Next() {
		var value string
		if err := rows.Scan(&value); err != nil {
			require.NoError(t, err)
		}
		values = append(values, value)
	}
	if err := rows.Err(); err != nil {
		require.NoError(t, err)
	}
	return values
}

func kudosByPosition(t *testing.T, db *sql.DB, retroID domain.ID) []string {
	t.Helper()
	rows, err := db.QueryContext(context.Background(), `SELECT m.display_name||'|'||k.message FROM kudos k JOIN team_members m ON m.id=k.recipient_member_id WHERE k.retro_id=? ORDER BY k.position`, retroID)
	if err != nil {
		require.NoError(t, err)
	}
	defer func() { _ = rows.Close() }()
	var values []string
	for rows.Next() {
		var value string
		if err := rows.Scan(&value); err != nil {
			require.NoError(t, err)
		}
		values = append(values, value)
	}
	if err := rows.Err(); err != nil {
		require.NoError(t, err)
	}
	return values
}
