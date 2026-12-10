package sqlite

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"time"

	"github.com/fpawel/kudoretro/internal/adapters/sqlite/sqlcgen"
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

func (r TeamRepository) CreateTeam(ctx context.Context, team *app.Team) error {
	err := sqlcgen.New(r.db).CreateTeam(ctx, sqlcgen.CreateTeamParams{
		ID: string(team.ID), Name: team.Name, AdminPasswordHash: team.AdminPasswordHash, CreatedAt: formatTime(team.CreatedAt),
	})
	if err != nil {
		return fmt.Errorf("insert team: %w", err)
	}
	return nil
}

func (r TeamRepository) FindTeamByName(ctx context.Context, name string) (app.Team, error) {
	row, err := sqlcgen.New(r.db).FindTeamByName(ctx, name)
	if errors.Is(err, sql.ErrNoRows) {
		return app.Team{}, app.ErrNotFound
	}
	if err != nil {
		return app.Team{}, fmt.Errorf("query team: %w", err)
	}
	return mapTeam(row.ID, row.Name, row.AdminPasswordHash, row.AuthMode, row.CreatedAt, "parse team creation time")
}

func (r TeamRepository) FindTeamByID(ctx context.Context, id domain.ID) (app.Team, error) {
	row, err := sqlcgen.New(r.db).FindTeamByID(ctx, string(id))
	if errors.Is(err, sql.ErrNoRows) {
		return app.Team{}, app.ErrNotFound
	}
	if err != nil {
		return app.Team{}, fmt.Errorf("query team by ID: %w", err)
	}
	return mapTeam(row.ID, row.Name, row.AdminPasswordHash, row.AuthMode, row.CreatedAt, "parse team creation time")
}

func (r TeamRepository) UpdateAdminPassword(ctx context.Context, teamID domain.ID, passwordHash string) error {
	count, err := sqlcgen.New(r.db).UpdateAdminPassword(ctx, sqlcgen.UpdateAdminPasswordParams{PasswordHash: passwordHash, TeamID: string(teamID)})
	if operationErr := requireAffectedRow(count, err); operationErr != nil {
		return fmt.Errorf("update administrator password hash: %w", operationErr)
	}
	return nil
}

func (r TeamRepository) ListMembers(ctx context.Context, teamID domain.ID) ([]app.Member, error) {
	rows, err := sqlcgen.New(r.db).ListMembers(ctx, string(teamID))
	if err != nil {
		return nil, fmt.Errorf("query team roster: %w", err)
	}
	var members []app.Member
	for i := range rows {
		row := rows[i]
		member, err := mapMember(row.ID, row.TeamID, row.DisplayName, row.Email, row.AvatarColor,
			row.Position, row.ArchivedAt, row.AvatarUpdatedAt)
		if err != nil {
			return nil, err
		}
		members = append(members, member)
	}
	return members, nil
}

func (r TeamRepository) MemberEmailExists(ctx context.Context, teamID domain.ID, email string) (bool, error) {
	exists, err := sqlcgen.New(r.db).MemberEmailExists(ctx, sqlcgen.MemberEmailExistsParams{TeamID: string(teamID), Email: textParam(email)})
	if err != nil {
		return false, fmt.Errorf("check member email: %w", err)
	}
	return exists, nil
}

func (r TeamRepository) CreateMember(ctx context.Context, member *app.Member) error {
	err := sqlcgen.New(r.db).CreateMember(ctx, sqlcgen.CreateMemberParams{
		ID: string(member.ID), TeamID: string(member.TeamID), DisplayName: member.DisplayName, Email: member.Email,
	})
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
	defer func() { _ = tx.Rollback() }()
	q := sqlcgen.New(tx)
	currentEmail, err := q.GetActiveMemberEmail(ctx, sqlcgen.GetActiveMemberEmailParams{TeamID: string(teamID), MemberID: string(memberID)})
	if errors.Is(err, sql.ErrNoRows) {
		return app.ErrNotFound
	}
	if err != nil {
		return fmt.Errorf("load member before update: %w", err)
	}
	count, err := q.UpdateMember(ctx, sqlcgen.UpdateMemberParams{
		DisplayName: displayName, Email: textParam(email), TeamID: string(teamID), MemberID: string(memberID),
	})
	if isDuplicateMemberEmail(err) {
		return app.ErrDuplicateEmail
	}
	if operationErr := requireAffectedRow(count, err); operationErr != nil {
		return operationErr
	}
	if currentEmail.String != email {
		if err := q.DeleteUnusedLoginTokens(ctx, string(memberID)); err != nil {
			return fmt.Errorf("invalidate member login tokens after email change: %w", err)
		}
		if err := q.DeleteEmailChangeRequestsForMember(ctx, string(memberID)); err != nil {
			return fmt.Errorf("delete pending email changes after administrator update: %w", err)
		}
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("commit member update: %w", err)
	}
	return nil
}

func (r TeamRepository) UpdateMemberName(ctx context.Context, teamID, memberID domain.ID, displayName string) error {
	count, err := sqlcgen.New(r.db).UpdateMemberName(ctx, sqlcgen.UpdateMemberNameParams{
		DisplayName: displayName, TeamID: string(teamID), MemberID: string(memberID),
	})
	if operationErr := requireAffectedRow(count, err); operationErr != nil {
		return operationErr
	}
	return nil
}

func (r TeamRepository) RestoreMember(ctx context.Context, teamID, memberID domain.ID, displayName, email string) error {
	tx, err := r.db.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("begin member restore: %w", err)
	}
	defer func() { _ = tx.Rollback() }()
	q := sqlcgen.New(tx)
	count, err := q.RestoreMember(ctx, sqlcgen.RestoreMemberParams{
		DisplayName: displayName, Email: textParam(email), TeamID: string(teamID), MemberID: string(memberID),
	})
	if isDuplicateMemberEmail(err) {
		return app.ErrDuplicateEmail
	}
	if operationErr := requireAffectedRow(count, err); operationErr != nil {
		return operationErr
	}
	if err := q.DeleteUnusedLoginTokens(ctx, string(memberID)); err != nil {
		return fmt.Errorf("invalidate restored member login tokens: %w", err)
	}
	if err := q.DeleteEmailChangeRequestsForMember(ctx, string(memberID)); err != nil {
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
	defer func() { _ = tx.Rollback() }()
	q := sqlcgen.New(tx)
	archived := formatTime(archivedAt)
	count, err := q.ArchiveMember(ctx, sqlcgen.ArchiveMemberParams{
		ArchivedAt: textParam(archived), TeamID: string(teamID), MemberID: string(memberID),
	})
	if operationErr := requireAffectedRow(count, err); operationErr != nil {
		return operationErr
	}
	if err := q.ExpireLoginTokens(ctx, sqlcgen.ExpireLoginTokensParams{UsedAt: textParam(archived), MemberID: string(memberID)}); err != nil {
		return fmt.Errorf("invalidate member login tokens: %w", err)
	}
	if err := q.DeleteEmailChangeRequestsForMember(ctx, string(memberID)); err != nil {
		return fmt.Errorf("delete pending email changes for archived member: %w", err)
	}
	if err := q.DeleteMemberCredentialCodes(ctx, string(memberID)); err != nil {
		return fmt.Errorf("delete credential codes for archived member: %w", err)
	}
	if err := q.DeleteMemberAvatar(ctx, sqlcgen.DeleteMemberAvatarParams{TeamID: string(teamID), MemberID: string(memberID)}); err != nil {
		return fmt.Errorf("delete archived member avatar: %w", err)
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("commit member archive: %w", err)
	}
	return nil
}

func (r TeamRepository) FindActiveMember(ctx context.Context, teamID, memberID domain.ID) (app.Member, error) {
	row, err := sqlcgen.New(r.db).FindActiveMember(ctx, sqlcgen.FindActiveMemberParams{TeamID: string(teamID), MemberID: string(memberID)})
	if errors.Is(err, sql.ErrNoRows) {
		return app.Member{}, app.ErrNotFound
	}
	if err != nil {
		return app.Member{}, fmt.Errorf("query active team member: %w", err)
	}
	return mapMember(row.ID, row.TeamID, row.DisplayName, row.Email.String, row.AvatarColor,
		row.Position, sql.NullString{}, row.AvatarUpdatedAt)
}

func (r TeamRepository) FindActiveMemberByEmail(ctx context.Context, teamID domain.ID, email string) (app.Member, error) {
	row, err := sqlcgen.New(r.db).FindActiveMemberByEmail(ctx, sqlcgen.FindActiveMemberByEmailParams{TeamID: string(teamID), Email: textParam(email)})
	if errors.Is(err, sql.ErrNoRows) {
		return app.Member{}, app.ErrNotFound
	}
	if err != nil {
		return app.Member{}, fmt.Errorf("query member by email: %w", err)
	}
	return mapMember(row.ID, row.TeamID, row.DisplayName, row.Email.String, row.AvatarColor,
		row.Position, sql.NullString{}, row.AvatarUpdatedAt)
}

func mapTeam(id, name, passwordHash, authMode, createdAt, parseContext string) (app.Team, error) {
	parsed, err := parseTime(createdAt)
	if err != nil {
		return app.Team{}, fmt.Errorf("%s: %w", parseContext, err)
	}
	return app.Team{ID: domain.ID(id), Name: name, AdminPasswordHash: passwordHash, AuthMode: app.AuthMode(authMode), CreatedAt: parsed}, nil
}

func mapMember(id, teamID, displayName, email, color string, position int64, archivedAt sql.NullString, avatarUpdatedAt string) (app.Member, error) {
	member := app.Member{
		ID: domain.ID(id), TeamID: domain.ID(teamID), DisplayName: displayName, Email: email,
		AvatarColor: color, Position: int(position),
	}
	if archivedAt.Valid {
		parsed, err := parseTime(archivedAt.String)
		if err != nil {
			return app.Member{}, fmt.Errorf("parse member archive time: %w", err)
		}
		member.ArchivedAt = &parsed
	}
	if avatarUpdatedAt != "" {
		parsed, err := parseTime(avatarUpdatedAt)
		if err != nil {
			return app.Member{}, fmt.Errorf("parse member avatar update time: %w", err)
		}
		member.AvatarUpdatedAt = &parsed
	}
	return member, nil
}

func (r TeamRepository) SaveAvatar(ctx context.Context, teamID, memberID domain.ID, image []byte, updatedAt time.Time) error {
	tx, err := r.db.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("begin member avatar transaction: %w", err)
	}
	defer func() { _ = tx.Rollback() }()
	q := sqlcgen.New(tx)
	previous, err := q.GetPreviousAvatarUpdate(ctx, sqlcgen.GetPreviousAvatarUpdateParams{TeamID: string(teamID), MemberID: string(memberID)})
	if errors.Is(err, sql.ErrNoRows) {
		return app.ErrNotFound
	}
	if err != nil {
		return fmt.Errorf("check active member for avatar: %w", err)
	}
	if previous != "" {
		previousAt, parseErr := parseTime(previous)
		if parseErr != nil {
			return fmt.Errorf("parse previous avatar update time: %w", parseErr)
		}
		if !updatedAt.After(previousAt) {
			updatedAt = previousAt.Add(time.Second)
		}
	}
	if err := q.UpsertMemberAvatar(ctx, sqlcgen.UpsertMemberAvatarParams{
		TeamID: string(teamID), MemberID: string(memberID), Image: image, UpdatedAt: formatTime(updatedAt),
	}); err != nil {
		return fmt.Errorf("upsert member avatar: %w", err)
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("commit member avatar: %w", err)
	}
	return nil
}

func (r TeamRepository) FindAvatar(ctx context.Context, teamID, memberID domain.ID) (app.Avatar, error) {
	row, err := sqlcgen.New(r.db).FindMemberAvatar(ctx, sqlcgen.FindMemberAvatarParams{TeamID: string(teamID), MemberID: string(memberID)})
	if errors.Is(err, sql.ErrNoRows) {
		return app.Avatar{}, app.ErrNotFound
	}
	if err != nil {
		return app.Avatar{}, fmt.Errorf("query member avatar: %w", err)
	}
	updatedAt, err := parseTime(row.UpdatedAt)
	if err != nil {
		return app.Avatar{}, fmt.Errorf("parse member avatar update time: %w", err)
	}
	return app.Avatar{Image: row.Image, UpdatedAt: updatedAt}, nil
}

func (r TeamRepository) DeleteAvatar(ctx context.Context, teamID, memberID domain.ID) error {
	if err := sqlcgen.New(r.db).DeleteMemberAvatar(ctx, sqlcgen.DeleteMemberAvatarParams{TeamID: string(teamID), MemberID: string(memberID)}); err != nil {
		return fmt.Errorf("delete member avatar: %w", err)
	}
	return nil
}

func (r TeamRepository) CreateLoginToken(ctx context.Context, memberID domain.ID, tokenHash string, expiresAt time.Time) error {
	if err := sqlcgen.New(r.db).CreateLoginToken(ctx, sqlcgen.CreateLoginTokenParams{
		TokenHash: tokenHash, MemberID: string(memberID), ExpiresAt: formatTime(expiresAt),
	}); err != nil {
		return fmt.Errorf("insert login token: %w", err)
	}
	return nil
}

func (r TeamRepository) ConsumeLoginToken(ctx context.Context, tokenHash string, consumedAt time.Time) (app.Member, error) {
	tx, err := r.db.BeginTx(ctx, nil)
	if err != nil {
		return app.Member{}, fmt.Errorf("begin token consumption: %w", err)
	}
	defer func() { _ = tx.Rollback() }()
	q := sqlcgen.New(tx)
	consumed := formatTime(consumedAt)
	count, err := q.ConsumeLoginToken(ctx, sqlcgen.ConsumeLoginTokenParams{UsedAt: textParam(consumed), TokenHash: tokenHash, Now: consumed})
	if operationErr := requireAffectedRow(count, err); operationErr != nil {
		if errors.Is(operationErr, app.ErrNotFound) {
			return app.Member{}, app.ErrNotFound
		}
		return app.Member{}, fmt.Errorf("mark login token as used: %w", operationErr)
	}
	row, err := q.GetLoginTokenMember(ctx, tokenHash)
	if err != nil {
		return app.Member{}, fmt.Errorf("load token member: %w", err)
	}
	member := app.Member{
		ID: domain.ID(row.ID), TeamID: domain.ID(row.TeamID), DisplayName: row.DisplayName,
		Email: row.Email.String, AvatarColor: row.AvatarColor, Position: int(row.Position),
	}
	if err := tx.Commit(); err != nil {
		return app.Member{}, fmt.Errorf("commit token consumption: %w", err)
	}
	return member, nil
}

func (r TeamRepository) CreateEmailChangeRequest(ctx context.Context, request *app.EmailChangeRequest) error {
	tx, err := r.db.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("begin email change request: %w", err)
	}
	defer func() { _ = tx.Rollback() }()
	q := sqlcgen.New(tx)
	createdAt := formatTime(request.CreatedAt)
	active, err := q.IsActiveMemberForEmailChange(ctx, sqlcgen.IsActiveMemberForEmailChangeParams{
		TeamID: string(request.TeamID), MemberID: string(request.MemberID),
	})
	if err != nil {
		return fmt.Errorf("check active member for email change: %w", err)
	}
	if !active {
		return app.ErrNotFound
	}
	occupied, err := q.IsEmailOccupiedByAnotherMember(ctx, sqlcgen.IsEmailOccupiedByAnotherMemberParams{
		TeamID: string(request.TeamID), Email: textParam(request.NewEmail), MemberID: string(request.MemberID),
	})
	if err != nil {
		return fmt.Errorf("check email change address availability: %w", err)
	}
	if occupied {
		return app.ErrDuplicateEmail
	}
	if err := q.DeleteExpiredEmailChangeRequests(ctx, createdAt); err != nil {
		return fmt.Errorf("delete expired email change requests: %w", err)
	}
	if err := q.DeleteMemberEmailChangeRequests(ctx, sqlcgen.DeleteMemberEmailChangeRequestsParams{
		TeamID: string(request.TeamID), MemberID: string(request.MemberID),
	}); err != nil {
		return fmt.Errorf("replace previous email change request: %w", err)
	}
	if err := q.CreateEmailChangeRequest(ctx, sqlcgen.CreateEmailChangeRequestParams{
		ID: string(request.ID), TeamID: string(request.TeamID), MemberID: string(request.MemberID),
		NewEmail: request.NewEmail, TokenHash: request.TokenHash,
		ExpiresAt: formatTime(request.ExpiresAt), CreatedAt: createdAt,
	}); err != nil {
		return fmt.Errorf("insert email change request: %w", err)
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("commit email change request: %w", err)
	}
	return nil
}

func (r TeamRepository) PendingEmailChange(ctx context.Context, teamID, memberID domain.ID, now time.Time) (app.EmailChangeRequest, error) {
	row, err := sqlcgen.New(r.db).GetPendingEmailChangeByMember(ctx, sqlcgen.GetPendingEmailChangeByMemberParams{
		TeamID: string(teamID), MemberID: string(memberID), Now: formatTime(now),
	})
	return mapEmailChangeRequest(&row, err)
}

func (r TeamRepository) EmailChangeByToken(ctx context.Context, tokenHash string, now time.Time) (app.EmailChangeRequest, error) {
	row, err := sqlcgen.New(r.db).GetPendingEmailChangeByToken(ctx, sqlcgen.GetPendingEmailChangeByTokenParams{
		TokenHash: tokenHash, Now: formatTime(now),
	})
	return mapEmailChangeRequest(&row, err)
}

func mapEmailChangeRequest(row *sqlcgen.EmailChangeRequest, err error) (app.EmailChangeRequest, error) {
	if errors.Is(err, sql.ErrNoRows) {
		return app.EmailChangeRequest{}, app.ErrNotFound
	}
	if err != nil {
		return app.EmailChangeRequest{}, fmt.Errorf("query pending email change: %w", err)
	}
	expiresAt, err := parseTime(row.ExpiresAt)
	if err != nil {
		return app.EmailChangeRequest{}, fmt.Errorf("parse email change expiration: %w", err)
	}
	createdAt, err := parseTime(row.CreatedAt)
	if err != nil {
		return app.EmailChangeRequest{}, fmt.Errorf("parse email change creation time: %w", err)
	}
	return app.EmailChangeRequest{
		ID: domain.ID(row.ID), TeamID: domain.ID(row.TeamID), MemberID: domain.ID(row.MemberID),
		NewEmail: row.NewEmail, TokenHash: row.TokenHash, ExpiresAt: expiresAt, CreatedAt: createdAt,
	}, nil
}

func (r TeamRepository) ConfirmEmailChange(ctx context.Context, tokenHash string, confirmedAt time.Time) (app.EmailChangeResult, error) {
	tx, err := r.db.BeginTx(ctx, nil)
	if err != nil {
		return app.EmailChangeResult{}, fmt.Errorf("begin email confirmation: %w", err)
	}
	defer func() { _ = tx.Rollback() }()
	q := sqlcgen.New(tx)
	requestRow, err := q.GetEmailChangeForConfirmation(ctx, sqlcgen.GetEmailChangeForConfirmationParams{
		TokenHash: tokenHash, Now: formatTime(confirmedAt),
	})
	if errors.Is(err, sql.ErrNoRows) {
		return app.EmailChangeResult{}, app.ErrNotFound
	}
	if err != nil {
		return app.EmailChangeResult{}, fmt.Errorf("load email change confirmation: %w", err)
	}
	request := app.EmailChangeRequest{TeamID: domain.ID(requestRow.TeamID), MemberID: domain.ID(requestRow.MemberID), NewEmail: requestRow.NewEmail}
	occupied, err := q.IsConfirmedEmailOccupied(ctx, sqlcgen.IsConfirmedEmailOccupiedParams{
		TeamID: requestRow.TeamID, MemberID: requestRow.MemberID, Email: textParam(requestRow.NewEmail),
	})
	if err != nil {
		return app.EmailChangeResult{}, fmt.Errorf("check confirmed email availability: %w", err)
	}
	if occupied {
		return app.EmailChangeResult{}, app.ErrDuplicateEmail
	}
	oldEmailValue, err := q.GetActiveMemberEmailForUpdate(ctx, sqlcgen.GetActiveMemberEmailForUpdateParams{
		TeamID: requestRow.TeamID, MemberID: requestRow.MemberID,
	})
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return app.EmailChangeResult{}, app.ErrNotFound
		}
		return app.EmailChangeResult{}, fmt.Errorf("load current member email: %w", err)
	}
	count, err := q.SetMemberEmail(ctx, sqlcgen.SetMemberEmailParams{
		Email: textParam(request.NewEmail), TeamID: requestRow.TeamID, MemberID: requestRow.MemberID,
	})
	if isDuplicateMemberEmail(err) {
		return app.EmailChangeResult{}, app.ErrDuplicateEmail
	}
	if operationErr := requireAffectedRow(count, err); operationErr != nil {
		return app.EmailChangeResult{}, operationErr
	}
	if operationErr := q.DeleteEmailChangeRequestsForMember(ctx, requestRow.MemberID); operationErr != nil {
		return app.EmailChangeResult{}, fmt.Errorf("delete confirmed email change requests: %w", operationErr)
	}
	if operationErr := q.DeleteUnusedLoginTokens(ctx, requestRow.MemberID); operationErr != nil {
		return app.EmailChangeResult{}, fmt.Errorf("invalidate login tokens after email confirmation: %w", operationErr)
	}
	memberRow, err := q.GetMemberAfterEmailConfirmation(ctx, sqlcgen.GetMemberAfterEmailConfirmationParams{
		TeamID: requestRow.TeamID, MemberID: requestRow.MemberID,
	})
	if err != nil {
		return app.EmailChangeResult{}, fmt.Errorf("load member after email confirmation: %w", err)
	}
	member := app.Member{
		ID: domain.ID(memberRow.ID), TeamID: domain.ID(memberRow.TeamID), DisplayName: memberRow.DisplayName,
		Email: memberRow.Email.String, AvatarColor: memberRow.AvatarColor, Position: int(memberRow.Position),
	}
	if err := tx.Commit(); err != nil {
		return app.EmailChangeResult{}, fmt.Errorf("commit email confirmation: %w", err)
	}
	return app.EmailChangeResult{Member: member, OldEmail: oldEmailValue.String, NewEmail: request.NewEmail}, nil
}

func (r TeamRepository) CancelEmailChange(ctx context.Context, teamID, memberID domain.ID) error {
	if err := sqlcgen.New(r.db).DeleteMemberEmailChangeRequests(ctx, sqlcgen.DeleteMemberEmailChangeRequestsParams{
		TeamID: string(teamID), MemberID: string(memberID),
	}); err != nil {
		return fmt.Errorf("cancel email change request: %w", err)
	}
	return nil
}
