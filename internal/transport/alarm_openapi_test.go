package transport

import (
	"os"
	"regexp"
	"sort"
	"strings"
	"testing"

	"gopkg.in/yaml.v3"
)

// Compare only the alarm endpoints. Other API coverage can be migrated to an
// explicit contract independently; never infer permitted endpoints from docs.
func TestAlarmOpenAPICoversRegisteredRoutes(t *testing.T) {
	checkOpenAPICoverage(t, 7, func(path string) bool {
		return strings.HasPrefix(path, "/api/v1/alarms/") ||
			strings.HasPrefix(path, "/api/v1/runtime/") && strings.HasSuffix(path, "/alarms")
	})
}

func TestComponentTemplateOpenAPICoversRegisteredRoutes(t *testing.T) {
	checkOpenAPICoverage(t, 4, func(path string) bool {
		return path == "/api/v1/component-templates" || strings.HasPrefix(path, "/api/v1/component-templates/")
	})
}

func checkOpenAPICoverage(t *testing.T, count int, relevant func(string) bool) {
	t.Helper()
	raw, err := os.ReadFile("../../api/openapi.yaml")
	if err != nil {
		t.Fatal(err)
	}
	var doc struct {
		Paths map[string]map[string]yaml.Node `yaml:"paths"`
	}
	if err := yaml.Unmarshal(raw, &doc); err != nil {
		t.Fatal(err)
	}

	var documented, registered []string
	for path, operations := range doc.Paths {
		if !relevant(path) {
			continue
		}
		for method := range operations {
			switch method {
			case "get", "post", "delete", "patch", "put", "head", "options", "trace":
				documented = append(documented, strings.ToUpper(method)+" "+path)
			}
		}
	}
	parameter := regexp.MustCompile(`:([a-zA-Z0-9_]+)`)
	h := newViewHarness(t)
	for _, route := range h.s.routes().Routes() {
		if relevant(route.Path) {
			registered = append(registered, route.Method+" "+parameter.ReplaceAllString(route.Path, "{$1}"))
		}
	}
	sort.Strings(documented)
	sort.Strings(registered)
	if len(registered) != count || strings.Join(documented, "\n") != strings.Join(registered, "\n") {
		t.Fatalf("documented operations %q; registered %q", documented, registered)
	}
}
