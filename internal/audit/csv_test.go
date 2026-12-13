package audit

import (
	"bytes"
	"encoding/csv"
	"errors"
	"strings"
	"testing"
)

func TestCSVSafeFormulaGuard(t *testing.T) {
	cases := map[string]string{
		"plain":          "plain",
		"":               "",
		"a b":            "a b",
		"'quoted":        "'quoted",
		"=1+1":           "'=1+1",
		"+1":             "'+1",
		"-1":             "'-1",
		"@cmd":           "'@cmd",
		" =1":            "' =1",
		"\t=1":           "'\t=1",
		"line\r\nbreak":  "'line\r\nbreak",
		"multi\tline":    "'multi\tline",
		"http://example": "http://example",
	}
	for in, want := range cases {
		if got := csvSafe(in); got != want {
			t.Errorf("csvSafe(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestEncodeCSVFormat(t *testing.T) {
	records := [][]string{
		{"2", "-4", "=secret", "point", "", "success"},
		{"1", "100", "point_batch", "point", "0123456789abcdef0123456789abcdef", "failed"},
	}
	data, err := EncodeCSV(records)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.HasPrefix(data, []byte{0xef, 0xbb, 0xbf}) {
		t.Fatalf("missing UTF-8 BOM: %q", data)
	}
	want := "\ufeffid,time_ms,action,object_type,object_id,outcome\n" +
		"2,'-4,'=secret,point,,success\n" +
		"1,100,point_batch,point,0123456789abcdef0123456789abcdef,failed\n"
	if got := string(data); got != want {
		t.Fatalf("csv = %q, want %q", got, want)
	}
	// The BOM is a valid UTF-8 BOM, not part of the first header cell.
	reader := csv.NewReader(strings.NewReader(strings.TrimPrefix(string(data), "\ufeff")))
	rows, err := reader.ReadAll()
	if err != nil {
		t.Fatal(err)
	}
	if len(rows) != 3 || strings.Join(rows[0], ",") != "id,time_ms,action,object_type,object_id,outcome" || rows[1][2] != "'=secret" {
		t.Fatalf("round trip: %v", rows)
	}
}

func TestEncodeCSVEmpty(t *testing.T) {
	data, err := EncodeCSV(nil)
	if err != nil {
		t.Fatal(err)
	}
	if got, want := string(data), "\ufeffid,time_ms,action,object_type,object_id,outcome\n"; got != want {
		t.Fatalf("empty export = %q, want %q", got, want)
	}
}

func TestEncodeCSVSizeLimit(t *testing.T) {
	_, err := EncodeCSV([][]string{{strings.Repeat("a", MaxExportBytes)}})
	if !errors.Is(err, ErrExportSize) {
		t.Fatalf("oversized export error = %v, want ErrExportSize", err)
	}
}

func TestBufferSizeLimit(t *testing.T) {
	var b Buffer
	if _, err := b.Write(make([]byte, MaxExportBytes)); err != nil {
		t.Fatalf("exact limit: %v", err)
	}
	if _, err := b.Write([]byte{1}); !errors.Is(err, ErrExportSize) {
		t.Fatalf("overflow: %v", err)
	}
	if b.Len() != MaxExportBytes {
		t.Fatalf("buffer grew past limit: %d", b.Len())
	}
}
