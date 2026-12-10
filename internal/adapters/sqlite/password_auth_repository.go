package sqlite

import (
	"context"
	"crypto/hmac"
	"database/sql"
	"errors"
	"fmt"
	"time"

	"github.com/fpawel/kudoretro/internal/adapters/sqlite/sqlcgen"
	"github.com/fpawel/kudoretro/internal/app"
	"github.com/fpawel/kudoretro/internal/domain"
)

var (
	_ app.PasswordAuthRepository = TeamRepository{}
)

func (r TeamRepository) ConfigureDemoPasswordTeam(ctx context.Context, teamID, adminMemberID domain.ID, passwordHash string, now time.Time) error {
	tx, err := r.db.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("begin demo password setup: %w", err)
	}
	defer func() { _ = tx.Rollback() }()
	q := sqlcgen.New(tx)
	if _, err = q.FindActiveMember(ctx, sqlcgen.FindActiveMemberParams{TeamID: string(teamID), MemberID: string(adminMemberID)}); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return app.ErrNotFound
		}
		return fmt.Errorf("check demo administrator: %w", err)
	}
	count, err := q.SetPasswordAuthAdministrator(ctx, sqlcgen.SetPasswordAuthAdministratorParams{AdminMemberID: string(adminMemberID), TeamID: string(teamID)})
	if operationErr := requireAffectedRow(count, err); operationErr != nil {
		return fmt.Errorf("set demo password administrator: %w", operationErr)
	}
	count, err = q.SetDemoPasswordCredentials(ctx, sqlcgen.SetDemoPasswordCredentialsParams{PasswordHash: textParam(passwordHash), ConfirmedAt: textParam(formatTime(now)), TeamID: string(teamID)})
	if err != nil {
		return fmt.Errorf("activate demo password accounts: %w", err)
	}
	if count == 0 {
		return fmt.Errorf("activate demo password accounts: %w", app.ErrNotFound)
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("commit demo password setup: %w", err)
	}
	return nil
}

func (r TeamRepository) CreatePasswordAuthTeam(ctx context.Context, team *app.Team, admin *app.Member) error {
	tx, err := r.db.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("begin team creation: %w", err)
	}
	defer func() { _ = tx.Rollback() }()
	q := sqlcgen.New(tx)
	if err := q.CreatePasswordAuthTeam(ctx, sqlcgen.CreatePasswordAuthTeamParams{ID: string(team.ID), Name: team.Name, CreatedAt: formatTime(team.CreatedAt)}); err != nil {
		return fmt.Errorf("insert team: %w", err)
	}
	if err := q.CreatePasswordAuthAdmin(ctx, sqlcgen.CreatePasswordAuthAdminParams{ID: string(admin.ID), TeamID: string(admin.TeamID), DisplayName: admin.DisplayName, Email: textParam(admin.Email)}); err != nil {
		return fmt.Errorf("insert first administrator: %w", err)
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("commit team creation: %w", err)
	}
	return nil
}

func (r TeamRepository) FindPasswordAccount(ctx context.Context, teamName, email string) (app.PasswordAccount, error) {
	row, err := sqlcgen.New(r.db).FindPasswordAccount(ctx, sqlcgen.FindPasswordAccountParams{TeamName: teamName, Email: textParam(email)})
	if errors.Is(err, sql.ErrNoRows) {
		return app.PasswordAccount{}, app.ErrNotFound
	}
	if err != nil {
		return app.PasswordAccount{}, fmt.Errorf("query password account by team and email: %w", err)
	}
	return mapPasswordAccount(row.ID, row.TeamID, row.TeamName, row.DisplayName, row.Email.String, row.PasswordHash, row.AuthVersion, row.IsAdmin, row.EmailConfirmedAt), nil
}

func (r TeamRepository) FindPasswordAccountByID(ctx context.Context, teamID, memberID domain.ID) (app.PasswordAccount, error) {
	row, err := sqlcgen.New(r.db).FindPasswordAccountByID(ctx, sqlcgen.FindPasswordAccountByIDParams{TeamID: string(teamID), MemberID: string(memberID)})
	if errors.Is(err, sql.ErrNoRows) {
		return app.PasswordAccount{}, app.ErrNotFound
	}
	if err != nil {
		return app.PasswordAccount{}, fmt.Errorf("query password account by ID: %w", err)
	}
	return mapPasswordAccount(row.ID, row.TeamID, row.TeamName, row.DisplayName, row.Email.String, row.PasswordHash, row.AuthVersion, row.IsAdmin, row.EmailConfirmedAt), nil
}

func mapPasswordAccount(id, teamID, teamName, name, email, passwordHash string, version, admin int64, confirmed string) app.PasswordAccount {
	return app.PasswordAccount{Member: app.Member{ID: domain.ID(id), TeamID: domain.ID(teamID), DisplayName: name, Email: email, AuthVersion: version, IsAdmin: admin != 0}, TeamName: teamName, PasswordHash: passwordHash, EmailConfirmedAt: confirmed}
}

func (r TeamRepository) CreateCredentialCode(ctx context.Context, code *app.CredentialCode) error {
	if err := sqlcgen.New(r.db).CreateCredentialCode(ctx, sqlcgen.CreateCredentialCodeParams{ID: code.ID, TeamID: string(code.TeamID), MemberID: string(code.MemberID), Purpose: string(code.Purpose), CodeHash: code.Hash, ExpiresAt: formatTime(code.ExpiresAt), CreatedAt: formatTime(code.CreatedAt)}); err != nil {
		return fmt.Errorf("insert credential code: %w", err)
	}
	return nil
}

func (r TeamRepository) FindCredentialCode(ctx context.Context, id string, purpose app.CredentialPurpose) (app.CredentialCode, error) {
	row, err := sqlcgen.New(r.db).FindCredentialCode(ctx, sqlcgen.FindCredentialCodeParams{ID: id, Purpose: string(purpose)})
	if errors.Is(err, sql.ErrNoRows) {
		return app.CredentialCode{}, app.ErrCredentialCodeInvalid
	}
	if err != nil {
		return app.CredentialCode{}, fmt.Errorf("query credential code: %w", err)
	}
	expiresAt, err := parseTime(row.ExpiresAt)
	if err != nil {
		return app.CredentialCode{}, fmt.Errorf("parse credential code expiry: %w", err)
	}
	return app.CredentialCode{ID: row.ID, TeamID: domain.ID(row.TeamID), MemberID: domain.ID(row.MemberID), Purpose: app.CredentialPurpose(row.Purpose), Hash: row.CodeHash, ExpiresAt: expiresAt, Attempts: row.Attempts}, nil
}

func (r TeamRepository) FindCredentialCodeByMember(ctx context.Context, teamID, memberID domain.ID, purpose app.CredentialPurpose) (app.CredentialCode, error) {
	row, err := sqlcgen.New(r.db).FindCredentialCodeByMember(ctx, sqlcgen.FindCredentialCodeByMemberParams{TeamID: string(teamID), MemberID: string(memberID), Purpose: string(purpose)})
	if errors.Is(err, sql.ErrNoRows) {
		return app.CredentialCode{}, app.ErrCredentialCodeInvalid
	}
	if err != nil {
		return app.CredentialCode{}, fmt.Errorf("query credential code by member: %w", err)
	}
	expiresAt, err := parseTime(row.ExpiresAt)
	if err != nil {
		return app.CredentialCode{}, fmt.Errorf("parse credential code expiry: %w", err)
	}
	return app.CredentialCode{ID: row.ID, TeamID: domain.ID(row.TeamID), MemberID: domain.ID(row.MemberID), Purpose: app.CredentialPurpose(row.Purpose), Hash: row.CodeHash, ExpiresAt: expiresAt, Attempts: row.Attempts}, nil
}

func (r TeamRepository) RedeemCredentialCode(ctx context.Context, id string, purpose app.CredentialPurpose, codeHash string, now time.Time, passwordHash string) (app.PasswordAccount, error) {
	tx, err := r.db.BeginTx(ctx, nil)
	if err != nil {
		return app.PasswordAccount{}, fmt.Errorf("begin credential redemption: %w", err)
	}
	defer func() { _ = tx.Rollback() }()
	q := sqlcgen.New(tx)
	code, err := q.FindCredentialCode(ctx, sqlcgen.FindCredentialCodeParams{ID: id, Purpose: string(purpose)})
	if errors.Is(err, sql.ErrNoRows) {
		return app.PasswordAccount{}, app.ErrCredentialCodeInvalid
	}
	if err != nil {
		return app.PasswordAccount{}, fmt.Errorf("load credential code: %w", err)
	}
	expires, err := parseTime(code.ExpiresAt)
	if err != nil {
		return app.PasswordAccount{}, fmt.Errorf("parse credential code expiry: %w", err)
	}
	if code.Attempts >= 5 || !now.Before(expires) {
		return app.PasswordAccount{}, app.ErrCredentialCodeInvalid
	}
	if !hmac.Equal([]byte(code.CodeHash), []byte(codeHash)) {
		count, attemptErr := q.IncrementCredentialCodeAttempts(ctx, sqlcgen.IncrementCredentialCodeAttemptsParams{ID: id, Purpose: string(purpose)})
		if operationErr := requireAffectedRow(count, attemptErr); operationErr != nil {
			return app.PasswordAccount{}, fmt.Errorf("count invalid credential code attempt: %w", operationErr)
		}
		err = tx.Commit()
		if err != nil {
			return app.PasswordAccount{}, fmt.Errorf("commit invalid credential attempt: %w", err)
		}
		if code.Attempts+1 >= 5 {
			return app.PasswordAccount{}, app.ErrCredentialCodeExhausted
		}
		return app.PasswordAccount{}, app.ErrCredentialCodeInvalid
	}
	count, err := q.DeleteCredentialCode(ctx, sqlcgen.DeleteCredentialCodeParams{ID: id, Purpose: string(purpose), CodeHash: codeHash, Now: formatTime(now)})
	if operationErr := requireAffectedRow(count, err); operationErr != nil {
		return app.PasswordAccount{}, app.ErrCredentialCodeInvalid
	}
	switch purpose {
	case app.CredentialActivation:
		count, err = q.ActivateMemberPassword(ctx, sqlcgen.ActivateMemberPasswordParams{PasswordHash: textParam(passwordHash), ConfirmedAt: textParam(formatTime(now)), TeamID: code.TeamID, MemberID: code.MemberID})
	case app.CredentialRecovery:
		count, err = q.ResetMemberPassword(ctx, sqlcgen.ResetMemberPasswordParams{PasswordHash: textParam(passwordHash), TeamID: code.TeamID, MemberID: code.MemberID})
	default:
		return app.PasswordAccount{}, app.ErrCredentialCodeInvalid
	}
	if operationErr := requireAffectedRow(count, err); operationErr != nil {
		return app.PasswordAccount{}, app.ErrCredentialCodeInvalid
	}
	err = q.DeleteMemberCredentialCodes(ctx, code.MemberID)
	if err != nil {
		return app.PasswordAccount{}, fmt.Errorf("delete other credential codes: %w", err)
	}
	account, err := q.FindPasswordAccountByID(ctx, sqlcgen.FindPasswordAccountByIDParams{TeamID: code.TeamID, MemberID: code.MemberID})
	if err != nil {
		return app.PasswordAccount{}, fmt.Errorf("reload password account after credential redemption: %w", err)
	}
	if err := tx.Commit(); err != nil {
		return app.PasswordAccount{}, fmt.Errorf("commit credential redemption: %w", err)
	}
	return mapPasswordAccount(account.ID, account.TeamID, account.TeamName, account.DisplayName, account.Email.String, account.PasswordHash, account.AuthVersion, account.IsAdmin, account.EmailConfirmedAt), nil
}

func (r TeamRepository) DeleteExpiredCredentialCodes(ctx context.Context, now time.Time) error {
	if err := sqlcgen.New(r.db).DeleteCredentialCodesExpired(ctx, formatTime(now)); err != nil {
		return fmt.Errorf("delete expired credential codes: %w", err)
	}
	return nil
}
