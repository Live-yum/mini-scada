package importer

import (
	"encoding/json"
	"fmt"
	"math"
	"strings"
)

// applyMGPTextLayout maps a narrowly evidenced source layout into the Scene.
// The reference renderer's ordinary auto-scale text is drawn from an anchor,
// not laid out by wrapping to the MGP bounding rectangle. The browser used that
// rectangle as a wrapping box, splitting RUN and other real PCS labels.
//
// Only explicit type=31, auto_scale=1, format_flags=0 and a valid horizontal
// scale ratio are mapped. The source draws at the alignment anchor and scales
// around that anchor. The renderer expands the local text box by 1/ratio and
// applies the scale while preserving the editable object geometry and matrix.
// The source values travel in object diagnostics, so editable.ht.json remains
// independently comparable to the Python reference. Exact generated HT/Scene
// IDs identify the target; repeated original MGP IDs are never used as a key.
// Missing/other layouts and legacy HT imports retain their current behavior.
func applyMGPTextLayout(raw json.RawMessage, diagnostics []Diagnostic) (json.RawMessage, error) {
	var document map[string]json.RawMessage
	if err := json.Unmarshal(raw, &document); err != nil {
		return nil, err
	}
	var objects []map[string]json.RawMessage
	if err := json.Unmarshal(document["objects"], &objects); err != nil {
		return nil, err
	}
	byID := make(map[string]map[string]json.RawMessage, len(objects))
	for _, object := range objects {
		byID[stringField(object, "id")] = object
	}
	changed := false
	for index := range diagnostics {
		diagnostic := &diagnostics[index]
		if diagnostic.Code != "MODEL_WARNING" || len(diagnostic.Details) == 0 {
			continue
		}
		var details map[string]json.RawMessage
		if err := json.Unmarshal(diagnostic.Details, &details); err != nil {
			return nil, fmt.Errorf("MGP 文字来源诊断无效: %w", err)
		}
		source, found := details["sourceTextLayout"]
		if !found {
			continue
		}
		var layout map[string]json.RawMessage
		if err := json.Unmarshal(source, &layout); err != nil {
			return nil, fmt.Errorf("MGP 文字布局来源无效: %w", err)
		}
		mapping := map[string]any{
			"status": "unconfirmed",
			"reason": "待确认：仅对 type=31、auto_scale=1、format_flags=0 且比例有效的源文字应用横向缩放与不自动折行",
		}
		ratio, validRatio := mgpTextRatio(layout["scale_ratio"])
		eligible := mgpExactNumber(details["sourceType"], 31) &&
			mgpExactNumber(layout["auto_scale"], 1) &&
			mgpExactNumber(layout["format_flags"], 0) &&
			validRatio
		if eligible {
			var targets []string
			if err := json.Unmarshal(details["targetObjectIds"], &targets); err != nil {
				return nil, fmt.Errorf("MGP 文字目标对象无效: %w", err)
			}
			mapping["reason"] = "待确认：没有唯一、可核对来源路径的生成文字对象，未修改折行方式"
			if len(targets) == 1 && stringField(details, "sourcePath") != "" {
				object := byID[targets[0]]
				if stringField(object, "type") == "text" {
					// Avoid unsafe dimensions before passing the scale to the renderer.
					if ratio != 1 && !validMGPTextBox(object, ratio) {
						mapping["reason"] = "待确认：源文字尺寸或变换超出支持范围，未修改文字布局"
					} else {
						var style map[string]json.RawMessage
						if err := json.Unmarshal(object["style"], &style); err != nil {
							return nil, err
						}
						if style == nil {
							style = map[string]json.RawMessage{}
						}
						style["textWrap"] = json.RawMessage(`"none"`)
						if ratio != 1 {
							style["textScaleX"], _ = json.Marshal(ratio)
						}
						// Leafer's default line height is 1.5em, placing top-aligned
						// Songti point text below its native GDI+ anchor. Only map
						// measured source cases; other fonts, directions
						// and multiline layouts need independent evidence.
						topAnchor := mgpExactNumber(layout["font_unit"], 1) &&
							mgpExactNumber(layout["font_style"], 0) &&
							mgpExactNumber(layout["auto_size"], 0) &&
							mgpExactNumber(layout["vertical"], 0) &&
							mgpExactNumber(layout["trimming"], 1) &&
							stringField(style, "fontFamily") == "宋体"
						lineHeight, hasLineHeight := mgpTopAnchorLineHeight(object, style)
						topAnchor = topAnchor && hasLineHeight
						if topAnchor {
							style["textLineHeight"], _ = json.Marshal(lineHeight)
						}
						// GDI+ reserves roughly 1/6 em for glyph overhang at the
						// alignment anchor. Confirmed for the source 11pt Arial,
						// right-aligned value inside the electric-pump white box.
						// Preserve right alignment, so shorter live values remain
						// right-aligned rather than being artificially centered.
						anchorInset := mgpExactNumber(layout["font_unit"], 1) &&
							mgpExactNumber(layout["font_style"], 0) &&
							mgpExactNumber(layout["auto_size"], 0) &&
							mgpExactNumber(layout["horizontal"], 2) &&
							mgpExactNumber(layout["vertical"], 1) &&
							mgpExactNumber(layout["trimming"], 1) && ratio == 1 &&
							strings.EqualFold(stringField(style, "fontFamily"), "Arial") &&
							mgpExactNumber(style["fontSize"], 14.667) && hasLineHeight && lineHeight == 1
						if anchorInset {
							style["textAnchorInset"], _ = json.Marshal(1.0 / 6.0)
						}
						encoded, err := json.Marshal(style)
						if err != nil {
							return nil, err
						}
						object["style"] = encoded
						changed = true
						mapping = map[string]any{
							"status": "applied", "textWrap": "none", "horizontalScale": ratio, "explicitLineBreaks": "preserved",
							"reason": "已按源比例缩放自动缩放锚点文字并禁止自动折行；字体、裁切和原厂像素仍需复核",
						}
						if topAnchor {
							mapping["topAnchorLineHeight"] = lineHeight
						}
						if anchorInset {
							mapping["horizontalAnchorInset"] = 1.0 / 6.0
						}
					}
				}
			}
		}
		encodedMapping, err := json.Marshal(mapping)
		if err != nil {
			return nil, err
		}
		details["textLayoutMapping"] = encodedMapping
		diagnostic.Details, err = json.Marshal(details)
		if err != nil {
			return nil, err
		}
	}
	if !changed {
		return raw, nil
	}
	encodedObjects, err := json.Marshal(objects)
	if err != nil {
		return nil, err
	}
	document["objects"] = encodedObjects
	return json.Marshal(document)
}

func mgpTopAnchorLineHeight(object, style map[string]json.RawMessage) (float64, bool) {
	var geometry map[string]json.RawMessage
	if json.Unmarshal(object["geometry"], &geometry) != nil {
		return 0, false
	}
	var text string
	if json.Unmarshal(geometry["text"], &text) != nil {
		return 0, false
	}
	if !strings.ContainsAny(text, "\r\n\u0085\u2028\u2029") {
		return 1, true
	}
	// Windows GDI+ reports regular 宋体 lineSpacing=292 and emHeight=256.
	// The supplied two-line 9pt header confirms this line pitch at DPR 1.
	// Keep unknown sizes and other break patterns unmodified until measured.
	parts := strings.Split(text, "\r\n")
	if len(parts) == 2 && parts[0] != "" && parts[1] != "" &&
		!strings.ContainsAny(parts[0]+parts[1], "\r\n\u0085\u2028\u2029") &&
		mgpExactNumber(style["fontSize"], 12) {
		return 292.0 / 256.0, true
	}
	return 0, false
}

func validMGPTextBox(object map[string]json.RawMessage, ratio float64) bool {
	var geometry map[string]json.RawMessage
	if json.Unmarshal(object["geometry"], &geometry) != nil {
		return false
	}
	var widthValue any
	if json.Unmarshal(geometry["width"], &widthValue) != nil {
		return false
	}
	width, ok := widthValue.(float64)
	return ok && width >= 0 && width/ratio <= 1e7
}

func mgpTextRatio(raw json.RawMessage) (float64, bool) {
	var value any
	if json.Unmarshal(raw, &value) != nil {
		return 0, false
	}
	ratio, ok := value.(float64)
	return ratio, ok && !math.IsNaN(ratio) && !math.IsInf(ratio, 0) && ratio > 0 && ratio <= 100
}

// Null/missing/string/bool values must not become a numeric default. In
// particular, null format_flags is not evidence for ordinary horizontal text.
func mgpExactNumber(raw json.RawMessage, want float64) bool {
	var value any
	if json.Unmarshal(raw, &value) != nil {
		return false
	}
	number, ok := value.(float64)
	return ok && number == want
}
