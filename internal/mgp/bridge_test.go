package mgp

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
)

func fakeStages(t *testing.T) Stages {
	t.Helper()
	warn := func(string) {}
	_ = warn
	return Stages{
		Analyze: func(ctx context.Context, data []byte) (Graph, error) {
			return Graph{"width": 100.0, "height": 50.0, "parsed": 1, "expected": 1,
				"errors": []any{}, "source_issues": []any{"页面其余配置和模板继承尚未完全校验"},
				"objects": []any{}, "background": map[string]any{}, "template_name": []byte{}}, nil
		},
		Extract: func(ctx context.Context, graph Graph) ([]any, []any, error) {
			return []any{map[string]any{"name": "TAG1", "x": 1.0, "y": 2.0}}, []any{}, nil
		},
		ExportHT: func(ctx context.Context, graph Graph) (map[string]any, []any, error) {
			return map[string]any{"v": "8.1.3", "d": []any{}}, []any{"模型近似"}, nil
		},
		Render: func(ctx context.Context, graph Graph) ([]byte, []any, error) {
			return []byte{0x89, 'P', 'N', 'G'}, []any{}, nil
		},
		Overlay: func(ctx context.Context, model map[string]any, png []byte) (map[string]any, []any, error) {
			return map[string]any{"v": "8.1.3", "d": []any{"overlay"}}, []any{}, nil
		},
	}
}

func TestConvertWithFilesAndManifest(t *testing.T) {
	result, err := ConvertWith(fakeStages(t), []byte("mgp-source"), ModeHybrid)
	if err != nil {
		t.Fatal(err)
	}
	if result.Manifest.Status != "partial" {
		t.Fatalf("status = %s", result.Manifest.Status)
	}
	if result.Manifest.SourceSHA256 == "" || len(result.Manifest.Files) != 5 {
		t.Fatalf("manifest files = %d", len(result.Manifest.Files))
	}
	names := map[string]bool{}
	for _, file := range result.Manifest.Files {
		names[file.Name] = true
	}
	for _, want := range []string{"appearance.ht.json", "candidates.json", "diagnostics.json", "editable.ht.json", "preview.png"} {
		if !names[want] {
			t.Fatalf("缺少文件 %s", want)
		}
	}
	var diagnostics struct {
		Items []struct {
			Code     string `json:"code"`
			Severity string `json:"severity"`
		} `json:"items"`
	}
	if err := json.Unmarshal(result.DiagnosticsJSON, &diagnostics); err != nil {
		t.Fatal(err)
	}
	codes := map[string]bool{}
	for _, item := range diagnostics.Items {
		codes[item.Code] = true
	}
	for _, code := range []string{"SOURCE_ISSUE", "MODEL_WARNING"} {
		if !codes[code] {
			t.Fatalf("缺少诊断 %s", code)
		}
	}
	if !strings.Contains(string(result.CandidatesJSON), "TAG1") {
		t.Fatalf("候选点缺失: %s", result.CandidatesJSON)
	}
}

func TestConvertWithRejectsUnknownMode(t *testing.T) {
	if _, err := ConvertWith(fakeStages(t), []byte("x"), "unknown"); err == nil {
		t.Fatal("未知模式应报错")
	}
}

func TestConvertEditableSkipsOverlay(t *testing.T) {
	result, err := ConvertWith(fakeStages(t), []byte("x"), ModeEditable)
	if err != nil {
		t.Fatal(err)
	}
	if len(result.AppearanceHT) != 0 {
		t.Fatal("editable 不应生成 appearance")
	}
}
