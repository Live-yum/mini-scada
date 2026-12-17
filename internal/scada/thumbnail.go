package scada

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"html"
	"math"
	"strconv"
	"strings"
)

const (
	thumbnailWidth      = 320
	thumbnailMaxHeight  = 1000
	thumbnailMaxObjects = 2000
	// One embedded raster is capped at 512 KiB so a single oversized draft
	// asset cannot inflate the thumbnail response.
	thumbnailMaxImageBytes = 512 << 10
	// The object limit still allows 2000 image objects; without a total budget
	// a thumbnail could otherwise grow into an unbounded SVG. Oversized payloads
	// fall back to the placeholder box, never to an error.
	thumbnailMaxImagePayload = 8 << 20
)

type thumbScene struct {
	Canvas struct {
		Width      float64 `json:"width"`
		Height     float64 `json:"height"`
		Background any     `json:"background"`
	} `json:"canvas"`
	Layers []struct {
		ID      string `json:"id"`
		Visible *bool  `json:"visible"`
	} `json:"layers"`
	Objects []map[string]any `json:"objects"`
}

type thumbMatrix [6]float64

func thumbNum(value any) (float64, bool) {
	number, ok := value.(float64)
	if !ok || math.IsNaN(number) || math.IsInf(number, 0) || math.Abs(number) > 1e7 {
		return 0, false
	}
	return number, true
}
func thumbString(value any, limit int) string {
	text, ok := value.(string)
	if !ok || len(text) > limit {
		return ""
	}
	return text
}
func thumbColor(value any) string {
	text := strings.ToLower(thumbString(value, 32))
	switch text {
	case "none", "transparent", "black", "white":
		return text
	}
	if len(text) != 4 && len(text) != 5 && len(text) != 7 && len(text) != 9 {
		return ""
	}
	if text[0] != '#' {
		return ""
	}
	for _, c := range text[1:] {
		if !((c >= '0' && c <= '9') || (c >= 'a' && c <= 'f')) {
			return ""
		}
	}
	return text
}
func thumbMap(value any) map[string]any {
	result, _ := value.(map[string]any)
	return result
}
func thumbAttr(value float64) string { return strconv.FormatFloat(value, 'f', -1, 64) }
func thumbMatrixOf(value any) (thumbMatrix, bool) {
	items, ok := value.([]any)
	if !ok || len(items) != 6 {
		return thumbMatrix{}, false
	}
	var out thumbMatrix
	for i, item := range items {
		number, ok := thumbNum(item)
		if !ok {
			return thumbMatrix{}, false
		}
		out[i] = number
	}
	return out, true
}
func thumbMultiply(a, b thumbMatrix) thumbMatrix {
	return thumbMatrix{
		a[0]*b[0] + a[2]*b[1], a[1]*b[0] + a[3]*b[1],
		a[0]*b[2] + a[2]*b[3], a[1]*b[2] + a[3]*b[3],
		a[0]*b[4] + a[2]*b[5] + a[4], a[1]*b[4] + a[3]*b[5] + a[5],
	}
}

// thumbIsAssetHash mirrors the content-addressed asset digest format. The hash
// is checked before the loader is called, so a draft scene cannot turn the
// thumbnail endpoint into a probe for arbitrary file names or database values.
func thumbIsAssetHash(hash string) bool {
	if len(hash) != 64 {
		return false
	}
	for i := 0; i < len(hash); i++ {
		c := hash[i]
		if !((c >= '0' && c <= '9') || (c >= 'a' && c <= 'f')) {
			return false
		}
	}
	return true
}

// thumbImageMagicMIME identifies the only raster formats a thumbnail may embed.
// The detection is by content magic bytes; the loader-declared content type and
// any filename or extension are deliberately ignored because they are advisory.
func thumbImageMagicMIME(data []byte) string {
	switch {
	case len(data) >= 8 && bytes.Equal(data[:8], []byte{0x89, 'P', 'N', 'G', 0x0d, 0x0a, 0x1a, 0x0a}):
		return "image/png"
	case len(data) >= 3 && data[0] == 0xff && data[1] == 0xd8 && data[2] == 0xff:
		return "image/jpeg"
	default:
		return ""
	}
}

type thumbImageAsset struct {
	uri string
	ok  bool
}

// thumbImageLoader resolves a content-addressed draft asset. A nil loader keeps
// the plain placeholder rendering used when only the scene JSON is available.
type thumbImageLoader func(hash string, maxBytes int) (data []byte, contentType string, err error)

// thumbImages memoizes loaded assets for one render and enforces the payload
// budget. Every failure mode (missing loader, unknown hash, loader error,
// unsupported magic, oversized bytes, budget exhaustion) degrades to the
// existing neutral placeholder instead of failing the whole thumbnail.
type thumbImages struct {
	load     thumbImageLoader
	memo     map[string]thumbImageAsset
	embedded int
}

func newThumbImages(load thumbImageLoader) *thumbImages {
	return &thumbImages{load: load, memo: map[string]thumbImageAsset{}}
}

// dataURI returns a self-contained, attribute-safe data URI for one image
// object, or false when the object must keep the placeholder box.
func (t *thumbImages) dataURI(hash string) (string, bool) {
	if t == nil || t.load == nil || !thumbIsAssetHash(hash) {
		return "", false
	}
	remaining := thumbnailMaxImagePayload - t.embedded
	// PNG has the shortest supported prefix. The loader can use this
	// conservative byte budget before reading files; check the real MIME
	// prefix and encoded length before allocating the returned URI.
	maxBytes := min(thumbnailMaxImageBytes, (remaining-len("data:image/png;base64,"))/4*3)
	if maxBytes < 3 { // even the shortest accepted image signature cannot fit
		return "", false
	}
	asset, cached := t.memo[hash]
	if !cached {
		data, _, err := t.load(hash, maxBytes)
		if err == nil && len(data) > 0 && len(data) <= maxBytes {
			if mime := thumbImageMagicMIME(data); mime != "" {
				prefix := "data:" + mime + ";base64,"
				if len(prefix)+base64.StdEncoding.EncodedLen(len(data)) <= remaining {
					// Standard base64 cannot break out of the attribute.
					asset = thumbImageAsset{uri: prefix + base64.StdEncoding.EncodeToString(data), ok: true}
				}
			}
		}
		// The remaining budget only shrinks, so a rejected hash never has
		// to be loaded or encoded again during the same thumbnail.
		t.memo[hash] = asset
	}
	if !asset.ok || len(asset.uri) > remaining {
		return "", false
	}
	t.embedded += len(asset.uri)
	return asset.uri, true
}

// RenderThumbnail produces a bounded, script-free SVG preview of a draft scene.
// Raster image objects are rendered as neutral placeholder boxes because no
// asset loader is supplied; see RenderThumbnailWithImages for inlining.
// The output is approximate (no browser font metrics) and must not be treated
// as pixel-accurate acceptance.
func RenderThumbnail(raw []byte) ([]byte, error) {
	return RenderThumbnailWithImages(raw, nil)
}

// RenderThumbnailWithImages is RenderThumbnail with a content-addressed image
// loader. When load is non-nil, an image object whose geometry.assetHash names
// a PNG/JPEG of at most 512 KiB is inlined as a base64 data URI; every other
// case keeps the placeholder box. The result is still approximate, never a
// pixel-accurate render.
func RenderThumbnailWithImages(raw []byte, load func(hash string) ([]byte, string, error)) ([]byte, error) {
	if load == nil {
		return renderThumbnailWithBudget(raw, nil)
	}
	return renderThumbnailWithBudget(raw, func(hash string, _ int) ([]byte, string, error) { return load(hash) })
}

func renderThumbnailWithBudget(raw []byte, load thumbImageLoader) ([]byte, error) {
	if len(raw) > MaxSceneBytes {
		return nil, errors.New("scene too large for thumbnail")
	}
	var scene thumbScene
	if err := json.Unmarshal(raw, &scene); err != nil {
		return nil, err
	}
	width, height := scene.Canvas.Width, scene.Canvas.Height
	if !(width > 0) || !(height > 0) || math.IsInf(width, 0) || math.IsInf(height, 0) || math.IsNaN(width) || math.IsNaN(height) {
		return nil, errors.New("invalid thumbnail canvas")
	}
	actualHeight := int(math.Round(thumbnailWidth * height / width))
	if actualHeight < 60 {
		actualHeight = 60
	}
	if actualHeight > thumbnailMaxHeight {
		actualHeight = thumbnailMaxHeight
	}
	images := newThumbImages(load)
	layerVisible := map[string]bool{}
	for _, layer := range scene.Layers {
		layerVisible[layer.ID] = layer.Visible == nil || *layer.Visible
	}
	objects := scene.Objects
	truncated := false
	if len(objects) > thumbnailMaxObjects {
		objects = objects[:thumbnailMaxObjects]
		truncated = true
	}
	index := map[string]int{}
	for i := range objects {
		if id := thumbString(objects[i]["id"], 256); id != "" {
			index[id] = i
		}
	}
	memo := map[string]thumbMatrix{}
	visiting := map[string]bool{}
	identity := thumbMatrix{1, 0, 0, 1, 0, 0}
	var world func(id string, depth int) (thumbMatrix, bool)
	world = func(id string, depth int) (thumbMatrix, bool) {
		if value, ok := memo[id]; ok {
			return value, true
		}
		if depth > 32 || visiting[id] {
			return identity, false
		}
		position, ok := index[id]
		if !ok {
			return identity, false
		}
		local, ok := thumbMatrixOf(objects[position]["transform"])
		if !ok {
			return identity, false
		}
		visiting[id] = true
		if parent := thumbString(objects[position]["parentId"], 256); parent != "" {
			if parentMatrix, parentOK := world(parent, depth+1); parentOK {
				local = thumbMultiply(parentMatrix, local)
			}
		}
		delete(visiting, id)
		memo[id] = local
		return local, true
	}
	var out strings.Builder
	fmt.Fprintf(&out, "<svg xmlns=\"http://www.w3.org/2000/svg\" width=\"%d\" height=\"%d\" viewBox=\"0 0 %s %s\" role=\"img\">", thumbnailWidth, actualHeight, thumbAttr(width), thumbAttr(height))
	// Use the same allowlisted color vocabulary as other SVG fills. Legacy
	// drawings without a valid background retain the previous white default.
	background := thumbColor(strings.TrimSpace(thumbString(scene.Canvas.Background, 32)))
	if background == "" {
		background = "#ffffff"
	}
	fmt.Fprintf(&out, "<rect width=\"%s\" height=\"%s\" fill=\"%s\"/>", thumbAttr(width), thumbAttr(height), background)
	for i := range objects {
		object := objects[i]
		id := thumbString(object["id"], 256)
		if id == "" || !layerVisible[thumbString(object["layerId"], 256)] {
			continue
		}
		if visible, ok := object["visible"].(bool); ok && !visible {
			continue
		}
		typ := thumbString(object["type"], 32)
		if typ == "group" || typ == "placeholder" {
			continue
		}
		matrix, matrixOK := world(id, 0)
		if !matrixOK {
			continue
		}
		geometry, style := thumbMap(object["geometry"]), thumbMap(object["style"])
		fill, stroke := thumbColor(style["fill"]), thumbColor(style["stroke"])
		strokeWidth, opacity := 1.0, 1.0
		if value, ok := thumbNum(style["strokeWidth"]); ok && value >= 0 && value <= 100 {
			strokeWidth = value
		}
		if value, ok := thumbNum(style["opacity"]); ok && value >= 0 && value <= 1 {
			opacity = value
		}
		styleAttr := " fill=\"none\""
		if fill != "" {
			styleAttr = " fill=\"" + fill + "\""
		}
		if stroke != "" {
			styleAttr += " stroke=\"" + stroke + "\" stroke-width=\"" + thumbAttr(strokeWidth) + "\""
		}
		fmt.Fprintf(&out, "<g transform=\"matrix(%s %s %s %s %s %s)\" opacity=\"%s\">",
			thumbAttr(matrix[0]), thumbAttr(matrix[1]), thumbAttr(matrix[2]), thumbAttr(matrix[3]), thumbAttr(matrix[4]), thumbAttr(matrix[5]), thumbAttr(opacity))
		switch typ {
		case "rect":
			w, wok := thumbNum(geometry["width"])
			h, hok := thumbNum(geometry["height"])
			if wok && hok && w > 0 && h > 0 {
				fmt.Fprintf(&out, "<rect width=\"%s\" height=\"%s\"%s/>", thumbAttr(w), thumbAttr(h), styleAttr)
			}
		case "ellipse":
			w, wok := thumbNum(geometry["width"])
			h, hok := thumbNum(geometry["height"])
			if wok && hok && w > 0 && h > 0 {
				fmt.Fprintf(&out, "<ellipse cx=\"%s\" cy=\"%s\" rx=\"%s\" ry=\"%s\"%s/>", thumbAttr(w/2), thumbAttr(h/2), thumbAttr(w/2), thumbAttr(h/2), styleAttr)
			}
		case "text":
			value := []rune(thumbString(geometry["text"], 4096))
			if len(value) > 200 {
				value = value[:200]
			}
			fontSize := 16.0
			if size, ok := thumbNum(style["fontSize"]); ok && size >= 1 && size <= 512 {
				fontSize = size
			}
			textColor := "#172b3a"
			if fill != "" && fill != "none" && fill != "transparent" {
				textColor = fill
			}
			fmt.Fprintf(&out, "<text y=\"%s\" font-size=\"%s\" fill=\"%s\">%s</text>", thumbAttr(fontSize), thumbAttr(fontSize), textColor, html.EscapeString(string(value)))
		case "polyline":
			points, ok := geometry["points"].([]any)
			if !ok || len(points) == 0 || len(points) > 100000 {
				break
			}
			pairs := make([]string, 0, len(points))
			for _, rawPoint := range points {
				point := thumbMap(rawPoint)
				x, xok := thumbNum(point["x"])
				y, yok := thumbNum(point["y"])
				if !xok || !yok {
					pairs = nil
					break
				}
				pairs = append(pairs, thumbAttr(x)+","+thumbAttr(y))
			}
			if len(pairs) == 0 {
				break
			}
			tag := "polyline"
			if closed, _ := geometry["closed"].(bool); closed {
				tag = "polygon"
			}
			fmt.Fprintf(&out, "<%s points=\"%s\"%s/>", tag, strings.Join(pairs, " "), styleAttr)
		case "image":
			w, wok := thumbNum(geometry["width"])
			h, hok := thumbNum(geometry["height"])
			if wok && hok && w > 0 && h > 0 {
				if uri, ok := images.dataURI(thumbString(geometry["assetHash"], 64)); ok {
					fmt.Fprintf(&out, "<image width=\"%s\" height=\"%s\" preserveAspectRatio=\"xMidYMid slice\" href=\"%s\"/>", thumbAttr(w), thumbAttr(h), uri)
				} else {
					out.WriteString("<!--image-placeholder-->")
					fmt.Fprintf(&out, "<rect width=\"%s\" height=\"%s\" fill=\"#dfe7ee\" stroke=\"#aab8c4\"/>", thumbAttr(w), thumbAttr(h))
				}
			}
		default:
			out.WriteString("<rect width=\"24\" height=\"24\" fill=\"#fff3cd\" stroke=\"#cc8500\"/>")
		}
		out.WriteString("</g>")
	}
	if truncated {
		out.WriteString("<!--truncated-->")
	}
	out.WriteString("</svg>")
	return []byte(out.String()), nil
}
