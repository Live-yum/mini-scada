package importer

import (
	"archive/zip"
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"image"
	_ "image/png"
	"io"
	"os"
	"path"
	"strings"
	"unicode/utf8"

	"golang.org/x/text/cases"
	"golang.org/x/text/unicode/norm"
	"mini-scada/internal/scada"
)

const MaxArchive = 50 << 20
const maxExpanded = 512 << 20
const maxEntries = 10000
const maxRatio = 200

type ImportedScreen struct {
	Path   string `json:"path"`
	Result Result `json:"result"`
}
type ArchiveResult struct {
	Screens     []ImportedScreen `json:"screens"`
	Diagnostics []Diagnostic     `json:"diagnostics"`
	// PNGData carries sidecar PNG payloads that were attached as background
	// images for appearance/hybrid imports; the stage handler stores them.
	PNGData map[string][]byte `json:"-"`
}
type ArchiveImage struct {
	SourcePath string `json:"sourcePath"`
	Image      Image  `json:"image"`
}

// StageArchiveImages verifies the complete archive before copying PNG previews
// into content-addressed storage. SourcePath is metadata, never a disk path.
// The caller must explicitly associate each preview with a version and call
// RegisterImage inside that version's database transaction.
func StageArchiveImages(raw []byte, mode, root string) (ArchiveResult, []ArchiveImage, error) {
	result, e := ReadZIP(raw, mode)
	if e != nil {
		return result, nil, e
	}
	z, e := zip.NewReader(bytes.NewReader(raw), int64(len(raw)))
	if e != nil {
		return result, nil, e
	}
	images := []ArchiveImage{}
	for _, entry := range z.File {
		if entry.FileInfo().IsDir() || !strings.HasSuffix(strings.ToLower(entry.Name), ".png") {
			continue
		}
		r, e := entry.Open()
		if e != nil {
			return result, nil, e
		}
		data, e := io.ReadAll(io.LimitReader(r, MaxImageBytes+1))
		closeErr := r.Close()
		if e != nil {
			return result, nil, e
		}
		if closeErr != nil {
			return result, nil, closeErr
		}
		image, e := StoreImage(root, data)
		if e != nil {
			return result, nil, fmt.Errorf("image %s: %w", entry.Name, e)
		}
		images = append(images, ArchiveImage{SourcePath: entry.Name, Image: image})
	}
	return result, images, nil
}

func safeName(f *zip.File) (string, error) {
	n := f.Name
	if !utf8.ValidString(n) || n == "" || strings.ContainsAny(n, "\\:\x00") || strings.HasPrefix(n, "/") || f.Mode()&os.ModeSymlink != 0 {
		return "", errors.New("unsafe ZIP path")
	}
	trimmed := strings.TrimSuffix(n, "/")
	for _, part := range strings.Split(trimmed, "/") {
		if part == "" || part == "." || part == ".." {
			return "", errors.New("unsafe ZIP path")
		}
	}
	if path.Clean(trimmed) != trimmed {
		return "", errors.New("unclean ZIP path")
	}
	return trimmed, nil
}

// ReadZIP never extracts paths to disk. Entries are streamed through the ZIP
// reader to validate CRC and limits before returning any screen.
func ReadZIP(raw []byte, mode string, fallbackCanvas ...float64) (ArchiveResult, error) {
	out := ArchiveResult{Screens: []ImportedScreen{}, Diagnostics: []Diagnostic{}}
	if int64(len(raw)) > CurrentLimits().MaxArchiveBytes {
		return out, errors.New("archive exceeds upload limit")
	}
	z, e := zip.NewReader(bytes.NewReader(raw), int64(len(raw)))
	if e != nil {
		return out, e
	}
	if len(z.File) > CurrentLimits().MaxEntries {
		return out, errors.New("too many ZIP entries")
	}
	names := map[string]bool{}
	jsonFiles := map[string][]byte{}
	imageSizes := map[string]image.Config{}
	pngPayloads := map[string][]byte{}
	pngNames := map[string]string{}
	var expanded uint64
	for _, f := range z.File {
		name, e := safeName(f)
		if e != nil {
			return out, e
		}
		normalized := cases.Fold().String(norm.NFC.String(name))
		if names[normalized] {
			return out, errors.New("duplicate ZIP path")
		}
		names[normalized] = true
		if f.FileInfo().IsDir() {
			continue
		}
		if f.UncompressedSize64 > maxExpanded-expanded {
			return out, errors.New("archive expanded size exceeds limit")
		}
		expanded += f.UncompressedSize64
		if f.UncompressedSize64 > 0 && (f.CompressedSize64 == 0 || f.CompressedSize64 < (f.UncompressedSize64+maxRatio-1)/maxRatio) {
			return out, errors.New("archive compression ratio exceeds limit")
		}
		rc, e := f.Open()
		if e != nil {
			return out, e
		}
		isJSON := strings.HasPrefix(name, "storage/displays/") && strings.HasSuffix(strings.ToLower(name), ".json")
		isPNG := strings.HasSuffix(strings.ToLower(name), ".png")
		capBytes := int64(maxExpanded)
		if isJSON {
			capBytes = CurrentLimits().MaxJSONBytes
		}
		if isPNG {
			capBytes = 50 << 20
		}
		var data []byte
		if isJSON || isPNG {
			data, e = io.ReadAll(io.LimitReader(rc, capBytes+1))
			if e == nil && int64(len(data)) > capBytes {
				e = errors.New("entry exceeds limit")
			}
		} else {
			_, e = io.Copy(io.Discard, io.LimitReader(rc, capBytes+1))
		}
		closeErr := rc.Close()
		if e != nil {
			return out, fmt.Errorf("ZIP entry %s: %w", name, e)
		}
		if closeErr != nil {
			return out, closeErr
		}
		if isJSON {
			jsonFiles[name] = data
		} else if isPNG {
			cfg, format, e := image.DecodeConfig(bytes.NewReader(data))
			if e != nil || format != "png" || cfg.Width <= 0 || cfg.Height <= 0 || int64(cfg.Width)*int64(cfg.Height) > 40000000 {
				return out, fmt.Errorf("invalid PNG %s", name)
			}
			base := strings.TrimSuffix(name, path.Ext(name))
			imageSizes[base] = cfg
			pngPayloads[base] = data
			pngNames[base] = name
		} else {
			out.Diagnostics = append(out.Diagnostics, Diagnostic{Severity: "warning", Code: "UNREGISTERED_ENTRY", Message: "未登记的文件未导入: " + name})
		}
	}
	for name, data := range jsonFiles {
		v, e := ConvertHT(data, 0, 0, mode)
		if e != nil && strings.Contains(e.Error(), "canvas dimensions required") {
			if cfg, found := imageSizes[strings.TrimSuffix(name, path.Ext(name))]; found {
				v, e = ConvertHT(data, float64(cfg.Width), float64(cfg.Height), mode)
				if e == nil {
					v.Diagnostics = append(v.Diagnostics, Diagnostic{Severity: "warning", Code: "CANVAS_INFERRED_FROM_PNG", Message: "画布尺寸暂取同名 PNG，须人工确认"})
				}
			} else if len(fallbackCanvas) >= 2 && fallbackCanvas[0] > 0 && fallbackCanvas[1] > 0 && fallbackCanvas[0] <= scada.MaxCanvasSide && fallbackCanvas[1] <= scada.MaxCanvasSide {
				v, e = ConvertHT(data, fallbackCanvas[0], fallbackCanvas[1], mode)
				if e == nil {
					v.Diagnostics = append(v.Diagnostics, Diagnostic{Severity: "warning", Code: "CANVAS_FROM_REQUEST", Message: "画面 JSON 无画布尺寸，已使用导入参数中的宽高，须人工确认"})
				}
			}
		}
		if e != nil {
			return out, fmt.Errorf("screen %s: %w", name, e)
		}
		out.Screens = append(out.Screens, ImportedScreen{Path: name, Result: v})
	}
	jsonBases := map[string]bool{}
	for name := range jsonFiles {
		jsonBases[strings.TrimSuffix(name, path.Ext(name))] = true
	}
	for base, name := range pngNames {
		if mode == "editable" {
			out.Diagnostics = append(out.Diagnostics, Diagnostic{Severity: "warning", Code: "PNG_NOT_IMPORTED", Message: "PNG 已校验但未作为背景导入（editable 模式仅保留动态图元）: " + name})
			continue
		}
		if !jsonBases[base] {
			out.Diagnostics = append(out.Diagnostics, Diagnostic{Severity: "warning", Code: "PNG_NOT_IMPORTED", Message: "PNG 已校验但没有同名画面 JSON，未导入: " + name})
		}
	}
	if mode != "editable" && len(pngPayloads) > 0 {
		out.PNGData = pngPayloads
	}
	if len(out.Screens) == 0 {
		return out, errors.New("archive contains no HT screens")
	}
	return out, nil
}

// attachPNGBackground prepends a locked image object using the sidecar PNG. The
// stage handler stores the payload; the commit path registers it like any image
// asset, so appearance/hybrid imports keep the original rendered background.
func attachPNGBackground(raw json.RawMessage, payload []byte, cfg image.Config) (json.RawMessage, error) {
	if len(payload) == 0 || cfg.Width <= 0 || cfg.Height <= 0 {
		return nil, errors.New("invalid PNG background")
	}
	sum := sha256.Sum256(payload)
	hash := hex.EncodeToString(sum[:])
	var scene map[string]any
	if json.Unmarshal(raw, &scene) != nil {
		return nil, errors.New("invalid scene JSON")
	}
	layers, _ := scene["layers"].([]any)
	layerIDs := map[string]bool{}
	for _, value := range layers {
		if layer, ok := value.(map[string]any); ok {
			if id, ok := layer["id"].(string); ok && id != "" {
				layerIDs[id] = true
			}
		}
	}
	if len(layerIDs) == 0 {
		return nil, errors.New("scene has no usable layer")
	}
	// The source's first layer may be hidden. A dedicated first layer keeps
	// the preview visible and behind every source layer in editor and runtime.
	layerBase := "png-background-layer-" + hash[:12]
	layerID := layerBase
	for i := 1; layerIDs[layerID]; i++ {
		layerID = fmt.Sprintf("%s-%d", layerBase, i)
	}
	scene["layers"] = append([]any{map[string]any{"id": layerID, "name": "导入背景", "visible": true}}, layers...)
	assets, _ := scene["assets"].([]any)
	assetExists := false
	for _, value := range assets {
		if asset, ok := value.(map[string]any); ok && asset["hash"] == hash {
			if asset["mime"] != "image/png" || asset["kind"] != "image" {
				return nil, errors.New("existing PNG asset metadata conflicts")
			}
			assetExists = true
		}
	}
	if !assetExists {
		assets = append(assets, map[string]any{"hash": hash, "mime": "image/png", "kind": "image"})
	}
	scene["assets"] = assets
	objects, _ := scene["objects"].([]any)
	objectIDs := map[string]bool{}
	for _, value := range objects {
		if object, ok := value.(map[string]any); ok {
			if id, ok := object["id"].(string); ok {
				objectIDs[id] = true
			}
		}
	}
	objectBase := "png-background-" + hash[:12]
	objectID := objectBase
	for i := 1; objectIDs[objectID]; i++ {
		objectID = fmt.Sprintf("%s-%d", objectBase, i)
	}
	background := map[string]any{
		"id": objectID, "type": "image", "layerId": layerID, "z": -1,
		"transform": []any{1, 0, 0, 1, 0, 0},
		"geometry":  map[string]any{"assetHash": hash, "width": cfg.Width, "height": cfg.Height},
		"style":     map[string]any{}, "bindings": []any{}, "actions": []any{}, "locked": true,
	}
	objects = append([]any{background}, objects...)
	scene["objects"] = objects
	encoded, err := json.Marshal(scene)
	if err != nil {
		return nil, err
	}
	return json.RawMessage(encoded), nil
}
