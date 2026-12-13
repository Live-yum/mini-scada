package imports

import (
	"context"
	"database/sql"
	"errors"
)

// PagedDiagnostic adds the stable insertion ID used for descending keyset
// pagination. IDs are transport cursors, not source or generated Scene IDs.
type PagedDiagnostic struct {
	ID int64
	Diagnostic
}

// ListByTargetScreenBefore returns at most limit rows older than before.
// A zero before value starts at the newest row. The caller can ask for one
// extra row (up to 201) to determine whether another 200-row page exists.
// Newer diagnostics inserted between reads do not shift or duplicate pages.
func ListByTargetScreenBefore(ctx context.Context, db Queryer, screenID string, before int64, limit int) ([]PagedDiagnostic, error) {
	if before < 0 || limit < 1 || limit > 201 {
		return nil, errors.New("invalid diagnostic page bounds")
	}
	rows, err := db.QueryContext(ctx, "SELECT id,batch_id,file_id,import_screen_id,source_object_id,severity,code,message,details_json FROM import_diagnostics WHERE import_screen_id IN (SELECT id FROM import_screens WHERE target_screen_id=?) AND (?=0 OR id<?) ORDER BY id DESC LIMIT ?", screenID, before, before, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []PagedDiagnostic{}
	for rows.Next() {
		var d PagedDiagnostic
		var fileID, screenID, objectID, details sql.NullString
		if err = rows.Scan(&d.ID, &d.BatchID, &fileID, &screenID, &objectID, &d.Severity, &d.Code, &d.Message, &details); err != nil {
			return nil, err
		}
		if fileID.Valid {
			d.FileID = Ref(fileID.String)
		}
		if screenID.Valid {
			d.ImportScreenID = Ref(screenID.String)
		}
		if objectID.Valid {
			d.SourceObjectID = Ref(objectID.String)
		}
		if details.Valid {
			d.DetailsJSON = details.String
		}
		out = append(out, d)
	}
	return out, rows.Err()
}
