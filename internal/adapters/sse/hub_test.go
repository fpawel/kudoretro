package sse

import (
	"bufio"
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/fpawel/kudoretro/internal/domain"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestHubSendsHeartbeatComments(t *testing.T) {
	t.Parallel()
	hub := newHub(10 * time.Millisecond)
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), time.Second)
		defer cancel()
		if err := hub.Shutdown(ctx); err != nil {
			assert.NoError(t, err, "hub shutdown should succeed")
		}
	})
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { hub.ServeHTTP(w, r, Topic(domain.ID("retro"))) }))
	defer server.Close()
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, server.URL, http.NoBody)
	if err != nil {
		require.NoError(t, err)
	}
	response, err := http.DefaultClient.Do(request)
	if err != nil {
		require.NoError(t, err)
	}
	defer func() { _ = response.Body.Close() }()
	require.Equal(t, http.StatusOK, response.StatusCode, "SSE connection should be accepted")
	reader := bufio.NewReader(response.Body)
	for i := 0; i < 4; i++ {
		line, err := reader.ReadString('\n')
		if err != nil {
			require.NoError(t, err, "heartbeat should arrive")
		}
		if strings.Contains(line, "keep-alive") {
			return
		}
	}
	require.FailNow(t, "SSE stream did not contain heartbeat comment")
}
