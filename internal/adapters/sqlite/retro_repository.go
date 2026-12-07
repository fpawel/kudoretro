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

func NewRetroRepository(db *sql.DB) *RetroRepository {
	return &RetroRepository{db: db}
}

var _ app.RetroRepository = (*RetroRepository)(nil)

func (r *RetroRepository) CreateRetrospective(ctx context.Context, retro domain.Retrospective, columns []domain.RetroColumn) error {
	tx, err := r.db.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("begin retrospective creation: %w", err)
	}
	defer func() { _ = tx.Rollback() }()
	result, err := tx.ExecContext(ctx, `INSERT INTO retrospectives (id, team_id, title, phase, facilitator_member_id, created_at)
		SELECT ?, ?, ?, ?, ?, ? WHERE EXISTS (SELECT 1 FROM team_members WHERE team_id = ? AND id = ? AND archived_at IS NULL)`,
		retro.ID, retro.TeamID, retro.Title, retro.Phase, retro.FacilitatorMemberID, formatTime(retro.CreatedAt), retro.TeamID, retro.FacilitatorMemberID)
	if err := requireOneRow(result, err); err != nil {
		return fmt.Errorf("insert retrospective: %w", err)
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

func (r *RetroRepository) ListRetrospectives(ctx context.Context, teamID domain.ID) (retros []domain.Retrospective, returnErr error) {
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

func (r *RetroRepository) GetRetroBoard(ctx context.Context, teamID, retroID domain.ID) (domain.RetroBoard, error) {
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
		if err := rows.Scan(&column.ID, &column.RetroID, &column.Title, &column.Kind, &column.Position); err != nil {
			_ = rows.Close()
			return domain.RetroBoard{}, fmt.Errorf("scan retrospective column: %w", err)
		}
		board.Columns = append(board.Columns, column)
	}
	if err := rows.Err(); err != nil {
		_ = rows.Close()
		return domain.RetroBoard{}, fmt.Errorf("iterate retrospective columns: %w", err)
	}
	if err := rows.Close(); err != nil {
		return domain.RetroBoard{}, fmt.Errorf("close retrospective columns: %w", err)
	}
	countRows, err := r.db.QueryContext(ctx, `SELECT column_id, count(*) FROM cards WHERE retro_id = ? GROUP BY column_id`, retroID)
	if err != nil {
		return domain.RetroBoard{}, fmt.Errorf("count retrospective cards: %w", err)
	}
	for countRows.Next() {
		var columnID domain.ID
		var count int
		if err := countRows.Scan(&columnID, &count); err != nil {
			_ = countRows.Close()
			return domain.RetroBoard{}, fmt.Errorf("scan retrospective card count: %w", err)
		}
		board.CardCounts[columnID] = count
	}
	if err := countRows.Err(); err != nil {
		_ = countRows.Close()
		return domain.RetroBoard{}, fmt.Errorf("iterate retrospective card counts: %w", err)
	}
	if err := countRows.Close(); err != nil {
		return domain.RetroBoard{}, fmt.Errorf("close retrospective card counts: %w", err)
	}
	if retro.Phase == domain.PhaseCollect {
		if err := r.db.QueryRowContext(ctx, `SELECT count(*) FROM kudos WHERE retro_id = ?`, retroID).Scan(&board.KudosCount); err != nil {
			return domain.RetroBoard{}, fmt.Errorf("count retrospective kudos: %w", err)
		}
		return board, nil
	}
	if err := r.db.QueryRowContext(ctx, `SELECT count(*) FROM kudos WHERE retro_id = ?`, retroID).Scan(&board.KudosCount); err != nil {
		return domain.RetroBoard{}, fmt.Errorf("count retrospective kudos: %w", err)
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
		if err := cardRows.Scan(&card.ID, &card.RetroID, &card.ColumnID, &card.Body, &position); err != nil {
			return domain.RetroBoard{}, fmt.Errorf("scan retrospective card: %w", err)
		}
		if position.Valid {
			value := int(position.Int64)
			card.Position = &value
		}
		board.Cards = append(board.Cards, card)
	}
	if err := cardRows.Err(); err != nil {
		return domain.RetroBoard{}, fmt.Errorf("iterate retrospective cards: %w", err)
	}
	kudosRows, err := r.db.QueryContext(ctx, `SELECT k.id, k.retro_id, k.column_id, k.recipient_member_id, m.display_name, COALESCE(m.avatar_color, ''), k.message, k.position
		FROM kudos k JOIN team_members m ON m.team_id = ? AND m.id = k.recipient_member_id
		WHERE k.retro_id = ? ORDER BY k.position, k.id`, teamID, retroID)
	if err != nil {
		return domain.RetroBoard{}, fmt.Errorf("query revealed retrospective kudos: %w", err)
	}
	for kudosRows.Next() {
		var item domain.Kudos
		if err := kudosRows.Scan(&item.ID, &item.RetroID, &item.ColumnID, &item.RecipientMemberID, &item.RecipientName, &item.RecipientColor, &item.Message, &item.Position); err != nil {
			_ = kudosRows.Close()
			return domain.RetroBoard{}, fmt.Errorf("scan retrospective kudos: %w", err)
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
	board.KudosSummary, err = r.kudosSummary(ctx, teamID, retroID)
	if err != nil {
		return domain.RetroBoard{}, err
	}
	return board, nil
}

func (r *RetroRepository) kudosSummary(ctx context.Context, teamID, retroID domain.ID) (result []domain.KudosSummary, returnErr error) {
	rows, err := r.db.QueryContext(ctx, `SELECT k.recipient_member_id, m.display_name, count(*) AS kudos_count
		FROM kudos k JOIN team_members m ON m.team_id = ? AND m.id = k.recipient_member_id
		WHERE k.retro_id = ? GROUP BY k.recipient_member_id, m.display_name
		ORDER BY kudos_count DESC, m.display_name COLLATE NOCASE ASC`, teamID, retroID)
	if err != nil {
		return nil, fmt.Errorf("query kudos summary: %w", err)
	}
	defer func() {
		if err := rows.Close(); err != nil {
			returnErr = errors.Join(returnErr, fmt.Errorf("close kudos summary rows: %w", err))
		}
	}()
	for rows.Next() {
		var item domain.KudosSummary
		if err := rows.Scan(&item.RecipientMemberID, &item.RecipientName, &item.Count); err != nil {
			return nil, fmt.Errorf("scan kudos summary: %w", err)
		}
		result = append(result, item)
	}
	return result, rows.Err()
}

func (r *RetroRepository) EnsureTeamRetrospective(ctx context.Context, teamID, retroID domain.ID) error {
	var exists bool
	if err := r.db.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM retrospectives WHERE team_id = ? AND id = ?)`, teamID, retroID).Scan(&exists); err != nil {
		return fmt.Errorf("check retrospective team: %w", err)
	}
	if !exists {
		return app.ErrNotFound
	}
	return nil
}

func (r *RetroRepository) CreateCard(ctx context.Context, memberID domain.ID, card domain.Card) error {
	tx, err := r.db.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("begin card creation: %w", err)
	}
	defer func() { _ = tx.Rollback() }()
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
	if _, err := tx.ExecContext(ctx, `INSERT INTO cards (id, retro_id, column_id, body, edit_token_hash) VALUES (?, ?, ?, ?, ?)`,
		card.ID, card.RetroID, card.ColumnID, card.Body, card.EditTokenHash); err != nil {
		return fmt.Errorf("insert retrospective card: %w", err)
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("commit card creation: %w", err)
	}
	return nil
}

func (r *RetroRepository) ListOwnedCards(ctx context.Context, teamID, retroID domain.ID, hashes []string) ([]domain.Card, error) {
	if len(hashes) == 0 {
		return nil, nil
	}
	marks := strings.TrimRight(strings.Repeat("?,", len(hashes)), ",")
	args := []any{teamID, retroID}
	for _, hash := range hashes {
		args = append(args, hash)
	}
	rows, err := r.db.QueryContext(ctx, `SELECT c.id, c.retro_id, c.column_id, c.body, c.position FROM cards c
		JOIN retrospectives r ON r.id = c.retro_id WHERE r.team_id = ? AND r.id = ? AND r.phase = 'collect' AND c.edit_token_hash IN (`+marks+`) ORDER BY c.id`, args...)
	if err != nil {
		return nil, fmt.Errorf("query owned retrospective cards: %w", err)
	}
	defer func() { _ = rows.Close() }()
	var cards []domain.Card
	for rows.Next() {
		var c domain.Card
		var position sql.NullInt64
		if err := rows.Scan(&c.ID, &c.RetroID, &c.ColumnID, &c.Body, &position); err != nil {
			return nil, err
		}
		if position.Valid {
			p := int(position.Int64)
			c.Position = &p
		}
		cards = append(cards, c)
	}
	return cards, rows.Err()
}

func (r *RetroRepository) UpdateCard(ctx context.Context, memberID, retroID, cardID domain.ID, tokenHash, body string) error {
	result, err := r.db.ExecContext(ctx, `UPDATE cards SET body = ? WHERE retro_id = ? AND id = ? AND edit_token_hash = ?
		AND EXISTS (SELECT 1 FROM retrospectives r JOIN team_members m ON m.team_id = r.team_id
			WHERE r.id = cards.retro_id AND r.phase = 'collect' AND m.id = ? AND m.archived_at IS NULL)`, body, retroID, cardID, tokenHash, memberID)
	return requireOneRow(result, err)
}

func (r *RetroRepository) DeleteCard(ctx context.Context, memberID, retroID, cardID domain.ID, tokenHash string) error {
	result, err := r.db.ExecContext(ctx, `DELETE FROM cards WHERE retro_id = ? AND id = ? AND edit_token_hash = ?
		AND EXISTS (SELECT 1 FROM retrospectives r JOIN team_members m ON m.team_id = r.team_id
			WHERE r.id = cards.retro_id AND r.phase = 'collect' AND m.id = ? AND m.archived_at IS NULL)`, retroID, cardID, tokenHash, memberID)
	return requireOneRow(result, err)
}

func (r *RetroRepository) CreateKudos(ctx context.Context, senderID domain.ID, item domain.Kudos) error {
	tx, err := r.db.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("begin kudos creation: %w", err)
	}
	defer func() { _ = tx.Rollback() }()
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
	if _, err := tx.ExecContext(ctx, `INSERT INTO kudos (id, team_id, retro_id, column_id, recipient_member_id, message, edit_token_hash, position)
		SELECT ?, r.team_id, ?, ?, ?, ?, ?, COALESCE((SELECT max(position) + 1 FROM kudos WHERE retro_id = ?), 0) FROM retrospectives r WHERE r.id = ?`, item.ID, item.RetroID, item.ColumnID, item.RecipientMemberID, item.Message, item.EditTokenHash, item.RetroID, item.RetroID); err != nil {
		return fmt.Errorf("insert retrospective kudos: %w", err)
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("commit kudos creation: %w", err)
	}
	return nil
}

func (r *RetroRepository) ListOwnedKudos(ctx context.Context, teamID, retroID domain.ID, hashes []string) (items []domain.Kudos, returnErr error) {
	if len(hashes) == 0 {
		return nil, nil
	}
	marks := strings.TrimRight(strings.Repeat("?,", len(hashes)), ",")
	args := []any{teamID, retroID}
	for _, hash := range hashes {
		args = append(args, hash)
	}
	rows, err := r.db.QueryContext(ctx, `SELECT k.id,k.retro_id,k.column_id,k.recipient_member_id,m.display_name,COALESCE(m.avatar_color,''),k.message,k.position FROM kudos k JOIN retrospectives r ON r.id=k.retro_id JOIN team_members m ON m.id=k.recipient_member_id AND m.team_id=r.team_id WHERE r.team_id=? AND r.id=? AND r.phase='collect' AND k.edit_token_hash IN (`+marks+`) ORDER BY k.position`, args...)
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
		if err := rows.Scan(&item.ID, &item.RetroID, &item.ColumnID, &item.RecipientMemberID, &item.RecipientName, &item.RecipientColor, &item.Message, &item.Position); err != nil {
			return nil, err
		}
		items = append(items, item)
	}
	return items, rows.Err()
}

func (r *RetroRepository) UpdateKudos(ctx context.Context, memberID, retroID, kudosID domain.ID, tokenHash, recipientID, message string) error {
	tx, err := r.db.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("begin kudos update: %w", err)
	}
	defer func() { _ = tx.Rollback() }()
	result, err := tx.ExecContext(ctx, `UPDATE kudos SET recipient_member_id=?, message=? WHERE retro_id=? AND id=? AND edit_token_hash=? AND EXISTS(SELECT 1 FROM retrospectives r JOIN retro_columns c ON c.retro_id=r.id AND c.id=kudos.column_id AND c.kind='kudos' JOIN team_members m ON m.team_id=r.team_id AND m.id=? AND m.archived_at IS NULL JOIN team_members recipient ON recipient.team_id=r.team_id AND recipient.id=? AND recipient.archived_at IS NULL WHERE r.id=kudos.retro_id AND r.phase='collect' AND m.id<>recipient.id)`, recipientID, message, retroID, kudosID, tokenHash, memberID, recipientID)
	if err := requireOneRow(result, err); err != nil {
		return err
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("commit kudos update: %w", err)
	}
	return nil
}

func (r *RetroRepository) DeleteKudos(ctx context.Context, memberID, retroID, kudosID domain.ID, tokenHash string) error {
	result, err := r.db.ExecContext(ctx, `DELETE FROM kudos WHERE retro_id=? AND id=? AND edit_token_hash=? AND EXISTS(SELECT 1 FROM retrospectives r JOIN team_members m ON m.team_id=r.team_id WHERE r.id=kudos.retro_id AND r.phase='collect' AND m.id=? AND m.archived_at IS NULL)`, retroID, kudosID, tokenHash, memberID)
	return requireOneRow(result, err)
}

func (r *RetroRepository) RevealCards(ctx context.Context, teamID, retroID domain.ID, shuffle func([]domain.ID) error) error {
	tx, err := r.db.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("begin card reveal: %w", err)
	}
	defer func() { _ = tx.Rollback() }()
	result, err := tx.ExecContext(ctx, `UPDATE retrospectives SET phase = phase WHERE team_id = ? AND id = ? AND phase = 'collect'`, teamID, retroID)
	if err := requireOneRow(result, err); err != nil {
		return err
	}
	rows, err := tx.QueryContext(ctx, `SELECT id FROM cards WHERE retro_id = ? ORDER BY id`, retroID)
	if err != nil {
		return fmt.Errorf("query cards for reveal validation: %w", err)
	}
	var ids []domain.ID
	for rows.Next() {
		var id domain.ID
		if err := rows.Scan(&id); err != nil {
			_ = rows.Close()
			return fmt.Errorf("scan reveal card ID: %w", err)
		}
		ids = append(ids, id)
	}
	if err := rows.Err(); err != nil {
		_ = rows.Close()
		return fmt.Errorf("iterate reveal cards: %w", err)
	}
	if err := rows.Close(); err != nil {
		return fmt.Errorf("close reveal cards: %w", err)
	}
	if err := shuffle(ids); err != nil {
		return fmt.Errorf("shuffle cards for reveal: %w", err)
	}
	for position, id := range ids {
		if _, err := tx.ExecContext(ctx, `UPDATE cards SET position = ? WHERE retro_id = ? AND id = ?`, position, retroID, id); err != nil {
			return fmt.Errorf("set revealed card position: %w", err)
		}
	}
	kudosRows, err := tx.QueryContext(ctx, `SELECT id FROM kudos WHERE retro_id = ? ORDER BY id`, retroID)
	if err != nil {
		return fmt.Errorf("query kudos for reveal: %w", err)
	}
	var kudosIDs []domain.ID
	for kudosRows.Next() {
		var id domain.ID
		if err := kudosRows.Scan(&id); err != nil {
			_ = kudosRows.Close()
			return fmt.Errorf("scan kudos ID for reveal: %w", err)
		}
		kudosIDs = append(kudosIDs, id)
	}
	if err := kudosRows.Err(); err != nil {
		_ = kudosRows.Close()
		return fmt.Errorf("iterate kudos for reveal: %w", err)
	}
	if err := kudosRows.Close(); err != nil {
		return fmt.Errorf("close kudos for reveal: %w", err)
	}
	if err := shuffle(kudosIDs); err != nil {
		return fmt.Errorf("shuffle kudos for reveal: %w", err)
	}
	for position, id := range kudosIDs {
		if _, err := tx.ExecContext(ctx, `UPDATE kudos SET position = ? WHERE retro_id = ? AND id = ?`, position, retroID, id); err != nil {
			return fmt.Errorf("set revealed kudos position: %w", err)
		}
	}
	result, err = tx.ExecContext(ctx, `UPDATE retrospectives SET phase = 'grouping' WHERE team_id = ? AND id = ? AND phase = 'collect'`, teamID, retroID)
	if err := requireOneRow(result, err); err != nil {
		return err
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
		return domain.Retrospective{}, err
	}
	parsed, err := time.Parse(time.RFC3339Nano, createdAt)
	if err != nil {
		return domain.Retrospective{}, fmt.Errorf("parse retrospective creation time: %w", err)
	}
	retro.CreatedAt = parsed
	return retro, nil
}
