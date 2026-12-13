package transport

import (
	"database/sql"
	"encoding/json"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"
	_ "modernc.org/sqlite"
)

func TestPointSearchPaginationAndArchived(t *testing.T) {
	db, err := sql.Open("sqlite", ":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	db.SetMaxOpenConns(1)
	_, err = db.Exec(`CREATE TABLE points(id TEXT,connection_id TEXT,code TEXT,name TEXT,device_label TEXT,type TEXT,unit TEXT,enabled INTEGER,version INTEGER,archived INTEGER,created_ms INTEGER);
CREATE TABLE point_aliases(point_id TEXT,alias TEXT,normalized TEXT);
INSERT INTO points VALUES('a','c','T-001','泵压力','TI-1','float64','',1,1,0,1),('b','c','T-002','泵温度','TI-2','float64','',1,1,0,1),('c','c','Z%_003','历史泵','TI-1','float64','',0,1,1,1);
INSERT INTO point_aliases VALUES('a','Tank %_ A','tank %_ a'),('a','tank backup','tank backup'),('b','TANK shared','tank shared'),('c','tank archived','tank archived')`)
	if err != nil {
		t.Fatal(err)
	}
	gin.SetMode(gin.TestMode)
	r := gin.New()
	s := &server{db: db}
	r.GET("/points", s.points)
	call := func(query string) (int, struct {
		Data struct {
			Items []struct {
				ID       string `json:"id"`
				Archived bool   `json:"archived"`
			} `json:"items"`
			Total    int `json:"total"`
			Page     int `json:"page"`
			PageSize int `json:"pageSize"`
		} `json:"data"`
	}) {
		w := httptest.NewRecorder()
		r.ServeHTTP(w, httptest.NewRequest("GET", "/points"+query, nil))
		var body struct {
			Data struct {
				Items []struct {
					ID       string `json:"id"`
					Archived bool   `json:"archived"`
				} `json:"items"`
				Total    int `json:"total"`
				Page     int `json:"page"`
				PageSize int `json:"pageSize"`
			} `json:"data"`
		}
		if w.Code == 200 && json.Unmarshal(w.Body.Bytes(), &body) != nil {
			t.Fatalf("invalid JSON: %s", w.Body.String())
		}
		return w.Code, body
	}
	status, normal := call("?page=2&pageSize=1")
	if status != 200 || normal.Data.Total != 2 || normal.Data.Page != 2 || normal.Data.PageSize != 1 || len(normal.Data.Items) != 1 || normal.Data.Items[0].ID != "b" {
		t.Fatalf("default compatibility: %d %+v", status, normal)
	}
	status, found := call("?includeArchived=1&q=" + url.QueryEscape("泵"))
	if status != 200 || found.Data.Total != 3 || len(found.Data.Items) != 3 || !found.Data.Items[2].Archived {
		t.Fatalf("archive search: %d %+v", status, found)
	}
	status, literal := call("?includeArchived=1&q=" + url.QueryEscape("Z%_"))
	if status != 200 || literal.Data.Total != 1 || literal.Data.Items[0].ID != "c" {
		t.Fatalf("literal wildcard search: %d %+v", status, literal)
	}
	status, folded := call("?q=t-00")
	if status != 200 || folded.Data.Total != 2 {
		t.Fatalf("case folded search: %d %+v", status, folded)
	}
	status, aliases := call("?q=TaNk&pageSize=1&page=2")
	if status != 200 || aliases.Data.Total != 2 || len(aliases.Data.Items) != 1 || aliases.Data.Items[0].ID != "b" {
		t.Fatalf("alias search must paginate unique active points: %d %+v", status, aliases)
	}
	status, archivedAliases := call("?q=tank&includeArchived=1")
	if status != 200 || archivedAliases.Data.Total != 3 || len(archivedAliases.Data.Items) != 3 || archivedAliases.Data.Items[2].ID != "c" || !archivedAliases.Data.Items[2].Archived {
		t.Fatalf("alias search with archived points: %d %+v", status, archivedAliases)
	}
	status, literalAlias := call("?q=" + url.QueryEscape("%_ A"))
	if status != 200 || literalAlias.Data.Total != 1 || len(literalAlias.Data.Items) != 1 || literalAlias.Data.Items[0].ID != "a" {
		t.Fatalf("alias wildcard search must be literal: %d %+v", status, literalAlias)
	}
	status, injection := call("?q=" + url.QueryEscape("' OR 1=1 --"))
	if status != 200 || injection.Data.Total != 0 {
		t.Fatalf("injection treated as data: %d %+v", status, injection)
	}
	for _, query := range []string{"?q=a&q=b", "?q=" + strings.Repeat("a", 121), "?q=%00", "?includeArchived=2", "?includeArchived=1&includeArchived=0"} {
		if status, _ = call(query); status != 400 {
			t.Errorf("query %q: %d", query, status)
		}
	}
}
