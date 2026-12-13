package scada

import (
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"
)

// Deleting a screen whose versions are referenced by view tokens used to abort
// with SQLite foreign key error 787 because view_tokens.version_id has no
// ON DELETE clause. Tokens are removed together with the screen, so the delete
// must clear the version references first and still commit atomically.
func TestDeleteScreenReleasesViewTokenVersionReference(t *testing.T) {
	s, db := lifecycleService(t)
	item := mustScreen(t, s, "有令牌画面", "token-screen")
	versionID := saveMinimalDraft(t, s, item)
	current, e := s.GetScreen(item.ID)
	if e != nil {
		t.Fatal(e)
	}
	tokenID := strings.Repeat("0f", 16)
	if _, e = db.Exec("INSERT INTO view_tokens(id,screen_id,version_id,token_hash,created_ms) VALUES(?,?,?,?,0)", tokenID, item.ID, versionID, strings.Repeat("ab", 32)); e != nil {
		t.Fatal(e)
	}
	if e = s.DeleteScreen(item.ID, current.Version); e != nil {
		t.Fatalf("delete screen with view token: %v", e)
	}
	var tokens, versions, screens int
	if e = db.QueryRow("SELECT count(*) FROM view_tokens WHERE id=?", tokenID).Scan(&tokens); e != nil || tokens != 0 {
		t.Fatalf("tokens after delete: %d %v", tokens, e)
	}
	if e = db.QueryRow("SELECT count(*) FROM screen_versions WHERE screen_id=?", item.ID).Scan(&versions); e != nil || versions != 0 {
		t.Fatalf("versions after delete: %d %v", versions, e)
	}
	if e = db.QueryRow("SELECT count(*) FROM screens WHERE id=?", item.ID).Scan(&screens); e != nil || screens != 0 {
		t.Fatalf("screen after delete: %d %v", screens, e)
	}
}

// A token left on another screen that still names this screen's version must not
// block the delete; the reference is cleared in the same transaction.
func TestDeleteScreenClearsStrayTokenReference(t *testing.T) {
	s, db := lifecycleService(t)
	target := mustScreen(t, s, "目标画面", "target")
	versionID := saveMinimalDraft(t, s, target)
	other := mustScreen(t, s, "其他画面", "other")
	if _, e := db.Exec("INSERT INTO view_tokens(id,screen_id,version_id,token_hash,created_ms) VALUES(?,?,?,?,0)", strings.Repeat("0e", 16), other.ID, versionID, strings.Repeat("cd", 32)); e != nil {
		t.Fatal(e)
	}
	current, e := s.GetScreen(target.ID)
	if e != nil {
		t.Fatal(e)
	}
	if e = s.DeleteScreen(target.ID, current.Version); e != nil {
		t.Fatalf("delete with stray token reference: %v", e)
	}
	var versionRef sql.NullString
	if e = db.QueryRow("SELECT version_id FROM view_tokens WHERE screen_id=?", other.ID).Scan(&versionRef); e != nil {
		t.Fatal(e)
	}
	if versionRef.Valid {
		t.Fatalf("stray token still references a deleted version: %q", versionRef.String)
	}
}

type errorBody struct {
	Error struct {
		Code    string `json:"code"`
		Message string `json:"message"`
		Details []any  `json:"details"`
	} `json:"error"`
}

func decodeError(t *testing.T, w *httptest.ResponseRecorder) errorBody {
	t.Helper()
	var body errorBody
	if e := json.Unmarshal(w.Body.Bytes(), &body); e != nil {
		t.Fatalf("non-JSON error response %d: %s", w.Code, w.Body.String())
	}
	return body
}

func adminFailureRouter(t *testing.T) (*gin.Engine, Service, *sql.DB) {
	t.Helper()
	s, db := lifecycleService(t)
	gin.SetMode(gin.TestMode)
	router := gin.New()
	RegisterAdmin(router.Group("/api/v1"), db)
	return router, s, db
}

func callAdminJSON(router *gin.Engine, method, path, body string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(method, "/api/v1"+path, strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()
	router.ServeHTTP(w, req)
	return w
}

// Validation/conflict/not-found business errors keep their meaning and message.
func TestHTTPFailureKeepsBusinessErrors(t *testing.T) {
	router, s, _ := adminFailureRouter(t)
	item := mustScreen(t, s, "校验画面", "validation-screen")

	w := callAdminJSON(router, "PATCH", "/screens/"+item.ID, `{"expectedVersion":0,"name":"改名"}`)
	if w.Code != http.StatusBadRequest {
		t.Fatalf("missing expectedVersion: %d %s", w.Code, w.Body)
	}
	body := decodeError(t, w)
	if body.Error.Code != "VALIDATION_ERROR" || !strings.Contains(body.Error.Message, "必填") {
		t.Fatalf("business validation message lost: %+v", body.Error)
	}

	w = callAdminJSON(router, "PATCH", "/screens/"+item.ID, `{"expectedVersion":999,"name":"改名"}`)
	if w.Code != http.StatusConflict || decodeError(t, w).Error.Code != "CONFLICT" {
		t.Fatalf("stale version: %d %s", w.Code, w.Body)
	}

	w = callAdminJSON(router, "GET", "/screens/"+strings.Repeat("ff", 16)+"/draft", "")
	if w.Code != http.StatusNotFound || decodeError(t, w).Error.Code != "NOT_FOUND" {
		t.Fatalf("missing screen: %d %s", w.Code, w.Body)
	}
	if response := w.Body.String(); strings.Contains(strings.ToLower(response), "sql") {
		t.Fatalf("not-found response leaks SQL text: %s", response)
	}
}

// A body-less request must not echo the bare decoder error ("EOF").
func TestHTTPEmptyBodyIsFriendlyValidationError(t *testing.T) {
	router, _, _ := adminFailureRouter(t)
	for _, body := range []string{"", "{", "{\"name\":1}"} {
		w := callAdminJSON(router, "POST", "/screens", body)
		if w.Code != http.StatusBadRequest {
			t.Fatalf("body %q: %d %s", body, w.Code, w.Body)
		}
		errorValue := decodeError(t, w)
		if errorValue.Error.Code != "VALIDATION_ERROR" || errorValue.Error.Message != "请求体为空或不是有效的 JSON" {
			t.Fatalf("body %q: %+v", body, errorValue.Error)
		}
		if strings.Contains(w.Body.String(), "EOF") {
			t.Fatalf("body %q leaks EOF: %s", body, w.Body)
		}
	}
}

// Storage/driver failures become an opaque 500: no SQL text or driver detail.
func TestHTTPFailureHidesStorageErrors(t *testing.T) {
	for name, breakDB := range map[string]func(*sql.DB){
		"closed": func(db *sql.DB) { _ = db.Close() },
		"missing table": func(db *sql.DB) {
			if _, e := db.Exec("DROP TABLE screens"); e != nil {
				t.Fatal(e)
			}
		},
	} {
		t.Run(name, func(t *testing.T) {
			router, _, db := adminFailureRouter(t)
			breakDB(db)
			w := callAdminJSON(router, "GET", "/screens", "")
			if w.Code != http.StatusInternalServerError {
				t.Fatalf("storage failure: %d %s", w.Code, w.Body)
			}
			body := decodeError(t, w)
			if body.Error.Code != "INTERNAL_ERROR" || body.Error.Message != "服务内部错误" || len(body.Error.Details) != 0 {
				t.Fatalf("storage error envelope: %+v", body.Error)
			}
			response := strings.ToLower(w.Body.String())
			for _, leak := range []string{"sql", "database", "no such", "closed", "drop", "screens"} {
				if strings.Contains(response, leak) {
					t.Fatalf("response leaks %q: %s", leak, w.Body)
				}
			}
		})
	}
}

// SafeFailureMessage 与 HTTP 失败响应使用同一分类：导入 per-screen 提交记录
// 调用它，保证诊断/响应里不含驱动或 SQL 原文。
func TestSafeFailureMessageHidesStorageDetails(t *testing.T) {
	db, err := sql.Open("sqlite", ":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	db.SetMaxOpenConns(1)
	if _, err = db.Exec("CREATE TABLE t(x INTEGER)"); err != nil {
		t.Fatal(err)
	}
	if _, err = db.Exec("INSERT INTO missing_table VALUES(1)"); err == nil {
		t.Fatal("期望制造一个 SQL 错误")
	} else {
		message := SafeFailureMessage(err)
		for _, marker := range []string{"no such table", "SQLITE", "sql:", "missing_table"} {
			if strings.Contains(message, marker) {
				t.Fatalf("SafeFailureMessage 泄露存储细节 %q: %q", marker, message)
			}
		}
		if message != "服务内部错误" {
			t.Fatalf("SafeFailureMessage = %q, want 服务内部错误", message)
		}
	}
	if message := SafeFailureMessage(ErrScreenReferenced); message == "" || strings.Contains(message, "sql") {
		t.Fatalf("业务错误应保留业务文案: %q", message)
	}
}

// 已知 UNIQUE/FK 冲突映射为稳定 409（隐藏 SQL），NOT NULL/CHECK 为 400，
// 未知存储错误仍 500；三者都不得泄露表名/列名/驱动原文。
func TestClassifyKnownConstraints(t *testing.T) {
	db, err := sql.Open("sqlite", "file:constraints?mode=memory&cache=shared&_pragma=foreign_keys(1)")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	db.SetMaxOpenConns(1)
	for _, ddl := range []string{
		"CREATE TABLE uniq(x TEXT UNIQUE)",
		"CREATE TABLE parent(id TEXT PRIMARY KEY)",
		"CREATE TABLE child(id TEXT PRIMARY KEY, parent_id TEXT NOT NULL REFERENCES parent(id))",
		"CREATE TABLE nn(y TEXT NOT NULL)",
		"CREATE TABLE ck(z INTEGER CHECK(z>0))",
	} {
		if _, err = db.Exec(ddl); err != nil {
			t.Fatal(err)
		}
	}
	_, _ = db.Exec("INSERT INTO uniq(x) VALUES('a')")
	uniqueErr := func() error { _, e := db.Exec("INSERT INTO uniq(x) VALUES('a')"); return e }()
	if status, code, message := classifyFailure(uniqueErr); status != 409 || code != "CONFLICT" || strings.Contains(strings.ToLower(message), "uniq") || strings.Contains(message, "UNIQUE") {
		t.Fatalf("UNIQUE 冲突映射 = %d %s %q", status, code, message)
	}
	fkErr := func() error { _, e := db.Exec("INSERT INTO child(id,parent_id) VALUES('c','missing')"); return e }()
	if status, code, _ := classifyFailure(fkErr); status != 409 || code != "CONFLICT" {
		t.Fatalf("FK 冲突映射 = %d %s", status, code)
	}
	nulErr := func() error { _, e := db.Exec("INSERT INTO nn(y) VALUES(NULL)"); return e }()
	if status, code, message := classifyFailure(nulErr); status != 400 || code != "VALIDATION_ERROR" || strings.Contains(message, "nn") {
		t.Fatalf("NOT NULL 映射 = %d %s %q", status, code, message)
	}
	checkErr := func() error { _, e := db.Exec("INSERT INTO ck(z) VALUES(-1)"); return e }()
	if status, code, _ := classifyFailure(checkErr); status != 400 || code != "VALIDATION_ERROR" {
		t.Fatalf("CHECK 映射 = %d %s", status, code)
	}
	unknownErr := func() error { _, e := db.Exec("INSERT INTO missing_table VALUES(1)"); return e }()
	if status, code, message := classifyFailure(unknownErr); status != 500 || code != "INTERNAL_ERROR" || strings.Contains(message, "missing_table") {
		t.Fatalf("未知存储错误映射 = %d %s %q", status, code, message)
	}
}

// 分类器封装：scada 只注入业务错误谓词，通用白名单/驱动码/500 分类由
// internal/transport/http 统一实现；这里验证薄封装没有丢失业务语义。
func TestClassifyFailureInjectedBusinessPredicates(t *testing.T) {
	referenced := fmt.Errorf("%w（%d 处跳转）", ErrScreenReferenced, 3)
	for name, tc := range map[string]struct {
		err     error
		status  int
		code    string
		message string
	}{
		"version conflict":    {ErrConflict, 409, "CONFLICT", ErrConflict.Error()},
		"referenced screen":   {referenced, 409, "CONFLICT", referenced.Error()},
		"publish warnings":    {ErrPublishWarnings, 409, "PUBLISH_WARNINGS", "发布存在警告，需要显式确认"},
		"no rows":             {sql.ErrNoRows, 404, "NOT_FOUND", "资源不存在"},
		"business validation": {errors.New("expectedVersion 必填"), 400, "VALIDATION_ERROR", "expectedVersion 必填"},
	} {
		t.Run(name, func(t *testing.T) {
			status, code, message := classifyFailure(tc.err)
			if status != tc.status || code != tc.code || message != tc.message {
				t.Fatalf("classify = %d %s %q, want %d %s %q", status, code, message, tc.status, tc.code, tc.message)
			}
		})
	}
}

// SQL/驱动原文即使没有可检查的错误类型，也绝不能出现在 4xx 或信封消息里。
func TestWriteFailureNeverLeaksSQLText(t *testing.T) {
	gin.SetMode(gin.TestMode)
	recorder := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(recorder)
	c.Set("requestId", "req-failure")
	writeFailure(c, errors.New("SQL logic error: no such table: screens"))
	if recorder.Code != 500 {
		t.Fatalf("storage text status = %d, want 500: %s", recorder.Code, recorder.Body)
	}
	response := strings.ToLower(recorder.Body.String())
	for _, leak := range []string{"sql", "table", "screens", "no such", "logic error"} {
		if strings.Contains(response, leak) {
			t.Fatalf("response leaks %q: %s", leak, recorder.Body)
		}
	}
	if !strings.Contains(recorder.Body.String(), "服务内部错误") {
		t.Fatalf("missing fixed internal message: %s", recorder.Body)
	}
}

// 业务文案含 primary key 时不得被驱动约束文本匹配误判为 409。
func TestClassifyFailurePrimaryKeyBusinessMessage(t *testing.T) {
	status, code, message := classifyFailure(errors.New("业务校验：primary key 不能为空"))
	if status == 409 || code == "CONFLICT" {
		t.Fatalf("business message misclassified: %d %s %q", status, code, message)
	}
	if message != "业务校验：primary key 不能为空" {
		t.Fatalf("business message lost: %q", message)
	}
	if status != 400 {
		t.Fatalf("business validation status = %d, want 400", status)
	}
}
