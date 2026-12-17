package transport

import (
	"context"
	"database/sql"
	"errors"
	"net/http"
	"net/url"
	"strings"
	"time"
	"unicode/utf8"

	"mini-scada/internal/alarm"

	"github.com/gin-gonic/gin"
)

const runtimeAlarmLimit = 50

type runtimeActiveAlarm struct {
	RuleID       string         `json:"ruleId"`
	Comparator   string         `json:"comparator"`
	ActivatedAt  time.Time      `json:"activatedAt"`
	Acknowledged bool           `json:"acknowledged"`
	Severity     alarm.Severity `json:"severity"`
}

type runtimeObjectAlarms struct {
	VersionID string               `json:"versionId"`
	ObjectID  string               `json:"objectId"`
	Items     []runtimeActiveAlarm `json:"items"`
	Truncated bool                 `json:"truncated"`
}

// Select the current published version and its scoped activations in the same
// SQLite snapshot. A missing publication is not the same as an empty alarm list.
// View sessions get no admin actor, rules, thresholds, or unrelated point data.
func queryRuntimeObjectAlarms(ctx context.Context, db *sql.DB, slug, version, objectID string) (runtimeObjectAlarms, error) {
	out := runtimeObjectAlarms{VersionID: version, ObjectID: objectID, Items: make([]runtimeActiveAlarm, 0)}
	rows, err := db.QueryContext(ctx, `
WITH publication AS (
 SELECT published_version_id AS version FROM screens WHERE slug=? AND published_version_id=?
), bound AS (
 SELECT DISTINCT b.point_id FROM publication pub
 JOIN version_bindings b ON b.version_id=pub.version AND b.object_id=? AND b.property NOT LIKE 'action:%'
 JOIN points p ON p.id=b.point_id AND p.archived=0
), active AS (
 SELECT r.id, CASE WHEN r.endpoint_link<>'' THEN r.endpoint_link || '_link' WHEN r.signal='' THEN r.comparator ELSE r.signal END AS comparator, e.occurred_ns, r.severity,
 CASE r.severity WHEN 'critical' THEN 0 WHEN 'warning' THEN 1 ELSE 2 END AS priority,
        EXISTS(SELECT 1 FROM alarm_events ack WHERE ack.rule_id=r.id AND ack.kind='acknowledged' AND ack.activation_sequence=r.active_sequence) AS acknowledged
 FROM bound b JOIN alarm_rules r ON r.point_id=b.point_id AND r.phase='active'
 JOIN alarm_events e ON e.rule_id=r.id AND e.sequence=r.active_sequence AND e.kind='activated'
 ORDER BY priority,e.occurred_ns DESC,r.id
 LIMIT ?
)
SELECT active.id,active.comparator,active.occurred_ns,active.acknowledged,active.severity
FROM publication LEFT JOIN active ON 1=1 ORDER BY active.priority,active.occurred_ns DESC,active.id`, slug, version, objectID, runtimeAlarmLimit+1)
	if err != nil {
		return out, err
	}
	defer rows.Close()
	found := false
	for rows.Next() {
		found = true
		var id, comparator, severity sql.NullString
		var at, ack sql.NullInt64
		if err := rows.Scan(&id, &comparator, &at, &ack, &severity); err != nil {
			return out, err
		}
		if !id.Valid {
			continue
		}
		if len(out.Items) == runtimeAlarmLimit {
			out.Truncated = true
			continue
		}
		out.Items = append(out.Items, runtimeActiveAlarm{RuleID: id.String, Comparator: comparator.String, ActivatedAt: time.Unix(0, at.Int64).UTC(), Acknowledged: ack.Int64 == 1, Severity: alarm.Severity(severity.String)})
	}
	if err := rows.Err(); err != nil {
		return out, err
	}
	if !found {
		return out, errRuntimeSceneChanged
	}
	return out, nil
}

func (s *server) runtimeObjectAlarms(c *gin.Context) {
	c.Header("Cache-Control", "private, no-store")
	if len(c.Request.URL.RawQuery) > 1024 {
		fail(c, http.StatusBadRequest, "VALIDATION_ERROR", "报警查询参数过长")
		return
	}
	q, parseErr := url.ParseQuery(c.Request.URL.RawQuery)
	slug, version, objectID := c.Param("slug"), q.Get("version"), q.Get("objectId")
	if parseErr != nil || len(q) != 2 || len(q["version"]) != 1 || len(q["objectId"]) != 1 ||
		!runtimeSlugPattern.MatchString(slug) || !runtimeIDPattern.MatchString(version) ||
		objectID == "" || len(objectID) > 256 || !utf8.ValidString(objectID) || strings.ContainsRune(objectID, '\x00') {
		fail(c, http.StatusBadRequest, "VALIDATION_ERROR", "画面版本或图元无效")
		return
	}
	if !requireRuntimeViewVersion(c, version) {
		return
	}
	result, err := queryRuntimeObjectAlarms(c.Request.Context(), s.db, slug, version, objectID)
	switch {
	case errors.Is(err, errRuntimeSceneChanged):
		fail(c, http.StatusConflict, "SCENE_CHANGED", "画面已取消发布或版本已变化，请重新加载")
	case err != nil:
		fail(c, http.StatusInternalServerError, "INTERNAL_ERROR", "无法读取图元报警")
	default:
		ok(c, result)
	}
}
