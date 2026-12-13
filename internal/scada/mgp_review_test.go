package scada

import (
	"encoding/json"
	"errors"
	"strings"
	"testing"
)

func TestMGPSourcedDraftRequiresExplicitPublishReview(t *testing.T) {
	service, _ := publishTestService(t)
	screen, err := service.Create("MGP 来源复核", "mgp-review", "editable")
	if err != nil {
		t.Fatal(err)
	}
	var document map[string]any
	if err := json.Unmarshal(sceneJSON(t, "[]", "[]"), &document); err != nil {
		t.Fatal(err)
	}
	document["compat"] = map[string]any{"mgpImport": map[string]any{"schemaVersion": 1, "sourceSha256": strings.Repeat("a", 64), "converterVersion": "test", "requiresReview": true, "mode": "editable"}}
	raw, _ := json.Marshal(document)
	version, err := service.SaveDraft(screen.ID, 1, raw)
	if err != nil {
		t.Fatal(err)
	}
	warnings, err := service.PublishChecked(screen.ID, 2, false)
	if !errors.Is(err, ErrPublishWarnings) || len(warnings) != 1 || warnings[0].Code != PublishWarningMGPSourceReview {
		t.Fatalf("source review bypassed: %+v %v", warnings, err)
	}
	if publishedOf(t, service.DB, screen.ID) != "" {
		t.Fatal("unconfirmed draft was published")
	}
	warnings, err = service.PublishChecked(screen.ID, 2, true)
	if err != nil || len(warnings) != 1 {
		t.Fatalf("confirmed publish: %+v %v", warnings, err)
	}
	if publishedOf(t, service.DB, screen.ID) != version {
		t.Fatal("confirmed version not published")
	}
	retained, err := service.Draft(screen.ID)
	if err != nil || !strings.Contains(string(retained), `"requiresReview":true`) {
		t.Fatal("confirmation erased source provenance")
	}
	// A later save/reopen retains the source marker and requires review again.
	if _, err := service.SaveDraft(screen.ID, 3, retained); err != nil {
		t.Fatal(err)
	}
	if _, err := service.PublishChecked(screen.ID, 4, false); !errors.Is(err, ErrPublishWarnings) {
		t.Fatalf("subsequent source review bypassed: %v", err)
	}
}

func TestMGPReviewMarkerDoesNotAffectLegacyOrExecuteSource(t *testing.T) {
	if warning := mgpSourceReviewWarning([]byte(`{"compat":{"sourceVersion":"1"}}`)); warning != nil {
		t.Fatal("legacy drawing received new review gate")
	}
	for _, marker := range []string{`null`, `{}`, `{"requiresReview":"yes"}`, `{"requiresReview":true,"script":"ignored"}`} {
		if warning := mgpSourceReviewWarning([]byte(`{"compat":{"mgpImport":` + marker + `}}`)); warning == nil || warning.Code != PublishWarningMGPSourceReview {
			t.Fatalf("malformed/unreviewed marker bypassed: %s", marker)
		}
	}
}
