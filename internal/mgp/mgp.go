// Package mgp 用纯 Go 实现 MGP 画面的解析、候选点提取、HT 模型转换与
// 预览渲染，替代原先依赖 Python 转换器和 Docker 镜像的转换桥。
//
// 对外只有一个转换入口 Convert：输入 MGP 原始字节与模式，输出与
// converter/bridge.py 相同的文件集合（editable.ht.json、appearance.ht.json、
// preview.png、candidates.json、diagnostics.json、manifest.json）。
// 各阶段在子包中实现，移植期间以 Python 参考实现的 JSON 输出做逐字段对照。
package mgp

import (
	"context"
	"errors"

	"mini-scada/internal/mgp/convert"
	"mini-scada/internal/mgp/extract"
	"mini-scada/internal/mgp/parse"
	"mini-scada/internal/mgp/render"
)

// 转换模式与 converter/bridge.py 的 --mode 取值一致。
const (
	ModeEditable   = "editable"
	ModeAppearance = "appearance"
	ModeHybrid     = "hybrid"
)

// ErrNotImplemented 表示 Go 转换链路尚未全部接通（移植阶段）。
var ErrNotImplemented = errors.New("Go MGP 转换尚未实现")

// Manifest 对应 bridge.py 生成的 manifest.json，包含源摘要与文件清单。
type Manifest struct {
	SchemaVersion    int            `json:"schemaVersion"`
	SourceSHA256     string         `json:"sourceSha256"`
	ConverterVersion string         `json:"converterVersion"`
	Width            float64        `json:"width"`
	Height           float64        `json:"height"`
	Parsed           int            `json:"parsed"`
	Expected         int            `json:"expected"`
	Status           string         `json:"status"`
	Files            []ManifestFile `json:"files"`
}

// ManifestFile 描述输出目录中的一个文件。
type ManifestFile struct {
	Name   string `json:"name"`
	SHA256 string `json:"sha256"`
	MIME   string `json:"mime"`
	Size   int64  `json:"size"`
}

// Result 是 Convert 的输出：Manifest 与各输出文件内容（不落盘）。
type Result struct {
	Manifest        Manifest
	EditableHT      []byte
	AppearanceHT    []byte
	PreviewPNG      []byte
	CandidatesJSON  []byte
	DiagnosticsJSON []byte
}

// DefaultStages 返回接通的纯 Go 转换阶段：解析、候选点、HT 模型、预览渲染与 overlay。
func DefaultStages() Stages {
	return Stages{
		Analyze: func(ctx context.Context, data []byte) (Graph, error) { return parse.AnalyzeContext(ctx, data) },
		Extract: func(ctx context.Context, graph Graph) ([]any, []any, error) {
			return extract.ExtractPointsContext(ctx, graph)
		},
		ExportHT: func(ctx context.Context, graph Graph) (map[string]any, []any, error) {
			model, _, diagnostics, err := convert.ExportHTDetailedContext(ctx, graph)
			if err != nil {
				return nil, nil, err
			}
			warnings := make([]any, len(diagnostics))
			for i, diagnostic := range diagnostics {
				warnings[i] = diagnostic.Record()
			}
			return model, warnings, nil
		},
		Render: func(ctx context.Context, graph Graph) ([]byte, []any, error) {
			png, warnings, err := render.RenderPNGContext(ctx, graph)
			if err != nil {
				return nil, nil, err
			}
			return png, stringsToAny(warnings), nil
		},
		Overlay: func(ctx context.Context, model map[string]any, png []byte) (map[string]any, []any, error) {
			overlay, warnings, err := convert.MakePNGOverlayContext(ctx, model, png)
			if err != nil {
				return nil, nil, err
			}
			return overlay, stringsToAny(warnings), nil
		},
	}
}

func stringsToAny(values []string) []any {
	if len(values) == 0 {
		return nil
	}
	out := make([]any, len(values))
	for i, value := range values {
		out[i] = value
	}
	return out
}

// Convert 用纯 Go 链路转换一个 MGP。mode 为 editable/appearance/hybrid。
func Convert(data []byte, mode string) (*Result, error) {
	return ConvertWith(DefaultStages(), data, mode)
}

// ConvertContext 与 Convert 相同，支持取消与超时；长转换应使用该入口。
func ConvertContext(ctx context.Context, data []byte, mode string) (*Result, error) {
	return ConvertWithContext(ctx, DefaultStages(), data, mode)
}
