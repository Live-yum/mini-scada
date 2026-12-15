package transport

import (
	"strings"
	"unicode/utf8"

	"github.com/gin-gonic/gin"
)

// maxDeviceLabelBytes 是设备标签允许的最大 UTF-8 字节数。标签按数据库列
// points.device_label 原样保存，不新增设备实体，也不改动 schema。
const maxDeviceLabelBytes = 120

// validDeviceLabelText 报告 s 是否满足设备标签文本约束：UTF-8 合法、不含 NUL、
// 字节数不超过 120。空字符串合法，表示“未设置设备标签/清空标签”。
func validDeviceLabelText(s string) bool {
	return len(s) <= maxDeviceLabelBytes && utf8.ValidString(s) && !strings.ContainsRune(s, '\x00')
}

// deviceLabels 返回设备标签聚合视图（GET /api/v1/points/device-labels）。
// 只统计未归档且 device_label 非空的测点：每个标签给出测点数、涉及连接数与
// 最近更新时间（max(updated_ms)）。列表按标签字典序稳定排序，支持 q 子串过滤
// 与分页（默认 1/50，pageSize 上限 200）；sort=points 按测点数降序。
func (s *server) deviceLabels(c *gin.Context) {
	page, size, valid := paginationWith(c, 50)
	if !valid {
		return
	}
	order := "device_label"
	sorts, hasSort := c.GetQueryArray("sort")
	if hasSort {
		if len(sorts) != 1 || (sorts[0] != "label" && sorts[0] != "points") {
			failFields(c, 400, "VALIDATION_ERROR", "设备排序无效", [2]string{"sort", "invalid"})
			return
		}
		if sorts[0] == "points" {
			order = "count(*) DESC, device_label"
		}
	}
	ctx := c.Request.Context()
	terms, supplied := c.GetQueryArray("q")
	if supplied && (len(terms) != 1 || !validDeviceLabelText(terms[0])) {
		failFields(c, 400, "VALIDATION_ERROR", "设备标签搜索条件无效", [2]string{"q", "invalid"})
		return
	}
	term := ""
	if supplied {
		term = strings.TrimSpace(terms[0])
	}
	// archived=0 与 device_label<>'' 是聚合的固定条件；q 只作为参数拼接，
	// instr 把 %、_ 等字符当字面量处理，不会变成 SQL 通配符。
	where := "archived=0 AND device_label<>''"
	args := []any{}
	if term != "" {
		where += " AND instr(lower(device_label),lower(?))>0"
		args = append(args, term)
	}
	var total int
	if e := s.db.QueryRowContext(ctx, "SELECT count(DISTINCT device_label) FROM points WHERE "+where, args...).Scan(&total); e != nil {
		fail(c, 500, "INTERNAL_ERROR", "读取设备标签失败")
		return
	}
	pageArgs := append(append([]any{}, args...), size, (page-1)*size)
	rows, e := s.db.QueryContext(ctx, "SELECT device_label,count(*),count(DISTINCT connection_id),max(updated_ms) FROM points WHERE "+where+" GROUP BY device_label ORDER BY "+order+" LIMIT ? OFFSET ?", pageArgs...)
	if e != nil {
		fail(c, 500, "INTERNAL_ERROR", "读取设备标签失败")
		return
	}
	defer rows.Close()
	items := []gin.H{}
	for rows.Next() {
		var label string
		var count, connectionCount int
		var lastUpdatedMs int64
		if rows.Scan(&label, &count, &connectionCount, &lastUpdatedMs) != nil {
			fail(c, 500, "INTERNAL_ERROR", "读取设备标签失败")
			return
		}
		items = append(items, gin.H{"label": label, "count": count, "connectionCount": connectionCount, "lastUpdatedMs": lastUpdatedMs})
	}
	if rows.Err() != nil {
		fail(c, 500, "INTERNAL_ERROR", "读取设备标签失败")
		return
	}
	ok(c, gin.H{"items": items, "total": total, "page": page, "pageSize": size})
}

// A connection may expose several device labels. Unlabelled points belong
// to the connection itself, including generated simulator points.
func (s *server) bindingDevices(c *gin.Context) {
	rows, err := s.db.QueryContext(c.Request.Context(), `SELECT c.group_name,c.id,c.name,p.device_label
 FROM connections c JOIN points p ON p.connection_id=c.id WHERE p.archived=0
 GROUP BY c.id,p.device_label ORDER BY c.group_name,c.name,c.id,p.device_label`)
	if err != nil {
		fail(c, 500, "INTERNAL_ERROR", "读取设备列表失败")
		return
	}
	defer rows.Close()
	items := []gin.H{}
	for rows.Next() {
		var group, id, name, label string
		if err := rows.Scan(&group, &id, &name, &label); err != nil {
			fail(c, 500, "INTERNAL_ERROR", "读取设备失败")
			return
		}
		items = append(items, gin.H{"group": group, "id": id, "name": name, "label": label})
	}
	if rows.Err() != nil {
		fail(c, 500, "INTERNAL_ERROR", "读取设备列表失败")
		return
	}
	ok(c, gin.H{"items": items})
}
