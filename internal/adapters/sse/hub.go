package sse

import (
	"context"
	"fmt"
	"log/slog"
	"net/http"
	"strings"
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
	runStop     chan struct{}
	runStopOnce sync.Once
}

type membershipProvider struct {
	provider gosse.Provider
	mu       sync.Mutex
	nextID   uint64
	active   map[string]map[uint64]context.CancelFunc
}

func (p *membershipProvider) Subscribe(ctx context.Context, sub gosse.Subscription) error {
	ctx, cancel := context.WithCancel(ctx)
	p.mu.Lock()
	p.nextID++
	id := p.nextID
	for _, topic := range sub.Topics {
		if strings.HasPrefix(topic, "member:") {
			if p.active[topic] == nil {
				p.active[topic] = make(map[uint64]context.CancelFunc)
			}
			p.active[topic][id] = cancel
		}
	}
	p.mu.Unlock()
	defer func() {
		cancel()
		p.mu.Lock()
		for topic, subscribers := range p.active {
			delete(subscribers, id)
			if len(subscribers) == 0 {
				delete(p.active, topic)
			}
		}
		p.mu.Unlock()
	}()
	if err := p.provider.Subscribe(ctx, sub); err != nil {
		return fmt.Errorf("subscribe member SSE connection: %w", err)
	}
	return nil
}

func (p *membershipProvider) Publish(message *gosse.Message, topics []string) error {
	if err := p.provider.Publish(message, topics); err != nil {
		return fmt.Errorf("publish SSE message: %w", err)
	}
	return nil
}

func (p *membershipProvider) Shutdown(ctx context.Context) error {
	if err := p.provider.Shutdown(ctx); err != nil {
		return fmt.Errorf("shut down SSE provider: %w", err)
	}
	return nil
}

func NewHub() *Hub {
	return newHub(HeartbeatInterval)
}

func newHub(interval time.Duration) *Hub {
	provider := &gosse.Joe{}
	withHeartbeat := heartbeatProvider{provider: provider, interval: interval}
	return &Hub{server: &gosse.Server{Provider: &membershipProvider{provider: withHeartbeat, active: make(map[string]map[uint64]context.CancelFunc)}}, runStop: make(chan struct{})}
}

// Name возвращает имя компонента SSE-хаба.
func (*Hub) Name() string { return "sse_hub" }

// Run ждёт остановку группы или отмену основного контекста.
func (h *Hub) Run(ctx context.Context) error {
	select {
	case <-ctx.Done():
	case <-h.runStop:
	}
	return nil
}

// Stop закрывает SSE-потоки и останавливает провайдера событий.
func (h *Hub) Stop(ctx context.Context) error { return h.Shutdown(ctx) }

func (h *Hub) ServeHTTP(w http.ResponseWriter, r *http.Request, topics ...string) {
	// Экземпляр Server создаётся на запрос, чтобы передать его OnSession конкретную тему ретро, не меняя общий обработчик параллельных SSE-соединений.
	(&gosse.Server{Provider: h.server.Provider, OnSession: func(http.ResponseWriter, *http.Request) ([]string, bool) {
		return append([]string(nil), topics...), len(topics) > 0
	}}).ServeHTTP(w, r)
}

func (h *Hub) CloseMembership(teamID, memberID domain.ID) {
	provider, ok := h.server.Provider.(*membershipProvider)
	if !ok {
		return
	}
	provider.mu.Lock()
	cancels := make([]context.CancelFunc, 0, len(provider.active[MemberTopic(teamID, memberID)]))
	for _, cancel := range provider.active[MemberTopic(teamID, memberID)] {
		cancels = append(cancels, cancel)
	}
	provider.mu.Unlock()
	for _, cancel := range cancels {
		cancel()
	}
}

func (h *Hub) PublishBoardChanged(ctx context.Context, retroID domain.ID) {
	message := &gosse.Message{Type: gosse.Type("board-change")}
	message.AppendData("refresh")
	if err := h.server.Publish(message, Topic(retroID)); err != nil {
		slog.WarnContext(ctx, "Failed to publish retrospective board event", "reason", err)
	}
}

func (h *Hub) PublishRetroDeleted(ctx context.Context, retroID domain.ID) {
	message := &gosse.Message{Type: gosse.Type("retro-deleted")}
	message.AppendData("deleted")
	if err := h.server.Publish(message, Topic(retroID)); err != nil {
		slog.WarnContext(ctx, "Failed to publish retrospective deletion event", "reason", err)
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
	if err != nil {
		return fmt.Errorf("subscribe SSE client: %w", err)
	}
	return nil
}
func (p heartbeatProvider) Publish(m *gosse.Message, topics []string) error {
	if err := p.provider.Publish(m, topics); err != nil {
		return fmt.Errorf("publish SSE message: %w", err)
	}
	return nil
}
func (p heartbeatProvider) Shutdown(ctx context.Context) error {
	if err := p.provider.Shutdown(ctx); err != nil {
		return fmt.Errorf("shutdown SSE provider: %w", err)
	}
	return nil
}

type lockedWriter struct {
	gosse.MessageWriter
	mu sync.Mutex
}

func (w *lockedWriter) Send(m *gosse.Message) error {
	w.mu.Lock()
	defer w.mu.Unlock()
	if err := w.MessageWriter.Send(m); err != nil {
		return fmt.Errorf("send SSE message: %w", err)
	}
	return nil
}
func (w *lockedWriter) Flush() error {
	w.mu.Lock()
	defer w.mu.Unlock()
	if err := w.MessageWriter.Flush(); err != nil {
		return fmt.Errorf("flush SSE message: %w", err)
	}
	return nil
}

func (h *Hub) Shutdown(ctx context.Context) error {
	h.runStopOnce.Do(func() { close(h.runStop) })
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

func MemberTopic(teamID, memberID domain.ID) string {
	return "member:" + string(teamID) + ":" + string(memberID)
}
