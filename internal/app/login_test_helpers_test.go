package app

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

func startLoginServiceForTest(t *testing.T, service *LoginService) func() {
	t.Helper()
	done := make(chan error, 1)
	go func() { done <- service.Run(context.Background()) }()
	var stopped bool
	stop := func() {
		t.Helper()
		if stopped {
			return
		}
		stopped = true
		ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		defer cancel()
		require.NoError(t, service.Stop(ctx), "stop login test service")
		require.NoError(t, <-done, "run login test service")
	}
	t.Cleanup(stop)
	return stop
}
