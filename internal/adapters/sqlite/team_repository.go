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
	_ app.TeamRepository    = TeamRepository{}
	_ app.ProfileRepository = TeamRepository{}
	_ app.AvatarRepository  = TeamRepository{}
)

func NewTeamRepository(db *sql.DB) TeamRepository {
	return TeamRepository{db: db}
}

func (r TeamRepository) CreateTeam(ctx context.Context, team app.Team) error {
	_, err := r.db.ExecContext(ctx, `INSERT INTO teams (id, name, admin_password_hash, created_at)
		VALUES (?, ?, ?, ?)`, team.ID, team.Name, team.AdminPasswordHash, formatTime(team.CreatedAt))
	return err //nolint:wrapcheck // Ошибка передаётся выше без изменения её семантики.
}

func (r TeamRepository) FindTeamByName(ctx context.Context, name string) (app.Team, error) {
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

func (r TeamRepository) FindTeamByID(ctx context.Context, id domain.ID) (app.Team, error) {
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

func (r TeamRepository) UpdateAdminPassword(ctx context.Context, teamID domain.ID, passwordHash string) error {
	result, err := r.db.ExecContext(ctx, `UPDATE teams SET admin_password_hash = ? WHERE id = ?`, passwordHash, teamID)
	if operationErr := requireOneRow(result, err); operationErr != nil {
		return fmt.Errorf("update administrator password hash: %w", operationErr)
	}
	return nil
}

func (r TeamRepository) ListMembers(ctx context.Context, teamID domain.ID) (members []app.Member, returnErr error) {
	rows, err := r.db.QueryContext(ctx, `SELECT m.id, m.team_id, m.display_name, COALESCE(m.email, ''), COALESCE(m.avatar_color, ''), m.position, m.archived_at, COALESCE(a.updated_at, '')
		FROM team_members m LEFT JOIN member_avatars a ON a.team_id=m.team_id AND a.member_id=m.id
		WHERE m.team_id = ? ORDER BY m.position, m.id`, teamID)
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
		var avatarUpdatedAt string
		if err := rows.Scan(&member.ID, &member.TeamID, &member.DisplayName, &member.Email, &member.AvatarColor, &member.Position, &archivedAt, &avatarUpdatedAt); err != nil {
			return nil, fmt.Errorf("scan team member: %w", err)
		}
		if archivedAt.Valid {
			parsed, err := time.Parse(time.RFC3339Nano, archivedAt.String)
			if err != nil {
				return nil, fmt.Errorf("parse member archive time: %w", err)
			}
			member.ArchivedAt = &parsed
		}
		if avatarUpdatedAt != "" {
			parsed, err := time.Parse(time.RFC3339Nano, avatarUpdatedAt)
			if err != nil {
				return nil, fmt.Errorf("parse member avatar update time: %w", err)
			}
			member.AvatarUpdatedAt = &parsed
		}
		members = append(members, member)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate team roster: %w", err)
	}
	return members, nil
}

func (r TeamRepository) MemberEmailExists(ctx context.Context, teamID domain.ID, email string) (bool, error) {
	var exists bool
	err := r.db.QueryRowContext(ctx, `SELECT EXISTS (
		SELECT 1 FROM team_members WHERE team_id = ? AND email = ?
	)`, teamID, email).Scan(&exists)
	if err != nil {
		return false, fmt.Errorf("check member email: %w", err)
	}
	return exists, nil
}

//nolint:gocritic // Сигнатура задана app.TeamRepository; доменный интерфейс принимает значение.
func (r TeamRepository) CreateMember(ctx context.Context, member app.Member) error {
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

func (r TeamRepository) UpdateMember(ctx context.Context, teamID, memberID domain.ID, displayName, email string) error {
	tx, err := r.db.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("begin member update: %w", err)
	}
	defer func() { _ = tx.Rollback() }() //nolint:errcheck // Rollback нужен для очистки транзакции при раннем выходе.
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
	if operationErr := requireOneRow(result, err); operationErr != nil {
		return operationErr
	}
	if currentEmail != email {
		if _, err := tx.ExecContext(ctx, `DELETE FROM login_tokens WHERE member_id = ? AND used_at IS NULL`, memberID); err != nil {
			return fmt.Errorf("invalidate member login tokens after email change: %w", err)
		}
		if _, err := tx.ExecContext(ctx, `DELETE FROM email_change_requests WHERE member_id = ?`, memberID); err != nil {
			return fmt.Errorf("delete pending email changes after administrator update: %w", err)
		}
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("commit member update: %w", err)
	}
	return nil
}

func (r TeamRepository) UpdateMemberName(ctx context.Context, teamID, memberID domain.ID, displayName string) error {
	result, err := r.db.ExecContext(ctx, `UPDATE team_members SET display_name = ?
		WHERE team_id = ? AND id = ? AND archived_at IS NULL`, displayName, teamID, memberID)
	if operationErr := requireOneRow(result, err); operationErr != nil {
		return operationErr
	}
	return nil
}

func (r TeamRepository) RestoreMember(ctx context.Context, teamID, memberID domain.ID, displayName, email string) error {
	tx, err := r.db.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("begin member restore: %w", err)
	}
	defer func() { _ = tx.Rollback() }() //nolint:errcheck // Rollback нужен для очистки транзакции при раннем выходе.
	result, err := tx.ExecContext(ctx, `UPDATE team_members SET display_name = ?, email = ?, archived_at = NULL
		WHERE team_id = ? AND id = ? AND archived_at IS NOT NULL`, displayName, email, teamID, memberID)
	if isDuplicateMemberEmail(err) {
		return app.ErrDuplicateEmail
	}
	if operationErr := requireOneRow(result, err); operationErr != nil {
		return operationErr
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM login_tokens WHERE member_id = ? AND used_at IS NULL`, memberID); err != nil {
		return fmt.Errorf("invalidate restored member login tokens: %w", err)
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM email_change_requests WHERE member_id = ?`, memberID); err != nil {
		return fmt.Errorf("delete pending email changes for restored member: %w", err)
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

func (r TeamRepository) ArchiveMember(ctx context.Context, teamID, memberID domain.ID, archivedAt time.Time) error {
	tx, err := r.db.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("begin archive transaction: %w", err)
	}
	defer func() { _ = tx.Rollback() }() //nolint:errcheck // Rollback очищает транзакцию при раннем выходе.
	archived := formatTime(archivedAt)
	result, err := tx.ExecContext(ctx, `UPDATE team_members SET email = NULL, archived_at = ?
		WHERE team_id = ? AND id = ? AND archived_at IS NULL`, archived, teamID, memberID)
	if operationErr := requireOneRow(result, err); operationErr != nil {
		return operationErr
	}
	if _, err := tx.ExecContext(ctx, `UPDATE login_tokens SET used_at = ? WHERE member_id = ? AND used_at IS NULL`, archived, memberID); err != nil {
		return fmt.Errorf("invalidate member login tokens: %w", err)
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM email_change_requests WHERE member_id = ?`, memberID); err != nil {
		return fmt.Errorf("delete pending email changes for archived member: %w", err)
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM member_avatars WHERE team_id = ? AND member_id = ?`, teamID, memberID); err != nil {
		return fmt.Errorf("delete archived member avatar: %w", err)
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("commit member archive: %w", err)
	}
	return nil
}

func (r TeamRepository) FindActiveMember(ctx context.Context, teamID, memberID domain.ID) (app.Member, error) {
	var member app.Member
	var avatarUpdatedAt string
	err := r.db.QueryRowContext(ctx, `SELECT m.id, m.team_id, m.display_name, m.email, COALESCE(m.avatar_color, ''), m.position, COALESCE(a.updated_at, '')
		FROM team_members m LEFT JOIN member_avatars a ON a.team_id=m.team_id AND a.member_id=m.id
		WHERE m.team_id = ? AND m.id = ? AND m.archived_at IS NULL`, teamID, memberID).
		Scan(&member.ID, &member.TeamID, &member.DisplayName, &member.Email, &member.AvatarColor, &member.Position, &avatarUpdatedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return app.Member{}, app.ErrNotFound
	}
	if err != nil {
		return app.Member{}, fmt.Errorf("query active team member: %w", err)
	}
	if err := setAvatarUpdatedAt(&member, avatarUpdatedAt); err != nil {
		return app.Member{}, err
	}
	return member, nil
}

func (r TeamRepository) FindActiveMemberByEmail(ctx context.Context, teamID domain.ID, email string) (app.Member, error) {
	var member app.Member
	var avatarUpdatedAt string
	err := r.db.QueryRowContext(ctx, `SELECT m.id, m.team_id, m.display_name, m.email, COALESCE(m.avatar_color, ''), m.position, COALESCE(a.updated_at, '')
		FROM team_members m LEFT JOIN member_avatars a ON a.team_id=m.team_id AND a.member_id=m.id
		WHERE m.team_id = ? AND m.email = ? AND m.archived_at IS NULL`, teamID, email).
		Scan(&member.ID, &member.TeamID, &member.DisplayName, &member.Email, &member.AvatarColor, &member.Position, &avatarUpdatedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return app.Member{}, app.ErrNotFound
	}
	if err != nil {
		return app.Member{}, fmt.Errorf("query member by email: %w", err)
	}
	if err := setAvatarUpdatedAt(&member, avatarUpdatedAt); err != nil {
		return app.Member{}, err
	}
	return member, nil
}

func setAvatarUpdatedAt(member *app.Member, value string) error {
	if value == "" {
		return nil
	}
	parsed, err := time.Parse(time.RFC3339Nano, value)
	if err != nil {
		return fmt.Errorf("parse member avatar update time: %w", err)
	}
	member.AvatarUpdatedAt = &parsed
	return nil
}

func (r TeamRepository) SaveAvatar(ctx context.Context, teamID, memberID domain.ID, image []byte, updatedAt time.Time) error {
	tx, err := r.db.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("begin member avatar transaction: %w", err)
	}
	defer func() { _ = tx.Rollback() }() //nolint:errcheck // Rollback очищает транзакцию при раннем выходе.
	var previous string
	err = tx.QueryRowContext(ctx, `SELECT COALESCE(a.updated_at, '') FROM team_members m
		LEFT JOIN member_avatars a ON a.team_id=m.team_id AND a.member_id=m.id
		WHERE m.team_id=? AND m.id=? AND m.archived_at IS NULL`, teamID, memberID).Scan(&previous)
	if errors.Is(err, sql.ErrNoRows) {
		return app.ErrNotFound
	}
	if err != nil {
		return fmt.Errorf("check active member for avatar: %w", err)
	}
	if previous != "" {
		previousAt, parseErr := time.Parse(time.RFC3339Nano, previous)
		if parseErr != nil {
			return fmt.Errorf("parse previous avatar update time: %w", parseErr)
		}
		if !updatedAt.After(previousAt) {
			updatedAt = previousAt.Add(time.Second)
		}
	}
	if _, err := tx.ExecContext(ctx, `INSERT INTO member_avatars (team_id, member_id, image, updated_at) VALUES (?, ?, ?, ?)
		ON CONFLICT (team_id, member_id) DO UPDATE SET image=excluded.image, updated_at=excluded.updated_at`, teamID, memberID, image, formatTime(updatedAt)); err != nil {
		return fmt.Errorf("upsert member avatar: %w", err)
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("commit member avatar: %w", err)
	}
	return nil
}

func (r TeamRepository) FindAvatar(ctx context.Context, teamID, memberID domain.ID) (app.Avatar, error) {
	var avatar app.Avatar
	var updatedAt string
	err := r.db.QueryRowContext(ctx, `SELECT image, updated_at FROM member_avatars WHERE team_id=? AND member_id=?`, teamID, memberID).Scan(&avatar.Image, &updatedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return app.Avatar{}, app.ErrNotFound
	}
	if err != nil {
		return app.Avatar{}, fmt.Errorf("query member avatar: %w", err)
	}
	avatar.UpdatedAt, err = time.Parse(time.RFC3339Nano, updatedAt)
	if err != nil {
		return app.Avatar{}, fmt.Errorf("parse member avatar update time: %w", err)
	}
	return avatar, nil
}

func (r TeamRepository) DeleteAvatar(ctx context.Context, teamID, memberID domain.ID) error {
	_, err := r.db.ExecContext(ctx, `DELETE FROM member_avatars WHERE team_id=? AND member_id=?`, teamID, memberID)
	if err != nil {
		return fmt.Errorf("delete member avatar: %w", err)
	}
	return nil
}

func (r TeamRepository) CreateLoginToken(ctx context.Context, memberID domain.ID, tokenHash string, expiresAt time.Time) error {
	_, err := r.db.ExecContext(ctx, `INSERT INTO login_tokens (token_hash, member_id, expires_at) VALUES (?, ?, ?)`,
		tokenHash, memberID, formatTime(expiresAt))
	if err != nil {
		return fmt.Errorf("insert login token: %w", err)
	}
	return nil
}

func (r TeamRepository) ConsumeLoginToken(ctx context.Context, tokenHash string, consumedAt time.Time) (app.Member, error) {
	tx, err := r.db.BeginTx(ctx, nil)
	if err != nil {
		return app.Member{}, fmt.Errorf("begin token consumption: %w", err)
	}
	defer func() { _ = tx.Rollback() }() //nolint:errcheck // Rollback очищает транзакцию при раннем выходе.
	consumed := formatTime(consumedAt)
	result, err := tx.ExecContext(ctx, `UPDATE login_tokens SET used_at = ?
		WHERE token_hash = ? AND used_at IS NULL AND expires_at > ?
		AND EXISTS (SELECT 1 FROM team_members WHERE team_members.id = login_tokens.member_id
			AND team_members.archived_at IS NULL AND team_members.email IS NOT NULL)`, consumed, tokenHash, consumed)
	if operationErr := requireOneRow(result, err); operationErr != nil {
		if errors.Is(operationErr, app.ErrNotFound) {
			return app.Member{}, app.ErrNotFound
		}
		return app.Member{}, fmt.Errorf("mark login token as used: %w", operationErr)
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

//nolint:gocritic // Сигнатура задана app.ProfileRepository; доменный интерфейс принимает значение.
func (r TeamRepository) CreateEmailChangeRequest(ctx context.Context, request app.EmailChangeRequest) error {
	tx, err := r.db.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("begin email change request: %w", err)
	}
	defer func() { _ = tx.Rollback() }() //nolint:errcheck // Rollback очищает транзакцию при раннем выходе.
	createdAt := formatTime(request.CreatedAt)
	var active bool
	if operationErr := tx.QueryRowContext(ctx, `SELECT EXISTS (
		SELECT 1 FROM team_members WHERE team_id = ? AND id = ? AND archived_at IS NULL AND email IS NOT NULL
	)`, request.TeamID, request.MemberID).Scan(&active); operationErr != nil {
		return fmt.Errorf("check active member for email change: %w", operationErr)
	}
	if !active {
		return app.ErrNotFound
	}
	var occupied bool
	if operationErr := tx.QueryRowContext(ctx, `SELECT EXISTS (
		SELECT 1 FROM team_members WHERE team_id = ? AND email = ? AND archived_at IS NULL AND id <> ?
	)`, request.TeamID, request.NewEmail, request.MemberID).Scan(&occupied); operationErr != nil {
		return fmt.Errorf("check email change address availability: %w", operationErr)
	}
	if occupied {
		return app.ErrDuplicateEmail
	}
	if _, operationErr := tx.ExecContext(ctx, `DELETE FROM email_change_requests WHERE expires_at <= ?`, createdAt); operationErr != nil {
		return fmt.Errorf("delete expired email change requests: %w", operationErr)
	}
	if _, operationErr := tx.ExecContext(ctx, `DELETE FROM email_change_requests WHERE team_id = ? AND member_id = ?`, request.TeamID, request.MemberID); operationErr != nil {
		return fmt.Errorf("replace previous email change request: %w", operationErr)
	}
	_, err = tx.ExecContext(ctx, `INSERT INTO email_change_requests
		(id, team_id, member_id, new_email, token_hash, expires_at, created_at)
		VALUES (?, ?, ?, ?, ?, ?, ?)`, request.ID, request.TeamID, request.MemberID, request.NewEmail,
		request.TokenHash, formatTime(request.ExpiresAt), createdAt)
	if err != nil {
		return fmt.Errorf("insert email change request: %w", err)
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("commit email change request: %w", err)
	}
	return nil
}

func (r TeamRepository) PendingEmailChange(ctx context.Context, teamID, memberID domain.ID, now time.Time) (app.EmailChangeRequest, error) {
	return r.loadEmailChangeRequest(ctx, `WHERE requests.team_id = ? AND requests.member_id = ? AND requests.expires_at > ?`,
		teamID, memberID, formatTime(now))
}

func (r TeamRepository) EmailChangeByToken(ctx context.Context, tokenHash string, now time.Time) (app.EmailChangeRequest, error) {
	return r.loadEmailChangeRequest(ctx, `WHERE requests.token_hash = ? AND requests.expires_at > ?`, tokenHash, formatTime(now))
}

func (r TeamRepository) loadEmailChangeRequest(ctx context.Context, condition string, args ...any) (app.EmailChangeRequest, error) {
	var request app.EmailChangeRequest
	var expiresAt, createdAt string
	query := `SELECT requests.id, requests.team_id, requests.member_id, requests.new_email,
		requests.token_hash, requests.expires_at, requests.created_at
		FROM email_change_requests AS requests
		JOIN team_members AS members ON members.team_id = requests.team_id AND members.id = requests.member_id
		` + condition + ` AND members.archived_at IS NULL AND members.email IS NOT NULL`
	err := r.db.QueryRowContext(ctx, query, args...).Scan(&request.ID, &request.TeamID, &request.MemberID,
		&request.NewEmail, &request.TokenHash, &expiresAt, &createdAt)
	if errors.Is(err, sql.ErrNoRows) {
		return app.EmailChangeRequest{}, app.ErrNotFound
	}
	if err != nil {
		return app.EmailChangeRequest{}, fmt.Errorf("query pending email change: %w", err)
	}
	request.ExpiresAt, err = time.Parse(time.RFC3339Nano, expiresAt)
	if err != nil {
		return app.EmailChangeRequest{}, fmt.Errorf("parse email change expiration: %w", err)
	}
	request.CreatedAt, err = time.Parse(time.RFC3339Nano, createdAt)
	if err != nil {
		return app.EmailChangeRequest{}, fmt.Errorf("parse email change creation time: %w", err)
	}
	return request, nil
}

func (r TeamRepository) ConfirmEmailChange(ctx context.Context, tokenHash string, confirmedAt time.Time) (app.EmailChangeResult, error) {
	tx, err := r.db.BeginTx(ctx, nil)
	if err != nil {
		return app.EmailChangeResult{}, fmt.Errorf("begin email confirmation: %w", err)
	}
	defer func() { _ = tx.Rollback() }() //nolint:errcheck // Rollback очищает транзакцию при раннем выходе.
	var request app.EmailChangeRequest
	var expiresAt string
	err = tx.QueryRowContext(ctx, `SELECT requests.team_id, requests.member_id, requests.new_email, requests.expires_at
		FROM email_change_requests AS requests
		JOIN team_members AS members ON members.team_id = requests.team_id AND members.id = requests.member_id
		WHERE requests.token_hash = ? AND requests.expires_at > ?
		AND members.archived_at IS NULL AND members.email IS NOT NULL`, tokenHash, formatTime(confirmedAt)).
		Scan(&request.TeamID, &request.MemberID, &request.NewEmail, &expiresAt)
	if errors.Is(err, sql.ErrNoRows) {
		return app.EmailChangeResult{}, app.ErrNotFound
	}
	if err != nil {
		return app.EmailChangeResult{}, fmt.Errorf("load email change confirmation: %w", err)
	}
	var occupied bool
	if operationErr := tx.QueryRowContext(ctx, `SELECT EXISTS (
		SELECT 1 FROM team_members WHERE team_id = ? AND id <> ? AND email = ? AND archived_at IS NULL
	)`, request.TeamID, request.MemberID, request.NewEmail).Scan(&occupied); operationErr != nil {
		return app.EmailChangeResult{}, fmt.Errorf("check confirmed email availability: %w", operationErr)
	}
	if occupied {
		return app.EmailChangeResult{}, app.ErrDuplicateEmail
	}
	var oldEmail string
	if operationErr := tx.QueryRowContext(ctx, `SELECT email FROM team_members WHERE team_id = ? AND id = ? AND archived_at IS NULL`, request.TeamID, request.MemberID).Scan(&oldEmail); operationErr != nil {
		if errors.Is(operationErr, sql.ErrNoRows) {
			return app.EmailChangeResult{}, app.ErrNotFound
		}
		return app.EmailChangeResult{}, fmt.Errorf("load current member email: %w", operationErr)
	}
	result, err := tx.ExecContext(ctx, `UPDATE team_members SET email = ? WHERE team_id = ? AND id = ? AND archived_at IS NULL`, request.NewEmail, request.TeamID, request.MemberID)
	if isDuplicateMemberEmail(err) {
		return app.EmailChangeResult{}, app.ErrDuplicateEmail
	}
	if operationErr := requireOneRow(result, err); operationErr != nil {
		return app.EmailChangeResult{}, operationErr
	}
	if _, operationErr := tx.ExecContext(ctx, `DELETE FROM email_change_requests WHERE team_id = ? AND member_id = ?`, request.TeamID, request.MemberID); operationErr != nil {
		return app.EmailChangeResult{}, fmt.Errorf("delete confirmed email change requests: %w", operationErr)
	}
	if _, operationErr := tx.ExecContext(ctx, `DELETE FROM login_tokens WHERE member_id = ? AND used_at IS NULL`, request.MemberID); operationErr != nil {
		return app.EmailChangeResult{}, fmt.Errorf("invalidate login tokens after email confirmation: %w", operationErr)
	}
	var member app.Member
	err = tx.QueryRowContext(ctx, `SELECT id, team_id, display_name, email, COALESCE(avatar_color, ''), position
		FROM team_members WHERE team_id = ? AND id = ?`, request.TeamID, request.MemberID).
		Scan(&member.ID, &member.TeamID, &member.DisplayName, &member.Email, &member.AvatarColor, &member.Position)
	if err != nil {
		return app.EmailChangeResult{}, fmt.Errorf("load member after email confirmation: %w", err)
	}
	if err := tx.Commit(); err != nil {
		return app.EmailChangeResult{}, fmt.Errorf("commit email confirmation: %w", err)
	}
	return app.EmailChangeResult{Member: member, OldEmail: oldEmail, NewEmail: request.NewEmail}, nil
}

func (r TeamRepository) CancelEmailChange(ctx context.Context, teamID, memberID domain.ID) error {
	_, err := r.db.ExecContext(ctx, `DELETE FROM email_change_requests WHERE team_id = ? AND member_id = ?`, teamID, memberID)
	if err != nil {
		return fmt.Errorf("cancel email change request: %w", err)
	}
	return nil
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
