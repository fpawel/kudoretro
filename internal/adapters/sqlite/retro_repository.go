package sqlite

import (
	"context"
	"crypto/hmac"
	"database/sql"
	"errors"
	"fmt"
	"strings"

	modernsqlite "modernc.org/sqlite"
	sqliteLib "modernc.org/sqlite/lib"

	"github.com/fpawel/kudoretro/internal/adapters/sqlite/sqlcgen"
	"github.com/fpawel/kudoretro/internal/app"
	"github.com/fpawel/kudoretro/internal/domain"
)

type RetroRepository struct {
	db *sql.DB
}

var (
	_                   app.RetroRepository = RetroRepository{}
	errKudosPairMissing                     = errors.New("kudos recipient pair is missing")
)

func NewRetroRepository(db *sql.DB) RetroRepository {
	return RetroRepository{db: db}
}

func (r RetroRepository) CreateRetrospective(ctx context.Context, retro *domain.Retrospective, columns []domain.RetroColumn) error {
	tx, err := r.db.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("begin retrospective creation: %w", err)
	}
	defer func() { _ = tx.Rollback() }()
	q := sqlcgen.New(tx)
	rowsAffected, err := q.InsertRetrospective(ctx, sqlcgen.InsertRetrospectiveParams{
		ID: string(retro.ID), TeamID: string(retro.TeamID), Title: retro.Title,
		Phase: string(retro.Phase), FacilitatorMemberID: string(retro.FacilitatorMemberID),
		CreatedAt: formatTime(retro.CreatedAt),
	})
	if isUnfinishedRetroConflict(err) {
		return app.ErrUnfinishedRetro
	}
	if operationErr := requireAffectedRow(rowsAffected, err); operationErr != nil {
		return fmt.Errorf("insert retrospective: %w", operationErr)
	}
	for _, column := range columns {
		if err := q.InsertRetroColumn(ctx, sqlcgen.InsertRetroColumnParams{
			ID: string(column.ID), RetroID: string(retro.ID),
			Title:    sql.NullString{String: column.Title, Valid: column.Title != ""},
			TitleKey: sql.NullString{String: column.TitleKey, Valid: column.TitleKey != ""},
			Kind:     string(column.Kind), Position: int64(column.Position),
		}); err != nil {
			return fmt.Errorf("insert retrospective column: %w", err)
		}
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("commit retrospective creation: %w", err)
	}
	return nil
}

func (r RetroRepository) HasUnfinishedRetrospective(ctx context.Context, teamID domain.ID) (bool, error) {
	exists, err := sqlcgen.New(r.db).HasUnfinishedRetrospective(ctx, string(teamID))
	if err != nil {
		return false, fmt.Errorf("check unfinished retrospective: %w", err)
	}
	return exists, nil
}

func isUnfinishedRetroConflict(err error) bool {
	var sqliteErr *modernsqlite.Error
	return errors.As(err, &sqliteErr) &&
		sqliteErr.Code() == sqliteLib.SQLITE_CONSTRAINT_UNIQUE &&
		strings.Contains(sqliteErr.Error(), "UNIQUE constraint failed: retrospectives.team_id")
}

func (r RetroRepository) DeleteRetrospective(ctx context.Context, teamID, retroID domain.ID) error {
	tx, err := r.db.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("begin retrospective deletion: %w", err)
	}
	defer func() { _ = tx.Rollback() }()
	q := sqlcgen.New(tx)
	// Пустой UPDATE берёт блокировку на запись, чтобы проверить условия удаления атомарно.
	affected, err := q.GuardRetrospectiveDeletion(ctx, sqlcgen.GuardRetrospectiveDeletionParams{TeamID: string(teamID), RetroID: string(retroID)})
	if err != nil {
		return fmt.Errorf("read retrospective deletion validation: %w", err)
	}
	if affected == 0 {
		row, err := q.GetRetrospective(ctx, sqlcgen.GetRetrospectiveParams{TeamID: string(teamID), RetroID: string(retroID)})
		if errors.Is(err, sql.ErrNoRows) {
			return app.ErrNotFound
		} else if err != nil {
			return fmt.Errorf("load retrospective before deletion: %w", err)
		}
		if row.Phase != string(domain.PhaseCollect) && row.Phase != string(domain.PhaseGrouping) {
			return app.ErrRetroDeletionUnavailable
		}
		voteCount, err := q.GetVoteCountForRetro(ctx, string(retroID))
		if err != nil {
			return fmt.Errorf("check retrospective votes before deletion: %w", err)
		}
		if voteCount > 0 {
			return app.ErrRetroHasVotes
		}
		actionItemCount, err := q.CountActionItemsForRetro(ctx, string(retroID))
		if err != nil {
			return fmt.Errorf("check retrospective action items before deletion: %w", err)
		}
		if actionItemCount > 0 {
			return app.ErrRetroHasActionItems
		}
		return app.ErrRetroDeletionUnavailable
	}

	deletions := []struct {
		name string
		call func() error
	}{
		{"votes", func() error { return q.DeleteRetroVotesForDeletion(ctx, string(retroID)) }},
		{"kudos votes", func() error { return q.DeleteRetroKudosVotesForDeletion(ctx, string(retroID)) }},
		{"kudos vote totals", func() error { return q.DeleteRetroKudosVoteTotalsForDeletion(ctx, string(retroID)) }},
		{"voting completion", func() error { return q.DeleteRetroVotingDoneForDeletion(ctx, string(retroID)) }},
		{"member keys", func() error { return q.DeleteRetroMemberKeysForDeletion(ctx, string(retroID)) }},
		{"reactions", func() error { return q.DeleteRetroKudosReactionsForDeletion(ctx, string(retroID)) }},
		{"reaction totals", func() error { return q.DeleteRetroKudosReactionTotalsForDeletion(ctx, string(retroID)) }},
		{"theme cards", func() error { return q.DeleteRetroThemeCardsForDeletion(ctx, string(retroID)) }},
		{"themes", func() error { return q.DeleteRetroThemesForDeletion(ctx, string(retroID)) }},
		{"cards", func() error { return q.DeleteRetroCardsForDeletion(ctx, string(retroID)) }},
		{"kudos", func() error { return q.DeleteRetroKudosForDeletion(ctx, string(retroID)) }},
		{"entry quotas", func() error { return q.DeleteRetroEntryQuotaForDeletion(ctx, string(retroID)) }},
		{"kudos pairs", func() error { return q.DeleteRetroKudosPairsForDeletion(ctx, string(retroID)) }},
		{"columns", func() error { return q.DeleteRetroColumnsForDeletion(ctx, string(retroID)) }},
	}
	for _, deletion := range deletions {
		if err := deletion.call(); err != nil {
			return fmt.Errorf("delete retrospective %s: %w", deletion.name, err)
		}
	}
	if _, err := q.DeleteRetrospectiveRowForDeletion(ctx, sqlcgen.DeleteRetrospectiveRowForDeletionParams{TeamID: string(teamID), RetroID: string(retroID)}); err != nil {
		return fmt.Errorf("delete retrospective row: %w", err)
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("commit retrospective deletion: %w", err)
	}
	return nil
}

func (r RetroRepository) ListRetrospectives(ctx context.Context, teamID domain.ID) ([]app.RetrospectiveListItem, error) {
	rows, err := sqlcgen.New(r.db).ListRetrospectives(ctx, string(teamID))
	if err != nil {
		return nil, fmt.Errorf("query team retrospectives: %w", err)
	}
	var retros []app.RetrospectiveListItem
	for i := range rows {
		row := &rows[i]
		retro, err := mapRetrospective(row.ID, row.TeamID, row.Title, row.Phase, row.FacilitatorMemberID, row.CreatedAt)
		if err != nil {
			return nil, err
		}
		facilitator, err := mapMember(row.MemberID, row.MemberTeamID, row.AccountID, row.DisplayName, "",
			"", row.AvatarColor, row.Position, row.ArchivedAt, row.IsAdmin, row.AvatarUpdatedAt)
		if err != nil {
			return nil, fmt.Errorf("map retrospective facilitator: %w", err)
		}
		retros = append(retros, app.RetrospectiveListItem{
			Retro: retro, Facilitator: facilitator,
			CardCount: int(row.CardCount), KudosCount: int(row.KudosCount),
			VoteCount:       int(row.VoteCount),
			ActionItemCount: int(row.ActionItemCount), CompletedActionItemCount: int(row.CompletedActionItemCount),
		})
	}
	return retros, nil
}

func (r RetroRepository) MemberSummary(ctx context.Context, teamID, memberID domain.ID) (app.MemberSummary, error) {
	q := sqlcgen.New(r.db)
	kudos, err := q.ListMemberSummaryKudos(ctx, sqlcgen.ListMemberSummaryKudosParams{TeamID: string(teamID), MemberID: string(memberID)})
	if err != nil {
		return app.MemberSummary{}, fmt.Errorf("query member summary kudos: %w", err)
	}
	summary := app.MemberSummary{ReceivedKudos: make([]app.MemberSummaryKudos, 0), ActionItems: make([]app.MemberSummaryActionItem, 0)}
	for _, item := range kudos {
		createdAt, parseErr := parseTime(item.RetroCreatedAt)
		if parseErr != nil {
			return app.MemberSummary{}, fmt.Errorf("parse member summary retrospective date: %w", parseErr)
		}
		if len(summary.ReceivedKudos) == 0 || summary.ReceivedKudos[len(summary.ReceivedKudos)-1].RetroID != domain.ID(item.RetroID) {
			summary.ReceivedKudos = append(summary.ReceivedKudos, app.MemberSummaryKudos{
				RetroID: domain.ID(item.RetroID), RetroTitle: item.RetroTitle,
				RetroCreatedAt: createdAt, Count: int(item.RetroKudosCount), Messages: make([]string, 0, int(item.RetroKudosCount)),
			})
		}
		last := &summary.ReceivedKudos[len(summary.ReceivedKudos)-1]
		last.Messages = append(last.Messages, item.Message)
		summary.TotalKudos++
	}
	actionItems, err := q.ListMemberSummaryActionItems(ctx, sqlcgen.ListMemberSummaryActionItemsParams{
		TeamID: string(teamID), MemberID: sql.NullString{String: string(memberID), Valid: true},
	})
	if err != nil {
		return app.MemberSummary{}, fmt.Errorf("query member summary action items: %w", err)
	}
	for _, item := range actionItems {
		createdAt, parseErr := parseTime(item.RetroCreatedAt)
		if parseErr != nil {
			return app.MemberSummary{}, fmt.Errorf("parse member action item retrospective date: %w", parseErr)
		}
		summary.ActionItems = append(summary.ActionItems, app.MemberSummaryActionItem{
			Body: item.Body, Completed: item.Completed != 0, RetroID: domain.ID(item.RetroID),
			RetroTitle: item.RetroTitle, RetroCreatedAt: createdAt,
		})
	}
	return summary, nil
}

func (r RetroRepository) GetRetroBoard(ctx context.Context, teamID, retroID domain.ID) (domain.RetroBoard, error) {
	q := sqlcgen.New(r.db)
	row, err := q.GetRetrospective(ctx, sqlcgen.GetRetrospectiveParams{TeamID: string(teamID), RetroID: string(retroID)})
	if errors.Is(err, sql.ErrNoRows) {
		return domain.RetroBoard{}, app.ErrNotFound
	}
	if err != nil {
		return domain.RetroBoard{}, fmt.Errorf("query retrospective board: %w", err)
	}
	retro, err := mapRetrospective(row.ID, row.TeamID, row.Title, row.Phase, row.FacilitatorMemberID, row.CreatedAt)
	if err != nil {
		return domain.RetroBoard{}, fmt.Errorf("query retrospective board: %w", err)
	}
	timer, err := q.GetRetroTimer(ctx, sqlcgen.GetRetroTimerParams{TeamID: string(teamID), RetroID: string(retroID)})
	if err != nil {
		return domain.RetroBoard{}, fmt.Errorf("query retrospective timer: %w", err)
	}
	retro.Timer = domain.RetroTimer{
		Phase: domain.RetroPhase(timer.TimerPhase), ThemeID: domain.ID(timer.TimerThemeID),
		EndAtMillis: timer.TimerEndAtMs, RemainingMillis: timer.TimerRemainingMs,
	}
	board := domain.RetroBoard{Retro: retro, CardCounts: make(map[domain.ID]int)}
	columns, err := q.ListRetroColumns(ctx, string(retroID))
	if err != nil {
		return domain.RetroBoard{}, fmt.Errorf("query retrospective columns: %w", err)
	}
	for _, column := range columns {
		board.Columns = append(board.Columns, domain.RetroColumn{
			ID: domain.ID(column.ID), Title: column.Title.String, TitleKey: column.TitleKey.String,
			Kind: domain.ColumnKind(column.Kind), Position: int(column.Position),
		})
	}
	counts, err := q.CountCardsByColumn(ctx, string(retroID))
	if err != nil {
		return domain.RetroBoard{}, fmt.Errorf("count retrospective cards: %w", err)
	}
	for _, count := range counts {
		board.CardCounts[domain.ID(count.ColumnID)] = int(count.CardCount)
	}
	kudosCount, err := q.CountKudosForRetro(ctx, string(retroID))
	if err != nil {
		return domain.RetroBoard{}, fmt.Errorf("count retrospective kudos: %w", err)
	}
	board.KudosCount = int(kudosCount)
	if retro.Phase == domain.PhaseCollect {
		return board, nil
	}
	cards, err := q.ListRevealedCards(ctx, string(retroID))
	if err != nil {
		return domain.RetroBoard{}, fmt.Errorf("query revealed retrospective cards: %w", err)
	}
	for _, card := range cards {
		mapped := mapCard(card.ID, card.RetroID, card.ColumnID, card.Body, card.Position)
		mapped.VoteCount = nullableInt(card.VoteCount)
		board.Cards = append(board.Cards, mapped)
	}
	kudos, err := q.ListRevealedKudos(ctx, sqlcgen.ListRevealedKudosParams{TeamID: string(teamID), RetroID: string(retroID)})
	if err != nil {
		return domain.RetroBoard{}, fmt.Errorf("query revealed retrospective kudos: %w", err)
	}
	for i := range kudos {
		item := kudos[i]
		board.Kudos = append(board.Kudos, mapKudos(item.ID, item.RetroID, item.ColumnID, item.RecipientMemberID, item.DisplayName, item.RecipientColor, item.Message, item.Position, item.VoteCount))
	}
	themes, err := q.ListThemes(ctx, string(retroID))
	if err != nil {
		return domain.RetroBoard{}, fmt.Errorf("query retrospective groups: %w", err)
	}
	themeIndexes := make(map[string]int, len(themes))
	for _, theme := range themes {
		themeIndexes[theme.ID] = len(board.Themes)
		board.Themes = append(board.Themes, domain.Theme{
			ID: domain.ID(theme.ID), RetroID: domain.ID(theme.RetroID), ColumnID: domain.ID(theme.ColumnID),
			Title: theme.Title, Position: int(theme.Position), VoteCount: nullableInt(theme.VoteCount),
		})
	}
	themeCards, err := q.ListThemeCards(ctx, string(retroID))
	if err != nil {
		return domain.RetroBoard{}, fmt.Errorf("query retrospective group cards: %w", err)
	}
	for _, item := range themeCards {
		if index, ok := themeIndexes[item.ThemeID]; ok {
			mapped := mapCard(item.ID, item.RetroID, item.ColumnID, item.Body, item.Position)
			mapped.VoteCount = nullableInt(item.VoteCount)
			board.Themes[index].Cards = append(board.Themes[index].Cards, mapped)
		}
	}
	if retro.Phase == domain.PhaseDiscussion || retro.Phase == domain.PhaseResults {
		actionItems, listErr := q.ListActionItems(ctx, sqlcgen.ListActionItemsParams{TeamID: string(teamID), RetroID: string(retroID)})
		if listErr != nil {
			return domain.RetroBoard{}, fmt.Errorf("query retrospective action items: %w", listErr)
		}
		for i := range actionItems {
			row := &actionItems[i]
			createdAt, parseErr := parseTime(row.CreatedAt)
			if parseErr != nil {
				return domain.RetroBoard{}, parseErr
			}
			item := domain.ActionItem{
				ID: domain.ID(row.ID), TeamID: domain.ID(row.TeamID), RetroID: domain.ID(row.RetroID),
				Body: row.Body, ResponsibleName: row.ResponsibleName, Completed: row.Completed != 0, CreatedAt: createdAt,
			}
			if row.ResponsibleMemberID.Valid {
				item.ResponsibleMemberID = domain.ID(row.ResponsibleMemberID.String)
			}
			board.ActionItems = append(board.ActionItems, item)
		}
	}
	return board, nil
}

func (r RetroRepository) StartRetroTimer(ctx context.Context, teamID, retroID, memberID domain.ID, phase domain.RetroPhase, themeID domain.ID, endAtMillis int64) error {
	rows, err := sqlcgen.New(r.db).StartRetroTimer(ctx, sqlcgen.StartRetroTimerParams{
		TimerPhase: string(phase), ThemeID: string(themeID), EndAtMs: endAtMillis,
		TeamID: string(teamID), RetroID: string(retroID), MemberID: string(memberID),
	})
	return retroTimerUpdateResult(rows, err)
}

func (r RetroRepository) PauseRetroTimer(ctx context.Context, teamID, retroID, memberID domain.ID, nowMillis int64) error {
	rows, err := sqlcgen.New(r.db).PauseRetroTimer(ctx, sqlcgen.PauseRetroTimerParams{
		NowMs: nowMillis, TeamID: string(teamID), RetroID: string(retroID), MemberID: string(memberID),
	})
	return retroTimerUpdateResult(rows, err)
}

func (r RetroRepository) ResumeRetroTimer(ctx context.Context, teamID, retroID, memberID domain.ID, nowMillis int64) error {
	rows, err := sqlcgen.New(r.db).ResumeRetroTimer(ctx, sqlcgen.ResumeRetroTimerParams{
		NowMs: nowMillis, TeamID: string(teamID), RetroID: string(retroID), MemberID: string(memberID),
	})
	return retroTimerUpdateResult(rows, err)
}

func (r RetroRepository) AddMinuteToRetroTimer(ctx context.Context, teamID, retroID, memberID domain.ID, nowMillis int64) error {
	rows, err := sqlcgen.New(r.db).AddMinuteToRetroTimer(ctx, sqlcgen.AddMinuteToRetroTimerParams{
		NowMs: nowMillis, TeamID: string(teamID), RetroID: string(retroID), MemberID: string(memberID),
	})
	return retroTimerUpdateResult(rows, err)
}

func (r RetroRepository) StopRetroTimer(ctx context.Context, teamID, retroID, memberID domain.ID) error {
	rows, err := sqlcgen.New(r.db).StopRetroTimer(ctx, sqlcgen.StopRetroTimerParams{
		TeamID: string(teamID), RetroID: string(retroID), MemberID: string(memberID),
	})
	return retroTimerUpdateResult(rows, err)
}

func retroTimerUpdateResult(rows int64, err error) error {
	if err != nil {
		return fmt.Errorf("update retrospective timer: %w", err)
	}
	if rows == 0 {
		return app.ErrTimerUnavailable
	}
	return nil
}

func (r RetroRepository) ReassignFacilitator(ctx context.Context, teamID, retroID, newFacilitatorID domain.ID) (domain.ID, error) {
	tx, err := r.db.BeginTx(ctx, nil)
	if err != nil {
		return "", fmt.Errorf("begin facilitator reassignment: %w", err)
	}
	defer func() { _ = tx.Rollback() }()
	q := sqlcgen.New(tx)
	previousFacilitatorID, err := q.GetRetrospectiveFacilitator(ctx, sqlcgen.GetRetrospectiveFacilitatorParams{
		TeamID: string(teamID), RetroID: string(retroID),
	})
	if errors.Is(err, sql.ErrNoRows) {
		return "", app.ErrNotFound
	}
	if err != nil {
		return "", fmt.Errorf("load current retrospective facilitator: %w", err)
	}
	if previousFacilitatorID == string(newFacilitatorID) {
		if commitErr := tx.Commit(); commitErr != nil {
			return "", fmt.Errorf("commit unchanged retrospective facilitator: %w", commitErr)
		}
		return domain.ID(previousFacilitatorID), nil
	}
	rowsAffected, err := q.ReassignRetrospectiveFacilitator(ctx, sqlcgen.ReassignRetrospectiveFacilitatorParams{
		MemberID: string(newFacilitatorID), TeamID: string(teamID), RetroID: string(retroID),
	})
	if err != nil {
		return "", fmt.Errorf("update retrospective facilitator: %w", err)
	}
	if rowsAffected == 0 {
		phase, phaseErr := q.GetRetrospectivePhase(ctx, sqlcgen.GetRetrospectivePhaseParams{
			TeamID: string(teamID), RetroID: string(retroID),
		})
		if errors.Is(phaseErr, sql.ErrNoRows) {
			return "", app.ErrNotFound
		}
		if phaseErr != nil {
			return "", fmt.Errorf("load retrospective phase after facilitator update failed: %w", phaseErr)
		}
		if domain.RetroPhase(phase) == domain.PhaseResults {
			return "", app.ErrRetroResults
		}
		active, activeErr := q.IsActiveTeamMember(ctx, sqlcgen.IsActiveTeamMemberParams{
			TeamID: string(teamID), MemberID: string(newFacilitatorID),
		})
		if activeErr != nil {
			return "", fmt.Errorf("check new facilitator team membership: %w", activeErr)
		}
		if !active {
			return "", app.ErrFacilitatorUnavailable
		}
		return "", app.ErrNotFound
	}
	if err := tx.Commit(); err != nil {
		return "", fmt.Errorf("commit facilitator reassignment: %w", err)
	}
	return domain.ID(previousFacilitatorID), nil
}

func (r RetroRepository) CreateActionItem(ctx context.Context, item *domain.ActionItem) error {
	tx, err := r.db.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("begin action item creation: %w", err)
	}
	defer func() { _ = tx.Rollback() }()
	q := sqlcgen.New(tx)
	state, err := getActionItemMutationState(ctx, q, item.TeamID, item.RetroID, "", item.ResponsibleMemberID)
	if err != nil {
		return err
	}
	if mutationErr := validateActionItemMutationState(state, false, true); mutationErr != nil {
		return mutationErr
	}
	rows, err := q.InsertActionItem(ctx, sqlcgen.InsertActionItemParams{
		ID: string(item.ID), TeamID: string(item.TeamID), RetroID: string(item.RetroID), Body: item.Body,
		ResponsibleMemberID: nullableIDTextParam(item.ResponsibleMemberID), CreatedAt: formatTime(item.CreatedAt),
	})
	if err != nil {
		return fmt.Errorf("insert retrospective action item: %w", err)
	}
	if rows == 0 {
		state, err = getActionItemMutationState(ctx, q, item.TeamID, item.RetroID, "", item.ResponsibleMemberID)
		if err != nil {
			return err
		}
		if err := validateActionItemMutationState(state, false, true); err != nil {
			return err
		}
		return app.ErrActionItemDiscussionUnavailable
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("commit retrospective action item creation: %w", err)
	}
	return nil
}

func (r RetroRepository) UpdateActionItem(ctx context.Context, teamID, retroID, itemID domain.ID, body string, responsibleMemberID domain.ID) error {
	tx, err := r.db.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("begin action item update: %w", err)
	}
	defer func() { _ = tx.Rollback() }()
	q := sqlcgen.New(tx)
	state, err := getActionItemMutationState(ctx, q, teamID, retroID, itemID, responsibleMemberID)
	if err != nil {
		return err
	}
	if mutationErr := validateActionItemMutationState(state, true, false); mutationErr != nil {
		return mutationErr
	}
	rows, err := q.UpdateActionItem(ctx, sqlcgen.UpdateActionItemParams{
		TeamID: string(teamID), RetroID: string(retroID), ID: string(itemID), Body: body,
		ResponsibleMemberID: nullableIDTextParam(responsibleMemberID),
	})
	if err != nil {
		return fmt.Errorf("update retrospective action item: %w", err)
	}
	if rows == 0 {
		state, err = getActionItemMutationState(ctx, q, teamID, retroID, itemID, responsibleMemberID)
		if err != nil {
			return err
		}
		return validateActionItemMutationState(state, true, false)
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("commit retrospective action item update: %w", err)
	}
	return nil
}

func (r RetroRepository) DeleteActionItem(ctx context.Context, teamID, retroID, itemID domain.ID) error {
	tx, err := r.db.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("begin action item deletion: %w", err)
	}
	defer func() { _ = tx.Rollback() }()
	q := sqlcgen.New(tx)
	state, err := getActionItemMutationState(ctx, q, teamID, retroID, itemID, "")
	if err != nil {
		return err
	}
	if mutationErr := validateActionItemMutationState(state, true, false); mutationErr != nil {
		return mutationErr
	}
	rows, err := q.DeleteActionItem(ctx, sqlcgen.DeleteActionItemParams{
		TeamID: string(teamID), RetroID: string(retroID), ID: string(itemID),
	})
	if err != nil {
		return fmt.Errorf("delete retrospective action item: %w", err)
	}
	if rows == 0 {
		state, err = getActionItemMutationState(ctx, q, teamID, retroID, itemID, "")
		if err != nil {
			return err
		}
		return validateActionItemMutationState(state, true, false)
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("commit retrospective action item deletion: %w", err)
	}
	return nil
}

func (r RetroRepository) ListTeamActionItems(ctx context.Context, teamID domain.ID, status string, excludeRetroID domain.ID) ([]domain.ActionItem, error) {
	rows, err := sqlcgen.New(r.db).ListTeamActionItems(ctx, sqlcgen.ListTeamActionItemsParams{
		TeamID: string(teamID), Status: status, ExcludeRetroID: nullableIDTextParam(excludeRetroID),
	})
	if err != nil {
		return nil, fmt.Errorf("list team action items: %w", err)
	}
	items := make([]domain.ActionItem, 0, len(rows))
	for i := range rows {
		row := &rows[i]
		item, mapErr := mapTeamActionItemFields(row.ID, row.TeamID, row.RetroID, row.Body, row.ResponsibleMemberID.String,
			row.Completed, row.ResponsibleName, row.ResponsibleArchived, row.CreatedAt, row.RetroTitle,
			row.RetroCreatedAt, row.RetroPhase, row.RetroFacilitatorMemberID, row.ItemNumber)
		if mapErr != nil {
			return nil, mapErr
		}
		items = append(items, item)
	}
	return items, nil
}

func (r RetroRepository) GetTeamActionItem(ctx context.Context, teamID, itemID domain.ID) (domain.ActionItem, error) {
	row, err := sqlcgen.New(r.db).GetTeamActionItem(ctx, sqlcgen.GetTeamActionItemParams{TeamID: string(teamID), ID: string(itemID)})
	if errors.Is(err, sql.ErrNoRows) {
		return domain.ActionItem{}, app.ErrActionItemNotFound
	}
	if err != nil {
		return domain.ActionItem{}, fmt.Errorf("get team action item: %w", err)
	}
	return mapTeamActionItemFields(row.ID, row.TeamID, row.RetroID, row.Body, row.ResponsibleMemberID.String,
		row.Completed, row.ResponsibleName, row.ResponsibleArchived, row.CreatedAt, row.RetroTitle,
		row.RetroCreatedAt, row.RetroPhase, row.RetroFacilitatorMemberID, row.ItemNumber)
}

func (r RetroRepository) SetActionItemCompleted(ctx context.Context, teamID, itemID domain.ID, completed bool) error {
	value := int64(0)
	if completed {
		value = 1
	}
	rows, err := sqlcgen.New(r.db).SetActionItemCompleted(ctx, sqlcgen.SetActionItemCompletedParams{
		Completed: value, TeamID: string(teamID), ID: string(itemID),
	})
	if err != nil {
		return fmt.Errorf("set team action item completion: %w", err)
	}
	if rows == 0 {
		return app.ErrActionItemNotFound
	}
	return nil
}

func mapTeamActionItemFields(id, teamID, retroID, body, responsibleMemberID string, completed int64, responsibleName string,
	responsibleArchived int64, createdAtValue, retroTitle, retroCreatedAtValue, retroPhase, retroFacilitatorMemberID string, number int64) (domain.ActionItem, error) {
	createdAt, err := parseTime(createdAtValue)
	if err != nil {
		return domain.ActionItem{}, fmt.Errorf("parse action item creation time: %w", err)
	}
	retroCreatedAt, err := parseTime(retroCreatedAtValue)
	if err != nil {
		return domain.ActionItem{}, fmt.Errorf("parse action item retrospective time: %w", err)
	}
	return domain.ActionItem{
		ID: domain.ID(id), TeamID: domain.ID(teamID), RetroID: domain.ID(retroID),
		Body: body, ResponsibleMemberID: domain.ID(responsibleMemberID),
		ResponsibleName: responsibleName, ResponsibleArchived: responsibleArchived != 0,
		Completed: completed != 0, CreatedAt: createdAt, RetroTitle: retroTitle,
		RetroCreatedAt: retroCreatedAt, RetroPhase: domain.RetroPhase(retroPhase),
		RetroFacilitatorMemberID: domain.ID(retroFacilitatorMemberID), Number: int(number),
	}, nil
}

func getActionItemMutationState(ctx context.Context, q *sqlcgen.Queries, teamID, retroID, itemID, responsibleMemberID domain.ID) (sqlcgen.GetActionItemMutationStateRow, error) {
	state, err := q.GetActionItemMutationState(ctx, sqlcgen.GetActionItemMutationStateParams{
		TeamID: string(teamID), RetroID: string(retroID),
		ActionItemID: nullableIDTextParam(itemID), ResponsibleMemberID: nullableIDTextParam(responsibleMemberID),
	})
	if errors.Is(err, sql.ErrNoRows) {
		return sqlcgen.GetActionItemMutationStateRow{}, app.ErrNotFound
	}
	if err != nil {
		return sqlcgen.GetActionItemMutationStateRow{}, fmt.Errorf("load action item mutation state: %w", err)
	}
	return state, nil
}

func validateActionItemMutationState(state sqlcgen.GetActionItemMutationStateRow, requireExisting, creating bool) error {
	if state.Phase != string(domain.PhaseDiscussion) {
		return app.ErrActionItemDiscussionUnavailable
	}
	if requireExisting && state.ActionItemExists == 0 {
		return app.ErrActionItemNotFound
	}
	if state.ResponsibleAvailable == 0 {
		return app.ErrActionItemResponsibleUnavailable
	}
	if creating && state.ActionItemCount >= 30 {
		return app.ErrActionItemLimitReached
	}
	return nil
}

func (r RetroRepository) FinishDiscussion(ctx context.Context, teamID, retroID domain.ID) error {
	tx, err := r.db.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("begin discussion completion: %w", err)
	}
	defer func() { _ = tx.Rollback() }()
	q := sqlcgen.New(tx)
	rows, err := q.TransitionDiscussionToResults(ctx, sqlcgen.TransitionDiscussionToResultsParams{
		TeamID: string(teamID), RetroID: string(retroID),
	})
	if err != nil {
		return fmt.Errorf("finish retrospective discussion: %w", err)
	}
	if rows == 0 {
		owned, ownErr := q.TeamOwnsRetrospective(ctx, sqlcgen.TeamOwnsRetrospectiveParams{TeamID: string(teamID), RetroID: string(retroID)})
		if ownErr != nil {
			return fmt.Errorf("check retrospective before discussion completion: %w", ownErr)
		}
		if !owned {
			return app.ErrNotFound
		}
		return app.ErrDiscussionUnavailable
	}
	if err := q.SaveKudosReactionTotals(ctx, sqlcgen.SaveKudosReactionTotalsParams{TeamID: string(teamID), RetroID: string(retroID)}); err != nil {
		return fmt.Errorf("save kudos reaction totals: %w", err)
	}
	if err := q.DeleteKudosReactionsForResults(ctx, string(retroID)); err != nil {
		return fmt.Errorf("delete kudos reactions after discussion: %w", err)
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("commit retrospective discussion completion: %w", err)
	}
	return nil
}

func (r RetroRepository) EnsureTeamRetrospective(ctx context.Context, teamID, retroID domain.ID) error {
	exists, err := sqlcgen.New(r.db).TeamOwnsRetrospective(ctx, sqlcgen.TeamOwnsRetrospectiveParams{TeamID: string(teamID), RetroID: string(retroID)})
	if err != nil {
		return fmt.Errorf("check retrospective team: %w", err)
	}
	if !exists {
		return app.ErrNotFound
	}
	return nil
}

func (r RetroRepository) CreateCard(ctx context.Context, memberID domain.ID, ownerKey string, card *domain.Card) error {
	tx, err := r.db.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("begin card creation: %w", err)
	}
	defer func() { _ = tx.Rollback() }()
	q := sqlcgen.New(tx)
	allowed, err := q.CardCollectionAllowed(ctx, sqlcgen.CardCollectionAllowedParams{
		RetroID: string(card.RetroID), ColumnID: string(card.ColumnID), MemberID: string(memberID),
	})
	if err != nil {
		return fmt.Errorf("validate card collection phase and column: %w", err)
	}
	if !allowed {
		return app.ErrNotFound
	}
	count, err := q.CountCardsByRetro(ctx, string(card.RetroID))
	if err != nil {
		return fmt.Errorf("count cards before creation: %w", err)
	}
	if count >= app.MaxCardsPerRetro {
		return app.ErrRetroCapacity
	}
	if err := incrementQuota(ctx, q, card.RetroID, ownerKey, card.ColumnID, app.MaxCardsPerMemberPerColumn); err != nil {
		return err
	}
	if err := q.InsertCard(ctx, sqlcgen.InsertCardParams{
		ID: string(card.ID), RetroID: string(card.RetroID), ColumnID: string(card.ColumnID),
		Body: card.Body, OwnerTag: textParam(card.OwnerTag),
	}); err != nil {
		return fmt.Errorf("insert retrospective card: %w", err)
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("commit card creation: %w", err)
	}
	return nil
}

func (r RetroRepository) ListCardOwnerTags(ctx context.Context, teamID, retroID domain.ID) ([]domain.EntryOwnerTag, error) {
	rows, err := sqlcgen.New(r.db).ListCardOwnerTags(ctx, sqlcgen.ListCardOwnerTagsParams{TeamID: string(teamID), RetroID: string(retroID)})
	if err != nil {
		return nil, fmt.Errorf("query retrospective card owner tags: %w", err)
	}
	var entries []domain.EntryOwnerTag
	for _, row := range rows {
		entries = append(entries, domain.EntryOwnerTag{ID: domain.ID(row.ID), OwnerTag: row.OwnerTag})
	}
	return entries, nil
}

func (r RetroRepository) ListOwnedCards(ctx context.Context, teamID, retroID domain.ID, ids []domain.ID) ([]domain.Card, error) {
	if len(ids) == 0 {
		return nil, nil
	}
	idStrings := make([]string, len(ids))
	for i, id := range ids {
		idStrings[i] = string(id)
	}
	rows, err := sqlcgen.New(r.db).ListOwnedCards(ctx, sqlcgen.ListOwnedCardsParams{TeamID: string(teamID), RetroID: string(retroID), Ids: idStrings})
	if err != nil {
		return nil, fmt.Errorf("query owned retrospective cards: %w", err)
	}
	var cards []domain.Card
	for _, row := range rows {
		cards = append(cards, mapCard(row.ID, row.RetroID, row.ColumnID, row.Body, row.Position))
	}
	return cards, nil
}

func (r RetroRepository) UpdateOwnedCard(ctx context.Context, memberID, retroID, cardID domain.ID, ownerTag, body string) error {
	tx, err := r.db.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("begin owned card update: %w", err)
	}
	defer func() { _ = tx.Rollback() }()
	q := sqlcgen.New(tx)
	count, err := q.UpdateOwnedCard(ctx, sqlcgen.UpdateOwnedCardParams{
		Body: body, RetroID: string(retroID), CardID: string(cardID), OwnerTag: textParam(ownerTag), MemberID: string(memberID),
	})
	if operationErr := requireAffectedRow(count, err); errors.Is(operationErr, app.ErrNotFound) {
		return app.ErrNotFound
	} else if operationErr != nil {
		return fmt.Errorf("update owned retrospective card: %w", operationErr)
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("commit owned card update: %w", err)
	}
	return nil
}

func (r RetroRepository) DeleteOwnedCard(ctx context.Context, memberID, retroID, cardID domain.ID, ownerKey, ownerTag string) error {
	tx, err := r.db.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("begin owned card deletion: %w", err)
	}
	defer func() { _ = tx.Rollback() }()
	q := sqlcgen.New(tx)
	columnID, err := q.DeleteOwnedCard(ctx, sqlcgen.DeleteOwnedCardParams{
		RetroID: string(retroID), CardID: string(cardID), OwnerTag: textParam(ownerTag), MemberID: string(memberID),
	})
	if errors.Is(err, sql.ErrNoRows) {
		return app.ErrNotFound
	}
	if err != nil {
		return fmt.Errorf("delete owned retrospective card: %w", err)
	}
	if err := decrementQuota(ctx, q, retroID, ownerKey, domain.ID(columnID)); err != nil {
		return err
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("commit owned card deletion: %w", err)
	}
	return nil
}

func (r RetroRepository) DeleteModeratedEntry(ctx context.Context, teamID, retroID, entryID domain.ID, kind app.ModeratedEntryKind) error {
	tx, err := r.db.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("begin moderated entry deletion: %w", err)
	}
	defer func() { _ = tx.Rollback() }()
	q := sqlcgen.New(tx)

	var phase string
	var recipientID domain.ID
	switch kind {
	case app.ModeratedCard:
		phase, err = q.GetModeratedCardPhase(ctx, sqlcgen.GetModeratedCardPhaseParams{
			TeamID: string(teamID), RetroID: string(retroID), CardID: string(entryID),
		})
	case app.ModeratedKudos:
		var row sqlcgen.GetModeratedKudosRow
		row, err = q.GetModeratedKudos(ctx, sqlcgen.GetModeratedKudosParams{
			TeamID: string(teamID), RetroID: string(retroID), KudosID: string(entryID),
		})
		phase = row.Phase
		recipientID = domain.ID(row.RecipientMemberID)
	default:
		return app.ErrInvalidModeratedEntry
	}
	if errors.Is(err, sql.ErrNoRows) {
		return app.ErrModeratedEntryNotFound
	}
	if err != nil {
		return fmt.Errorf("find moderated retrospective entry: %w", err)
	}
	if !moderationPhaseAllowsDelete(domain.RetroPhase(phase)) {
		return app.ErrModeratedEntryUnavailable
	}

	params := sqlcgen.DeleteModeratedCardParams{RetroID: string(retroID), TeamID: string(teamID), CardID: string(entryID)}
	switch kind {
	case app.ModeratedCard:
		if err := q.DeleteModeratedCardThemeAssociation(ctx, sqlcgen.DeleteModeratedCardThemeAssociationParams{
			RetroID: string(retroID), TeamID: string(teamID), CardID: string(entryID),
		}); err != nil {
			return fmt.Errorf("remove moderated card from its theme: %w", err)
		}
		if err := q.DeleteModeratedCardVotes(ctx, sqlcgen.DeleteModeratedCardVotesParams{
			RetroID: string(retroID), TeamID: string(teamID), CardID: textParam(string(entryID)),
		}); err != nil {
			return fmt.Errorf("delete moderated card votes: %w", err)
		}
		if err := q.DeleteVotesForEmptyModeratedThemes(ctx, sqlcgen.DeleteVotesForEmptyModeratedThemesParams{
			RetroID: string(retroID), TeamID: string(teamID),
		}); err != nil {
			return fmt.Errorf("delete votes for empty moderated themes: %w", err)
		}
		if err := q.DeleteEmptyModeratedThemes(ctx, sqlcgen.DeleteEmptyModeratedThemesParams{
			RetroID: string(retroID), TeamID: string(teamID),
		}); err != nil {
			return fmt.Errorf("delete empty moderated themes: %w", err)
		}
		rows, err := q.DeleteModeratedCard(ctx, params)
		if operationErr := requireAffectedRow(rows, err); errors.Is(operationErr, app.ErrNotFound) {
			return app.ErrModeratedEntryNotFound
		} else if operationErr != nil {
			return fmt.Errorf("delete moderated card: %w", operationErr)
		}
	case app.ModeratedKudos:
		rows, err := q.DeleteModeratedKudos(ctx, sqlcgen.DeleteModeratedKudosParams{
			TeamID: string(teamID), RetroID: string(retroID), KudosID: string(entryID),
		})
		if operationErr := requireAffectedRow(rows, err); errors.Is(operationErr, app.ErrNotFound) {
			return app.ErrModeratedEntryNotFound
		} else if operationErr != nil {
			return fmt.Errorf("delete moderated kudos message: %w", operationErr)
		}
		if err := q.DeleteVotesForRemovedKudosRecipient(ctx, sqlcgen.DeleteVotesForRemovedKudosRecipientParams{
			RetroID: string(retroID), RecipientID: string(recipientID), TeamID: string(teamID),
		}); err != nil {
			return fmt.Errorf("delete votes for empty kudos recipient: %w", err)
		}
		if err := q.DeleteVoteTotalsForRemovedKudosRecipient(ctx, sqlcgen.DeleteVoteTotalsForRemovedKudosRecipientParams{
			RetroID: string(retroID), RecipientID: string(recipientID), TeamID: string(teamID),
		}); err != nil {
			return fmt.Errorf("delete vote totals for empty kudos recipient: %w", err)
		}
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("commit moderated entry deletion: %w", err)
	}
	return nil
}

func moderationPhaseAllowsDelete(phase domain.RetroPhase) bool {
	switch phase {
	case domain.PhaseGrouping:
		return true
	default:
		return false
	}
}

func (r RetroRepository) CreateKudos(ctx context.Context, senderID domain.ID, ownerKey, pairKey string, item *domain.Kudos) error {
	tx, err := r.db.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("begin kudos creation: %w", err)
	}
	defer func() { _ = tx.Rollback() }()
	q := sqlcgen.New(tx)
	allowed, err := q.KudosCollectionAllowed(ctx, sqlcgen.KudosCollectionAllowedParams{
		SenderID: string(senderID), RecipientID: string(item.RecipientMemberID), RetroID: string(item.RetroID), ColumnID: string(item.ColumnID),
	})
	if err != nil {
		return fmt.Errorf("validate kudos collection rules: %w", err)
	}
	if !allowed {
		return app.ErrNotFound
	}
	if operationErr := insertKudosPair(ctx, q, item.RetroID, pairKey); operationErr != nil {
		return operationErr
	}
	count, err := q.CountKudosForRetro(ctx, string(item.RetroID))
	if err != nil {
		return fmt.Errorf("count kudos before creation: %w", err)
	}
	if count >= app.MaxKudosPerRetro {
		return app.ErrRetroCapacity
	}
	if err := incrementQuota(ctx, q, item.RetroID, ownerKey, item.ColumnID, app.MaxKudosPerMember); err != nil {
		return err
	}
	if err := q.InsertKudos(ctx, sqlcgen.InsertKudosParams{
		ID: string(item.ID), RetroID: string(item.RetroID), ColumnID: string(item.ColumnID),
		RecipientID: string(item.RecipientMemberID), Message: item.Message, OwnerTag: textParam(item.OwnerTag),
	}); err != nil {
		return fmt.Errorf("insert retrospective kudos: %w", err)
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("commit kudos creation: %w", err)
	}
	return nil
}

func (r RetroRepository) ListKudosOwnerTags(ctx context.Context, teamID, retroID domain.ID) ([]domain.EntryOwnerTag, error) {
	rows, err := sqlcgen.New(r.db).ListKudosOwnerTags(ctx, sqlcgen.ListKudosOwnerTagsParams{TeamID: string(teamID), RetroID: string(retroID)})
	if err != nil {
		return nil, fmt.Errorf("query retrospective kudos owner tags: %w", err)
	}
	var entries []domain.EntryOwnerTag
	for _, row := range rows {
		entries = append(entries, domain.EntryOwnerTag{ID: domain.ID(row.ID), OwnerTag: row.OwnerTag})
	}
	return entries, nil
}

func (r RetroRepository) ListOwnedKudos(ctx context.Context, teamID, retroID domain.ID, ids []domain.ID) ([]domain.Kudos, error) {
	if len(ids) == 0 {
		return nil, nil
	}
	idStrings := make([]string, len(ids))
	for i, id := range ids {
		idStrings[i] = string(id)
	}
	rows, err := sqlcgen.New(r.db).ListOwnedKudos(ctx, sqlcgen.ListOwnedKudosParams{TeamID: string(teamID), RetroID: string(retroID), Ids: idStrings})
	if err != nil {
		return nil, fmt.Errorf("query owned retrospective kudos: %w", err)
	}
	var items []domain.Kudos
	for i := range rows {
		row := rows[i]
		items = append(items, mapKudos(row.ID, row.RetroID, row.ColumnID, row.RecipientMemberID,
			row.DisplayName, row.RecipientColor, row.Message, row.Position, row.VoteCount))
	}
	return items, nil
}

func (r RetroRepository) UpdateOwnedKudos(ctx context.Context, memberID, retroID, kudosID domain.ID, ownerTag string, keyForRecipient func(domain.ID) string, recipientID, message string) error {
	tx, err := r.db.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("begin owned kudos update: %w", err)
	}
	defer func() { _ = tx.Rollback() }()
	q := sqlcgen.New(tx)
	oldRecipientID, err := q.FindOwnedKudosForUpdate(ctx, sqlcgen.FindOwnedKudosForUpdateParams{
		MemberID: string(memberID), RetroID: string(retroID), KudosID: string(kudosID), OwnerTag: textParam(ownerTag),
	})
	if errors.Is(err, sql.ErrNoRows) {
		return app.ErrNotFound
	}
	if err != nil {
		return fmt.Errorf("find owned retrospective kudos: %w", err)
	}
	oldPairKey := keyForRecipient(domain.ID(oldRecipientID))
	newPairKey := keyForRecipient(domain.ID(recipientID))
	if operationErr := deleteKudosPair(ctx, q, retroID, oldPairKey); operationErr != nil {
		return operationErr
	}
	if operationErr := insertKudosPair(ctx, q, retroID, newPairKey); operationErr != nil {
		return operationErr
	}
	count, err := q.UpdateOwnedKudos(ctx, sqlcgen.UpdateOwnedKudosParams{
		RecipientID: recipientID, Message: message, RetroID: string(retroID), KudosID: string(kudosID),
		OwnerTag: textParam(ownerTag), OldRecipientID: oldRecipientID, MemberID: string(memberID),
	})
	if operationErr := requireAffectedRow(count, err); errors.Is(operationErr, app.ErrNotFound) {
		return app.ErrNotFound
	} else if operationErr != nil {
		return fmt.Errorf("update owned retrospective kudos: %w", operationErr)
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("commit owned kudos update: %w", err)
	}
	return nil
}

func (r RetroRepository) DeleteOwnedKudos(ctx context.Context, memberID, retroID, kudosID domain.ID, ownerKey, ownerTag string, keyForRecipient func(domain.ID) string) error {
	tx, err := r.db.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("begin owned kudos deletion: %w", err)
	}
	defer func() { _ = tx.Rollback() }()
	q := sqlcgen.New(tx)
	row, err := q.DeleteOwnedKudos(ctx, sqlcgen.DeleteOwnedKudosParams{
		RetroID: string(retroID), KudosID: string(kudosID), OwnerTag: textParam(ownerTag), MemberID: string(memberID),
	})
	if errors.Is(err, sql.ErrNoRows) {
		return app.ErrNotFound
	}
	if err != nil {
		return fmt.Errorf("delete owned retrospective kudos: %w", err)
	}
	if err := deleteKudosPair(ctx, q, retroID, keyForRecipient(domain.ID(row.RecipientMemberID))); err != nil {
		return err
	}
	if err := decrementQuota(ctx, q, retroID, ownerKey, domain.ID(row.ColumnID)); err != nil {
		return err
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("commit owned kudos deletion: %w", err)
	}
	return nil
}

func (r RetroRepository) ChangeKudosReaction(ctx context.Context, teamID, retroID, memberID, kudosID domain.ID, kind app.KudosReactionKind, reactionKey string, add bool) (bool, domain.RetroPhase, error) {
	tx, err := r.db.BeginTx(ctx, nil)
	if err != nil {
		return false, "", fmt.Errorf("begin kudos reaction change: %w", err)
	}
	defer func() { _ = tx.Rollback() }()
	q := sqlcgen.New(tx)
	var rows int64
	if add {
		rows, err = q.InsertKudosReaction(ctx, sqlcgen.InsertKudosReactionParams{
			TeamID: string(teamID), RetroID: string(retroID), MemberID: string(memberID),
			KudosID: string(kudosID), Kind: string(kind), ReactionKey: reactionKey,
		})
	} else {
		rows, err = q.DeleteKudosReaction(ctx, sqlcgen.DeleteKudosReactionParams{
			TeamID: string(teamID), RetroID: string(retroID), MemberID: string(memberID),
			KudosID: string(kudosID), Kind: string(kind), ReactionKey: reactionKey,
		})
	}
	if err != nil {
		return false, "", fmt.Errorf("change kudos reaction: %w", err)
	}
	phase, err := q.ValidateKudosReaction(ctx, sqlcgen.ValidateKudosReactionParams{
		TeamID: string(teamID), RetroID: string(retroID), MemberID: string(memberID), KudosID: string(kudosID),
	})
	if errors.Is(err, sql.ErrNoRows) {
		return false, "", app.ErrKudosReactionUnavailable
	}
	if err != nil {
		return false, "", fmt.Errorf("validate kudos reaction target: %w", err)
	}
	if err := tx.Commit(); err != nil {
		return false, "", fmt.Errorf("commit kudos reaction change: %w", err)
	}
	return rows > 0, domain.RetroPhase(phase), nil
}

func (r RetroRepository) ListOwnKudosReactions(ctx context.Context, teamID, retroID domain.ID, lookups []app.KudosReactionLookup) ([]app.KudosReactionRow, error) {
	if len(lookups) == 0 {
		return nil, nil
	}
	kudosIDs := make([]string, 0, len(lookups))
	reactionKeys := make([]string, 0, len(lookups))
	for _, lookup := range lookups {
		kudosIDs = append(kudosIDs, string(lookup.KudosID))
		reactionKeys = append(reactionKeys, lookup.ReactionKey)
	}
	rows, err := sqlcgen.New(r.db).ListOwnKudosReactions(ctx, sqlcgen.ListOwnKudosReactionsParams{
		TeamID: string(teamID), RetroID: string(retroID), KudosIds: kudosIDs, ReactionKeys: reactionKeys,
	})
	if err != nil {
		return nil, fmt.Errorf("query own kudos reactions: %w", err)
	}
	result := make([]app.KudosReactionRow, 0, len(rows))
	for _, row := range rows {
		result = append(result, app.KudosReactionRow{KudosID: domain.ID(row.KudosID), Kind: app.KudosReactionKind(row.Kind), ReactionKey: row.ReactionKey})
	}
	return result, nil
}

func (r RetroRepository) ListKudosReactionTotals(ctx context.Context, teamID, retroID domain.ID, kudosIDs []domain.ID) ([]app.KudosReactionTotal, error) {
	if len(kudosIDs) == 0 {
		return nil, nil
	}
	ids := make([]string, 0, len(kudosIDs))
	for _, id := range kudosIDs {
		ids = append(ids, string(id))
	}
	rows, err := sqlcgen.New(r.db).ListKudosReactionTotals(ctx, sqlcgen.ListKudosReactionTotalsParams{
		TeamID: string(teamID), RetroID: string(retroID), KudosIds: ids,
	})
	if err != nil {
		return nil, fmt.Errorf("query kudos reaction totals: %w", err)
	}
	result := make([]app.KudosReactionTotal, 0, len(rows))
	for _, row := range rows {
		result = append(result, app.KudosReactionTotal{KudosID: domain.ID(row.KudosID), Kind: app.KudosReactionKind(row.Kind), Count: int(row.ReactionCount)})
	}
	return result, nil
}

func (r RetroRepository) QuotaUsage(ctx context.Context, retroID domain.ID, ownerKey string) (map[domain.ID]int, error) {
	rows, err := sqlcgen.New(r.db).GetQuotaUsage(ctx, sqlcgen.GetQuotaUsageParams{RetroID: string(retroID), OwnerKey: ownerKey})
	if err != nil {
		return nil, fmt.Errorf("query participant entry quota: %w", err)
	}
	usage := make(map[domain.ID]int, len(rows))
	for _, row := range rows {
		usage[domain.ID(row.ColumnID)] = int(row.Used)
	}
	return usage, nil
}

func (r RetroRepository) CollectionProgress(ctx context.Context, retroID domain.ID) (app.CollectionProgress, error) {
	row, err := sqlcgen.New(r.db).GetCollectionProgress(ctx, string(retroID))
	if err != nil {
		return app.CollectionProgress{}, fmt.Errorf("query retrospective collection progress: %w", err)
	}
	return app.CollectionProgress{Contributors: int(row.Contributors), Participants: int(row.Participants)}, nil
}

func incrementQuota(ctx context.Context, q *sqlcgen.Queries, retroID domain.ID, ownerKey string, columnID domain.ID, limit int) error {
	// В quotas.sql sqlc не поддерживает именованный параметр в WHERE секции UPSERT, поэтому ?4 ссылается на max_used, четвёртый параметр запроса. Граничное поведение проверяет TestIncrementQuotaRejectsTheFirstEntryBeyondTheLimit.
	_, err := q.IncrementQuota(ctx, sqlcgen.IncrementQuotaParams{
		RetroID: string(retroID), OwnerKey: ownerKey, ColumnID: string(columnID), MaxUsed: int64(limit),
	})
	if errors.Is(err, sql.ErrNoRows) {
		return app.ErrEntryLimit
	}
	if err != nil {
		return fmt.Errorf("increment participant entry quota: %w", err)
	}
	return nil
}

func decrementQuota(ctx context.Context, q *sqlcgen.Queries, retroID domain.ID, ownerKey string, columnID domain.ID) error {
	_, err := q.DecrementQuota(ctx, sqlcgen.DecrementQuotaParams{RetroID: string(retroID), OwnerKey: ownerKey, ColumnID: string(columnID)})
	if errors.Is(err, sql.ErrNoRows) {
		return app.ErrNotFound
	}
	if err != nil {
		return fmt.Errorf("decrement participant entry quota: %w", err)
	}
	return nil
}

func insertKudosPair(ctx context.Context, q *sqlcgen.Queries, retroID domain.ID, pairKey string) error {
	inserted, err := q.InsertKudosPair(ctx, sqlcgen.InsertKudosPairParams{RetroID: string(retroID), PairKey: pairKey})
	if err != nil {
		return fmt.Errorf("insert kudos recipient pair: %w", err)
	}
	if inserted == 0 {
		return app.ErrKudosRecipientAlreadyNoted
	}
	return nil
}

func deleteKudosPair(ctx context.Context, q *sqlcgen.Queries, retroID domain.ID, pairKey string) error {
	deleted, err := q.DeleteKudosPair(ctx, sqlcgen.DeleteKudosPairParams{RetroID: string(retroID), PairKey: pairKey})
	if err != nil {
		return fmt.Errorf("delete kudos recipient pair: %w", err)
	}
	if deleted != 1 {
		return errKudosPairMissing
	}
	return nil
}

func (r RetroRepository) RevealCards(ctx context.Context, teamID, retroID domain.ID, shuffle func([]domain.ID) error) error {
	tx, err := r.db.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("begin card reveal: %w", err)
	}
	defer func() { _ = tx.Rollback() }()
	q := sqlcgen.New(tx)
	claimed, err := q.ClaimRetrospectiveForReveal(ctx, sqlcgen.ClaimRetrospectiveForRevealParams{TeamID: string(teamID), RetroID: string(retroID)})
	if operationErr := requireAffectedRow(claimed, err); operationErr != nil {
		return operationErr
	}
	cardIDs, err := q.ListCardIDsForReveal(ctx, string(retroID))
	if err != nil {
		return fmt.Errorf("query cards for reveal validation: %w", err)
	}
	cards := make([]domain.ID, len(cardIDs))
	for i, id := range cardIDs {
		cards[i] = domain.ID(id)
	}
	if shuffleErr := shuffle(cards); shuffleErr != nil {
		return fmt.Errorf("shuffle cards for reveal: %w", shuffleErr)
	}
	for position, id := range cards {
		if operationErr := q.SetRevealedCardPosition(ctx, sqlcgen.SetRevealedCardPositionParams{Position: sql.NullInt64{Int64: int64(position), Valid: true}, RetroID: string(retroID), CardID: string(id)}); operationErr != nil {
			return fmt.Errorf("set revealed card position: %w", operationErr)
		}
	}
	kudosIDs, err := q.ListKudosIDsForReveal(ctx, string(retroID))
	if err != nil {
		return fmt.Errorf("query kudos for reveal: %w", err)
	}
	kudos := make([]domain.ID, len(kudosIDs))
	for i, id := range kudosIDs {
		kudos[i] = domain.ID(id)
	}
	if shuffleErr := shuffle(kudos); shuffleErr != nil {
		return fmt.Errorf("shuffle kudos for reveal: %w", shuffleErr)
	}
	for position, id := range kudos {
		if operationErr := q.SetRevealedKudosPosition(ctx, sqlcgen.SetRevealedKudosPositionParams{Position: sql.NullInt64{Int64: int64(position), Valid: true}, RetroID: string(retroID), KudosID: string(id)}); operationErr != nil {
			return fmt.Errorf("set revealed kudos position: %w", operationErr)
		}
	}
	if operationErr := q.ClearCardOwnerTags(ctx, string(retroID)); operationErr != nil {
		return fmt.Errorf("clear card owner tags after reveal: %w", operationErr)
	}
	if operationErr := q.ClearKudosOwnerTags(ctx, string(retroID)); operationErr != nil {
		return fmt.Errorf("clear kudos owner tags after reveal: %w", operationErr)
	}
	if operationErr := q.ClearEntryQuotas(ctx, string(retroID)); operationErr != nil {
		return fmt.Errorf("clear entry quotas after reveal: %w", operationErr)
	}
	if operationErr := q.ClearKudosPairs(ctx, string(retroID)); operationErr != nil {
		return fmt.Errorf("clear kudos recipient pairs after reveal: %w", operationErr)
	}
	updated, err := q.SetGroupingPhase(ctx, sqlcgen.SetGroupingPhaseParams{TeamID: string(teamID), RetroID: string(retroID)})
	if operationErr := requireAffectedRow(updated, err); operationErr != nil {
		return operationErr
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("commit card reveal: %w", err)
	}
	return nil
}

func (r RetroRepository) GroupEntries(ctx context.Context, teamID, retroID, newThemeID domain.ID, source, target app.GroupingEntry) error {
	tx, err := r.db.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("begin card grouping: %w", err)
	}
	defer func() { _ = tx.Rollback() }()
	q := sqlcgen.New(tx)
	if phaseErr := requireGroupingPhase(ctx, q, teamID, retroID); phaseErr != nil {
		return phaseErr
	}

	var oldThemeIDs []domain.ID
	switch {
	case source.Kind == app.GroupingCard && target.Kind == app.GroupingCard:
		cards, err := groupingCards(ctx, q, teamID, retroID, source.ID, target.ID)
		if err != nil {
			return err
		}
		first, second := cards[source.ID], cards[target.ID]
		if first.ColumnID != second.ColumnID || (first.ThemeID != "" && first.ThemeID == second.ThemeID) {
			return app.ErrInvalidGrouping
		}
		if second.ThemeID == "" {
			if err := q.InsertTheme(ctx, sqlcgen.InsertThemeParams{
				ID: string(newThemeID), RetroID: string(retroID), ColumnID: string(first.ColumnID), Position: int64(min(first.Position, second.Position)),
			}); err != nil {
				return fmt.Errorf("create retrospective group: %w", err)
			}
			if err := q.InsertThemeCard(ctx, sqlcgen.InsertThemeCardParams{RetroID: string(retroID), CardID: string(target.ID), ThemeID: string(newThemeID)}); err != nil {
				return fmt.Errorf("add target card to group: %w", err)
			}
			if err := moveCardToTheme(ctx, q, retroID, source.ID, first.ThemeID, newThemeID); err != nil {
				return err
			}
			if first.ThemeID != "" {
				oldThemeIDs = append(oldThemeIDs, first.ThemeID)
			}
		} else {
			if err := moveCardToTheme(ctx, q, retroID, source.ID, first.ThemeID, second.ThemeID); err != nil {
				return err
			}
			if first.ThemeID != "" {
				oldThemeIDs = append(oldThemeIDs, first.ThemeID)
			}
			if err := updateThemePosition(ctx, q, retroID, second.ThemeID); err != nil {
				return err
			}
		}
	case source.Kind == app.GroupingCard && target.Kind == app.GroupingTheme:
		cards, err := groupingCards(ctx, q, teamID, retroID, source.ID)
		if err != nil {
			return err
		}
		card := cards[source.ID]
		theme, err := groupingTheme(ctx, q, teamID, retroID, target.ID)
		if err != nil {
			return err
		}
		if card.ColumnID != theme.ColumnID || card.ThemeID == target.ID {
			return app.ErrInvalidGrouping
		}
		if err := moveCardToTheme(ctx, q, retroID, source.ID, card.ThemeID, target.ID); err != nil {
			return err
		}
		if card.ThemeID != "" {
			oldThemeIDs = append(oldThemeIDs, card.ThemeID)
		}
		if err := updateThemePosition(ctx, q, retroID, target.ID); err != nil {
			return err
		}
	case source.Kind == app.GroupingTheme && target.Kind == app.GroupingTheme:
		sourceTheme, err := groupingTheme(ctx, q, teamID, retroID, source.ID)
		if err != nil {
			return fmt.Errorf("load source group for merge: %w", err)
		}
		targetTheme, err := groupingTheme(ctx, q, teamID, retroID, target.ID)
		if err != nil {
			return fmt.Errorf("load target group for merge: %w", err)
		}
		if sourceTheme.ColumnID != targetTheme.ColumnID {
			return app.ErrInvalidGrouping
		}
		moved, err := q.MoveThemeCards(ctx, sqlcgen.MoveThemeCardsParams{RetroID: string(retroID), TargetThemeID: string(target.ID), SourceThemeID: string(source.ID)})
		if err != nil {
			return fmt.Errorf("move cards while merging groups: %w", err)
		}
		if moved == 0 {
			return app.ErrNotFound
		}
		if err := deleteTheme(ctx, q, retroID, source.ID); err != nil {
			return err
		}
		if err := updateThemePosition(ctx, q, retroID, target.ID); err != nil {
			return err
		}
	default:
		return app.ErrInvalidGrouping
	}

	for _, themeID := range oldThemeIDs {
		if err := cleanupTheme(ctx, q, retroID, themeID); err != nil {
			return err
		}
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("commit card grouping: %w", err)
	}
	return nil
}

func (r RetroRepository) RemoveCardFromGroup(ctx context.Context, teamID, retroID, themeID, cardID domain.ID) error {
	tx, err := r.db.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("begin card removal from group: %w", err)
	}
	defer func() { _ = tx.Rollback() }()
	q := sqlcgen.New(tx)
	if phaseErr := requireGroupingPhase(ctx, q, teamID, retroID); phaseErr != nil {
		return phaseErr
	}
	cards, err := groupingCards(ctx, q, teamID, retroID, cardID)
	if err != nil {
		return err
	}
	card := cards[cardID]
	if card.ThemeID != themeID {
		return app.ErrNotFound
	}
	deleted, err := q.DeleteThemeCard(ctx, sqlcgen.DeleteThemeCardParams{RetroID: string(retroID), CardID: string(cardID)})
	if operationErr := requireAffectedRow(deleted, err); errors.Is(operationErr, app.ErrNotFound) {
		return app.ErrNotFound
	} else if operationErr != nil {
		return fmt.Errorf("remove card from group: %w", operationErr)
	}
	if err := cleanupTheme(ctx, q, retroID, themeID); err != nil {
		return err
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("commit card removal from group: %w", err)
	}
	return nil
}

func (r RetroRepository) UpdateGroupTitle(ctx context.Context, teamID, retroID, themeID domain.ID, title string) error {
	tx, err := r.db.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("begin group title update: %w", err)
	}
	defer func() { _ = tx.Rollback() }()
	q := sqlcgen.New(tx)
	if phaseErr := requireGroupingPhase(ctx, q, teamID, retroID); phaseErr != nil {
		return phaseErr
	}
	if _, groupErr := groupingTheme(ctx, q, teamID, retroID, themeID); groupErr != nil {
		return groupErr
	}
	updated, err := q.UpdateThemeTitle(ctx, sqlcgen.UpdateThemeTitleParams{RetroID: string(retroID), ThemeID: string(themeID), Title: title})
	if operationErr := requireAffectedRow(updated, err); errors.Is(operationErr, app.ErrNotFound) {
		return app.ErrNotFound
	} else if operationErr != nil {
		return fmt.Errorf("update group title: %w", operationErr)
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("commit group title update: %w", err)
	}
	return nil
}

type groupingCardState struct {
	ColumnID domain.ID
	ThemeID  domain.ID
	Position int
}

func requireGroupingPhase(ctx context.Context, q *sqlcgen.Queries, teamID, retroID domain.ID) error {
	phase, err := q.GetGroupingRetroPhase(ctx, sqlcgen.GetGroupingRetroPhaseParams{TeamID: string(teamID), RetroID: string(retroID)})
	if errors.Is(err, sql.ErrNoRows) {
		return app.ErrNotFound
	}
	if err != nil {
		return fmt.Errorf("read retrospective phase for grouping: %w", err)
	}
	if domain.RetroPhase(phase) != domain.PhaseGrouping {
		return app.ErrGroupingUnavailable
	}
	return nil
}

func groupingCards(ctx context.Context, q *sqlcgen.Queries, teamID, retroID domain.ID, ids ...domain.ID) (map[domain.ID]groupingCardState, error) {
	if len(ids) == 0 {
		return nil, app.ErrInvalidGrouping
	}
	cardIDs := make([]string, len(ids))
	for index, id := range ids {
		cardIDs[index] = string(id)
	}
	rows, err := q.GetGroupingCards(ctx, sqlcgen.GetGroupingCardsParams{TeamID: string(teamID), RetroID: string(retroID), CardIds: cardIDs})
	if err != nil {
		return nil, fmt.Errorf("load cards for grouping: %w", err)
	}
	if len(rows) != len(ids) {
		return nil, app.ErrNotFound
	}
	result := make(map[domain.ID]groupingCardState, len(rows))
	for _, row := range rows {
		position := 0
		if row.Position.Valid {
			position = int(row.Position.Int64)
		}
		result[domain.ID(row.CardID)] = groupingCardState{ColumnID: domain.ID(row.ColumnID), ThemeID: domain.ID(row.ThemeID), Position: position}
	}
	return result, nil
}

func groupingTheme(ctx context.Context, q *sqlcgen.Queries, teamID, retroID, themeID domain.ID) (domain.Theme, error) {
	row, err := q.GetGroupingTheme(ctx, sqlcgen.GetGroupingThemeParams{TeamID: string(teamID), RetroID: string(retroID), ThemeID: string(themeID)})
	if errors.Is(err, sql.ErrNoRows) {
		return domain.Theme{}, app.ErrNotFound
	}
	if err != nil {
		return domain.Theme{}, fmt.Errorf("load group for grouping: %w", err)
	}
	return domain.Theme{ID: domain.ID(row.ID), ColumnID: domain.ID(row.ColumnID), Position: int(row.Position)}, nil
}

func moveCardToTheme(ctx context.Context, q *sqlcgen.Queries, retroID, cardID, sourceThemeID, targetThemeID domain.ID) error {
	if sourceThemeID == "" {
		if err := q.InsertThemeCard(ctx, sqlcgen.InsertThemeCardParams{RetroID: string(retroID), CardID: string(cardID), ThemeID: string(targetThemeID)}); err != nil {
			return fmt.Errorf("add card to group: %w", err)
		}
		return nil
	}
	if sourceThemeID == targetThemeID {
		return app.ErrInvalidGrouping
	}
	updated, err := q.MoveThemeCard(ctx, sqlcgen.MoveThemeCardParams{RetroID: string(retroID), CardID: string(cardID), ThemeID: string(targetThemeID)})
	if operationErr := requireAffectedRow(updated, err); operationErr != nil {
		return fmt.Errorf("move card between groups: %w", operationErr)
	}
	return nil
}

func cleanupTheme(ctx context.Context, q *sqlcgen.Queries, retroID, themeID domain.ID) error {
	cardIDs, err := q.ListThemeCardIDs(ctx, sqlcgen.ListThemeCardIDsParams{RetroID: string(retroID), ThemeID: string(themeID)})
	if err != nil {
		return fmt.Errorf("inspect group after card move: %w", err)
	}
	if len(cardIDs) <= 1 {
		if len(cardIDs) == 1 {
			if _, err := q.DeleteThemeCard(ctx, sqlcgen.DeleteThemeCardParams{RetroID: string(retroID), CardID: cardIDs[0]}); err != nil {
				return fmt.Errorf("remove final card from group: %w", err)
			}
		}
		return deleteTheme(ctx, q, retroID, themeID)
	}
	return updateThemePosition(ctx, q, retroID, themeID)
}

func deleteTheme(ctx context.Context, q *sqlcgen.Queries, retroID, themeID domain.ID) error {
	deleted, err := q.DeleteTheme(ctx, sqlcgen.DeleteThemeParams{RetroID: string(retroID), ThemeID: string(themeID)})
	if operationErr := requireAffectedRow(deleted, err); operationErr != nil {
		return fmt.Errorf("delete empty retrospective group: %w", operationErr)
	}
	return nil
}

func updateThemePosition(ctx context.Context, q *sqlcgen.Queries, retroID, themeID domain.ID) error {
	if err := q.UpdateThemePosition(ctx, sqlcgen.UpdateThemePositionParams{RetroID: string(retroID), ThemeID: string(themeID)}); err != nil {
		return fmt.Errorf("update group position: %w", err)
	}
	return nil
}

func mapRetrospective(id, teamID, title, phase, facilitatorID, createdAt string) (domain.Retrospective, error) {
	parsed, err := parseTime(createdAt)
	if err != nil {
		return domain.Retrospective{}, fmt.Errorf("parse retrospective creation time: %w", err)
	}
	return domain.Retrospective{
		ID: domain.ID(id), TeamID: domain.ID(teamID), Title: title, Phase: domain.RetroPhase(phase),
		FacilitatorMemberID: domain.ID(facilitatorID), CreatedAt: parsed,
	}, nil
}

func mapCard(id, retroID, columnID, body string, position sql.NullInt64) domain.Card {
	card := domain.Card{ID: domain.ID(id), RetroID: domain.ID(retroID), ColumnID: domain.ID(columnID), Body: body}
	if position.Valid {
		value := int(position.Int64)
		card.Position = &value
	}
	return card
}

func nullableInt(value sql.NullInt64) *int {
	if !value.Valid {
		return nil
	}
	result := int(value.Int64)
	return &result
}

func (r RetroRepository) StartVoting(ctx context.Context, teamID, retroID domain.ID, budget int) error {
	tx, err := r.db.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("begin voting: %w", err)
	}
	defer func() { _ = tx.Rollback() }()
	q := sqlcgen.New(tx)
	rows, err := q.StartVoting(ctx, sqlcgen.StartVotingParams{Budget: sql.NullInt64{Int64: int64(budget), Valid: true}, TeamID: string(teamID), RetroID: string(retroID)})
	if operationErr := requireAffectedRow(rows, err); operationErr != nil {
		return operationErr
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("commit voting start: %w", err)
	}
	return nil
}

func (r RetroRepository) EnsureVotingMemberKey(ctx context.Context, teamID, retroID, memberID domain.ID, keyCheck string) (bool, error) {
	stored, err := sqlcgen.New(r.db).GetVotingMemberKeyCheck(ctx, sqlcgen.GetVotingMemberKeyCheckParams{
		TeamID: string(teamID), RetroID: string(retroID), MemberID: string(memberID),
	})
	if err == nil {
		return !hmac.Equal([]byte(stored), []byte(keyCheck)), nil
	}
	if !errors.Is(err, sql.ErrNoRows) {
		return false, fmt.Errorf("load voting personal key check: %w", err)
	}

	tx, err := r.db.BeginTx(ctx, nil)
	if err != nil {
		return false, fmt.Errorf("begin voting personal key check: %w", err)
	}
	defer func() { _ = tx.Rollback() }()
	q := sqlcgen.New(tx)
	validMember, err := q.ValidateVotingMember(ctx, sqlcgen.ValidateVotingMemberParams{
		TeamID: string(teamID), RetroID: string(retroID), MemberID: string(memberID),
	})
	if err != nil {
		return false, fmt.Errorf("validate voting member before recording personal key: %w", err)
	}
	if !validMember {
		return false, app.ErrVotingUnavailable
	}
	if insertErr := q.InsertRetroMemberKey(ctx, sqlcgen.InsertRetroMemberKeyParams{
		RetroID: string(retroID), MemberID: string(memberID), KeyCheck: keyCheck,
	}); insertErr != nil {
		return false, fmt.Errorf("record voting personal key: %w", insertErr)
	}
	stored, err = q.GetRetroMemberKeyCheck(ctx, sqlcgen.GetRetroMemberKeyCheckParams{RetroID: string(retroID), MemberID: string(memberID)})
	if err != nil {
		return false, fmt.Errorf("load voting personal key check: %w", err)
	}
	changed := !hmac.Equal([]byte(stored), []byte(keyCheck))
	if err := tx.Commit(); err != nil {
		return false, fmt.Errorf("commit voting personal key check: %w", err)
	}
	return changed, nil
}

func (r RetroRepository) VotingMemberKeyChanged(ctx context.Context, teamID, retroID, memberID domain.ID, keyCheck string) (bool, error) {
	changed, err := sqlcgen.New(r.db).VotingMemberKeyChanged(ctx, sqlcgen.VotingMemberKeyChangedParams{
		TeamID: string(teamID), RetroID: string(retroID), MemberID: string(memberID), KeyCheck: keyCheck,
	})
	if err != nil {
		return false, fmt.Errorf("compare voting personal key: %w", err)
	}
	return changed, nil
}

func ensureVotingPersonalKey(ctx context.Context, q *sqlcgen.Queries, retroID, memberID domain.ID, keyCheck string) error {
	stored, err := q.GetRetroMemberKeyCheck(ctx, sqlcgen.GetRetroMemberKeyCheckParams{RetroID: string(retroID), MemberID: string(memberID)})
	if errors.Is(err, sql.ErrNoRows) {
		return app.ErrVotingBoardNotOpened
	}
	if err != nil {
		return fmt.Errorf("load voting personal key check: %w", err)
	}
	if !hmac.Equal([]byte(stored), []byte(keyCheck)) {
		return app.ErrPersonalKeyChanged
	}
	return nil
}

func (r RetroRepository) ChangeVote(ctx context.Context, teamID, retroID, memberID domain.ID, voterKey, keyCheck string, entry app.VoteEntry, add bool) error {
	return r.changeVote(ctx, teamID, retroID, memberID, voterKey, keyCheck, entry, add, true)
}

func (r RetroRepository) SeedDemoVote(ctx context.Context, teamID, retroID, memberID domain.ID, voterKey string, entry app.VoteEntry, add bool) error {
	return r.changeVote(ctx, teamID, retroID, memberID, voterKey, "", entry, add, false)
}

func (r RetroRepository) changeVote(ctx context.Context, teamID, retroID, memberID domain.ID, voterKey, keyCheck string, entry app.VoteEntry, add, checkPersonalKey bool) error {
	tx, err := r.db.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("begin vote change: %w", err)
	}
	defer func() { _ = tx.Rollback() }()
	q := sqlcgen.New(tx)
	validMember, err := q.ValidateVotingMember(ctx, sqlcgen.ValidateVotingMemberParams{TeamID: string(teamID), RetroID: string(retroID), MemberID: string(memberID)})
	if err != nil {
		return fmt.Errorf("validate voting member: %w", err)
	}
	if !validMember {
		return app.ErrNotFound
	}
	if checkPersonalKey {
		if keyErr := ensureVotingPersonalKey(ctx, q, retroID, memberID, keyCheck); keyErr != nil {
			return keyErr
		}
	}
	var columnID domain.ID
	switch entry.Kind {
	case app.VoteCard:
		id, queryErr := q.ValidateVotingCard(ctx, sqlcgen.ValidateVotingCardParams{TeamID: string(teamID), RetroID: string(retroID), CardID: string(entry.ID)})
		if errors.Is(queryErr, sql.ErrNoRows) {
			return app.ErrNotFound
		}
		if queryErr != nil {
			return fmt.Errorf("validate voting card: %w", queryErr)
		}
		columnID = domain.ID(id)
	case app.VoteTheme:
		id, queryErr := q.ValidateVotingTheme(ctx, sqlcgen.ValidateVotingThemeParams{TeamID: string(teamID), RetroID: string(retroID), ThemeID: string(entry.ID)})
		if errors.Is(queryErr, sql.ErrNoRows) {
			return app.ErrNotFound
		}
		if queryErr != nil {
			return fmt.Errorf("validate voting group: %w", queryErr)
		}
		columnID = domain.ID(id)
	case app.VoteRecipient:
		valid, queryErr := q.ValidateVotingKudosRecipient(ctx, sqlcgen.ValidateVotingKudosRecipientParams{
			MemberID: string(memberID), RecipientID: string(entry.ID), TeamID: string(teamID), RetroID: string(retroID),
		})
		if queryErr != nil {
			return fmt.Errorf("validate kudos vote recipient: %w", queryErr)
		}
		if !valid {
			return app.ErrNotFound
		}
	default:
		return app.ErrNotFound
	}
	if entry.Kind == app.VoteRecipient {
		if add {
			budget, queryErr := q.GetVotingBudget(ctx, sqlcgen.GetVotingBudgetParams{TeamID: string(teamID), RetroID: string(retroID)})
			if queryErr != nil {
				return fmt.Errorf("load kudos vote budget: %w", queryErr)
			}
			recipients, queryErr := q.CountEligibleKudosRecipients(ctx, sqlcgen.CountEligibleKudosRecipientsParams{TeamID: string(teamID), RetroID: string(retroID), MemberID: string(memberID)})
			if queryErr != nil {
				return fmt.Errorf("count eligible kudos recipients: %w", queryErr)
			}
			used, queryErr := q.CountOwnKudosVotes(ctx, sqlcgen.CountOwnKudosVotesParams{RetroID: string(retroID), VoterKey: voterKey})
			if queryErr != nil {
				return fmt.Errorf("count participant kudos votes: %w", queryErr)
			}
			limit := min(int(budget), int(recipients))
			if used >= int64(limit) {
				return app.ErrVoteBudgetExceeded
			}
			rows, queryErr := q.InsertKudosVote(ctx, sqlcgen.InsertKudosVoteParams{RetroID: string(retroID), VoterKey: voterKey, RecipientID: string(entry.ID)})
			if operationErr := requireAffectedRow(rows, queryErr); operationErr != nil {
				return fmt.Errorf("insert kudos vote: %w", operationErr)
			}
		} else {
			rows, queryErr := q.DeleteKudosVote(ctx, sqlcgen.DeleteKudosVoteParams{RetroID: string(retroID), VoterKey: voterKey, RecipientID: string(entry.ID)})
			if operationErr := requireAffectedRow(rows, queryErr); operationErr != nil {
				return fmt.Errorf("delete kudos vote: %w", operationErr)
			}
		}
	} else if add {
		budget, queryErr := q.GetVotingBudget(ctx, sqlcgen.GetVotingBudgetParams{TeamID: string(teamID), RetroID: string(retroID)})
		if queryErr != nil {
			return fmt.Errorf("load column vote budget: %w", queryErr)
		}
		used, queryErr := q.GetVoteTotal(ctx, sqlcgen.GetVoteTotalParams{RetroID: string(retroID), VoterKey: voterKey, ColumnID: string(columnID)})
		if queryErr != nil {
			return fmt.Errorf("count participant column votes: %w", queryErr)
		}
		if used >= budget {
			return app.ErrVoteBudgetExceeded
		}
		if err := changeVoteCount(ctx, q, retroID, columnID, voterKey, entry, true); err != nil {
			return err
		}
	} else if err := changeVoteCount(ctx, q, retroID, columnID, voterKey, entry, false); err != nil {
		return err
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("commit vote change: %w", err)
	}
	return nil
}

func changeVoteCount(ctx context.Context, q *sqlcgen.Queries, retroID, columnID domain.ID, voterKey string, entry app.VoteEntry, add bool) error {
	if entry.Kind == app.VoteCard {
		params := sqlcgen.InsertCardVoteParams{
			RetroID: string(retroID), VoterKey: voterKey, ColumnID: string(columnID),
			CardID: sql.NullString{String: string(entry.ID), Valid: true},
		}
		if add {
			if err := q.InsertCardVote(ctx, params); err != nil {
				return fmt.Errorf("insert card vote: %w", err)
			}
			return nil
		}
		rows, err := q.DeleteCardVote(ctx, sqlcgen.DeleteCardVoteParams{RetroID: params.RetroID, VoterKey: params.VoterKey, CardID: params.CardID})
		if operationErr := requireAffectedRow(rows, err); operationErr != nil {
			return fmt.Errorf("delete card vote: %w", operationErr)
		}
		return nil
	}
	params := sqlcgen.InsertThemeVoteParams{
		RetroID: string(retroID), VoterKey: voterKey, ColumnID: string(columnID),
		ThemeID: sql.NullString{String: string(entry.ID), Valid: true},
	}
	if add {
		if err := q.InsertThemeVote(ctx, params); err != nil {
			return fmt.Errorf("insert group vote: %w", err)
		}
		return nil
	}
	rows, err := q.DeleteThemeVote(ctx, sqlcgen.DeleteThemeVoteParams{RetroID: params.RetroID, VoterKey: params.VoterKey, ThemeID: params.ThemeID})
	if operationErr := requireAffectedRow(rows, err); operationErr != nil {
		return fmt.Errorf("delete group vote: %w", operationErr)
	}
	return nil
}

func (r RetroRepository) SetVotingDone(ctx context.Context, teamID, retroID, memberID domain.ID, done bool) error {
	tx, err := r.db.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("begin voting completion update: %w", err)
	}
	defer func() { _ = tx.Rollback() }()
	q := sqlcgen.New(tx)
	valid, err := q.ValidateVotingMember(ctx, sqlcgen.ValidateVotingMemberParams{TeamID: string(teamID), RetroID: string(retroID), MemberID: string(memberID)})
	if err != nil {
		return fmt.Errorf("validate voting completion: %w", err)
	}
	if !valid {
		return app.ErrNotFound
	}
	if done {
		if err := q.MarkVotingDone(ctx, sqlcgen.MarkVotingDoneParams{RetroID: string(retroID), MemberID: string(memberID), TeamID: string(teamID)}); err != nil {
			return fmt.Errorf("mark voting done: %w", err)
		}
	} else if _, err := q.UnmarkVotingDone(ctx, sqlcgen.UnmarkVotingDoneParams{RetroID: string(retroID), MemberID: string(memberID), TeamID: string(teamID)}); err != nil {
		return fmt.Errorf("unmark voting done: %w", err)
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("commit voting completion update: %w", err)
	}
	return nil
}

func (r RetroRepository) VotingStatus(ctx context.Context, teamID, retroID, memberID domain.ID, voterKey string, includeNames bool) (app.VotingStatus, error) {
	q := sqlcgen.New(r.db)
	budget, err := q.GetVotingBudget(ctx, sqlcgen.GetVotingBudgetParams{TeamID: string(teamID), RetroID: string(retroID)})
	if errors.Is(err, sql.ErrNoRows) {
		return app.VotingStatus{}, app.ErrNotFound
	}
	if err != nil {
		return app.VotingStatus{}, fmt.Errorf("load voting budget: %w", err)
	}
	status := app.VotingStatus{
		Budget: int(budget), UsedByColumn: make(map[domain.ID]int),
		OwnVotes: make(map[app.VoteEntry]int), OwnKudosVotes: make(map[domain.ID]bool),
	}
	if voterKey != "" {
		rows, queryErr := q.ListOwnVotes(ctx, sqlcgen.ListOwnVotesParams{RetroID: string(retroID), VoterKey: voterKey})
		if queryErr != nil {
			return app.VotingStatus{}, fmt.Errorf("list participant votes: %w", queryErr)
		}
		for _, row := range rows {
			entry := app.VoteEntry{Kind: app.VoteEntryKind(row.Kind), ID: domain.ID(row.EntryID)}
			status.OwnVotes[entry] = 1
			status.UsedByColumn[domain.ID(row.ColumnID)]++
		}
		kudosVotes, queryErr := q.ListOwnKudosVotes(ctx, sqlcgen.ListOwnKudosVotesParams{RetroID: string(retroID), VoterKey: voterKey})
		if queryErr != nil {
			return app.VotingStatus{}, fmt.Errorf("list participant kudos votes: %w", queryErr)
		}
		for _, recipientID := range kudosVotes {
			status.OwnKudosVotes[domain.ID(recipientID)] = true
		}
		used, queryErr := q.CountOwnKudosVotes(ctx, sqlcgen.CountOwnKudosVotesParams{RetroID: string(retroID), VoterKey: voterKey})
		if queryErr != nil {
			return app.VotingStatus{}, fmt.Errorf("count participant kudos votes: %w", queryErr)
		}
		status.KudosUsed = int(used)
	}
	recipients, err := q.CountEligibleKudosRecipients(ctx, sqlcgen.CountEligibleKudosRecipientsParams{TeamID: string(teamID), RetroID: string(retroID), MemberID: string(memberID)})
	if err != nil {
		return app.VotingStatus{}, fmt.Errorf("count eligible kudos recipients: %w", err)
	}
	status.KudosBudget = min(status.Budget, int(recipients))
	done, err := q.CountVotingDone(ctx, string(retroID))
	if err != nil {
		return app.VotingStatus{}, fmt.Errorf("count completed participants: %w", err)
	}
	participants, err := q.CountActiveVotingMembers(ctx, string(teamID))
	if err != nil {
		return app.VotingStatus{}, fmt.Errorf("count active participants: %w", err)
	}
	status.Done, status.Participants = int(done), int(participants)
	isDone, err := q.IsVotingDone(ctx, sqlcgen.IsVotingDoneParams{RetroID: string(retroID), MemberID: string(memberID)})
	if err != nil {
		return app.VotingStatus{}, fmt.Errorf("load participant voting completion: %w", err)
	}
	status.IsDone = isDone
	if includeNames {
		rows, queryErr := q.ListVotingNotDone(ctx, sqlcgen.ListVotingNotDoneParams{TeamID: string(teamID), RetroID: string(retroID)})
		if queryErr != nil {
			return app.VotingStatus{}, fmt.Errorf("list participants who have not finished voting: %w", queryErr)
		}
		for _, row := range rows {
			status.NotDoneMembers = append(status.NotDoneMembers, app.Member{ID: domain.ID(row.ID), DisplayName: row.DisplayName})
		}
	}
	return status, nil
}

func (r RetroRepository) FinishVoting(ctx context.Context, teamID, retroID domain.ID) error {
	tx, beginErr := r.db.BeginTx(ctx, nil)
	if beginErr != nil {
		return fmt.Errorf("begin voting completion: %w", beginErr)
	}
	defer func() { _ = tx.Rollback() }()
	q := sqlcgen.New(tx)
	row, err := q.GetVotingRetro(ctx, sqlcgen.GetVotingRetroParams{TeamID: string(teamID), RetroID: string(retroID)})
	if errors.Is(err, sql.ErrNoRows) {
		return app.ErrNotFound
	}
	if err != nil {
		return fmt.Errorf("load retrospective before voting completion: %w", err)
	}
	if row.Phase != string(domain.PhaseVoting) {
		return app.ErrVotingUnavailable
	}
	if operationErr := q.StoreCardVoteCounts(ctx, string(retroID)); operationErr != nil {
		return fmt.Errorf("store card vote totals: %w", operationErr)
	}
	if operationErr := q.StoreThemeVoteCounts(ctx, string(retroID)); operationErr != nil {
		return fmt.Errorf("store group vote totals: %w", operationErr)
	}
	if operationErr := q.StoreKudosVoteTotals(ctx, string(retroID)); operationErr != nil {
		return fmt.Errorf("store kudos vote totals: %w", operationErr)
	}
	if operationErr := q.DeleteRetroVotes(ctx, string(retroID)); operationErr != nil {
		return fmt.Errorf("delete votes after voting: %w", operationErr)
	}
	if operationErr := q.DeleteRetroKudosVotes(ctx, string(retroID)); operationErr != nil {
		return fmt.Errorf("delete kudos votes after voting: %w", operationErr)
	}
	if operationErr := q.DeleteVotingDone(ctx, string(retroID)); operationErr != nil {
		return fmt.Errorf("delete voting completion marks: %w", operationErr)
	}
	if operationErr := q.DeleteRetroMemberKeys(ctx, string(retroID)); operationErr != nil {
		return fmt.Errorf("delete retrospective personal key checks: %w", operationErr)
	}
	rows, err := q.FinishVoting(ctx, sqlcgen.FinishVotingParams{TeamID: string(teamID), RetroID: string(retroID)})
	if operationErr := requireAffectedRow(rows, err); operationErr != nil {
		return operationErr
	}
	if commitErr := tx.Commit(); commitErr != nil {
		return fmt.Errorf("commit voting completion: %w", commitErr)
	}
	return nil
}

func mapKudos(id, retroID, columnID, recipientID, recipientName, recipientColor, message string, position sql.NullInt64, voteCount int64) domain.Kudos {
	return domain.Kudos{
		ID: domain.ID(id), RetroID: domain.ID(retroID), ColumnID: domain.ID(columnID),
		RecipientMemberID: domain.ID(recipientID), RecipientName: recipientName, RecipientColor: recipientColor,
		Message: message, Position: int(position.Int64), VoteCount: int(voteCount),
	}
}

func textParam(value string) sql.NullString {
	return sql.NullString{String: value, Valid: true}
}

func nullableIDTextParam(value domain.ID) sql.NullString {
	if value == "" {
		return sql.NullString{}
	}
	return textParam(string(value))
}
