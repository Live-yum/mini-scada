package transport

import (
	"database/sql"
	"errors"
	"net/http"
	"net/url"
	"strconv"
	"time"

	"mini-scada/internal/alarm"
	"mini-scada/internal/audit"

	"github.com/gin-gonic/gin"
)

func (s *server) registerAlarmAdmin(a *gin.RouterGroup) {
	// This group has the existing admin session, CSRF, and audit middleware.
	// Do not also register these routes in the scoped runtime-view router.
	a.GET("/alarms/rules", s.listAlarmRules)
	a.GET("/alarms/active", s.listActiveAlarms)
	a.POST("/alarms/rules", s.createAlarmRule)
	a.PUT("/alarms/rules/:id/enabled", s.setAlarmRuleEnabled)
	a.GET("/alarms/rules/:id/events", s.listAlarmEvents)
	a.POST("/alarms/rules/:id/activations/:sequence/ack", s.ackAlarmActivation)
}

type alarmEventJSON struct {
	RuleID             string          `json:"ruleId"`
	Sequence           string          `json:"sequence"`
	Kind               alarm.EventKind `json:"kind"`
	OccurredAt         time.Time       `json:"occurredAt"`
	ActivationSequence string          `json:"activationSequence,omitempty"`
	Actor              string          `json:"actor,omitempty"`
}

func alarmEventView(event alarm.Event) alarmEventJSON {
	view := alarmEventJSON{RuleID: event.RuleID, Sequence: strconv.FormatInt(event.Sequence, 10), Kind: event.Kind, OccurredAt: event.At, Actor: event.Actor}
	if event.ActivationSequence > 0 {
		view.ActivationSequence = strconv.FormatInt(event.ActivationSequence, 10)
	}
	return view
}

// The JSON wire uses canonical decimal strings because a SQLite sequence can
// be larger than Number.MAX_SAFE_INTEGER.
func alarmSequence(value string) (int64, bool) {
	if len(value) == 0 || len(value) > 19 || (len(value) > 1 && value[0] == '0') {
		return 0, false
	}
	raw, err := strconv.ParseUint(value, 10, 63)
	if err != nil || strconv.FormatUint(raw, 10) != value {
		return 0, false
	}
	return int64(raw), true
}

func (s *server) listAlarmEvents(c *gin.Context) {
	ruleID := audit.SafeID(c.Param("id"))
	if ruleID == "" || len(c.Request.URL.RawQuery) > 512 {
		fail(c, http.StatusBadRequest, "VALIDATION_ERROR", "报警规则或查询参数无效")
		return
	}
	q, err := url.ParseQuery(c.Request.URL.RawQuery)
	if err != nil {
		fail(c, http.StatusBadRequest, "VALIDATION_ERROR", "报警查询参数无效")
		return
	}
	for key, values := range q {
		if (key != "kind" && key != "afterSequence" && key != "limit") || len(values) != 1 || values[0] == "" {
			fail(c, http.StatusBadRequest, "VALIDATION_ERROR", "报警查询参数无效")
			return
		}
	}
	var after int64
	if raw := q.Get("afterSequence"); raw != "" {
		var valid bool
		if after, valid = alarmSequence(raw); !valid {
			fail(c, http.StatusBadRequest, "VALIDATION_ERROR", "报警事件游标无效")
			return
		}
	}
	limit := 50
	if raw := q.Get("limit"); raw != "" {
		n, valid := alarmSequence(raw)
		if !valid || n < 1 || n > alarm.MaxEventPage {
			fail(c, http.StatusBadRequest, "VALIDATION_ERROR", "报警查询条数必须为 1 至 100")
			return
		}
		limit = int(n)
	}
	page, err := (alarm.Store{DB: s.db}).ListEvents(c.Request.Context(), ruleID, alarm.EventKind(q.Get("kind")), after, limit)
	if errors.Is(err, alarm.ErrAlarmInput) {
		fail(c, http.StatusBadRequest, "VALIDATION_ERROR", "报警事件类型无效")
		return
	}
	if err != nil {
		fail(c, http.StatusInternalServerError, "INTERNAL_ERROR", "无法读取报警事件")
		return
	}
	items := make([]alarmEventJSON, 0, len(page.Items))
	for _, event := range page.Items {
		items = append(items, alarmEventView(event))
	}
	out := gin.H{"items": items}
	if page.NextAfterSequence > 0 {
		out["nextAfterSequence"] = strconv.FormatInt(page.NextAfterSequence, 10)
	}
	c.Header("Cache-Control", "private, no-store")
	ok(c, out)
}

func (s *server) ackAlarmActivation(c *gin.Context) {
	ruleID := audit.SafeID(c.Param("id"))
	sequence, valid := alarmSequence(c.Param("sequence"))
	if ruleID == "" || !valid || sequence == 0 || c.Request.ContentLength != 0 {
		fail(c, http.StatusBadRequest, "VALIDATION_ERROR", "报警规则、激活序号或空请求体无效")
		return
	}
	ctx := c.Request.Context()
	// The app is single-admin; sessions are minted only after authenticating
	// its singleton account. Do not trust an actor or identity from the body.
	// Recheck the current session and actual account before any ledger write.
	var actorID int
	err := s.db.QueryRowContext(ctx, `SELECT a.id FROM sessions s JOIN admin a ON a.id=1 WHERE s.token_hash=? AND s.expires_ms>?`,
		hash(c.GetString("token")), now()).Scan(&actorID)
	if errors.Is(err, sql.ErrNoRows) {
		fail(c, http.StatusUnauthorized, "UNAUTHORIZED", "请先登录")
		return
	}
	if err != nil {
		fail(c, http.StatusInternalServerError, "INTERNAL_ERROR", "无法验证报警确认身份")
		return
	}
	event, created, err := (alarm.Store{DB: s.db}).Acknowledge(ctx, ruleID, sequence, "admin:"+strconv.Itoa(actorID))
	switch {
	case errors.Is(err, alarm.ErrActivationGone):
		fail(c, http.StatusNotFound, "NOT_FOUND", "报警激活事件不存在")
	case errors.Is(err, alarm.ErrAlarmConflict):
		fail(c, http.StatusConflict, "CONFLICT", "报警状态已变化，请重试")
	case err != nil:
		fail(c, http.StatusInternalServerError, "INTERNAL_ERROR", "无法记录报警确认")
	default:
		c.Header("Cache-Control", "private, no-store")
		ok(c, gin.H{"event": alarmEventView(event), "created": created})
	}
}
