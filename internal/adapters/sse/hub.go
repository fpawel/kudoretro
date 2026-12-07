package sse

import (
	"context"
	"log/slog"
	"net/http"
	"sync"

	"github.com/fpawel/kudoretro/internal/domain"
	gosse "github.com/tmaxmax/go-sse"
)

type SessionAuthorizer func(http.ResponseWriter, *http.Request) ([]string, bool)

type Hub struct {
	server      *gosse.Server
	shutdownMu  sync.Mutex
	shutdownErr error
	shutdown    bool
}

func NewHub() *Hub {
	return &Hub{server: &gosse.Server{}}
}

func (h *Hub) SetSessionAuthorizer(authorizer SessionAuthorizer) {
	h.server.OnSession = authorizer
}

func (h *Hub) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	h.server.ServeHTTP(w, r)
}

func (h *Hub) PublishBoardChanged(retroID domain.ID) {
	message := &gosse.Message{Type: gosse.Type("board-change")}
	message.AppendData("refresh")
	if err := h.server.Publish(message, Topic(retroID)); err != nil {
		slog.Warn("Failed to publish retrospective board event", "reason", err)
	}
}

func (h *Hub) Shutdown(ctx context.Context) error {
	h.shutdownMu.Lock()
	defer h.shutdownMu.Unlock()
	if h.shutdown {
		return h.shutdownErr
	}
	h.shutdown = true
	h.shutdownErr = h.server.Shutdown(ctx)
	return h.shutdownErr
}

func Topic(retroID domain.ID) string {
	return "retro:" + string(retroID)
}
