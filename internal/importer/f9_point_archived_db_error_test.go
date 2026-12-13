package importer

// 本文件补 F-09（测试缺口）：crossdomain.pointArchived 真实数据库错误传播。
//
// persistActionReferences 只用 errors.Is(err, sql.ErrNoRows) 表示"测点不存在"，
// 真实 DB 故障（points 表缺失/损坏列、库不可用）必须作为错误上抛，由提交路径
// 失败关闭：整批提交返回 500 INTERNAL_ERROR（回滚，不留下画面/版本/诊断），
// 逐画面提交把该画面标为 failed 并写 COMMIT_FAILED 诊断——绝不能被当成
// "测点不存在/已归档"的警告而静默提交成功。
//
// 测试用真实 SQLite（fixture 的内存库 + 真实 migrations/001_init.sql），通过
// 破坏 points 表构造真实查询错误（不是 ErrNoRows）：
//   - points 表被改名（表不存在）；
//   - points.archived 列被改名（列不存在）。
// 对照组：测点确实不存在 → 200 + ACTION_POINT_MISSING 警告；测点存在且未归档
// → 200 + action:history 版本绑定。两组对照证明失败注入点仅影响真实 DB 错误
// 分支，而不是把正常"missing"语义一起改坏。

import (
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"os"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"
	"mini-scada/internal/storage/staging"
)

const (
	// f9ActionPointID 是场景里 history 动作引用的测点 ID（32 位小写十六进制）。
	f9ActionPointID = "eeeeeeeeeeeeeeeeeeeeeeeeeeeeeeee"
	// f9ActionConnectionID 是控制组"存在测点"所需的连接 ID。
	f9ActionConnectionID = "cccccccccccccccccccccccccccccccc"
)

// f9ActionScene 返回只有一个 text 图元、其 history 动作引用 pointID 的可编辑
// 场景；无绑定/资源，确保提交只在 persistActionReferences 处查询 points。
func f9ActionScene(pointID string) []byte {
	return []byte(`{"schemaVersion":1,"canvas":{"width":100,"height":100},"mode":"editable","layers":[{"id":"main"}],"assets":[],"objects":[{"id":"obj-action","type":"text","layerId":"main","transform":[1,0,0,1,0,0],"geometry":{"width":80,"height":20,"text":"动作"},"style":{},"bindings":[],"actions":[{"type":"history","pointId":"` + pointID + `"}]}]}`)
}

// f9StageActionScene 用 f9ActionScene 替换指定暂存画面的内容，并同步
// import_screens.staging_key（提交前会校验文件摘要），让真实提交路径走到
// persistActionReferences / pointArchived。
func f9StageActionScene(t *testing.T, f perScreenFixture, screenID, pointID string) {
	t.Helper()
	root, err := staging.Root(f.dir)
	if err != nil {
		t.Fatalf("解析暂存根目录失败: %v", err)
	}
	path, err := staging.Path(root, f.batch, screenID)
	if err != nil {
		t.Fatalf("解析暂存文件路径失败: %v", err)
	}
	raw := f9ActionScene(pointID)
	if err = os.WriteFile(path, raw, 0o600); err != nil {
		t.Fatalf("写入动作场景失败: %v", err)
	}
	sum := sha256.Sum256(raw)
	if _, err = f.db.Exec(`UPDATE import_screens SET staging_key=? WHERE id=?`, hex.EncodeToString(sum[:]), screenID); err != nil {
		t.Fatalf("更新暂存摘要失败: %v", err)
	}
}

// f9CommitChoices 返回整批/逐画面提交共用的画面选择。
func f9CommitChoices(screenID, name, slug string) []gin.H {
	return []gin.H{{"id": screenID, "name": name, "slug": slug}}
}

// f9CommitBody 解析提交错误响应。
type f9CommitBody struct {
	Error struct {
		Code    string `json:"code"`
		Message string `json:"message"`
	} `json:"error"`
	Data struct {
		Screens []struct {
			ID      string `json:"id"`
			Status  string `json:"status"`
			Message string `json:"message"`
		} `json:"screens"`
		Committed int `json:"committed"`
		Failed    int `json:"failed"`
		Skipped   int `json:"skipped"`
	} `json:"data"`
}

// f9ActivePointsTable 统计 points 表存在时从它读到的行数；表不存在时返回 -1。
func f9PointsTableExists(t *testing.T, db *sql.DB) bool {
	t.Helper()
	var count int
	err := db.QueryRow(`SELECT count(*) FROM sqlite_master WHERE type='table' AND name='points'`).Scan(&count)
	if err != nil {
		t.Fatalf("查询 points 表存在性失败: %v", err)
	}
	return count == 1
}

// f9CorruptPointsTable 构造真实 DB 查询错误（非 sql.ErrNoRows）的两种方式。
var f9PointTableCorruptions = []struct {
	name    string
	corrupt func(t *testing.T, db *sql.DB)
}{
	{
		name: "points 表缺失",
		corrupt: func(t *testing.T, db *sql.DB) {
			t.Helper()
			if _, err := db.Exec(`ALTER TABLE points RENAME TO points_unavailable`); err != nil {
				t.Fatalf("改名 points 表失败: %v", err)
			}
			if f9PointsTableExists(t, db) {
				t.Fatal("points 表应已不存在")
			}
		},
	},
	{
		name: "points.archived 列缺失",
		corrupt: func(t *testing.T, db *sql.DB) {
			t.Helper()
			if _, err := db.Exec(`ALTER TABLE points RENAME COLUMN archived TO archived_hidden`); err != nil {
				t.Fatalf("改名 points.archived 列失败: %v", err)
			}
		},
	},
}

// TestCommitPointArchivedRealDBErrorFailsClosed 验证整批提交：pointArchived
// 查询遇到真实 DB 错误时返回 500 INTERNAL_ERROR 并整体回滚，不是静默成功，
// 也不把数据库故障伪装成 ACTION_POINT_MISSING/ACTION_POINT_ARCHIVED 警告。
func TestCommitPointArchivedRealDBErrorFailsClosed(t *testing.T) {
	for _, tc := range f9PointTableCorruptions {
		t.Run(tc.name, func(t *testing.T) {
			f := newPerScreenFixture(t)
			f9StageActionScene(t, f, f.screenA, f9ActionPointID)
			tc.corrupt(t, f.db)

			res := stagePost(f.r, "/api/v1/imports/"+f.batch+"/commit",
				gin.H{"expectedVersion": 1, "screens": f9CommitChoices(f.screenA, "动作画面", "action-screen")})
			if res.Code != 500 {
				t.Fatalf("真实 DB 错误应 500 失败关闭，实际 %d: %s", res.Code, res.Body)
			}
			var body f9CommitBody
			if err := json.Unmarshal(res.Body.Bytes(), &body); err != nil {
				t.Fatalf("解析错误响应失败: %v (%s)", err, res.Body)
			}
			if body.Error.Code != "INTERNAL_ERROR" {
				t.Fatalf("错误码 = %q，期望 INTERNAL_ERROR", body.Error.Code)
			}
			// 数据库/SQL 细节不得出现在响应中。
			bodyText := strings.ToLower(res.Body.String())
			for _, leak := range []string{"no such table", "no such column", "sql:", "sqlite", "points_unavailable", "archived_hidden"} {
				if strings.Contains(bodyText, leak) {
					t.Fatalf("响应泄露数据库细节 %q: %s", leak, res.Body)
				}
			}

			// 整批回滚：没有画面/版本/绑定，也没有伪造的警告诊断。
			var screens, versions, bindings, diagnostics int
			if err := f.db.QueryRow(`SELECT (SELECT count(*) FROM screens),(SELECT count(*) FROM screen_versions),(SELECT count(*) FROM version_bindings),(SELECT count(*) FROM import_diagnostics)`).Scan(&screens, &versions, &bindings, &diagnostics); err != nil {
				t.Fatalf("查询回滚结果失败: %v", err)
			}
			if screens != 0 || versions != 0 || bindings != 0 {
				t.Fatalf("500 失败路径应整体回滚，screens=%d versions=%d bindings=%d", screens, versions, bindings)
			}
			if diagnostics != 0 {
				t.Fatalf("真实 DB 错误不应被伪装成导入警告，diagnostics=%d", diagnostics)
			}
			var screenStatus, batchStatus string
			if err := f.db.QueryRow(`SELECT s.status,b.status FROM import_screens s JOIN import_files fi ON fi.id=s.file_id JOIN import_batches b ON b.id=fi.batch_id WHERE s.id=?`, f.screenA).Scan(&screenStatus, &batchStatus); err != nil {
				t.Fatalf("查询导入状态失败: %v", err)
			}
			if screenStatus != "staged" || batchStatus != "staged" {
				t.Fatalf("失败路径不应推进导入状态: screen=%q batch=%q", screenStatus, batchStatus)
			}
		})
	}
}

// TestPerScreenCommitPointArchivedRealDBErrorReportsFailure 验证逐画面提交的
// 部分成功契约：真实 DB 错误必须把该画面标为 failed 并写 COMMIT_FAILED 诊断，
// 不能报告 committed/skipped，也不能创建画面；错误消息不得泄露 SQL 细节。
func TestPerScreenCommitPointArchivedRealDBErrorReportsFailure(t *testing.T) {
	f := newPerScreenFixture(t)
	f9StageActionScene(t, f, f.screenA, f9ActionPointID)
	if _, err := f.db.Exec(`ALTER TABLE points RENAME TO points_unavailable`); err != nil {
		t.Fatalf("改名 points 表失败: %v", err)
	}

	res := stagePost(f.r, "/api/v1/imports/"+f.batch+"/commit/per-screen",
		gin.H{"expectedVersion": 1, "screens": f9CommitChoices(f.screenA, "动作画面", "action-screen")})
	if res.Code != 200 {
		t.Fatalf("逐画面提交按部分成功契约应 200，实际 %d: %s", res.Code, res.Body)
	}
	var body f9CommitBody
	if err := json.Unmarshal(res.Body.Bytes(), &body); err != nil {
		t.Fatalf("解析响应失败: %v (%s)", err, res.Body)
	}
	if body.Data.Committed != 0 || body.Data.Failed != 1 || body.Data.Skipped != 0 {
		t.Fatalf("计数 = committed %d / failed %d / skipped %d，期望 0/1/0",
			body.Data.Committed, body.Data.Failed, body.Data.Skipped)
	}
	if len(body.Data.Screens) != 1 || body.Data.Screens[0].Status != "failed" {
		t.Fatalf("逐画面结果应明确为 failed（不得静默成功）: %+v", body.Data.Screens)
	}
	// 错误消息来自 SafeFailureMessage：只允许固定通用文案，不泄露 DB 细节。
	for _, leak := range []string{"no such table", "sql:", "sqlite", "points_unavailable"} {
		if strings.Contains(strings.ToLower(body.Data.Screens[0].Message), leak) {
			t.Fatalf("逐画面错误消息泄露数据库细节 %q: %s", leak, body.Data.Screens[0].Message)
		}
	}

	var screens int
	var screenStatus string
	if err := f.db.QueryRow(`SELECT (SELECT count(*) FROM screens),(SELECT status FROM import_screens WHERE id=?)`, f.screenA).Scan(&screens, &screenStatus); err != nil {
		t.Fatalf("查询提交结果失败: %v", err)
	}
	if screens != 0 || screenStatus != "failed" {
		t.Fatalf("失败画面不应创建/标记成功：screens=%d status=%q", screens, screenStatus)
	}
	var diagnostics int
	var message string
	if err := f.db.QueryRow(`SELECT count(*),COALESCE(MAX(message),'') FROM import_diagnostics WHERE batch_id=? AND import_screen_id=? AND code='COMMIT_FAILED'`, f.batch, f.screenA).Scan(&diagnostics, &message); err != nil {
		t.Fatalf("查询 COMMIT_FAILED 诊断失败: %v", err)
	}
	if diagnostics != 1 {
		t.Fatalf("逐画面失败应写一条 COMMIT_FAILED 诊断，实际 %d", diagnostics)
	}
	for _, leak := range []string{"no such table", "sql:", "sqlite", "points_unavailable"} {
		if strings.Contains(strings.ToLower(message), leak) {
			t.Fatalf("COMMIT_FAILED 诊断泄露数据库细节 %q: %s", leak, message)
		}
	}
}

// TestCommitPointArchivedErrNoRowsIsWarningNotFailure 是对照组：测点行确实
// 不存在（pointArchived 返回 sql.ErrNoRows）时仍按原契约成功提交并记录
// ACTION_POINT_MISSING 警告，证明真实 DB 错误分支没有把"缺失测点"一起变成失败。
func TestCommitPointArchivedErrNoRowsIsWarningNotFailure(t *testing.T) {
	f := newPerScreenFixture(t)
	f9StageActionScene(t, f, f.screenA, f9ActionPointID)

	res := stagePost(f.r, "/api/v1/imports/"+f.batch+"/commit",
		gin.H{"expectedVersion": 1, "screens": f9CommitChoices(f.screenA, "动作画面", "action-screen")})
	if res.Code != 200 {
		t.Fatalf("测点不存在应按警告提交成功，实际 %d: %s", res.Code, res.Body)
	}
	var screens, bindings, diagnostics int
	if err := f.db.QueryRow(`SELECT (SELECT count(*) FROM screens),(SELECT count(*) FROM version_bindings),(SELECT count(*) FROM import_diagnostics WHERE batch_id=? AND code='ACTION_POINT_MISSING' AND severity='warning')`, f.batch).Scan(&screens, &bindings, &diagnostics); err != nil {
		t.Fatalf("查询提交结果失败: %v", err)
	}
	if screens != 1 {
		t.Fatalf("缺失测点警告不应阻止提交，screens=%d", screens)
	}
	if diagnostics != 1 {
		t.Fatalf("应记录一条 ACTION_POINT_MISSING 警告，实际 %d", diagnostics)
	}
	if bindings != 0 {
		t.Fatalf("缺失测点不应伪造版本绑定，version_bindings=%d", bindings)
	}
}

// TestCommitPointArchivedLivePointWritesBinding 是第二个对照组：pointArchived
// 查询成功（测点存在、未归档）时写入 action:history 版本绑定——证明注入的
// "真实 DB 错误"与查询成功的正常分支确实走了不同路径。
func TestCommitPointArchivedLivePointWritesBinding(t *testing.T) {
	f := newPerScreenFixture(t)
	f9StageActionScene(t, f, f.screenA, f9ActionPointID)
	if _, err := f.db.Exec(`INSERT INTO connections(id,name,protocol,options_json,created_ms,updated_ms) VALUES(?,?, 'simulator','{}',0,0)`, f9ActionConnectionID, "动作连接"); err != nil {
		t.Fatalf("插入连接失败: %v", err)
	}
	if _, err := f.db.Exec(`INSERT INTO points(id,connection_id,code,name,source_key,source_json,type,created_ms,updated_ms) VALUES(?,?,?,?,?, '{}','float64',0,0)`, f9ActionPointID, f9ActionConnectionID, "P_ACTION", "动作测点", "src"); err != nil {
		t.Fatalf("插入测点失败: %v", err)
	}

	res := stagePost(f.r, "/api/v1/imports/"+f.batch+"/commit",
		gin.H{"expectedVersion": 1, "screens": f9CommitChoices(f.screenA, "动作画面", "action-screen")})
	if res.Code != 200 {
		t.Fatalf("测点存在时提交应成功，实际 %d: %s", res.Code, res.Body)
	}
	var property, pointID string
	if err := f.db.QueryRow(`SELECT property,point_id FROM version_bindings WHERE point_id=?`, f9ActionPointID).Scan(&property, &pointID); err != nil {
		t.Fatalf("应写入 action:history 版本绑定: %v", err)
	}
	if property != "action:history" || pointID != f9ActionPointID {
		t.Fatalf("版本绑定 = %q/%q，期望 action:history/%q", property, pointID, f9ActionPointID)
	}
}
