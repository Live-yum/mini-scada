// Package safety contains static regression checks for the read-only guarantee.
// These tests are intentionally source-level: packet capture and target-network
// review stay external acceptance, but a future write service or host network
// call in a driver/importer must fail CI here first.
package safety

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func repoRoot(t *testing.T) string {
	t.Helper()
	_, file, _, ok := runtime.Caller(0)
	if !ok {
		t.Fatal("cannot locate source file")
	}
	return filepath.Dir(filepath.Dir(filepath.Dir(file)))
}

func stripComments(source string) string {
	for {
		start := strings.Index(source, "/*")
		if start < 0 {
			break
		}
		end := strings.Index(source[start+2:], "*/")
		if end < 0 {
			source = source[:start]
			break
		}
		source = source[:start] + source[start+2+end+2:]
	}
	lines := strings.Split(source, "\n")
	for i, line := range lines {
		if index := strings.Index(line, "//"); index >= 0 {
			lines[i] = line[:index]
		}
	}
	return strings.Join(lines, "\n")
}

type sourceFile struct {
	path string
	body string
}

func readSourceDir(t *testing.T, dir string) []sourceFile {
	t.Helper()
	var files []sourceFile
	err := filepath.Walk(dir, func(path string, info os.FileInfo, err error) error {
		if err != nil {
			return err
		}
		if info.IsDir() || !strings.HasSuffix(path, ".go") || strings.HasSuffix(path, "_test.go") {
			return nil
		}
		data, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		files = append(files, sourceFile{path: path, body: stripComments(string(data))})
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	return files
}

func TestDriversDoNotUseIndustrialWriteServices(t *testing.T) {
	root := repoRoot(t)
	forbidden := []string{
		"WriteRequest", "AddNodesRequest", "DeleteNodesRequest", "CallRequest",
		"WriteSingleCoil", "WriteSingleRegister", "WriteMultipleCoils", "WriteMultipleRegisters",
		"WriteHoldingRegisters", "WriteFileRecord", "MaskWriteRegister",
	}
	for _, sub := range []string{"drivers/modbus", "drivers/opcua", "drivers/mqtt", "drivers/httpjson"} {
		for _, file := range readSourceDir(t, filepath.Join(root, sub)) {
			for _, token := range forbidden {
				if strings.Contains(file.body, token) {
					t.Errorf("%s uses forbidden write token %q", file.path, token)
				}
			}
		}
	}
}

func TestImporterHasNoOutboundNetworkOrHostExec(t *testing.T) {
	root := repoRoot(t)
	forbidden := []string{"net.Dial", "http.Get(", "http.Post(", "http.Head(", "http.NewRequest(", "exec.Command(", "exec.CommandContext("}
	for _, file := range readSourceDir(t, filepath.Join(root, "internal/importer")) {
		if strings.HasSuffix(file.path, "mgp.go") {
			continue // MGP conversion intentionally invokes the local container runtime.
		}
		for _, token := range forbidden {
			if strings.Contains(file.body, token) {
				t.Errorf("%s performs outbound/host operation %q", file.path, token)
			}
		}
	}
}

func TestSafetyScannerIgnoresCommentsAndSeesCode(t *testing.T) {
	commented := stripComments("// ua.WriteRequest\n/* DeleteNodesRequest */\nvar x = 1")
	if strings.Contains(commented, "WriteRequest") || strings.Contains(commented, "DeleteNodesRequest") {
		t.Fatalf("comments were not stripped: %q", commented)
	}
	code := stripComments("x := ua.WriteRequest{}")
	if !strings.Contains(code, "WriteRequest") {
		t.Fatalf("code token was stripped: %q", code)
	}
}

func TestSafetyScannerFindsDriverSources(t *testing.T) {
	root := repoRoot(t)
	for _, sub := range []string{"drivers/modbus", "drivers/opcua", "internal/importer"} {
		if files := readSourceDir(t, filepath.Join(root, sub)); len(files) == 0 {
			t.Fatalf("no non-test Go sources found under %s", sub)
		}
	}
}
