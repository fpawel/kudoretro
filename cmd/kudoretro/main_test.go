package main

import (
	"context"
	"testing"
	"time"

	"github.com/fpawel/kudoretro/internal/app"
	"github.com/fpawel/lifecycle"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

type shutdownTestMailer struct {
	calls chan string
}

func (*shutdownTestMailer) Enabled() bool { return true }

func (*shutdownTestMailer) SendLoginLink(context.Context, string, string, string) error { return nil }

func (mailer *shutdownTestMailer) SendEmailChangeConfirmation(_ context.Context, email, _ string) error {
	mailer.calls <- email
	return nil
}

func (*shutdownTestMailer) SendEmailChangedNotification(context.Context, string, string) error {
	return nil
}

func TestLoginQueueDrainsAfterHTTPShutdown(t *testing.T) {
	t.Parallel()
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	mailer := &shutdownTestMailer{calls: make(chan string, 1)}
	loginService := app.NewLoginService(nil, mailer, app.NewLoginRateLimiter())
	httpShutdownDone := make(chan struct{})
	shutdownStarted := make(chan struct{})
	releaseShutdown := make(chan struct{})
	group := lifecycle.NewGroup(2 * time.Second)
	group.RegisterComponent(loginServiceComponent(loginService, httpShutdownDone))
	group.RegisterComponent(lifecycle.NewComponent("http_server", func(ctx context.Context) error {
		<-ctx.Done()
		return nil
	}, func(context.Context) error {
		close(shutdownStarted)
		<-releaseShutdown
		close(httpShutdownDone)
		return nil
	}))
	runDone := make(chan error, 1)
	go func() { runDone <- group.Run(ctx) }()
	cancel()
	select {
	case <-shutdownStarted:
	case <-time.After(time.Second):
		require.FailNow(t, "HTTP shutdown did not start")
	}
	require.NoError(t, loginService.EnqueueEmailChangeConfirmation(context.Background(), "member-id", "alice@example.com", "https://example.test/confirm"))
	select {
	case email := <-mailer.calls:
		assert.Fail(t, "email was delivered before HTTP shutdown completed", email)
	default:
	}
	close(releaseShutdown)
	require.ErrorIs(t, <-runDone, lifecycle.ErrInterrupted)
	select {
	case email := <-mailer.calls:
		assert.Equal(t, "alice@example.com", email)
	case <-time.After(time.Second):
		require.FailNow(t, "queued email was lost during HTTP shutdown")
	}
}

func TestWaitForHTTPServerShutdownHonorsContext(t *testing.T) {
	t.Parallel()
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	err := waitForHTTPServerShutdown(ctx, make(chan struct{}))
	assert.ErrorIs(t, err, context.Canceled)
}
