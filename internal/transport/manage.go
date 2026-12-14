package transport

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	"mini-scada/drivers/httpjson"
	"mini-scada/drivers/modbus"
	"mini-scada/drivers/mqtt"
	"mini-scada/drivers/opcua"
	"mini-scada/drivers/simulator"
	"mini-scada/internal/collector"
	"mini-scada/internal/secret"
)

// RegisterManagement belongs to the already authenticated, CSRF-protected API group.
func RegisterManagement(r *gin.RouterGroup, s *server) {
	s.registerBackups(r)
	r.GET("/connections/:id", s.connectionDetail)
	r.PATCH("/connections/:id", s.editConnection)
	r.PUT("/connections/:id/credentials", s.updateMQTTCredentials)
	r.GET("/connections/:id/status", s.connectionStatus)
	r.POST("/connections/:id/restart", s.restartConnection)
	r.POST("/connections/:id/test", s.testConnection)
	r.POST("/connections/:id/duplicate", s.duplicateConnection)
	r.GET("/connections/:id/points", s.connectionPoints)
	r.GET("/connections/:id/logs", s.connectionEventLogs)
	r.POST("/connections/:id/browse", s.browseConnection)
	r.POST("/connections/:id/import-points", s.importOPCUAPoints)
	r.POST("/connections/:id/simulated-points", s.createSimulatedPoints)
	r.POST("/connections/:id/discover-cancel", s.cancelConnectionBrowse)
	r.POST("/connections/:id/mqtt-preview", s.previewMQTTMessages)
	r.GET("/points/:id", s.pointDetail)
	r.GET("/points/:id/references", s.pointReferences)
	r.PATCH("/points/:id", s.editPoint)
	r.POST("/points/batch", s.batchPoints)
}

// pointReferences reports historical screen-version references as well as
// forwarders; an old published version is still a real reference.
func (s *server) pointReferences(c *gin.Context) {
	id := c.Param("id")
	var exists int
	if e := s.db.QueryRowContext(c.Request.Context(), `SELECT 1 FROM points WHERE id=?`, id).Scan(&exists); e != nil {
		queryError(c, e)
		return
	}
	rows, e := s.db.QueryContext(c.Request.Context(), `SELECT s.id,s.name,v.id,v.revision,b.object_id,b.property FROM version_bindings b JOIN screen_versions v ON v.id=b.version_id JOIN screens s ON s.id=v.screen_id WHERE b.point_id=? ORDER BY s.name,v.revision,b.object_id,b.property LIMIT 201`, id)
	if e != nil {
		fail(c, 500, "INTERNAL_ERROR", "读取引用失败")
		return
	}
	screens := []gin.H{}
	for rows.Next() {
		var screenID, name, versionID, objectID, property string
		var revision int
		if e = rows.Scan(&screenID, &name, &versionID, &revision, &objectID, &property); e != nil {
			rows.Close()
			fail(c, 500, "INTERNAL_ERROR", "读取引用失败")
			return
		}
		screens = append(screens, gin.H{"screenId": screenID, "screenName": name, "versionId": versionID, "revision": revision, "objectId": objectID, "property": property})
	}
	e = rows.Err()
	rows.Close()
	if e != nil {
		fail(c, 500, "INTERNAL_ERROR", "读取引用失败")
		return
	}
	rows, e = s.db.QueryContext(c.Request.Context(), `SELECT f.id,f.name FROM forwarder_points p JOIN forwarders f ON f.id=p.forwarder_id WHERE p.point_id=? ORDER BY f.name LIMIT 201`, id)
	if e != nil {
		fail(c, 500, "INTERNAL_ERROR", "读取引用失败")
		return
	}
	forwarders := []gin.H{}
	for rows.Next() {
		var fid, name string
		if e = rows.Scan(&fid, &name); e != nil {
			rows.Close()
			fail(c, 500, "INTERNAL_ERROR", "读取引用失败")
			return
		}
		forwarders = append(forwarders, gin.H{"id": fid, "name": name})
	}
	e = rows.Err()
	rows.Close()
	if e != nil {
		fail(c, 500, "INTERNAL_ERROR", "读取引用失败")
		return
	}
	truncated := len(screens) > 200 || len(forwarders) > 200
	if len(screens) > 200 {
		screens = screens[:200]
	}
	if len(forwarders) > 200 {
		forwarders = forwarders[:200]
	}
	ok(c, gin.H{"screens": screens, "forwarders": forwarders, "truncated": truncated})
}

func decodeStrict(raw []byte, dst any) error {
	d := json.NewDecoder(bytes.NewReader(raw))
	d.DisallowUnknownFields()
	if e := d.Decode(dst); e != nil {
		return e
	}
	var extra any
	if e := d.Decode(&extra); !errors.Is(e, io.EOF) {
		return errors.New("invalid trailing JSON")
	}
	return nil
}
func readPatch(c *gin.Context, dst any) bool {
	c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, 64<<10)
	b, e := io.ReadAll(c.Request.Body)
	if e != nil || decodeStrict(b, dst) != nil {
		fail(c, 400, "VALIDATION_ERROR", "请求内容无效")
		return false
	}
	return true
}
func canonicalOptions(protocol string, raw json.RawMessage) (string, error) {
	var v any
	switch protocol {
	case "simulator":
		var o struct{}
		if e := decodeStrict(raw, &o); e != nil {
			return "", e
		}
		v = o
	case "modbus_tcp":
		var o struct {
			Host      string `json:"host"`
			Port      int    `json:"port"`
			TimeoutMS int    `json:"timeoutMs"`
		}
		if e := decodeStrict(raw, &o); e != nil {
			return "", e
		}
		if e := collector.ValidateOptions(collector.Options{Host: o.Host, Port: o.Port, TimeoutMS: o.TimeoutMS}); e != nil {
			return "", e
		}
		v = o
	case "modbus_rtu":
		var o modbus.RTUConfig
		if e := decodeStrict(raw, &o); e != nil {
			return "", e
		}
		if e := modbus.ValidateRTUConfig(o); e != nil {
			return "", e
		}
		v = o
	case "opcua":
		var o opcua.Options
		if e := decodeStrict(raw, &o); e != nil {
			return "", e
		}
		if e := opcua.ValidateOptions(o); e != nil {
			return "", e
		}
		v = o
	case "mqtt":
		var o mqtt.Options
		if e := decodeStrict(raw, &o); e != nil {
			return "", e
		}
		if e := mqtt.ValidateOptions(o); e != nil {
			return "", e
		}
		v = o
	case "http":
		var o httpjson.Options
		if e := decodeStrict(raw, &o); e != nil {
			return "", e
		}
		if e := httpjson.ValidateOptions(o); e != nil {
			return "", e
		}
		v = o
	default:
		return "", errors.New("unsupported protocol")
	}
	b, e := json.Marshal(v)
	return string(b), e
}
func canonicalSource(protocol, typ string, raw json.RawMessage) (string, string, error) {
	var v any
	var key string
	switch protocol {
	case "simulator":
		p, e := simulator.Parse(raw, typ)
		if e != nil {
			return "", "", e
		}
		return string(p.Canonical()), "", nil
	case "modbus_tcp", "modbus_rtu":
		var p modbus.Point
		if e := decodeStrict(raw, &p); e != nil {
			return "", "", e
		}
		if e := modbus.ValidatePoint(p); e != nil {
			return "", "", e
		}
		types := map[string]string{"bool": "bool", "int16": "int32", "uint16": "int32", "int32": "int32", "uint32": "int64", "int64": "int64", "float32": "float32", "float64": "float64"}
		if types[p.Type] != typ {
			return "", "", errors.New("type mismatch")
		}
		v = p
		key = fmt.Sprintf("%d/%s/%d/%s/%s", p.Unit, p.Area, p.Address, p.Type, p.Order)
	case "opcua":
		var p opcua.Source
		if e := decodeStrict(raw, &p); e != nil {
			return "", "", e
		}
		if e := opcua.ValidateSource(p); e != nil {
			return "", "", e
		}
		v = p
	case "mqtt":
		var p mqtt.Source
		if e := decodeStrict(raw, &p); e != nil {
			return "", "", e
		}
		if e := mqtt.ValidateSource(p); e != nil {
			return "", "", e
		}
		v = p
	case "http":
		var p httpjson.Source
		if e := decodeStrict(raw, &p); e != nil {
			return "", "", e
		}
		if e := httpjson.ValidateSource(p); e != nil {
			return "", "", e
		}
		v = p
	default:
		return "", "", errors.New("unsupported protocol")
	}
	b, e := json.Marshal(v)
	if e != nil {
		return "", "", e
	}
	if key == "" && protocol != "simulator" {
		key = string(b)
	}
	return string(b), key, nil
}
func queryError(c *gin.Context, e error) {
	if errors.Is(e, sql.ErrNoRows) {
		fail(c, 404, "NOT_FOUND", "记录不存在")
	} else {
		fail(c, 500, "INTERNAL_ERROR", "读取记录失败")
	}
}
func writeError(c *gin.Context, e error) {
	if strings.Contains(strings.ToLower(e.Error()), "unique constraint") {
		fail(c, 409, "CONFLICT", "名称、代码或源地址已存在")
	} else {
		fail(c, 500, "INTERNAL_ERROR", "保存失败")
	}
}
func (s *server) refreshCollector(c *gin.Context) bool {
	s.collect()
	s.captureHistoryTransition()
	if e := s.syncCollector(); e != nil {
		collectorApplyFailed(c, "配置已保存，但采集器同步失败")
		return false
	}
	return true
}

type connectionInfo struct {
	ID          string          `json:"id"`
	Name        string          `json:"name"`
	Protocol    string          `json:"protocol"`
	GroupName   string          `json:"groupName"`
	Description string          `json:"description"`
	Enabled     bool            `json:"enabled"`
	Options     json.RawMessage `json:"options"`
	Version     int             `json:"version"`
	HasSecret   bool            `json:"hasSecret"`
}

func loadConnection(db *sql.DB, id string) (connectionInfo, error) {
	var x connectionInfo
	var options string
	var enabled, secret int
	e := db.QueryRow(`SELECT id,name,protocol,group_name,description,enabled,options_json,version,secret_blob IS NOT NULL FROM connections WHERE id=?`, id).Scan(&x.ID, &x.Name, &x.Protocol, &x.GroupName, &x.Description, &enabled, &options, &x.Version, &secret)
	if e != nil {
		return x, e
	}
	canonical, e := canonicalStoredOptions(x.ID, x.Protocol, json.RawMessage(options))
	if e != nil {
		return x, e
	}
	x.Options = json.RawMessage(canonical)
	x.Enabled = enabled != 0
	x.HasSecret = secret != 0
	if x.Protocol == "http" {
		x.Options = redactHTTPOptionsForRead(db, x.ID, x.HasSecret, x.Options)
	}
	return x, nil
}

// redactHTTPOptionsForRead projects stored HTTP options onto the read contract:
// sensitive header names are listed with hasSecret, their values never appear.
// When the secret bundle cannot be opened the reply still reports hasSecret for
// every declared secret header instead of pretending no value is stored.
func redactHTTPOptionsForRead(db *sql.DB, id string, hasSecret bool, raw json.RawMessage) json.RawMessage {
	var options httpjson.Options
	if json.Unmarshal(raw, &options) != nil {
		return raw
	}
	names := map[string]bool{}
	unknown := false
	if hasSecret {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		bundle, ok, e := loadHTTPBundle(ctx, db, id)
		cancel()
		if e != nil || !ok {
			unknown = true
		} else {
			for _, h := range bundle.Headers {
				names[strings.ToLower(h.Name)] = true
			}
		}
	}
	redacted := httpjson.RedactOptionHeaders(options, func(name string) bool {
		if unknown {
			return true
		}
		return names[strings.ToLower(name)]
	})
	encoded, e := json.Marshal(redacted)
	if e != nil {
		return raw
	}
	return encoded
}
func (s *server) connectionDetail(c *gin.Context) {
	v, e := loadConnection(s.db, c.Param("id"))
	if e != nil {
		queryError(c, e)
		return
	}
	ok(c, v)
}
func (s *server) editConnection(c *gin.Context) {
	var patch struct {
		ExpectedVersion int             `json:"expectedVersion"`
		Name            *string         `json:"name"`
		GroupName       *string         `json:"groupName"`
		Description     *string         `json:"description"`
		Options         json.RawMessage `json:"options"`
	}
	if !readPatch(c, &patch) {
		return
	}
	s.lifecycleMu.Lock()
	defer s.lifecycleMu.Unlock()
	if patch.ExpectedVersion < 1 {
		fail(c, 400, "VALIDATION_ERROR", "expectedVersion 必填")
		return
	}
	x, e := loadConnection(s.db, c.Param("id"))
	if e != nil {
		queryError(c, e)
		return
	}
	if x.Version != patch.ExpectedVersion {
		fail(c, 409, "CONFLICT", "连接已被修改")
		return
	}
	previousOptions := string(x.Options)
	if patch.Name != nil {
		x.Name = strings.TrimSpace(*patch.Name)
	}
	if patch.GroupName != nil {
		x.GroupName = strings.TrimSpace(*patch.GroupName)
	}
	if patch.Description != nil {
		x.Description = *patch.Description
	}
	if x.Name == "" || len(x.Name) > 120 || len(x.GroupName) > 120 || len(x.Description) > 2048 {
		fail(c, 400, "VALIDATION_ERROR", "连接字段无效")
		return
	}
	var plannedSealed []byte
	secretsPlanned := false
	if patch.Options != nil {
		if x.Protocol == "http" {
			var input httpjson.Options
			if e := decodeStrict(patch.Options, &input); e != nil {
				fail(c, 400, "VALIDATION_ERROR", "协议配置无效或包含不支持的字段")
				return
			}
			if x.HasSecret {
				var oldOptions httpjson.Options
				if json.Unmarshal(x.Options, &oldOptions) != nil || oldOptions.URL != input.URL || oldOptions.CAPEM != input.CAPEM || oldOptions.AuthMode != input.AuthMode {
					fail(c, 400, "VALIDATION_ERROR", "修改 HTTP 地址、CA 或认证方式前，请先停止连接并清除凭据")
					return
				}
			}
			stored, sealed, hasSecret, e := s.applyHTTPOptions(c.Request.Context(), x.ID, x.HasSecret, input)
			if e != nil {
				if !httpFail(c, e) {
					fail(c, 500, "INTERNAL_ERROR", "保存 HTTP 配置失败")
				}
				return
			}
			x.Options = json.RawMessage(stored)
			x.HasSecret = hasSecret
			plannedSealed, secretsPlanned = sealed, true
		} else if x.Protocol == "mqtt" {
			v, e := canonicalMQTTOptions(patch.Options, x.ID)
			if e != nil {
				fail(c, 400, "VALIDATION_ERROR", "MQTT 地址、QoS、clientId、keepalive 或超时无效")
				return
			}
			if x.HasSecret {
				var oldOptions, newOptions mqtt.Options
				if json.Unmarshal(x.Options, &oldOptions) != nil || json.Unmarshal([]byte(v), &newOptions) != nil || oldOptions.Broker != newOptions.Broker || oldOptions.CAPEM != newOptions.CAPEM {
					fail(c, 400, "VALIDATION_ERROR", "修改 MQTT 地址或 CA 前，请先停止连接并清除凭据")
					return
				}
			}
			var identity mqtt.Options
			if json.Unmarshal([]byte(v), &identity) == nil {
				if e := checkMQTTClientIDConflict(c.Request.Context(), s.db, identity.Broker, identity.ClientID, x.ID); e != nil {
					fail(c, 409, "CONFLICT", e.Error())
					return
				}
			}
			x.Options = json.RawMessage(v)
		} else {
			v, e := canonicalOptions(x.Protocol, patch.Options)
			if e != nil {
				fail(c, 400, "VALIDATION_ERROR", "协议配置无效或包含不支持的字段")
				return
			}
			if x.Protocol == "opcua" && x.HasSecret {
				var oldOptions, newOptions opcua.Options
				if json.Unmarshal(x.Options, &oldOptions) != nil || json.Unmarshal([]byte(v), &newOptions) != nil || oldOptions.AllowUnencryptedPassword != newOptions.AllowUnencryptedPassword || oldOptions.Endpoint != newOptions.Endpoint || oldOptions.AuthMode != newOptions.AuthMode || oldOptions.SecurityMode != newOptions.SecurityMode || oldOptions.SecurityPolicy != newOptions.SecurityPolicy || oldOptions.ServerCertFingerprint != newOptions.ServerCertFingerprint || oldOptions.ClientCertPEM != newOptions.ClientCertPEM {
					fail(c, 400, "VALIDATION_ERROR", "修改 OPC UA 地址、认证方式或证书前，请先停止连接并清除凭据")
					return
				}
			}
			x.Options = json.RawMessage(v)
		}
	}
	var r interface {
		RowsAffected() (int64, error)
	}
	if secretsPlanned {
		r, e = s.db.ExecContext(c.Request.Context(), `UPDATE connections SET name=?,group_name=?,description=?,options_json=?,secret_blob=?,version=version+1,updated_ms=? WHERE id=? AND version=?`, x.Name, x.GroupName, x.Description, string(x.Options), plannedSealed, now(), x.ID, patch.ExpectedVersion)
	} else {
		r, e = s.db.ExecContext(c.Request.Context(), `UPDATE connections SET name=?,group_name=?,description=?,options_json=?,version=version+1,updated_ms=? WHERE id=? AND version=?`, x.Name, x.GroupName, x.Description, string(x.Options), now(), x.ID, patch.ExpectedVersion)
	}
	if e != nil {
		writeError(c, e)
		return
	}
	n, _ := r.RowsAffected()
	if n != 1 {
		fail(c, 409, "CONFLICT", "连接已被修改")
		return
	}
	if string(x.Options) != previousOptions {
		if e = s.reconfigureCollector(x.ID, ""); e != nil {
			collectorApplyFailed(c, "配置已保存，但采集器或历史状态同步失败")
			return
		}
	}
	if !s.refreshCollector(c) {
		return
	}
	ok(c, gin.H{"id": x.ID, "version": x.Version + 1})
}

type pointInfo struct {
	ID           string          `json:"id"`
	ConnectionID string          `json:"connectionId"`
	Protocol     string          `json:"protocol"`
	Code         string          `json:"code"`
	Name         string          `json:"name"`
	DeviceLabel  string          `json:"deviceLabel"`
	Description  string          `json:"description"`
	SourceKey    string          `json:"sourceKey"`
	Source       json.RawMessage `json:"source"`
	Type         string          `json:"type"`
	Unit         string          `json:"unit"`
	Precision    int             `json:"precision"`
	Enabled      bool            `json:"enabled"`
	ScanMS       int             `json:"scanMs"`
	HistoryMode  string          `json:"historyMode"`
	HistoryMS    int             `json:"historyMs"`
	Deadband     float64         `json:"deadband"`
	Invert       bool            `json:"invert"`
	Scale        string          `json:"scale"`
	Offset       string          `json:"offset"`
	Limits       json.RawMessage `json:"limits"`
	Version      int             `json:"version"`
	Aliases      []string        `json:"aliases"`
}

func loadPoint(db *sql.DB, id string) (pointInfo, error) {
	var x pointInfo
	var source, aliases, limits string
	var enabled, invert int
	e := db.QueryRow(`SELECT p.id,p.connection_id,c.protocol,p.code,p.name,p.device_label,p.description,p.source_key,p.source_json,p.type,p.unit,p.precision,p.enabled,p.scan_ms,p.history_mode,p.history_ms,p.deadband,p.invert,p.scale,p.offset,p.limits_json,p.version,(SELECT COALESCE(json_group_array(alias),'[]') FROM (SELECT alias FROM point_aliases WHERE point_id=p.id ORDER BY alias)) FROM points p JOIN connections c ON c.id=p.connection_id WHERE p.id=? AND p.archived=0`, id).Scan(&x.ID, &x.ConnectionID, &x.Protocol, &x.Code, &x.Name, &x.DeviceLabel, &x.Description, &x.SourceKey, &source, &x.Type, &x.Unit, &x.Precision, &enabled, &x.ScanMS, &x.HistoryMode, &x.HistoryMS, &x.Deadband, &invert, &x.Scale, &x.Offset, &limits, &x.Version, &aliases)
	if e != nil {
		return x, e
	}
	if e = json.Unmarshal([]byte(aliases), &x.Aliases); e != nil {
		return x, e
	}
	x.Source = json.RawMessage(source)
	x.Limits = json.RawMessage(limits)
	x.Enabled = enabled != 0
	x.Invert = invert != 0
	return x, nil
}
func (s *server) pointDetail(c *gin.Context) {
	v, e := loadPoint(s.db, c.Param("id"))
	if e != nil {
		queryError(c, e)
		return
	}
	ok(c, v)
}
func (s *server) editPoint(c *gin.Context) {
	var p struct {
		ExpectedVersion int              `json:"expectedVersion"`
		Code            *string          `json:"code"`
		Name            *string          `json:"name"`
		DeviceLabel     *string          `json:"deviceLabel"`
		Description     *string          `json:"description"`
		Unit            *string          `json:"unit"`
		Precision       *int             `json:"precision"`
		Type            *string          `json:"type"`
		Enabled         *bool            `json:"enabled"`
		ScanMS          *int             `json:"scanMs"`
		HistoryMode     *string          `json:"historyMode"`
		HistoryMS       *int             `json:"historyMs"`
		Deadband        *float64         `json:"deadband"`
		Invert          *bool            `json:"invert"`
		Scale           *string          `json:"scale"`
		Offset          *string          `json:"offset"`
		Limits          *json.RawMessage `json:"limits"`
		Source          json.RawMessage  `json:"source"`
		Aliases         *[]string        `json:"aliases"`
	}
	if !readPatch(c, &p) {
		return
	}
	s.lifecycleMu.Lock()
	defer s.lifecycleMu.Unlock()
	if p.ExpectedVersion < 1 {
		fail(c, 400, "VALIDATION_ERROR", "expectedVersion 必填")
		return
	}
	x, e := loadPoint(s.db, c.Param("id"))
	if e != nil {
		queryError(c, e)
		return
	}
	if x.Version != p.ExpectedVersion {
		fail(c, 409, "CONFLICT", "测点已被修改")
		return
	}
	// A type change must go through a new point: timeseries identity follows
	// pointId, so in-place retyping could silently reinterpret old history.
	if p.Type != nil && *p.Type != x.Type {
		failFields(c, 400, "VALIDATION_ERROR", "类型不能就地变更；请新建测点以保留旧时序", [2]string{"type", "type_change_requires_new_point"})
		return
	}
	if p.Aliases != nil {
		x.Aliases, e = cleanPointAliases(*p.Aliases, false)
		if e != nil {
			fail(c, 400, "VALIDATION_ERROR", e.Error())
			return
		}
	}
	previousSource, previousScan, previousInvert := string(x.Source), x.ScanMS, x.Invert
	previousScale, previousOffset := x.Scale, x.Offset
	if p.Code != nil {
		x.Code = strings.TrimSpace(*p.Code)
	}
	if p.Name != nil {
		x.Name = strings.TrimSpace(*p.Name)
	}
	if p.DeviceLabel != nil {
		x.DeviceLabel = *p.DeviceLabel
	}
	if p.Description != nil {
		x.Description = *p.Description
	}
	if p.Unit != nil {
		x.Unit = *p.Unit
	}
	if p.Precision != nil {
		x.Precision = *p.Precision
	}
	if p.Enabled != nil {
		x.Enabled = *p.Enabled
	}
	if p.ScanMS != nil {
		x.ScanMS = *p.ScanMS
	}
	if p.HistoryMode != nil {
		x.HistoryMode = *p.HistoryMode
	}
	if p.HistoryMS != nil {
		x.HistoryMS = *p.HistoryMS
	}
	if p.Deadband != nil {
		x.Deadband = *p.Deadband
	}
	if p.Invert != nil {
		x.Invert = *p.Invert
	}
	if p.Scale != nil {
		x.Scale = *p.Scale
	}
	if p.Offset != nil {
		x.Offset = *p.Offset
	}
	if p.Limits != nil {
		x.Limits = *p.Limits
	}
	if x.Code == "" || x.Name == "" || len(x.Code) > 120 || len(x.Name) > 120 || len(x.DeviceLabel) > 120 || len(x.Description) > 2048 || len(x.Unit) > 64 || x.Precision < 0 || x.Precision > 12 || x.ScanMS < 100 || x.ScanMS > 3600000 || x.HistoryMS < 100 || x.HistoryMS > 86400000 || math.IsNaN(x.Deadband) || math.IsInf(x.Deadband, 0) || x.Deadband < 0 || (x.HistoryMode != "off" && x.HistoryMode != "interval" && x.HistoryMode != "all" && x.HistoryMode != "change") || (x.Invert && x.Type != "bool") {
		fail(c, 400, "VALIDATION_ERROR", "测点字段无效")
		return
	}
	if !collector.ValidConversionNumber(x.Scale) || !collector.ValidConversionNumber(x.Offset) {
		failFields(c, 400, "VALIDATION_ERROR", "比例或偏移必须是十进制数", [2]string{"scale", "invalid"})
		return
	}
	if !collector.ValidLimitsJSON(string(x.Limits)) {
		failFields(c, 400, "VALIDATION_ERROR", "限值无效", [2]string{"limits", "invalid"})
		return
	}
	if p.Source != nil {
		source, key, e := canonicalSource(x.Protocol, x.Type, p.Source)
		if e != nil {
			fail(c, 400, "VALIDATION_ERROR", "协议地址无效或类型不匹配")
			return
		}
		x.Source = json.RawMessage(source)
		if x.Protocol != "simulator" {
			x.SourceKey = key
		}
	}
	if x.Protocol == "simulator" && p.Code != nil {
		x.SourceKey = x.Code
	}
	tx, e := s.db.BeginTx(c.Request.Context(), nil)
	if e != nil {
		writeError(c, e)
		return
	}
	defer tx.Rollback()
	r, e := tx.ExecContext(c.Request.Context(), `UPDATE points SET code=?,name=?,device_label=?,description=?,unit=?,precision=?,enabled=?,scan_ms=?,history_mode=?,history_ms=?,deadband=?,invert=?,scale=?,offset=?,limits_json=?,source_json=?,source_key=?,version=version+1,updated_ms=? WHERE id=? AND version=? AND archived=0`, x.Code, x.Name, x.DeviceLabel, x.Description, x.Unit, x.Precision, x.Enabled, x.ScanMS, x.HistoryMode, x.HistoryMS, x.Deadband, x.Invert, x.Scale, x.Offset, string(x.Limits), string(x.Source), x.SourceKey, now(), x.ID, p.ExpectedVersion)
	if e != nil {
		writeError(c, e)
		return
	}
	n, _ := r.RowsAffected()
	if n != 1 {
		fail(c, 409, "CONFLICT", "测点已被修改或归档")
		return
	}
	if p.Aliases != nil {
		if _, e = tx.ExecContext(c.Request.Context(), `DELETE FROM point_aliases WHERE point_id=?`, x.ID); e != nil {
			writeError(c, e)
			return
		}
		for _, alias := range x.Aliases {
			if _, e = tx.ExecContext(c.Request.Context(), `INSERT INTO point_aliases(point_id,alias,normalized) VALUES(?,?,?)`, x.ID, alias, strings.ToLower(alias)); e != nil {
				writeError(c, e)
				return
			}
		}
	}
	if e = tx.Commit(); e != nil {
		writeError(c, e)
		return
	}
	if x.Enabled && (string(x.Source) != previousSource || x.ScanMS != previousScan || x.Invert != previousInvert || x.Scale != previousScale || x.Offset != previousOffset) {
		if e = s.reconfigureCollector("", x.ID); e != nil {
			collectorApplyFailed(c, "测点已保存，但采集器或历史状态同步失败")
			return
		}
	}
	if !s.refreshCollector(c) {
		return
	}
	ok(c, gin.H{"id": x.ID, "version": x.Version + 1})
}

// ---------------------------------------------------------------------------
// D02: sensitive custom HTTP request headers
//
// Ordinary headers stay in connections.options_json. A sensitive header keeps
// only its name and a secret marker there; the value lives in the existing
// connections.secret_blob envelope under the HTTP credential context, so no
// schema change and no new key material are introduced. Read paths project the
// stored form and expose at most {name, secret, hasSecret}.

// httpOptionsError carries a safe, user-facing response for an HTTP option plan
// failure. Its message never contains a header value.
type httpOptionsError struct {
	status  int
	code    string
	message string
}

func (e *httpOptionsError) Error() string { return e.message }

func httpFail(c *gin.Context, e error) bool {
	var target *httpOptionsError
	if errors.As(e, &target) {
		fail(c, target.status, target.code, target.message)
		return true
	}
	return false
}

func masterKeyBox() (*secret.Box, error) {
	return secret.FromBase64(os.Getenv("MINISCADA_MASTER_KEY"))
}

// sqlRowQuerier is satisfied by both *sql.DB and *sql.Tx so the read helpers
// work inside and outside a transaction.
type sqlRowQuerier interface {
	QueryRowContext(ctx context.Context, query string, args ...any) *sql.Row
}

func loadHTTPBundle(ctx context.Context, q sqlRowQuerier, id string) (secret.HTTPBundle, bool, error) {
	var blob []byte
	if e := q.QueryRowContext(ctx, `SELECT secret_blob FROM connections WHERE id=?`, id).Scan(&blob); e != nil {
		return secret.HTTPBundle{}, false, e
	}
	if len(blob) == 0 {
		return secret.HTTPBundle{}, false, nil
	}
	box, e := masterKeyBox()
	if e != nil {
		return secret.HTTPBundle{}, false, e
	}
	bundle, e := box.OpenHTTPBundle(id, blob)
	if e != nil {
		return secret.HTTPBundle{}, false, e
	}
	return bundle, true, nil
}

func previousHTTPHeaderValue(bundle secret.HTTPBundle, name string) (string, bool) {
	lower := strings.ToLower(name)
	for _, h := range bundle.Headers {
		if strings.ToLower(h.Name) == lower {
			return h.Value, true
		}
	}
	return "", false
}

// planHTTPHeaders converts a write request into the persisted projection. A
// sensitive header with a value replaces the stored one; without a value it
// keeps the previously stored value; omitting the header deletes it. Secret
// header entries are persisted value-less with secret=true.
func planHTTPHeaders(input httpjson.Options, previous secret.HTTPBundle) (httpjson.Options, []secret.HTTPHeader, error) {
	stored := input
	stored.Headers = make([]httpjson.Header, 0, len(input.Headers))
	values := make([]secret.HTTPHeader, 0, len(input.Headers))
	for _, h := range input.Headers {
		if !httpjson.IsSensitiveHeader(h) {
			stored.Headers = append(stored.Headers, httpjson.Header{Name: h.Name, Value: h.Value})
			continue
		}
		value := h.Value
		if value == "" {
			kept, ok := previousHTTPHeaderValue(previous, h.Name)
			if !ok {
				return httpjson.Options{}, nil, &httpOptionsError{400, "VALIDATION_ERROR", fmt.Sprintf("敏感请求头 %q 需要新值或可保留的已存值", h.Name)}
			}
			value = kept
		}
		values = append(values, secret.HTTPHeader{Name: h.Name, Value: value})
		stored.Headers = append(stored.Headers, httpjson.Header{Name: h.Name, Secret: true})
	}
	return stored, values, nil
}

// applyHTTPOptions validates, plans and seals one HTTP connection configuration.
// It returns the persisted options JSON, the sealed secret column (nil means
// SQL NULL) and whether any secret is stored.
func (s *server) applyHTTPOptions(ctx context.Context, connectionID string, previousHasSecret bool, input httpjson.Options) (string, []byte, bool, error) {
	if e := httpjson.ValidateInputOptions(input); e != nil {
		return "", nil, false, &httpOptionsError{400, "VALIDATION_ERROR", "HTTP 配置无效：" + e.Error()}
	}
	previous := secret.HTTPBundle{}
	if previousHasSecret {
		bundle, ok, e := loadHTTPBundle(ctx, s.db, connectionID)
		if e != nil {
			return "", nil, false, &httpOptionsError{500, "INTERNAL_ERROR", "已保存的 HTTP 凭据无法解密，请重新设置敏感请求头"}
		}
		if ok {
			previous = bundle
		}
	}
	stored, values, e := planHTTPHeaders(input, previous)
	if e != nil {
		return "", nil, false, e
	}
	encoded, e := json.Marshal(stored)
	if e != nil {
		return "", nil, false, &httpOptionsError{500, "INTERNAL_ERROR", "保存 HTTP 配置失败"}
	}
	bundle := previous
	bundle.Headers = values
	if bundle.Empty() {
		return string(encoded), nil, false, nil
	}
	box, e := masterKeyBox()
	if e != nil {
		return "", nil, false, &httpOptionsError{503, "KEY_UNAVAILABLE", "主密钥未配置或无效，无法保存敏感请求头"}
	}
	sealed, e := box.SealHTTPBundle(connectionID, bundle)
	if e != nil {
		return "", nil, false, &httpOptionsError{400, "VALIDATION_ERROR", "敏感请求头格式无效"}
	}
	return string(encoded), sealed, true, nil
}

// mergeSensitiveHeader replaces a same-named secret header or appends it while
// preserving the order of first appearance.
func mergeSensitiveHeader(headers []secret.HTTPHeader, extra secret.HTTPHeader) []secret.HTTPHeader {
	lower := strings.ToLower(extra.Name)
	for i := range headers {
		if strings.ToLower(headers[i].Name) == lower {
			headers[i] = extra
			return headers
		}
	}
	return append(headers, extra)
}

// migrateLegacyHTTPSensitiveHeaders moves plaintext sensitive custom header
// values out of options_json into the sealed secret column. It is idempotent: a
// second start finds no plaintext value and does nothing. It never logs a value,
// never drops a stored credential and never changes the URL: a legacy plaintext
// http:// connection keeps its (now encrypted) value but becomes invalid by
// design until the operator switches it to HTTPS.
func migrateLegacyHTTPSensitiveHeaders(ctx context.Context, db *sql.DB, backupDir string) (int, error) {
	rows, e := db.QueryContext(ctx, `SELECT id,options_json,secret_blob FROM connections WHERE protocol='http' ORDER BY id`)
	if e != nil {
		return 0, e
	}
	type legacyRow struct {
		id  string
		raw string
	}
	pending := make([]legacyRow, 0)
	for rows.Next() {
		var id, raw string
		var blob []byte
		if e = rows.Scan(&id, &raw, &blob); e != nil {
			rows.Close()
			return 0, e
		}
		var options httpjson.Options
		if json.Unmarshal([]byte(raw), &options) != nil {
			continue
		}
		for _, h := range options.Headers {
			if httpjson.IsSensitiveHeaderName(h.Name) && h.Value != "" {
				pending = append(pending, legacyRow{id: id, raw: raw})
				break
			}
		}
	}
	e = rows.Err()
	rows.Close()
	if e != nil {
		return 0, e
	}
	if len(pending) == 0 {
		return 0, nil
	}
	box, e := masterKeyBox()
	if e != nil {
		return 0, errors.New("legacy plaintext HTTP sensitive header migration requires MINISCADA_MASTER_KEY")
	}
	if backupDir != "" {
		if e = backupDatabaseBeforeMigration(ctx, db, backupDir); e != nil {
			return 0, e
		}
	}
	migrated := 0
	for _, row := range pending {
		done, e := migrateLegacyHTTPHeader(ctx, db, box, row.id)
		if e != nil {
			return migrated, e
		}
		if done {
			migrated++
		}
	}
	return migrated, nil
}

// backupDatabaseBeforeMigration creates a one-shot consistent copy of the
// configuration database before secrets move between storage formats. The copy
// still contains the legacy plaintext by design: it is the operator's recovery
// point, written under the private data directory and never referenced by an
// API response.
func backupDatabaseBeforeMigration(ctx context.Context, db *sql.DB, dir string) error {
	if dir == "" {
		return errors.New("migration backup directory is required")
	}
	if e := os.MkdirAll(dir, 0700); e != nil {
		return errors.New("cannot prepare migration backup directory")
	}
	name := "backup-pre-http-header-migration-" + random(8) + ".sqlite"
	path := filepath.Join(dir, name)
	escaped := strings.ReplaceAll(path, "'", "''")
	if _, e := db.ExecContext(ctx, "VACUUM INTO '"+escaped+"'"); e != nil {
		return errors.New("backup before HTTP sensitive header migration failed")
	}
	return nil
}

func migrateLegacyHTTPHeader(ctx context.Context, db *sql.DB, box *secret.Box, id string) (bool, error) {
	tx, e := db.BeginTx(ctx, nil)
	if e != nil {
		return false, e
	}
	defer tx.Rollback()
	var raw string
	var blob []byte
	if e = tx.QueryRowContext(ctx, `SELECT options_json,secret_blob FROM connections WHERE id=?`, id).Scan(&raw, &blob); e != nil {
		if errors.Is(e, sql.ErrNoRows) {
			return false, nil
		}
		return false, e
	}
	var options httpjson.Options
	if e = json.Unmarshal([]byte(raw), &options); e != nil {
		return false, nil
	}
	bundle := secret.HTTPBundle{}
	if len(blob) > 0 {
		if bundle, e = box.OpenHTTPBundle(id, blob); e != nil {
			return false, errors.New("existing HTTP secret cannot be opened during migration")
		}
	}
	changed := false
	for i := range options.Headers {
		h := &options.Headers[i]
		if !httpjson.IsSensitiveHeaderName(h.Name) {
			continue
		}
		if h.Value == "" {
			h.Secret = true
			continue
		}
		bundle.Headers = mergeSensitiveHeader(bundle.Headers, secret.HTTPHeader{Name: h.Name, Value: h.Value})
		h.Secret = true
		h.Value = ""
		changed = true
	}
	if !changed {
		return false, nil
	}
	stored, e := json.Marshal(httpjson.NormalizeStoredOptions(options))
	if e != nil {
		return false, e
	}
	sealed, e := box.SealHTTPBundle(id, bundle)
	if e != nil {
		return false, errors.New("cannot seal legacy HTTP sensitive header")
	}
	if _, e = tx.ExecContext(ctx, `UPDATE connections SET options_json=?,secret_blob=?,version=version+1,updated_ms=? WHERE id=?`, string(stored), sealed, now(), id); e != nil {
		return false, e
	}
	if e = tx.Commit(); e != nil {
		return false, e
	}
	return true, nil
}

// ---------------------------------------------------------------------------
// D14: MQTT identity defaults and duplicate-client detection

// canonicalMQTTOptions validates a write request and materializes the stable
// default clientId when the request omits it. Materializing it in options_json
// (instead of generating one at runtime) keeps the identity stable across
// restarts and lets the API and the startup check see the effective value.
func canonicalMQTTOptions(raw json.RawMessage, connectionID string) (string, error) {
	var o mqtt.Options
	if e := decodeStrict(raw, &o); e != nil {
		return "", e
	}
	if o.ClientID == "" {
		o.ClientID = mqtt.DefaultClientID(connectionID)
	}
	if e := mqtt.ValidateOptions(o); e != nil {
		return "", e
	}
	b, e := json.Marshal(o)
	if e != nil {
		return "", e
	}
	return string(b), nil
}

// canonicalStoredOptions is the tolerant read projection: it never fails on a
// legacy row that the strict write validation would reject (for example a
// plaintext-http sensitive header that still awaits the operator switching the
// URL), and it fills the deterministic MQTT clientId for pre-D14 rows.
func canonicalStoredOptions(id, protocol string, raw json.RawMessage) (string, error) {
	switch protocol {
	case "http":
		var o httpjson.Options
		if e := decodeStrict(raw, &o); e != nil {
			return "", e
		}
		b, e := json.Marshal(httpjson.NormalizeStoredOptions(o))
		if e != nil {
			return "", e
		}
		return string(b), nil
	case "mqtt":
		var o mqtt.Options
		if e := decodeStrict(raw, &o); e != nil {
			return "", e
		}
		if o.ClientID == "" {
			o.ClientID = mqtt.DefaultClientID(id)
		}
		b, e := json.Marshal(o)
		if e != nil {
			return "", e
		}
		return string(b), nil
	default:
		return canonicalOptions(protocol, raw)
	}
}

// checkMQTTClientIDConflict rejects a second connection that would connect to
// the same broker with the same clientId. Brokers silently disconnect the older
// session in that case, so two enabled connections would kick each other forever.
func checkMQTTClientIDConflict(ctx context.Context, db *sql.DB, broker, clientID, exceptID string) error {
	if clientID == "" {
		return nil
	}
	rows, e := db.QueryContext(ctx, `SELECT id,options_json FROM connections WHERE protocol='mqtt' AND id<>? ORDER BY id`, exceptID)
	if e != nil {
		return e
	}
	defer rows.Close()
	for rows.Next() {
		var id, raw string
		if e = rows.Scan(&id, &raw); e != nil {
			return e
		}
		var o mqtt.Options
		if json.Unmarshal([]byte(raw), &o) != nil {
			continue
		}
		if o.ClientID == "" {
			o.ClientID = mqtt.DefaultClientID(id)
		}
		if o.Broker == broker && o.ClientID == clientID {
			return fmt.Errorf("MQTT clientId %q 已被连接 %s 使用；同一 broker 下会互相踢下线，请使用不同的 clientId", clientID, id)
		}
	}
	return rows.Err()
}

// migrateMQTTClientIDs fills the deterministic clientId for MQTT rows written
// before D14. Versions are unchanged because the effective identity is
// deterministic and no operator-visible semantics change.
func migrateMQTTClientIDs(ctx context.Context, db *sql.DB) (int, error) {
	rows, e := db.QueryContext(ctx, `SELECT id,options_json FROM connections WHERE protocol='mqtt' ORDER BY id`)
	type pendingRow struct {
		id  string
		raw string
	}
	if e != nil {
		return 0, e
	}
	pending := make([]pendingRow, 0)
	for rows.Next() {
		var id, raw string
		if e = rows.Scan(&id, &raw); e != nil {
			rows.Close()
			return 0, e
		}
		var o mqtt.Options
		if json.Unmarshal([]byte(raw), &o) != nil || o.ClientID != "" {
			continue
		}
		pending = append(pending, pendingRow{id: id, raw: raw})
	}
	e = rows.Err()
	rows.Close()
	if e != nil {
		return 0, e
	}
	migrated := 0
	for _, row := range pending {
		var o mqtt.Options
		if json.Unmarshal([]byte(row.raw), &o) != nil || o.ClientID != "" {
			continue
		}
		o.ClientID = mqtt.DefaultClientID(row.id)
		encoded, e := json.Marshal(o)
		if e != nil {
			return migrated, e
		}
		if _, e = db.ExecContext(ctx, `UPDATE connections SET options_json=?,updated_ms=? WHERE id=? AND options_json=?`, string(encoded), now(), row.id, row.raw); e != nil {
			return migrated, e
		}
		migrated++
	}
	return migrated, nil
}

// checkMQTTClientIDConflicts is the startup gate: a database that already holds
// two connections for the same broker and clientId must fail loudly instead of
// letting the two workers kick each other in a silent reconnect loop.
func checkMQTTClientIDConflicts(ctx context.Context, db *sql.DB) error {
	rows, e := db.QueryContext(ctx, `SELECT id,options_json FROM connections WHERE protocol='mqtt' ORDER BY id`)
	if e != nil {
		return e
	}
	defer rows.Close()
	seen := map[string]string{}
	for rows.Next() {
		var id, raw string
		if e = rows.Scan(&id, &raw); e != nil {
			return e
		}
		var o mqtt.Options
		if json.Unmarshal([]byte(raw), &o) != nil {
			continue
		}
		clientID := o.ClientID
		if clientID == "" {
			clientID = mqtt.DefaultClientID(id)
		}
		key := o.Broker + "\x00" + clientID
		if first, ok := seen[key]; ok {
			return fmt.Errorf("MQTT 连接 %s 与 %s 使用相同 broker 与 clientId，会在 broker 上互相踢下线；请修改其中一条的 clientId 后重启", first, id)
		}
		seen[key] = id
	}
	return rows.Err()
}

// stripHTTPSecretHeaders returns a duplicate-connection options payload: ordinary
// custom headers are copied, sensitive headers (whose values live in the secret
// column) are dropped because a duplicate never copies secrets. The copy is a
// valid configuration that simply lacks the credential-shaped headers.
func stripHTTPSecretHeaders(raw json.RawMessage) json.RawMessage {
	var options httpjson.Options
	if json.Unmarshal(raw, &options) != nil {
		return raw
	}
	kept := make([]httpjson.Header, 0, len(options.Headers))
	for _, h := range options.Headers {
		if httpjson.IsSensitiveHeader(h) {
			continue
		}
		kept = append(kept, httpjson.Header{Name: h.Name, Value: h.Value})
	}
	options.Headers = kept
	encoded, e := json.Marshal(options)
	if e != nil {
		return raw
	}
	return encoded
}

// runStartupConnectionMigrations applies the idempotent connection migrations and
// gates startup on a safe state: legacy plaintext HTTP sensitive headers move
// into the sealed secret column (with a one-shot backup) and duplicate MQTT
// broker+clientId pairs fail loudly instead of silently kicking each other.
// Nothing here logs a header value or a credential.
func runStartupConnectionMigrations(ctx context.Context, db *sql.DB, dataDir string) error {
	if _, e := migrateLegacyHTTPSensitiveHeaders(ctx, db, dataDir); e != nil {
		return fmt.Errorf("legacy HTTP sensitive header migration failed: %w", e)
	}
	if _, e := migrateMQTTClientIDs(ctx, db); e != nil {
		return fmt.Errorf("MQTT client id migration failed: %w", e)
	}
	if e := checkMQTTClientIDConflicts(ctx, db); e != nil {
		return e
	}
	return nil
}
