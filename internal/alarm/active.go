package alarm

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"time"
)

type ActiveRow struct {
	RuleID             string     `json:"ruleId"`
	PointID            string     `json:"pointId"`
	PointName          string     `json:"pointName"`
	PointCode          string     `json:"pointCode"`
	PointArchived      bool       `json:"pointArchived"`
	Comparator         Comparator `json:"comparator"`
	Severity           Severity   `json:"severity"`
	ActivationSequence string     `json:"activationSequence"`
	ActivatedAt        time.Time  `json:"activatedAt"`
	Acknowledged       bool       `json:"acknowledged"`
}
type ActivePage struct {
	Items      []ActiveRow `json:"items"`
	NextCursor string      `json:"nextCursor,omitempty"`
}

type activeCursor struct {
	Priority int      `json:"p"`
	At       int64    `json:"t"`
	ID       string   `json:"i"`
	Severity Severity `json:"s"`
	Ack      string   `json:"a"`
}

// Active returns only the still-current activations, priority first, time
// descending, and rule ID as the tie-breaker. Acknowledged does not mean cleared.
func (s Store) Active(ctx context.Context, severity Severity, ack, cursor string, limit int) (ActivePage, error) {
	if limit < 1 || limit > 100 || severity != "" && severity != SeverityInfo && severity != SeverityWarning && severity != SeverityCritical ||
		ack != "" && ack != "pending" && ack != "acknowledged" {
		return ActivePage{}, ErrAlarmInput
	}
	var last activeCursor
	if cursor != "" {
		if len(cursor) > 240 {
			return ActivePage{}, ErrAlarmInput
		}
		raw, err := base64.RawURLEncoding.DecodeString(cursor)
		if err != nil || json.Unmarshal(raw, &last) != nil || last.Priority < 0 || last.Priority > 2 ||
			!persistentID.MatchString(last.ID) || last.Severity != severity || last.Ack != ack {
			return ActivePage{}, ErrAlarmInput
		}
	}
	rows, err := s.DB.QueryContext(ctx, `WITH active AS (
 SELECT r.id,p.id AS point_id,p.name,p.code,p.archived,
  CASE WHEN r.endpoint_link<>'' THEN r.endpoint_link||'_link' WHEN r.signal='' THEN r.comparator ELSE r.signal END AS comparator,
  r.severity,e.occurred_ns,CAST(e.sequence AS TEXT) AS activation_sequence,CASE r.severity WHEN 'critical' THEN 0 WHEN 'warning' THEN 1 ELSE 2 END AS priority,
  EXISTS(SELECT 1 FROM alarm_events a WHERE a.rule_id=r.id AND a.kind='acknowledged' AND a.activation_sequence=r.active_sequence) AS acked
 FROM alarm_rules r JOIN points p ON p.id=r.point_id
 JOIN alarm_events e ON e.rule_id=r.id AND e.sequence=r.active_sequence AND e.kind='activated'
 WHERE r.phase='active' AND (?='' OR r.severity=?)
)
SELECT id,point_id,name,code,archived,comparator,severity,occurred_ns,priority,acked,activation_sequence FROM active
 WHERE (?='' OR acked=(?='acknowledged'))
 AND (?='' OR priority>? OR (priority=? AND (occurred_ns<? OR (occurred_ns=? AND id>?))))
 ORDER BY priority,occurred_ns DESC,id LIMIT ?`, severity, severity, ack, ack, last.ID, last.Priority, last.Priority, last.At, last.At, last.ID, limit+1)
	if err != nil {
		return ActivePage{}, err
	}
	defer rows.Close()
	out := ActivePage{Items: make([]ActiveRow, 0, limit)}
	next := activeCursor{Severity: severity, Ack: ack}
	for rows.Next() {
		var a ActiveRow
		var ns int64
		var priority int
		if err := rows.Scan(&a.RuleID, &a.PointID, &a.PointName, &a.PointCode, &a.PointArchived,
			&a.Comparator, &a.Severity, &ns, &priority, &a.Acknowledged, &a.ActivationSequence); err != nil {
			return ActivePage{}, err
		}
		if len(out.Items) == limit {
			encoded, err := json.Marshal(next)
			if err != nil {
				return ActivePage{}, err
			}
			out.NextCursor = base64.RawURLEncoding.EncodeToString(encoded)
			break
		}
		a.ActivatedAt = time.Unix(0, ns).UTC()
		next.Priority, next.At, next.ID = priority, ns, a.RuleID
		out.Items = append(out.Items, a)
	}
	return out, rows.Err()
}
