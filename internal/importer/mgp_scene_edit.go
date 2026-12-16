package importer

import "encoding/json"

// mgpSceneEdit shares the decoded envelope, objects and ID index among the
// direct MGP import passes. Keep unmodified fields as RawMessage. In particular,
// do not round source IDs and coordinates through a map[string]any.
type mgpSceneEdit struct {
	raw          json.RawMessage
	document     map[string]json.RawMessage
	hasDocument  bool
	objects      []map[string]json.RawMessage
	byID         map[string]map[string]json.RawMessage
	objectsDirty bool
}

func (edit *mgpSceneEdit) loadDocument() error {
	if !edit.hasDocument {
		if err := json.Unmarshal(edit.raw, &edit.document); err != nil {
			return err
		}
		edit.hasDocument = true
	}
	return nil
}

func (edit *mgpSceneEdit) loadObjects() error {
	if edit.byID != nil {
		return nil
	}
	if err := edit.loadDocument(); err != nil {
		return err
	}
	if err := json.Unmarshal(edit.document["objects"], &edit.objects); err != nil {
		return err
	}
	edit.byID = make(map[string]map[string]json.RawMessage, len(edit.objects))
	for _, object := range edit.objects {
		edit.byID[stringField(object, "id")] = object
	}
	return nil
}

func (edit *mgpSceneEdit) writeObjects() error {
	if !edit.objectsDirty {
		return nil
	}
	encoded, err := json.Marshal(edit.objects)
	if err != nil {
		return err
	}
	edit.document["objects"] = encoded
	return nil
}

// Preserve the standalone HT mapping behavior (including returning the original
// bytes when the mapping changes only diagnostics, not objects).
func (edit *mgpSceneEdit) marshalObjects() (json.RawMessage, error) {
	if !edit.objectsDirty {
		return edit.raw, nil
	}
	if err := edit.writeObjects(); err != nil {
		return nil, err
	}
	return json.Marshal(edit.document)
}

func enrichMGPScene(raw, inventory json.RawMessage, diagnostics []Diagnostic, manifest mgpManifest, mode string, candidates int) (json.RawMessage, error) {
	edit := mgpSceneEdit{raw: raw}
	if err := edit.applyTextLayout(diagnostics); err != nil {
		return nil, err
	}
	// A group baseline must capture the already-mapped text styles.
	if err := edit.applySymbolIdentity(inventory, diagnostics); err != nil {
		return nil, err
	}
	// The provenance step still runs scada.Validate on the final scene bytes.
	return edit.markMGPImportReview(manifest, mode, candidates)
}
