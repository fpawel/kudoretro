package sqlite

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"time"

	"github.com/fpawel/kudoretro/internal/app"
	"github.com/fpawel/kudoretro/internal/domain"
	modernsqlite "modernc.org/sqlite"
)

// TeamRepository сохраняет команды, ростер и одноразовые токены входа.
type TeamRepository struct {
	db *sql.DB
}

var (
	_ app.TeamRepository = (*TeamRepository)(nil)
)

func NewTeamRepository(db *sql.DB) *TeamRepository {
	return &TeamRepository{db: db}
}

func (r *TeamRepository) CreateTeam(ctx context.Context, team app.Team) error {
	_, err := r.db.ExecContext(ctx, `INSERT INTO teams (id, name, admin_password_hash, created_at)
		VALUES (?, ?, ?, ?)`, team.ID, team.Name, team.AdminPasswordHash, formatTime(team.CreatedAt))
	return err
}

func (r *TeamRepository) FindTeamByName(ctx context.Context, name string) (app.Team, error) {
	var team app.Team
	var createdAt string
	err := r.db.QueryRowContext(ctx, `SELECT id, name, admin_password_hash, created_at
		FROM teams WHERE name = ?`, name).
		Scan(&team.ID, &team.Name, &team.AdminPasswordHash, &createdAt)
	if errors.Is(err, sql.ErrNoRows) {
		return app.Team{}, app.ErrNotFound
	}
	if err != nil {
		return app.Team{}, fmt.Errorf("query team: %w", err)
	}
	team.CreatedAt, err = time.Parse(time.RFC3339Nano, createdAt)
	if err != nil {
		return app.Team{}, fmt.Errorf("parse team creation time: %w", err)
	}
	return team, nil
}

func (r *TeamRepository) FindTeamByID(ctx context.Context, id domain.ID) (app.Team, error) {
	var team app.Team
	var createdAt string
	err := r.db.QueryRowContext(ctx, `SELECT id, name, admin_password_hash, created_at FROM teams WHERE id = ?`, id).
		Scan(&team.ID, &team.Name, &team.AdminPasswordHash, &createdAt)
	if errors.Is(err, sql.ErrNoRows) {
		return app.Team{}, app.ErrNotFound
	}
	if err != nil {
		return app.Team{}, fmt.Errorf("query team by ID: %w", err)
	}
	team.CreatedAt, err = time.Parse(time.RFC3339Nano, createdAt)
	if err != nil {
		return app.Team{}, fmt.Errorf("parse team creation time: %w", err)
	}
	return team, nil
}

func (r *TeamRepository) UpdateAdminPassword(ctx context.Context, teamID domain.ID, passwordHash string) error {
	result, err := r.db.ExecContext(ctx, `UPDATE teams SET admin_password_hash = ? WHERE id = ?`, passwordHash, teamID)
	if err := requireOneRow(result, err); err != nil {
		return fmt.Errorf("update administrator password hash: %w", err)
	}
	return nil
}

func (r *TeamRepository) ListMembers(ctx context.Context, teamID domain.ID) (members []app.Member, returnErr error) {
	rows, err := r.db.QueryContext(ctx, `SELECT id, team_id, display_name, COALESCE(email, ''), COALESCE(avatar_color, ''), position, archived_at
		FROM team_members WHERE team_id = ? ORDER BY position, id`, teamID)
	if err != nil {
		return nil, fmt.Errorf("query team roster: %w", err)
	}
	defer func() {
		if err := rows.Close(); err != nil {
			returnErr = errors.Join(returnErr, fmt.Errorf("close team roster rows: %w", err))
		}
	}()

	for rows.Next() {
		var member app.Member
		var archivedAt sql.NullString
		if err := rows.Scan(&member.ID, &member.TeamID, &member.DisplayName, &member.Email, &member.AvatarColor, &member.Position, &archivedAt); err != nil {
			return nil, fmt.Errorf("scan team member: %w", err)
		}
		if archivedAt.Valid {
			parsed, err := time.Parse(time.RFC3339Nano, archivedAt.String)
			if err != nil {
				return nil, fmt.Errorf("parse member archive time: %w", err)
			}
			member.ArchivedAt = &parsed
		}
		members = append(members, member)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate team roster: %w", err)
	}
	return members, nil
}

func (r *TeamRepository) MemberEmailExists(ctx context.Context, teamID domain.ID, email string) (bool, error) {
	var exists bool
	err := r.db.QueryRowContext(ctx, `SELECT EXISTS (
		SELECT 1 FROM team_members WHERE team_id = ? AND email = ?
	)`, teamID, email).Scan(&exists)
	if err != nil {
		return false, fmt.Errorf("check member email: %w", err)
	}
	return exists, nil
}

func (r *TeamRepository) CreateMember(ctx context.Context, member app.Member) error {
	_, err := r.db.ExecContext(ctx, `INSERT INTO team_members (id, team_id, display_name, email, position)
		SELECT ?, ?, ?, ?, COALESCE(MAX(position), -1) + 1 FROM team_members WHERE team_id = ?`,
		member.ID, member.TeamID, member.DisplayName, member.Email, member.TeamID)
	if err != nil {
		if isDuplicateMemberEmail(err) {
			return app.ErrDuplicateEmail
		}
		return fmt.Errorf("insert team member: %w", err)
	}
	return nil
}

func (r *TeamRepository) UpdateMember(ctx context.Context, teamID, memberID domain.ID, displayName, email string) error {
	tx, err := r.db.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("begin member update: %w", err)
	}
	defer func() { _ = tx.Rollback() }()
	var currentEmail string
	err = tx.QueryRowContext(ctx, `SELECT email FROM team_members WHERE team_id = ? AND id = ? AND archived_at IS NULL`, teamID, memberID).Scan(&currentEmail)
	if errors.Is(err, sql.ErrNoRows) {
		return app.ErrNotFound
	}
	if err != nil {
		return fmt.Errorf("load member before update: %w", err)
	}
	result, err := tx.ExecContext(ctx, `UPDATE team_members SET display_name = ?, email = ?
		WHERE team_id = ? AND id = ? AND archived_at IS NULL`, displayName, email, teamID, memberID)
	if isDuplicateMemberEmail(err) {
		return app.ErrDuplicateEmail
	}
	if err := requireOneRow(result, err); err != nil {
		return err
	}
	if currentEmail != email {
		if _, err := tx.ExecContext(ctx, `UPDATE login_tokens SET used_at = ? WHERE member_id = ? AND used_at IS NULL`, formatTime(time.Now().UTC()), memberID); err != nil {
			return fmt.Errorf("invalidate member login tokens after email change: %w", err)
		}
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("commit member update: %w", err)
	}
	return nil
}

func (r *TeamRepository) RestoreMember(ctx context.Context, teamID, memberID domain.ID, displayName, email string) error {
	tx, err := r.db.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("begin member restore: %w", err)
	}
	defer func() { _ = tx.Rollback() }()
	result, err := tx.ExecContext(ctx, `UPDATE team_members SET display_name = ?, email = ?, archived_at = NULL
		WHERE team_id = ? AND id = ? AND archived_at IS NOT NULL`, displayName, email, teamID, memberID)
	if isDuplicateMemberEmail(err) {
		return app.ErrDuplicateEmail
	}
	if err := requireOneRow(result, err); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, `UPDATE login_tokens SET used_at = ? WHERE member_id = ? AND used_at IS NULL`, formatTime(time.Now().UTC()), memberID); err != nil {
		return fmt.Errorf("invalidate restored member login tokens: %w", err)
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("commit member restore: %w", err)
	}
	return nil
}

func isDuplicateMemberEmail(err error) bool {
	var sqliteErr *modernsqlite.Error
	return errors.As(err, &sqliteErr) && sqliteErr.Code() == 2067
}

func (r *TeamRepository) ArchiveMember(ctx context.Context, teamID, memberID domain.ID, archivedAt time.Time) error {
	tx, err := r.db.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("begin archive transaction: %w", err)
	}
	defer func() { _ = tx.Rollback() }()
	archived := formatTime(archivedAt)
	result, err := tx.ExecContext(ctx, `UPDATE team_members SET email = NULL, archived_at = ?
		WHERE team_id = ? AND id = ? AND archived_at IS NULL`, archived, teamID, memberID)
	if err := requireOneRow(result, err); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, `UPDATE login_tokens SET used_at = ? WHERE member_id = ? AND used_at IS NULL`, archived, memberID); err != nil {
		return fmt.Errorf("invalidate member login tokens: %w", err)
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("commit member archive: %w", err)
	}
	return nil
}

func (r *TeamRepository) FindActiveMember(ctx context.Context, teamID, memberID domain.ID) (app.Member, error) {
	var member app.Member
	err := r.db.QueryRowContext(ctx, `SELECT id, team_id, display_name, email, COALESCE(avatar_color, ''), position
		FROM team_members WHERE team_id = ? AND id = ? AND archived_at IS NULL`, teamID, memberID).
		Scan(&member.ID, &member.TeamID, &member.DisplayName, &member.Email, &member.AvatarColor, &member.Position)
	if errors.Is(err, sql.ErrNoRows) {
		return app.Member{}, app.ErrNotFound
	}
	if err != nil {
		return app.Member{}, fmt.Errorf("query active team member: %w", err)
	}
	return member, nil
}

func (r *TeamRepository) FindActiveMemberByEmail(ctx context.Context, teamID domain.ID, email string) (app.Member, error) {
	var member app.Member
	err := r.db.QueryRowContext(ctx, `SELECT id, team_id, display_name, email, COALESCE(avatar_color, ''), position
		FROM team_members WHERE team_id = ? AND email = ? AND archived_at IS NULL`, teamID, email).
		Scan(&member.ID, &member.TeamID, &member.DisplayName, &member.Email, &member.AvatarColor, &member.Position)
	if errors.Is(err, sql.ErrNoRows) {
		return app.Member{}, app.ErrNotFound
	}
	if err != nil {
		return app.Member{}, fmt.Errorf("query member by email: %w", err)
	}
	return member, nil
}

func (r *TeamRepository) CreateLoginToken(ctx context.Context, memberID domain.ID, tokenHash string, expiresAt time.Time) error {
	_, err := r.db.ExecContext(ctx, `INSERT INTO login_tokens (token_hash, member_id, expires_at) VALUES (?, ?, ?)`,
		tokenHash, memberID, formatTime(expiresAt))
	if err != nil {
		return fmt.Errorf("insert login token: %w", err)
	}
	return nil
}

func (r *TeamRepository) ConsumeLoginToken(ctx context.Context, tokenHash string, consumedAt time.Time) (app.Member, error) {
	tx, err := r.db.BeginTx(ctx, nil)
	if err != nil {
		return app.Member{}, fmt.Errorf("begin token consumption: %w", err)
	}
	defer func() { _ = tx.Rollback() }()
	consumed := formatTime(consumedAt)
	result, err := tx.ExecContext(ctx, `UPDATE login_tokens SET used_at = ?
		WHERE token_hash = ? AND used_at IS NULL AND expires_at > ?
		AND EXISTS (SELECT 1 FROM team_members WHERE team_members.id = login_tokens.member_id
			AND team_members.archived_at IS NULL AND team_members.email IS NOT NULL)`, consumed, tokenHash, consumed)
	if err := requireOneRow(result, err); err != nil {
		if errors.Is(err, app.ErrNotFound) {
			return app.Member{}, app.ErrNotFound
		}
		return app.Member{}, fmt.Errorf("mark login token as used: %w", err)
	}
	var member app.Member
	err = tx.QueryRowContext(ctx, `SELECT team_members.id, team_members.team_id, team_members.display_name,
		team_members.email, COALESCE(team_members.avatar_color, ''), team_members.position
		FROM team_members JOIN login_tokens ON login_tokens.member_id = team_members.id
		WHERE login_tokens.token_hash = ?`, tokenHash).
		Scan(&member.ID, &member.TeamID, &member.DisplayName, &member.Email, &member.AvatarColor, &member.Position)
	if err != nil {
		return app.Member{}, fmt.Errorf("load token member: %w", err)
	}
	if err := tx.Commit(); err != nil {
		return app.Member{}, fmt.Errorf("commit token consumption: %w", err)
	}
	return member, nil
}

func requireOneRow(result sql.Result, err error) error {
	if err != nil {
		return err
	}
	count, err := result.RowsAffected()
	if err != nil {
		return fmt.Errorf("check affected rows: %w", err)
	}
	if count != 1 {
		return app.ErrNotFound
	}
	return nil
}

func formatTime(value time.Time) string {
	return value.UTC().Format(time.RFC3339Nano)
}
