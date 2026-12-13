package historian

import (
	"context"
	"sync"
	"time"
)

const schemaMemoLimit = 8192
const schemaMemoLifetime = 90 * time.Second

type schemaMemoKey struct {
	path string
	kind int
}

type schemaCheck struct {
	done chan struct{}
	err  error
	drop bool
}

// Cache only successful remote confirmations. A memo is owned by one
// historian store/endpoint and is never shared across store replacement.
type schemaMemo struct {
	mu      sync.Mutex
	expires map[schemaMemoKey]time.Time
	active  map[schemaMemoKey]*schemaCheck
	now     func() time.Time
	window  time.Duration
	limit   int
}

func (m *schemaMemo) time() time.Time {
	if m.now != nil {
		return m.now()
	}
	return time.Now()
}

func (m *schemaMemo) confirm(ctx context.Context, key schemaMemoKey, check func() error) (bool, error) {
	if err := ctx.Err(); err != nil {
		return false, err
	}
	m.mu.Lock()
	if expires, exists := m.expires[key]; exists {
		if m.time().Before(expires) {
			m.mu.Unlock()
			return true, nil
		}
		delete(m.expires, key)
	}
	if current := m.active[key]; current != nil {
		m.mu.Unlock()
		select {
		case <-ctx.Done():
			return false, ctx.Err()
		case <-current.done:
			if err := ctx.Err(); err != nil {
				return false, err
			}
			return current.err == nil, current.err
		}
	}
	if m.active == nil {
		m.active = make(map[schemaMemoKey]*schemaCheck)
	}
	current := &schemaCheck{done: make(chan struct{})}
	m.active[key] = current
	m.mu.Unlock()

	err := check()

	m.mu.Lock()
	current.err = err
	if err == nil && !current.drop {
		m.remember(key, m.time())
	}
	delete(m.active, key)
	close(current.done)
	m.mu.Unlock()
	return false, err
}

// Caller holds the mutex. Expired confirmations don't displace valid ones.
func (m *schemaMemo) remember(key schemaMemoKey, now time.Time) {
	limit, window := m.limit, m.window
	if limit <= 0 {
		limit = schemaMemoLimit
	}
	if window <= 0 {
		window = schemaMemoLifetime
	}
	if m.expires == nil {
		m.expires = make(map[schemaMemoKey]time.Time)
	}
	if len(m.expires) >= limit {
		var oldest schemaMemoKey
		var oldestTime time.Time
		for candidate, expiry := range m.expires {
			if !now.Before(expiry) {
				delete(m.expires, candidate)
			} else if oldestTime.IsZero() || expiry.Before(oldestTime) {
				oldest, oldestTime = candidate, expiry
			}
		}
		if len(m.expires) >= limit {
			delete(m.expires, oldest)
		}
	}
	m.expires[key] = now.Add(window)
}

func (m *schemaMemo) invalidate(key schemaMemoKey) {
	m.mu.Lock()
	delete(m.expires, key)
	if current := m.active[key]; current != nil {
		current.drop = true
	}
	m.mu.Unlock()
}
