package alarm

import (
	"context"
	"errors"
	"sync"
	"sync/atomic"
	"time"
)

// ResetPending breaks continuity without clearing active alarms or changing
// their activation/acknowledgement events. Use it after a restart or an
// observable input gap before evaluating a subsequent sample.
func (s Store) ResetPending(ctx context.Context) error {
	_, err := s.DB.ExecContext(ctx, `UPDATE alarm_rules SET phase='normal',phase_since_ns=NULL,
  state_revision=state_revision+1 WHERE phase='pending'`)
	return err
}

type ObservationSink interface {
	ObservePoint(context.Context, PointObservation) ([]Event, error)
	ResetPending(context.Context) error
}

type dispatchEntry struct {
	admitted time.Time
	sample   PointObservation
	link     *EndpointLinkObservation
	reset    bool
}

// Dispatcher serializes bounded, immutable alarm inputs. Offer never performs
// I/O. An overflow drops the newest input and marks the next admitted input as
// preceded by a gap. One owner runs Run and stops it with its service context.
type Dispatcher struct {
	durations dispatchDurations
	mu        sync.Mutex
	afterLoss bool
	queue     chan dispatchEntry
	sink      ObservationSink
	dropped   atomic.Uint64
	errors    atomic.Uint64
	started   atomic.Bool
}

type DispatchStats struct {
	Capacity               int
	Timing                 DispatchTiming
	Queued                 int
	Dropped, WriteFailures uint64
}

func NewDispatcher(sink ObservationSink, capacity int) (*Dispatcher, error) {
	if sink == nil || capacity < 1 || capacity > 65536 {
		return nil, ErrAlarmInput
	}
	return &Dispatcher{queue: make(chan dispatchEntry, capacity), sink: sink}, nil
}

func (d *Dispatcher) Offer(sample PointObservation) bool {
	if !persistentID.MatchString(sample.PointID) || !validObservationTime(sample.At) {
		return false
	}
	switch sample.Value.(type) {
	case bool, int32, float32, float64:
	default:
		sample.Value = nil
	}
	return d.offer(dispatchEntry{sample: sample})
}

type endpointLinkSink interface {
	ObserveEndpointLink(context.Context, EndpointLinkObservation) ([]Event, error)
}

func (d *Dispatcher) OfferEndpointLink(link EndpointLinkObservation) bool {
	if _, ok := d.sink.(endpointLinkSink); !ok || !link.Protocol.valid() || !persistentID.MatchString(link.ConnectionID) || !validObservationTime(link.At) {
		return false
	}
	return d.offer(dispatchEntry{link: &link})
}

func (d *Dispatcher) offer(entry dispatchEntry) bool {
	d.mu.Lock()
	defer d.mu.Unlock()
	entry.reset = d.afterLoss
	entry.admitted = time.Now()
	select {
	case d.queue <- entry:
		d.afterLoss = false
		return true
	default:
		d.afterLoss = true
		d.dropped.Add(1)
		return false
	}
}

func (d *Dispatcher) Stats() DispatchStats {
	return DispatchStats{Capacity: cap(d.queue), Timing: d.durations.snapshot(), Queued: len(d.queue), Dropped: d.dropped.Load(), WriteFailures: d.errors.Load()}
}

func (d *Dispatcher) Run(ctx context.Context) error {
	if !d.started.CompareAndSwap(false, true) {
		return errors.New("alarm dispatcher already started")
	}
	if err := d.persist(ctx, d.sink.ResetPending); err != nil {
		return err
	}
	for {
		if err := ctx.Err(); err != nil {
			return err
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case entry := <-d.queue:
			started := time.Now()
			if entry.reset {
				if err := d.persist(ctx, d.sink.ResetPending); err != nil {
					return err
				}
			}
			if err := d.persist(ctx, func(ctx context.Context) error {
				if entry.link != nil {
					_, err := d.sink.(endpointLinkSink).ObserveEndpointLink(ctx, *entry.link)
					return err
				}
				_, err := d.sink.ObservePoint(ctx, entry.sample)
				return err
			}); err != nil {
				return err
			}
			d.durations.add(started.Sub(entry.admitted), time.Since(started))
		}
	}
}

func (d *Dispatcher) persist(ctx context.Context, operation func(context.Context) error) error {
	retry := 100 * time.Millisecond
	for {
		if err := ctx.Err(); err != nil {
			return err
		}
		opCtx, cancel := context.WithTimeout(ctx, 2*time.Second)
		err := operation(opCtx)
		cancel()
		if err == nil {
			return nil
		}
		d.errors.Add(1)
		timer := time.NewTimer(retry)
		select {
		case <-ctx.Done():
			timer.Stop()
			return ctx.Err()
		case <-timer.C:
			// Limit repeated failed writes while keeping the first retry fast.
			retry = min(2*retry, 400*time.Millisecond)
		}
	}
}
