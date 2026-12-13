package importer

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"mini-scada/internal/storage/imports"
)

// nullableID converts an optional importer identifier to a nullable
// repository column; the empty string is the "no row" sentinel callers use
// for batch-level findings.
func nullableID(id string) *string {
	if id == "" {
		return nil
	}
	return imports.Ref(id)
}

// recordDiagnostic adapts one importer Diagnostic to the import-diagnostics
// repository. Converter diagnostics carry a source object identifier whose
// concrete JSON type is not fixed. Raw HT JSON IDs must be decoded as scalars,
// otherwise fmt.Sprint would persist an ID such as 2 as the byte slice [50].
// Nil stays NULL; generated Scene IDs are stored separately in details.
func recordDiagnostic(ctx context.Context, tx *sql.Tx, batchID, fileID, screenID string, d Diagnostic) error {
	if len(d.Details) > 0 && !json.Valid(d.Details) {
		return errors.New("invalid import diagnostic details")
	}
	var objectID *string
	if d.SourceObjectID != nil {
		value := fmt.Sprint(d.SourceObjectID)
		if raw, ok := d.SourceObjectID.(json.RawMessage); ok {
			var text string
			if json.Unmarshal(raw, &text) == nil {
				value = text
			} else {
				value = strings.TrimSpace(string(raw))
			}
		}
		objectID = &value
	}
	return imports.Insert(ctx, tx, imports.Diagnostic{
		BatchID:        batchID,
		FileID:         nullableID(fileID),
		ImportScreenID: nullableID(screenID),
		SourceObjectID: objectID,
		Severity:       d.Severity,
		Code:           d.Code,
		Message:        d.Message,
		DetailsJSON:    string(d.Details),
	})
}

// recordActionDiagnostic stores one import warning. Diagnostics are written in
// the same transaction as the screen version so a rolled-back screen leaves no
// orphan warning, and committed screens keep the finding in the batch report.
func recordActionDiagnostic(ctx context.Context, tx *sql.Tx, batchID, importScreenID, objectID, code, message string) error {
	return imports.Insert(ctx, tx, imports.Diagnostic{
		BatchID:        batchID,
		ImportScreenID: imports.Ref(importScreenID),
		SourceObjectID: imports.Ref(objectID),
		Severity:       "warning",
		Code:           code,
		Message:        message,
	})
}
