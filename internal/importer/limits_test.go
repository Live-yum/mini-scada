package importer

import (
	"strings"
	"testing"
)

func TestConfiguredLimitsApply(t *testing.T) {
	t.Cleanup(func() { SetLimits(DefaultLimits()) })
	entries := make([]zipEntry, 0, 3)
	for _, name := range []string{"storage/displays/1.json", "storage/displays/2.json", "storage/displays/3.json"} {
		entries = append(entries, zipEntry{name: name, content: []byte(`{"v":"1","d":[{"c":"矩形","i":1,"p":{"name":"背景","width":100,"height":100}}]}`)})
	}
	raw := zipWith(t, entries)
	if _, err := ReadZIP(raw, "editable"); err != nil {
		t.Fatalf("default limits rejected a small archive: %v", err)
	}
	SetLimits(Limits{MaxEntries: 2})
	if _, err := ReadZIP(raw, "editable"); err == nil || !strings.Contains(err.Error(), "too many ZIP entries") {
		t.Fatalf("configured entry limit not applied: %v", err)
	}
	// Values above the compiled ceilings are clamped, not accepted.
	clamped := SetLimits(Limits{MaxArchiveBytes: 1 << 40, MaxJSONBytes: 1 << 40, MaxEntries: 1 << 30})
	if clamped.MaxArchiveBytes != MaxArchive || clamped.MaxJSONBytes != MaxJSON || clamped.MaxEntries != maxEntries {
		t.Fatalf("clamp: %+v", clamped)
	}
	if got := CurrentLimits(); got.MaxArchiveBytes != MaxArchive || got.MaxEntries != maxEntries {
		t.Fatalf("stored clamp: %+v", got)
	}
}
