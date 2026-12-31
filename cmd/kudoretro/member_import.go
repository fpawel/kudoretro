package main

import (
	"context"
	"encoding/csv"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"strings"
	"time"

	smtpadapter "github.com/fpawel/kudoretro/internal/adapters/smtp"
	"github.com/fpawel/kudoretro/internal/adapters/sqlite"
	"github.com/fpawel/kudoretro/internal/app"
	"github.com/fpawel/kudoretro/internal/config"
	"github.com/fpawel/kudoretro/internal/domain"
)

var (
	errMemberImportUsage       = errors.New("usage: kudoretro member import --team <name> --file <path>")
	errMemberImportRows        = errors.New("some roster rows could not be imported")
	errMemberImportNoAdmin     = errors.New("team has no active administrator")
	errMemberImportHeaderDupes = errors.New("roster header has duplicate columns")
	errMemberImportHeaderCount = errors.New("roster header must contain name, email, job_title, and optional confluence_user")
	errMemberImportHeaderName  = errors.New("roster header is missing name")
	errMemberImportHeaderEmail = errors.New("roster header is missing email")
	errMemberImportHeaderTitle = errors.New("roster header is missing job_title")
)

func runMemberImport(ctx context.Context, args []string) error {
	flags := flag.NewFlagSet("member import", flag.ContinueOnError)
	teamName := flags.String("team", "", "team name")
	filePath := flags.String("file", "", "tab-separated roster file")
	if err := flags.Parse(args); err != nil {
		return fmt.Errorf("parse member import flags: %w", err)
	}
	if flags.NArg() != 0 || strings.TrimSpace(*teamName) == "" || strings.TrimSpace(*filePath) == "" {
		return errMemberImportUsage
	}

	file, err := os.Open(*filePath)
	if err != nil {
		return fmt.Errorf("open roster file: %w", err)
	}
	defer func() { _ = file.Close() }()

	cfg, err := config.Load()
	if err != nil {
		return fmt.Errorf("load member import configuration: %w", err)
	}
	db, err := sqlite.Open(ctx, cfg.DatabasePath)
	if err != nil {
		return fmt.Errorf("open member import database: %w", err)
	}
	defer func() { _ = db.Close() }()
	if migrationErr := sqlite.Migrate(ctx, db); migrationErr != nil {
		return fmt.Errorf("migrate member import database: %w", migrationErr)
	}

	teams := app.NewTeamService(sqlite.NewTeamRepository(db))
	team, err := teams.FindTeamByName(ctx, *teamName)
	if err != nil {
		return fmt.Errorf("find import team: %w", err)
	}
	members, err := teams.ListMembers(ctx, team.ID)
	if err != nil {
		return fmt.Errorf("list import team members: %w", err)
	}
	adminID := activeAdministratorID(members)
	if adminID == "" {
		return errMemberImportNoAdmin
	}

	var mailer app.CredentialMailer = app.DisabledMailer{}
	if cfg.SMTPHost != "" {
		mailer, err = smtpadapter.NewSender(cfg.SMTPHost, cfg.SMTPPort, cfg.SMTPUser, cfg.SMTPPassword, cfg.SMTPFrom, cfg.BaseURL)
		if err != nil {
			return fmt.Errorf("configure member activation email sender: %w", err)
		}
	}
	passwordAuth := app.NewPasswordAuthService(sqlite.NewTeamRepository(db), app.NewPBKDF2PasswordHasher(), mailer, app.NewLoginRateLimiter(), time.Now)
	return importMemberRoster(ctx, teams, passwordAuth, team.ID, adminID, cfg.BaseURL, file, os.Stdout)
}

func activeAdministratorID(members []app.Member) domain.ID {
	for i := range members {
		if members[i].ArchivedAt == nil && members[i].IsAdmin {
			return members[i].ID
		}
	}
	return ""
}

func importMemberRoster(ctx context.Context, teams app.TeamService, passwordAuth *app.PasswordAuthService, teamID, adminID domain.ID, baseURL string, input io.Reader, output io.Writer) error {
	reader := csv.NewReader(input)
	reader.Comma = '\t'
	reader.FieldsPerRecord = -1
	header, err := reader.Read()
	if err != nil {
		return fmt.Errorf("read roster header: %w", err)
	}
	columns, err := memberImportColumns(header)
	if err != nil {
		return err
	}
	if _, writeErr := fmt.Fprintln(output, "Имя\tEmail\tРезультат\tПисьмо"); writeErr != nil {
		return fmt.Errorf("write member import header: %w", writeErr)
	}

	members, err := teams.ListMembers(ctx, teamID)
	if err != nil {
		return fmt.Errorf("list members before import: %w", err)
	}
	existing := make(map[string]app.Member, len(members))
	for i := range members {
		member := members[i]
		if member.ArchivedAt == nil {
			existing[member.Email] = member
		}
	}

	rowNumber := 1
	rowErrors := false
	for {
		record, readErr := reader.Read()
		if errors.Is(readErr, io.EOF) {
			break
		}
		rowNumber++
		if readErr != nil {
			rowErrors = true
			if err := writeMemberImportResult(output, fmt.Sprintf("Строка %d", rowNumber), "***", "Ошибка: некорректная строка", "Не отправлялось"); err != nil {
				return err
			}
			continue
		}
		if len(record) != len(header) {
			rowErrors = true
			if err := writeMemberImportResult(output, fmt.Sprintf("Строка %d", rowNumber), "***", "Ошибка: ожидалось три поля", "Не отправлялось"); err != nil {
				return err
			}
			continue
		}

		name := strings.TrimSpace(record[columns.name])
		email := app.NormalizeEmail(record[columns.email])
		maskedEmail := app.MaskEmail(email)
		jobTitle, titleErr := app.ValidateMemberJobTitle(record[columns.jobTitle])
		if titleErr != nil {
			rowErrors = true
			if err := writeMemberImportResult(output, name, maskedEmail, "Ошибка: должность длиннее лимита", "Не отправлялось"); err != nil {
				return err
			}
			continue
		}
		confluenceUser := ""
		if columns.confluenceUser >= 0 {
			confluenceUser, titleErr = app.ValidateConfluenceUser(record[columns.confluenceUser])
			if titleErr != nil {
				rowErrors = true
				if err := writeMemberImportResult(output, name, maskedEmail, "Ошибка: некорректный логин Confluence", "Не отправлялось"); err != nil {
					return err
				}
				continue
			}
		}
		if member, ok := existing[email]; ok {
			status := "Уже был"
			if jobTitle != "" && jobTitle != member.JobTitle {
				if err := teams.UpdateMemberJobTitle(ctx, teamID, adminID, member.ID, jobTitle); err != nil {
					rowErrors = true
					status = importMemberError(err)
				} else {
					status = "Уже был, должность обновлена"
					member.JobTitle = jobTitle
					existing[email] = member
				}
			}
			if columns.confluenceUser >= 0 && confluenceUser != member.ConfluenceUser {
				if err := teams.UpdateMemberConfluenceUser(ctx, teamID, adminID, member.ID, confluenceUser); err != nil {
					rowErrors = true
					status = importMemberError(err)
				} else {
					if status == "Уже был" {
						status = "Уже был, логин Confluence обновлён"
					} else {
						status += ", логин Confluence обновлён"
					}
					member.ConfluenceUser = confluenceUser
					existing[email] = member
				}
			}
			if err := writeMemberImportResult(output, name, maskedEmail, status, "Не отправлялось"); err != nil {
				return err
			}
			continue
		}

		member, addErr := teams.AddMember(ctx, teamID, name, email)
		if addErr != nil {
			rowErrors = true
			if err := writeMemberImportResult(output, name, maskedEmail, importMemberError(addErr), "Не отправлялось"); err != nil {
				return err
			}
			continue
		}
		existing[email] = member
		status := "Добавлен"
		if jobTitle != "" {
			if err := teams.UpdateMemberJobTitle(ctx, teamID, adminID, member.ID, jobTitle); err != nil {
				rowErrors = true
				status = importMemberError(err)
			} else {
				member.JobTitle = jobTitle
				existing[email] = member
			}
		}
		if columns.confluenceUser >= 0 && confluenceUser != "" {
			if err := teams.UpdateMemberConfluenceUser(ctx, teamID, adminID, member.ID, confluenceUser); err != nil {
				rowErrors = true
				status = importMemberError(err)
			} else {
				member.ConfluenceUser = confluenceUser
				existing[email] = member
			}
		}
		mailStatus := "Отправлено"
		if err := passwordAuth.CreateActivation(ctx, &member, baseURL); err != nil {
			if errors.Is(err, app.ErrPasswordAuthUnavailable) {
				mailStatus = "Не требуется: аккаунт уже активен"
			} else {
				rowErrors = true
				mailStatus = "Ошибка отправки"
			}
		}
		if err := writeMemberImportResult(output, name, maskedEmail, status, mailStatus); err != nil {
			return err
		}
	}
	if rowErrors {
		return errMemberImportRows
	}
	return nil
}

type memberImportColumnIndexes struct {
	name           int
	email          int
	jobTitle       int
	confluenceUser int
}

func memberImportColumns(header []string) (memberImportColumnIndexes, error) {
	result := memberImportColumnIndexes{confluenceUser: -1}
	indexes := make(map[string]int, len(header))
	for i := range header {
		key := strings.TrimSpace(header[i])
		if _, exists := indexes[key]; exists {
			return memberImportColumnIndexes{}, errMemberImportHeaderDupes
		}
		indexes[key] = i
	}
	if len(indexes) < 3 || len(indexes) > 4 {
		return memberImportColumnIndexes{}, errMemberImportHeaderCount
	}
	var ok bool
	if result.name, ok = indexes["name"]; !ok {
		return memberImportColumnIndexes{}, errMemberImportHeaderName
	}
	if result.email, ok = indexes["email"]; !ok {
		return memberImportColumnIndexes{}, errMemberImportHeaderEmail
	}
	if result.jobTitle, ok = indexes["job_title"]; !ok {
		return memberImportColumnIndexes{}, errMemberImportHeaderTitle
	}
	if index, exists := indexes["confluence_user"]; exists {
		result.confluenceUser = index
	}
	for key := range indexes {
		if key != "name" && key != "email" && key != "job_title" && key != "confluence_user" {
			return memberImportColumnIndexes{}, errMemberImportHeaderCount
		}
	}
	return result, nil
}

func importMemberError(err error) string {
	switch {
	case errors.Is(err, app.ErrInvalidDisplayName):
		return "Ошибка: некорректное имя"
	case errors.Is(err, app.ErrInvalidEmail):
		return "Ошибка: некорректный email"
	case errors.Is(err, app.ErrDisplayNameTaken):
		return "Ошибка: имя уже занято"
	case errors.Is(err, app.ErrDuplicateEmail):
		return "Ошибка: email уже используется"
	case errors.Is(err, app.ErrInvalidMemberJobTitle):
		return "Ошибка: должность длиннее лимита"
	case errors.Is(err, app.ErrInvalidConfluenceUser):
		return "Ошибка: некорректный логин Confluence"
	default:
		return "Ошибка обработки"
	}
}

func writeMemberImportResult(output io.Writer, name, maskedEmail, status, mailStatus string) error {
	if name == "" {
		name = "(без имени)"
	}
	if _, err := fmt.Fprintf(output, "%s\t%s\t%s\t%s\n", name, maskedEmail, status, mailStatus); err != nil {
		return fmt.Errorf("write member import result: %w", err)
	}
	return nil
}
