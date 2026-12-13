package status

import "testing"

func TestEngineValidation(t *testing.T) {
	for _, tc := range []struct {
		value string
		want  string
		bad   bool
	}{{"", "go", false}, {"go", "go", false}, {"DOCKER", "", true}, {"python", "", true}} {
		got, err := Engine(tc.value)
		if tc.bad {
			if err == nil {
				t.Fatalf("Engine(%q) 应报错", tc.value)
			}
			continue
		}
		if err != nil || got != tc.want {
			t.Fatalf("Engine(%q) = %q %v", tc.value, got, err)
		}
	}
}

func TestIsolationValidation(t *testing.T) {
	for _, tc := range []struct {
		value string
		want  string
		bad   bool
	}{{"", "worker", false}, {"worker", "worker", false}, {"inproc", "inproc", false}, {"chroot", "", true}} {
		got, err := Isolation(tc.value)
		if tc.bad {
			if err == nil {
				t.Fatalf("Isolation(%q) 应报错", tc.value)
			}
			continue
		}
		if err != nil || got != tc.want {
			t.Fatalf("Isolation(%q) = %q %v", tc.value, got, err)
		}
	}
}

func TestDetectDefaultCapabilities(t *testing.T) {
	t.Setenv("MINISCADA_MGP_ENGINE", "")
	t.Setenv("MINISCADA_MGP_ISOLATION", "")
	capability := Detect()
	if capability.Engine != "go" || capability.Isolation != "worker" {
		t.Fatalf("默认能力 = %+v", capability)
	}
	if !capability.EmbeddedFont.Available || capability.EmbeddedFont.Digest == "" {
		t.Fatalf("内嵌字体未报告: %+v", capability.EmbeddedFont)
	}
	if len(capability.Fonts) == 0 {
		t.Fatal("缺少字体能力列表")
	}
	if capability.ConverterVersion == "" {
		t.Fatal("缺少转换器版本")
	}
}

func TestDetectReportsInvalidConfiguration(t *testing.T) {
	t.Setenv("MINISCADA_MGP_ENGINE", "python")
	t.Setenv("MINISCADA_MGP_ISOLATION", "chroot")
	t.Setenv("MINISCADA_MGP_WORKER_MEMORY_MB", "1")
	capability := Detect()
	if capability.Engine != "invalid" || capability.Isolation != "invalid" {
		t.Fatalf("非法配置未被报告: %+v", capability)
	}
	if len(capability.Issues) < 3 {
		t.Fatalf("问题列表不完整: %v", capability.Issues)
	}
}
