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
)

var (
	errUsage               = errors.New("usage: kudoretro team create --name <name> | kudoretro team reset-password --name <name> | kudoretro team seed-demo --name <name> [--members 10]")
	errTeamNameRequired    = errors.New("team name is required")
	errUnexpectedArguments = errors.New("unexpected arguments; usage: kudoretro team")
)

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
	if len(args) < 2 || args[0] != "team" || (args[1] != "create" && args[1] != "reset-password" && args[1] != "seed-demo") {
		return errUsage
	}
	command := args[1]
	flags := flag.NewFlagSet("team "+command, flag.ContinueOnError)
	name := flags.String("name", "", "team name")
	var members *int
	if command == "seed-demo" {
		members = flags.Int("members", 10, "number of demo participants")
	}
	if err := flags.Parse(args[2:]); err != nil {
		return err //nolint:wrapcheck // Передаём ошибку вызывающему слою без потери её типа.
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
	service := app.NewTeamService(teamRepository)
	if command == "create" {
		team, password, operationErr := service.CreateTeam(ctx, *name)
		if operationErr != nil {
			return operationErr //nolint:wrapcheck // Передаём ошибку вызывающему слою без потери её типа.
		}
		if _, operationErr := fmt.Fprintf(os.Stdout, "Team: %s\nAdministrator password (shown once): %s\n", team.Name, password); operationErr != nil {
			return fmt.Errorf("print administrator password: %w", operationErr)
		}
		return nil
	}
	if command == "seed-demo" {
		demoConfig, operationErr := config.Load()
		if operationErr != nil {
			return fmt.Errorf("load demo configuration: %w", operationErr)
		}
		//nolint:contextcheck // Фоновая очередь дренируется через Shutdown и не должна зависеть от контекста команды.
		logins := app.NewLoginService(teamRepository, app.DisabledMailer{}, app.NewLoginRateLimiter())
		defer func() {
			shutdownCtx, cancel := context.WithTimeout(ctx, 3*time.Second)
			defer cancel()
			returnErr = errors.Join(returnErr, logins.Shutdown(shutdownCtx))
		}()
		retroService := app.NewRetroService(sqlite.NewRetroRepository(db), service, discardRetroEvents{}, demoConfig.CookieSecret, app.NewUnlimitedCreationLimiter())
		avatarService := app.NewAvatarService(service, teamRepository)
		result, operationErr := app.NewDemoTeamService(service, logins, avatarService, retroService).Create(ctx, *name, *members, demoConfig.BaseURL)
		if operationErr != nil {
			return operationErr //nolint:wrapcheck // Передаём ошибку вызывающему слою без потери её типа.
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
		return err //nolint:wrapcheck // Передаём ошибку вызывающему слою без потери её типа.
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
		return err //nolint:wrapcheck // Ошибка передаётся выше без изменения её семантики.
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
	backupWorker, err := sqlite.StartBackupWorker(ctx, db, cfg.BackupDir)
	if err != nil {
		return fmt.Errorf("start database backups: %w", err)
	}
	defer func() {
		shutdownCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		if operationErr := backupWorker.Shutdown(shutdownCtx); operationErr != nil {
			slog.ErrorContext(shutdownCtx, "Failed to stop SQLite backup worker", "reason", operationErr)
		}
	}()

	repository := sqlite.NewTeamRepository(db)
	teamService := app.NewTeamService(repository)
	var mailer app.LoginMailer = app.DisabledMailer{}
	if cfg.SMTPHost != "" {
		mailer, err = smtpadapter.NewSender(cfg.SMTPHost, cfg.SMTPPort, cfg.SMTPUser, cfg.SMTPPassword, cfg.SMTPFrom, cfg.BaseURL)
		if err != nil {
			return fmt.Errorf("configure SMTP sender: %w", err)
		}
	}
	loginService := app.NewLoginService(repository, mailer, app.NewLoginRateLimiter())
	profileService := app.NewProfileService(teamService, repository, loginService, app.NewEmailChangeRateLimiter())
	avatarService := app.NewAvatarService(teamService, repository)
	defer func() {
		shutdownCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		if operationErr := loginService.Shutdown(shutdownCtx); operationErr != nil {
			slog.ErrorContext(shutdownCtx, "Failed to drain participant login email queue", "reason", operationErr)
		}
	}()
	events := sseadapter.NewHub()
	retroService := app.NewRetroService(sqlite.NewRetroRepository(db), teamService, events, cfg.CookieSecret, app.NewCreationRateLimiter(time.Now))
	defer func() {
		shutdownCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		if shadowErr202 := events.Shutdown(shutdownCtx); shadowErr202 != nil {
			slog.ErrorContext(shutdownCtx, "Failed to stop retrospective event streams", "reason", shadowErr202)
		}
	}()
	handler, err := webadapter.NewHandler(teamService, loginService, profileService, avatarService, retroService, events, cfg.CookieSecret, cfg.BaseURL)
	if err != nil {
		return fmt.Errorf("create HTTP handler: %w", err)
	}

	server := &http.Server{
		Addr:              cfg.HTTPAddr,
		Handler:           handler,
		ReadHeaderTimeout: 5 * time.Second,
	}
	serverErrors := make(chan error, 1)
	go func() {
		serverErrors <- server.ListenAndServe()
	}()
	slog.InfoContext(ctx, "HTTP server started", "addr", cfg.HTTPAddr)

	select {
	case err := <-serverErrors:
		if errors.Is(err, http.ErrServerClosed) {
			return nil
		}
		return fmt.Errorf("serve HTTP: %w", err)
	case <-ctx.Done():
		shutdownCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		if err := events.Shutdown(shutdownCtx); err != nil {
			slog.ErrorContext(shutdownCtx, "Failed to stop retrospective event streams", "reason", err)
		}
		if err := server.Shutdown(shutdownCtx); err != nil {
			return fmt.Errorf("shut down HTTP server: %w", err)
		}
		if err := <-serverErrors; err != nil && !errors.Is(err, http.ErrServerClosed) {
			return fmt.Errorf("serve HTTP: %w", err)
		}
		slog.InfoContext(shutdownCtx, "HTTP server stopped")
		return nil
	}
}
