package sqlite

import (
	"context"
	"database/sql"
	"errors"
	"fmt"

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
	if operationErr := requireAffectedRow(rowsAffected, err); operationErr != nil {
		return fmt.Errorf("insert retrospective: %w", operationErr)
	}
	for _, column := range columns {
		if err := q.InsertRetroColumn(ctx, sqlcgen.InsertRetroColumnParams{
			ID: string(column.ID), RetroID: string(column.RetroID), Title: column.Title,
			Kind: string(column.Kind), Position: int64(column.Position),
		}); err != nil {
			return fmt.Errorf("insert retrospective column: %w", err)
		}
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("commit retrospective creation: %w", err)
	}
	return nil
}

func (r RetroRepository) ListRetrospectives(ctx context.Context, teamID domain.ID) ([]domain.Retrospective, error) {
	rows, err := sqlcgen.New(r.db).ListRetrospectives(ctx, string(teamID))
	if err != nil {
		return nil, fmt.Errorf("query team retrospectives: %w", err)
	}
	var retros []domain.Retrospective
	for _, row := range rows {
		retro, err := mapRetrospective(row.ID, row.TeamID, row.Title, row.Phase, row.FacilitatorMemberID, row.CreatedAt)
		if err != nil {
			return nil, err
		}
		retros = append(retros, retro)
	}
	return retros, nil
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
	board := domain.RetroBoard{Retro: retro, CardCounts: make(map[domain.ID]int)}
	columns, err := q.ListRetroColumns(ctx, string(retroID))
	if err != nil {
		return domain.RetroBoard{}, fmt.Errorf("query retrospective columns: %w", err)
	}
	for _, column := range columns {
		board.Columns = append(board.Columns, domain.RetroColumn{
			ID: domain.ID(column.ID), RetroID: domain.ID(column.RetroID), Title: column.Title,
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
		board.Cards = append(board.Cards, mapCard(card.ID, card.RetroID, card.ColumnID, card.Body, card.Position))
	}
	kudos, err := q.ListRevealedKudos(ctx, sqlcgen.ListRevealedKudosParams{TeamID: string(teamID), RetroID: string(retroID)})
	if err != nil {
		return domain.RetroBoard{}, fmt.Errorf("query revealed retrospective kudos: %w", err)
	}
	for i := range kudos {
		item := kudos[i]
		board.Kudos = append(board.Kudos, mapKudos(item.ID, item.RetroID, item.ColumnID, item.RecipientMemberID, item.DisplayName, item.RecipientColor, item.Message, item.Position))
	}
	return board, nil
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
	count, err := sqlcgen.New(r.db).UpdateOwnedCard(ctx, sqlcgen.UpdateOwnedCardParams{
		Body: body, RetroID: string(retroID), CardID: string(cardID), OwnerTag: textParam(ownerTag), MemberID: string(memberID),
	})
	if operationErr := requireAffectedRow(count, err); errors.Is(operationErr, app.ErrNotFound) {
		return app.ErrNotFound
	} else if operationErr != nil {
		return fmt.Errorf("update owned retrospective card: %w", operationErr)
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
			row.DisplayName, row.RecipientColor, row.Message, row.Position))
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

func mapKudos(id, retroID, columnID, recipientID, recipientName, recipientColor, message string, position sql.NullInt64) domain.Kudos {
	return domain.Kudos{
		ID: domain.ID(id), RetroID: domain.ID(retroID), ColumnID: domain.ID(columnID),
		RecipientMemberID: domain.ID(recipientID), RecipientName: recipientName, RecipientColor: recipientColor,
		Message: message, Position: int(position.Int64),
	}
}

func textParam(value string) sql.NullString {
	return sql.NullString{String: value, Valid: true}
}
