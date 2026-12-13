package audit

import (
	"bytes"
	"encoding/csv"
	"errors"
	"strings"
)

// MaxExportBytes caps one audit CSV response at 2 MiB. The cap is part of the
// export contract (413 LIMIT_EXCEEDED beyond it), so it lives with the encoder.
const MaxExportBytes = 2 << 20

// ErrExportSize reports that the CSV would exceed MaxExportBytes. Callers map it
// to HTTP 413 LIMIT_EXCEEDED.
var ErrExportSize = errors.New("audit export exceeds limit")

// Buffer is a bytes.Buffer that refuses to grow past MaxExportBytes.
type Buffer struct{ bytes.Buffer }

// Write appends p unless it would exceed the export size limit.
func (b *Buffer) Write(p []byte) (int, error) {
	if len(p) > MaxExportBytes-b.Len() {
		return 0, ErrExportSize
	}
	return b.Buffer.Write(p)
}

var csvHeader = []string{"id", "time_ms", "action", "object_type", "object_id", "outcome"}

// EncodeCSV renders records as the audit CSV export: UTF-8 BOM, the fixed header
// row, then one row per record with spreadsheet formula protection applied to
// every cell. It returns ErrExportSize when the encoded output exceeds
// MaxExportBytes.
func EncodeCSV(records [][]string) ([]byte, error) {
	// The SELECT and connection are closed before encoding or returning data.
	var output Buffer
	_, _ = output.Write([]byte{0xef, 0xbb, 0xbf})
	w := csv.NewWriter(&output)
	_ = w.Write(csvHeader)
	var err error
	for _, row := range records {
		for i := range row {
			row[i] = csvSafe(row[i])
		}
		if err = w.Write(row); err != nil {
			break
		}
	}
	w.Flush()
	if err == nil {
		err = w.Error()
	}
	if err != nil {
		return nil, err
	}
	return output.Bytes(), nil
}

// csvSafe prefixes cells that a spreadsheet could evaluate as a formula or that
// contain control characters. It intentionally mirrors the point CSV guard in
// internal/transport/point_csv.go: the audit domain package must not depend on
// the transport package, so the rule is kept byte-identical here.
func csvSafe(s string) string {
	if strings.ContainsAny(s, "\r\n\t") {
		return "'" + s
	}
	t := strings.TrimLeft(s, " \t")
	if len(t) > 0 && strings.ContainsRune("=+-@\t\r", rune(t[0])) {
		return "'" + s
	}
	return s
}
