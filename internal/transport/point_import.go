package transport

import (
	"bytes"
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/csv"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"net/http"
	"path/filepath"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/gin-gonic/gin"
	mqttdriver "mini-scada/drivers/mqtt"
	"mini-scada/internal/collector"
	"mini-scada/internal/idempotency"
	"mini-scada/internal/importer/tabular"
)

const maxPointCSV = 4 << 20

// xlsxParseFailureMessage is the only text the client sees when workbook parsing
// fails: no zip/xml/excelize detail and no attacker-controlled fragment.
const xlsxParseFailureMessage = "XLSX 文件无效或无法解析，请检查文件是否为标准测点模板"

type importPoint struct {
	Line         int      `json:"line"`
	Status       string   `json:"status"`
	Message      string   `json:"message,omitempty"`
	Column       string   `json:"column,omitempty"`
	Code         string   `json:"code"`
	Name         string   `json:"name"`
	ConnectionID string   `json:"connectionId"`
	Device       string   `json:"device"`
	SourceKey    string   `json:"sourceKey"`
	Source       string   `json:"source"`
	Type         string   `json:"type"`
	Unit         string   `json:"unit"`
	Aliases      []string `json:"aliases"`
	ScanMS       int64    `json:"scanMs"`
	HistoryMode  string   `json:"historyMode"`
	HistoryMS    int64    `json:"historyMs"`
	Deadband     float64  `json:"deadband"`
	Scale        string   `json:"scale"`
	Offset       string   `json:"offset"`
	Invert       bool     `json:"invert"`
	Enabled      bool     `json:"enabled"`
}
type pointImportReport struct {
	Rows      []importPoint   `json:"rows"`
	Errors    int             `json:"errors"`
	Conflicts int             `json:"conflicts"`
	Ready     bool            `json:"ready"`
	Issues    []TemplateIssue `json:"issues,omitempty"`
}
type importConnectionInfo struct{ ID, Protocol string }

func parseBool(s string, fallback bool) (bool, error) {
	if s == "" {
		return fallback, nil
	}
	return strconv.ParseBool(s)
}
func parseInt(s string, fallback, min, max int64) (int64, error) {
	if s == "" {
		return fallback, nil
	}
	n, e := strconv.ParseInt(s, 10, 64)
	if e != nil || n < min || n > max {
		return 0, errors.New("数值超出范围")
	}
	return n, nil
}
func (p importPoint) invalid(column int, message string) (importPoint, error) {
	p.Column = pointCSVHeader[column]
	return p, errors.New(message)
}

func parseImportedPoint(line int, r []string, connections map[string]importConnectionInfo) (importPoint, error) {
	p := importPoint{Line: line, Status: "ready", Code: r[2], Name: r[3], Device: r[1], Unit: r[6], Type: r[5], Scale: r[12], Offset: r[13]}
	// Export protects spreadsheet formulas with an apostrophe, which is also a
	// valid literal character. Never guess whether this prefix was introduced
	// by export: require explicit correction instead of silently changing data.
	for column, field := range r {
		if strings.HasPrefix(field, "'") {
			rest := strings.TrimLeft(field[1:], " \t")
			if strings.ContainsAny(field[1:], "\r\n\t") || len(rest) > 0 && strings.ContainsRune("=+-@", rune(rest[0])) {
				return p.invalid(column, "字段含有歧义的公式防护前缀，请人工确认；系统不会自动移除")
			}
		}
	}
	conn, ok := connections[strings.ToLower(r[0])]
	if !ok {
		conn, ok = connections[strings.ToLower(strings.TrimSpace(r[0]))]
	}
	if !ok {
		return p.invalid(0, "连接不存在")
	}
	p.ConnectionID = conn.ID
	if strings.TrimSpace(p.Code) == "" || len(p.Code) > 120 {
		return p.invalid(2, "测点代码不能为空且不能超过 120 字节")
	}
	if strings.TrimSpace(p.Name) == "" || len(p.Name) > 120 {
		return p.invalid(3, "测点名称不能为空且不能超过 120 字节")
	}
	if len(p.Device) > 256 {
		return p.invalid(1, "设备标签不能超过 256 字节")
	}
	if len(p.Unit) > 100 {
		return p.invalid(6, "单位不能超过 100 字节")
	}
	var e error
	if p.ScanMS, e = parseInt(r[8], 1000, 100, 3600000); e != nil {
		return p.invalid(8, "采样周期无效")
	}
	if p.HistoryMS, e = parseInt(r[10], 10000, 100, 86400000); e != nil {
		return p.invalid(10, "历史周期无效")
	}
	p.HistoryMode = r[9]
	if p.HistoryMode == "" {
		p.HistoryMode = "interval"
	}
	if p.HistoryMode != "off" && p.HistoryMode != "all" && p.HistoryMode != "change" && p.HistoryMode != "interval" {
		return p.invalid(9, "历史策略无效")
	}
	if r[11] != "" {
		p.Deadband, e = strconv.ParseFloat(r[11], 64)
		if e != nil || math.IsNaN(p.Deadband) || math.IsInf(p.Deadband, 0) || p.Deadband < 0 {
			return p.invalid(11, "死区无效")
		}
	}
	if p.Scale == "" {
		p.Scale = "1"
	}
	if p.Offset == "" {
		p.Offset = "0"
	}
	if !collector.ValidConversionNumber(p.Scale) {
		return p.invalid(12, "比例必须是十进制数；不会移除 CSV 公式防护前缀，请人工清理后重试")
	}
	if !collector.ValidConversionNumber(p.Offset) {
		return p.invalid(13, "偏移必须是十进制数；不会移除 CSV 公式防护前缀，请人工清理后重试")
	}
	if p.Invert, e = parseBool(r[14], false); e != nil {
		return p.invalid(14, "取反必须为 true 或 false")
	}
	if p.Enabled, e = parseBool(r[15], true); e != nil {
		return p.invalid(15, "启用必须为 true 或 false")
	}
	if p.Type != "bool" && p.Type != "int32" && p.Type != "int64" && p.Type != "float32" && p.Type != "float64" && p.Type != "text" {
		return p.invalid(5, "数据类型无效")
	}
	if p.Invert && p.Type != "bool" {
		return p.invalid(14, "仅布尔点支持取反")
	}
	aliases := strings.Split(r[7], "|")
	jsonAliases := strings.HasPrefix(strings.TrimSpace(r[7]), "[")
	if jsonAliases {
		if err := decodeStrict([]byte(r[7]), &aliases); err != nil {
			return p.invalid(7, "别名 JSON 数组无效")
		}
	}
	p.Aliases, e = cleanPointAliases(aliases, !jsonAliases)
	if e != nil {
		return p.invalid(7, e.Error())
	}
	raw := r[16]
	if raw == "" {
		return p.invalid(16, "缺少协议参数 JSON")
	}
	source, key, err := canonicalSource(conn.Protocol, p.Type, json.RawMessage(raw))
	if err != nil {
		return p.invalid(16, "协议参数无效或数据类型不匹配")
	}
	p.Source = source
	p.SourceKey = key
	if conn.Protocol == "simulator" {
		p.SourceKey = p.Code
	}
	if r[4] != "" && r[4] != p.SourceKey {
		return p.invalid(4, "地址与协议参数不一致")
	}
	return p, nil
}

func (s *server) previewPointImport(c *gin.Context) {
	c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, maxPointCSV+(1<<20))
	file, header, e := c.Request.FormFile("file")
	if e != nil {
		fail(c, 400, "VALIDATION_ERROR", "请选择不超过 4 MiB 的 CSV 或 XLSX 文件")
		return
	}
	defer file.Close()
	if c.Request.MultipartForm != nil {
		defer c.Request.MultipartForm.RemoveAll()
	}
	ext := strings.ToLower(filepath.Ext(header.Filename))
	if ext != ".csv" && ext != ".xlsx" {
		fail(c, 400, "VALIDATION_ERROR", "仅支持 CSV 和 XLSX")
		return
	}
	data, e := io.ReadAll(io.LimitReader(file, maxPointCSV+1))
	if e != nil || len(data) > maxPointCSV {
		fail(c, 400, "VALIDATION_ERROR", "文件读取失败或过大")
		return
	}
	parsed := data
	if ext == ".xlsx" {
		xrows, xe := pointXLSXRows(data)
		if xe != nil {
			// The XLSX reader can return zip/xml/excelize internals; never echo
			// them to the client. Keep a fixed operator-facing message and leave
			// the detailed reason to server-side diagnostics only.
			fail(c, 400, "VALIDATION_ERROR", xlsxParseFailureMessage)
			return
		}
		if len(xrows) == 0 {
			fail(c, 400, "VALIDATION_ERROR", xlsxParseFailureMessage)
			return
		}
		switch tabular.Detect(xrows[0]) {
		case tabular.KindCanonical:
			// fall through to the legacy CSV path below
		case tabular.KindHTChannelPoints, tabular.KindHTModelPoints:
			s.previewHTPointImport(c, tabular.Detect(xrows[0]), xrows)
			return
		case tabular.KindHTModbusChannel:
			fail(c, 400, "VALIDATION_ERROR", "该模板是 Modbus TCP 通道（连接）导入模板，不是测点表；请从连接管理创建连接后使用通道点位模板导入测点")
			return
		case tabular.KindHTDevice:
			fail(c, 400, "VALIDATION_ERROR", "该模板是设备导入模板，仅用于辅助匹配标签，不生成测点")
			return
		default:
			fail(c, 400, "VALIDATION_ERROR", "CSV 表头必须与标准模板一致")
			return
		}
		parsed, e = pointXLSXAsCSV(data)
		if e != nil {
			fail(c, 400, "VALIDATION_ERROR", xlsxParseFailureMessage)
			return
		}
	} else if !utf8.Valid(data) {
		fail(c, 400, "VALIDATION_ERROR", "CSV 必须使用 UTF-8")
		return
	}
	reader := csv.NewReader(bytes.NewReader(bytes.TrimPrefix(parsed, []byte{0xef, 0xbb, 0xbf})))
	reader.FieldsPerRecord = len(pointCSVHeader)
	headerRow, e := reader.Read()
	if e != nil {
		fail(c, 400, "VALIDATION_ERROR", "CSV 表头无效")
		return
	}
	for i, v := range pointCSVHeader {
		if headerRow[i] != v {
			fail(c, 400, "VALIDATION_ERROR", "CSV 表头必须与标准模板一致")
			return
		}
	}
	rows, e := s.db.QueryContext(c.Request.Context(), "SELECT id,name,protocol FROM connections")
	if e != nil {
		fail(c, 500, "INTERNAL_ERROR", "读取连接失败")
		return
	}
	conns := map[string]importConnectionInfo{}
	for rows.Next() {
		var id, name, protocol string
		if e = rows.Scan(&id, &name, &protocol); e != nil {
			rows.Close()
			fail(c, 500, "INTERNAL_ERROR", "读取连接失败")
			return
		}
		conns[strings.ToLower(name)] = importConnectionInfo{id, protocol}
	}
	e = rows.Err()
	rows.Close()
	if e != nil {
		fail(c, 500, "INTERNAL_ERROR", "读取连接失败")
		return
	}
	report := pointImportReport{Rows: []importPoint{}}
	codes, sources := map[string]bool{}, map[string]bool{}
	for line := 2; ; line++ {
		r, err := reader.Read()
		if err == io.EOF {
			break
		}
		if err != nil {
			fail(c, 400, "VALIDATION_ERROR", "CSV 格式或列数无效")
			return
		}
		if len(report.Rows) >= 10000 {
			fail(c, 413, "LIMIT_EXCEEDED", "最多导入 10000 行")
			return
		}
		p, err := parseImportedPoint(line, r, conns)
		if err != nil {
			p.Status = "error"
			p.Message = err.Error()
			report.Errors++
			report.Rows = append(report.Rows, p)
			continue
		}
		key := strings.ToLower(p.Code)
		src := p.ConnectionID + "\x00" + p.SourceKey
		var exists int
		err = s.db.QueryRowContext(c.Request.Context(), "SELECT EXISTS(SELECT 1 FROM points WHERE code=? COLLATE NOCASE OR (connection_id=? AND source_key=? AND archived=0))", p.Code, p.ConnectionID, p.SourceKey).Scan(&exists)
		if err != nil {
			fail(c, 500, "INTERNAL_ERROR", "检查冲突失败")
			return
		}
		if codes[key] || sources[src] || exists != 0 {
			p.Status = "conflict"
			p.Message = "代码或源地址冲突，默认跳过"
			report.Conflicts++
		} else {
			codes[key] = true
			sources[src] = true
		}
		report.Rows = append(report.Rows, p)
	}
	if len(report.Rows) == 0 {
		fail(c, 400, "VALIDATION_ERROR", "CSV 没有数据行")
		return
	}
	report.Ready = report.Errors == 0
	raw, _ := json.Marshal(report)
	sum := sha256.Sum256(data)
	id := random(16)
	t := now()
	tx, e := s.db.BeginTx(c.Request.Context(), nil)
	if e != nil {
		fail(c, 500, "INTERNAL_ERROR", "保存预览失败")
		return
	}
	defer tx.Rollback()
	if _, e = tx.ExecContext(c.Request.Context(), "DELETE FROM point_imports WHERE expires_ms<?", t); e != nil {
		fail(c, 500, "INTERNAL_ERROR", "清理预览失败")
		return
	}
	var active int
	if e = tx.QueryRowContext(c.Request.Context(), "SELECT count(*) FROM point_imports").Scan(&active); e != nil {
		fail(c, 500, "INTERNAL_ERROR", "读取预览失败")
		return
	}
	if active >= 10 {
		fail(c, 429, "LIMIT_EXCEEDED", "暂存预览已达上限，请稍后重试")
		return
	}
	_, e = tx.ExecContext(c.Request.Context(), "INSERT INTO point_imports(id,sha256,staging_key,status,report_json,created_ms,expires_ms) VALUES(?,?,?,?,?,?,?)", id, hex.EncodeToString(sum[:]), "sqlite", "preview", string(raw), t, t+int64((time.Hour)/time.Millisecond))
	if e != nil {
		fail(c, 500, "INTERNAL_ERROR", "保存预览失败")
		return
	}
	if e = tx.Commit(); e != nil {
		fail(c, 500, "INTERNAL_ERROR", "保存预览失败")
		return
	}
	ok(c, gin.H{"id": id, "version": 1, "rows": report.Rows, "errors": report.Errors, "conflicts": report.Conflicts, "ready": report.Ready})
}

func (s *server) getPointImport(c *gin.Context) {
	var raw, status string
	var version int
	var expires int64
	e := s.db.QueryRowContext(c.Request.Context(), "SELECT report_json,status,version,expires_ms FROM point_imports WHERE id=?", c.Param("id")).Scan(&raw, &status, &version, &expires)
	if errors.Is(e, sql.ErrNoRows) {
		fail(c, 404, "NOT_FOUND", "导入预览不存在")
		return
	}
	if e != nil {
		fail(c, 500, "INTERNAL_ERROR", "读取预览失败")
		return
	}
	if expires < now() {
		fail(c, 410, "EXPIRED", "导入预览已过期")
		return
	}
	var report pointImportReport
	if e = json.Unmarshal([]byte(raw), &report); e != nil {
		fail(c, 500, "INTERNAL_ERROR", "读取预览失败")
		return
	}
	ok(c, gin.H{"id": c.Param("id"), "version": version, "status": status, "rows": report.Rows, "errors": report.Errors, "conflicts": report.Conflicts, "ready": report.Ready})
}

var errMQTTImportLimit = errors.New("mqtt import point limit")

type mqttImportLimitError struct {
	ConnectionID string
	Limit        int
	Used         int
	Adding       int
}

func (e *mqttImportLimitError) Error() string { return "mqtt import point limit" }

// enforceMQTTImportLimits rejects a batch commit that would push an MQTT
// connection beyond its configured maxPoints. The check runs inside the commit
// transaction so skipped/conflicting rows are not counted and concurrent
// commits cannot both claim the remaining slots.
func enforceMQTTImportLimits(ctx context.Context, tx *sql.Tx, rows []importPoint) error {
	planned := map[string]int{}
	for _, row := range rows {
		if row.Status == "ready" {
			planned[row.ConnectionID]++
		}
	}
	for connectionID, adding := range planned {
		var protocol, optionsRaw string
		if err := tx.QueryRowContext(ctx, "SELECT protocol,options_json FROM connections WHERE id=?", connectionID).Scan(&protocol, &optionsRaw); err != nil {
			return err
		}
		if protocol != "mqtt" {
			continue
		}
		var options mqttdriver.Options
		if err := json.Unmarshal([]byte(optionsRaw), &options); err != nil {
			return err
		}
		var used int
		if err := tx.QueryRowContext(ctx, "SELECT count(*) FROM points WHERE connection_id=? AND archived=0", connectionID).Scan(&used); err != nil {
			return err
		}
		if limit := options.PointLimit(); used+adding > limit {
			return &mqttImportLimitError{ConnectionID: connectionID, Limit: limit, Used: used, Adding: adding}
		}
	}
	return nil
}

func (s *server) commitPointImport(c *gin.Context) {
	reqBody, e := io.ReadAll(c.Request.Body)
	if e != nil {
		fail(c, 500, "INTERNAL_ERROR", "读取请求失败")
		return
	}
	var request struct {
		ExpectedVersion int `json:"expectedVersion"`
	}
	if json.Unmarshal(reqBody, &request) != nil || request.ExpectedVersion != 1 {
		fail(c, 400, "VALIDATION_ERROR", "预期版本无效")
		return
	}
	idemKey := c.GetHeader("Idempotency-Key")
	if idemKey != "" && !idempotency.Valid(idemKey) {
		failFields(c, 400, "VALIDATION_ERROR", "Idempotency-Key 无效", [2]string{"Idempotency-Key", "invalid"})
		return
	}
	digest := idempotency.Digest(reqBody)
	tx, e := s.db.BeginTx(c.Request.Context(), nil)
	if e != nil {
		fail(c, 500, "INTERNAL_ERROR", "提交失败")
		return
	}
	defer tx.Rollback()
	var raw, status string
	var version int
	var expires int64
	e = tx.QueryRowContext(c.Request.Context(), "SELECT report_json,status,version,expires_ms FROM point_imports WHERE id=?", c.Param("id")).Scan(&raw, &status, &version, &expires)
	if errors.Is(e, sql.ErrNoRows) {
		fail(c, 404, "NOT_FOUND", "导入预览不存在")
		return
	}
	if e != nil {
		fail(c, 500, "INTERNAL_ERROR", "读取预览失败")
		return
	}
	if idemKey != "" {
		// Replay before the status check so a retried successful commit
		// returns the stored result instead of a false conflict.
		stored, conflict, err := idempotency.Try(c.Request.Context(), tx, "point-imports-commit", idemKey, digest)
		if err != nil {
			fail(c, 500, "INTERNAL_ERROR", "幂等记录读取失败")
			return
		}
		if conflict {
			fail(c, 409, "CONFLICT", "Idempotency-Key 已用于不同请求")
			return
		}
		if stored != nil {
			_ = tx.Rollback()
			var data any
			_ = json.Unmarshal(stored, &data)
			ok(c, data)
			return
		}
	}
	if status != "preview" || version != request.ExpectedVersion || expires < now() {
		fail(c, 409, "CONFLICT", "预览已提交、过期或版本不匹配")
		return
	}
	var report pointImportReport
	if json.Unmarshal([]byte(raw), &report) != nil || !report.Ready || report.Errors != 0 {
		fail(c, 400, "VALIDATION_ERROR", "请先修复预览中的错误")
		return
	}
	if e := enforceMQTTImportLimits(c.Request.Context(), tx, report.Rows); e != nil {
		var limitErr *mqttImportLimitError
		if errors.As(e, &limitErr) {
			failFields(c, 409, "POINT_LIMIT", "该 MQTT 连接已达到测点上限", [2]string{"connectionId", limitErr.ConnectionID}, [2]string{"limit", fmt.Sprint(limitErr.Limit)}, [2]string{"used", fmt.Sprint(limitErr.Used)}, [2]string{"adding", fmt.Sprint(limitErr.Adding)})
			return
		}
		fail(c, 500, "INTERNAL_ERROR", "检查 MQTT 测点上限失败")
		return
	}
	created, skipped := 0, 0
	for _, p := range report.Rows {
		if p.Status == "conflict" {
			skipped++
			continue
		}
		if p.Status != "ready" {
			fail(c, 400, "VALIDATION_ERROR", "预览状态无效")
			return
		}
		var exists int
		e = tx.QueryRowContext(c.Request.Context(), "SELECT EXISTS(SELECT 1 FROM points WHERE code=? COLLATE NOCASE OR (connection_id=? AND source_key=? AND archived=0))", p.Code, p.ConnectionID, p.SourceKey).Scan(&exists)
		if e != nil {
			fail(c, 500, "INTERNAL_ERROR", "检查冲突失败")
			return
		}
		if exists != 0 {
			skipped++
			continue
		}
		id := random(16)
		t := now()
		_, e = tx.ExecContext(c.Request.Context(), `INSERT INTO points(id,connection_id,code,name,device_label,source_key,source_json,type,unit,scan_ms,history_mode,history_ms,deadband,scale,offset,invert,enabled,created_ms,updated_ms) VALUES(?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?)`, id, p.ConnectionID, p.Code, p.Name, p.Device, p.SourceKey, p.Source, p.Type, p.Unit, p.ScanMS, p.HistoryMode, p.HistoryMS, p.Deadband, p.Scale, p.Offset, p.Invert, p.Enabled, t, t)
		if e != nil {
			fail(c, 409, "CONFLICT", "提交失败，连接或测点状态已变化")
			return
		}
		for _, alias := range p.Aliases {
			if _, e = tx.ExecContext(c.Request.Context(), "INSERT INTO point_aliases(point_id,alias,normalized) VALUES(?,?,?)", id, alias, strings.ToLower(alias)); e != nil {
				fail(c, 400, "VALIDATION_ERROR", "别名重复或无效")
				return
			}
		}
		created++
	}
	if _, e = tx.ExecContext(c.Request.Context(), "UPDATE point_imports SET status='committed',version=version+1 WHERE id=?", c.Param("id")); e != nil {
		fail(c, 500, "INTERNAL_ERROR", "提交失败")
		return
	}
	response := gin.H{"created": created, "skipped": skipped}
	if idemKey != "" {
		if e = idempotency.Save(c.Request.Context(), tx, "point-imports-commit", idemKey, digest, response); e != nil {
			fail(c, 500, "INTERNAL_ERROR", "提交失败")
			return
		}
	}
	if e = tx.Commit(); e != nil {
		fail(c, 500, "INTERNAL_ERROR", "提交失败")
		return
	}
	if s.collector != nil {
		if e = s.syncCollector(); e != nil {
			collectorApplyFailed(c, "导入已提交，但采集器同步失败")
			return
		}
	}
	ok(c, response)
}

// cleanPointAliases shares CSV import and editor validation. JSON aliases retain
// whitespace and casing exactly; only the legacy pipe format is trimmed.
func cleanPointAliases(aliases []string, trim bool) ([]string, error) {
	result := make([]string, 0, len(aliases))
	seen := make(map[string]bool, len(aliases))
	for _, alias := range aliases {
		if trim {
			alias = strings.TrimSpace(alias)
		}
		if alias == "" {
			continue
		}
		if len(alias) > 256 {
			return nil, errors.New("别名过长")
		}
		if seen[alias] {
			return nil, errors.New("别名重复")
		}
		seen[alias] = true
		result = append(result, alias)
		if len(result) > 100 {
			return nil, errors.New("单点别名不能超过 100 个")
		}
	}
	return result, nil
}
