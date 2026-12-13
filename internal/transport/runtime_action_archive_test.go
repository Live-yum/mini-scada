package transport

import (
	"context"
	"database/sql"
	"errors"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"mini-scada/internal/historian"
	_ "modernc.org/sqlite"
)

const actionArchiveVersion = "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"

// TestRuntimeActionArchiveBindingResolvesAfterPointRestore pins the runtime half
// of F2. The runtime never trusts the scene JSON action: it authorizes the point
// through the version_bindings row that the importer must record, and it hides
// archived points on every request. When that row exists (the F2 fix for archived
// points), popup detail and history/multi return NOT_FOUND while the point is
// archived and resolve as soon as the point is restored - no republish and no
// re-import. An object whose action never got a binding stays NOT_FOUND even after
// the point restore, which is the permanent gap the import asymmetry caused.
func TestRuntimeActionArchiveBindingResolvesAfterPointRestore(t *testing.T) {
	db, err := sql.Open("sqlite", ":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	db.SetMaxOpenConns(1)
	point := "11111111111111111111111111111111"
	for _, statement := range []string{
		`CREATE TABLE screens(slug TEXT,published_version_id TEXT,version INTEGER)`,
		`CREATE TABLE version_bindings(version_id TEXT,object_id TEXT,property TEXT,point_id TEXT)`,
		`CREATE TABLE points(id TEXT,code TEXT,name TEXT,type TEXT,unit TEXT,archived INTEGER,version INTEGER)`,
		`INSERT INTO screens VALUES('one','` + actionArchiveVersion + `',1)`,
		`INSERT INTO points VALUES('` + point + `','P1','归档压力','float32','MPa',1,1)`,
		`INSERT INTO version_bindings VALUES
			('` + actionArchiveVersion + `','popup-object','action:popup','` + point + `'),
			('` + actionArchiveVersion + `','history-object','action:history','` + point + `')`,
	} {
		if _, err = db.Exec(statement); err != nil {
			t.Fatalf("schema %q: %v", statement, err)
		}
	}
	noSample := func(string) gin.H { return nil }
	detail := func(object, action string) (gin.H, error) {
		return queryRuntimePointProperty(context.Background(), db, "one", actionArchiveVersion, object, "action:"+action, noSample)
	}

	// Archived: the binding exists but the point is hidden from runtime.
	if _, err = detail("popup-object", "popup"); !errors.Is(err, errRuntimePointNotFound) {
		t.Fatalf("archived popup detail: %v", err)
	}
	if _, err = detail("history-object", "history"); !errors.Is(err, errRuntimePointNotFound) {
		t.Fatalf("archived history detail: %v", err)
	}
	if _, err = runtimeObjectHistoryPoints(context.Background(), db, "one", actionArchiveVersion, "history-object"); !errors.Is(err, errRuntimePointNotFound) {
		t.Fatalf("archived history/multi points: %v", err)
	}

	// Restoring the point is enough for the recorded binding to become usable.
	if _, err = db.Exec(`UPDATE points SET archived=0 WHERE id=?`, point); err != nil {
		t.Fatal(err)
	}
	result, err := detail("popup-object", "popup")
	if err != nil {
		t.Fatalf("restored popup detail: %v", err)
	}
	popupPoint, ok := result["point"].(gin.H)
	if !ok || popupPoint["id"] != point {
		t.Fatalf("restored popup detail point = %+v", result)
	}
	result, err = detail("history-object", "history")
	if err != nil || result["point"].(gin.H)["id"] != point {
		t.Fatalf("restored history detail = %+v %v", result, err)
	}

	reader := runtimeHistoryFake(func(_ context.Context, id, typ string, start, end int64, limit int) ([]historian.Sample, bool, error) {
		return []historian.Sample{{PointID: id, Type: typ, TimeMS: start, Quality: "good", Value: float32(2.5)}}, false, nil
	})
	multi, err := queryRuntimeHistoryMulti(context.Background(), db, reader, "one", actionArchiveVersion, "history-object", time.Now())
	if err != nil {
		t.Fatalf("restored history/multi: %v", err)
	}
	series, ok := multi["points"].([]gin.H)
	if !ok || len(series) != 1 || series[0]["point"].(gin.H)["id"] != point {
		t.Fatalf("restored history/multi points = %+v", multi)
	}

	// Control: an action without a binding never resolves, restore or not. This is
	// why the importer must write the row instead of relying on the scene JSON.
	if _, err = detail("no-binding-object", "popup"); !errors.Is(err, errRuntimePointNotFound) {
		t.Fatalf("unbound action object resolved: %v", err)
	}
	if _, err = runtimeObjectHistoryPoints(context.Background(), db, "one", actionArchiveVersion, "no-binding-object"); !errors.Is(err, errRuntimePointNotFound) {
		t.Fatalf("unbound history action object resolved: %v", err)
	}
}
