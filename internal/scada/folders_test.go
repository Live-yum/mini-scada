package scada

import (
	"bytes"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"
)

func TestFolderCreateRenameMoveAndDepth(t *testing.T) {
	s, _ := lifecycleService(t)
	root, e := s.CreateFolder("根目录", "")
	if e != nil {
		t.Fatal(e)
	}
	if _, e = s.CreateFolder("根目录", ""); !errors.Is(e, ErrFolderNameTaken) {
		t.Fatalf("duplicate root name: %v", e)
	}
	// Same name is allowed under a different parent.
	child, e := s.CreateFolder("根目录", root.ID)
	if e != nil {
		t.Fatal(e)
	}
	if _, e = s.CreateFolder("子", "ffffffffffffffffffffffffffffffff"); e == nil {
		t.Fatal("missing parent accepted")
	}
	// Rename with CAS.
	name := "改名"
	renamed, e := s.UpdateFolder(child.ID, child.Version, &name, nil)
	if e != nil || renamed.Name != name || renamed.Version != child.Version+1 {
		t.Fatalf("rename: %+v %v", renamed, e)
	}
	// Moving a folder into its own descendant is refused.
	grandchild, e := s.CreateFolder("孙", renamed.ID)
	if e != nil {
		t.Fatal(e)
	}
	if _, e = s.UpdateFolder(renamed.ID, renamed.Version, nil, &grandchild.ID); !errors.Is(e, ErrFolderCycle) {
		t.Fatalf("cycle move: %v", e)
	}
	if _, e = s.UpdateFolder(renamed.ID, renamed.Version, nil, &renamed.ID); !errors.Is(e, ErrFolderCycle) {
		t.Fatalf("self move: %v", e)
	}
	// Depth limit: nine nested folders are too deep.
	parent := ""
	for i := 0; i < maxFolderDepth; i++ {
		folder, e := s.CreateFolder("层"+strings.Repeat("a", i+1), parent)
		if e != nil {
			t.Fatalf("depth %d: %v", i, e)
		}
		parent = folder.ID
	}
	if _, e = s.CreateFolder("过深", parent); !errors.Is(e, ErrFolderTooDeep) {
		t.Fatalf("depth limit: %v", e)
	}
	// Stale version is a conflict.
	if _, e = s.UpdateFolder(child.ID, 1, &name, nil); !errors.Is(e, ErrConflict) {
		t.Fatalf("stale folder update: %v", e)
	}
}

func TestFolderDeleteRequiresEmpty(t *testing.T) {
	s, _ := lifecycleService(t)
	root, e := s.CreateFolder("根", "")
	if e != nil {
		t.Fatal(e)
	}
	child, e := s.CreateFolder("子", root.ID)
	if e != nil {
		t.Fatal(e)
	}
	if e = s.DeleteFolder(root.ID, root.Version); !errors.Is(e, ErrFolderNotEmpty) {
		t.Fatalf("non-empty folder delete: %v", e)
	}
	if e = s.DeleteFolder(child.ID, child.Version); e != nil {
		t.Fatal(e)
	}
	// A folder holding a screen is also non-empty.
	screen, e := s.CreateInFolder("画面", "folder-screen", "editable", root.ID)
	if e != nil || screen.FolderID != root.ID {
		t.Fatalf("create in folder: %+v %v", screen, e)
	}
	if e = s.DeleteFolder(root.ID, root.Version); !errors.Is(e, ErrFolderNotEmpty) {
		t.Fatalf("folder with screen delete: %v", e)
	}
	// The same name is refused inside one folder but allowed at the root.
	if _, e = s.CreateInFolder("画面", "dup", "editable", root.ID); !errors.Is(e, ErrScreenNameTaken) {
		t.Fatalf("duplicate folder name: %v", e)
	}
	if _, e = s.CreateInFolder("画面", "root-dup", "editable", ""); e != nil {
		t.Fatalf("root name should be free: %v", e)
	}
}

func TestFolderRoutes(t *testing.T) {
	_, db := lifecycleService(t)
	gin.SetMode(gin.TestMode)
	router := gin.New()
	group := router.Group("/api/v1")
	group.Use(func(c *gin.Context) {
		if c.GetHeader("X-Test-Auth") != "yes" {
			c.AbortWithStatus(http.StatusUnauthorized)
			return
		}
		c.Next()
	})
	RegisterAdmin(group, db)
	call := func(method, path string, body any) *httptest.ResponseRecorder {
		encoded, _ := json.Marshal(body)
		req := httptest.NewRequest(method, "/api/v1"+path, bytes.NewReader(encoded))
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("X-Test-Auth", "yes")
		res := httptest.NewRecorder()
		router.ServeHTTP(res, req)
		return res
	}
	create := call("POST", "/screens/folders", map[string]any{"name": "HTTP 根"})
	if create.Code != 200 {
		t.Fatalf("create folder: %d %s", create.Code, create.Body)
	}
	var created struct {
		Data Folder `json:"data"`
	}
	if e := json.Unmarshal(create.Body.Bytes(), &created); e != nil {
		t.Fatal(e)
	}
	if res := call("POST", "/screens/folders", map[string]any{"name": "HTTP 根"}); res.Code != 409 {
		t.Fatalf("duplicate folder: %d %s", res.Code, res.Body)
	}
	if res := call("POST", "/screens/folders", map[string]any{"name": "孤儿", "parentId": "ffffffffffffffffffffffffffffffff"}); res.Code != 404 {
		t.Fatalf("missing parent: %d %s", res.Code, res.Body)
	}
	if res := call("GET", "/screens/folders", nil); res.Code != 200 || !strings.Contains(res.Body.String(), "HTTP 根") {
		t.Fatalf("list folders: %d %s", res.Code, res.Body)
	}
	if res := call("PATCH", "/screens/folders/"+created.Data.ID, map[string]any{"expectedVersion": 1, "name": "HTTP 改名"}); res.Code != 200 {
		t.Fatalf("rename folder: %d %s", res.Code, res.Body)
	}
	if res := call("DELETE", "/screens/folders/"+created.Data.ID, map[string]any{"expectedVersion": 2}); res.Code != 200 {
		t.Fatalf("delete folder: %d %s", res.Code, res.Body)
	}
}
