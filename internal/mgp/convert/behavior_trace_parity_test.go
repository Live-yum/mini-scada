package convert

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"testing"
)

// TestExportHTBehaviorTraceReal compares exact source paths from the original
// exporter with detailed diagnostics from the Go converter.
// This is separate from strict aggregate warning parity: intentional extra
// safety diagnostics must not make the strict comparison appear identical.
func TestExportHTBehaviorTraceReal(t *testing.T) {
	references := os.Getenv("MINISCADA_MGP_REFERENCE_HT_DIR")
	traces := os.Getenv("MINISCADA_MGP_REFERENCE_TRACE_DIR")
	if traces == "" {
		t.Skip("set MINISCADA_MGP_REFERENCE_TRACE_DIR to run the independent behavior trace")
	}
	if references == "" {
		t.Fatal("MINISCADA_MGP_REFERENCE_HT_DIR must be specified with the trace directory")
	}
	directories, err := os.ReadDir(references)
	if err != nil {
		t.Fatal(err)
	}
	count := 0
	for _, directory := range directories {
		if !directory.IsDir() {
			continue
		}
		name := directory.Name()
		if _, err := os.Stat(filepath.Join(references, name, "analyze.json")); os.IsNotExist(err) {
			continue
		} else if err != nil {
			t.Fatal(err)
		}
		if _, err := os.Stat(filepath.Join(references, name, "meta.json")); err != nil {
			t.Fatalf("reference %s missing meta.json: %v", name, err)
		}
		count++
		file := filepath.Join(traces, name+".json")
		t.Run(name, func(t *testing.T) {
			var trace struct {
				Message     string `json:"message"`
				SourceSHA   string `json:"sourceSha256"`
				AnalyzeSHA  string `json:"analyzeSha256"`
				WarningsSHA string `json:"warningsSha256"`
				Events      []struct {
					Path   string `json:"path"`
					RootID string `json:"rootId"`
				} `json:"events"`
			}
			raw, err := os.ReadFile(file)
			if err != nil {
				t.Fatal(err)
			}
			if err := json.Unmarshal(raw, &trace); err != nil {
				t.Fatal(err)
			}
			const message = "动态、脚本、闪烁及交互未转换"
			if trace.Message != message {
				t.Fatalf("unexpected trace message: %q", trace.Message)
			}
			refDir := filepath.Join(references, name)
			var meta struct {
				SHA string `json:"sha256"`
			}
			metadata, err := os.ReadFile(filepath.Join(refDir, "meta.json"))
			if err != nil {
				t.Fatal(err)
			}
			if err := json.Unmarshal(metadata, &meta); err != nil {
				t.Fatal(err)
			}
			if meta.SHA == "" || trace.SourceSHA != meta.SHA {
				t.Fatal("trace source does not match reference")
			}
			for _, item := range []struct{ name, hash string }{{"analyze.json", trace.AnalyzeSHA}, {"model_warnings.json", trace.WarningsSHA}} {
				data, err := os.ReadFile(filepath.Join(refDir, item.name))
				if err != nil {
					t.Fatal(err)
				}
				if fmt.Sprintf("%x", sha256.Sum256(data)) != item.hash {
					t.Fatalf("trace does not match %s", item.name)
				}
			}
			graph := loadReferenceGraph(t, filepath.Join(refDir, "analyze.json"))
			_, summaries, diagnostics, err := ExportHTDetailedContext(context.Background(), graph)
			if err != nil {
				t.Fatal(err)
			}
			goByPath := map[string]Diagnostic{}
			skipped := map[string]bool{}
			for _, d := range diagnostics {
				if d.Message == message {
					goByPath[d.SourcePath] = d
				}
				if d.Message == "祖先对象未导出，子图元仅保留来源诊断" {
					skipped[d.SourcePath] = true
				}
			}
			pythonByPath := map[string]string{}
			pythonRoots := map[string]bool{}
			for _, event := range trace.Events {
				if event.Path == "" || event.RootID == "" {
					t.Fatalf("invalid Python event: %+v", event)
				}
				if root, exists := pythonByPath[event.Path]; exists && root != event.RootID {
					t.Fatalf("conflicting Python source root for %s", event.Path)
				}
				pythonByPath[event.Path] = event.RootID
				pythonRoots[event.RootID] = true
			}
			for path, root := range pythonByPath {
				d, exists := goByPath[path]
				if !exists {
					t.Errorf("Python warning missing in Go: %s (root %s)", path, root)
					continue
				}
				if d.RootObjectID != root {
					t.Errorf("root mismatch at %s: Go %s, Python %s", path, d.RootObjectID, root)
				}
			}
			extraPaths, extraRoots := []string{}, map[string]bool{}
			goRoots := map[string]bool{}
			categories := map[string]int{}
			for path, d := range goByPath {
				goRoots[d.RootObjectID] = true
				if _, exists := pythonByPath[path]; exists {
					continue
				}
				extraPaths = append(extraPaths, path)
				if !pythonRoots[d.RootObjectID] {
					extraRoots[d.RootObjectID] = true
				}
				if d.source == nil {
					t.Errorf("missing Go source object for %s", path)
					continue
				}
				value, exists := d.source.object["visible"]
				visible := !exists || pyTruthy(value)
				switch {
				case skipped[path]:
					categories["skipped subtree"]++
				case !visible:
					categories["hidden object"]++
				case pyTruthy(d.Unconverted["interactions"]):
					for _, field := range []string{"dynamics", "animation_count", "event_code", "blink", "apc"} {
						if pyTruthy(d.source.object[field]) {
							t.Errorf("Python missed visible %s with %s at %s", field, d.RootObjectID, path)
						}
					}
					categories["interactions only"]++
				default:
					t.Errorf("unexplained Go-only warning: %s root %s", path, d.RootObjectID)
				}
			}
			sort.Strings(extraPaths)
			roots := make([]string, 0, len(extraRoots))
			for root := range extraRoots {
				roots = append(roots, root)
			}
			sort.Strings(roots)
			checkCount := func(label string, warnings []string, count int) {
				t.Helper()
				for _, warning := range warnings {
					if strings.HasPrefix(warning, message+"：") {
						if !strings.HasPrefix(warning, fmt.Sprintf("%s：%d 项（ID ", message, count)) {
							t.Errorf("%s aggregate does not match traced roots: %s", label, warning)
						}
						return
					}
				}
				if count != 0 {
					t.Errorf("%s aggregate missing for %d roots", label, count)
				}
			}
			checkCount("Python", loadWarnings(t, filepath.Join(refDir, "model_warnings.json")), len(pythonRoots))
			checkCount("Go", summaries, len(goRoots))
			t.Logf("Python objects=%d roots=%d; Go objects=%d; Go-only objects=%d (%v) additional roots=%d %v", len(pythonByPath), len(pythonRoots), len(goByPath), len(extraPaths), categories, len(roots), roots)
		})
	}
	if count == 0 {
		t.Fatal("no reference directories with meta.json")
	}
}
