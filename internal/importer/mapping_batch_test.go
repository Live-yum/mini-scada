package importer

import (
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"
)

func batchAction(candidate, action, object, property, point string) gin.H {
	body := gin.H{"candidateId": candidate, "action": action}
	if object != "" {
		body["objectId"] = object
	}
	if property != "" {
		body["property"] = property
	}
	if point != "" {
		body["pointId"] = point
	}
	return body
}

func batchPost(engine *gin.Engine, batch string, expected int, actions ...gin.H) *httptest.ResponseRecorder {
	return stagePost(engine, "/api/v1/imports/"+batch+"/mappings/batch", gin.H{"expectedVersion": expected, "actions": actions})
}

func TestBatchMappingAppliesAtomically(t *testing.T) {
	f := newMappingFixture(t)
	first := batchPost(f.r, mapBatch, 1,
		batchAction(mapFirst, "confirm", "valve", "visible", mapBool),
		batchAction(mapSecond, "confirm", "label", "text", mapText))
	if first.Code != 200 || !strings.Contains(first.Body.String(), `"version":2`) {
		t.Fatalf("batch confirm: %d %s", first.Code, first.Body)
	}
	var mappings, confirmed int
	if err := f.db.QueryRow(`SELECT (SELECT count(*) FROM import_mappings),(SELECT count(*) FROM import_candidates WHERE status='confirmed')`).Scan(&mappings, &confirmed); err != nil || mappings != 2 || confirmed != 2 {
		t.Fatalf("after confirm: mappings=%d confirmed=%d err=%v", mappings, confirmed, err)
	}
	var version int
	if err := f.db.QueryRow(`SELECT version FROM import_batches WHERE id=?`, mapBatch).Scan(&version); err != nil || version != 2 {
		t.Fatalf("batch version: %d %v", version, err)
	}
	// The report reflects the confirmed state.
	report := stageGet(f.r, "/api/v1/imports/"+mapBatch+"/report")
	if report.Code != 200 || !strings.Contains(report.Body.String(), `"confirmed":2`) || !strings.Contains(report.Body.String(), `"pending":0`) || !strings.Contains(report.Body.String(), `"mappings":2`) {
		t.Fatalf("report after confirm: %d %s", report.Code, report.Body)
	}
	// A stale version is rejected without changes.
	if stale := batchPost(f.r, mapBatch, 1, batchAction(mapFirst, "revoke", "", "", "")); stale.Code != 409 {
		t.Fatalf("stale batch: %d %s", stale.Code, stale.Body)
	}
	// Duplicate candidates inside one batch are rejected.
	if dup := batchPost(f.r, mapBatch, 2, batchAction(mapFirst, "revoke", "", "", ""), batchAction(mapFirst, "revoke", "", "", "")); dup.Code != 400 {
		t.Fatalf("duplicate candidates: %d %s", dup.Code, dup.Body)
	}
	// A wrong point type aborts the whole batch: the first action must not commit.
	if bad := batchPost(f.r, mapBatch, 2, batchAction(mapFirst, "revoke", "", "", ""), batchAction(mapSecond, "confirm", "label", "text", mapInt64)); bad.Code != 400 {
		t.Fatalf("wrong type batch: %d %s", bad.Code, bad.Body)
	}
	if err := f.db.QueryRow(`SELECT (SELECT count(*) FROM import_mappings),(SELECT version FROM import_batches WHERE id=?)`, mapBatch).Scan(&mappings, &version); err != nil || mappings != 2 || version != 2 {
		t.Fatalf("aborted batch changed state: mappings=%d version=%d err=%v", mappings, version, err)
	}
	// Revoking both in one batch clears mappings and restores pending status.
	revoke := batchPost(f.r, mapBatch, 2,
		batchAction(mapFirst, "revoke", "", "", ""),
		batchAction(mapSecond, "revoke", "", "", ""))
	if revoke.Code != 200 || !strings.Contains(revoke.Body.String(), `"version":3`) {
		t.Fatalf("batch revoke: %d %s", revoke.Code, revoke.Body)
	}
	if err := f.db.QueryRow(`SELECT (SELECT count(*) FROM import_mappings),(SELECT count(*) FROM import_candidates WHERE status='pending')`).Scan(&mappings, &confirmed); err != nil || mappings != 0 || confirmed != 2 {
		t.Fatalf("after revoke: mappings=%d pending=%d err=%v", mappings, confirmed, err)
	}
}

func TestImportReportDiagnosticsAndUnresolved(t *testing.T) {
	f := newMappingFixture(t)
	for _, query := range []string{
		`INSERT INTO import_diagnostics(batch_id,import_screen_id,severity,code,message) VALUES('` + mapBatch + `','` + mapScreen + `','warning','UNRESOLVED_BINDING','源绑定未执行')`,
		`INSERT INTO import_diagnostics(batch_id,import_screen_id,severity,code,message) VALUES('` + mapBatch + `','` + mapScreen + `','warning','PLACEHOLDER_OBJECT','未知对象占位')`,
		`INSERT INTO import_diagnostics(batch_id,import_screen_id,severity,code,message) VALUES('` + mapBatch + `','` + mapScreen + `','info','INLINE_IMAGES_IMPORTED','已导入内嵌图片')`,
	} {
		if _, err := f.db.Exec(query); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := f.db.Exec(`UPDATE import_candidates SET raw_expression='POINT("X1")' WHERE id=?`, mapFirst); err != nil {
		t.Fatal(err)
	}
	report := stageGet(f.r, "/api/v1/imports/"+mapBatch+"/report")
	if report.Code != 200 {
		t.Fatalf("report: %d %s", report.Code, report.Body)
	}
	for _, want := range []string{`"warning":2`, `"info":1`, `"UNRESOLVED_BINDING"`, `"PLACEHOLDER_OBJECT"`, `"INLINE_IMAGES_IMPORTED"`, `POINT(\"X1\")`, `"truncated":false`, `"pending":2`, `"total":2`} {
		if !strings.Contains(report.Body.String(), want) {
			t.Fatalf("report missing %s: %s", want, report.Body)
		}
	}
	if res := stageGet(f.r, "/api/v1/imports/ffffffffffffffffffffffffffffffff/report"); res.Code != 404 {
		t.Fatalf("missing batch report: %d %s", res.Code, res.Body)
	}
}
