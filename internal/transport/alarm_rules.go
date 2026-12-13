package transport

import (
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"time"

	"mini-scada/internal/alarm"
	"mini-scada/internal/audit"

	"github.com/gin-gonic/gin"
)

const alarmDurationMaxMS = 24 * 60 * 60 * 1000
const alarmCreatedAuditID = "alarmCreatedAuditID"

type alarmRuleRequest struct {
	PointID    string           `json:"pointId"`
	Comparator alarm.Comparator `json:"comparator"`
	Threshold  *float64         `json:"threshold,omitempty"`
	Deadband   *float64         `json:"deadband,omitempty"`
	Target     *bool            `json:"target,omitempty"`
	DurationMS int64            `json:"durationMs"`
	MaxGapMS   int64            `json:"maxGapMs"`
	Severity   alarm.Severity   `json:"severity,omitempty"`
}

func (r alarmRuleRequest) config() (alarm.Config, bool) {
	if audit.SafeID(r.PointID) == "" || r.DurationMS < 0 || r.DurationMS > alarmDurationMaxMS ||
		r.MaxGapMS < 0 || r.MaxGapMS > alarmDurationMaxMS {
		return alarm.Config{}, false
	}
	cfg := alarm.Config{Comparator: r.Comparator, Duration: time.Duration(r.DurationMS) * time.Millisecond, MaxGap: time.Duration(r.MaxGapMS) * time.Millisecond}
	switch r.Comparator {
	case alarm.Stale, alarm.MQTTLink, alarm.ModbusTCPLink, alarm.OPCUALink:
		if r.Target != nil || r.Threshold != nil || r.Deadband != nil {
			return alarm.Config{}, false
		}
	case alarm.Boolean:
		if r.Target == nil || r.Threshold != nil || r.Deadband != nil {
			return alarm.Config{}, false
		}
		cfg.Target = *r.Target
	case alarm.High, alarm.Low:
		if r.Target != nil || r.Threshold == nil {
			return alarm.Config{}, false
		}
		cfg.Threshold = *r.Threshold
		if r.Deadband != nil {
			cfg.Deadband = *r.Deadband
		}
	default:
		return alarm.Config{}, false
	}
	_, err := alarm.NewRule(cfg)
	return cfg, err == nil
}

type alarmRuleView struct {
	ID       string `json:"id"`
	Archived bool   `json:"pointArchived"`
	Enabled  bool   `json:"enabled"`
	Version  string `json:"configurationVersion"`
	alarmRuleRequest
}

func ruleView(d alarm.Definition) alarmRuleView {
	cfg := d.Config
	v := alarmRuleView{ID: d.ID, Archived: d.PointArchived, Enabled: d.Enabled, Version: strconv.FormatInt(d.ConfigurationVersion, 10), alarmRuleRequest: alarmRuleRequest{
		PointID: d.PointID, Comparator: cfg.Comparator, DurationMS: cfg.Duration.Milliseconds(), MaxGapMS: cfg.MaxGap.Milliseconds(), Severity: d.Severity,
	}}
	if cfg.Comparator == alarm.Boolean {
		v.Target = &cfg.Target
	} else if cfg.Comparator != alarm.Stale && cfg.Comparator.EndpointProtocol() == "" {
		v.Threshold, v.Deadband = &cfg.Threshold, &cfg.Deadband
	}
	return v
}

func (s *server) createAlarmRule(c *gin.Context) {
	var req alarmRuleRequest
	decoder := json.NewDecoder(http.MaxBytesReader(c.Writer, c.Request.Body, 4096))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&req); err != nil || decoder.Decode(new(json.RawMessage)) != io.EOF {
		fail(c, http.StatusBadRequest, "VALIDATION_ERROR", "报警规则请求无效")
		return
	}
	cfg, valid := req.config()
	if !valid {
		fail(c, http.StatusBadRequest, "VALIDATION_ERROR", "报警规则参数无效")
		return
	}
	// Identical submissions from a retried browser request return the same
	// definition. Compare the stored fields too; never trust the ID alone.
	if cfg.Threshold == 0 {
		cfg.Threshold = 0
	}
	if cfg.Deadband == 0 {
		cfg.Deadband = 0
	}
	severity, valid := req.Severity.Normalized()
	if !valid {
		fail(c, http.StatusBadRequest, "VALIDATION_ERROR", "报警等级无效")
		return
	}
	canonicalSeverity := severity
	// The implicit default intentionally omits the new field from the existing
	// definition hash, preserving retry identity for every prior rule.
	if canonicalSeverity == alarm.SeverityWarning {
		canonicalSeverity = ""
	}
	definition, err := json.Marshal(alarm.Definition{PointID: req.PointID, Config: cfg, Severity: canonicalSeverity})
	if err != nil {
		fail(c, http.StatusInternalServerError, "INTERNAL_ERROR", "无法编码报警规则")
		return
	}
	sum := sha256.Sum256(definition)
	id := hex.EncodeToString(sum[:16])
	linkConnection := ""
	protocol := cfg.Comparator.EndpointProtocol()
	if protocol != "" {
		qerr := s.db.QueryRowContext(c.Request.Context(), `SELECT p.connection_id FROM points p JOIN connections c ON c.id=p.connection_id
   WHERE p.id=? AND p.archived=0 AND p.enabled=1 AND c.protocol=?`, req.PointID, protocol).Scan(&linkConnection)
		if errors.Is(qerr, sql.ErrNoRows) {
			fail(c, http.StatusConflict, "CONFLICT", "通信报警仅支持相应协议下已启用的点位")
			return
		}
		if qerr != nil {
			fail(c, http.StatusInternalServerError, "INTERNAL_ERROR", "无法读取点位连接")
			return
		}
	}
	store := alarm.Store{DB: s.db}
	result := alarm.Definition{ID: id, PointID: req.PointID, Config: cfg, Severity: severity, Enabled: true, ConfigurationVersion: 1}
	err = store.CreateRuleWithSeverityAt(c.Request.Context(), id, req.PointID, cfg, time.Now().UTC(), severity)
	if errors.Is(err, alarm.ErrRuleUnavailable) {
		before, lookupErr := store.Definition(c.Request.Context(), id)
		if lookupErr == nil && before.PointID == req.PointID && before.Config == cfg && before.Severity == severity && !before.PointArchived {
			result = before
			err = nil
		} else if lookupErr != nil && !errors.Is(lookupErr, sql.ErrNoRows) {
			err = lookupErr
		}
	}
	switch {
	case errors.Is(err, alarm.ErrRuleUnavailable):
		fail(c, http.StatusConflict, "CONFLICT", "点位不可用或类型与报警规则不符")
	case err != nil:
		fail(c, http.StatusInternalServerError, "INTERNAL_ERROR", "无法保存报警规则")
	default:
		c.Header("Cache-Control", "private, no-store")
		if s.alarms != nil {
			if protocol != "" {
				s.alarms.watchEndpointLink(protocol, linkConnection)
			} else {
				s.alarms.watch(req.PointID)
			}
		}
		c.Set(alarmCreatedAuditID, id)
		ok(c, ruleView(result))
	}
}

func (s *server) listAlarmRules(c *gin.Context) {
	if len(c.Request.URL.RawQuery) > 512 {
		fail(c, http.StatusBadRequest, "VALIDATION_ERROR", "报警规则查询无效")
		return
	}
	q, err := url.ParseQuery(c.Request.URL.RawQuery)
	valid := err == nil
	for k, v := range q {
		valid = valid && (k == "afterId" || k == "pointId" || k == "limit") && len(v) == 1 && v[0] != ""
	}
	limit := 50
	if raw := q.Get("limit"); raw != "" {
		parsed, parseErr := strconv.Atoi(raw)
		valid = valid && parseErr == nil && parsed >= 1 && parsed <= 100 && strconv.Itoa(parsed) == raw
		limit = parsed
	}
	after, pointID := q.Get("afterId"), q.Get("pointId")
	valid = valid && (after == "" || audit.SafeID(after) != "") && (pointID == "" || audit.SafeID(pointID) != "")
	if !valid {
		fail(c, http.StatusBadRequest, "VALIDATION_ERROR", "报警规则查询参数无效")
		return
	}
	defs, err := (alarm.Store{DB: s.db}).ListDefinitions(c.Request.Context(), after, pointID, limit+1)
	if err != nil {
		fail(c, http.StatusInternalServerError, "INTERNAL_ERROR", "无法读取报警规则")
		return
	}
	next := ""
	if len(defs) > limit {
		next = defs[limit-1].ID
		defs = defs[:limit]
	}
	rules := make([]alarmRuleView, 0, len(defs))
	for _, d := range defs {
		rules = append(rules, ruleView(d))
	}
	c.Header("Cache-Control", "private, no-store")
	ok(c, gin.H{"rules": rules, "nextAfterId": next})
}
