package transport

import (
	"strings"
	"testing"

	"mini-scada/internal/mgp"
)

func TestSettingsReportsMGPEngineCapabilities(t *testing.T) {
	h := newViewHarness(t)
	t.Setenv("MINISCADA_MGP_ENGINE", "")
	t.Setenv("MINISCADA_MGP_ISOLATION", "")
	res := h.do("GET", "/api/v1/settings", nil, true)
	body := res.Body.String()
	if res.Code != 200 {
		t.Fatalf("settings: %d %s", res.Code, body)
	}
	for _, want := range []string{"\"mgp\":", "\"engine\":\"go\"", "\"isolation\":\"worker\"", "\"converterVersion\":\"" + mgp.ConverterVersion + "\"", "\"embeddedFont\":", "\"fonts\":"} {
		if !strings.Contains(body, want) {
			t.Fatalf("系统状态缺少 %s: %s", want, body)
		}
	}
}

func TestSettingsReportsInvalidMGPConfiguration(t *testing.T) {
	h := newViewHarness(t)
	t.Setenv("MINISCADA_MGP_ENGINE", "python")
	t.Setenv("MINISCADA_MGP_ISOLATION", "chroot")
	res := h.do("GET", "/api/v1/settings", nil, true)
	body := res.Body.String()
	if res.Code != 200 || !strings.Contains(body, "\"engine\":\"invalid\"") || !strings.Contains(body, "\"isolation\":\"invalid\"") {
		t.Fatalf("非法 MGP 配置未在诊断中体现: %d %s", res.Code, body)
	}
}
