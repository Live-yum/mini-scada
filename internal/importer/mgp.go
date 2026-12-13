package importer

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"

	"mini-scada/internal/assets"
)

var errMGPEngineUnavailable = errors.New("MGP 转换引擎不可用")

type mgpManifest struct {
	SchemaVersion    int    `json:"schemaVersion"`
	SourceSHA256     string `json:"sourceSha256"`
	ConverterVersion string `json:"converterVersion"`
	Width, Height    float64
	Parsed, Expected int
	Status           string `json:"status"`
	Files            []struct {
		Name, SHA256, MIME string
		Size               int64
	} `json:"files"`
}
type mgpCandidates struct {
	Points []json.RawMessage `json:"points"`
	Issues []json.RawMessage `json:"issues"`
}
type mgpReportFinding struct {
	Severity, Code, Message string
	SourceObjectID          any             `json:"sourceObjectId"`
	Details                 json.RawMessage `json:"details"`
}
type mgpOutput struct {
	Result                    Result
	Diagnostics               []Diagnostic
	Candidates                mgpCandidates
	Version                   string
	unreportedCandidateIssues []json.RawMessage
	// PreviewPNG and AppearanceHT are retained for appearance/hybrid imports.
	PreviewPNG   []byte
	AppearanceHT []byte
}

// runMGP converts one MGP upload through the Go engine only. The legacy
// Docker/Python fallback was removed after real-graph acceptance and parity
// archival (docs/mgp-go-conversion.md); a stale
// MINISCADA_MGP_ENGINE=docker reports an explicit configuration error.
func runMGP(parent context.Context, data []byte, mode, dataDir string) (mgpOutput, error) {
	if _, err := mgpEngine(); err != nil {
		return mgpOutput{}, fmt.Errorf("%w: %v", errMGPEngineUnavailable, err)
	}
	ctx, cancel := context.WithTimeout(parent, 180*time.Second)
	defer cancel()
	return runMGPWithGo(ctx, data, mode, filepath.Join(dataDir, "mgp-worker"))
}
func readRegular(dir, name string, limit int64) ([]byte, error) {
	if name == "" || filepath.Base(name) != name || strings.ContainsAny(name, "/\\") {
		return nil, errors.New("invalid converter path")
	}
	p := filepath.Join(dir, name)
	info, e := os.Lstat(p)
	if e != nil || !info.Mode().IsRegular() || info.Size() < 0 || info.Size() > limit {
		return nil, errors.New("invalid converter output file")
	}
	f, e := os.Open(p)
	if e != nil {
		return nil, e
	}
	defer f.Close()
	b, e := io.ReadAll(io.LimitReader(f, limit+1))
	if e != nil || int64(len(b)) > limit {
		return nil, errors.New("converter output exceeds limit")
	}
	return b, nil
}

// validateMGPOutput treats the container and its manifest as untrusted. Only
// enumerated files, bounded sizes, a known image format and exact digests pass.
func allowedMGPFiles(mode string) map[string]string {
	allowed := map[string]string{"editable.ht.json": "application/json", "preview.png": "image/png", "candidates.json": "application/json", "diagnostics.json": "application/json"}
	if mode == "hybrid" || mode == "appearance" {
		allowed["appearance.ht.json"] = "application/json"
	}
	return allowed
}

// validateMGPOutput 读取磁盘上的转换输出目录并校验；Go 引擎直接在内存中产出输出，
// 通过 validateMGPFiles 复用同一套校验，避免两条链路出现语义差异。
func validateMGPOutput(dir string, source []byte, mode string) (mgpOutput, error) {
	var out mgpOutput
	info, e := os.Lstat(dir)
	if e != nil || !info.IsDir() || info.Mode()&os.ModeSymlink != 0 {
		return out, errors.New("转换输出目录无效")
	}
	manifestBytes, e := readRegular(dir, "manifest.json", 1<<20)
	if e != nil {
		return out, e
	}
	allowed := allowedMGPFiles(mode)
	entries, e := os.ReadDir(dir)
	if e != nil || len(entries) != len(allowed)+1 {
		return out, errors.New("转换输出包含未知文件")
	}
	files := map[string][]byte{}
	for _, entry := range entries {
		if entry.Name() == "manifest.json" {
			continue
		}
		if _, ok := allowed[entry.Name()]; !ok {
			return out, errors.New("转换输出包含未知路径")
		}
		b, e := readRegular(dir, entry.Name(), CurrentLimits().MaxArchiveBytes)
		if e != nil {
			return out, e
		}
		files[entry.Name()] = b
	}
	return validateMGPFiles(manifestBytes, files, source, mode)
}

func validateMGPFiles(manifestBytes []byte, files map[string][]byte, source []byte, mode string) (mgpOutput, error) {
	var out mgpOutput
	var m mgpManifest
	if json.Unmarshal(manifestBytes, &m) != nil || m.SchemaVersion != 1 || (m.Status != "ok" && m.Status != "partial") || m.ConverterVersion == "" || len(m.ConverterVersion) > 128 || m.Width <= 0 || m.Height <= 0 || m.Parsed < 0 || m.Expected < 0 || m.Parsed > m.Expected {
		return out, errors.New("转换清单无效")
	}
	sum := sha256.Sum256(source)
	if m.SourceSHA256 != hex.EncodeToString(sum[:]) {
		return out, errors.New("转换源文件摘要不匹配")
	}
	allowed := allowedMGPFiles(mode)
	if len(m.Files) != len(allowed) || len(files) != len(allowed) {
		return out, errors.New("转换输出文件清单不完整")
	}
	var total int64
	for _, f := range m.Files {
		mime, ok := allowed[f.Name]
		if !ok || mime != f.MIME || f.Size < 0 || f.Size > CurrentLimits().MaxArchiveBytes || len(f.SHA256) != 64 {
			return out, errors.New("转换文件清单无效")
		}
		b, ok := files[f.Name]
		if !ok {
			return out, errors.New("转换文件缺失")
		}
		total += int64(len(b))
		if total > 96<<20 || int64(len(b)) != f.Size {
			return out, errors.New("转换文件大小无效")
		}
		h := sha256.Sum256(b)
		if hex.EncodeToString(h[:]) != f.SHA256 {
			return out, errors.New("转换文件摘要不匹配")
		}
	}
	image, e := assets.ValidateImage(files["preview.png"])
	if e != nil || image.MIME != "image/png" || float64(image.Width) != m.Width || float64(image.Height) != m.Height {
		return out, errors.New("转换预览图无效")
	}
	if json.Unmarshal(files["candidates.json"], &out.Candidates) != nil || len(out.Candidates.Points) > 10000 || len(out.Candidates.Issues) > 100000 {
		return out, errors.New("转换候选点无效")
	}
	var report struct {
		Items           []mgpReportFinding `json:"items"`
		SourceInventory json.RawMessage    `json:"sourceInventory"`
		Capabilities    json.RawMessage    `json:"capabilities"`
	}
	if json.Unmarshal(files["diagnostics.json"], &report) != nil || len(report.Items) > 100000 {
		return out, errors.New("转换诊断无效")
	}
	out.unreportedCandidateIssues = missingMGPPointIssues(out.Candidates.Issues, report.Items)
	model := files["editable.ht.json"]
	if mode == "appearance" {
		model = files["appearance.ht.json"]
	}
	result, e := ConvertHT(model, m.Width, m.Height, mode)
	if e != nil {
		return out, fmt.Errorf("转换画面无效: %w", e)
	}
	// These findings originate from generated HT objects, whose IDs differ
	// from original MGP IDs. Keep that distinction and use exact Scene IDs
	// for editor navigation, just as the source-object findings below do.
	for index := range result.Diagnostics {
		diagnostic := &result.Diagnostics[index]
		details := map[string]any{"sourceStage": "ht-to-scene"}
		if diagnostic.SourceObjectID != nil {
			details["sourceHtObjectId"] = diagnostic.SourceObjectID
			details["htObjectIds"] = []any{diagnostic.SourceObjectID}
		}
		rawDetails, err := json.Marshal(details)
		if err != nil {
			return out, err
		}
		diagnostic.Details, err = mgpDiagnosticDetails(rawDetails, m)
		if err != nil {
			return out, err
		}
	}
	for _, d := range report.Items {
		if (d.Severity != "info" && d.Severity != "warning" && d.Severity != "error") || len(d.Code) > 128 || len(d.Message) > 4096 {
			return out, errors.New("转换诊断字段无效")
		}
		details, err := mgpDiagnosticDetails(d.Details, m)
		if err != nil {
			return out, err
		}
		result.Diagnostics = append(result.Diagnostics, Diagnostic{Severity: d.Severity, Code: d.Code, Message: d.Message, SourceObjectID: d.SourceObjectID, Details: details})
	}
	if len(report.SourceInventory) > 0 || len(report.Capabilities) > 0 {
		details, err := json.Marshal(map[string]any{"sourceSha256": m.SourceSHA256, "converterVersion": m.ConverterVersion, "sourceInventory": report.SourceInventory, "capabilities": report.Capabilities})
		if err != nil {
			return out, fmt.Errorf("转换来源诊断无效: %w", err)
		}
		result.Diagnostics = append(result.Diagnostics, Diagnostic{Severity: "info", Code: "MGP_SOURCE_INVENTORY", Message: "MGP 递归特征清单和未验证能力已保留；特征存在不代表对应功能已经转换", Details: details})
	}
	result.Diagnostics = append(result.Diagnostics, Diagnostic{Severity: "warning", Code: "MGP_BINDINGS_UNVERIFIED", Message: "候选点尚未核对真实绑定，源动态及交互不会自动运行；请逐项检查对象诊断并人工确认映射"})
	switch mode {
	case "editable":
		result.Diagnostics = append(result.Diagnostics, Diagnostic{Severity: "info", Code: "MGP_MODE_EDITABLE", Message: "可编辑模式使用已转换图元；预览 PNG 不是运行底图，未支持图元及样式以诊断为准"})
	case "appearance":
		result.Diagnostics = append(result.Diagnostics, Diagnostic{Severity: "warning", Code: "MGP_STATIC_APPEARANCE", Message: "外观模式以静态 PNG 显示，原可编辑图元位于隐藏图层；静态外观不代表动态绑定或交互已还原"})
	case "hybrid":
		result.Diagnostics = append(result.Diagnostics, Diagnostic{Severity: "warning", Code: "MGP_HYBRID_UNVERIFIED", Message: "混合模式保留可编辑图元并附加静态预览背景，尚未可靠分离静态与动态区域；页面底色可能遮住预览，去除底色后也可能双绘，请勿视为完整动态还原"})
	}
	if m.Status == "partial" {
		result.Diagnostics = append(result.Diagnostics, Diagnostic{Severity: "warning", Code: "MGP_PARTIAL", Message: "MGP 转换为部分结果，须检查全部诊断"})
	}
	result.Scene, e = applyMGPTextLayout(result.Scene, result.Diagnostics)
	if e != nil {
		return out, e
	}
	result.Scene, e = applyMGPSymbolIdentity(result.Scene, report.SourceInventory, result.Diagnostics)
	if e != nil {
		return out, e
	}
	result.Scene, e = markMGPImportReview(result.Scene, m, mode, len(out.Candidates.Points))
	if e != nil {
		return out, e
	}
	out.Result = result
	out.Version = m.ConverterVersion
	out.PreviewPNG = files["preview.png"]
	out.AppearanceHT = files["appearance.ht.json"]
	return out, nil
}
