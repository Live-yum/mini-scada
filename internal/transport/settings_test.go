package transport

import (
	"strings"
	"testing"
)

func TestSettingsPatchValidationAndPersistence(t *testing.T) {
	h := newViewHarness(t)
	// Defaults are reported before anything is stored.
	settings := h.do("GET", "/api/v1/settings", nil, true)
	if settings.Code != 200 || !strings.Contains(settings.Body.String(), `"timezone":"Asia/Shanghai"`) || !strings.Contains(settings.Body.String(), `"historyRetentionDays":365`) || !strings.Contains(settings.Body.String(), `"version":0`) {
		t.Fatalf("default settings: %d %s", settings.Code, settings.Body)
	}
	// expectedVersion is required even before a document exists: a blind write
	// must never become an implicit "first write".
	blind := h.do("PATCH", "/api/v1/settings", map[string]any{"timezone": "Asia/Shanghai"}, true)
	if blind.Code != 400 || !strings.Contains(blind.Body.String(), "expectedVersion") {
		t.Fatalf("first write without expectedVersion: %d %s", blind.Code, blind.Body)
	}
	// Invalid values are rejected without writing.
	for _, body := range []map[string]any{
		{"expectedVersion": 0, "timezone": "Mars/Olympus"},
		{"expectedVersion": 0, "timezone": ""},
		{"expectedVersion": 0, "historyRetentionDays": 0},
		{"expectedVersion": 0, "historyRetentionDays": 40000},
		{"expectedVersion": 0},
	} {
		if res := h.do("PATCH", "/api/v1/settings", body, true); res.Code != 400 {
			t.Fatalf("invalid settings %+v: %d %s", body, res.Code, res.Body)
		}
	}
	// A wrong version for the first write is a conflict, not a write.
	if res := h.do("PATCH", "/api/v1/settings", map[string]any{"expectedVersion": 3, "timezone": "Asia/Shanghai"}, true); res.Code != 409 {
		t.Fatalf("first write with wrong version: %d %s", res.Code, res.Body)
	}
	// The first write declares version 0 explicitly.
	first := h.do("PATCH", "/api/v1/settings", map[string]any{"expectedVersion": 0, "timezone": "Asia/Shanghai", "historyRetentionDays": 30}, true)
	if first.Code != 200 || !strings.Contains(first.Body.String(), `"version":1`) {
		t.Fatalf("first write: %d %s", first.Code, first.Body)
	}
	// A blind patch of an existing document is refused.
	if res := h.do("PATCH", "/api/v1/settings", map[string]any{"timezone": "UTC"}, true); res.Code != 400 {
		t.Fatalf("blind patch: %d %s", res.Code, res.Body)
	}
	// A blind patch carrying no version is refused even when it changes nothing
	// else the server could infer a version from.
	if res := h.do("PATCH", "/api/v1/settings", map[string]any{"historyRetentionDays": 31}, true); res.Code != 400 {
		t.Fatalf("blind patch of stored settings: %d %s", res.Code, res.Body)
	}
	// A stale version conflicts and the stored value stays.
	if res := h.do("PATCH", "/api/v1/settings", map[string]any{"expectedVersion": 0, "timezone": "UTC"}, true); res.Code != 409 {
		t.Fatalf("stale patch: %d %s", res.Code, res.Body)
	}
	// A correct version applies and the GET reflects it.
	second := h.do("PATCH", "/api/v1/settings", map[string]any{"expectedVersion": 1, "historyRetentionDays": 90}, true)
	if second.Code != 200 || !strings.Contains(second.Body.String(), `"version":2`) {
		t.Fatalf("second write: %d %s", second.Code, second.Body)
	}
	after := h.do("GET", "/api/v1/settings", nil, true)
	if !strings.Contains(after.Body.String(), `"timezone":"Asia/Shanghai"`) || !strings.Contains(after.Body.String(), `"historyRetentionDays":90`) || !strings.Contains(after.Body.String(), `"version":2`) {
		t.Fatalf("persisted settings: %s", after.Body)
	}
	// The TTL diagnostic compares against the configured retention, not the
	// compiled default, even when no IoTDB is configured.
	if !strings.Contains(after.Body.String(), `"ttl":null`) {
		t.Fatalf("ttl without store: %s", after.Body)
	}
}

func TestDependencyTestEndpoint(t *testing.T) {
	h := newViewHarness(t)
	if res := h.do("POST", "/api/v1/settings/test", map[string]any{"kind": "iotdb"}, true); res.Code != 503 {
		t.Fatalf("unconfigured iotdb: %d %s", res.Code, res.Body)
	}
	if res := h.do("POST", "/api/v1/settings/test", map[string]any{"kind": "mqtt"}, true); res.Code != 400 {
		t.Fatalf("unsupported dependency: %d %s", res.Code, res.Body)
	}
}
