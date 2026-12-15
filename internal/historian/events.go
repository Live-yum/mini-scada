package historian

import (
	"context"
	"database/sql"
	"errors"
	"sync/atomic"
	"time"
)

// Event.Sequence must strictly increase per point within a connection generation.
type Event struct {
	ConnectionID         string
	Generation, Sequence uint64
	Sample               Sample
}
type EventAcceptor interface {
	Accept(context.Context, Sample, Policy) (bool, error)
}
type batchEventAcceptor interface {
	AcceptBatch(context.Context, []SampleRequest) ([]SampleResult, error)
}
type eventConnection struct {
	generation uint64
	points     map[string]Policy
}
type eventSnapshot struct{ connections map[string]eventConnection }
type eventItem struct {
	enqueued time.Duration
	event    Event
	barrier  chan struct{}
}
type eventSequence struct{ generation, sequence uint64 }

// EventHub decouples producers from SQLite with a bounded queue. Publish never
// waits for storage. A successful Publish acknowledges memory only, not durable
// storage. Overflow and crashes can lose events; callers must monitor counters.
type EventHub struct {
	timing             eventTiming
	acceptor           EventAcceptor
	db                 *sql.DB
	queue              chan eventItem
	gate               chan struct{}
	snapshot           atomic.Pointer[eventSnapshot]
	overflow           atomic.Uint64
	reordered          atomic.Uint64
	stale              atomic.Uint64
	writeFailed        atomic.Uint64
	pendingOverflow    atomic.Uint64
	pendingReordered   atomic.Uint64
	pendingStale       atomic.Uint64
	pendingWriteFailed atomic.Uint64
	onError            func(error)
}
type EventStats struct {
	Overflow, Reordered, Stale, WriteFailed uint64
	Queued, Capacity                        int
}

func NewEventHub(acceptor EventAcceptor, db *sql.DB, capacity int, onError func(error)) (*EventHub, error) {
	if acceptor == nil || db == nil || capacity < 1 || capacity > 1000000 {
		return nil, errors.New("invalid event hub configuration")
	}
	h := &EventHub{acceptor: acceptor, db: db, queue: make(chan eventItem, capacity), gate: make(chan struct{}, 1), onError: onError}
	h.gate <- struct{}{}
	h.snapshot.Store(&eventSnapshot{connections: map[string]eventConnection{}})
	return h, nil
}

// Install synchronously switches generation and policies. After it returns, no
// older-generation sample can subsequently be accepted by the sampler.
func (h *EventHub) Install(connection string, generation uint64, points map[string]Policy) error {
	return h.InstallContext(context.Background(), connection, generation, points)
}
func (h *EventHub) InstallContext(ctx context.Context, connection string, generation uint64, points map[string]Policy) error {
	if connection == "" || generation == 0 {
		return errors.New("invalid connection generation")
	}
	select {
	case <-h.gate:
	case <-ctx.Done():
		return ctx.Err()
	}
	defer func() { h.gate <- struct{}{} }()
	old := h.snapshot.Load()
	if v, ok := old.connections[connection]; ok && generation <= v.generation {
		return errors.New("generation must increase")
	}
	next := &eventSnapshot{connections: make(map[string]eventConnection, len(old.connections)+1)}
	for id, v := range old.connections {
		next.connections[id] = v
	}
	copied := make(map[string]Policy, len(points))
	for id, p := range points {
		copied[id] = p
	}
	next.connections[connection] = eventConnection{generation: generation, points: copied}
	h.snapshot.Store(next)
	return nil
}

// Publish is non-blocking; false signals overflow or an invalid/stale event.
func (h *EventHub) dropStale() { h.stale.Add(1); h.pendingStale.Add(1) }
func (h *EventHub) Publish(e Event) bool {
	s := h.snapshot.Load()
	c, ok := s.connections[e.ConnectionID]
	if !ok || c.generation != e.Generation || e.Sequence == 0 {
		h.dropStale()
		return false
	}
	if _, ok = c.points[e.Sample.PointID]; !ok {
		h.dropStale()
		return false
	}
	select {
	case h.queue <- eventItem{event: e, enqueued: time.Since(eventEpoch)}:
		return true
	default:
		h.overflow.Add(1)
		h.pendingOverflow.Add(1)
		return false
	}
}
func (h *EventHub) Stats() EventStats {
	return EventStats{Overflow: h.overflow.Load(), Reordered: h.reordered.Load(), Stale: h.stale.Load(), WriteFailed: h.writeFailed.Load(), Queued: len(h.queue), Capacity: cap(h.queue)}
}

// Barrier waits until all successfully enqueued earlier events have been
// processed. Stop and join producers first if it is used during a transition.
func (h *EventHub) Barrier(ctx context.Context) error {
	ack := make(chan struct{})
	select {
	case h.queue <- eventItem{barrier: ack}:
	case <-ctx.Done():
		return ctx.Err()
	}
	select {
	case <-ack:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}
func (h *EventHub) processBatch(ctx context.Context, items []eventItem, seqs map[string]eventSequence) {
	dequeued := time.Since(eventEpoch)
	select {
	case <-h.gate:
	case <-ctx.Done():
		h.writeFailed.Add(uint64(len(items)))
		h.pendingWriteFailed.Add(uint64(len(items)))
		return
	}
	requests := make([]SampleRequest, 0, len(items))
	for _, item := range items {
		e := item.event
		v, ok := h.snapshot.Load().connections[e.ConnectionID]
		if !ok || v.generation != e.Generation {
			h.dropStale()
			continue
		}
		policy, ok := v.points[e.Sample.PointID]
		if !ok {
			h.dropStale()
			continue
		}
		key := e.ConnectionID + "\x00" + e.Sample.PointID
		previous := seqs[key]
		if previous.generation == e.Generation && e.Sequence <= previous.sequence {
			h.reordered.Add(1)
			h.pendingReordered.Add(1)
			continue
		}
		seqs[key] = eventSequence{generation: e.Generation, sequence: e.Sequence}
		requests = append(requests, SampleRequest{Sample: e.Sample, Policy: policy})
	}
	var firstErr error
	var failed uint64
	started := time.Now()
	if batch, ok := h.acceptor.(batchEventAcceptor); ok && len(requests) > 0 {
		results, err := batch.AcceptBatch(ctx, requests)
		if err != nil {
			firstErr = err
			failed = uint64(len(requests))
		} else if len(results) != len(requests) {
			firstErr = errors.New("invalid history batch result")
			failed = uint64(len(requests))
		} else {
			for _, result := range results {
				if result.Err != nil {
					failed++
					if firstErr == nil {
						firstErr = result.Err
					}
				}
			}
		}
	} else {
		for _, request := range requests {
			if _, err := h.acceptor.Accept(ctx, request.Sample, request.Policy); err != nil {
				failed++
				if firstErr == nil {
					firstErr = err
				}
			}
		}
	}
	elapsed := time.Since(started)
	h.gate <- struct{}{}
	h.timing.record(items, dequeued, len(requests) > 0, elapsed)
	if failed > 0 {
		h.writeFailed.Add(failed)
		h.pendingWriteFailed.Add(failed)
		if h.onError != nil {
			h.onError(firstErr)
		}
	}
}

// FlushMetrics accumulates dropped counts durably. On a database failure they
// remain in memory for retry; process crashes can lose unflushed counts.
func (h *EventHub) FlushMetrics(ctx context.Context) error {
	metrics := []struct {
		key     string
		pending *atomic.Uint64
	}{{"event_queue_overflow", &h.pendingOverflow}, {"event_reordered", &h.pendingReordered}, {"event_stale", &h.pendingStale}, {"event_write_failed", &h.pendingWriteFailed}}
	for _, m := range metrics {
		n := m.pending.Swap(0)
		if n == 0 {
			continue
		}
		_, e := h.db.ExecContext(ctx, `INSERT INTO history_stats(key,value,updated_ms) VALUES(?,?,?) ON CONFLICT(key) DO UPDATE SET value=value+excluded.value,updated_ms=excluded.updated_ms`, m.key, n, time.Now().UnixMilli())
		if e != nil {
			m.pending.Add(n)
			return e
		}
	}
	return nil
}

// Run is a single consumer. Before cancellation, stop producers and call
// Barrier to drain accepted events; otherwise remaining memory events are lost.
func (h *EventHub) Run(ctx context.Context) error {
	timer := time.NewTicker(time.Second)
	defer timer.Stop()
	seqs := map[string]eventSequence{}
	// This single consumer owns the scratch. processBatch copies requests;
	// no acceptor receives a view into these queue items.
	var batch []eventItem
	for {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case item := <-h.queue:
			if item.barrier != nil {
				close(item.barrier)
				continue
			}
			batch = append(batch[:0], item)
			var barrier chan struct{}
		collect:
			for len(batch) < 256 {
				select {
				case next := <-h.queue:
					if next.barrier != nil {
						barrier = next.barrier
						break collect
					}
					batch = append(batch, next)
				default:
					break collect
				}
			}
			h.processBatch(ctx, batch, seqs)
			clear(batch) // release references before a potentially long idle wait
			if barrier != nil {
				close(barrier)
			}
		case <-timer.C:
			if e := h.FlushMetrics(ctx); e != nil && h.onError != nil {
				h.onError(e)
			}
		}
	}
}
