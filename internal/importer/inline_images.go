package importer

import (
	"bytes"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"image"
	"io"
	"math"
	"os"
	"path/filepath"
	"strings"

	"mini-scada/internal/assets"
	"mini-scada/internal/scada"
)

// Keep these limits within the browser renderer's decoded-image budgets. A
// batch budget also bounds work across multiple screens in one ZIP upload.
const (
	inlineMaxSceneImages = 32
	inlineMaxScenePixels = int64(32000000)
	inlineMaxImagePixels = int64(16000000)
	inlineMaxBatchImages = 64
	inlineMaxBatchPixels = int64(64000000)
	inlineMaxBatchBytes  = int64(64 << 20)
	// This conservative cap includes orphaned and committed files. Other asset
	// writers do not currently share it, so it bounds only importer writes.
	inlineMaxStoredBytes    = int64(1 << 30)
	inlineMaxStorageEntries = 100000
	inlineMaxStorageDepth   = 2
	inlineStorageReadBatch  = 128
)

var errInlineStorageQuota = errors.New("inline image storage quota exceeded")

type inlineImageBudget struct {
	root             string
	images           map[string]assets.Image
	pixels           int64
	bytes            int64
	store            func(string, []byte) (assets.Image, error)
	storageLimit     int64
	storageRemaining int64
	storageChecked   bool
}

func newInlineImageBudget(root string) *inlineImageBudget {
	return &inlineImageBudget{root: root, images: make(map[string]assets.Image), store: assets.StoreImage}
}

// assetStorageBytes counts all regular files, including abandoned temporary
// files and unreferenced objects. Unknown entries or links fail closed.
func assetStorageBytes(root string, limit int64) (int64, error) {
	return assetStorageBytesWithReader(root, limit, inlineMaxStorageEntries, func(dir *os.File, count int) ([]os.DirEntry, error) {
		return dir.ReadDir(count)
	})
}

func assetStorageBytesWithReader(root string, limit int64, entryLimit int, read func(*os.File, int) ([]os.DirEntry, error)) (int64, error) {
	info, err := os.Lstat(root)
	if errors.Is(err, os.ErrNotExist) {
		return 0, nil
	}
	if err != nil || !info.IsDir() || info.Mode()&os.ModeSymlink != 0 {
		return 0, errors.New("invalid asset storage root")
	}
	var total int64
	entries := 0
	var visit func(string, int, os.FileInfo) error
	visit = func(path string, depth int, info os.FileInfo) error {
		entries++
		if entries > entryLimit {
			return errors.New("asset storage has too many entries")
		}
		if depth > inlineMaxStorageDepth {
			return errors.New("asset storage nesting exceeds limit")
		}
		if info.Mode()&os.ModeSymlink != 0 {
			return errors.New("asset storage contains a link")
		}
		if info.IsDir() {
			dir, err := os.Open(path)
			if err != nil {
				return err
			}
			defer dir.Close()
			opened, err := dir.Stat()
			if err != nil || !opened.IsDir() || !os.SameFile(info, opened) {
				return errors.New("asset storage directory changed")
			}
			for {
				batch := inlineStorageReadBatch
				if remaining := entryLimit - entries + 1; remaining < batch {
					batch = remaining
				}
				children, readErr := read(dir, batch)
				for _, child := range children {
					childPath := filepath.Join(path, child.Name())
					childInfo, err := os.Lstat(childPath)
					if err != nil {
						return err
					}
					if err = visit(childPath, depth+1, childInfo); err != nil {
						return err
					}
				}
				if errors.Is(readErr, io.EOF) {
					return nil
				}
				if readErr != nil {
					return readErr
				}
			}
		}
		if !info.Mode().IsRegular() || info.Size() < 0 {
			return errors.New("invalid asset storage entry")
		}
		if info.Size() > limit-total {
			return errInlineStorageQuota
		}
		total += info.Size()
		return nil
	}
	err = visit(root, 0, info)
	return total, err
}

// uniqueInlineObject preserves raw values while refusing duplicate keys. An
// ambiguous source remains an inert placeholder rather than being guessed at.
func uniqueInlineObject(raw json.RawMessage) (map[string]json.RawMessage, error) {
	decoder := json.NewDecoder(bytes.NewReader(raw))
	token, err := decoder.Token()
	if err != nil || token != json.Delim('{') {
		return nil, errors.New("invalid object")
	}
	result := make(map[string]json.RawMessage)
	for decoder.More() {
		key, err := decoder.Token()
		name, ok := key.(string)
		if err != nil || !ok {
			return nil, errors.New("invalid object key")
		}
		if _, exists := result[name]; exists {
			return nil, errors.New("duplicate object key")
		}
		var value json.RawMessage
		if err = decoder.Decode(&value); err != nil {
			return nil, err
		}
		result[name] = value
	}
	if token, err = decoder.Token(); err != nil || token != json.Delim('}') {
		return nil, errors.New("invalid object end")
	}
	if _, err = decoder.Token(); !errors.Is(err, io.EOF) {
		return nil, errors.New("trailing object content")
	}
	return result, nil
}

func inlineNumber(raw json.RawMessage) (float64, bool) {
	raw = bytes.TrimSpace(raw)
	if len(raw) == 0 || (raw[0] != '-' && (raw[0] < '0' || raw[0] > '9')) {
		return 0, false
	}
	var value float64
	if json.Unmarshal(raw, &value) != nil || math.IsNaN(value) || math.IsInf(value, 0) || math.Abs(value) > 1e7 {
		return 0, false
	}
	return value, true
}

// inlineSource accepts only the simple HT image-node geometry used in the
// supplied exports. All other properties remain in compat and stay unexecuted.
func inlineSource(object map[string]json.RawMessage) (json.RawMessage, string, float64, float64, bool) {
	compat, err := uniqueInlineObject(object["compat"])
	if err != nil {
		return nil, "", 0, 0, false
	}
	source, err := uniqueInlineObject(compat["source"])
	if err != nil {
		return nil, "", 0, 0, false
	}
	var class, objectID, objectType string
	if json.Unmarshal(source["c"], &class) != nil || class != "ht.Node" || json.Unmarshal(object["id"], &objectID) != nil || json.Unmarshal(object["type"], &objectType) != nil || objectType != "placeholder" {
		return nil, "", 0, 0, false
	}
	sourceKey, err := key(source["i"])
	if err != nil || objectID != sceneID(sourceKey) {
		return nil, "", 0, 0, false
	}
	properties, err := uniqueInlineObject(source["p"])
	if err != nil {
		return nil, "", 0, 0, false
	}
	imageValue, hasImage := properties["image"]
	if !hasImage {
		return nil, "", 0, 0, false
	}
	for name := range properties {
		switch name {
		case "image", "position", "width", "height", "rotation", "parent", "layer", "name", "dataBindings":
		default:
			return source["i"], "", 0, 0, false
		}
	}
	if rawStyle, exists := source["s"]; exists {
		style, err := uniqueInlineObject(rawStyle)
		if err != nil || len(style) != 0 {
			return source["i"], "", 0, 0, false
		}
	}
	width, okWidth := inlineNumber(properties["width"])
	height, okHeight := inlineNumber(properties["height"])
	position, err := uniqueInlineObject(properties["position"])
	if !okWidth || !okHeight || width <= 0 || height <= 0 || err != nil || len(position) != 2 {
		return source["i"], "", 0, 0, false
	}
	x, okX := inlineNumber(position["x"])
	y, okY := inlineNumber(position["y"])
	if !okX || !okY {
		return source["i"], "", 0, 0, false
	}
	// The transform must be exactly the matrix convertGeometry computes from
	// the source position/size/rotation, so a tampered object cannot smuggle
	// an arbitrary affine transform past the audit.
	rotation, _ := inlineNumber(properties["rotation"])
	c, s := math.Cos(rotation), math.Sin(rotation)
	expected := []float64{c, s, -s, c, x - c*width/2 + s*height/2, y - s*width/2 - c*height/2}
	if rotation == 0 {
		expected = []float64{1, 0, 0, 1, x - width/2, y - height/2}
	}
	var matrix []float64
	var geometry struct{ Width, Height float64 }
	if !okX || !okY || json.Unmarshal(object["transform"], &matrix) != nil || len(matrix) != 6 || json.Unmarshal(object["geometry"], &geometry) != nil || geometry.Width != width || geometry.Height != height {
		return source["i"], "", 0, 0, false
	}
	for i := range expected {
		if matrix[i] != expected[i] {
			return source["i"], "", 0, 0, false
		}
	}
	var value string
	if json.Unmarshal(imageValue, &value) != nil {
		return source["i"], "", 0, 0, false
	}
	return source["i"], value, width, height, true
}

func decodeInlineImage(value string) ([]byte, string, error) {
	var declared, encoded string
	switch {
	case strings.HasPrefix(value, "data:image/png;base64,"):
		declared, encoded = "image/png", strings.TrimPrefix(value, "data:image/png;base64,")
	case strings.HasPrefix(value, "data:image/jpeg;base64,"):
		declared, encoded = "image/jpeg", strings.TrimPrefix(value, "data:image/jpeg;base64,")
	default:
		return nil, "", errors.New("unsupported inline image")
	}
	if len(encoded) == 0 || len(encoded) > base64.StdEncoding.EncodedLen(assets.MaxImageBytes) {
		return nil, "", errors.New("inline image exceeds limit")
	}
	data, err := base64.StdEncoding.Strict().DecodeString(encoded)
	if err != nil || len(data) == 0 || len(data) > assets.MaxImageBytes || base64.StdEncoding.EncodeToString(data) != encoded {
		return nil, "", errors.New("invalid inline image encoding")
	}
	return data, declared, nil
}

// accept returns an empty Image for unsupported, corrupt or budget-exceeding
// input. A validated image that cannot be persisted aborts the stage instead.
func (b *inlineImageBudget) accept(data []byte, mime string, sceneImages map[string]bool, scenePixels int64) (assets.Image, error) {
	sum := sha256.Sum256(data)
	hash := hex.EncodeToString(sum[:])
	meta, cached := b.images[hash]
	if !cached {
		if len(b.images) >= inlineMaxBatchImages || b.bytes+int64(len(data)) > inlineMaxBatchBytes {
			return assets.Image{}, nil
		}
		cfg, format, err := image.DecodeConfig(bytes.NewReader(data))
		if err != nil || cfg.Width <= 0 || cfg.Height <= 0 || (format != "png" && format != "jpeg") || (format == "png" && mime != "image/png") || (format == "jpeg" && mime != "image/jpeg") {
			return assets.Image{}, nil
		}
		pixels := int64(cfg.Width) * int64(cfg.Height)
		if pixels <= 0 || pixels > inlineMaxImagePixels || b.pixels+pixels > inlineMaxBatchPixels {
			return assets.Image{}, nil
		}
		if !sceneImages[hash] && (len(sceneImages) >= inlineMaxSceneImages || scenePixels+pixels > inlineMaxScenePixels) {
			return assets.Image{}, nil
		}
		meta, err = assets.ValidateImage(data)
		if err != nil || meta.Hash != hash || meta.MIME != mime {
			return assets.Image{}, nil
		}
		if b.store == nil {
			return assets.Image{}, errors.New("inline image storage unavailable")
		}
		if b.storageLimit > 0 {
			if !b.storageChecked {
				used, err := assetStorageBytes(b.root, b.storageLimit)
				if err != nil {
					return assets.Image{}, err
				}
				b.storageRemaining = b.storageLimit - used
				b.storageChecked = true
			}
			if int64(len(data)) > b.storageRemaining {
				return assets.Image{}, errInlineStorageQuota
			}
		}
		stored, err := b.store(b.root, data)
		if err != nil || stored != meta {
			return assets.Image{}, errors.New("inline image storage failed")
		}
		if b.storageLimit > 0 {
			b.storageRemaining -= int64(len(data))
		}
		b.images[hash] = meta
		b.pixels += pixels
		b.bytes += int64(len(data))
	}
	if meta.MIME != mime || (!sceneImages[hash] && (len(sceneImages) >= inlineMaxSceneImages || scenePixels+int64(meta.Width)*int64(meta.Height) > inlineMaxScenePixels)) {
		return assets.Image{}, nil
	}
	return meta, nil
}

// convertInlineImages changes only verified image placeholders. Source data,
// unknown objects and unconfirmed dynamic bindings remain inert in compat.
func convertInlineImages(result Result, budget *inlineImageBudget) (Result, error) {
	if budget == nil || budget.images == nil {
		return result, errors.New("inline image budget unavailable")
	}
	before, err := scada.Validate(result.Scene)
	if err != nil || len(before.Assets) != 0 {
		return result, errors.New("invalid source scene for inline images")
	}
	var scene map[string]json.RawMessage
	var objects []json.RawMessage
	if json.Unmarshal(result.Scene, &scene) != nil || json.Unmarshal(scene["objects"], &objects) != nil {
		return result, errors.New("invalid source scene")
	}
	sceneImages := make(map[string]bool)
	converted := make(map[string]bool)
	resources := make([]map[string]string, 0)
	var scenePixels int64
	for i, raw := range objects {
		var object map[string]json.RawMessage
		if json.Unmarshal(raw, &object) != nil {
			return result, errors.New("invalid source object")
		}
		sourceID, encoded, width, height, eligible := inlineSource(object)
		if sourceID == nil {
			continue
		}
		if !eligible {
			result.Diagnostics = append(result.Diagnostics, Diagnostic{"warning", "INLINE_IMAGE_UNSUPPORTED", "内嵌图片包含未支持的几何或样式，仍为占位", sourceID, nil})
			continue
		}
		data, mime, err := decodeInlineImage(encoded)
		if err != nil {
			result.Diagnostics = append(result.Diagnostics, Diagnostic{"warning", "INLINE_IMAGE_INVALID", "内嵌图片格式无效或超出限制，仍为占位", sourceID, nil})
			continue
		}
		meta, err := budget.accept(data, mime, sceneImages, scenePixels)
		if err != nil {
			return result, err
		}
		if meta.Hash == "" {
			result.Diagnostics = append(result.Diagnostics, Diagnostic{"warning", "INLINE_IMAGE_INVALID", "内嵌图片损坏或超出资源预算，仍为占位", sourceID, nil})
			continue
		}
		if !sceneImages[meta.Hash] {
			sceneImages[meta.Hash] = true
			scenePixels += int64(meta.Width) * int64(meta.Height)
			resources = append(resources, map[string]string{"hash": meta.Hash, "mime": meta.MIME, "kind": "image"})
		}
		object["type"] = json.RawMessage(`"image"`)
		object["geometry"], err = json.Marshal(map[string]any{"width": width, "height": height, "assetHash": meta.Hash})
		if err != nil {
			return result, err
		}
		objects[i], err = json.Marshal(object)
		if err != nil {
			return result, err
		}
		sourceKey, err := key(sourceID)
		if err != nil {
			return result, errors.New("invalid source object ID")
		}
		converted[sourceKey] = true
	}
	if len(converted) == 0 {
		return result, nil
	}
	scene["objects"], err = json.Marshal(objects)
	if err != nil {
		return result, err
	}
	scene["assets"], err = json.Marshal(resources)
	if err != nil {
		return result, err
	}
	next, err := json.Marshal(scene)
	if err != nil {
		return result, err
	}
	if _, err = scada.Validate(next); err != nil {
		return result, fmt.Errorf("invalid scene after inline images: %w", err)
	}
	diagnostics := make([]Diagnostic, 0, len(result.Diagnostics)+1)
	for _, item := range result.Diagnostics {
		if item.Code == "UNSUPPORTED_IMAGE" || item.Code == "UNSUPPORTED_OBJECT" || item.Code == "UNSUPPORTED_TRANSFORM" {
			rawID, err := json.Marshal(item.SourceObjectID)
			if err == nil {
				if sourceKey, err := key(rawID); err == nil && converted[sourceKey] {
					continue
				}
			}
		}
		diagnostics = append(diagnostics, item)
	}
	diagnostics = append(diagnostics, Diagnostic{Severity: "info", Code: "INLINE_IMAGES_IMPORTED", Message: fmt.Sprintf("已识别 %d 个内嵌图片图元，图片缩放方式和显示效果仍需与原图核对", len(converted))})
	result.Scene, result.Diagnostics = next, diagnostics
	return result, nil
}
