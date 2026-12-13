package transport

import (
	"encoding/json"
	"io"
	"net/http"
	"strconv"
	"strings"

	"github.com/gin-gonic/gin"
	"mini-scada/internal/importer/tabular"
)

// readBoundedFile reads at most limit bytes from r.
func readBoundedFile(r io.Reader, limit int64) ([]byte, error) {
	data, err := io.ReadAll(io.LimitReader(r, limit+1))
	if err != nil {
		return nil, err
	}
	if int64(len(data)) > limit {
		return nil, errBoundedTooLarge
	}
	return data, nil
}

var errBoundedTooLarge = io.ErrUnexpectedEOF

// connectionTemplateImport adapts HT Modbus TCP通道导入.xlsx into connection
// create rows. Preview is stateless: the operator confirms by posting the
// selected rows back, and every row is validated again on commit (duplicate
// names skip instead of overwriting).
type connectionImportRow struct {
	Name      string `json:"name"`
	Host      string `json:"host"`
	Port      int    `json:"port"`
	TimeoutMS int    `json:"timeoutMs"`
	Enabled   bool   `json:"enabled"`
	Group     string `json:"group,omitempty"`
	Status    string `json:"status"`
	Message   string `json:"message,omitempty"`
}

type connectionImportReport struct {
	Rows   []connectionImportRow `json:"rows"`
	Issues []TemplateIssue       `json:"issues,omitempty"`
	Errors int                   `json:"errors"`
	Ready  bool                  `json:"ready"`
}

// previewConnectionImport parses one workbook and returns the create plan.
func (s *server) previewConnectionImport(c *gin.Context) {
	c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, maxPointCSV+(1<<20))
	file, _, e := c.Request.FormFile("file")
	if c.Request.MultipartForm != nil {
		defer c.Request.MultipartForm.RemoveAll()
	}
	if e != nil {
		fail(c, 400, "VALIDATION_ERROR", "请选择不超过 4 MiB 的 XLSX 通道模板")
		return
	}
	defer file.Close()
	data, e := readBoundedFile(file, maxPointCSV)
	if e != nil {
		fail(c, 400, "VALIDATION_ERROR", "文件读取失败或过大")
		return
	}
	rows, e := pointXLSXRows(data)
	if e != nil {
		fail(c, 400, "VALIDATION_ERROR", xlsxParseFailureMessage)
		return
	}
	if len(rows) == 0 || tabular.Detect(rows[0]) != tabular.KindHTModbusChannel {
		fail(c, 400, "VALIDATION_ERROR", "该文件不是HT Modbus TCP 通道导入模板")
		return
	}
	specs, issues := tabular.ParseHTModbusChannels(rows[1:])
	report := connectionImportReport{Rows: make([]connectionImportRow, 0, len(specs))}
	for _, spec := range specs {
		row := connectionImportRow{Name: spec.Name, Host: "", Port: 0, Enabled: spec.Enabled, Group: spec.Group, Status: "ready"}
		host, portText, ok := strings.Cut(spec.Address, ":")
		port, convErr := strconv.Atoi(portText)
		if !ok || strings.TrimSpace(host) == "" || convErr != nil || port < 1 || port > 65535 {
			row.Status = "error"
			row.Message = "主站地址无效：" + spec.Address
			report.Errors++
		} else {
			row.Host = host
			row.Port = port
		}
		// 读超时(ms) 本身即毫秒单位，直接映射为 timeoutMs；范围沿用连接校验。
		timeout := 500
		if spec.ReadMS != "" {
			if v, err := strconv.Atoi(strings.TrimSpace(spec.ReadMS)); err == nil && v >= 1 && v <= 30000 {
				timeout = v
			} else {
				row.Status = "error"
				row.Message = "读超时(ms) 无效：" + spec.ReadMS
				report.Errors++
			}
		}
		row.TimeoutMS = timeout
		report.Rows = append(report.Rows, row)
	}
	for _, is := range issues {
		report.Issues = append(report.Issues, TemplateIssue{Row: is.Row, Column: is.Column, Level: is.Level, Code: is.Code, Message: is.Message})
	}
	report.Ready = report.Errors == 0 && len(report.Rows) > 0
	ok(c, gin.H{"rows": report.Rows, "issues": report.Issues, "errors": report.Errors, "ready": report.Ready, "template": string(tabular.KindHTModbusChannel)})
}

// commitConnectionImport creates the confirmed rows as modbus_tcp connections.
// Duplicate names are skipped (never overwritten) and reported per row.
func (s *server) commitConnectionImport(c *gin.Context) {
	c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, 256<<10)
	var request struct {
		Rows []connectionImportRow `json:"rows"`
	}
	body, e := readBoundedFile(c.Request.Body, 256<<10)
	if e != nil || json.Unmarshal(body, &request) != nil || len(request.Rows) == 0 || len(request.Rows) > 200 {
		fail(c, 400, "VALIDATION_ERROR", "确认参数无效")
		return
	}
	results := make([]connectionImportRow, 0, len(request.Rows))
	created, skipped := 0, 0
	for _, row := range request.Rows {
		out := row
		name := strings.TrimSpace(row.Name)
		if name == "" || len(name) > 120 || strings.TrimSpace(row.Host) == "" || len(row.Host) > 253 || row.Port < 1 || row.Port > 65535 || row.TimeoutMS < 1 || row.TimeoutMS > 30000 {
			out.Status = "error"
			out.Message = "行数据无效"
			skipped++
			results = append(results, out)
			continue
		}
		var exists int
		if err := s.db.QueryRowContext(c.Request.Context(), "SELECT count(*) FROM connections WHERE name=?", name).Scan(&exists); err != nil {
			fail(c, 500, "INTERNAL_ERROR", "检查连接名称失败")
			return
		}
		if exists != 0 {
			out.Status = "skipped"
			out.Message = "连接名称已存在，已跳过"
			skipped++
			results = append(results, out)
			continue
		}
		options, _ := json.Marshal(struct {
			Host      string `json:"host"`
			Port      int    `json:"port"`
			TimeoutMS int    `json:"timeoutMs"`
		}{row.Host, row.Port, row.TimeoutMS})
		id := random(16)
		if _, err := s.db.ExecContext(c.Request.Context(), "INSERT INTO connections(id,name,protocol,description,options_json,secret_blob,created_ms,updated_ms) VALUES(?,?,?,?,?,?,?,?)", id, name, "modbus_tcp", groupDescription(row.Group), string(options), nil, now(), now()); err != nil {
			out.Status = "error"
			out.Message = "保存失败，连接名称可能重复"
			skipped++
			results = append(results, out)
			continue
		}
		out.Status = "committed"
		created++
		results = append(results, out)
	}
	ok(c, gin.H{"created": created, "skipped": skipped, "results": results})
}

func groupDescription(group string) string {
	group = strings.TrimSpace(group)
	if group == "" {
		return ""
	}
	return "分组：" + group
}
