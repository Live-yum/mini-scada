package importer

import (
	"encoding/json"
	"os"
	"testing"
)

// TestRealHTPlaceholderAudit 由环境变量 HT_AUDIT 指定真实转换产物目录做一次性
// 占位对象审计（开发验收用，不带环境变量时跳过）。
func TestRealHTPlaceholderAudit(t *testing.T) {
	dir := os.Getenv("HT_AUDIT")
	if dir == "" {
		t.Skip("HT_AUDIT not set")
	}
	raw, err := os.ReadFile(dir + "/editable.ht.json")
	if err != nil {
		t.Fatal(err)
	}
	manifest, _ := os.ReadFile(dir + "/manifest.json")
	var meta struct {
		Width  float64 `json:"width"`
		Height float64 `json:"height"`
	}
	_ = json.Unmarshal(manifest, &meta)
	if meta.Width <= 0 || meta.Height <= 0 {
		// Independently rerun Python snapshots carry analyze.json rather
		// than a Go worker manifest. Use their observed canvas dimensions.
		analyze, err := os.ReadFile(dir + "/analyze.json")
		if err == nil {
			_ = json.Unmarshal(analyze, &meta)
		}
	}
	if meta.Width <= 0 || meta.Height <= 0 {
		meta.Width, meta.Height = 1920, 1080
	}
	res, err := ConvertHT(raw, meta.Width, meta.Height, "editable")
	if err != nil {
		t.Fatalf("ConvertHT: %v", err)
	}
	var scene struct {
		Objects []struct {
			Type      string `json:"type"`
			SourceRef struct {
				ObjectID any `json:"objectId"`
			} `json:"sourceRef"`
		} `json:"objects"`
	}
	if err := json.Unmarshal(res.Scene, &scene); err != nil {
		t.Fatal(err)
	}
	counts := map[string]int{}
	for _, o := range scene.Objects {
		counts[o.Type]++
	}
	t.Logf("objectCount=%d scene=%d types=%v", res.ObjectCount, len(scene.Objects), counts)
	diag := map[string]int{}
	for _, d := range res.Diagnostics {
		diag[d.Code]++
	}
	t.Logf("diagnostics=%v", diag)
	// 完整暂存链路：内嵌图片转换后再统计占位。
	dir2 := t.TempDir()
	filled, err := convertInlineImages(res, newInlineImageBudget(dir2))
	if err != nil {
		t.Fatalf("convertInlineImages: %v", err)
	}
	var scene2 struct {
		Objects []struct {
			Type string `json:"type"`
		} `json:"objects"`
	}
	if err := json.Unmarshal(filled.Scene, &scene2); err != nil {
		t.Fatal(err)
	}
	counts2 := map[string]int{}
	for _, o := range scene2.Objects {
		counts2[o.Type]++
	}
	t.Logf("after inline images types=%v", counts2)
}
