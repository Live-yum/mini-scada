package historian

// 本文件覆盖 B12 的同毫秒语义：同一测点同一毫秒只保留最后一条记录。
// 真实 IoTDB 集成测试在未配置 MINISCADA_TEST_IOTDB_PORT 时会跳过，这里用
// 纯分组函数固定“最后值覆盖”规则，避免本地/CI 只能依赖外部数据库验证。

import "testing"

const (
	groupTestPointA = "0123456789abcdef0123456789abcdef"
	groupTestPointB = "fedcba9876543210fedcba9876543210"
)

func TestGroupWriteRecordsCollapsesSameMillisecond(t *testing.T) {
	records := []Record{
		{Sample: Sample{PointID: groupTestPointA, Type: "float64", TimeMS: 1000, Quality: "good", Value: 1.0}},
		{Sample: Sample{PointID: groupTestPointA, Type: "float64", TimeMS: 1000, Quality: "good", Value: 42.0}},
		{Sample: Sample{PointID: groupTestPointB, Type: "float64", TimeMS: 1000, Quality: "good", Value: 9.0}},
		{Sample: Sample{PointID: groupTestPointA, Type: "float64", TimeMS: 1001, Quality: "bad", Value: nil}},
	}
	groups, types, collapsed, err := groupWriteRecords(records)
	if err != nil {
		t.Fatalf("groupWriteRecords: %v", err)
	}
	if collapsed != 1 {
		t.Fatalf("collapsed = %d, want 1", collapsed)
	}
	if len(groups) != 2 {
		t.Fatalf("points = %d, want 2", len(groups))
	}
	if types[groupTestPointA] != "float64" || types[groupTestPointB] != "float64" {
		t.Fatalf("types = %#v", types)
	}
	// A 点同毫秒后写的 42 覆盖先写的 1；1001 的 bad 样本独立保留（value=nil）。
	if got := groups[groupTestPointA][1000]; got.Value != 42.0 || got.Quality != "good" {
		t.Fatalf("same-ms last value = %#v, want 42 good", got)
	}
	if got := groups[groupTestPointA][1001]; got.Quality != "bad" || got.Value != nil {
		t.Fatalf("bad sample = %#v", got)
	}
	// 不同测点同一毫秒互不影响。
	if got := groups[groupTestPointB][1000]; got.Value != 9.0 {
		t.Fatalf("other point = %#v", got)
	}
}

func TestGroupWriteRecordsRejectsInvalidBatch(t *testing.T) {
	valid := Sample{PointID: groupTestPointA, Type: "float64", TimeMS: 1000, Quality: "good", Value: 1.0}
	cases := []struct {
		name    string
		records []Record
	}{
		{"非法测点 ID", []Record{{Sample: Sample{PointID: "not-a-point-id", Type: "float64", TimeMS: 1, Quality: "good"}}}},
		{"非法类型", []Record{{Sample: Sample{PointID: groupTestPointA, Type: "decimal", TimeMS: 1, Quality: "good"}}}},
		{"非法质量", []Record{{Sample: Sample{PointID: groupTestPointA, Type: "float64", TimeMS: 1, Quality: "invented"}}}},
		{"同批类型变化", []Record{{Sample: valid}, {Sample: Sample{PointID: groupTestPointA, Type: "int64", TimeMS: 1001, Quality: "good", Value: int64(2)}}}},
		{"值与类型不匹配", []Record{{Sample: Sample{PointID: groupTestPointA, Type: "float64", TimeMS: 1, Quality: "good", Value: "text"}}}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if _, _, _, err := groupWriteRecords(tc.records); err == nil {
				t.Fatalf("非法批次未被拒绝：%#v", tc.records)
			}
		})
	}
}
