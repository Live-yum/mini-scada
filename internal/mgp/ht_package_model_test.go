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
	"math/rand"
	"testing"
)

func legacyHTPackageModel(model []byte) bool {
	var ht struct {
		Version string            `json:"v"`
		Data    []json.RawMessage `json:"d"`
	}
	return len(model) <= 20<<20 && json.Unmarshal(model, &ht) == nil && ht.Version != "" && ht.Data != nil
}

func TestHTPackageValidationMatchesLegacy(t *testing.T) {
	for _, input := range []string{
		`{"v":"8","d":[]}`, `{"v":"8","d":[1,{"a":"b"},null,true]}`,
		`{"v":"8","D":[{}],"d":[]}`, `{"V":"8","d":[]}`,
		`{"v":"8","v":null,"d":[null]}`, `{"v":"8","d":null,"d":[]}`,
		`{"v":"8","d":[[]],"d":null}`, `{"v":"8","d":1,"d":[]}`, `{"v":"8","d":[],"d":{}}`,
		`{"v":"8","d":null}`, `{"v":null,"d":[]}`, `{"v":"8","d":[],"v":0,"v":"8"}`,
		`{"v":"8","d":[null,]}`, `{"v":"8","d":[]}extra`, `{"v":"8","d":[[]]}`, `null`,
	} {
		if got, want := validHTPackageModel([]byte(input)), legacyHTPackageModel([]byte(input)); got != want {
			t.Errorf("%s: result %v; legacy %v", input, got, want)
		}
	}
}

type shortHTBuffer struct{}

func (shortHTBuffer) Write(data []byte) (int, error) { return len(data) - 1, nil }

func TestHTArchiveBoundedWriter(t *testing.T) {
	var dst bytes.Buffer
	w := htArchiveWriter{target: &dst, remaining: 5}
	if n, err := w.Write([]byte("12345")); n != 5 || err != nil {
		t.Fatalf("exact bound: %d %v", n, err)
	}
	if n, err := w.Write([]byte("6")); n != 0 || err == nil || dst.String() != "12345" {
		t.Fatalf("over bound: %d %v %q", n, err, dst.String())
	}
	w = htArchiveWriter{target: shortHTBuffer{}, remaining: 5}
	if n, err := w.Write([]byte("12345")); n != 4 || !errors.Is(err, io.ErrShortWrite) {
		t.Fatalf("short write: %d %v", n, err)
	}
	// Count finish metadata as well as the member body.
	dst.Reset()
	limited := zip.NewWriter(&htArchiveWriter{target: &dst, remaining: 50})
	file, err := limited.Create("x")
	if err != nil {
		t.Fatal(err)
	}
	if _, err = file.Write([]byte("x")); err != nil {
		t.Fatal(err)
	}
	if err = limited.Close(); err == nil {
		t.Fatal("missing size error for central directory")
	}
}

func htBenchFixture(b *testing.B) *Result {
	b.Helper()
	// 6,144 varied, valid records, large enough to exercise payload ownership.
	var text bytes.Buffer
	text.WriteString(`{"v":"8","d":[`)
	rng := rand.New(rand.NewSource(42))
	randAscii := make([]byte, 320)
	alphabet := "ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz0123456789"
	for i := range 6144 {
		if i != 0 {
			text.WriteByte(',')
		}
		for j := range randAscii {
			randAscii[j] = alphabet[rng.Intn(len(alphabet))]
		}
		fmt.Fprintf(&text, `{"c":"ht.Node","i":%d,"p":{"name":"%s","position":{"x":5,"y":5}}}`, i+1, randAscii)
	}
	text.WriteString("]}")
	var pngBytes bytes.Buffer
	if err := png.Encode(&pngBytes, image.NewRGBA(image.Rect(0, 0, 64, 32))); err != nil {
		b.Fatal(err)
	}
	return &Result{EditableHT: text.Bytes(), PreviewPNG: pngBytes.Bytes()}
}

func BenchmarkHTPackageModelValidation(b *testing.B) {
	m := htBenchFixture(b).EditableHT
	for _, config := range []struct {
		name     string
		validate func([]byte) bool
	}{
		{"legacy-raw-copy", legacyHTPackageModel}, {"bounded-type", validHTPackageModel},
	} {
		b.Run(config.name, func(b *testing.B) {
			b.SetBytes(int64(len(m)))
			b.ReportAllocs()
			for b.Loop() {
				if !config.validate(m) {
					b.Fatal("invalid benchmark fixture")
				}
			}
		})
	}
}

func BenchmarkHTPackageOutput(b *testing.B) {
	result := htBenchFixture(b)
	b.Run("compatible-bytes", func(b *testing.B) {
		b.SetBytes(int64(len(result.EditableHT)))
		b.ReportAllocs()
		for b.Loop() {
			if _, err := HTPackage(result, "lab", "page", ModeEditable); err != nil {
				b.Fatal(err)
			}
		}
	})
	b.Run("writer-discard", func(b *testing.B) {
		b.SetBytes(int64(len(result.EditableHT)))
		b.ReportAllocs()
		for b.Loop() {
			if err := WriteHTPackage(io.Discard, result, "lab", "page", ModeEditable); err != nil {
				b.Fatal(err)
			}
		}
	})
}
