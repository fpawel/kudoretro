package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"time"
	_ "time/tzdata"

	smtpadapter "github.com/fpawel/kudoretro/internal/adapters/smtp"
	"github.com/fpawel/kudoretro/internal/adapters/sqlite"
	sseadapter "github.com/fpawel/kudoretro/internal/adapters/sse"
	webadapter "github.com/fpawel/kudoretro/internal/adapters/web"
	"github.com/fpawel/kudoretro/internal/app"
	"github.com/fpawel/kudoretro/internal/config"
	"github.com/fpawel/kudoretro/internal/domain"
	"github.com/fpawel/lifecycle"
)

var (
	errUsage               = errors.New("usage: kudoretro team create --name <name> --email <admin-email> | kudoretro team migrate-password-auth --name <name> --email <admin-email> | kudoretro team reset-password --name <name> | kudoretro team seed-demo --name <name> [--members 10] [--password-auth]")
	errTeamNameRequired    = errors.New("team name is required")
	errAdminEmailRequired  = errors.New("administrator email is required for password authentication")
	errSMTPRequired        = errors.New("SMTP must be configured to create the first administrator")
	errDemoTeamEmpty       = errors.New("demo team has no members for password setup")
	errUnexpectedArguments = errors.New("unexpected arguments; usage: kudoretro team")
)

const demoE2EPassword = "VotingE2E-Password-123" // #nosec G101 -- тестовые учетные данные используются только в локальном E2E стенде.

type discardRetroEvents struct{}

func (discardRetroEvents) PublishBoardChanged(context.Context, domain.ID) {}

func main() {
	slog.SetDefault(slog.New(slog.NewJSONHandler(os.Stdout, nil)))
	var err error
	if len(os.Args) > 1 {
		err = runCommand(context.Background(), os.Args[1:])
	} else {
		err = run()
	}
	if err != nil {
		slog.ErrorContext(context.Background(), "Application stopped", "reason", err)
		os.Exit(1)
	}
}

func runCommand(ctx context.Context, args []string) (returnErr error) {
	if len(args) < 2 || args[0] != "team" || (args[1] != "create" && args[1] != "migrate-password-auth" && args[1] != "reset-password" && args[1] != "seed-demo") {
		return errUsage
	}
	command := args[1]
	flags := flag.NewFlagSet("team "+command, flag.ContinueOnError)
	name := flags.String("name", "", "team name")
	adminEmail := flags.String("email", "", "first administrator email")
	var members *int
	var passwordAuthFixture *bool
	if command == "seed-demo" {
		members = flags.Int("members", 10, "number of demo participants")
		passwordAuthFixture = flags.Bool("password-auth", false, "configure local password-auth e2e accounts")
	}
	if err := flags.Parse(args[2:]); err != nil {
		return fmt.Errorf("parse team command flags: %w", err)
	}
	if flags.NArg() != 0 {
		return fmt.Errorf("%w %s --name <name>", errUnexpectedArguments, command)
	}
	if strings.TrimSpace(*name) == "" {
		return errTeamNameRequired
	}
	db, err := sqlite.Open(ctx, config.DatabasePath())
	if err != nil {
		return fmt.Errorf("open database: %w", err)
	}
	defer func() {
		if operationErr := db.Close(); operationErr != nil {
			returnErr = errors.Join(returnErr, fmt.Errorf("close database: %w", operationErr))
		}
	}()
	if operationErr := sqlite.Migrate(ctx, db); operationErr != nil {
		return fmt.Errorf("migrate database: %w", operationErr)
	}
	teamRepository := sqlite.NewTeamRepository(db)
	service := app.NewTeamService(teamRepository, app.NewPBKDF2PasswordHasher())
	if command == "create" || command == "migrate-password-auth" {
		if strings.TrimSpace(*adminEmail) == "" {
			return errAdminEmailRequired
		}
		demoConfig, operationErr := config.Load()
		if operationErr != nil {
			return fmt.Errorf("load team configuration: %w", operationErr)
		}
		if demoConfig.SMTPHost == "" {
			return errSMTPRequired
		}
		mailer, operationErr := smtpadapter.NewSender(demoConfig.SMTPHost, demoConfig.SMTPPort, demoConfig.SMTPUser, demoConfig.SMTPPassword, demoConfig.SMTPFrom, demoConfig.BaseURL)
		if operationErr != nil {
			return fmt.Errorf("configure SMTP sender: %w", operationErr)
		}
		passwordAuth := app.NewPasswordAuthService(teamRepository, app.NewPBKDF2PasswordHasher(), mailer, app.NewLoginRateLimiter(), time.Now)
		if command == "migrate-password-auth" {
			operationErr = passwordAuth.MigrateTeam(ctx, *name, *adminEmail, demoConfig.BaseURL)
			if operationErr != nil {
				return operationErr
			}
			_, operationErr = fmt.Fprintf(os.Stdout, "Для команды %q включён вход по паролю. Ссылки и коды активации отправлены участникам.\n", *name)
			if operationErr != nil {
				return fmt.Errorf("print password-auth migration result: %w", operationErr)
			}
			return nil
		}
		team, _, operationErr := passwordAuth.CreateFirstAdmin(ctx, *name, "Администратор", *adminEmail, demoConfig.BaseURL)
		if operationErr != nil {
			return operationErr
		}
		_, operationErr = fmt.Fprintf(os.Stdout, "Команда %q создана. Ссылка и код активации отправлены администратору.\n", team.Name)
		if operationErr != nil {
			return fmt.Errorf("print team creation result: %w", operationErr)
		}
		return nil
	}
	if command == "seed-demo" {
		demoConfig, operationErr := config.Load()
		if operationErr != nil {
			return fmt.Errorf("load demo configuration: %w", operationErr)
		}
		logins := app.NewLoginService(teamRepository, app.DisabledMailer{}, app.NewLoginRateLimiter())
		retroService := app.NewRetroService(sqlite.NewRetroRepository(db), service, discardRetroEvents{}, demoConfig.CookieSecret, app.NewUnlimitedCreationLimiter())
		avatarService := app.NewAvatarService(service, teamRepository)
		result, operationErr := app.NewDemoTeamService(service, logins, avatarService, retroService).Create(ctx, *name, *members, demoConfig.BaseURL)
		if operationErr != nil {
			return operationErr
		}
		if *passwordAuthFixture {
			teamMembers, listErr := service.ListMembers(ctx, result.Team.ID)
			if listErr != nil {
				return fmt.Errorf("load demo members for password setup: %w", listErr)
			}
			if len(teamMembers) == 0 {
				return errDemoTeamEmpty
			}
			passwordAuth := app.NewPasswordAuthService(teamRepository, app.NewPBKDF2PasswordHasher(), nil, app.NewLoginRateLimiter(), time.Now)
			operationErr = passwordAuth.ConfigureDemoTeamCredentials(ctx, result.Team.ID, teamMembers[0].ID, demoE2EPassword)
			if operationErr != nil {
				return operationErr
			}
			if _, operationErr = fmt.Fprintf(os.Stdout, "Team: %s\nE2E test password: %s\n", result.Team.Name, demoE2EPassword); operationErr != nil {
				return fmt.Errorf("print demo E2E credentials: %w", operationErr)
			}
			for index, member := range teamMembers {
				if _, operationErr := fmt.Fprintf(os.Stdout, "%s\tmember%02d@kudoretro.test\n", member.DisplayName, index+1); operationErr != nil {
					return fmt.Errorf("print demo E2E account: %w", operationErr)
				}
			}
			return nil
		}
		if _, shadowErr112 := fmt.Fprintf(os.Stdout, "Team: %s\nAdministrator password (shown once): %s\n", result.Team.Name, result.Password); shadowErr112 != nil {
			return fmt.Errorf("print demo team credentials: %w", shadowErr112)
		}
		for _, member := range result.Members {
			if _, shadowErr116 := fmt.Fprintf(os.Stdout, "%s\t%s\n", member.Name, member.URL); shadowErr116 != nil {
				return fmt.Errorf("print demo member login links: %w", shadowErr116)
			}
		}
		return nil
	}
	password, err := service.ResetAdminPassword(ctx, *name)
	if err != nil {
		return err
	}
	if _, err := fmt.Fprintf(os.Stdout, "Administrator password (shown once): %s\n", password); err != nil {
		return fmt.Errorf("print administrator password: %w", err)
	}
	return nil
}

func run() error {
	cfg, err := config.Load()
	if err != nil {
		return fmt.Errorf("load configuration: %w", err)
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	lock, err := sqlite.AcquireDatabaseLock(cfg.DatabasePath)
	if err != nil {
		return err
	}
	defer func() {
		if operationErr := lock.Close(); operationErr != nil {
			slog.ErrorContext(ctx, "Failed to release database lock", "reason", operationErr)
		}
	}()
	db, err := sqlite.Open(ctx, cfg.DatabasePath)
	if err != nil {
		return fmt.Errorf("open database: %w", err)
	}
	defer func() {
		if operationErr := db.Close(); operationErr != nil {
			slog.ErrorContext(ctx, "Failed to close database", "reason", operationErr)
		}
	}()
	if operationErr := sqlite.VerifyIntegrity(ctx, db); operationErr != nil {
		return fmt.Errorf("check database integrity: %w", operationErr)
	}

	if operationErr := sqlite.Migrate(ctx, db); operationErr != nil {
		return fmt.Errorf("migrate database: %w", operationErr)
	}
	backupWorker := sqlite.NewBackupWorker(db, cfg.BackupDir, sqlite.BackupCheckInterval, time.Now)

	repository := sqlite.NewTeamRepository(db)
	teamService := app.NewTeamService(repository, app.NewPBKDF2PasswordHasher())
	var mailer app.LoginMailer = app.DisabledMailer{}
	if cfg.SMTPHost != "" {
		mailer, err = smtpadapter.NewSender(cfg.SMTPHost, cfg.SMTPPort, cfg.SMTPUser, cfg.SMTPPassword, cfg.SMTPFrom, cfg.BaseURL)
		if err != nil {
			return fmt.Errorf("configure SMTP sender: %w", err)
		}
	}
	loginService := app.NewLoginService(repository, mailer, app.NewLoginRateLimiter())
	passwordAuth := app.NewPasswordAuthService(repository, app.NewPBKDF2PasswordHasher(), loginService, app.NewLoginRateLimiter(), time.Now)
	profileService := app.NewProfileService(teamService, repository, loginService, app.NewEmailChangeRateLimiter())
	avatarService := app.NewAvatarService(teamService, repository)
	events := sseadapter.NewHub()
	retroService := app.NewRetroService(sqlite.NewRetroRepository(db), teamService, events, cfg.CookieSecret, app.NewCreationRateLimiter(time.Now))
	handler, err := webadapter.NewHandler(teamService, loginService, passwordAuth, profileService, avatarService, retroService, events, cfg.CookieSecret, cfg.BaseURL)
	if err != nil {
		return fmt.Errorf("create HTTP handler: %w", err)
	}

	server := &http.Server{
		Addr:              cfg.HTTPAddr,
		Handler:           handler,
		ReadHeaderTimeout: 5 * time.Second,
	}
	httpShutdownDone := make(chan struct{})
	stopHTTPServer := func(shutdownCtx context.Context) error {
		defer close(httpShutdownDone)
		if shutdownErr := server.Shutdown(shutdownCtx); shutdownErr != nil {
			return fmt.Errorf("shut down HTTP server: %w", shutdownErr)
		}
		return nil
	}
	group := lifecycle.NewGroup(10 * time.Second)
	group.RegisterComponent(backupWorker)
	group.RegisterComponent(loginServiceComponent(loginService, httpShutdownDone))
	group.RegisterComponent(events)
	group.RegisterComponent(lifecycle.NewComponent("http_server", func(componentCtx context.Context) error {
		slog.InfoContext(componentCtx, "HTTP server started", "addr", cfg.HTTPAddr)
		serveErr := server.ListenAndServe()
		if errors.Is(serveErr, http.ErrServerClosed) {
			return nil
		}
		return fmt.Errorf("serve HTTP: %w", serveErr)
	}, stopHTTPServer))
	if groupErr := group.Run(ctx); errors.Is(groupErr, lifecycle.ErrInterrupted) {
		return nil
	} else if groupErr != nil {
		return fmt.Errorf("run application components: %w", groupErr)
	}
	return nil
}

func loginServiceComponent(service *app.LoginService, httpShutdownDone <-chan struct{}) lifecycle.Component {
	return lifecycle.NewComponent(service.Name(), service.Run, func(ctx context.Context) error {
		if err := waitForHTTPServerShutdown(ctx, httpShutdownDone); err != nil {
			return err
		}
		return service.Stop(ctx)
	})
}

func waitForHTTPServerShutdown(ctx context.Context, shutdownDone <-chan struct{}) error {
	select {
	case <-shutdownDone:
		return nil
	case <-ctx.Done():
		return fmt.Errorf("wait for HTTP server shutdown before stopping login queue: %w", ctx.Err())
	}
}
