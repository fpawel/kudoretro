package web_test

import (
	"context"
	"database/sql"
	"slices"
	"testing"

	"github.com/fpawel/kudoretro/internal/adapters/sqlite"
	"github.com/fpawel/kudoretro/internal/app"
	"github.com/fpawel/kudoretro/internal/domain"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestDemoTeamSeedContainsPastAndCollectingRetros(t *testing.T) {
	h := newHarness(t, &fakeMailer{})
	retros := app.NewRetroService(
		sqlite.NewRetroRepository(h.db),
		h.teams,
		h.events,
		testCookieSecret,
		app.NewUnlimitedCreationLimiter(),
	)
	result, err := app.NewDemoTeamService(h.teams, h.logins, retros).Create(
		context.Background(), "Seeded Demo", 10, "http://example.test",
	)
	if err != nil {
		require.FailNowf(t, "create seeded demo team: %v", "", err)
	}
	if len(result.Members) != 10 {
		require.FailNowf(t, "demo member count = %d, want 10", "", len(result.Members))
	}

	rows, err := h.db.Query(`SELECT id, title, phase FROM retrospectives WHERE team_id=? ORDER BY title`, result.Team.ID)
	if err != nil {
		require.NoError(t, err)
	}
	type retroState struct {
		id    string
		title string
		phase string
	}
	var seeded []retroState
	for rows.Next() {
		var retro retroState
		if err := rows.Scan(&retro.id, &retro.title, &retro.phase); err != nil {
			require.NoError(t, err)
		}
		seeded = append(seeded, retro)
	}
	if err := rows.Close(); err != nil {
		require.NoError(t, err)
	}
	if len(seeded) != 3 || seeded[0].title != "Спринт 1" || seeded[1].title != "Спринт 2" || seeded[2].title != "Спринт 3" {
		require.FailNowf(t, "seeded retrospectives = %+v", "", seeded)
	}
	if seeded[0].phase != string(domain.PhaseGrouping) || seeded[1].phase != string(domain.PhaseGrouping) || seeded[2].phase != string(domain.PhaseCollect) {
		require.FailNowf(t, "seeded phases = %s, %s, %s", "", seeded[0].phase, seeded[1].phase, seeded[2].phase)
	}

	for _, past := range seeded[:2] {
		var regularColumns, totalKudos, recipientCount, maxRecipientKudos int
		if err := h.db.QueryRow(`SELECT count(*) FROM retro_columns WHERE retro_id=? AND kind='regular'`, past.id).Scan(&regularColumns); err != nil {
			require.NoError(t, err)
		}
		if regularColumns != 2 {
			require.FailNowf(t, "%s regular column count = %d", "", past.title, regularColumns)
		}
		if err := h.db.QueryRow(`SELECT count(*) FROM kudos WHERE retro_id=?`, past.id).Scan(&totalKudos); err != nil {
			require.NoError(t, err)
		}
		if err := h.db.QueryRow(`SELECT count(DISTINCT recipient_member_id), max(recipient_count) FROM (SELECT recipient_member_id,count(*) AS recipient_count FROM kudos WHERE retro_id=? GROUP BY recipient_member_id)`, past.id).Scan(&recipientCount, &maxRecipientKudos); err != nil {
			require.NoError(t, err)
		}
		if totalKudos < 6 || totalKudos > 10 || recipientCount < 4 || recipientCount > 6 || maxRecipientKudos != 3 {
			require.FailNowf(t, "%s kudos total=%d recipients=%d max-recipient=%d", "", past.title, totalKudos, recipientCount, maxRecipientKudos)
		}
		var taggedEntries, quotas, pairs int
		if err := h.db.QueryRow(`SELECT (SELECT count(*) FROM cards WHERE retro_id=? AND owner_tag IS NOT NULL)+(SELECT count(*) FROM kudos WHERE retro_id=? AND owner_tag IS NOT NULL)`, past.id, past.id).Scan(&taggedEntries); err != nil {
			require.NoError(t, err)
		}
		if err := h.db.QueryRow(`SELECT count(*) FROM entry_quota WHERE retro_id=?`, past.id).Scan(&quotas); err != nil {
			require.NoError(t, err)
		}
		if err := h.db.QueryRow(`SELECT count(*) FROM kudos_pair WHERE retro_id=?`, past.id).Scan(&pairs); err != nil {
			require.NoError(t, err)
		}
		if taggedEntries != 0 || quotas != 0 || pairs != 0 {
			require.FailNowf(t, "%s reveal cleanup: owner tags=%d quotas=%d pairs=%d", "", past.title, taggedEntries, quotas, pairs)
		}
		columnRows, queryErr := h.db.Query(`SELECT rc.id, count(c.id) FROM retro_columns rc LEFT JOIN cards c ON c.retro_id=rc.retro_id AND c.column_id=rc.id WHERE rc.retro_id=? AND rc.kind='regular' GROUP BY rc.id`, past.id)
		if queryErr != nil {
			require.NoError(t, queryErr)
		}
		for columnRows.Next() {
			var columnID string
			var cardCount int
			if err := columnRows.Scan(&columnID, &cardCount); err != nil {
				require.NoError(t, err)
			}
			if cardCount < 5 || cardCount > 12 {
				assert.Failf(t, "%s column %s card count = %d", "", past.title, columnID, cardCount)
			}
		}
		if err := columnRows.Close(); err != nil {
			require.NoError(t, err)
		}
	}

	progress, err := retros.CollectionProgress(context.Background(), domain.ID(seeded[2].id))
	if err != nil {
		require.NoError(t, err)
	}
	if progress.Contributors != 6 || progress.Participants != 10 {
		require.FailNowf(t, "current collection progress = %+v, want 6 of 10", "", progress)
	}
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
		usage, usageErr := retros.QuotaUsage(context.Background(), domain.ID(seeded[2].id), member.ID)
		if usageErr != nil {
			require.NoError(t, usageErr)
		}
		fullKudosQuota = fullKudosQuota || usage[kudosColumn] == app.MaxKudosPerMember
		for _, columnID := range regularColumns {
			fullCardQuota = fullCardQuota || usage[columnID] == app.MaxCardsPerMemberPerColumn
		}
	}
	if !fullKudosQuota || !fullCardQuota {
		require.FailNowf(t, "current quota examples: full kudos=%t full cards=%t", "", fullKudosQuota, fullCardQuota)
	}
	var activeEntryKeys int
	if err := h.db.QueryRow(`SELECT count(DISTINCT owner_key) FROM entry_quota WHERE retro_id=? AND used > 0`, seeded[2].id).Scan(&activeEntryKeys); err != nil {
		require.NoError(t, err)
	}
	if activeEntryKeys != 6 {
		require.FailNowf(t, "current nonempty quota owner keys = %d, want 6", "", activeEntryKeys)
	}

	secondResult, err := app.NewDemoTeamService(h.teams, h.logins, retros).Create(
		context.Background(), "Seeded Demo 2", 10, "http://example.test",
	)
	if err != nil {
		require.FailNowf(t, "create second seeded demo team: %v", "", err)
	}
	for _, title := range []string{"Спринт 1", "Спринт 2"} {
		firstID, secondID := retroIDByTitle(t, h.db, result.Team.ID, title), retroIDByTitle(t, h.db, secondResult.Team.ID, title)
		if firstCards, secondCards := cardBodiesByPosition(t, h.db, firstID), cardBodiesByPosition(t, h.db, secondID); !slices.Equal(firstCards, secondCards) {
			assert.Failf(t, "%s card order differs between seeded teams: %v vs %v", "", title, firstCards, secondCards)
		}
		if firstKudos, secondKudos := kudosByPosition(t, h.db, firstID), kudosByPosition(t, h.db, secondID); !slices.Equal(firstKudos, secondKudos) {
			assert.Failf(t, "%s kudos order differs between seeded teams: %v vs %v", "", title, firstKudos, secondKudos)
		}
	}
}

func retroIDByTitle(t *testing.T, db *sql.DB, teamID domain.ID, title string) domain.ID {
	t.Helper()
	var id domain.ID
	if err := db.QueryRow(`SELECT id FROM retrospectives WHERE team_id=? AND title=?`, teamID, title).Scan(&id); err != nil {
		require.NoError(t, err)
	}
	return id
}

func cardBodiesByPosition(t *testing.T, db *sql.DB, retroID domain.ID) []string {
	t.Helper()
	rows, err := db.Query(`SELECT body FROM cards WHERE retro_id=? ORDER BY position`, retroID)
	if err != nil {
		require.NoError(t, err)
	}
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
	if err := rows.Close(); err != nil {
		require.NoError(t, err)
	}
	return values
}

func kudosByPosition(t *testing.T, db *sql.DB, retroID domain.ID) []string {
	t.Helper()
	rows, err := db.Query(`SELECT m.display_name||'|'||k.message FROM kudos k JOIN team_members m ON m.id=k.recipient_member_id WHERE k.retro_id=? ORDER BY k.position`, retroID)
	if err != nil {
		require.NoError(t, err)
	}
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
	if err := rows.Close(); err != nil {
		require.NoError(t, err)
	}
	return values
}
