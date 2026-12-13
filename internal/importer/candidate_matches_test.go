package importer

import (
	"context"
	"encoding/json"
	"net/http/httptest"
	"testing"
)

func TestStagedCandidateMatchesAreReadOnly(t *testing.T) {
	r, db, _ := stagedTestRouter(t)
	batch, file, screen, candidate := "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa", "bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb", "cccccccccccccccccccccccccccccccc", "dddddddddddddddddddddddddddddddd"
	conn1, conn2 := "11111111111111111111111111111111", "22222222222222222222222222222222"
	for _, query := range []string{
		`INSERT INTO import_batches(id,kind,mode,conflict_policy,status,created_ms,updated_ms) VALUES('` + batch + `','MGP','editable','skip','staged',1,1)`,
		`INSERT INTO import_files(id,batch_id,name,relative_path,sha256,size_bytes,storage_key,status) VALUES('` + file + `','` + batch + `','x','x','x',1,'x','staged')`,
		`INSERT INTO import_screens(id,file_id,source_path,name,width,height,staging_key,status) VALUES('` + screen + `','` + file + `','x','x',1,1,'x','staged')`,
		`INSERT INTO import_candidates(id,import_screen_id,name,confidence,status) VALUES('` + candidate + `','` + screen + `','Étage','unknown','pending')`,
		`INSERT INTO connections(id,name,protocol,options_json,created_ms,updated_ms) VALUES('` + conn1 + `','First','simulator','{}',1,1),('` + conn2 + `','Second','simulator','{}',1,1)`,
		`INSERT INTO points(id,connection_id,code,name,source_key,source_json,type,created_ms,updated_ms) VALUES('p1','` + conn1 + `','c1','Étage','addr1','{}','bool',1,1),('p2','` + conn2 + `','c2','Other','addr2','{}','float32',1,1),('p3','` + conn2 + `','c3',' éTAGE ','addr3','{}','text',1,1),('p4','` + conn2 + `','c4','hidden','addr4','{}','text',1,1),('p5','` + conn2 + `','Étage','CodeOnly','addr5','{}','bool',1,1),('p6','` + conn2 + `','c6','AddressOnly','Étage','{}','text',1,1),('p7','` + conn2 + `','étage ','NormalizedCode','addr7','{}','text',1,1)`,
		`UPDATE points SET archived=1 WHERE id='p4'`,
		`INSERT INTO point_aliases(point_id,alias,normalized) VALUES('p2','Étage','étage'),('p4','Étage','étage')`,
	} {
		if _, e := db.Exec(query); e != nil {
			t.Fatal(e)
		}
	}
	path := "/api/v1/imports/" + batch + "/candidates/" + candidate + "/matches"
	candidateMatchWorker <- struct{}{}
	busy := stageGet(r, path)
	<-candidateMatchWorker
	if busy.Code != 429 {
		t.Fatalf("busy worker: %d", busy.Code)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	canceled := httptest.NewRequest("GET", path, nil).WithContext(ctx)
	canceled.Header.Set("X-Auth", "yes")
	r.ServeHTTP(httptest.NewRecorder(), canceled)
	if len(candidateMatchWorker) != 0 {
		t.Fatal("canceled request held worker")
	}
	res := stageGet(r, path)
	if res.Code != 200 {
		t.Fatalf("%d %s", res.Code, res.Body)
	}
	var parsed struct {
		Data struct {
			Items            []candidatePoint `json:"items"`
			Total            int              `json:"total"`
			BindingSupported bool             `json:"bindingSupported"`
		} `json:"data"`
	}
	if e := json.Unmarshal(res.Body.Bytes(), &parsed); e != nil {
		t.Fatal(e)
	}
	if parsed.Data.Total != 6 || parsed.Data.BindingSupported || parsed.Data.Items[0].ID != "p1" || parsed.Data.Items[1].ID != "p2" || parsed.Data.Items[2].ID != "p3" || parsed.Data.Items[3].ID != "p5" || parsed.Data.Items[4].ID != "p6" || parsed.Data.Items[5].ID != "p7" {
		t.Fatalf("unexpected matches: %s", res.Body)
	}
	res = stageGet(r, path+"?caseSensitive=true")
	if e := json.Unmarshal(res.Body.Bytes(), &parsed); e != nil || parsed.Data.Total != 4 {
		t.Fatalf("case sensitivity: %d %s %v", res.Code, res.Body, e)
	}
	res = stageGet(r, path+"?connectionId="+conn1)
	if e := json.Unmarshal(res.Body.Bytes(), &parsed); e != nil || parsed.Data.Total != 1 || parsed.Data.Items[0].ID != "p1" {
		t.Fatalf("connection: %d %s %v", res.Code, res.Body, e)
	}
	res = stageGet(r, "/api/v1/imports/"+batch+"/screens/"+screen+"/candidates")
	if res.Code != 200 {
		t.Fatalf("list: %d %s", res.Code, res.Body)
	}
	unauth := httptest.NewRecorder()
	r.ServeHTTP(unauth, httptest.NewRequest("GET", path, nil))
	if unauth.Code != 401 {
		t.Fatal("unauthenticated request accepted")
	}
	var mappings int
	if e := db.QueryRow(`SELECT COUNT(*) FROM import_mappings`).Scan(&mappings); e != nil || mappings != 0 {
		t.Fatal("query changed mappings", e, mappings)
	}
	if _, e := db.Exec(`UPDATE import_batches SET status='committed' WHERE id=?`, batch); e != nil {
		t.Fatal(e)
	}
	if res = stageGet(r, path); res.Code != 404 {
		t.Fatalf("committed batch accessible: %d", res.Code)
	}
}
