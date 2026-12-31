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
	_ app.TeamRepository   = TeamRepository{}
	_ app.AvatarRepository = TeamRepository{}
)

func NewTeamRepository(db *sql.DB) TeamRepository {
	return TeamRepository{db: db}
}

func (r TeamRepository) CreateTeam(ctx context.Context, team *app.Team) error {
	err := sqlcgen.New(r.db).CreateTeam(ctx, sqlcgen.CreateTeamParams{ID: string(team.ID), Name: team.Name, Language: team.Language, CreatedAt: formatTime(team.CreatedAt)})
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
	return mapTeam(row.ID, row.Name, row.Language, row.CreatedAt)
}

func (r TeamRepository) FindTeamByID(ctx context.Context, id domain.ID) (app.Team, error) {
	row, err := sqlcgen.New(r.db).FindTeamByID(ctx, string(id))
	if errors.Is(err, sql.ErrNoRows) {
		return app.Team{}, app.ErrNotFound
	}
	if err != nil {
		return app.Team{}, fmt.Errorf("query team by ID: %w", err)
	}
	return mapTeam(row.ID, row.Name, row.Language, row.CreatedAt)
}

func (r TeamRepository) ListMembers(ctx context.Context, teamID domain.ID) ([]app.Member, error) {
	rows, err := sqlcgen.New(r.db).ListMembers(ctx, string(teamID))
	if err != nil {
		return nil, fmt.Errorf("query team roster: %w", err)
	}
	var members []app.Member
	for i := range rows {
		row := rows[i]
		member, err := mapMember(row.ID, row.TeamID, row.AccountID, row.DisplayName, row.Email, row.EmailConfirmedAt, row.AvatarColor,
			row.Position, row.ArchivedAt, row.IsAdmin, row.AvatarUpdatedAt)
		if err != nil {
			return nil, err
		}
		member.JobTitle = row.JobTitle
		member.About = row.About
		member.ConfluenceUser = row.ConfluenceUser
		members = append(members, member)
	}
	return members, nil
}

func (r TeamRepository) UpdateMemberJobTitle(ctx context.Context, teamID, memberID domain.ID, jobTitle string) error {
	count, err := sqlcgen.New(r.db).UpdateMemberJobTitle(ctx, sqlcgen.UpdateMemberJobTitleParams{
		JobTitle: jobTitle, TeamID: string(teamID), MemberID: string(memberID),
	})
	return requireAffectedRow(count, err)
}

func (r TeamRepository) UpdateMemberProfile(ctx context.Context, teamID, memberID domain.ID, displayName, jobTitle, confluenceUser string) error {
	count, err := sqlcgen.New(r.db).UpdateMemberProfile(ctx, sqlcgen.UpdateMemberProfileParams{
		DisplayName: displayName, JobTitle: jobTitle, ConfluenceUser: confluenceUser, TeamID: string(teamID), MemberID: string(memberID),
	})
	return requireAffectedRow(count, err)
}

func (r TeamRepository) UpdateMemberConfluenceUser(ctx context.Context, teamID, memberID domain.ID, confluenceUser string) error {
	count, err := sqlcgen.New(r.db).UpdateMemberConfluenceUser(ctx, sqlcgen.UpdateMemberConfluenceUserParams{
		ConfluenceUser: confluenceUser, TeamID: string(teamID), MemberID: string(memberID),
	})
	return requireAffectedRow(count, err)
}

func (r TeamRepository) UpdateMemberAbout(ctx context.Context, teamID, memberID domain.ID, about string) error {
	count, err := sqlcgen.New(r.db).UpdateMemberAbout(ctx, sqlcgen.UpdateMemberAboutParams{
		About: about, TeamID: string(teamID), MemberID: string(memberID),
	})
	return requireAffectedRow(count, err)
}

func (r TeamRepository) MemberEmailExists(ctx context.Context, teamID domain.ID, email string) (bool, error) {
	exists, err := sqlcgen.New(r.db).MemberEmailExists(ctx, sqlcgen.MemberEmailExistsParams{TeamID: string(teamID), Email: email})
	if err != nil {
		return false, fmt.Errorf("check member email: %w", err)
	}
	return exists, nil
}

func (r TeamRepository) CreateMember(ctx context.Context, member *app.Member) error {
	tx, err := r.db.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("begin member creation: %w", err)
	}
	defer func() { _ = tx.Rollback() }()
	q := sqlcgen.New(tx)
	salt, err := newAccountKeySalt()
	if err != nil {
		return err
	}
	err = q.CreateAccountIfMissing(ctx, sqlcgen.CreateAccountIfMissingParams{ID: string(member.AccountID), Email: member.Email, KeySalt: salt, CreatedAt: formatTime(time.Now().UTC())})
	if err != nil {
		return fmt.Errorf("create account if missing: %w", err)
	}
	account, err := q.FindAccountByEmail(ctx, member.Email)
	if err != nil {
		return fmt.Errorf("load account for membership: %w", err)
	}
	member.AccountID = domain.ID(account.ID)
	if err := q.CreateMember(ctx, sqlcgen.CreateMemberParams{ID: string(member.ID), TeamID: string(member.TeamID), AccountID: string(member.AccountID), DisplayName: member.DisplayName}); err != nil {
		if isDuplicateMemberEmail(err) {
			return app.ErrDuplicateEmail
		}
		return fmt.Errorf("insert team member: %w", err)
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("commit member creation: %w", err)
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
	adminStatus, err := q.GetMemberAdminStatus(ctx, sqlcgen.GetMemberAdminStatusParams{TeamID: string(teamID), MemberID: string(memberID)})
	if errors.Is(err, sql.ErrNoRows) {
		return app.ErrNotFound
	}
	if err != nil {
		return fmt.Errorf("load member administrator status before archive: %w", err)
	}
	if adminStatus != 0 {
		otherAdmins, countErr := q.CountOtherActiveAdmins(ctx, sqlcgen.CountOtherActiveAdminsParams{TeamID: string(teamID), MemberID: string(memberID)})
		if countErr != nil {
			return fmt.Errorf("count other active administrators before archive: %w", countErr)
		}
		if otherAdmins == 0 {
			return app.ErrLastActiveAdministrator
		}
	}
	archived := formatTime(archivedAt)
	count, err := q.ArchiveMember(ctx, sqlcgen.ArchiveMemberParams{
		ArchivedAt: textParam(archived), TeamID: string(teamID), MemberID: string(memberID),
	})
	if operationErr := requireAffectedRow(count, err); operationErr != nil {
		return operationErr
	}
	accountID, err := q.GetMemberAccountID(ctx, sqlcgen.GetMemberAccountIDParams{TeamID: string(teamID), MemberID: string(memberID)})
	if err != nil {
		return fmt.Errorf("load archived member account: %w", err)
	}
	if err := q.DeleteAccountCredentialCodesWithoutActiveMemberships(ctx, accountID); err != nil {
		return fmt.Errorf("delete unused account credential codes: %w", err)
	}
	if err := q.DeleteMemberAvatar(ctx, sqlcgen.DeleteMemberAvatarParams{TeamID: string(teamID), MemberID: string(memberID)}); err != nil {
		return fmt.Errorf("delete archived member avatar: %w", err)
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("commit member archive: %w", err)
	}
	return nil
}

func (r TeamRepository) SetMemberAdmin(ctx context.Context, teamID, memberID domain.ID, isAdmin bool) error {
	tx, err := r.db.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("begin administrator status transaction: %w", err)
	}
	defer func() { _ = tx.Rollback() }()
	q := sqlcgen.New(tx)
	current, err := q.GetMemberAdminStatus(ctx, sqlcgen.GetMemberAdminStatusParams{TeamID: string(teamID), MemberID: string(memberID)})
	if errors.Is(err, sql.ErrNoRows) {
		return app.ErrNotFound
	}
	if err != nil {
		return fmt.Errorf("load member administrator status: %w", err)
	}
	if current != 0 && !isAdmin {
		otherAdmins, countErr := q.CountOtherActiveAdmins(ctx, sqlcgen.CountOtherActiveAdminsParams{TeamID: string(teamID), MemberID: string(memberID)})
		if countErr != nil {
			return fmt.Errorf("count other active administrators: %w", countErr)
		}
		if otherAdmins == 0 {
			return app.ErrLastActiveAdministrator
		}
	}
	value := int64(0)
	if isAdmin {
		value = 1
	}
	count, err := q.SetMemberAdmin(ctx, sqlcgen.SetMemberAdminParams{IsAdmin: value, TeamID: string(teamID), MemberID: string(memberID)})
	if operationErr := requireAffectedRow(count, err); operationErr != nil {
		return operationErr
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("commit administrator status change: %w", err)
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
	member, err := mapMember(row.ID, row.TeamID, row.AccountID, row.DisplayName, row.Email, row.EmailConfirmedAt, row.AvatarColor,
		row.Position, sql.NullString{}, row.IsAdmin, row.AvatarUpdatedAt)
	if err != nil {
		return app.Member{}, err
	}
	member.JobTitle = row.JobTitle
	member.About = row.About
	member.ConfluenceUser = row.ConfluenceUser
	return member, nil
}

func mapTeam(id, name, language, createdAt string) (app.Team, error) {
	parsed, err := parseTime(createdAt)
	if err != nil {
		return app.Team{}, fmt.Errorf("parse team creation time: %w", err)
	}
	return app.Team{ID: domain.ID(id), Name: name, Language: language, CreatedAt: parsed}, nil
}

func mapMember(id, teamID, accountID, displayName, email, emailConfirmedAt, color string, position int64, archivedAt sql.NullString, isAdmin int64, avatarUpdatedAt string) (app.Member, error) {
	member := app.Member{
		ID: domain.ID(id), TeamID: domain.ID(teamID), AccountID: domain.ID(accountID), DisplayName: displayName, Email: email, EmailConfirmedAt: emailConfirmedAt,
		AvatarColor: color, Position: int(position), IsAdmin: isAdmin != 0,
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
