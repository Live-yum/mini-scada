package parse

import (
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"sort"
	"strings"
	"testing"

	"mini-scada/internal/mgp/internal/golden"
)

// TestAnalyzeParity 对照 Python 参考转换器 analyze_file 的输出。
func TestAnalyzeParity(t *testing.T) {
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
			mgpPath := filepath.Join("..", "testdata", "fixtures", name+".mgp")
			source, err := os.ReadFile(mgpPath)
			if err != nil {
				t.Fatalf("fixture 不存在: %v", err)
			}
			got, err := Analyze(source)
			if err != nil {
				t.Fatalf("Analyze: %v", err)
			}
			gotJSON, err := json.Marshal(got)
			if err != nil {
				t.Fatal(err)
			}
			var gotValue any
			if err := json.Unmarshal(gotJSON, &gotValue); err != nil {
				t.Fatal(err)
			}
			want, err := golden.Load(filepath.Join(root, name, "analyze.json"))
			if err != nil {
				t.Fatal(err)
			}
			if !reflect.DeepEqual(gotValue, want) {
				t.Fatalf("analyze 输出与参考不一致\nGo: %s\n参考: %s", truncateJSON(gotJSON), truncateJSONMust(want))
			}
		})
	}
}

func truncateJSON(raw []byte) string {
	text := string(raw)
	if len(text) > 4000 {
		return text[:4000] + "..."
	}
	return text
}

func truncateJSONMust(value any) string {
	raw, err := json.Marshal(value)
	if err != nil {
		return err.Error()
	}
	text := string(raw)
	if len(text) > 4000 {
		return text[:4000] + "..."
	}
	return text
}

// 真实 MGP 参考数据通过环境变量启用（数据量大，不入库）：
//
//	MINISCADA_MGP_GOLDEN_DIR=<仓库>/.tmp/mgp-golden/analyze-real
//	MINISCADA_MGP_DIR=<真实 MGP 目录>
func TestAnalyzeParityReal(t *testing.T) {
	goldenDir := os.Getenv("MINISCADA_MGP_GOLDEN_DIR")
	mgpDir := os.Getenv("MINISCADA_MGP_DIR")
	if goldenDir == "" || mgpDir == "" {
		t.Skip("设置 MINISCADA_MGP_GOLDEN_DIR 与 MINISCADA_MGP_DIR 后运行真实 MGP 对照")
	}
	entries, err := os.ReadDir(goldenDir)
	if err != nil {
		t.Fatal(err)
	}
	mgpFiles := map[string]string{}
	_ = filepath.WalkDir(mgpDir, func(path string, entry os.DirEntry, err error) error {
		if err == nil && !entry.IsDir() && strings.EqualFold(filepath.Ext(path), ".mgp") {
			mgpFiles[strings.TrimSuffix(entry.Name(), filepath.Ext(entry.Name()))] = path
		}
		return nil
	})
	for _, entry := range entries {
		if !entry.IsDir() {
			continue
		}
		name := entry.Name()
		t.Run(name, func(t *testing.T) {
			mgpPath, ok := mgpFiles[name]
			if !ok {
				t.Skip("未找到对应 MGP 文件")
			}
			source, err := os.ReadFile(mgpPath)
			if err != nil {
				t.Fatal(err)
			}
			got, err := Analyze(source)
			if err != nil {
				t.Fatalf("Analyze: %v", err)
			}
			gotJSON, err := json.Marshal(got)
			if err != nil {
				t.Fatal(err)
			}
			var gotValue any
			if err := json.Unmarshal(gotJSON, &gotValue); err != nil {
				t.Fatal(err)
			}
			want, err := golden.Load(filepath.Join(goldenDir, name, "analyze.json"))
			if err != nil {
				t.Fatal(err)
			}
			if !reflect.DeepEqual(gotValue, want) {
				t.Fatalf("真实 MGP analyze 输出与参考不一致\nGo: %s\n参考: %s", truncateJSON(gotJSON), truncateJSONMust(want))
			}
		})
	}
}
