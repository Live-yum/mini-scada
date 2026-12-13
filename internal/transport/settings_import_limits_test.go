package transport

import (
	"strings"
	"testing"

	"mini-scada/internal/importer"
)

func TestSettingsImportLimits(t *testing.T) {
	h := newViewHarness(t)
	t.Cleanup(func() { importer.SetLimits(importer.DefaultLimits()) })
	// Every field must stay within the compiled hard ceilings.
	for _, body := range []map[string]any{
		{"importLimits": map[string]any{"maxArchiveMB": 0, "maxJsonMB": 10, "maxEntries": 1000}},
		{"importLimits": map[string]any{"maxArchiveMB": 51, "maxJsonMB": 10, "maxEntries": 1000}},
		{"importLimits": map[string]any{"maxArchiveMB": 10, "maxJsonMB": 17, "maxEntries": 1000}},
		{"importLimits": map[string]any{"maxArchiveMB": 10, "maxJsonMB": 10, "maxEntries": 99}},
	} {
		if res := h.do("PATCH", "/api/v1/settings", body, true); res.Code != 400 {
			t.Fatalf("invalid limits %+v: %d %s", body, res.Code, res.Body)
		}
	}
	first := h.do("PATCH", "/api/v1/settings", map[string]any{"expectedVersion": 0, "importLimits": map[string]any{
		"maxArchiveMB": 10, "maxJsonMB": 5, "maxEntries": 500}}, true)
	if first.Code != 200 || !strings.Contains(first.Body.String(), `"maxArchiveMB":10`) || !strings.Contains(first.Body.String(), `"version":1`) {
		t.Fatalf("save limits: %d %s", first.Code, first.Body)
	}
	got := importer.CurrentLimits()
	if got.MaxArchiveBytes != 10<<20 || got.MaxJSONBytes != 5<<20 || got.MaxEntries != 500 {
		t.Fatalf("applied limits: %+v", got)
	}
	// A later update takes effect for subsequent import requests.
	second := h.do("PATCH", "/api/v1/settings", map[string]any{"expectedVersion": 1, "importLimits": map[string]any{
		"maxArchiveMB": 2, "maxJsonMB": 1, "maxEntries": 200}}, true)
	if second.Code != 200 {
		t.Fatalf("update limits: %d %s", second.Code, second.Body)
	}
	got = importer.CurrentLimits()
	if got.MaxArchiveBytes != 2<<20 || got.MaxJSONBytes != 1<<20 || got.MaxEntries != 200 {
		t.Fatalf("updated limits: %+v", got)
	}
	read := h.do("GET", "/api/v1/settings", nil, true)
	if read.Code != 200 || !strings.Contains(read.Body.String(), `"maxEntries":200`) {
		t.Fatalf("read limits: %d %s", read.Code, read.Body)
	}
}
