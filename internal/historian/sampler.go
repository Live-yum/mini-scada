package historian

import (
	"context"
	"encoding/json"
	"errors"
	"math"
	"math/big"
	"reflect"
	"strings"
	"sync"
	"time"
)

type Policy struct {
	Mode         string
	IntervalMS   int64
	Deadband     float64
	MaxSilenceMS int64
}
type lastSample struct {
	sample     Sample
	acceptedMS int64
}

// Sampler applies history policy independently of the live value cache. A failed
// enqueue does not advance the sampling state.
type Sampler struct {
	Queue Queue
	mu    sync.Mutex
	last  map[string]lastSample
}

func validateSample(sample Sample, p Policy) error {
	if p.Mode == "off" {
		return nil
	}
	if p.Mode != "all" && p.Mode != "interval" && p.Mode != "change" {
		return errors.New("invalid history mode")
	}
	if p.IntervalMS <= 0 || p.Deadband < 0 || math.IsNaN(p.Deadband) || math.IsInf(p.Deadband, 0) || p.MaxSilenceMS < 0 {
		return errors.New("invalid history policy")
	}
	if _, err := path(sample.PointID); err != nil {
		return err
	}
	if _, err := dataType(sample.Type); err != nil {
		return err
	}
	if _, err := quality(sample.Quality); err != nil {
		return err
	}
	if sample.ReceivedMS <= 0 || sample.TimeMS <= 0 || sample.SourceKind < 0 || sample.SourceKind > 1 {
		return errors.New("invalid sample timestamp or source")
	}
	// Good samples always carry the reading; uncertain samples may carry it or
	// not (the source status decides). bad/stale/unknown must never carry a value:
	// the live cache clears it, so an archived bad sample with a value would let
	// history expose a reading that the live path already discarded.
	switch sample.Quality {
	case "good":
		if sample.Value == nil {
			return errors.New("good sample requires a value")
		}
	case "uncertain":
	default:
		if sample.Value != nil {
			return errors.New(sample.Quality + " sample must not carry a value")
		}
	}
	if _, err := typed(sample.Value, sample.Type); err != nil {
		return err
	}
	return nil
}

func (s *Sampler) Accept(ctx context.Context, sample Sample, p Policy) (bool, error) {
	results, err := s.AcceptBatch(ctx, []SampleRequest{{Sample: sample, Policy: p}})
	if err != nil {
		return false, err
	}
	return results[0].Accepted, results[0].Err
}

type SampleRequest struct {
	Sample Sample
	Policy Policy
}
type SampleResult struct {
	Accepted bool
	Err      error
}

// Bind no more than 192 parameters even for a 1,000-sample batch. Slice
// one fixed template to the actual group size, never interpolate data.
const (
	insertGroup = 32
	insertCols  = 6
	insertHead  = "INSERT INTO history_outbox(point_id,time_ms,received_ms,sample_json,bytes,created_ms) VALUES"
	insertRow   = "(?,?,?,?,?,?),"
)

var insertTemplate = insertHead + strings.Repeat(insertRow, insertGroup)

// AcceptBatch updates history policy state only after the SQLite transaction
// commits. Capacity rejections are counted but do not advance point state.
func (s *Sampler) AcceptBatch(ctx context.Context, requests []SampleRequest) ([]SampleResult, error) {
	results := make([]SampleResult, len(requests))
	if len(requests) == 0 {
		return results, nil
	}
	if len(requests) > 1000 {
		return nil, errors.New("history batch too large")
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.last == nil {
		s.last = make(map[string]lastSample)
	}
	tx, err := s.Queue.DB.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	count, size, err := queueStats(ctx, tx)
	if err != nil {
		return nil, err
	}
	var args []any
	flush := func() error {
		n := len(args) / insertCols
		if n == 0 {
			return nil
		}
		query := insertTemplate[:len(insertHead)+len(insertRow)*n-1]
		result, err := tx.ExecContext(ctx, query, args...)
		if err != nil {
			return err
		}
		count, err := result.RowsAffected()
		if err != nil {
			return err
		}
		if count != int64(n) {
			return errors.New("history outbox insert count mismatch")
		}
		args = args[:0]
		return nil
	}
	staged := map[string]lastSample{}
	var inserted, insertedBytes, dropped int64
	stamp := time.Now().UTC().UnixMilli()
	for i, request := range requests {
		sample, p := request.Sample, request.Policy
		if err := validateSample(sample, p); err != nil {
			results[i].Err = err
			continue
		}
		if p.Mode == "off" {
			continue
		}
		prev, found := staged[sample.PointID]
		if !found {
			prev, found = s.last[sample.PointID]
		}
		accept := !found || prev.sample.Quality != sample.Quality
		if found && !accept {
			switch p.Mode {
			case "all":
				accept = true
			case "interval":
				accept = sample.ReceivedMS-prev.acceptedMS >= p.IntervalMS
			case "change":
				accept = prev.sample.Type != sample.Type || changed(prev.sample.Value, sample.Value, sample.Type, p.Deadband) || (p.MaxSilenceMS > 0 && sample.ReceivedMS-prev.acceptedMS >= p.MaxSilenceMS)
			}
		}
		if !accept {
			continue
		}
		b, e := json.Marshal(sample)
		if e != nil {
			results[i].Err = e
			continue
		}
		if s.Queue.MaxRows <= 0 || s.Queue.MaxBytes <= 0 || count+inserted >= s.Queue.MaxRows || size+insertedBytes+int64(len(b)) > s.Queue.MaxBytes {
			results[i].Err = ErrFull
			dropped++
			continue
		}
		// Most batches filtered down to one sample should not pay for
		// 32 rows of interface values. Grow once on the second acceptance.
		if args == nil {
			args = make([]any, 0, insertCols)
		} else if len(args) == cap(args) {
			expanded := make([]any, len(args), insertCols*min(len(requests), insertGroup))
			copy(expanded, args)
			args = expanded
		}
		args = append(args, sample.PointID, sample.TimeMS, sample.ReceivedMS, string(b), len(b), stamp)
		if len(args) == insertCols*insertGroup {
			if err := flush(); err != nil {
				return nil, err
			}
		}
		inserted++
		insertedBytes += int64(len(b))
		staged[sample.PointID] = lastSample{sample: sample, acceptedMS: sample.ReceivedMS}
		results[i].Accepted = true
	}
	if err := flush(); err != nil {
		return nil, err
	}
	if inserted > 0 {
		if _, err = tx.ExecContext(ctx, `UPDATE history_stats SET value=value+CASE key WHEN 'queue_rows' THEN ? ELSE ? END,updated_ms=? WHERE key IN ('queue_rows','queue_bytes')`, inserted, insertedBytes, stamp); err != nil {
			return nil, err
		}
	}
	if dropped > 0 {
		if _, err = tx.ExecContext(ctx, `INSERT INTO history_stats(key,value,updated_ms) VALUES('dropped_full',?,?) ON CONFLICT(key) DO UPDATE SET value=value+excluded.value,updated_ms=excluded.updated_ms`, dropped, stamp); err != nil {
			return nil, err
		}
	}
	if err = tx.Commit(); err != nil {
		return nil, err
	}
	for id, value := range staged {
		s.last[id] = value
	}
	return results, nil
}

// changed implements the archive threshold: the value must differ and the
// absolute difference must be >= deadband (not merely >). Booleans and text
// only require inequality. The deadband never applies to the live cache.
func changed(a, b any, typ string, deadband float64) bool {
	if a == nil || b == nil {
		return (a == nil) != (b == nil)
	}
	if typ == "int64" {
		// API int64 values are decimal strings. Compare integer differences as
		// rationals so values beyond 2^53 and MinInt64 stay exact, including
		// differences larger than MaxInt64. The deadband is the exact float64
		// configured by the caller.
		as, aok := a.(string)
		bs, bok := b.(string)
		if !aok || !bok {
			return !reflect.DeepEqual(a, b)
		}
		ai, aok := new(big.Int).SetString(as, 10)
		bi, bok := new(big.Int).SetString(bs, 10)
		if !aok || !bok {
			return !reflect.DeepEqual(a, b)
		}
		if ai.Cmp(bi) == 0 {
			return false
		}
		diff := new(big.Int).Sub(ai, bi)
		diff.Abs(diff)
		return new(big.Rat).SetInt(diff).Cmp(new(big.Rat).SetFloat64(deadband)) >= 0
	}
	av, aok := numeric(a)
	bv, bok := numeric(b)
	if aok && bok {
		if av == bv {
			return false
		}
		return math.Abs(av-bv) >= deadband
	}
	return !reflect.DeepEqual(a, b)
}
func numeric(v any) (float64, bool) {
	switch x := v.(type) {
	case float64:
		return x, true
	case float32:
		return float64(x), true
	case int32:
		return float64(x), true
	case int64:
		return float64(x), true
	}
	return 0, false
}
