package importer

import (
	"encoding/json"
	"fmt"

	"mini-scada/internal/scada"
)

// mgpDiagnosticDetails binds a finding to the validated source digest and to
// exactly those Scene IDs produced for that source object. Original MGP IDs
// can repeat in nested symbols and must never be matched to generated HT IDs.
func mgpDiagnosticDetails(raw json.RawMessage, manifest mgpManifest) (json.RawMessage, error) {
	details := map[string]json.RawMessage{}
	if len(raw) > 0 {
		if err := json.Unmarshal(raw, &details); err != nil {
			return nil, fmt.Errorf("转换诊断详情无效: %w", err)
		}
		if details == nil {
			details = map[string]json.RawMessage{}
		}
	}
	details["sourceSha256"], _ = json.Marshal(manifest.SourceSHA256)
	details["converterVersion"], _ = json.Marshal(manifest.ConverterVersion)
	if rawIDs, found := details["htObjectIds"]; found {
		var ids []json.RawMessage
		if json.Unmarshal(rawIDs, &ids) != nil || len(ids) > MaxObjects {
			return nil, fmt.Errorf("转换诊断目标对象无效")
		}
		targets := make([]string, 0, len(ids))
		for _, id := range ids {
			k, err := key(id)
			if err != nil {
				return nil, fmt.Errorf("转换诊断目标对象无效: %w", err)
			}
			targets = append(targets, sceneID(k))
		}
		details["targetObjectIds"], _ = json.Marshal(targets)
	}
	return json.Marshal(details)
}

// markMGPImportReview keeps the source provenance on the immutable scene
// version. Detailed findings live in import_diagnostics.details_json; the
// compact marker follows save/restore and uses the existing publish warning
// confirmation flow. It is never added retroactively to existing drawings.
func (edit *mgpSceneEdit) markMGPImportReview(manifest mgpManifest, mode string, candidates int) (json.RawMessage, error) {
	if err := edit.loadDocument(); err != nil {
		return nil, err
	}
	if err := edit.writeObjects(); err != nil {
		return nil, err
	}
	scene := edit.document
	compat := map[string]json.RawMessage{}
	if existing, found := scene["compat"]; found {
		if err := json.Unmarshal(existing, &compat); err != nil {
			return nil, err
		}
		if compat == nil {
			compat = map[string]json.RawMessage{}
		}
	}
	marker, err := json.Marshal(map[string]any{
		"schemaVersion": 1, "sourceSha256": manifest.SourceSHA256,
		"converterVersion": manifest.ConverterVersion, "mode": mode,
		"requiresReview": true, "conversionStatus": manifest.Status,
		"candidateCount": candidates, "sourceDynamicsExecuted": false,
		"sourceInteractionsExecuted": false,
	})
	if err != nil {
		return nil, err
	}
	compat["mgpImport"] = marker
	scene["compat"], err = json.Marshal(compat)
	if err != nil {
		return nil, err
	}
	result, err := json.Marshal(scene)
	if err != nil {
		return nil, err
	}
	if _, err := scada.Validate(result); err != nil {
		return nil, fmt.Errorf("MGP 来源标记后的场景无效: %w", err)
	}
	return result, nil
}
