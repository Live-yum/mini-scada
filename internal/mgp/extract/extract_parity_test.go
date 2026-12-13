package extract

import (
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"sort"
	"testing"

	"mini-scada/internal/mgp/internal/golden"
)

// TestExtractPointsParity 对照 Python 参考转换器的候选点输出。
func TestExtractPointsParity(t *testing.T) {
	root := "../testdata/golden"
	entries, err := os.ReadDir(root)
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, entry := range entries {
		if entry.IsDir() {
			names = append(names, entry.Name())
		}
	}
	sort.Strings(names)
	if len(names) == 0 {
		t.Fatal("未找到参考数据")
	}
	for _, name := range names {
		name := name
		t.Run(name, func(t *testing.T) {
			graph, err := golden.LoadMap(filepath.Join(root, name, "analyze.json"))
			if err != nil {
				t.Fatal(err)
			}
			points, issues, err := ExtractPoints(graph)
			if err != nil {
				t.Fatalf("ExtractPoints: %v", err)
			}
			raw, err := json.Marshal(map[string]any{"points": points, "issues": issues})
			if err != nil {
				t.Fatal(err)
			}
			var got any
			if err := json.Unmarshal(raw, &got); err != nil {
				t.Fatal(err)
			}
			want, err := golden.Load(filepath.Join(root, name, "candidates.json"))
			if err != nil {
				t.Fatal(err)
			}
			if !reflect.DeepEqual(got, want) {
				t.Fatalf("候选点输出与参考不一致\nGo: %s\n参考: %s", truncate(raw), truncateMust(want))
			}
		})
	}
}

func truncate(raw []byte) string {
	if len(raw) > 3000 {
		return string(raw[:3000]) + "..."
	}
	return string(raw)
}

func truncateMust(value any) string {
	raw, err := json.Marshal(value)
	if err != nil {
		return err.Error()
	}
	return truncate(raw)
}

// 真实 MGP 候选点参考数据通过环境变量启用：
//
//	MINISCADA_MGP_GOLDEN_DIR=<仓库>/.tmp/mgp-golden/analyze-real
func TestExtractPointsParityReal(t *testing.T) {
	rootDir := os.Getenv("MINISCADA_MGP_GOLDEN_DIR")
	if rootDir == "" {
		t.Skip("设置 MINISCADA_MGP_GOLDEN_DIR 后运行真实 MGP 候选点对照")
	}
	entries, err := os.ReadDir(rootDir)
	if err != nil {
		t.Fatal(err)
	}
	for _, entry := range entries {
		if !entry.IsDir() {
			continue
		}
		name := entry.Name()
		t.Run(name, func(t *testing.T) {
			graph, err := golden.LoadMap(filepath.Join(rootDir, name, "analyze.json"))
			if err != nil {
				t.Fatal(err)
			}
			points, issues, err := ExtractPoints(graph)
			if err != nil {
				t.Fatalf("ExtractPoints: %v", err)
			}
			raw, err := json.Marshal(map[string]any{"points": points, "issues": issues})
			if err != nil {
				t.Fatal(err)
			}
			var got any
			if err := json.Unmarshal(raw, &got); err != nil {
				t.Fatal(err)
			}
			want, err := golden.Load(filepath.Join(rootDir, name, "candidates.json"))
			if err != nil {
				t.Fatal(err)
			}
			if !reflect.DeepEqual(got, want) {
				t.Fatalf("真实 MGP 候选点输出与参考不一致\nGo: %s\n参考: %s", truncate(raw), truncateMust(want))
			}
		})
	}
}
