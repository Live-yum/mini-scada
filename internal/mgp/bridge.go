package mgp

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"sort"
)

// ConverterVersion 记录 Go 转换链路版本；切换引擎时用于诊断与回归定位。
const ConverterVersion = "0.2.1-go.3"

// Graph 是解析阶段输出的画面模型（与 Python analyze_file 的 dict 同构）。
type Graph = map[string]any

// Stages 把 bridge.py 的五个处理阶段抽象成可注入的函数，便于逐阶段移植与对照。
type Stages struct {
	Analyze  func(ctx context.Context, data []byte) (Graph, error)
	Extract  func(ctx context.Context, graph Graph) (points []any, issues []any, err error)
	ExportHT func(ctx context.Context, graph Graph) (model map[string]any, warnings []any, err error)
	Render   func(ctx context.Context, graph Graph) (png []byte, warnings []any, err error)
	Overlay  func(ctx context.Context, model map[string]any, png []byte) (overlay map[string]any, warnings []any, err error)
}

type htSerializer func(name string, model any) ([]byte, ManifestFile, error)

func describeOutput(name, mime string, data []byte) ManifestFile {
	return ManifestFile{Name: name, MIME: mime, SHA256: sha256Hex(data), Size: int64(len(data))}
}

// ConvertWith 按 bridge.py 的顺序执行各阶段，生成与参考实现相同的文件与 manifest。
// 任一阶段失败都返回错误，不生成“部分成功”的 manifest。
func ConvertWith(stages Stages, data []byte, mode string) (*Result, error) {
	return ConvertWithContext(context.Background(), stages, data, mode)
}

// ConvertWithContext 与 ConvertWith 相同，但在各阶段边界检查取消信号。
func ConvertWithContext(ctx context.Context, stages Stages, data []byte, mode string) (*Result, error) {
	return convertWithHTSerializer(ctx, stages, data, mode, serializeHTBytes)
}

func serializeHTBytes(name string, model any) ([]byte, ManifestFile, error) {
	data, err := marshalJSON(model)
	if err != nil {
		return nil, ManifestFile{}, err
	}
	return data, describeOutput(name, "application/json", data), nil
}

func convertWithHTSerializer(ctx context.Context, stages Stages, data []byte, mode string, serializeHT htSerializer) (*Result, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if mode != ModeEditable && mode != ModeAppearance && mode != ModeHybrid {
		return nil, fmt.Errorf("画面模式无效")
	}
	if stages.Analyze == nil || stages.Extract == nil || stages.ExportHT == nil || stages.Render == nil || stages.Overlay == nil {
		return nil, fmt.Errorf("MGP 转换阶段未配置")
	}
	graph, err := stages.Analyze(ctx, data)
	if err != nil {
		return nil, fmt.Errorf("解析 MGP: %w", err)
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	points, issues, err := stages.Extract(ctx, graph)
	if err != nil {
		return nil, fmt.Errorf("提取候选点: %w", err)
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	model, modelWarnings, err := stages.ExportHT(ctx, graph)
	if err != nil {
		return nil, fmt.Errorf("生成 HT 模型: %w", err)
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	png, pngWarnings, err := stages.Render(ctx, graph)
	if err != nil {
		return nil, fmt.Errorf("渲染预览: %w", err)
	}
	editableJSON, editableFile, err := serializeHT("editable.ht.json", model)
	if err != nil {
		return nil, fmt.Errorf("序列化可编辑模型: %w", err)
	}
	files := []ManifestFile{editableFile}
	var appearanceJSON []byte
	if mode == ModeAppearance || mode == ModeHybrid {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		overlay, overlayWarnings, err := stages.Overlay(ctx, model, png)
		if err != nil {
			return nil, fmt.Errorf("生成 PNG 一致模型: %w", err)
		}
		var appearanceFile ManifestFile
		appearanceJSON, appearanceFile, err = serializeHT("appearance.ht.json", overlay)
		if err != nil {
			return nil, fmt.Errorf("序列化外观模型: %w", err)
		}
		files = append(files, appearanceFile)
		modelWarnings = append(modelWarnings, overlayWarnings...)
	}
	candidatesJSON, err := marshalJSON(map[string]any{"points": points, "issues": issues})
	if err != nil {
		return nil, fmt.Errorf("序列化候选点: %w", err)
	}
	files = append(files, describeOutput("candidates.json", "application/json", candidatesJSON))
	diagnostics := []map[string]any{}
	appendDiagnostics := func(code, severity string, values []any, withObject bool) {
		for _, value := range values {
			message := ""
			item := map[string]any{"severity": severity, "code": code}
			if withObject {
				if record, ok := value.(map[string]any); ok {
					if reason, ok := record["reason"]; ok {
						message = fmt.Sprint(reason)
					} else {
						message = "unknown"
					}
					item["message"] = message
					if objectID, ok := record["object_id"]; ok && objectID != nil {
						item["sourceObjectId"] = objectID
					}
					if path, ok := record["sourcePath"].(string); ok && path != "" {
						item["sourcePath"] = path
						// The existing import API exposes message/sourceObjectId.
						// Include the path in that message too, so UI and exported
						// reports keep child identity without a schema migration.
						item["message"] = message + "（源路径 " + path + "）"
					}
					item["details"] = record
				} else {
					item["message"] = fmt.Sprint(value)
				}
			} else {
				item["message"] = fmt.Sprint(value)
			}
			diagnostics = append(diagnostics, item)
		}
	}
	appendDiagnostics("SOURCE_ERROR", "error", listOf(graph["errors"]), false)
	appendDiagnostics("SOURCE_ISSUE", "warning", listOf(graph["source_issues"]), false)
	appendDiagnostics("MODEL_WARNING", "warning", modelWarnings, true)
	appendDiagnostics("RENDER_WARNING", "warning", pngWarnings, false)
	appendDiagnostics("POINT_ISSUE", "warning", issues, true)
	inventory, err := InspectGraphContext(ctx, graph)
	if err != nil {
		return nil, err
	}
	diagnosticsJSON, err := marshalJSON(map[string]any{
		"items":           diagnostics,
		"sourceInventory": inventory,
		"capabilities": map[string]any{
			"mode":                        mode,
			"staticPreview":               true,
			"editableGeometry":            "supported-subset",
			"sourceDynamicsExecuted":      false,
			"sourceInteractionsExecuted":  false,
			"candidateBindingsConfirmed":  false,
			"originalPixelParityVerified": false,
			"hybridSeparationVerified":    false,
		},
	})
	if err != nil {
		return nil, fmt.Errorf("序列化诊断: %w", err)
	}
	files = append(files, describeOutput("diagnostics.json", "application/json", diagnosticsJSON), describeOutput("preview.png", "image/png", png))

	sort.Slice(files, func(i, j int) bool { return files[i].Name < files[j].Name })
	manifest := Manifest{
		SchemaVersion:    1,
		SourceSHA256:     sha256Hex(data),
		ConverterVersion: ConverterVersion,
		Width:            floatOf(graph["width"]),
		Height:           floatOf(graph["height"]),
		Parsed:           intOf(graph["parsed"]),
		Expected:         intOf(graph["expected"]),
		Status:           "ok",
		Files:            files,
	}
	if len(diagnostics) > 0 || manifest.Parsed != manifest.Expected {
		manifest.Status = "partial"
	}
	if _, err := marshalJSON(manifest); err != nil {
		return nil, err
	}

	result := &Result{
		Manifest:        manifest,
		EditableHT:      editableJSON,
		AppearanceHT:    appearanceJSON,
		PreviewPNG:      png,
		CandidatesJSON:  candidatesJSON,
		DiagnosticsJSON: diagnosticsJSON,
	}
	return result, nil
}

func marshalJSON(value any) ([]byte, error) {
	var buffer bytes.Buffer
	if err := encodeJSON(&buffer, value); err != nil {
		return nil, err
	}
	return bytes.TrimRight(buffer.Bytes(), "\n"), nil
}

func encodeJSON(w io.Writer, value any) error {
	encoder := json.NewEncoder(w)
	encoder.SetEscapeHTML(false)
	encoder.SetIndent("", "  ")
	return encoder.Encode(value)
}

func sha256Hex(data []byte) string {
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:])
}

func listOf(value any) []any {
	if list, ok := value.([]any); ok {
		return list
	}
	if list, ok := value.([]string); ok {
		out := make([]any, len(list))
		for i, item := range list {
			out[i] = item
		}
		return out
	}
	return nil
}

func floatOf(value any) float64 {
	switch v := value.(type) {
	case float64:
		return v
	case float32:
		return float64(v)
	case int:
		return float64(v)
	case int64:
		return float64(v)
	case uint32:
		return float64(v)
	}
	return 0
}

func intOf(value any) int {
	switch v := value.(type) {
	case int:
		return v
	case int32:
		return int(v)
	case int64:
		return int(v)
	case uint32:
		return int(v)
	case float64:
		return int(v)
	}
	return 0
}
