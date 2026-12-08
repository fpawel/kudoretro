package sse

import (
	"context"
	"log/slog"
	"net/http"
	"sync"
	"time"

	"github.com/fpawel/kudoretro/internal/domain"
	gosse "github.com/tmaxmax/go-sse"
)

const HeartbeatInterval = 25 * time.Second

type Hub struct {
	server      *gosse.Server
	shutdownMu  sync.Mutex
	shutdownErr error
	shutdown    bool
}

func NewHub() *Hub {
	return newHub(HeartbeatInterval)
}

func newHub(interval time.Duration) *Hub {
	provider := &gosse.Joe{}
	return &Hub{server: &gosse.Server{Provider: heartbeatProvider{provider: provider, interval: interval}}}
}

func (h *Hub) ServeHTTP(w http.ResponseWriter, r *http.Request, topic string) {
	// Экземпляр Server создаётся на запрос, чтобы передать его OnSession конкретную тему ретро, не меняя общий обработчик параллельных SSE-соединений.
	(&gosse.Server{Provider: h.server.Provider, OnSession: func(http.ResponseWriter, *http.Request) ([]string, bool) { return []string{topic}, true }}).ServeHTTP(w, r)
}

func (h *Hub) PublishBoardChanged(ctx context.Context, retroID domain.ID) {
	message := &gosse.Message{Type: gosse.Type("board-change")}
	message.AppendData("refresh")
	if err := h.server.Publish(message, Topic(retroID)); err != nil {
		slog.WarnContext(ctx, "Failed to publish retrospective board event", "reason", err)
	}
}

type heartbeatProvider struct {
	provider gosse.Provider
	interval time.Duration
}

func (p heartbeatProvider) Subscribe(ctx context.Context, sub gosse.Subscription) error {
	w := &lockedWriter{MessageWriter: sub.Client}
	sub.Client = w
	stop := make(chan struct{})
	done := make(chan struct{})
	go func() {
		defer close(done)
		ticker := time.NewTicker(p.interval)
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-stop:
				return
			case <-ticker.C:
				msg := &gosse.Message{}
				msg.AppendComment("keep-alive")
				if err := w.Send(msg); err != nil {
					return
				}
				if err := w.Flush(); err != nil {
					return
				}
			}
		}
	}()
	err := p.provider.Subscribe(ctx, sub)
	close(stop)
	<-done
	return err //nolint:wrapcheck // Передаём ошибку вызывающему слою без потери её типа.
}
func (p heartbeatProvider) Publish(m *gosse.Message, topics []string) error {
	return p.provider.Publish(m, topics) //nolint:wrapcheck // Передаём ошибку вызывающему слою без потери её типа.
}
func (p heartbeatProvider) Shutdown(ctx context.Context) error { return p.provider.Shutdown(ctx) } //nolint:wrapcheck // Передаём ошибку вызывающему слою без потери её типа.

type lockedWriter struct {
	gosse.MessageWriter
	mu sync.Mutex
}

func (w *lockedWriter) Send(m *gosse.Message) error {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.MessageWriter.Send(m) //nolint:wrapcheck // Передаём ошибку вызывающему слою без потери её типа.
}
func (w *lockedWriter) Flush() error {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.MessageWriter.Flush() //nolint:wrapcheck // Передаём ошибку вызывающему слою без потери её типа.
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
