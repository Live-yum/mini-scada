package importer

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"sort"
	"testing"
)

func TestMGPWorkerHTKeepsImportedScene(t *testing.T) {
	source, err := os.ReadFile(filepath.Join("..", "mgp", "testdata", "fixtures", "fixture_text.mgp"))
	if err != nil {
		t.Fatal(err)
	}
	diagnostics := func(t *testing.T, entries []Diagnostic) []string {
		t.Helper()
		out := make([]string, 0, len(entries))
		for _, entry := range entries {
			data, err := json.Marshal(entry)
			if err != nil {
				t.Fatal(err)
			}
			out = append(out, string(data))
		}
		// The HT converter already iterates independent style warnings by map
		// key; check the whole multiset without assuming a map iteration order.
		sort.Strings(out)
		return out
	}
	for _, mode := range []string{"editable", "appearance", "hybrid"} {
		t.Run(mode, func(t *testing.T) {
			t.Setenv("MINISCADA_MGP_ISOLATION", "inproc")
			pretty, err := runMGPWithGo(context.Background(), source, mode, t.TempDir())
			if err != nil {
				t.Fatal(err)
			}
			t.Setenv("MINISCADA_MGP_ISOLATION", "worker")
			compact, err := runMGPWithGo(context.Background(), source, mode, t.TempDir())
			if err != nil {
				t.Fatal(err)
			}
			if !bytes.Equal(pretty.Result.Scene, compact.Result.Scene) ||
				pretty.Result.ObjectCount != compact.Result.ObjectCount ||
				!reflect.DeepEqual(diagnostics(t, pretty.Result.Diagnostics), diagnostics(t, compact.Result.Diagnostics)) ||
				!reflect.DeepEqual(pretty.Candidates, compact.Candidates) ||
				!reflect.DeepEqual(pretty.unreportedCandidateIssues, compact.unreportedCandidateIssues) ||
				!bytes.Equal(pretty.PreviewPNG, compact.PreviewPNG) {
				t.Fatal("private compact HT changed verified Scene, preview, candidates or diagnostic contents")
			}
		})
	}
}
