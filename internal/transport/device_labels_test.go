package transport

import (
	"encoding/json"
	"fmt"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
)

// 设备标签测试使用的连接 ID（32 位小写 hex，与 API 契约一致）。
const (
	deviceLabelConnA = "0123456789abcdef0123456789abcdef"
	deviceLabelConnB = "ffffffffffffffffffffffffffffffff"
)

// seedDeviceLabelConnections 预置两条连接，满足 points.connection_id 外键。
func seedDeviceLabelConnections(t *testing.T, s *server) {
	t.Helper()
	for _, id := range []string{deviceLabelConnA, deviceLabelConnB} {
		if _, e := s.db.Exec(`INSERT INTO connections(id,name,protocol,options_json,created_ms,updated_ms) VALUES(?,?,'simulator','{}',0,0)`, id, "连接-"+id[:8]); e != nil {
			t.Fatalf("insert connection %s: %v", id, e)
		}
	}
}

// insertDeviceLabelPoint 直接写入测点，绕开创建/批量接口的采集器同步副作用，
// 以便精确控制设备标签、归档标志与 updated_ms。所有 NOT NULL 列均显式赋值。
func insertDeviceLabelPoint(t *testing.T, s *server, id, conn, label string, archived bool, updatedMS int64) {
	t.Helper()
	archivedFlag := 0
	if archived {
		archivedFlag = 1
	}
	if _, e := s.db.Exec(`INSERT INTO points(id,connection_id,code,name,device_label,source_key,source_json,type,archived,created_ms,updated_ms) VALUES(?,?,?,?,?,?,?,?,?,?,?)`,
		id, conn, id, "测点-"+id, label, "dev://"+id, `{"kind":"constant","value":1}`, "float64", archivedFlag, updatedMS, updatedMS); e != nil {
		t.Fatalf("insert point %s: %v", id, e)
	}
}

// pointListBody 只解码本组测试关心的字段。DeviceLabel 使用指针，用于区分
// “响应中缺少该字段”与“字段存在但为空字符串”。
type pointListBody struct {
	Data struct {
		Items []struct {
			ID          string  `json:"id"`
			DeviceLabel *string `json:"deviceLabel"`
			Archived    bool    `json:"archived"`
		} `json:"items"`
		Total    int `json:"total"`
		Page     int `json:"page"`
		PageSize int `json:"pageSize"`
	} `json:"data"`
}

// TestPointListDeviceLabelFieldAndFilter 覆盖 GET /api/v1/points 的向后兼容新增：
// 每个 item 返回 deviceLabel（空串照常）、deviceLabel 精确过滤、与既有筛选/归档
// 组合、UTF-8 与 120 字节边界，以及超长/NUL/非法 UTF-8/重复参数返回 400。
func TestPointListDeviceLabelFieldAndFilter(t *testing.T) {
	s, _, call := newA3Server(t)
	seedDeviceLabelConnections(t, s)
	insertDeviceLabelPoint(t, s, "p1", deviceLabelConnA, "TI-100", false, 1000)
	insertDeviceLabelPoint(t, s, "p2", deviceLabelConnA, "TI-100", false, 2000)
	insertDeviceLabelPoint(t, s, "p3", deviceLabelConnA, "", false, 3000)
	insertDeviceLabelPoint(t, s, "p4", deviceLabelConnA, "泵-1", false, 4000)
	insertDeviceLabelPoint(t, s, "p5", deviceLabelConnA, "TI-100", true, 5000)
	insertDeviceLabelPoint(t, s, "p6", deviceLabelConnB, "TI-100", false, 6000)
	boundary := strings.Repeat("标", 40) // 40 个汉字 = 120 字节，恰为上限
	insertDeviceLabelPoint(t, s, "p7", deviceLabelConnB, boundary, false, 7000)

	list := func(path string) (int, string, pointListBody) {
		w := call("GET", path, nil, "")
		var body pointListBody
		if w.Code == 200 {
			if e := json.Unmarshal(w.Body.Bytes(), &body); e != nil {
				t.Fatalf("invalid list JSON for %s: %v", path, e)
			}
		}
		return w.Code, w.Body.String(), body
	}

	// 默认列表：每个 item 都带 deviceLabel；未设置标签返回空字符串而非缺字段。
	code, raw, all := list("/points?pageSize=200")
	if code != 200 || all.Data.Total != 6 || len(all.Data.Items) != 6 {
		t.Fatalf("default list: %d total=%d %s", code, all.Data.Total, raw)
	}
	labels := map[string]*string{}
	archived := map[string]bool{}
	for _, it := range all.Data.Items {
		labels[it.ID] = it.DeviceLabel
		archived[it.ID] = it.Archived
	}
	for _, id := range []string{"p1", "p2", "p6"} {
		if labels[id] == nil || *labels[id] != "TI-100" {
			t.Fatalf("item %s deviceLabel: %s", id, raw)
		}
	}
	if labels["p3"] == nil || *labels["p3"] != "" {
		t.Fatalf("未设置设备标签必须返回空字符串: %s", raw)
	}
	if labels["p4"] == nil || *labels["p4"] != "泵-1" {
		t.Fatalf("中文设备标签: %s", raw)
	}
	if labels["p7"] == nil || *labels["p7"] != boundary {
		t.Fatalf("120 字节设备标签: %s", raw)
	}
	if archived["p5"] {
		t.Fatalf("默认列表不应包含归档测点: %s", raw)
	}

	// 精确过滤：TI-10 不能前缀命中 TI-100。
	code, raw, filtered := list("/points?pageSize=200&deviceLabel=TI-100")
	if code != 200 || filtered.Data.Total != 3 {
		t.Fatalf("deviceLabel filter: %d total=%d %s", code, filtered.Data.Total, raw)
	}
	for _, it := range filtered.Data.Items {
		if it.DeviceLabel == nil || *it.DeviceLabel != "TI-100" {
			t.Fatalf("filter 返回了错误标签: %s", raw)
		}
	}
	code, raw, exact := list("/points?deviceLabel=TI-10")
	if code != 200 || exact.Data.Total != 0 {
		t.Fatalf("前缀不应命中: %d total=%d %s", code, exact.Data.Total, raw)
	}

	// 空串过滤只命中未设置设备标签的测点（设备视图“未设置设备”）。
	code, raw, blank := list("/points?deviceLabel=")
	if code != 200 || blank.Data.Total != 1 || len(blank.Data.Items) != 1 || blank.Data.Items[0].ID != "p3" {
		t.Fatalf("empty deviceLabel filter: %d %+v %s", code, blank.Data, raw)
	}
	// 中文标签走 URL 编码；120 字节边界值在上限内必须可用。
	code, raw, chinese := list("/points?deviceLabel=" + url.QueryEscape("泵-1"))
	if code != 200 || chinese.Data.Total != 1 || chinese.Data.Items[0].ID != "p4" {
		t.Fatalf("中文 deviceLabel filter: %d %s", code, raw)
	}
	code, raw, bounded := list("/points?deviceLabel=" + url.QueryEscape(boundary))
	if code != 200 || bounded.Data.Total != 1 || bounded.Data.Items[0].ID != "p7" {
		t.Fatalf("120 字节 deviceLabel filter: %d %s", code, raw)
	}

	// 与 includeArchived、q、type 组合时保持既有 AND 语义。
	code, raw, withArchived := list("/points?pageSize=200&includeArchived=1&deviceLabel=TI-100")
	if code != 200 || withArchived.Data.Total != 4 {
		t.Fatalf("includeArchived 组合: %d total=%d %s", code, withArchived.Data.Total, raw)
	}
	foundArchived := false
	for _, it := range withArchived.Data.Items {
		if it.ID == "p5" && it.Archived {
			foundArchived = true
		}
	}
	if !foundArchived {
		t.Fatalf("includeArchived=1 应包含归档测点: %s", raw)
	}
	code, raw, combo := list("/points?deviceLabel=TI-100&q=p1")
	if code != 200 || combo.Data.Total != 1 || combo.Data.Items[0].ID != "p1" {
		t.Fatalf("q 组合: %d %s", code, raw)
	}
	code, raw, typed := list("/points?pageSize=200&deviceLabel=TI-100&type=float64")
	if code != 200 || typed.Data.Total != 3 {
		t.Fatalf("type 组合: %d %s", code, raw)
	}

	// 非法参数：超长、超 120 字节的多字节值、NUL、非法 UTF-8、重复参数。
	for _, bad := range []string{
		"/points?deviceLabel=" + strings.Repeat("a", 121),
		"/points?deviceLabel=" + url.QueryEscape(strings.Repeat("标", 40)+"a"),
		"/points?deviceLabel=%00",
		"/points?deviceLabel=%FF",
		"/points?deviceLabel=a&deviceLabel=b",
	} {
		code, raw, _ = list(bad)
		if code != 400 || !strings.Contains(raw, `"field":"deviceLabel"`) {
			t.Fatalf("非法过滤条件 %q: %d %s", bad, code, raw)
		}
	}
}

// deviceLabelsBody 是设备标签聚合响应的解码结构。
type deviceLabelsBody struct {
	Data struct {
		Items []struct {
			Label           string `json:"label"`
			Count           int    `json:"count"`
			ConnectionCount int    `json:"connectionCount"`
			LastUpdatedMs   int64  `json:"lastUpdatedMs"`
		} `json:"items"`
		Total    int `json:"total"`
		Page     int `json:"page"`
		PageSize int `json:"pageSize"`
	} `json:"data"`
}

// TestDeviceLabelsAggregationQueryAndPaging 覆盖 GET /api/v1/points/device-labels：
// archived=0 且 device_label<>” 的聚合口径、count/connectionCount/lastUpdatedMs、
// label 字典序、q 子串（含 % 字面量）、分页默认值/上限与非法参数 400。
func TestDeviceLabelsAggregationQueryAndPaging(t *testing.T) {
	s, _, call := newA3Server(t)
	seedDeviceLabelConnections(t, s)
	insertDeviceLabelPoint(t, s, "d1", deviceLabelConnA, "泵-1", false, 1000)
	insertDeviceLabelPoint(t, s, "d2", deviceLabelConnA, "泵-1", false, 5000)
	insertDeviceLabelPoint(t, s, "d3", deviceLabelConnB, "泵-1", false, 3000)
	insertDeviceLabelPoint(t, s, "d4", deviceLabelConnA, "TI-100", false, 2000)
	insertDeviceLabelPoint(t, s, "d5", deviceLabelConnB, "TI-100", false, 4000)
	insertDeviceLabelPoint(t, s, "d6", deviceLabelConnA, "", false, 6000)
	insertDeviceLabelPoint(t, s, "d7", deviceLabelConnA, "已归档设备", true, 9000)
	insertDeviceLabelPoint(t, s, "d8", deviceLabelConnA, "A%_B", false, 7000)

	labels := func(path string) (int, string, deviceLabelsBody) {
		w := call("GET", path, nil, "")
		var body deviceLabelsBody
		if w.Code == 200 {
			if e := json.Unmarshal(w.Body.Bytes(), &body); e != nil {
				t.Fatalf("invalid device-labels JSON for %s: %v", path, e)
			}
		}
		return w.Code, w.Body.String(), body
	}

	code, raw, page := labels("/points/device-labels")
	if code != 200 || page.Data.Total != 3 || page.Data.Page != 1 || page.Data.PageSize != 50 || len(page.Data.Items) != 3 {
		t.Fatalf("默认聚合: %d %+v %s", code, page.Data, raw)
	}
	// 按 label 字典序排序，且空标签/归档标签不参与聚合。
	wantOrder := []string{"A%_B", "TI-100", "泵-1"}
	byLabel := map[string]struct {
		count, conns int
		last         int64
	}{}
	for i, it := range page.Data.Items {
		if it.Label != wantOrder[i] {
			t.Fatalf("排序: 第 %d 项为 %q，期望 %q（%s）", i, it.Label, wantOrder[i], raw)
		}
		byLabel[it.Label] = struct {
			count, conns int
			last         int64
		}{it.Count, it.ConnectionCount, it.LastUpdatedMs}
	}
	if got := byLabel["TI-100"]; got.count != 2 || got.conns != 2 || got.last != 4000 {
		t.Fatalf("TI-100 聚合: %+v", got)
	}
	if got := byLabel["泵-1"]; got.count != 3 || got.conns != 2 || got.last != 5000 {
		t.Fatalf("泵-1 聚合: %+v", got)
	}
	if got := byLabel["A%_B"]; got.count != 1 || got.conns != 1 || got.last != 7000 {
		t.Fatalf("A%%_B 聚合: %+v", got)
	}

	// q 为子串过滤；ASCII 大小写与 points 列表一致做折叠，% 按字面量处理。
	code, raw, lower := labels("/points/device-labels?q=ti")
	if code != 200 || lower.Data.Total != 1 || lower.Data.Items[0].Label != "TI-100" {
		t.Fatalf("q 大小写: %d %+v %s", code, lower.Data, raw)
	}
	code, raw, substring := labels("/points/device-labels?q=" + url.QueryEscape("泵"))
	if code != 200 || substring.Data.Total != 1 || substring.Data.Items[0].Count != 3 {
		t.Fatalf("q 子串: %d %+v %s", code, substring.Data, raw)
	}
	code, raw, literal := labels("/points/device-labels?q=" + url.QueryEscape("%"))
	if code != 200 || literal.Data.Total != 1 || literal.Data.Items[0].Label != "A%_B" {
		t.Fatalf("q 通配符必须按字面量: %d %+v %s", code, literal.Data, raw)
	}
	// 无命中的 q 返回空数组（不是 null）且 total=0。
	code, raw, none := labels("/points/device-labels?q=" + url.QueryEscape("不存在"))
	if code != 200 || none.Data.Total != 0 || len(none.Data.Items) != 0 || !strings.Contains(raw, `"items":[]`) {
		t.Fatalf("无命中: %d %s", code, raw)
	}

	// 分页：pageSize=2&page=2 取第二个标签；越界页返回空数组但 total 不变。
	code, raw, second := labels("/points/device-labels?pageSize=2&page=2")
	if code != 200 || second.Data.Total != 3 || len(second.Data.Items) != 1 || second.Data.Items[0].Label != "泵-1" || second.Data.Page != 2 || second.Data.PageSize != 2 {
		t.Fatalf("分页: %d %+v %s", code, second.Data, raw)
	}
	code, raw, beyond := labels("/points/device-labels?pageSize=1&page=4")
	if code != 200 || beyond.Data.Total != 3 || len(beyond.Data.Items) != 0 {
		t.Fatalf("越界分页: %d %+v %s", code, beyond.Data, raw)
	}

	// 非法参数：页码/每页数量/搜索词均返回 400 并带字段详情。
	for _, bad := range []struct {
		path  string
		field string
	}{
		{"/points/device-labels?page=0", "page"},
		{"/points/device-labels?page=1000001", "page"},
		{"/points/device-labels?page=abc", "page"},
		{"/points/device-labels?pageSize=0", "pageSize"},
		{"/points/device-labels?pageSize=201", "pageSize"},
		{"/points/device-labels?pageSize=abc", "pageSize"},
		{"/points/device-labels?q=" + strings.Repeat("a", 121), "q"},
		{"/points/device-labels?q=%00", "q"},
		{"/points/device-labels?q=%FF", "q"},
		{"/points/device-labels?q=a&q=b", "q"},
	} {
		code, raw, _ = labels(bad.path)
		if code != 400 || !strings.Contains(raw, `"field":"`+bad.field+`"`) {
			t.Fatalf("非法参数 %q: %d %s", bad.path, code, raw)
		}
	}
}

// TestBatchDeviceLabelSetClearKeepAndRollback 覆盖 POST /api/v1/points/batch 的
// deviceLabel 语义：设置、空串清空、未提供保持、120 字节边界、非法值 400、
// 版本冲突整体回滚，以及审计仍使用既有 point_batch 词表。
func TestBatchDeviceLabelSetClearKeepAndRollback(t *testing.T) {
	s, _, call := newA3Server(t)
	seedDeviceLabelConnections(t, s)
	insertDeviceLabelPoint(t, s, "b1", deviceLabelConnA, "OLD-1", false, 1000)
	insertDeviceLabelPoint(t, s, "b2", deviceLabelConnA, "OLD-2", false, 2000)

	batch := func(body map[string]any) (int, string) {
		w := call("POST", "/points/batch", body, "csrf")
		return w.Code, w.Body.String()
	}
	row := func(id string) (label string, version int, enabled int) {
		if e := s.db.QueryRow(`SELECT device_label,version,enabled FROM points WHERE id=?`, id).Scan(&label, &version, &enabled); e != nil {
			t.Fatalf("read point %s: %v", id, e)
		}
		return label, version, enabled
	}

	// 1) 设置标签：只传 deviceLabel + 版本，其余字段不变。
	code, raw := batch(map[string]any{"points": []any{map[string]any{"id": "b1", "version": 1}}, "deviceLabel": "TI-200"})
	if code != 200 || !strings.Contains(raw, `"updated":1`) {
		t.Fatalf("设置标签: %d %s", code, raw)
	}
	if label, version, _ := row("b1"); label != "TI-200" || version != 2 {
		t.Fatalf("设置后 b1: %q v%d", label, version)
	}
	if label, version, _ := row("b2"); label != "OLD-2" || version != 1 {
		t.Fatalf("未选中 b2 不应变化: %q v%d", label, version)
	}

	// 2) 空串清空：存空字符串而不是 NULL。
	code, raw = batch(map[string]any{"points": []any{map[string]any{"id": "b1", "version": 2}}, "deviceLabel": ""})
	if code != 200 {
		t.Fatalf("清空标签: %d %s", code, raw)
	}
	if label, version, _ := row("b1"); label != "" || version != 3 {
		t.Fatalf("清空后 b1: %q v%d", label, version)
	}
	var isNull int
	if e := s.db.QueryRow(`SELECT device_label IS NULL FROM points WHERE id='b1'`).Scan(&isNull); e != nil || isNull != 0 {
		t.Fatalf("清空必须写入空字符串而非 NULL: null=%d err=%v", isNull, e)
	}

	// 3) 未提供 deviceLabel 时保持原值（与 enabled 等字段同时提交）。
	code, raw = batch(map[string]any{"points": []any{map[string]any{"id": "b1", "version": 3}}, "enabled": false})
	if code != 200 {
		t.Fatalf("未提供标签: %d %s", code, raw)
	}
	if label, version, enabled := row("b1"); label != "" || version != 4 || enabled != 0 {
		t.Fatalf("未提供标签应保持原值: %q v%d enabled=%d", label, version, enabled)
	}

	// 4) 120 字节边界值可写入（40 个三字节汉字）。
	boundary := strings.Repeat("标", 40)
	code, raw = batch(map[string]any{"points": []any{map[string]any{"id": "b1", "version": 4}}, "deviceLabel": boundary})
	if code != 200 {
		t.Fatalf("120 字节标签: %d %s", code, raw)
	}
	if label, version, _ := row("b1"); label != boundary || version != 5 {
		t.Fatalf("120 字节标签写入: %q v%d", label, version)
	}

	// 5) 版本冲突整体回滚：b2 版本过期，b1 的标签更新也必须回滚。
	code, raw = batch(map[string]any{
		"points":      []any{map[string]any{"id": "b1", "version": 5}, map[string]any{"id": "b2", "version": 99}},
		"deviceLabel": "SHOULD-NOT-APPLY",
	})
	if code != 409 {
		t.Fatalf("版本冲突: %d %s", code, raw)
	}
	if label, version, _ := row("b1"); label != boundary || version != 5 {
		t.Fatalf("冲突后 b1 必须回滚: %q v%d", label, version)
	}
	if label, version, _ := row("b2"); label != "OLD-2" || version != 1 {
		t.Fatalf("冲突后 b2 不应变化: %q v%d", label, version)
	}

	// 6) 非法值：超长、NUL、无任何字段均 400，且不改变数据。
	for _, bad := range []map[string]any{
		{"points": []any{map[string]any{"id": "b1", "version": 5}}, "deviceLabel": strings.Repeat("a", 121)},
		{"points": []any{map[string]any{"id": "b1", "version": 5}}, "deviceLabel": strings.Repeat("标", 40) + "a"},
		{"points": []any{map[string]any{"id": "b1", "version": 5}}, "deviceLabel": "\x00"},
		{"points": []any{map[string]any{"id": "b1", "version": 5}}},
	} {
		if code, raw = batch(bad); code != 400 {
			t.Fatalf("非法批量参数 %v: %d %s", bad, code, raw)
		}
	}
	if label, version, _ := row("b1"); label != boundary || version != 5 {
		t.Fatalf("非法参数不应写入: %q v%d", label, version)
	}

	// 7) 审计词表不新增：设备标签批量仍记为既有 point_batch/point，只读聚合端点不入表。
	var audited int
	if e := s.db.QueryRow(`SELECT count(*) FROM audit_logs WHERE action='point_batch' AND object_type='point' AND outcome='success'`).Scan(&audited); e != nil || audited < 1 {
		t.Fatalf("审计 point_batch 记录: n=%d err=%v", audited, e)
	}
	if _, ok := auditActions["POST /api/v1/points/batch"]; !ok {
		t.Fatal("既有 point_batch 审计词表不得删除")
	}
	if _, ok := auditActions["GET /api/v1/points/device-labels"]; ok {
		t.Fatal("设备标签聚合为只读 GET，不应新增审计词表")
	}
}

// 保证 httptest 与 testing 的引用在测试文件中被明确使用（防止未来删改用例后
// 出现未使用导入）。这两个包由调用 helper 间接返回类型使用。
var (
	_ = httptest.NewRecorder
	_ = testing.Short
)

func TestDeviceLabelsGlobalSortAndDeepPages(t *testing.T) {
	s, _, call := newA3Server(t)
	seedDeviceLabelConnections(t, s)
	for i := 1; i <= 251; i++ {
		id := fmt.Sprintf("fixture-%03d", i)
		insertDeviceLabelPoint(t, s, id, deviceLabelConnA, id, false, 1000)
	}
	insertDeviceLabelPoint(t, s, "extra", deviceLabelConnB, "fixture-251", false, 2000)
	read := func(query string) deviceLabelsBody {
		t.Helper()
		w := call("GET", "/points/device-labels?"+query, nil, "")
		var out deviceLabelsBody
		if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &out) != nil {
			t.Fatalf("query %s: %d %s", query, w.Code, w.Body.String())
		}
		return out
	}
	seen := map[string]bool{}
	for page := 1; page <= 6; page++ {
		data := read(fmt.Sprintf("sort=points&page=%d", page)).Data
		if data.Total != 251 || data.Page != page || len(data.Items) == 0 {
			t.Fatalf("incorrect page: %+v", data)
		}
		for j, item := range data.Items {
			pos := 50*(page-1) + j
			want := fmt.Sprintf("fixture-%03d", pos)
			if pos == 0 {
				want = "fixture-251"
			}
			if item.Label != want || seen[item.Label] {
				t.Fatalf("position %d got %s, want %s", pos, item.Label, want)
			}
			seen[item.Label] = true
		}
	}
	if len(seen) != 251 {
		t.Fatalf("got %d unique labels", len(seen))
	}
	last := read("sort=label&q=FIXTURE&page=6").Data
	if len(last.Items) != 1 || last.Items[0].Label != "fixture-251" || last.Items[0].Count != 2 {
		t.Fatalf("final page: %+v", last)
	}
	for _, query := range []string{"sort=", "sort=other", "sort=label&sort=points"} {
		w := call("GET", "/points/device-labels?"+query, nil, "")
		if w.Code != 400 {
			t.Fatalf("invalid sort %s: %d", query, w.Code)
		}
	}
}
