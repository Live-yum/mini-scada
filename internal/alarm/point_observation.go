package alarm

import (
	"context"
	"database/sql"
	"errors"
	"strings"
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
	// Both point and link eligibility reads already joined non-archived
	// points. No writes intervene in this transaction. For one match, avoid
	// a second join and the setup of an IN query. Direct observations and
	// acknowledgements do not have this precondition: keep their join.
	var one [1]storedState
	var states []storedState
	if len(ids) == 1 {
		var raw storedStateRow
		dest := raw.columns(nil)
		row := tx.QueryRowContext(ctx, `SELECT `+storedStateColumns+` FROM alarm_rules r WHERE r.id=?`, ids[0])
		one[0], err = raw.decode(row.Scan(dest[:len(dest)-1]...))
		states = one[:]
	} else {
		states, err = readMatchedStates(ctx, tx, ids)
	}
	if err != nil {
		return nil, err
	}
	var events []Event
	for i, id := range ids {
		event, changed, err := applyObservation(ctx, tx, id, states[i], sample)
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

// ids is the sorted, bounded (64 point or 128 link) result of the preceding
// eligibility query. Both reads use the same SQLite transaction. Never reuse
// a snapshot after an acknowledgement, a new sample or a failed commit.
func readMatchedStates(ctx context.Context, tx *sql.Tx, ids []string) ([]storedState, error) {
	args := make([]any, len(ids))
	for i, id := range ids {
		args[i] = id
	}
	marks := strings.Repeat("?,", len(ids)-1) + "?"
	rows, err := tx.QueryContext(ctx, `SELECT `+storedStateColumns+`,r.id FROM alarm_rules r WHERE r.id IN (`+marks+`) ORDER BY r.id`, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	states := make([]storedState, len(ids))
	i := 0
	for rows.Next() {
		var id string
		var raw storedStateRow
		dest := raw.columns(&id)
		state, err := raw.decode(rows.Scan(dest[:]...))
		if err != nil {
			return nil, err
		}
		if i >= len(ids) || id != ids[i] {
			return nil, ErrAlarmConflict
		}
		states[i] = state
		i++
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	if err := rows.Close(); err != nil {
		return nil, err
	}
	if i != len(ids) {
		return nil, ErrAlarmConflict
	}
	return states, nil
}
