package store

import (
	"context"
	"fmt"
	"strings"
	"sync"
	"time"

	"github.com/jackc/pgx/v5"
)

// channel carries change notifications between replicas. Payloads are
// "fleet" for anything the dashboard shows, or "agent:<id>" for work waiting
// for one agent.
const channel = "freelane"

const fleetTopic = "fleet"

func agentTopic(id string) string { return "agent:" + id }

// notify queues topics for delivery when tx commits.
func notify(ctx context.Context, tx pgx.Tx, topics ...string) error {
	for _, topic := range topics {
		if _, err := tx.Exec(ctx, "SELECT pg_notify($1, $2)", channel, topic); err != nil {
			return fmt.Errorf("notifying %s: %w", topic, err)
		}
	}
	return nil
}

// hub fans notifications out to subscribers in this process. A subscriber's
// channel holds one pending signal, so bursts coalesce.
type hub struct {
	mu   sync.Mutex
	subs map[string]map[chan struct{}]struct{}
}

func newHub() *hub {
	return &hub{subs: map[string]map[chan struct{}]struct{}{}}
}

// Subscribe returns a channel that receives after each change to topic, and a
// function that ends the subscription.
func (h *hub) subscribe(topic string) (<-chan struct{}, func()) {
	ch := make(chan struct{}, 1)
	h.mu.Lock()
	if h.subs[topic] == nil {
		h.subs[topic] = map[chan struct{}]struct{}{}
	}
	h.subs[topic][ch] = struct{}{}
	h.mu.Unlock()
	return ch, func() {
		h.mu.Lock()
		delete(h.subs[topic], ch)
		if len(h.subs[topic]) == 0 {
			delete(h.subs, topic)
		}
		h.mu.Unlock()
	}
}

func (h *hub) publish(topic string) {
	h.mu.Lock()
	defer h.mu.Unlock()
	for ch := range h.subs[topic] {
		select {
		case ch <- struct{}{}:
		default:
		}
	}
}

// publishAll wakes every subscriber, after a lost connection may have dropped notifications.
func (h *hub) publishAll() {
	h.mu.Lock()
	topics := make([]string, 0, len(h.subs))
	for topic := range h.subs {
		topics = append(topics, topic)
	}
	h.mu.Unlock()
	for _, topic := range topics {
		h.publish(topic)
	}
}

// SubscribeFleet signals after any change the dashboard shows.
func (s *Store) SubscribeFleet() (<-chan struct{}, func()) { return s.hub.subscribe(fleetTopic) }

// SubscribeAgent signals when there may be work for an agent.
func (s *Store) SubscribeAgent(id string) (<-chan struct{}, func()) {
	return s.hub.subscribe(agentTopic(id))
}

// Listen delivers notifications to subscribers until ctx ends, reconnecting
// after failures. Subscribers are woken after every reconnect, since
// notifications sent meanwhile are lost.
func (s *Store) Listen(ctx context.Context, onError func(error)) {
	for ctx.Err() == nil {
		if err := s.listen(ctx); err != nil && ctx.Err() == nil {
			onError(err)
			select {
			case <-ctx.Done():
			case <-time.After(time.Second):
			}
		}
	}
}

func (s *Store) listen(ctx context.Context) error {
	pooled, err := s.db.Acquire(ctx)
	if err != nil {
		return fmt.Errorf("acquiring a connection to listen on: %w", err)
	}
	// Take the connection out of the pool, so LISTEN state never leaks back.
	conn := pooled.Hijack()
	defer func() { _ = conn.Close(context.WithoutCancel(ctx)) }()
	if _, err := conn.Exec(ctx, "LISTEN "+channel); err != nil {
		return fmt.Errorf("listening for changes: %w", err)
	}
	s.hub.publishAll()
	for {
		n, err := conn.WaitForNotification(ctx)
		if err != nil {
			return fmt.Errorf("waiting for changes: %w", err)
		}
		s.hub.publish(strings.TrimSpace(n.Payload))
	}
}
