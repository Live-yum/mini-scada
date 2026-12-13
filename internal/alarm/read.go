package alarm

import (
	"context"
	"database/sql"
	"time"
)

const MaxEventPage = 100

type EventPage struct {
	Items             []Event
	NextAfterSequence int64
}

// ListEvents returns a rule-scoped keyset page in ascending ledger order.
// A kind filter does not renumber or otherwise modify persistent sequences.
// The caller controls access to this read-side only view.
func (s Store) ListEvents(ctx context.Context, ruleID string, kind EventKind, after int64, limit int) (EventPage, error) {
	if !persistentID.MatchString(ruleID) || after < 0 || limit < 1 || limit > MaxEventPage {
		return EventPage{}, ErrAlarmInput
	}
	switch kind {
	case "", EventActivated, EventRecovered, EventAcknowledged:
	default:
		return EventPage{}, ErrAlarmInput
	}
	query := `SELECT sequence,kind,occurred_ns,activation_sequence,actor FROM alarm_events
		WHERE rule_id=? AND sequence>?`
	args := []any{ruleID, after}
	if kind != "" {
		query += ` AND kind=?`
		args = append(args, kind)
	}
	query += ` ORDER BY sequence LIMIT ?`
	args = append(args, limit+1)
	rows, err := s.DB.QueryContext(ctx, query, args...)
	if err != nil {
		return EventPage{}, err
	}
	defer rows.Close()
	out := EventPage{Items: make([]Event, 0, limit)}
	for rows.Next() {
		var e Event
		var at int64
		var activation sql.NullInt64
		var actor sql.NullString
		if err := rows.Scan(&e.Sequence, &e.Kind, &at, &activation, &actor); err != nil {
			return EventPage{}, err
		}
		if len(out.Items) == limit {
			out.NextAfterSequence = out.Items[len(out.Items)-1].Sequence
			break
		}
		e.RuleID, e.At, e.ActivationSequence, e.Actor = ruleID, time.Unix(0, at).UTC(), activation.Int64, actor.String
		out.Items = append(out.Items, e)
	}
	if err := rows.Err(); err != nil {
		return EventPage{}, err
	}
	return out, nil
}
