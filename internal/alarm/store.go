package alarm

import (
	"context"
	"database/sql"
	"errors"
	"math"
	"regexp"
	"strings"
	"time"
)

var (
	ErrRuleUnavailable = errors.New("alarm rule already exists or references an unavailable or incompatible point")
	ErrAlarmConflict   = errors.New("alarm state conflict; retry from the persisted state")
	ErrAlarmInput      = errors.New("invalid alarm store input")
	ErrActivationGone  = errors.New("alarm activation does not exist")
)

var persistentID = regexp.MustCompile(`^[0-9a-f]{32}$`)

// Store persists read-only alarm state. Rule conditions and history retain their
// immutable identities; configuration may enable or disable future evaluation.
type Store struct{ DB *sql.DB }

type EventKind string

const (
	EventActivated    EventKind = "activated"
	EventRecovered    EventKind = "recovered"
	EventAcknowledged EventKind = "acknowledged"
)

// Event is one durable ledger entry. ActivationSequence is zero for an
// activation and otherwise identifies the exact occurrence being referenced.
type Event struct {
	RuleID             string
	Sequence           int64
	Kind               EventKind
	At                 time.Time
	ActivationSequence int64
	Actor              string
}

// CreateRule registers a validated, immutable rule. Int64 is intentionally not
// accepted for numeric rules until the future ingestion path has a bounded
// lossless conversion policy.
func (s Store) CreateRule(ctx context.Context, id, pointID string, config Config) error {
	return s.createRule(ctx, id, pointID, config, 0, SeverityWarning)
}

// CreateRuleAt prevents a newly defined rule from applying to older backlog.
func (s Store) CreateRuleAt(ctx context.Context, id, pointID string, config Config, at time.Time) error {
	return s.CreateRuleWithSeverityAt(ctx, id, pointID, config, at, SeverityWarning)
}
func (s Store) CreateRuleWithSeverityAt(ctx context.Context, id, pointID string, config Config, at time.Time, severity Severity) error {
	if !validObservationTime(at) || at.UnixNano() <= 0 {
		return ErrAlarmInput
	}
	return s.createRule(ctx, id, pointID, config, at.UnixNano(), severity)
}
func (s Store) createRule(ctx context.Context, id, pointID string, config Config, effectiveFrom int64, severity Severity) error {
	severity, valid := severity.Normalized()
	if !valid {
		return ErrAlarmInput
	}
	if !persistentID.MatchString(id) || !persistentID.MatchString(pointID) {
		return ErrAlarmInput
	}
	if _, err := NewRule(config); err != nil {
		return err
	}
	signal, comparator := "", config.Comparator
	endpoint := comparator.EndpointProtocol()
	link := endpoint != ""
	if link {
		comparator = Boolean
	}
	if comparator == Stale {
		signal, comparator = string(Stale), Boolean
	}
	res, err := s.DB.ExecContext(ctx, `INSERT INTO alarm_rules(id,point_id,comparator,threshold,deadband,target,duration_ns,max_gap_ns,effective_from_ns,signal,mqtt_link,severity,endpoint_link)
		SELECT ?,id,?,?,?,?,?,?,?,?,?,?,? FROM points WHERE id=? AND archived=0
		AND (? OR ?<>'' OR (?='boolean' AND type='bool') OR (?<>'boolean' AND type IN ('int32','float32','float64')))
        AND (SELECT count(*) FROM alarm_rules r WHERE r.point_id=points.id) < ?
        AND (NOT ? OR (
         enabled=1 AND EXISTS(SELECT 1 FROM connections c WHERE c.id=points.connection_id AND c.protocol=?)
         AND (SELECT count(*) FROM alarm_rules r JOIN points p ON p.id=r.point_id WHERE p.connection_id=points.connection_id AND r.endpoint_link=?) < ?
        ))
		ON CONFLICT(id) DO NOTHING`, id, comparator, config.Threshold, config.Deadband, config.Target, int64(config.Duration), int64(config.MaxGap), effectiveFrom, signal, endpoint == EndpointMQTT, severity, endpoint, pointID, link, signal, comparator, comparator, maxPointRules, link, endpoint, endpoint, maxEndpointLinkRules)
	if err != nil {
		return err
	}
	n, err := res.RowsAffected()
	if err != nil {
		return err
	}
	if n != 1 {
		return ErrRuleUnavailable
	}
	return nil
}

type storedState struct {
	enabled       bool
	effectiveFrom int64
	rule          Rule
	state         State
	active        int64
	eventSeq      int64
	revision      int64
}

// Keep direct observations and ordered point/link fan-out on one projection.
// Decoding a row requires no new statement while a SQLite cursor is open.
const storedStateColumns = `CASE WHEN r.endpoint_link<>'' THEN r.endpoint_link || '_link' WHEN r.signal='' THEN r.comparator ELSE r.signal END,r.threshold,r.deadband,r.target,r.duration_ns,r.max_gap_ns,r.phase,r.phase_since_ns,
		r.last_observed_ns,r.active_sequence,r.event_sequence,r.state_revision,r.enabled,r.effective_from_ns`

// Decoding uses concrete sql.Row/sql.Rows at the call site so a single
// watched rule does not need an interface call or an extra variadic allocation.
type storedStateRow struct {
	out                 storedState
	config              Config
	since, last, active sql.NullInt64
}

// The ordered multi-row query additionally selects the ID as its last column.
func (r *storedStateRow) columns(id *string) [15]any {
	return [15]any{&r.config.Comparator, &r.config.Threshold, &r.config.Deadband, &r.config.Target, &r.config.Duration, &r.config.MaxGap,
		&r.out.state.Phase, &r.since, &r.last, &r.active, &r.out.eventSeq, &r.out.revision, &r.out.enabled, &r.out.effectiveFrom, id}
}

func readStoredState(ctx context.Context, tx *sql.Tx, id string, allowArchived bool) (storedState, error) {
	row := tx.QueryRowContext(ctx, `SELECT `+storedStateColumns+` FROM alarm_rules r JOIN points p ON p.id=r.point_id WHERE r.id=? AND (? OR p.archived=0)`, id, allowArchived)
	var raw storedStateRow
	dest := raw.columns(nil)
	return raw.decode(row.Scan(dest[:len(dest)-1]...))
}

func (r *storedStateRow) decode(err error) (storedState, error) {
	if err != nil {
		return storedState{}, err
	}
	r.out.rule, err = NewRule(r.config)
	if err != nil {
		return storedState{}, err
	}
	r.out.state.Since = storedTime(r.since)
	r.out.state.LastObserved = storedTime(r.last)
	r.out.active = r.active.Int64
	return r.out, nil
}
func storedTime(ns sql.NullInt64) time.Time {
	if !ns.Valid {
		return time.Time{}
	}
	return time.Unix(0, ns.Int64).UTC()
}
func nullableTime(t time.Time) any {
	if t.IsZero() {
		return nil
	}
	return t.UnixNano()
}
func nullableSeq(seq int64) any {
	if seq == 0 {
		return nil
	}
	return seq
}
func nextSeq(s storedState) (int64, error) {
	if s.eventSeq == math.MaxInt64 {
		return 0, ErrAlarmConflict
	}
	return s.eventSeq + 1, nil
}
func checkCAS(res sql.Result, err error) error {
	if err != nil {
		return err
	}
	n, err := res.RowsAffected()
	if err != nil {
		return err
	}
	if n != 1 {
		return ErrAlarmConflict
	}
	return nil
}
func insertAlarmEvent(ctx context.Context, tx *sql.Tx, e Event) error {
	var actor any
	if e.Actor != "" {
		actor = e.Actor
	}
	_, err := tx.ExecContext(ctx, `INSERT INTO alarm_events(rule_id,sequence,kind,occurred_ns,activation_sequence,actor) VALUES(?,?,?,?,?,?)`,
		e.RuleID, e.Sequence, e.Kind, e.At.UnixNano(), nullableSeq(e.ActivationSequence), actor)
	return err
}

// Observe steps the persisted rule. Replays at an equal or older observation
// time do not alter state or append events. State progression and any event
// commit atomically; a lock/conflict error does not accept the observation.
func (s Store) Observe(ctx context.Context, ruleID string, sample Sample) (Event, bool, error) {
	if !persistentID.MatchString(ruleID) || !validObservationTime(sample.At) {
		return Event{}, false, ErrAlarmInput
	}
	sample.At = sample.At.UTC()
	tx, err := s.DB.BeginTx(ctx, nil)
	if err != nil {
		return Event{}, false, err
	}
	defer tx.Rollback()
	event, changed, err := observeTx(ctx, tx, ruleID, sample)
	if err != nil {
		return Event{}, false, err
	}
	if err = tx.Commit(); err != nil {
		return Event{}, false, err
	}
	return event, changed, nil
}

func validObservationTime(at time.Time) bool {
	return !at.IsZero() && time.Unix(0, at.UnixNano()).Equal(at)
}

func observeTx(ctx context.Context, tx *sql.Tx, ruleID string, sample Sample) (Event, bool, error) {
	old, err := readStoredState(ctx, tx, ruleID, false)
	if err != nil {
		return Event{}, false, err
	}
	return applyObservation(ctx, tx, ruleID, old, sample)
}

func applyObservation(ctx context.Context, tx *sql.Tx, ruleID string, old storedState, sample Sample) (Event, bool, error) {
	var err error
	if !old.enabled || sample.At.UnixNano() < old.effectiveFrom {
		return Event{}, false, nil
	}
	next, change := old.rule.Step(old.state, sample)
	if !next.LastObserved.After(old.state.LastObserved) {
		return Event{}, false, nil
	}
	active, seq := old.active, old.eventSeq
	var event Event
	if change != NoChange {
		seq, err = nextSeq(old)
		if err != nil {
			return Event{}, false, err
		}
		event = Event{RuleID: ruleID, Sequence: seq, At: sample.At}
		switch change {
		case Activated:
			event.Kind, active = EventActivated, seq
		case Recovered:
			event.Kind, event.ActivationSequence, active = EventRecovered, active, 0
		}
	}
	if err = checkCAS(tx.ExecContext(ctx, `UPDATE alarm_rules SET phase=?,phase_since_ns=?,last_observed_ns=?,active_sequence=?,
		event_sequence=?,state_revision=state_revision+1 WHERE id=? AND state_revision=? AND state_revision<?`,
		next.Phase, nullableTime(next.Since), next.LastObserved.UnixNano(), nullableSeq(active), seq, ruleID, old.revision, int64(math.MaxInt64))); err != nil {
		return Event{}, false, err
	}
	if change != NoChange {
		if err = insertAlarmEvent(ctx, tx, event); err != nil {
			return Event{}, false, err
		}
	}
	return event, change != NoChange, nil
}

// Acknowledge appends one operator acknowledgement against an explicit
// activation, including an occurrence that has already cleared. Retries return
// the first recorded event with created=false. It never modifies condition
// state or which event is active. Actor must be the trusted caller identity.
func (s Store) Acknowledge(ctx context.Context, ruleID string, activation int64, actor string) (event Event, created bool, err error) {
	actor = strings.TrimSpace(actor)
	if !persistentID.MatchString(ruleID) || activation <= 0 || actor == "" || len(actor) > 128 || strings.ContainsAny(actor, "\r\n\x00") {
		return Event{}, false, ErrAlarmInput
	}
	tx, err := s.DB.BeginTx(ctx, nil)
	if err != nil {
		return Event{}, false, err
	}
	defer tx.Rollback()
	var exists int
	if err = tx.QueryRowContext(ctx, `SELECT 1 FROM alarm_events WHERE rule_id=? AND sequence=? AND kind='activated'`, ruleID, activation).Scan(&exists); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			err = ErrActivationGone
		}
		return Event{}, false, err
	}
	event = Event{RuleID: ruleID, Kind: EventAcknowledged, ActivationSequence: activation}
	var at int64
	err = tx.QueryRowContext(ctx, `SELECT sequence,occurred_ns,actor FROM alarm_events WHERE rule_id=? AND kind='acknowledged' AND activation_sequence=?`, ruleID, activation).Scan(&event.Sequence, &at, &event.Actor)
	if err == nil {
		event.At = time.Unix(0, at).UTC()
		return event, false, nil
	}
	if !errors.Is(err, sql.ErrNoRows) {
		return Event{}, false, err
	}
	state, err := readStoredState(ctx, tx, ruleID, true)
	if err != nil {
		return Event{}, false, err
	}
	event.Sequence, err = nextSeq(state)
	if err != nil {
		return Event{}, false, err
	}
	event.At, event.Actor = time.Now().UTC(), actor
	if err = checkCAS(tx.ExecContext(ctx, `UPDATE alarm_rules SET event_sequence=?,state_revision=state_revision+1
		WHERE id=? AND state_revision=? AND state_revision<?`, event.Sequence, ruleID, state.revision, int64(math.MaxInt64))); err != nil {
		return Event{}, false, err
	}
	if err = insertAlarmEvent(ctx, tx, event); err != nil {
		return Event{}, false, err
	}
	if err = tx.Commit(); err != nil {
		return Event{}, false, err
	}
	return event, true, nil
}
