package alarm

import (
	"context"
	"errors"
	"time"
)

const maxPointRules = 64

var ErrTooManyPointRules = errors.New("too many alarm rules to observe atomically for this point")

// PointObservation is the sanitized read-only value accepted by the acquisition
// pipeline. At is its receive time, not the untrusted device wall clock.
type PointObservation struct {
	PointID          string
	At               time.Time
	Quality          string
	Value            any
	FreshnessExpired bool
}

func pointSample(p PointObservation) Sample {
	s := Sample{At: p.At.UTC(), Quality: p.Quality, FreshnessExpired: p.FreshnessExpired}
	if p.Quality != "good" {
		return s
	}
	var n float64
	switch v := p.Value.(type) {
	case bool:
		s.Boolean = &v
		return s
	case int32:
		n = float64(v)
	case float32:
		n = float64(v)
	case float64:
		n = v
	default:
		return s // Missing, string, and lossy int64 cannot be a good threshold value.
	}
	if finite(n) {
		s.Number = &n
	}
	return s
}

// ObservePoint advances every eligible definition for one accepted sample in
// one transaction. A retry after an uncertain commit is idempotent by receive
// time. A failed write neither consumes the sample nor partially advances rules.
// This is a persistence boundary, not a collector subscription or a poller.
func (s Store) ObservePoint(ctx context.Context, p PointObservation) ([]Event, error) {
	if !persistentID.MatchString(p.PointID) || !validObservationTime(p.At) {
		return nil, ErrAlarmInput
	}
	return s.observeMatching(ctx, pointSample(p), maxPointRules, `SELECT r.id FROM alarm_rules r JOIN points p ON p.id=r.point_id
  WHERE p.id=? AND p.archived=0 AND r.endpoint_link='' AND r.enabled=1 AND r.effective_from_ns<=? AND (r.signal='stale' OR (r.comparator='boolean' AND p.type='bool') OR
  (r.comparator<>'boolean' AND p.type IN ('int32','float32','float64'))) ORDER BY r.id LIMIT ?`, p.PointID, p.At.UnixNano(), maxPointRules+1)
}

func (s Store) observeMatching(ctx context.Context, sample Sample, limit int, query string, args ...any) ([]Event, error) {
	tx, err := s.DB.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	rows, err := tx.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	var ids []string
	for rows.Next() {
		var id string
		if err = rows.Scan(&id); err != nil {
			rows.Close()
			return nil, err
		}
		ids = append(ids, id)
	}
	if err = rows.Err(); err != nil {
		rows.Close()
		return nil, err
	}
	if err = rows.Close(); err != nil {
		return nil, err
	}
	if len(ids) > limit {
		return nil, ErrTooManyPointRules
	}
	if len(ids) == 0 {
		return nil, nil
	}
	var events []Event
	for _, id := range ids {
		event, changed, err := observeTx(ctx, tx, id, sample)
		if err != nil {
			return nil, err
		}
		if changed {
			events = append(events, event)
		}
	}
	if err := tx.Commit(); err != nil {
		return nil, err
	}
	return events, nil
}
