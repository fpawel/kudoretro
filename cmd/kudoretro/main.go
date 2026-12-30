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
	"github.com/fpawel/kudoretro/internal/tlsserver"
	"github.com/fpawel/lifecycle"
	"github.com/fpawel/slogx/slogpretty"
)

var (
	errUsage               = errors.New("usage: kudoretro restore <backup-path> | kudoretro team create --name <name> --admin-name <name> --admin-email <email> [--language ru|en] | kudoretro team seed-demo --name <name> [--members 10] [--language ru|en] | kudoretro member import --team <name> --file <path>")
	errTeamNameRequired    = errors.New("team name is required")
	errAdminNameRequired   = errors.New("administrator name is required")
	errAdminEmailRequired  = errors.New("administrator email is required")
	errDemoTeamEmpty       = errors.New("demo team has no members")
	errUnexpectedArguments = errors.New("unexpected arguments; usage: kudoretro team")
	errInvalidLanguage     = errors.New("language must be ru or en")
	errRestoreStopService  = errors.New("database is in use by the running service; stop the service before restoring")
	version                = "dev"
)

const demoE2EPassword = "VotingE2E-Password-123" // #nosec G101 -- тестовые учетные данные используются только в локальном E2E стенде.

type discardRetroEvents struct{}

func (discardRetroEvents) PublishBoardChanged(context.Context, domain.ID) {}

func main() {
	slog.SetDefault(slog.New(slogpretty.NewPrettyHandler().WithWriter(os.Stdout).WithLogLevel(slog.LevelInfo)))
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
	if len(args) >= 2 && args[0] == "member" && args[1] == "import" {
		return runMemberImport(ctx, args[2:])
	}
	if len(args) > 0 && args[0] == "restore" {
		if len(args) != 2 || strings.TrimSpace(args[1]) == "" {
			return errUsage
		}
		result, err := sqlite.RestoreDatabase(ctx, config.DatabasePath(), args[1])
		if err != nil {
			if errors.Is(err, sqlite.ErrDatabaseInUse) {
				return errRestoreStopService
			}
			return err
		}
		if len(result.SavedFiles) == 0 {
			_, printErr := fmt.Fprintln(os.Stdout, "Database restored. No previous database files were present.")
			if printErr != nil {
				return fmt.Errorf("print restore result: %w", printErr)
			}
			return nil
		}
		_, err = fmt.Fprintf(os.Stdout, "Database restored. Previous database saved using %s: %s\n", result.SaveMethod, strings.Join(result.SavedFiles, ", "))
		if err != nil {
			return fmt.Errorf("print restore result: %w", err)
		}
		return nil
	}
	if len(args) == 1 && args[0] == "version" {
		_, err := fmt.Fprintln(os.Stdout, version)
		if err != nil {
			return fmt.Errorf("write version: %w", err)
		}
		return nil
	}
	if len(args) < 2 || args[0] != "team" || (args[1] != "create" && args[1] != "seed-demo") {
		return errUsage
	}
	command := args[1]
	flags := flag.NewFlagSet("team "+command, flag.ContinueOnError)
	name := flags.String("name", "", "team name")
	adminName := flags.String("admin-name", "", "first administrator name")
	adminEmail := flags.String("admin-email", "", "first administrator email")
	members := flags.Int("members", 10, "number of demo participants")
	language := flags.String("language", "ru", "team language: ru or en")
	if err := flags.Parse(args[2:]); err != nil {
		return fmt.Errorf("parse team command flags: %w", err)
	}
	if flags.NArg() != 0 {
		return fmt.Errorf("%w %s --name <name>", errUnexpectedArguments, command)
	}
	if strings.TrimSpace(*name) == "" {
		return errTeamNameRequired
	}
	if command == "create" && strings.TrimSpace(*adminName) == "" {
		return errAdminNameRequired
	}
	if command == "create" && strings.TrimSpace(*adminEmail) == "" {
		return errAdminEmailRequired
	}
	if *language != "ru" && *language != "en" {
		return errInvalidLanguage
	}
	db, err := sqlite.Open(ctx, config.DatabasePath())
	if err != nil {
		return fmt.Errorf("open database: %w", err)
	}
	defer func() {
		if e := db.Close(); e != nil {
			returnErr = errors.Join(returnErr, fmt.Errorf("close database: %w", e))
		}
	}()
	if migrateErr := sqlite.Migrate(ctx, db); migrateErr != nil {
		return fmt.Errorf("migrate database: %w", migrateErr)
	}
	repository := sqlite.NewTeamRepository(db)
	teamService := app.NewTeamService(repository)
	cfg, err := config.Load()
	if err != nil {
		return fmt.Errorf("load team configuration: %w", err)
	}
	var mailer app.CredentialMailer = app.DisabledMailer{}
	if cfg.SMTPHost != "" {
		mailer, err = smtpadapter.NewSender(cfg.SMTPHost, cfg.SMTPPort, cfg.SMTPUser, cfg.SMTPPassword, cfg.SMTPFrom, cfg.BaseURL)
		if err != nil {
			return fmt.Errorf("configure SMTP sender: %w", err)
		}
	}
	hasher := app.NewPBKDF2PasswordHasher()
	passwordAuth := app.NewPasswordAuthService(repository, hasher, mailer, app.NewLoginRateLimiter(), time.Now)
	if command == "create" {
		team, _, code, createErr := passwordAuth.CreateFirstAdminWithLanguage(ctx, *name, *adminName, *adminEmail, cfg.BaseURL, *language)
		if createErr != nil {
			return createErr
		}
		if code == "" {
			_, err = fmt.Fprintf(os.Stdout, "Команда: %s\nEmail администратора: %s\nУчётная запись уже активирована, код не требуется.\n", team.Name, app.NormalizeEmail(*adminEmail))
		} else {
			_, err = fmt.Fprintf(os.Stdout, "Команда: %s\nEmail администратора: %s\nКод активации (действует 24 часа): %s\n", team.Name, app.NormalizeEmail(*adminEmail), code)
		}
		if err != nil {
			return fmt.Errorf("print first administrator activation code: %w", err)
		}
		return nil
	}
	if *members < 1 || *members > 50 {
		return app.ErrInvalidDemoMemberCount
	}
	retroService := app.NewRetroService(sqlite.NewRetroRepository(db), teamService, discardRetroEvents{}, app.NewUnlimitedCreationLimiter())
	avatarService := app.NewAvatarService(teamService, repository)
	result, err := app.NewDemoTeamService(teamService, avatarService, retroService).CreateWithLanguage(ctx, *name, *members, *language)
	if err != nil {
		return err
	}
	teamMembers, err := teamService.ListMembers(ctx, result.Team.ID)
	if err != nil {
		return fmt.Errorf("load demo members: %w", err)
	}
	if len(teamMembers) == 0 {
		return errDemoTeamEmpty
	}
	if err := passwordAuth.ConfigureDemoTeamCredentials(ctx, result.Team.ID, teamMembers[0].ID, demoE2EPassword); err != nil {
		return err
	}
	for i := range teamMembers {
		member := teamMembers[i]
		if _, err := fmt.Fprintf(os.Stdout, "%s\t%s\t%s\n", member.DisplayName, member.Email, demoE2EPassword); err != nil {
			return fmt.Errorf("print demo account: %w", err)
		}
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
	slog.InfoContext(ctx, "KudoRetro version", "version", version)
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
	teamService := app.NewTeamService(repository)
	var mailer app.CredentialMailer = app.DisabledMailer{}
	if cfg.SMTPHost != "" {
		mailer, err = smtpadapter.NewSender(cfg.SMTPHost, cfg.SMTPPort, cfg.SMTPUser, cfg.SMTPPassword, cfg.SMTPFrom, cfg.BaseURL)
		if err != nil {
			return fmt.Errorf("configure SMTP sender: %w", err)
		}
	}
	passwordAuth := app.NewPasswordAuthService(repository, app.NewPBKDF2PasswordHasher(), mailer, app.NewLoginRateLimiter(), time.Now)
	avatarService := app.NewAvatarService(teamService, repository)
	events := sseadapter.NewHub()
	retroService := app.NewRetroService(sqlite.NewRetroRepository(db), teamService, events, app.NewCreationRateLimiter(time.Now))
	handler, err := webadapter.NewHandler(teamService, mailer, passwordAuth, avatarService, retroService, events, cfg.CookieSecret, cfg.BaseURL)
	if err != nil {
		return fmt.Errorf("create HTTP handler: %w", err)
	}

	group := lifecycle.NewGroup(10 * time.Second)
	group.RegisterComponent(backupWorker)
	group.RegisterComponent(events)
	if cfg.TLSMode() == "http" {
		server := newHTTPServer(cfg.HTTPAddr, handler)
		group.RegisterComponent(httpComponent("http_server", "HTTP", server))
		slog.InfoContext(ctx, "Server configured", "mode", "http", "http_addr", cfg.HTTPAddr)
	} else {
		setup, setupErr := tlsserver.New(&cfg)
		if setupErr != nil {
			return fmt.Errorf("configure TLS: %w", setupErr)
		}
		if setup.Reloader != nil {
			go setup.Reloader.Run(ctx)
		}
		httpsServer := newHTTPServer(cfg.HTTPSAddr, tlsserver.ApplicationHandler(handler))
		httpsServer.TLSConfig = setup.TLSConfig
		httpServer := newHTTPServer(cfg.HTTPAddr, setup.HTTPHandler)
		group.RegisterComponent(httpComponent("https_server", "HTTPS", httpsServer))
		group.RegisterComponent(httpComponent("http_redirect_server", "HTTP redirect", httpServer))
		if cfg.TLSMode() == "autocert" {
			slog.InfoContext(ctx, "Server configured", "mode", "autocert", "http_addr", cfg.HTTPAddr, "https_addr", cfg.HTTPSAddr, "domains", cfg.TLSDomains)
		} else {
			slog.InfoContext(ctx, "Server configured", "mode", "files", "http_addr", cfg.HTTPAddr, "https_addr", cfg.HTTPSAddr, "certificate", cfg.TLSCertFile)
		}
	}
	if groupErr := group.Run(ctx); errors.Is(groupErr, lifecycle.ErrInterrupted) {
		return nil
	} else if groupErr != nil {
		return fmt.Errorf("run application components: %w", groupErr)
	}
	return nil
}

func newHTTPServer(address string, handler http.Handler) *http.Server {
	return &http.Server{Addr: address, Handler: handler, ReadHeaderTimeout: 5 * time.Second}
}

func httpComponent(name, label string, server *http.Server) lifecycle.Component {
	return lifecycle.NewComponent(name, func(ctx context.Context) error {
		slog.InfoContext(ctx, label+" server started", "addr", server.Addr)
		var serveErr error
		if server.TLSConfig != nil {
			serveErr = server.ListenAndServeTLS("", "")
		} else {
			serveErr = server.ListenAndServe()
		}
		if errors.Is(serveErr, http.ErrServerClosed) {
			return nil
		}
		return fmt.Errorf("serve %s: %w", strings.ToLower(label), serveErr)
	}, func(ctx context.Context) error {
		if err := server.Shutdown(ctx); err != nil {
			return fmt.Errorf("shut down %s server: %w", strings.ToLower(label), err)
		}
		return nil
	})
}
