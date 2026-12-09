package main

import (
	"context"
	"sync"
	"testing"
	"time"

	"github.com/fpawel/lifecycle"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestRunLifecycleGroupStopsComponentsBeforeClosingDatabase(t *testing.T) {
	t.Parallel()
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	var mu sync.Mutex
	var events []string
	appendEvent := func(event string) {
		mu.Lock()
		defer mu.Unlock()
		events = append(events, event)
	}
	names := []string{"http_server", "sqlite_backup", "login_worker", "sse_hub"}
	started := make(chan string, len(names))
	group := lifecycle.NewGroup(time.Second)
	for _, name := range names {
		componentName := name
		group.RegisterComponent(lifecycle.NewComponent(componentName, func(ctx context.Context) error {
			started <- componentName
			<-ctx.Done()
			return nil
		}, func(context.Context) error {
			appendEvent(componentName + " stopped")
			return nil
		}))
	}
	done := make(chan error, 1)
	go func() {
		done <- runLifecycleGroup(ctx, group, func() error {
			appendEvent("database closed")
			return nil
		})
	}()

	for range names {
		select {
		case <-started:
		case <-time.After(time.Second):
			require.FailNow(t, "lifecycle component did not start")
		}
	}
	cancel()
	require.NoError(t, <-done, "cancelled lifecycle group should stop normally")

	mu.Lock()
	defer mu.Unlock()
	require.Len(t, events, len(names)+1)
	assert.ElementsMatch(t, []string{
		"http_server stopped", "sqlite_backup stopped", "login_worker stopped", "sse_hub stopped",
	}, events[:len(names)])
	assert.Equal(t, "database closed", events[len(events)-1])
}
