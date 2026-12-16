package mgp

import (
	"archive/zip"
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"image"
	"image/png"
	"io"
	"strings"
	"unicode"

	"golang.org/x/image/draw"
)

const maxHTArchiveBytes = 49 << 20

// HTPackage builds the HT editor resource ZIP in memory. Prefer WriteHTPackage
// when the caller can stage the archive in a file or another bounded sink.
func HTPackage(result *Result, root, name, mode string) ([]byte, error) {
	var archive bytes.Buffer
	if err := WriteHTPackage(&archive, result, root, name, mode); err != nil {
		return nil, err
	}
	return archive.Bytes(), nil
}

// htDataArray validates the type of "d" without retaining per-record
// RawMessage copies. json.Unmarshal still validates the entire document before
// calling this method, including all array elements. Repeated d keys keep the
// prior unmarshal's array/null semantics and wrong types still fail closed.
type htDataArray bool

func (a *htDataArray) UnmarshalJSON(data []byte) error {
	if len(data) > 0 && data[0] == '[' {
		*a = true
		return nil
	}
	if bytes.Equal(data, []byte("null")) {
		*a = false
		return nil
	}
	return errors.New("HT 图元列表无效")
}

func validHTPackageModel(model []byte) bool {
	var ht struct {
		Version string      `json:"v"`
		Data    htDataArray `json:"d"`
	}
	return len(model) <= 20<<20 && json.Unmarshal(model, &ht) == nil && ht.Version != "" && bool(ht.Data)
}

type htArchiveWriter struct {
	target    io.Writer
	remaining int
}

func (w *htArchiveWriter) Write(data []byte) (int, error) {
	if len(data) > w.remaining {
		return 0, fmt.Errorf("HT ZIP 超过 49 MiB")
	}
	n, err := w.target.Write(data)
	w.remaining -= n
	if err == nil && n != len(data) {
		err = io.ErrShortWrite
	}
	return n, err
}

// WriteHTPackage builds the HT editor resource ZIP, distinct from the MGP
// worker protocol. It validates the model and fully decodes the PNG before the
// first write. On error, dst may contain a prefix; call with a private sink and
// publish it only after success. The archive size limit includes the ZIP
// central directory.
func WriteHTPackage(dst io.Writer, result *Result, root, name, mode string) error {
	validName := func(value string) bool {
		return value != "" && value != "." && value != ".." && value == strings.TrimSpace(value) && !strings.ContainsAny(value, `"&*/:<>?\^|`) && !strings.ContainsFunc(value, unicode.IsControl)
	}
	if result == nil || !validName(root) || !validName(name) {
		return errors.New("HT目录或画面名称无效")
	}
	if dst == nil {
		return errors.New("HT ZIP 输出不可用")
	}
	model := result.EditableHT
	switch mode {
	case ModeEditable:
	case ModeAppearance:
		model = result.AppearanceHT
	default:
		return errors.New("HT包仅支持 editable 或 appearance 模式")
	}
	if !validHTPackageModel(model) {
		return errors.New("HT 模型无效或超过 20 MiB")
	}
	config, err := png.DecodeConfig(bytes.NewReader(result.PreviewPNG))
	if err != nil || config.Width <= 0 || config.Height <= 0 || config.Width > 10000 || config.Height > 10000 || int64(config.Width)*int64(config.Height) > 40000000 {
		return errors.New("预览 PNG 无效或尺寸过大")
	}
	preview, err := png.Decode(bytes.NewReader(result.PreviewPNG))
	if err != nil {
		return err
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
		return err
	}
	archive := zip.NewWriter(&htArchiveWriter{target: dst, remaining: maxHTArchiveBytes})
	base := "storage/displays/" + root + "/" + name
	for _, entry := range []struct {
		path    string
		content []byte
	}{{base + ".json", model}, {base + ".png", imageBytes.Bytes()}} {
		writer, err := archive.Create(entry.path)
		if err != nil {
			return err
		}
		if _, err = writer.Write(entry.content); err != nil {
			return err
		}
	}
	return archive.Close()
}
