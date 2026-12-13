package alarm

import (
	"context"
	"errors"
	"math"
	"time"
)

var ErrRuleActive = errors.New("an active alarm rule must recover before it can be disabled")
var ErrRuleVersion = errors.New("alarm rule configuration version changed")

// SetEnabled is a configuration operation, not a process write or an event.
// Never synthesize a recovery to silence a live condition. Turning off a
// pending condition drops only uncommitted timing evidence, not old events.
func (s Store) SetEnabled(ctx context.Context, id string, version int64, enabled bool, at time.Time) (int64, error) {
	if !persistentID.MatchString(id) || version < 1 || !validObservationTime(at) || at.UnixNano() <= 0 {
		return 0, ErrAlarmInput
	}
	tx, err := s.DB.BeginTx(ctx, nil)
	if err != nil {
		return 0, err
	}
	defer tx.Rollback()

	var current, archived bool
	var phase Phase
	var actual int64
	err = tx.QueryRowContext(ctx, `SELECT r.enabled,r.configuration_version,r.phase,p.archived
 FROM alarm_rules r JOIN points p ON p.id=r.point_id WHERE r.id=?`, id).Scan(&current, &actual, &phase, &archived)
	if err != nil {
		return 0, err
	}
	if version != actual {
		return 0, ErrRuleVersion
	}
	if current == enabled {
		return actual, nil
	}
	if phase == Active {
		return 0, ErrRuleActive
	}
	if enabled && archived {
		return 0, ErrRuleUnavailable
	}
	if actual == math.MaxInt64 {
		return 0, ErrRuleVersion
	}
	if err = checkCAS(tx.ExecContext(ctx, `UPDATE alarm_rules
 SET enabled=?,configuration_version=configuration_version+1,phase='normal',phase_since_ns=NULL,
 effective_from_ns=max(effective_from_ns,?),state_revision=state_revision+1
 WHERE id=? AND configuration_version=? AND phase<>'active' AND state_revision<?`,
		enabled, at.UnixNano(), id, version, int64(math.MaxInt64))); err != nil {
		return 0, err
	}
	if err := tx.Commit(); err != nil {
		return 0, err
	}
	return actual + 1, nil
}
