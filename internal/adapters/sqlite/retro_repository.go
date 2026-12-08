package sqlite

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"
	"time"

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

//nolint:gocritic // Сигнатура задана app.RetroRepository; доменный интерфейс принимает значение.
func (r RetroRepository) CreateRetrospective(ctx context.Context, retro domain.Retrospective, columns []domain.RetroColumn) error {
	tx, err := r.db.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("begin retrospective creation: %w", err)
	}
	defer func() { _ = tx.Rollback() }() //nolint:errcheck // Rollback после commit возвращает sql.ErrTxDone и нужен только для очистки ранних выходов.
	result, err := tx.ExecContext(ctx, `INSERT INTO retrospectives (id, team_id, title, phase, facilitator_member_id, created_at)
		SELECT ?, ?, ?, ?, ?, ? WHERE EXISTS (SELECT 1 FROM team_members WHERE team_id = ? AND id = ? AND archived_at IS NULL)`,
		retro.ID, retro.TeamID, retro.Title, retro.Phase, retro.FacilitatorMemberID, formatTime(retro.CreatedAt), retro.TeamID, retro.FacilitatorMemberID)
	if operationErr := requireOneRow(result, err); operationErr != nil {
		return fmt.Errorf("insert retrospective: %w", operationErr)
	}
	for _, column := range columns {
		if _, err := tx.ExecContext(ctx, `INSERT INTO retro_columns (id, retro_id, title, kind, position) VALUES (?, ?, ?, ?, ?)`,
			column.ID, column.RetroID, column.Title, column.Kind, column.Position); err != nil {
			return fmt.Errorf("insert retrospective column: %w", err)
		}
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("commit retrospective creation: %w", err)
	}
	return nil
}

func (r RetroRepository) ListRetrospectives(ctx context.Context, teamID domain.ID) (retros []domain.Retrospective, returnErr error) {
	rows, err := r.db.QueryContext(ctx, `SELECT id, team_id, title, phase, facilitator_member_id, created_at
		FROM retrospectives WHERE team_id = ? ORDER BY created_at DESC, id`, teamID)
	if err != nil {
		return nil, fmt.Errorf("query team retrospectives: %w", err)
	}
	defer func() {
		if err := rows.Close(); err != nil {
			returnErr = errors.Join(returnErr, fmt.Errorf("close retrospective rows: %w", err))
		}
	}()
	for rows.Next() {
		retro, err := scanRetrospective(rows)
		if err != nil {
			return nil, err
		}
		retros = append(retros, retro)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate team retrospectives: %w", err)
	}
	return retros, nil
}

func (r RetroRepository) GetRetroBoard(ctx context.Context, teamID, retroID domain.ID) (domain.RetroBoard, error) {
	retro, err := scanRetrospective(r.db.QueryRowContext(ctx, `SELECT id, team_id, title, phase, facilitator_member_id, created_at
		FROM retrospectives WHERE team_id = ? AND id = ?`, teamID, retroID))
	if errors.Is(err, sql.ErrNoRows) {
		return domain.RetroBoard{}, app.ErrNotFound
	}
	if err != nil {
		return domain.RetroBoard{}, fmt.Errorf("query retrospective board: %w", err)
	}
	board := domain.RetroBoard{Retro: retro, CardCounts: make(map[domain.ID]int)}
	rows, err := r.db.QueryContext(ctx, `SELECT id, retro_id, title, kind, position FROM retro_columns WHERE retro_id = ? ORDER BY position`, retroID)
	if err != nil {
		return domain.RetroBoard{}, fmt.Errorf("query retrospective columns: %w", err)
	}
	for rows.Next() {
		var column domain.RetroColumn
		if operationErr := rows.Scan(&column.ID, &column.RetroID, &column.Title, &column.Kind, &column.Position); operationErr != nil {
			_ = rows.Close() //nolint:sqlclosecheck // Освобождаем курсор сразу при ошибке чтения.
			return domain.RetroBoard{}, fmt.Errorf("scan retrospective column: %w", operationErr)
		}
		board.Columns = append(board.Columns, column)
	}
	if operationErr := rows.Err(); operationErr != nil {
		_ = rows.Close()
		return domain.RetroBoard{}, fmt.Errorf("iterate retrospective columns: %w", operationErr)
	}
	if operationErr := rows.Close(); operationErr != nil {
		return domain.RetroBoard{}, fmt.Errorf("close retrospective columns: %w", operationErr)
	}
	countRows, err := r.db.QueryContext(ctx, `SELECT column_id, count(*) FROM cards WHERE retro_id = ? GROUP BY column_id`, retroID)
	if err != nil {
		return domain.RetroBoard{}, fmt.Errorf("count retrospective cards: %w", err)
	}
	for countRows.Next() {
		var columnID domain.ID
		var count int
		if operationErr := countRows.Scan(&columnID, &count); operationErr != nil {
			_ = countRows.Close() //nolint:sqlclosecheck // Освобождаем курсор сразу при ошибке чтения.
			return domain.RetroBoard{}, fmt.Errorf("scan retrospective card count: %w", operationErr)
		}
		board.CardCounts[columnID] = count
	}
	if operationErr := countRows.Err(); operationErr != nil {
		_ = countRows.Close()
		return domain.RetroBoard{}, fmt.Errorf("iterate retrospective card counts: %w", operationErr)
	}
	if operationErr := countRows.Close(); operationErr != nil {
		return domain.RetroBoard{}, fmt.Errorf("close retrospective card counts: %w", operationErr)
	}
	if shadowErr126 := r.db.QueryRowContext(ctx, `SELECT count(*) FROM kudos WHERE retro_id = ?`, retroID).Scan(&board.KudosCount); shadowErr126 != nil {
		return domain.RetroBoard{}, fmt.Errorf("count retrospective kudos: %w", shadowErr126)
	}
	if retro.Phase == domain.PhaseCollect {
		return board, nil
	}
	cardRows, err := r.db.QueryContext(ctx, `SELECT id, retro_id, column_id, body, position FROM cards
		WHERE retro_id = ? ORDER BY position, id`, retroID)
	if err != nil {
		return domain.RetroBoard{}, fmt.Errorf("query revealed retrospective cards: %w", err)
	}
	defer func() { _ = cardRows.Close() }()
	for cardRows.Next() {
		var card domain.Card
		var position sql.NullInt64
		if shadowErr141 := cardRows.Scan(&card.ID, &card.RetroID, &card.ColumnID, &card.Body, &position); shadowErr141 != nil {
			return domain.RetroBoard{}, fmt.Errorf("scan retrospective card: %w", shadowErr141)
		}
		if position.Valid {
			value := int(position.Int64)
			card.Position = &value
		}
		board.Cards = append(board.Cards, card)
	}
	if shadowErr150 := cardRows.Err(); shadowErr150 != nil {
		return domain.RetroBoard{}, fmt.Errorf("iterate retrospective cards: %w", shadowErr150)
	}
	kudosRows, err := r.db.QueryContext(ctx, `SELECT k.id, k.retro_id, k.column_id, k.recipient_member_id, m.display_name, COALESCE(m.avatar_color, ''), k.message, k.position
		FROM kudos k JOIN team_members m ON m.team_id = ? AND m.id = k.recipient_member_id
		WHERE k.retro_id = ? ORDER BY k.position, k.id`, teamID, retroID)
	if err != nil {
		return domain.RetroBoard{}, fmt.Errorf("query revealed retrospective kudos: %w", err)
	}
	for kudosRows.Next() {
		var item domain.Kudos
		var position sql.NullInt64
		if err := kudosRows.Scan(&item.ID, &item.RetroID, &item.ColumnID, &item.RecipientMemberID, &item.RecipientName, &item.RecipientColor, &item.Message, &position); err != nil {
			_ = kudosRows.Close() //nolint:sqlclosecheck // Освобождаем курсор сразу при ошибке чтения.
			return domain.RetroBoard{}, fmt.Errorf("scan retrospective kudos: %w", err)
		}
		if position.Valid {
			item.Position = int(position.Int64)
		}
		board.Kudos = append(board.Kudos, item)
	}
	if err := kudosRows.Err(); err != nil {
		_ = kudosRows.Close()
		return domain.RetroBoard{}, fmt.Errorf("iterate retrospective kudos: %w", err)
	}
	if err := kudosRows.Close(); err != nil {
		return domain.RetroBoard{}, fmt.Errorf("close retrospective kudos: %w", err)
	}
	return board, nil
}

func (r RetroRepository) EnsureTeamRetrospective(ctx context.Context, teamID, retroID domain.ID) error {
	var exists bool
	if err := r.db.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM retrospectives WHERE team_id = ? AND id = ?)`, teamID, retroID).Scan(&exists); err != nil {
		return fmt.Errorf("check retrospective team: %w", err)
	}
	if !exists {
		return app.ErrNotFound
	}
	return nil
}

//nolint:gocritic // Сигнатура задана app.RetroRepository; доменный интерфейс принимает значение.
func (r RetroRepository) CreateCard(ctx context.Context, memberID domain.ID, ownerKey string, card domain.Card) error {
	tx, err := r.db.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("begin card creation: %w", err)
	}
	defer func() { _ = tx.Rollback() }() //nolint:errcheck // Rollback после commit возвращает sql.ErrTxDone и нужен только для очистки ранних выходов.
	var allowed bool
	if err := tx.QueryRowContext(ctx, `SELECT EXISTS(
		SELECT 1 FROM retrospectives r JOIN retro_columns c ON c.retro_id = r.id
		JOIN team_members m ON m.team_id = r.team_id
		WHERE r.id = ? AND r.phase = 'collect' AND c.id = ? AND c.kind = 'regular'
		AND m.id = ? AND m.archived_at IS NULL
	)`, card.RetroID, card.ColumnID, memberID).Scan(&allowed); err != nil {
		return fmt.Errorf("validate card collection phase and column: %w", err)
	}
	if !allowed {
		return app.ErrNotFound
	}
	var count int
	if err := tx.QueryRowContext(ctx, `SELECT count(*) FROM cards WHERE retro_id = ?`, card.RetroID).Scan(&count); err != nil {
		return fmt.Errorf("count cards before creation: %w", err)
	}
	if count >= app.MaxCardsPerRetro {
		return app.ErrRetroCapacity
	}
	if err := incrementQuota(ctx, tx, card.RetroID, ownerKey, card.ColumnID, app.MaxCardsPerMemberPerColumn); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, `INSERT INTO cards (id, retro_id, column_id, body, owner_tag) VALUES (?, ?, ?, ?, ?)`,
		card.ID, card.RetroID, card.ColumnID, card.Body, card.OwnerTag); err != nil {
		return fmt.Errorf("insert retrospective card: %w", err)
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("commit card creation: %w", err)
	}
	return nil
}

func (r RetroRepository) ListCardOwnerTags(ctx context.Context, teamID, retroID domain.ID) ([]domain.EntryOwnerTag, error) {
	rows, err := r.db.QueryContext(ctx, `SELECT c.id, COALESCE(c.owner_tag, '') FROM cards c
		JOIN retrospectives r ON r.id = c.retro_id WHERE r.team_id = ? AND r.id = ? AND r.phase = 'collect' ORDER BY c.id`, teamID, retroID)
	if err != nil {
		return nil, fmt.Errorf("query retrospective card owner tags: %w", err)
	}
	defer func() { _ = rows.Close() }()
	var entries []domain.EntryOwnerTag
	for rows.Next() {
		var entry domain.EntryOwnerTag
		if err := rows.Scan(&entry.ID, &entry.OwnerTag); err != nil {
			return nil, err //nolint:wrapcheck // Ошибка передаётся выше без изменения её семантики.
		}
		entries = append(entries, entry)
	}
	return entries, rows.Err() //nolint:wrapcheck // Ошибка передаётся выше без изменения её семантики.
}

func (r RetroRepository) ListOwnedCards(ctx context.Context, teamID, retroID domain.ID, ids []domain.ID) ([]domain.Card, error) {
	if len(ids) == 0 {
		return nil, nil
	}
	marks := strings.TrimRight(strings.Repeat("?,", len(ids)), ",")
	args := []any{teamID, retroID}
	for _, id := range ids {
		args = append(args, id)
	}
	//nolint:gosec // Имена подстановок генерируются по числу ID, сами значения передаются аргументами.
	rows, err := r.db.QueryContext(ctx, `SELECT c.id, c.retro_id, c.column_id, c.body, c.position FROM cards c
		JOIN retrospectives r ON r.id = c.retro_id WHERE r.team_id = ? AND r.id = ? AND r.phase = 'collect' AND c.id IN (`+marks+`) ORDER BY c.id`, args...)
	if err != nil {
		return nil, fmt.Errorf("query owned retrospective cards: %w", err)
	}
	defer func() { _ = rows.Close() }()
	var cards []domain.Card
	for rows.Next() {
		var c domain.Card
		var position sql.NullInt64
		if err := rows.Scan(&c.ID, &c.RetroID, &c.ColumnID, &c.Body, &position); err != nil {
			return nil, err //nolint:wrapcheck // Ошибка передаётся выше без изменения её семантики.
		}
		if position.Valid {
			p := int(position.Int64)
			c.Position = &p
		}
		cards = append(cards, c)
	}
	return cards, rows.Err() //nolint:wrapcheck // Ошибка передаётся выше без изменения её семантики.
}

func (r RetroRepository) UpdateOwnedCard(ctx context.Context, memberID, retroID, cardID domain.ID, ownerTag, body string) error {
	result, err := r.db.ExecContext(ctx, `UPDATE cards SET body = ? WHERE retro_id = ? AND id = ? AND owner_tag = ?
		AND EXISTS (SELECT 1 FROM retrospectives r JOIN team_members m ON m.team_id = r.team_id
			WHERE r.id = cards.retro_id AND r.phase = 'collect' AND m.id = ? AND m.archived_at IS NULL)`,
		body, retroID, cardID, ownerTag, memberID)
	if operationErr := requireOneRow(result, err); errors.Is(operationErr, app.ErrNotFound) {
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
	defer func() { _ = tx.Rollback() }() //nolint:errcheck // Rollback после commit возвращает sql.ErrTxDone и нужен только для очистки ранних выходов.
	var columnID domain.ID
	err = tx.QueryRowContext(ctx, `DELETE FROM cards WHERE retro_id = ? AND id = ? AND owner_tag = ?
		AND EXISTS (SELECT 1 FROM retrospectives r JOIN team_members m ON m.team_id = r.team_id
			WHERE r.id = cards.retro_id AND r.phase = 'collect' AND m.id = ? AND m.archived_at IS NULL)
		RETURNING column_id`, retroID, cardID, ownerTag, memberID).Scan(&columnID)
	if errors.Is(err, sql.ErrNoRows) {
		return app.ErrNotFound
	}
	if err != nil {
		return fmt.Errorf("delete owned retrospective card: %w", err)
	}
	if err := decrementQuota(ctx, tx, retroID, ownerKey, columnID); err != nil {
		return err
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("commit owned card deletion: %w", err)
	}
	return nil
}

//nolint:gocritic // Сигнатура задана app.RetroRepository; доменный интерфейс принимает значение.
func (r RetroRepository) CreateKudos(ctx context.Context, senderID domain.ID, ownerKey, pairKey string, item domain.Kudos) error {
	tx, err := r.db.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("begin kudos creation: %w", err)
	}
	defer func() { _ = tx.Rollback() }() //nolint:errcheck // Rollback нужен для очистки транзакции при раннем выходе.
	var allowed bool
	err = tx.QueryRowContext(ctx, `SELECT EXISTS(
		SELECT 1 FROM retrospectives r JOIN retro_columns c ON c.retro_id = r.id
		JOIN team_members sender ON sender.team_id = r.team_id AND sender.id = ? AND sender.archived_at IS NULL
		JOIN team_members recipient ON recipient.team_id = r.team_id AND recipient.id = ? AND recipient.archived_at IS NULL
		WHERE r.id = ? AND r.phase = 'collect' AND c.id = ? AND c.kind = 'kudos' AND sender.id <> recipient.id
	)`, senderID, item.RecipientMemberID, item.RetroID, item.ColumnID).Scan(&allowed)
	if err != nil {
		return fmt.Errorf("validate kudos collection rules: %w", err)
	}
	if !allowed {
		return app.ErrNotFound
	}
	if err := insertKudosPair(ctx, tx, item.RetroID, pairKey); err != nil {
		return err
	}
	var count int
	if err := tx.QueryRowContext(ctx, `SELECT count(*) FROM kudos WHERE retro_id = ?`, item.RetroID).Scan(&count); err != nil {
		return fmt.Errorf("count kudos before creation: %w", err)
	}
	if count >= app.MaxKudosPerRetro {
		return app.ErrRetroCapacity
	}
	if err := incrementQuota(ctx, tx, item.RetroID, ownerKey, item.ColumnID, app.MaxKudosPerMember); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, `INSERT INTO kudos (id, team_id, retro_id, column_id, recipient_member_id, message, owner_tag)
		SELECT ?, r.team_id, ?, ?, ?, ?, ? FROM retrospectives r WHERE r.id = ?`, item.ID, item.RetroID, item.ColumnID, item.RecipientMemberID, item.Message, item.OwnerTag, item.RetroID); err != nil {
		return fmt.Errorf("insert retrospective kudos: %w", err)
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("commit kudos creation: %w", err)
	}
	return nil
}

func (r RetroRepository) ListKudosOwnerTags(ctx context.Context, teamID, retroID domain.ID) ([]domain.EntryOwnerTag, error) {
	rows, err := r.db.QueryContext(ctx, `SELECT k.id, COALESCE(k.owner_tag, '') FROM kudos k
		JOIN retrospectives r ON r.id = k.retro_id WHERE r.team_id = ? AND r.id = ? AND r.phase = 'collect' ORDER BY k.id`, teamID, retroID)
	if err != nil {
		return nil, fmt.Errorf("query retrospective kudos owner tags: %w", err)
	}
	defer func() { _ = rows.Close() }()
	var entries []domain.EntryOwnerTag
	for rows.Next() {
		var entry domain.EntryOwnerTag
		if err := rows.Scan(&entry.ID, &entry.OwnerTag); err != nil {
			return nil, err //nolint:wrapcheck // Ошибка передаётся выше без изменения её семантики.
		}
		entries = append(entries, entry)
	}
	return entries, rows.Err() //nolint:wrapcheck // Ошибка передаётся выше без изменения её семантики.
}

func (r RetroRepository) ListOwnedKudos(ctx context.Context, teamID, retroID domain.ID, ids []domain.ID) (items []domain.Kudos, returnErr error) {
	if len(ids) == 0 {
		return nil, nil
	}
	marks := strings.TrimRight(strings.Repeat("?,", len(ids)), ",")
	args := []any{teamID, retroID}
	for _, id := range ids {
		args = append(args, id)
	}
	rows, err := r.db.QueryContext(ctx, `SELECT k.id,k.retro_id,k.column_id,k.recipient_member_id,m.display_name,COALESCE(m.avatar_color,''),k.message,k.position FROM kudos k JOIN retrospectives r ON r.id=k.retro_id JOIN team_members m ON m.id=k.recipient_member_id AND m.team_id=r.team_id WHERE r.team_id=? AND r.id=? AND r.phase='collect' AND k.id IN (`+marks+`) ORDER BY k.id`, args...) //nolint:gosec // Запрос строит только placeholders, значения передаются отдельно.
	if err != nil {
		return nil, fmt.Errorf("query owned retrospective kudos: %w", err)
	}
	defer func() {
		if err := rows.Close(); err != nil {
			returnErr = errors.Join(returnErr, fmt.Errorf("close owned kudos rows: %w", err))
		}
	}()
	for rows.Next() {
		var item domain.Kudos
		var position sql.NullInt64
		if err := rows.Scan(&item.ID, &item.RetroID, &item.ColumnID, &item.RecipientMemberID, &item.RecipientName, &item.RecipientColor, &item.Message, &position); err != nil {
			return nil, fmt.Errorf("scan owned kudos: %w", err)
		}
		if position.Valid {
			item.Position = int(position.Int64)
		}
		items = append(items, item)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate owned kudos: %w", err)
	}
	return items, nil
}

func (r RetroRepository) UpdateOwnedKudos(ctx context.Context, memberID, retroID, kudosID domain.ID, ownerTag string, keyForRecipient func(domain.ID) string, recipientID, message string) error {
	tx, err := r.db.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("begin owned kudos update: %w", err)
	}
	defer func() { _ = tx.Rollback() }() //nolint:errcheck // Rollback нужен для очистки транзакции при раннем выходе.
	var oldRecipientID domain.ID
	err = tx.QueryRowContext(ctx, `SELECT k.recipient_member_id FROM kudos k JOIN retrospectives r ON r.id=k.retro_id
		JOIN retro_columns c ON c.retro_id=r.id AND c.id=k.column_id AND c.kind='kudos'
		JOIN team_members sender ON sender.team_id=r.team_id AND sender.id=? AND sender.archived_at IS NULL
		WHERE r.id=? AND r.phase='collect' AND k.id=? AND k.owner_tag=?`, memberID, retroID, kudosID, ownerTag).Scan(&oldRecipientID)
	if errors.Is(err, sql.ErrNoRows) {
		return app.ErrNotFound
	}
	if err != nil {
		return fmt.Errorf("find owned retrospective kudos: %w", err)
	}
	oldPairKey := keyForRecipient(oldRecipientID)
	newPairKey := keyForRecipient(domain.ID(recipientID))
	if operationErr := deleteKudosPair(ctx, tx, retroID, oldPairKey); operationErr != nil {
		return operationErr
	}
	if operationErr := insertKudosPair(ctx, tx, retroID, newPairKey); operationErr != nil {
		return operationErr
	}
	result, err := tx.ExecContext(ctx, `UPDATE kudos SET recipient_member_id=?, message=? WHERE retro_id=? AND id=? AND owner_tag=? AND recipient_member_id=? AND EXISTS(SELECT 1 FROM retrospectives r JOIN retro_columns c ON c.retro_id=r.id AND c.id=kudos.column_id AND c.kind='kudos' JOIN team_members m ON m.team_id=r.team_id AND m.id=? AND m.archived_at IS NULL JOIN team_members recipient ON recipient.team_id=r.team_id AND recipient.id=? AND recipient.archived_at IS NULL WHERE r.id=kudos.retro_id AND r.phase='collect' AND m.id<>recipient.id)`, recipientID, message, retroID, kudosID, ownerTag, oldRecipientID, memberID, recipientID)
	if operationErr := requireOneRow(result, err); errors.Is(operationErr, app.ErrNotFound) {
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
	defer func() { _ = tx.Rollback() }() //nolint:errcheck // Rollback нужен для очистки транзакции при раннем выходе.
	var columnID domain.ID
	var recipientID domain.ID
	err = tx.QueryRowContext(ctx, `DELETE FROM kudos WHERE retro_id=? AND id=? AND owner_tag=? AND EXISTS(SELECT 1 FROM retrospectives r JOIN team_members m ON m.team_id=r.team_id WHERE r.id=kudos.retro_id AND r.phase='collect' AND m.id=? AND m.archived_at IS NULL) RETURNING column_id, recipient_member_id`, retroID, kudosID, ownerTag, memberID).Scan(&columnID, &recipientID)
	if errors.Is(err, sql.ErrNoRows) {
		return app.ErrNotFound
	}
	if err != nil {
		return fmt.Errorf("delete owned retrospective kudos: %w", err)
	}
	if err := deleteKudosPair(ctx, tx, retroID, keyForRecipient(recipientID)); err != nil {
		return err
	}
	if err := decrementQuota(ctx, tx, retroID, ownerKey, columnID); err != nil {
		return err
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("commit owned kudos deletion: %w", err)
	}
	return nil
}

func (r RetroRepository) QuotaUsage(ctx context.Context, retroID domain.ID, ownerKey string) (map[domain.ID]int, error) {
	rows, err := r.db.QueryContext(ctx, `SELECT column_id, used FROM entry_quota WHERE retro_id=? AND owner_key=?`, retroID, ownerKey)
	if err != nil {
		return nil, fmt.Errorf("query participant entry quota: %w", err)
	}
	defer func() { _ = rows.Close() }()
	usage := make(map[domain.ID]int)
	for rows.Next() {
		var columnID domain.ID
		var used int
		if err := rows.Scan(&columnID, &used); err != nil {
			return nil, fmt.Errorf("scan participant entry quota: %w", err)
		}
		usage[columnID] = used
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate participant entry quota: %w", err)
	}
	return usage, nil
}

func (r RetroRepository) CollectionProgress(ctx context.Context, retroID domain.ID) (app.CollectionProgress, error) {
	var progress app.CollectionProgress
	err := r.db.QueryRowContext(ctx, `SELECT
		(SELECT count(DISTINCT owner_key) FROM entry_quota WHERE retro_id = ? AND used > 0),
		(SELECT count(*) FROM team_members m JOIN retrospectives r ON r.team_id = m.team_id
			WHERE r.id = ? AND m.archived_at IS NULL)`, retroID, retroID).Scan(&progress.Contributors, &progress.Participants)
	if err != nil {
		return app.CollectionProgress{}, fmt.Errorf("query retrospective collection progress: %w", err)
	}
	return progress, nil
}

func incrementQuota(ctx context.Context, tx *sql.Tx, retroID domain.ID, ownerKey string, columnID domain.ID, limit int) error {
	var used int
	err := tx.QueryRowContext(ctx, `INSERT INTO entry_quota (retro_id, owner_key, column_id, used) VALUES (?, ?, ?, 1)
		ON CONFLICT (retro_id, owner_key, column_id) DO UPDATE SET used = used + 1 WHERE used < ? RETURNING used`, retroID, ownerKey, columnID, limit).Scan(&used)
	if errors.Is(err, sql.ErrNoRows) {
		return app.ErrEntryLimit
	}
	if err != nil {
		return fmt.Errorf("increment participant entry quota: %w", err)
	}
	return nil
}

func decrementQuota(ctx context.Context, tx *sql.Tx, retroID domain.ID, ownerKey string, columnID domain.ID) error {
	var used int
	err := tx.QueryRowContext(ctx, `UPDATE entry_quota SET used = used - 1 WHERE retro_id=? AND owner_key=? AND column_id=? AND used > 0 RETURNING used`, retroID, ownerKey, columnID).Scan(&used)
	if errors.Is(err, sql.ErrNoRows) {
		return app.ErrNotFound
	}
	if err != nil {
		return fmt.Errorf("decrement participant entry quota: %w", err)
	}
	return nil
}

func insertKudosPair(ctx context.Context, tx *sql.Tx, retroID domain.ID, pairKey string) error {
	result, err := tx.ExecContext(ctx, `INSERT INTO kudos_pair (retro_id, pair_key) VALUES (?, ?)
		ON CONFLICT (retro_id, pair_key) DO NOTHING`, retroID, pairKey)
	if err != nil {
		return fmt.Errorf("insert kudos recipient pair: %w", err)
	}
	inserted, err := result.RowsAffected()
	if err != nil {
		return fmt.Errorf("check kudos recipient pair insertion: %w", err)
	}
	if inserted == 0 {
		return app.ErrKudosRecipientAlreadyNoted
	}
	return nil
}

func deleteKudosPair(ctx context.Context, tx *sql.Tx, retroID domain.ID, pairKey string) error {
	result, err := tx.ExecContext(ctx, `DELETE FROM kudos_pair WHERE retro_id=? AND pair_key=?`, retroID, pairKey)
	if err != nil {
		return fmt.Errorf("delete kudos recipient pair: %w", err)
	}
	deleted, err := result.RowsAffected()
	if err != nil {
		return fmt.Errorf("check kudos recipient pair deletion: %w", err)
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
	defer func() { _ = tx.Rollback() }() //nolint:errcheck // Rollback нужен для очистки транзакции при раннем выходе.
	result, err := tx.ExecContext(ctx, `UPDATE retrospectives SET phase = phase WHERE team_id = ? AND id = ? AND phase = 'collect'`, teamID, retroID)
	if operationErr := requireOneRow(result, err); operationErr != nil {
		return operationErr
	}
	rows, err := tx.QueryContext(ctx, `SELECT id FROM cards WHERE retro_id = ? ORDER BY id`, retroID)
	if err != nil {
		return fmt.Errorf("query cards for reveal validation: %w", err)
	}
	var ids []domain.ID
	for rows.Next() {
		var id domain.ID
		if operationErr := rows.Scan(&id); operationErr != nil {
			_ = rows.Close() //nolint:sqlclosecheck // Освобождаем курсор сразу при ошибке чтения.
			return fmt.Errorf("scan reveal card ID: %w", operationErr)
		}
		ids = append(ids, id)
	}
	if operationErr := rows.Err(); operationErr != nil {
		_ = rows.Close()
		return fmt.Errorf("iterate reveal cards: %w", operationErr)
	}
	if operationErr := rows.Close(); operationErr != nil {
		return fmt.Errorf("close reveal cards: %w", operationErr)
	}
	if operationErr := shuffle(ids); operationErr != nil {
		return fmt.Errorf("shuffle cards for reveal: %w", operationErr)
	}
	for position, id := range ids {
		if _, operationErr := tx.ExecContext(ctx, `UPDATE cards SET position = ? WHERE retro_id = ? AND id = ?`, position, retroID, id); operationErr != nil {
			return fmt.Errorf("set revealed card position: %w", operationErr)
		}
	}
	kudosRows, err := tx.QueryContext(ctx, `SELECT id FROM kudos WHERE retro_id = ? ORDER BY id`, retroID)
	if err != nil {
		return fmt.Errorf("query kudos for reveal: %w", err)
	}
	var kudosIDs []domain.ID
	for kudosRows.Next() {
		var id domain.ID
		if shadowErr614 := kudosRows.Scan(&id); shadowErr614 != nil {
			_ = kudosRows.Close() //nolint:sqlclosecheck // Освобождаем курсор сразу при ошибке чтения.
			return fmt.Errorf("scan kudos ID for reveal: %w", shadowErr614)
		}
		kudosIDs = append(kudosIDs, id)
	}
	if shadowErr620 := kudosRows.Err(); shadowErr620 != nil {
		_ = kudosRows.Close()
		return fmt.Errorf("iterate kudos for reveal: %w", shadowErr620)
	}
	if shadowErr624 := kudosRows.Close(); shadowErr624 != nil {
		return fmt.Errorf("close kudos for reveal: %w", shadowErr624)
	}
	if shadowErr627 := shuffle(kudosIDs); shadowErr627 != nil {
		return fmt.Errorf("shuffle kudos for reveal: %w", shadowErr627)
	}
	for position, id := range kudosIDs {
		if _, shadowErr631 := tx.ExecContext(ctx, `UPDATE kudos SET position = ? WHERE retro_id = ? AND id = ?`, position, retroID, id); shadowErr631 != nil {
			return fmt.Errorf("set revealed kudos position: %w", shadowErr631)
		}
	}
	if _, shadowErr635 := tx.ExecContext(ctx, `UPDATE cards SET owner_tag = NULL WHERE retro_id = ?`, retroID); shadowErr635 != nil {
		return fmt.Errorf("clear card owner tags after reveal: %w", shadowErr635)
	}
	if _, shadowErr638 := tx.ExecContext(ctx, `UPDATE kudos SET owner_tag = NULL WHERE retro_id = ?`, retroID); shadowErr638 != nil {
		return fmt.Errorf("clear kudos owner tags after reveal: %w", shadowErr638)
	}
	if _, shadowErr641 := tx.ExecContext(ctx, `DELETE FROM entry_quota WHERE retro_id = ?`, retroID); shadowErr641 != nil {
		return fmt.Errorf("clear entry quotas after reveal: %w", shadowErr641)
	}
	if _, shadowErr644 := tx.ExecContext(ctx, `DELETE FROM kudos_pair WHERE retro_id = ?`, retroID); shadowErr644 != nil {
		return fmt.Errorf("clear kudos recipient pairs after reveal: %w", shadowErr644)
	}
	result, err = tx.ExecContext(ctx, `UPDATE retrospectives SET phase = 'grouping' WHERE team_id = ? AND id = ? AND phase = 'collect'`, teamID, retroID)
	if shadowErr648 := requireOneRow(result, err); shadowErr648 != nil {
		return shadowErr648
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("commit card reveal: %w", err)
	}
	return nil
}

type rowScanner interface {
	Scan(...any) error
}

func scanRetrospective(row rowScanner) (domain.Retrospective, error) {
	var retro domain.Retrospective
	var createdAt string
	if err := row.Scan(&retro.ID, &retro.TeamID, &retro.Title, &retro.Phase, &retro.FacilitatorMemberID, &createdAt); err != nil {
		return domain.Retrospective{}, err //nolint:wrapcheck // Ошибка передаётся выше без изменения её семантики.
	}
	parsed, err := time.Parse(time.RFC3339Nano, createdAt)
	if err != nil {
		return domain.Retrospective{}, fmt.Errorf("parse retrospective creation time: %w", err)
	}
	retro.CreatedAt = parsed
	return retro, nil
}
