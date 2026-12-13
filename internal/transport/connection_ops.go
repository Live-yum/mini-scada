package transport

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"io"
	"os"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	"mini-scada/drivers/httpjson"
	"mini-scada/drivers/modbus"
	"mini-scada/drivers/mqtt"
	"mini-scada/drivers/opcua"
	"mini-scada/internal/secret"
)

// Connection operations for B1: runtime status, restart, read-only connectivity
// test, copy without secrets, connection-scoped points and state logs. Every
// handler stays inside the authenticated, CSRF-protected group; none exposes a
// stored secret or writes to a device.

const connectionTestTimeout = 10 * time.Second

func (s *server) connectionStatus(c *gin.Context) {
	x, e := loadConnection(s.db, c.Param("id"))
	if e != nil {
		queryError(c, e)
		return
	}
	state := "disabled"
	if x.Enabled {
		state = "connecting"
	}
	if s.collector != nil {
		if current, ok := s.collector.State(x.ID); ok {
			state = current
		}
	}
	var pointCount int
	_ = s.db.QueryRowContext(c.Request.Context(), `SELECT count(*) FROM points WHERE connection_id=? AND archived=0`, x.ID).Scan(&pointCount)
	var last gin.H
	var at int64
	var lastState, reason string
	if s.db.QueryRowContext(c.Request.Context(), `SELECT time_ms,state,reason FROM connection_events WHERE connection_id=? ORDER BY id DESC LIMIT 1`, x.ID).Scan(&at, &lastState, &reason) == nil {
		lastState, reason = sanitizeConnectionLog(lastState, reason)
		last = gin.H{"timeMs": at, "state": lastState, "reason": reason}
	}
	ok(c, gin.H{"id": x.ID, "name": x.Name, "protocol": x.Protocol, "enabled": x.Enabled, "state": state, "pointCount": pointCount, "version": x.Version, "lastTransition": last})
}

// restartConnection tears down the current worker and lets Sync create a new
// generation. Old callbacks are already rejected by the generation check.
func (s *server) restartConnection(c *gin.Context) {
	s.lifecycleMu.Lock()
	defer s.lifecycleMu.Unlock()
	x, e := loadConnection(s.db, c.Param("id"))
	if e != nil {
		queryError(c, e)
		return
	}
	if !x.Enabled {
		fail(c, 409, "CONFLICT", "连接未启用，无法重启")
		return
	}
	if s.collector == nil {
		fail(c, 503, "UNAVAILABLE", "采集器不可用")
		return
	}
	s.collector.RequestRestart(x.ID)
	if e = s.syncCollector(); e != nil {
		collectorApplyFailed(c, "重启失败，采集器同步错误")
		return
	}
	state, _ := s.collector.State(x.ID)
	ok(c, gin.H{"id": x.ID, "state": state})
}

// testConnection probes the saved configuration without creating points or
// sending any device write. A failed probe is a normal result, not an HTTP
// error, so the UI can show the reason and let the operator retry after edits.
func (s *server) testConnection(c *gin.Context) {
	x, e := loadConnection(s.db, c.Param("id"))
	if e != nil {
		queryError(c, e)
		return
	}
	detail := ""
	err := s.probeConnection(c.Request.Context(), x)
	if err != nil {
		detail = err.Error()
	}
	ok(c, gin.H{"id": x.ID, "protocol": x.Protocol, "ok": err == nil, "detail": detail})
}

func (s *server) probeConnection(ctx context.Context, x connectionInfo) error {
	ctx, cancel := context.WithTimeout(ctx, connectionTestTimeout)
	defer cancel()
	switch x.Protocol {
	case "simulator":
		return nil
	case "modbus_tcp":
		var o modbus.Config
		if e := json.Unmarshal(x.Options, &o); e != nil {
			return errors.New("连接配置无效")
		}
		return modbus.ProbeTCP(ctx, o)
	case "modbus_rtu":
		var o modbus.RTUConfig
		if e := json.Unmarshal(x.Options, &o); e != nil {
			return errors.New("连接配置无效")
		}
		return modbus.ProbeRTU(ctx, o)
	case "opcua":
		var o opcua.Options
		if e := json.Unmarshal(x.Options, &o); e != nil {
			return errors.New("连接配置无效")
		}
		var credentials *opcua.Credentials
		if x.HasSecret {
			var blob []byte
			if e := s.db.QueryRowContext(ctx, `SELECT secret_blob FROM connections WHERE id=?`, x.ID).Scan(&blob); e != nil {
				return errors.New("无法读取凭据")
			}
			box, e := secret.FromBase64(os.Getenv("MINISCADA_MASTER_KEY"))
			if e != nil {
				return errors.New("主密钥未配置或无效，无法测试带凭据的连接")
			}
			plain, e := box.OpenOPCUA(x.ID, blob)
			if e != nil {
				return errors.New("凭据无法解密")
			}
			credentials = &opcua.Credentials{Username: plain.Username, Password: plain.Password, ClientKeyPEM: plain.ClientKey}
		}
		return opcua.ProbeWithCredentials(ctx, o, credentials)
	case "mqtt":
		var o mqtt.Options
		if e := json.Unmarshal(x.Options, &o); e != nil {
			return errors.New("连接配置无效")
		}
		var credentials *mqtt.Credentials
		if x.HasSecret {
			var blob []byte
			if e := s.db.QueryRowContext(ctx, `SELECT secret_blob FROM connections WHERE id=?`, x.ID).Scan(&blob); e != nil {
				return errors.New("无法读取凭据")
			}
			box, e := secret.FromBase64(os.Getenv("MINISCADA_MASTER_KEY"))
			if e != nil {
				return errors.New("主密钥未配置或无效，无法测试带凭据的连接")
			}
			plain, e := box.OpenMQTT(x.ID, blob)
			if e != nil {
				return errors.New("凭据无法解密")
			}
			credentials = &mqtt.Credentials{Username: plain.Username, Password: plain.Password}
		}
		return mqtt.Probe(ctx, o, credentials)
	case "http":
		var o httpjson.Options
		if e := json.Unmarshal(x.Options, &o); e != nil {
			return errors.New("连接配置无效")
		}
		var credentials *httpjson.Credentials
		if x.HasSecret {
			bundle, ok, e := loadHTTPBundle(ctx, s.db, x.ID)
			if e != nil {
				return errors.New("无法读取凭据")
			}
			if ok {
				credentials = &httpjson.Credentials{Mode: bundle.Credentials.Mode, Token: bundle.Credentials.Token, Username: bundle.Credentials.Username, Password: bundle.Credentials.Password}
				for _, h := range bundle.Headers {
					credentials.Headers = append(credentials.Headers, httpjson.Header{Name: h.Name, Value: h.Value})
				}
			}
		}
		return httpjson.ProbeWithCredentials(ctx, o, credentials)
	default:
		return errors.New("不支持的协议")
	}
}

// duplicateConnection copies configuration only. Passwords, CA private keys and
// other stored secrets are never copied; the copy starts disabled.
func (s *server) duplicateConnection(c *gin.Context) {
	var req struct {
		Name string `json:"name"`
	}
	raw, e := io.ReadAll(io.LimitReader(c.Request.Body, 4096))
	if e != nil {
		fail(c, 400, "VALIDATION_ERROR", "请求内容无效")
		return
	}
	if len(strings.TrimSpace(string(raw))) > 0 {
		if decodeStrict(raw, &req) != nil {
			fail(c, 400, "VALIDATION_ERROR", "请求内容无效")
			return
		}
	}
	s.lifecycleMu.Lock()
	defer s.lifecycleMu.Unlock()
	x, e := loadConnection(s.db, c.Param("id"))
	if e != nil {
		queryError(c, e)
		return
	}
	copiedOptions := x.Options
	if x.Protocol == "http" {
		// A duplicate starts without secrets: sensitive header entries are
		// removed instead of copied as value-less placeholders.
		copiedOptions = stripHTTPSecretHeaders(x.Options)
	}
	base := strings.TrimSpace(req.Name)
	if base == "" {
		base = x.Name + "（副本）"
	}
	if len(base) > 120 || base == "" {
		failFields(c, 400, "VALIDATION_ERROR", "名称无效", [2]string{"name", "invalid"})
		return
	}
	var id, name string
	created := false
	for attempt := 0; attempt < 20; attempt++ {
		name = base
		if attempt > 0 {
			suffix := "（副本 " + itoa(attempt+1) + "）"
			trimmed := base
			if len(trimmed)+len(suffix) > 120 {
				trimmed = trimmed[:120-len(suffix)]
			}
			name = trimmed + suffix
		}
		id = random(16)
		_, e = s.db.ExecContext(c.Request.Context(), `INSERT INTO connections(id,name,protocol,group_name,description,enabled,options_json,created_ms,updated_ms) VALUES(?,?,?,?,?,0,?,?,?)`, id, name, x.Protocol, x.GroupName, x.Description, string(copiedOptions), now(), now())
		if e == nil {
			created = true
			break
		}
		if !strings.Contains(strings.ToLower(e.Error()), "unique constraint") {
			writeError(c, e)
			return
		}
	}
	if !created {
		fail(c, 409, "CONFLICT", "无法生成不重复的副本名称，请指定名称")
		return
	}
	ok(c, gin.H{"id": id, "name": name, "enabled": false, "hasSecret": false})
}

func itoa(v int) string {
	if v == 0 {
		return "0"
	}
	var buf [20]byte
	i := len(buf)
	for v > 0 {
		i--
		buf[i] = byte('0' + v%10)
		v /= 10
	}
	return string(buf[i:])
}

// connectionPoints returns the point table scoped to one connection. It is a
// read-only projection; the full point API keeps its existing filters.
func (s *server) connectionPoints(c *gin.Context) {
	page, size, valid := pagination(c)
	if !valid {
		return
	}
	var exists int
	if e := s.db.QueryRowContext(c.Request.Context(), `SELECT 1 FROM connections WHERE id=?`, c.Param("id")).Scan(&exists); e != nil {
		queryError(c, e)
		return
	}
	var total int
	if e := s.db.QueryRowContext(c.Request.Context(), `SELECT count(*) FROM points WHERE connection_id=? AND archived=0`, c.Param("id")).Scan(&total); e != nil {
		fail(c, 500, "INTERNAL_ERROR", "读取测点失败")
		return
	}
	rows, e := s.db.QueryContext(c.Request.Context(), `SELECT id,code,name,type,unit,enabled,version FROM points WHERE connection_id=? AND archived=0 ORDER BY code LIMIT ? OFFSET ?`, c.Param("id"), size, (page-1)*size)
	if e != nil {
		fail(c, 500, "INTERNAL_ERROR", "读取测点失败")
		return
	}
	defer rows.Close()
	items := []gin.H{}
	for rows.Next() {
		var id, code, name, typ, unit string
		var enabled, version int
		if e = rows.Scan(&id, &code, &name, &typ, &unit, &enabled, &version); e != nil {
			fail(c, 500, "INTERNAL_ERROR", "读取测点失败")
			return
		}
		items = append(items, gin.H{"id": id, "code": code, "name": name, "type": typ, "unit": unit, "enabled": enabled != 0, "version": version})
	}
	if e = rows.Err(); e != nil {
		fail(c, 500, "INTERNAL_ERROR", "读取测点失败")
		return
	}
	ok(c, gin.H{"items": items, "total": total, "page": page, "pageSize": size})
}

// connectionEventLogs reuses the validated GET /logs filters with a fixed
// connection scope, so both endpoints share sanitization and pagination.
func (s *server) connectionEventLogs(c *gin.Context) {
	q := c.Request.URL.Query()
	q.Set("connectionId", c.Param("id"))
	c.Request.URL.RawQuery = q.Encode()
	s.connectionLogs(c)
}

// lastConnectionEvent is used by tests and callers that need the newest
// transition without duplicating SQL.
func lastConnectionEvent(db *sql.DB, connectionID string) (int64, string, string, error) {
	var at int64
	var state, reason string
	e := db.QueryRow(`SELECT time_ms,state,reason FROM connection_events WHERE connection_id=? ORDER BY id DESC LIMIT 1`, connectionID).Scan(&at, &state, &reason)
	return at, state, reason, e
}
