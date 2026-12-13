package transport

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"io"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	"mini-scada/internal/importer/tabular"
)

// TemplateIssues are adapter findings recorded alongside the preview report:
// per spreadsheet row/column notes about unsupported fields and required
// choices. They never block commit of valid rows on their own.
type TemplateIssue struct {
	Row     int    `json:"row"`
	Column  string `json:"column,omitempty"`
	Level   string `json:"level"`
	Code    string `json:"code"`
	Message string `json:"message"`
}

// previewHTPointImport adapts HT point templates (模型测点 + 通道点位) to the
// canonical 17-column rows the existing pipeline validates and commits. Both
// tables are required: channel rows carry addresses, model rows carry names,
// and they join on 点位标识 only.
func (s *server) previewHTPointImport(c *gin.Context, kind tabular.Kind, rows [][]string) {
	if kind != tabular.KindHTChannelPoints {
		fail(c, 400, "VALIDATION_ERROR", "模型测点表需与通道点位表一起导入：请以通道点位表作为主文件，并在 model 字段上传模型测点表")
		return
	}
	modelFile, header, e := c.Request.FormFile("model")
	if e != nil {
		fail(c, 400, "VALIDATION_ERROR", "通道点位表缺少模型测点表（点位名称来源）：请在 model 字段上传模型测点导入模板")
		return
	}
	defer modelFile.Close()
	if c.Request.MultipartForm != nil {
		defer c.Request.MultipartForm.RemoveAll()
	}
	if !strings.HasSuffix(strings.ToLower(header.Filename), ".xlsx") {
		fail(c, 400, "VALIDATION_ERROR", "model 字段仅支持 XLSX 模型测点表")
		return
	}
	modelData, e := io.ReadAll(io.LimitReader(modelFile, maxPointCSV+1))
	if e != nil || len(modelData) > maxPointCSV {
		fail(c, 400, "VALIDATION_ERROR", "模型测点表读取失败或过大")
		return
	}
	modelRows, e := pointXLSXRows(modelData)
	if e != nil {
		fail(c, 400, "VALIDATION_ERROR", xlsxParseFailureMessage)
		return
	}
	if len(modelRows) == 0 || tabular.Detect(modelRows[0]) != tabular.KindHTModelPoints {
		fail(c, 400, "VALIDATION_ERROR", "model 字段必须是HT模型测点导入模板（点表）")
		return
	}
	opts := tabular.Options{
		ScanUnit:     c.PostForm("scanUnit"),
		HistoryUnit:  c.PostForm("historyUnit"),
		RegisterBase: c.PostForm("registerBase"),
	}
	for _, unit := range []string{opts.ScanUnit, opts.HistoryUnit} {
		if unit != "" && unit != "s" && unit != "ms" {
			fail(c, 400, "VALIDATION_ERROR", "时间单位必须是 s 或 ms")
			return
		}
	}
	if opts.RegisterBase != "" && opts.RegisterBase != "0" && opts.RegisterBase != "1" {
		fail(c, 400, "VALIDATION_ERROR", "寄存器基准必须是 0 或 1")
		return
	}
	dbRows, e := s.db.QueryContext(c.Request.Context(), "SELECT id,name,protocol FROM connections")
	if e != nil {
		fail(c, 500, "INTERNAL_ERROR", "读取连接失败")
		return
	}
	conns := map[string]importConnectionInfo{}
	opts.ProtocolByConnection = map[string]string{}
	for dbRows.Next() {
		var id, name, protocol string
		if e = dbRows.Scan(&id, &name, &protocol); e != nil {
			dbRows.Close()
			fail(c, 500, "INTERNAL_ERROR", "读取连接失败")
			return
		}
		conns[strings.ToLower(name)] = importConnectionInfo{id, protocol}
		opts.ProtocolByConnection[strings.ToLower(name)] = protocol
	}
	e = dbRows.Err()
	dbRows.Close()
	if e != nil {
		fail(c, 500, "INTERNAL_ERROR", "读取连接失败")
		return
	}
	model, modelIssues := tabular.ParseModelPoints(modelRows[1:])
	channel, channelIssues := tabular.ParseChannelPoints(rows[1:])
	merged, mergeIssues := tabular.MergeToCanonical(model, channel, opts)
	var issues []TemplateIssue
	for _, group := range [][]tabular.Issue{modelIssues, channelIssues, mergeIssues} {
		for _, is := range group {
			issues = append(issues, TemplateIssue{Row: is.Row, Column: is.Column, Level: is.Level, Code: is.Code, Message: is.Message})
		}
	}
	report := pointImportReport{Rows: []importPoint{}, Issues: issues}
	codes, sources := map[string]bool{}, map[string]bool{}
	line := 2
	for _, canonical := range merged {
		if len(report.Rows) >= 10000 {
			fail(c, 413, "LIMIT_EXCEEDED", "最多导入 10000 行")
			return
		}
		var r [17]string
		copy(r[:], canonical[:])
		p, err := parseImportedPoint(line, r[:], conns)
		if err != nil {
			p.Status = "error"
			p.Message = err.Error()
			report.Errors++
			report.Rows = append(report.Rows, p)
			line++
			continue
		}
		key := strings.ToLower(p.Code)
		src := p.ConnectionID + "\x00" + p.SourceKey
		var exists int
		if err = s.db.QueryRowContext(c.Request.Context(), "SELECT EXISTS(SELECT 1 FROM points WHERE code=? COLLATE NOCASE OR (connection_id=? AND source_key=? AND archived=0))", p.Code, p.ConnectionID, p.SourceKey).Scan(&exists); err != nil {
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
		line++
	}
	// Rows the adapter dropped still appear in the report with their exact
	// spreadsheet row, so a missing join or bad type is visible per row.
	for _, is := range mergeIssues {
		if is.Level != "error" {
			continue
		}
		report.Errors++
		report.Rows = append(report.Rows, importPoint{Line: is.Row, Status: "error", Message: is.Message})
	}
	if len(report.Rows) == 0 {
		fail(c, 400, "VALIDATION_ERROR", "模板没有可导入的数据行")
		return
	}
	report.Ready = report.Errors == 0
	raw, _ := json.Marshal(report)
	sum := sha256.Sum256(raw)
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
	ok(c, gin.H{"id": id, "version": 1, "rows": report.Rows, "errors": report.Errors, "conflicts": report.Conflicts, "ready": report.Ready, "issues": issues, "template": string(kind)})
}
