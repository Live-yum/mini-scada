package importer

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func TestMGPPointIssueReconciliation(t *testing.T) {
	issue := json.RawMessage(`{"object_id":7,"reason":"missing register","sourcePath":"objects/0"}`)
	otherObject := json.RawMessage(`{"object_id":7,"reason":"missing register","sourcePath":"objects/1"}`)
	differentCode := json.RawMessage(`{"object_id":8,"reason":"missing register"}`)
	infoOnly := json.RawMessage(`{"object_id":9,"reason":"not a warning"}`)
	alreadyReported := json.RawMessage(`{"object_id":10,"reason":"second exact finding"}`)
	found := missingMGPPointIssues(
		[]json.RawMessage{issue, otherObject, issue, differentCode, infoOnly, alreadyReported},
		[]mgpReportFinding{
			{Code: "POINT_ISSUE", Severity: "warning", Details: json.RawMessage(`{"object_id": 7, "reason": "missing register", "sourcePath": "objects/0"}`)},
			{Code: "OTHER_CODE", Severity: "warning", Details: differentCode},
			{Code: "POINT_ISSUE", Severity: "info", Details: infoOnly},
			{Code: "POINT_ISSUE", Severity: "error", Details: alreadyReported},
		},
	)
	missing := make([]string, 0, len(found))
	for _, item := range found {
		missing = append(missing, string(item))
	}
	want := []string{string(otherObject), string(issue), string(differentCode), string(infoOnly)}
	if !slices.Equal(missing, want) {
		t.Fatalf("missing = %v; want %v", missing, want)
	}
	if retained := missingMGPPointIssues([]json.RawMessage{json.RawMessage(`{"unfinished":`)}, nil); len(retained) != 1 {
		t.Fatal("invalid candidate-only payload was hidden from stage validation")
	}
}

func TestMGPConverterKeepsRichPointIssueAndUnmatchedFallback(t *testing.T) {
	source := []byte("diagnostic-test-source")
	dir := converterOutputWithAppearance(t, source)
	manifestPath := filepath.Join(dir, "manifest.json")
	body, err := os.ReadFile(manifestPath)
	if err != nil {
		t.Fatal(err)
	}
	var manifest mgpManifest
	if err := json.Unmarshal(body, &manifest); err != nil {
		t.Fatal(err)
	}
	items := map[string]string{
		"candidates.json":  `{"points":[],"issues":[{"htObjectIds":[1],"object_id":7,"reason":"unresolved","sourcePath":"objects/0"},{"object_id":7,"reason":"unresolved","sourcePath":"objects/1"}]}`,
		"diagnostics.json": `{"items":[{"code":"POINT_ISSUE","severity":"warning","message":"unresolved","sourceObjectId":7,"details":{"htObjectIds":[1],"object_id":7,"reason":"unresolved","sourcePath":"objects/0"}}]}`,
	}
	for i, row := range manifest.Files {
		body, ok := items[row.Name]
		if !ok {
			continue
		}
		payload := []byte(body)
		sum := sha256.Sum256(payload)
		manifest.Files[i].Size, manifest.Files[i].SHA256 = int64(len(payload)), hex.EncodeToString(sum[:])
		if err := os.WriteFile(filepath.Join(dir, row.Name), payload, 0600); err != nil {
			t.Fatal(err)
		}
	}
	body, err = json.Marshal(manifest)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(manifestPath, body, 0600); err != nil {
		t.Fatal(err)
	}
	out, err := validateMGPOutput(dir, source, "appearance")
	if err != nil {
		t.Fatal(err)
	}
	if len(out.Candidates.Issues) != 2 || len(out.unreportedCandidateIssues) != 1 || !strings.Contains(string(out.unreportedCandidateIssues[0]), "objects/1") {
		t.Fatalf("lost original counts or distinct issue: count=%d fallback=%s", len(out.Candidates.Issues), out.unreportedCandidateIssues)
	}
	count := 0
	for _, diagnostic := range out.Result.Diagnostics {
		if diagnostic.Code != "POINT_ISSUE" {
			continue
		}
		count++
		var details struct {
			SourceSHA256    string   `json:"sourceSha256"`
			SourcePath      string   `json:"sourcePath"`
			TargetObjectIDs []string `json:"targetObjectIds"`
		}
		if err := json.Unmarshal(diagnostic.Details, &details); err != nil {
			t.Fatal(err)
		}
		if details.SourceSHA256 != manifest.SourceSHA256 || details.SourcePath != "objects/0" || !slices.Equal(details.TargetObjectIDs, []string{sceneID("n:1")}) {
			t.Fatalf("rich finding lost diagnostics provenance: %+v", details)
		}
	}
	if count != 1 {
		t.Fatalf("rich issue count=%d", count)
	}
}
