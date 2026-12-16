package mgp

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"image"
	"image/png"
	"io"
	"math"
	"math/rand/v2"
	"reflect"
	"testing"

	"mini-scada/internal/mgp/convert"
)

type testHTSink struct {
	target   io.Writer
	closeErr error
	closed   bool
}

func (s *testHTSink) Write(p []byte) (int, error) { return s.target.Write(p) }
func (s *testHTSink) Close() error {
	s.closed = true
	return s.closeErr
}

type testHTWriterFunc func([]byte) (int, error)

func (f testHTWriterFunc) Write(p []byte) (int, error) { return f(p) }

func TestWorkerHTWriterBoundaryAndFailure(t *testing.T) {
	const name = "editable.ht.json"
	ctx := context.Background()
	model := map[string]any{"z": "<tag>&", "d": []any{}, "note": "keep escaped newline\n"}
	pretty, err := marshalJSON(model)
	if err != nil {
		t.Fatal(err)
	}
	encoded := compactWorkerHTFixture(t, pretty)
	limit := int64(len(encoded))
	t.Run("exact output cap", func(t *testing.T) {
		var target bytes.Buffer
		sink := &testHTSink{target: &target}
		file, err := writeWorkerHT(ctx, name, model, limit, func(string) (io.WriteCloser, error) { return sink, nil })
		sum := sha256.Sum256(encoded)
		if err != nil || !sink.closed || !bytes.Equal(encoded, target.Bytes()) ||
			file.Name != name || file.MIME != "application/json" || file.Size != limit || file.SHA256 != hex.EncodeToString(sum[:]) ||
			bytes.HasSuffix(target.Bytes(), []byte{'\n'}) || !bytes.Contains(target.Bytes(), []byte("<tag>&")) {
			t.Fatalf("unexpected exact-cap output: %+v; closed=%t error=%v", file, sink.closed, err)
		}
	})
	t.Run("one byte over cap", func(t *testing.T) {
		var target bytes.Buffer
		sink := &testHTSink{target: &target}
		file, err := writeWorkerHT(ctx, name, model, limit-1, func(string) (io.WriteCloser, error) { return sink, nil })
		if err == nil || !sink.closed || file != (ManifestFile{}) || int64(target.Len()) > limit-1 {
			t.Fatalf("oversize registered or exceeded cap: %+v; bytes=%d closed=%t error=%v", file, target.Len(), sink.closed, err)
		}
	})
	sinkErr := errors.New("synthetic sink error")
	for _, tc := range []struct {
		name     string
		target   io.Writer
		closeErr error
		value    any
		wantErr  error
	}{
		{"write fails", testHTWriterFunc(func([]byte) (int, error) { return 0, sinkErr }), nil, model, sinkErr},
		{"short write", testHTWriterFunc(func(p []byte) (int, error) { return len(p) - 1, nil }), nil, model, io.ErrShortWrite},
		{"close fails", io.Discard, sinkErr, model, sinkErr},
		{"unsupported JSON", io.Discard, nil, math.NaN(), nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			sink := &testHTSink{target: tc.target, closeErr: tc.closeErr}
			file, err := writeWorkerHT(ctx, name, tc.value, limit, func(string) (io.WriteCloser, error) { return sink, nil })
			if err == nil || (tc.wantErr != nil && !errors.Is(err, tc.wantErr)) || !sink.closed || file != (ManifestFile{}) {
				t.Fatalf("sink failure gave successful artifact: %+v; closed=%t error=%v", file, sink.closed, err)
			}
		})
	}
	t.Run("open fails", func(t *testing.T) {
		file, err := writeWorkerHT(ctx, name, model, limit, func(string) (io.WriteCloser, error) { return nil, sinkErr })
		if !errors.Is(err, sinkErr) || file != (ManifestFile{}) {
			t.Fatalf("open failure yielded an artifact: %+v %v", file, err)
		}
	})
	t.Run("missing writer", func(t *testing.T) {
		file, err := writeWorkerHT(ctx, name, model, limit, func(string) (io.WriteCloser, error) { return nil, nil })
		if err == nil || file != (ManifestFile{}) {
			t.Fatalf("missing sink yielded an artifact: %+v %v", file, err)
		}
	})
	t.Run("cancel while writing", func(t *testing.T) {
		cancelCtx, cancel := context.WithCancel(ctx)
		defer cancel()
		sink := &testHTSink{target: testHTWriterFunc(func(p []byte) (int, error) {
			cancel()
			return len(p), nil
		})}
		file, err := writeWorkerHT(cancelCtx, name, model, limit, func(string) (io.WriteCloser, error) { return sink, nil })
		if !errors.Is(err, context.Canceled) || !sink.closed || file != (ManifestFile{}) {
			t.Fatalf("cancelled sink yielded an artifact: %+v; closed=%t error=%v", file, sink.closed, err)
		}
	})
	t.Run("cancelled before open", func(t *testing.T) {
		cancelCtx, cancel := context.WithCancel(ctx)
		cancel()
		if _, err := writeWorkerHT(cancelCtx, name, model, limit, func(string) (io.WriteCloser, error) {
			t.Fatal("cancelled sink was opened")
			return nil, nil
		}); !errors.Is(err, context.Canceled) {
			t.Fatal(err)
		}
	})
	t.Run("split writes retain only terminal LF", func(t *testing.T) {
		var target bytes.Buffer
		w := &workerHTWriter{ctx: ctx, dst: &target, limit: limit, digest: sha256.New()}
		for _, p := range [][]byte{encoded[:1], nil, encoded[1:], []byte{'\n'}} {
			if n, err := w.Write(p); n != len(p) || err != nil {
				t.Fatalf("split write: n=%d err=%v", n, err)
			}
		}
		sum := sha256.Sum256(encoded)
		if err := w.finish(); err != nil || !bytes.Equal(target.Bytes(), encoded) || w.size != limit ||
			!bytes.Equal(w.digest.Sum(nil), sum[:]) {
			t.Fatalf("split write changed bytes or digest: %v", err)
		}
	})
}

func TestWorkerHTRejectsUnknownModeBeforeOpening(t *testing.T) {
	result, err := ConvertWorkerContext(context.Background(), nil, "unknown", 1024, func(string) (io.WriteCloser, error) {
		t.Fatal("invalid mode opened an output file")
		return nil, nil
	})
	if err == nil || result != nil {
		t.Fatalf("invalid mode succeeded: %v", err)
	}
}

func compactWorkerHTFixture(t *testing.T, pretty []byte) []byte {
	t.Helper()
	var compact bytes.Buffer
	if err := json.Compact(&compact, pretty); err != nil {
		t.Fatal(err)
	}
	if compact.Len() >= len(pretty) {
		t.Fatal("fixture no longer distinguishes compact and indented HT")
	}
	return compact.Bytes()
}

func TestWorkerHTLargePNGSerializationParity(t *testing.T) {
	// Synthesize fixed high-entropy PNG data solely to exercise the large HT
	// payload path. Keep source/parser behavior under the repository fixtures.
	const size = 1024
	im := image.NewNRGBA(image.Rect(0, 0, size, size))
	pixels := rand.NewChaCha8([32]byte{31})
	if _, err := pixels.Read(im.Pix); err != nil {
		t.Fatal(err)
	}
	var imageBytes bytes.Buffer
	if err := (&png.Encoder{CompressionLevel: png.NoCompression}).Encode(&imageBytes, im); err != nil {
		t.Fatal(err)
	}
	pngData := imageBytes.Bytes()
	uri := "data:image/png;base64," + base64.StdEncoding.EncodeToString(pngData)
	if len(uri) < 5<<20 {
		t.Fatal("fixture did not reach the intended large payload tier")
	}
	stages := fakeStages(t)
	stages.ExportHT = func(context.Context, Graph) (map[string]any, []any, error) {
		return map[string]any{
			"v": "8.1.3", "d": []any{
				map[string]any{"i": 1, "c": "ht.Node", "p": map[string]any{"name": "MGP 页面背景", "width": size, "height": size}},
				map[string]any{"i": 2, "c": "ht.Node", "p": map[string]any{"image": uri, "name": "<图像>&"}},
			},
		}, nil, nil
	}
	stages.Render = func(context.Context, Graph) ([]byte, []any, error) { return pngData, nil, nil }
	stages.Overlay = func(ctx context.Context, model map[string]any, png []byte) (map[string]any, []any, error) {
		overlay, _, err := convert.MakePNGOverlayContext(ctx, model, png)
		return overlay, nil, err
	}
	ctx := context.Background()
	for _, mode := range []string{ModeEditable, ModeAppearance, ModeHybrid} {
		t.Run(mode, func(t *testing.T) {
			original, err := ConvertWithContext(ctx, stages, []byte("synthetic model"), mode)
			if err != nil {
				t.Fatal(err)
			}
			noOpen := func(string) (io.WriteCloser, error) {
				t.Fatal("PNG source entered the rectangle-only compact path")
				return nil, nil
			}
			candidate, err := convertWithHTSerializer(ctx, stages, []byte("synthetic model"), mode, workerHTSerializer(ctx, mode, 50<<20, noOpen))
			if err != nil || !reflect.DeepEqual(candidate, original) {
				t.Fatalf("PNG legacy artifacts differed: %v", err)
			}
		})
	}
}

func rectangleWorkerHTFixture(n int) map[string]any {
	position := map[string]any{"x": 3.0, "y": 2.0}
	corners := []any{
		map[string]any{"x": 1.0, "y": 1.0}, map[string]any{"x": 5.0, "y": 1.0},
		map[string]any{"x": 5.0, "y": 3.0}, map[string]any{"x": 1.0, "y": 3.0},
	}
	records := make([]any, n)
	records[0] = map[string]any{
		"c": "ht.Node", "i": 1,
		"p": map[string]any{"position": position, "width": 6, "height": 4, "name": "MGP 页面背景"},
		"s": map[string]any{"shape": "rect", "shape.background": "#ffffff", "shape.border.width": 0},
	}
	for i := 1; i < n; i++ {
		records[i] = map[string]any{
			"i": i + 1, "c": "ht.Shape",
			"a": map[string]any{"mgp.id": uint32(i + 10), "mgp.type": 23},
			"p": map[string]any{"position": position, "width": 4.0, "height": 2.0, "closePath": true, "points": map[string]any{"__a": corners}},
			"s": map[string]any{"shape.background": "#ffffff", "shape.border.width": 1.0, "shape.border.color": "#000000"},
		}
	}
	return map[string]any{"v": "8.1.3", "d": records, "p": map[string]any{"autoAdjustIndex": true, "hierarchicalRendering": false}}
}

func TestWorkerHTCompactOnlyVerifiedLargeRectangles(t *testing.T) {
	for _, tc := range []struct {
		name, mode string
		numRecords int
		alterLast  func([]any)
		compact    bool
	}{
		{"below threshold", ModeEditable, 4095, nil, false},
		{"at threshold", ModeEditable, 4096, nil, true},
		{"appearance is always legacy", ModeAppearance, 4096, nil, false},
		{"hybrid is always legacy", ModeHybrid, 4096, nil, false},
		{"last has image", ModeEditable, 4096, func(d []any) {
			d[len(d)-1].(map[string]any)["p"].(map[string]any)["image"] = "data:image/png;base64,AQ=="
		}, false},
		{"last has unknown property", ModeEditable, 4096, func(d []any) {
			d[len(d)-1].(map[string]any)["p"].(map[string]any)["future"] = true
		}, false},
		{"last has unknown record shape", ModeEditable, 4096, func(d []any) {
			d[len(d)-1] = []any{"future record"}
		}, false},
		{"last has unknown class", ModeEditable, 4096, func(d []any) {
			d[len(d)-1].(map[string]any)["c"] = "ht.Unknown"
		}, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			model := rectangleWorkerHTFixture(tc.numRecords)
			if tc.alterLast != nil {
				tc.alterLast(model["d"].([]any))
			}
			const name = "editable.ht.json"
			pretty, legacyFile, err := serializeHTBytes(name, model)
			if err != nil {
				t.Fatal(err)
			}
			var dst bytes.Buffer
			sink := &testHTSink{target: &dst}
			data, file, err := workerHTSerializer(context.Background(), tc.mode, 50<<20, func(string) (io.WriteCloser, error) {
				if !tc.compact {
					t.Fatal("non-eligible model opened a compact sink")
				}
				return sink, nil
			})(name, model)
			if err != nil {
				t.Fatal(err)
			}
			if !tc.compact {
				if !bytes.Equal(data, pretty) || file != legacyFile {
					t.Fatal("fallback did not retain original formatted bytes and manifest")
				}
				return
			}
			want := compactWorkerHTFixture(t, pretty)
			sum := sha256.Sum256(want)
			if data != nil || !sink.closed || !bytes.Equal(dst.Bytes(), want) ||
				file.Name != name || file.MIME != legacyFile.MIME || file.Size != int64(len(want)) || file.SHA256 != hex.EncodeToString(sum[:]) {
				t.Fatal("qualified model was not compacted identically with its new manifest")
			}
		})
	}
}
