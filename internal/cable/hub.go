package cable

import (
	"context"
	"database/sql"
	"strings"
	"sync"
	"time"

	"github.com/okamyuji/bulk_file_importer_go/internal/audit"
)

const pollInterval = 100 * time.Millisecond

type subscriber struct {
	stream  string
	since   int64
	deliver func(payload []byte)
}

// Hub DBに書かれた通知を読み、購読者に配る。
type Hub struct {
	DB  *sql.DB
	Log *audit.Logger

	mu          sync.Mutex
	subscribers map[*subscriber]struct{}
	last        int64
}

// Subscribe この時点より後の通知をdeliverに渡す。deliverは待たずに戻ること。readyは配信が始まる前に呼ぶ。
func (h *Hub) Subscribe(ctx context.Context, stream string, ready func(), deliver func(payload []byte)) (cancel func(), err error) {
	s := &subscriber{stream: stream, deliver: deliver}
	if err := h.DB.QueryRowContext(ctx, "SELECT COALESCE(MAX(id), 0) FROM solid_cable_messages").Scan(&s.since); err != nil {
		return nil, err
	}
	ready()
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.subscribers == nil {
		h.subscribers = map[*subscriber]struct{}{}
	}
	if len(h.subscribers) == 0 {
		h.last = s.since
	}
	h.subscribers[s] = struct{}{}
	return func() {
		h.mu.Lock()
		defer h.mu.Unlock()
		delete(h.subscribers, s)
	}, nil
}

// Run ctxが終わるまで通知を配る。
func (h *Hub) Run(ctx context.Context) {
	tick := time.NewTicker(pollInterval)
	defer tick.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-tick.C:
			if err := h.poll(ctx); err != nil && ctx.Err() == nil {
				h.Log.Error(ctx, "[SolidCable] polling failed: %v", err)
			}
		}
	}
}

func (h *Hub) poll(ctx context.Context) error {
	h.mu.Lock()
	last := h.last
	args := []any{last}
	for s := range h.subscribers {
		args = append(args, streamHash(s.stream))
	}
	h.mu.Unlock()
	if len(args) == 1 {
		return nil
	}
	rows, err := h.DB.QueryContext(ctx, "SELECT id, channel, payload FROM solid_cable_messages WHERE id > ? AND channel_hash IN (?"+strings.Repeat(", ?", len(args)-2)+") ORDER BY id", args...)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var id int64
		var stream string
		var payload []byte
		if err := rows.Scan(&id, &stream, &payload); err != nil {
			return err
		}
		h.mu.Lock()
		h.last = max(h.last, id)
		for s := range h.subscribers {
			if s.stream == stream && id > s.since {
				s.deliver(payload)
			}
		}
		h.mu.Unlock()
	}
	return rows.Err()
}
