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
	if err := q.SetDemoPasswordCredentials(ctx, sqlcgen.SetDemoPasswordCredentialsParams{PasswordHash: textParam(passwordHash), ConfirmedAt: textParam(formatTime(now)), TeamID: string(teamID)}); err != nil {
		return fmt.Errorf("activate demo password accounts: %w", err)
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("commit demo password setup: %w", err)
	}
	return nil
}

func (r TeamRepository) CreatePasswordAuthTeam(ctx context.Context, team *app.Team, admin *app.Member) (app.PasswordAccount, error) {
	tx, err := r.db.BeginTx(ctx, nil)
	if err != nil {
		return app.PasswordAccount{}, fmt.Errorf("begin team creation: %w", err)
	}
	defer func() { _ = tx.Rollback() }()
	q := sqlcgen.New(tx)
	err = q.CreatePasswordAuthTeam(ctx, sqlcgen.CreatePasswordAuthTeamParams{ID: string(team.ID), Name: team.Name, CreatedAt: formatTime(team.CreatedAt)})
	if err != nil {
		return app.PasswordAccount{}, fmt.Errorf("insert team: %w", err)
	}
	err = q.CreateAccountIfMissing(ctx, sqlcgen.CreateAccountIfMissingParams{ID: string(admin.AccountID), Email: admin.Email, CreatedAt: formatTime(team.CreatedAt)})
	if err != nil {
		return app.PasswordAccount{}, fmt.Errorf("create administrator account if missing: %w", err)
	}
	accountRow, err := q.FindAccountByEmail(ctx, admin.Email)
	if err != nil {
		return app.PasswordAccount{}, fmt.Errorf("load administrator account: %w", err)
	}
	admin.AccountID = domain.ID(accountRow.ID)
	if err := q.CreatePasswordAuthAdmin(ctx, sqlcgen.CreatePasswordAuthAdminParams{ID: string(admin.ID), TeamID: string(team.ID), AccountID: accountRow.ID, DisplayName: admin.DisplayName}); err != nil {
		return app.PasswordAccount{}, fmt.Errorf("insert first administrator membership: %w", err)
	}
	if err := tx.Commit(); err != nil {
		return app.PasswordAccount{}, fmt.Errorf("commit team creation: %w", err)
	}
	return mapPasswordAccount(accountRow.ID, accountRow.Email, accountRow.PasswordHash, accountRow.EmailConfirmedAt, accountRow.AuthVersion), nil
}

func (r TeamRepository) FindPasswordAccountByEmail(ctx context.Context, email string) (app.PasswordAccount, error) {
	row, err := sqlcgen.New(r.db).FindAccountByEmail(ctx, email)
	if errors.Is(err, sql.ErrNoRows) {
		return app.PasswordAccount{}, app.ErrNotFound
	}
	if err != nil {
		return app.PasswordAccount{}, fmt.Errorf("query account by email: %w", err)
	}
	return mapPasswordAccount(row.ID, row.Email, row.PasswordHash, row.EmailConfirmedAt, row.AuthVersion), nil
}

func (r TeamRepository) FindPasswordAccountByID(ctx context.Context, accountID domain.ID) (app.PasswordAccount, error) {
	row, err := sqlcgen.New(r.db).FindAccountByID(ctx, string(accountID))
	if errors.Is(err, sql.ErrNoRows) {
		return app.PasswordAccount{}, app.ErrNotFound
	}
	if err != nil {
		return app.PasswordAccount{}, fmt.Errorf("query account by ID: %w", err)
	}
	return mapPasswordAccount(row.ID, row.Email, row.PasswordHash, row.EmailConfirmedAt, row.AuthVersion), nil
}

func (r TeamRepository) FindPasswordAccountByMembership(ctx context.Context, teamID, memberID domain.ID) (app.PasswordAccount, error) {
	row, err := sqlcgen.New(r.db).FindPasswordAccountByMembership(ctx, sqlcgen.FindPasswordAccountByMembershipParams{TeamID: string(teamID), MemberID: string(memberID)})
	if errors.Is(err, sql.ErrNoRows) {
		return app.PasswordAccount{}, app.ErrNotFound
	}
	if err != nil {
		return app.PasswordAccount{}, fmt.Errorf("query account by membership: %w", err)
	}
	account := mapPasswordAccount(row.AccountID, row.Email, row.PasswordHash, row.EmailConfirmedAt, row.AuthVersion)
	account.Member = app.Member{ID: domain.ID(row.MemberID), TeamID: domain.ID(row.TeamID), AccountID: domain.ID(row.AccountID), TeamName: row.TeamName, DisplayName: row.DisplayName, Email: row.Email, EmailConfirmedAt: row.EmailConfirmedAt, IsAdmin: row.IsAdmin != 0, AuthVersion: row.AuthVersion}
	return account, nil
}

func (r TeamRepository) FindActiveAccountMembership(ctx context.Context, accountID, teamID, memberID domain.ID) (app.Member, error) {
	row, err := sqlcgen.New(r.db).FindActiveAccountMembership(ctx, sqlcgen.FindActiveAccountMembershipParams{AccountID: string(accountID), TeamID: string(teamID), MemberID: string(memberID)})
	if errors.Is(err, sql.ErrNoRows) {
		return app.Member{}, app.ErrNotFound
	}
	if err != nil {
		return app.Member{}, fmt.Errorf("query active account membership: %w", err)
	}
	return mapAccountMembership(row.ID, row.TeamID, row.AccountID, row.TeamName, row.DisplayName, row.IsAdmin, row.Email, row.EmailConfirmedAt, row.AuthVersion, row.AvatarColor, row.Position, sql.NullString{}, row.AvatarUpdatedAt)
}

func (r TeamRepository) ListActiveAccountMemberships(ctx context.Context, accountID domain.ID) ([]app.Member, error) {
	rows, err := sqlcgen.New(r.db).ListActiveAccountMemberships(ctx, string(accountID))
	if err != nil {
		return nil, fmt.Errorf("query account memberships: %w", err)
	}
	members := make([]app.Member, 0, len(rows))
	for i := range rows {
		row := rows[i]
		member, mapErr := mapAccountMembership(row.ID, row.TeamID, row.AccountID, row.TeamName, row.DisplayName, row.IsAdmin, row.Email, row.EmailConfirmedAt, row.AuthVersion, row.AvatarColor, row.Position, sql.NullString{}, row.AvatarUpdatedAt)
		if mapErr != nil {
			return nil, mapErr
		}
		members = append(members, member)
	}
	return members, nil
}

func mapPasswordAccount(id, email, passwordHash, confirmed string, version int64) app.PasswordAccount {
	return app.PasswordAccount{AccountID: domain.ID(id), Email: email, PasswordHash: passwordHash, EmailConfirmedAt: confirmed, AuthVersion: version}
}

func mapAccountMembership(id, teamID, accountID, teamName, displayName string, admin int64, email, confirmed string, version int64, color string, position int64, archivedAt sql.NullString, avatarUpdatedAt string) (app.Member, error) {
	member := app.Member{ID: domain.ID(id), TeamID: domain.ID(teamID), AccountID: domain.ID(accountID), TeamName: teamName, DisplayName: displayName, Email: email, EmailConfirmedAt: confirmed, IsAdmin: admin != 0, AuthVersion: version, AvatarColor: color, Position: int(position)}
	if archivedAt.Valid && archivedAt.String != "" {
		parsed, err := parseTime(archivedAt.String)
		if err != nil {
			return app.Member{}, fmt.Errorf("parse account membership archive time: %w", err)
		}
		member.ArchivedAt = &parsed
	}
	if avatarUpdatedAt != "" {
		parsed, err := parseTime(avatarUpdatedAt)
		if err != nil {
			return app.Member{}, fmt.Errorf("parse account membership avatar time: %w", err)
		}
		member.AvatarUpdatedAt = &parsed
	}
	return member, nil
}

func (r TeamRepository) CreateCredentialCode(ctx context.Context, code *app.CredentialCode) error {
	if err := sqlcgen.New(r.db).CreateCredentialCode(ctx, sqlcgen.CreateCredentialCodeParams{ID: code.ID, AccountID: string(code.AccountID), Purpose: string(code.Purpose), CodeHash: code.Hash, ExpiresAt: formatTime(code.ExpiresAt), CreatedAt: formatTime(code.CreatedAt)}); err != nil {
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
	return mapCredentialCode(row.ID, row.AccountID, row.Purpose, row.CodeHash, row.ExpiresAt, row.Attempts)
}

func (r TeamRepository) FindCredentialCodeByEmail(ctx context.Context, email string, purpose app.CredentialPurpose) (app.CredentialCode, error) {
	row, err := sqlcgen.New(r.db).FindCredentialCodeByEmail(ctx, sqlcgen.FindCredentialCodeByEmailParams{Email: email, Purpose: string(purpose)})
	if errors.Is(err, sql.ErrNoRows) {
		return app.CredentialCode{}, app.ErrCredentialCodeInvalid
	}
	if err != nil {
		return app.CredentialCode{}, fmt.Errorf("query credential code by email: %w", err)
	}
	return mapCredentialCode(row.ID, row.AccountID, row.Purpose, row.CodeHash, row.ExpiresAt, row.Attempts)
}

func mapCredentialCode(id, accountID, purpose, codeHash, expires string, attempts int64) (app.CredentialCode, error) {
	expiresAt, err := parseTime(expires)
	if err != nil {
		return app.CredentialCode{}, fmt.Errorf("parse credential code expiry: %w", err)
	}
	return app.CredentialCode{ID: id, AccountID: domain.ID(accountID), Purpose: app.CredentialPurpose(purpose), Hash: codeHash, ExpiresAt: expiresAt, Attempts: attempts}, nil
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
	if err != nil {
		return app.PasswordAccount{}, fmt.Errorf("consume credential code: %w", err)
	}
	if count != 1 {
		return app.PasswordAccount{}, app.ErrCredentialCodeInvalid
	}
	switch purpose {
	case app.CredentialActivation:
		count, err = q.ActivateAccountPassword(ctx, sqlcgen.ActivateAccountPasswordParams{PasswordHash: textParam(passwordHash), ConfirmedAt: textParam(formatTime(now)), AccountID: code.AccountID})
	case app.CredentialRecovery:
		count, err = q.ResetAccountPassword(ctx, sqlcgen.ResetAccountPasswordParams{PasswordHash: textParam(passwordHash), AccountID: code.AccountID})
	default:
		return app.PasswordAccount{}, app.ErrCredentialCodeInvalid
	}
	if operationErr := requireAffectedRow(count, err); operationErr != nil {
		return app.PasswordAccount{}, fmt.Errorf("update account password: %w", operationErr)
	}
	err = q.DeleteAccountCredentialCodes(ctx, code.AccountID)
	if err != nil {
		return app.PasswordAccount{}, fmt.Errorf("delete account credential codes: %w", err)
	}
	row, err := q.FindAccountByID(ctx, code.AccountID)
	if err != nil {
		return app.PasswordAccount{}, fmt.Errorf("reload account after credential redemption: %w", err)
	}
	err = tx.Commit()
	if err != nil {
		return app.PasswordAccount{}, fmt.Errorf("commit credential redemption: %w", err)
	}
	account := mapPasswordAccount(row.ID, row.Email, row.PasswordHash, row.EmailConfirmedAt, row.AuthVersion)
	account.Memberships, err = r.ListActiveAccountMemberships(ctx, account.AccountID)
	if err != nil {
		return app.PasswordAccount{}, fmt.Errorf("list memberships after credential redemption: %w", err)
	}
	return account, nil
}

func (r TeamRepository) DeleteExpiredCredentialCodes(ctx context.Context, now time.Time) error {
	if err := sqlcgen.New(r.db).DeleteCredentialCodesExpired(ctx, formatTime(now)); err != nil {
		return fmt.Errorf("delete expired credential codes: %w", err)
	}
	return nil
}
