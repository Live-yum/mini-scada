package mgp

import (
	"archive/zip"
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"image"
	"image/png"
	"strings"
	"unicode"

	"golang.org/x/image/draw"
)

// HTPackage builds the resource ZIP used by the HT editor. It is
// distinct from the internal conversion worker's manifest/files protocol.
func HTPackage(result *Result, root, name, mode string) ([]byte, error) {
	validName := func(value string) bool {
		return value != "" && value != "." && value != ".." && value == strings.TrimSpace(value) && !strings.ContainsAny(value, `"&*/:<>?\^|`) && !strings.ContainsFunc(value, unicode.IsControl)
	}
	if result == nil || !validName(root) || !validName(name) {
		return nil, errors.New("HT目录或画面名称无效")
	}
	model := result.EditableHT
	switch mode {
	case ModeEditable:
	case ModeAppearance:
		model = result.AppearanceHT
	default:
		return nil, errors.New("HT包仅支持 editable 或 appearance 模式")
	}
	var ht struct {
		Version string            `json:"v"`
		Data    []json.RawMessage `json:"d"`
	}
	if len(model) > 20<<20 || json.Unmarshal(model, &ht) != nil || ht.Version == "" || ht.Data == nil {
		return nil, errors.New("HT 模型无效或超过 20 MiB")
	}
	config, err := png.DecodeConfig(bytes.NewReader(result.PreviewPNG))
	if err != nil || config.Width <= 0 || config.Height <= 0 || config.Width > 10000 || config.Height > 10000 || int64(config.Width)*int64(config.Height) > 40000000 {
		return nil, errors.New("预览 PNG 无效或尺寸过大")
	}
	preview, err := png.Decode(bytes.NewReader(result.PreviewPNG))
	if err != nil {
		return nil, err
	}
	w, h := config.Width, config.Height
	if w > 256 || h > 256 {
		if w >= h {
			h = max(1, h*256/w)
			w = 256
		} else {
			w = max(1, w*256/h)
			h = 256
		}
	}
	thumb := image.NewRGBA(image.Rect(0, 0, w, h))
	draw.CatmullRom.Scale(thumb, thumb.Bounds(), preview, preview.Bounds(), draw.Over, nil)
	var imageBytes bytes.Buffer
	if err := png.Encode(&imageBytes, thumb); err != nil {
		return nil, err
	}
	var output bytes.Buffer
	archive := zip.NewWriter(&output)
	base := "storage/displays/" + root + "/" + name
	for _, entry := range []struct {
		path    string
		content []byte
	}{{base + ".json", model}, {base + ".png", imageBytes.Bytes()}} {
		writer, err := archive.Create(entry.path)
		if err != nil {
			return nil, err
		}
		if _, err = writer.Write(entry.content); err != nil {
			return nil, err
		}
	}
	if err := archive.Close(); err != nil {
		return nil, err
	}
	if output.Len() > 49<<20 {
		return nil, fmt.Errorf("HT ZIP 超过 49 MiB")
	}
	return output.Bytes(), nil
}
