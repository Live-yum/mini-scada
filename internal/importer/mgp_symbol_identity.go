package importer

import (
	"bytes"
	"encoding/json"
)

// applyMGPSymbolIdentity exposes source names for groups only when the exact
// source path and generated Scene ID are both present in object diagnostics.
// Original MGP IDs repeat, so they are used only as an additional check.
// The source association is inert editor metadata, not an executable binding.
func applyMGPSymbolIdentity(raw, inventory json.RawMessage, diagnostics []Diagnostic) (json.RawMessage, error) {
	edit := mgpSceneEdit{raw: raw}
	if err := edit.applySymbolIdentity(inventory, diagnostics); err != nil {
		return nil, err
	}
	return edit.marshalObjects()
}

func (edit *mgpSceneEdit) applySymbolIdentity(inventory json.RawMessage, diagnostics []Diagnostic) error {
	var report struct {
		Objects []struct {
			Path    string          `json:"path"`
			ID      json.RawMessage `json:"objectId"`
			Type    json.RawMessage `json:"type"`
			Name    string          `json:"name"`
			Library string          `json:"libraryName"`
		} `json:"objects"`
	}
	if len(inventory) == 0 {
		return nil
	}
	if err := json.Unmarshal(inventory, &report); err != nil {
		return err
	}
	targets := map[string]map[string]bool{}
	sourceByTarget := map[string]string{}
	bounds := map[string]map[string]json.RawMessage{}
	for _, diagnostic := range diagnostics {
		if diagnostic.Code != "MODEL_WARNING" || len(diagnostic.Details) == 0 {
			continue
		}
		var details struct {
			SourcePath string          `json:"sourcePath"`
			SourceType json.RawMessage `json:"sourceType"`
			Targets    []string        `json:"targetObjectIds"`
			Bounds     json.RawMessage `json:"sourceGroupBounds"`
		}
		if err := json.Unmarshal(diagnostic.Details, &details); err != nil {
			return err
		}
		if details.SourcePath == "" || !mgpExactNumber(details.SourceType, 33) || len(details.Targets) == 0 {
			continue
		}
		if targets[details.SourcePath] == nil {
			targets[details.SourcePath] = map[string]bool{}
		}
		for _, id := range details.Targets {
			targets[details.SourcePath][id] = true
			if previous, seen := sourceByTarget[id]; seen && previous != details.SourcePath {
				sourceByTarget[id] = "" // ambiguous, including later repetitions
			} else {
				sourceByTarget[id] = details.SourcePath
			}
		}
		if len(details.Bounds) > 0 && string(details.Bounds) != "null" {
			if bounds[details.SourcePath] == nil {
				bounds[details.SourcePath] = map[string]json.RawMessage{}
			}
			bounds[details.SourcePath][string(details.Bounds)] = details.Bounds
		}
	}
	if err := edit.loadObjects(); err != nil {
		return err
	}
	children := make(map[string][]map[string]json.RawMessage)
	for _, object := range edit.objects {
		parent := stringField(object, "parentId")
		if parent != "" {
			children[parent] = append(children[parent], object)
		}
	}
	paths := map[string]int{}
	for _, item := range report.Objects {
		paths[item.Path]++
	}
	baselineBytes := 0
	for _, item := range report.Objects {
		if item.Path == "" || paths[item.Path] != 1 || len(item.ID) == 0 || bytes.Equal(bytes.TrimSpace(item.ID), []byte("null")) || !mgpExactNumber(item.Type, 33) || item.Library == "" || len(item.Name) > 512 || len(item.Library) > 512 || len(item.Path) > 1024 || len(targets[item.Path]) != 1 {
			continue
		}
		var id string
		for candidate := range targets[item.Path] {
			id = candidate
		}
		if id == "" || sourceByTarget[id] != item.Path {
			continue
		}
		object := edit.byID[id]
		if stringField(object, "type") != "group" {
			continue
		}
		var compat map[string]json.RawMessage
		if json.Unmarshal(object["compat"], &compat) != nil || compat == nil {
			continue
		}
		var source struct {
			A map[string]json.RawMessage `json:"a"`
		}
		if json.Unmarshal(compat["source"], &source) != nil || !mgpExactNumber(source.A["mgp.type"], 33) || !bytes.Equal(bytes.TrimSpace(item.ID), bytes.TrimSpace(source.A["mgp.id"])) {
			continue
		}
		identityValue := map[string]any{"sourcePath": item.Path, "sourceObjectId": item.ID, "name": item.Name, "libraryName": item.Library}
		if len(bounds[item.Path]) == 1 && baselineBytes < 2*1024*1024 {
			for _, sourceBounds := range bounds[item.Path] {
				if baseline := symbolBoundsBaseline(object, children); len(baseline) > 0 && baselineBytes+len(baseline) <= 2*1024*1024 {
					identityValue["sourceBounds"] = sourceBounds
					identityValue["boundsBaseline"] = baseline
					baselineBytes += len(baseline)
				}
			}
		}
		identity, err := json.Marshal(identityValue)
		if err != nil {
			return err
		}
		compat["mgpSymbol"] = identity
		object["compat"], err = json.Marshal(compat)
		if err != nil {
			return err
		}
		edit.objectsDirty = true
	}
	return nil
}

// Keep a small inert snapshot of the imported structure. The editor uses the
// source rectangle only while all members retain the same geometry and one
// uniform translation; individual edits safely fall back to rendered bounds.
func symbolBoundsBaseline(root map[string]json.RawMessage, children map[string][]map[string]json.RawMessage) json.RawMessage {
	const maxMembers = 40
	queue := []map[string]json.RawMessage{root}
	seen := map[string]bool{}
	records := make([]map[string]json.RawMessage, 0, 8)
	for len(queue) > 0 {
		item := queue[0]
		queue = queue[1:]
		id := stringField(item, "id")
		if id == "" || seen[id] || len(records) >= maxMembers {
			return nil
		}
		seen[id] = true
		entry := map[string]json.RawMessage{}
		for _, field := range []string{"id", "type", "parentId", "layerId", "transform", "geometry", "style", "visible"} {
			value, ok := item[field]
			if !ok {
				value = json.RawMessage("null")
			}
			entry[field] = value
		}
		records = append(records, entry)
		queue = append(queue, children[id]...)
	}
	if len(records) < 2 {
		return nil
	}
	encoded, err := json.Marshal(records)
	if err != nil || len(encoded) > 8192 {
		return nil
	}
	return encoded
}
