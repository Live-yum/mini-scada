// Package transport is the HTTP transport and composition root for the Mini
// SCADA backend. It owns routing, authentication, CSRF, sessions, the audit
// middleware, the realtime/stream transports and the orchestration of the
// domain handlers over the wire contract provided by
// mini-scada/internal/transport/http.
//
// Domain rules and persistence live in the collector, scada, importer, audit,
// connectionlog and storage packages; this package only adapts them to HTTP and
// wires the server lifecycle (startup, background GC, shutdown). The
// internal/transport/http subpackage provides the generic response envelope and
// the handlers that are specific to a single domain endpoint.
package transport

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"database/sql"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"log/slog"
	"math"
	httpdriver "mini-scada/drivers/httpjson"
	mqttdriver "mini-scada/drivers/mqtt"
	opcdriver "mini-scada/drivers/opcua"
	"mini-scada/drivers/simulator"
	"mini-scada/internal/collector"
	"mini-scada/internal/historian"
	"mini-scada/internal/importer"
	"mini-scada/internal/mgp/render"
	"mini-scada/internal/scada"
	"mini-scada/internal/storage"
	"mini-scada/internal/transport/http"
	webassets "mini-scada/web"
	"net"
	"net/http"
	"net/url"
	"os"
	"os/signal"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"
	"unicode/utf8"

	"github.com/gin-gonic/gin"
	"golang.org/x/crypto/argon2"
)

type server struct {
	db        *sql.DB
	startedAt time.Time
	mu        sync.Mutex
	attempts  map[string][]time.Time
	// rateSweptAt 记录上一次限流表全局清扫时间；与 attempts 同受 mu 保护。
	rateSweptAt   time.Time
	values        map[string]gin.H
	streams       sync.Map
	lifecycleMu   sync.Mutex
	browseMu      sync.Mutex
	browseCancels map[string]*browseJob
	collector     *collector.Manager
	alarms        *alarmRuntime
	history       *historyRuntime
	assetGC       *assetGCState
	originalsGC   *originalsGCState
	// stateRecorder 是 connection_events 的唯一写入协程；关闭屏障先关闭采集器
	// （worker 停止时发出的终态状态事件仍可入队），再排空并 join recorder，最后
	// 关闭 history 与数据库。
	stateRecorder *connectionStateRecorder
	// backgroundWG 跟踪 GC 与 10s 采集周期 reconcile 协程；Run 在关闭屏障中
	// join，保证 db.Close 之前没有后台协程仍在访问数据库。
	backgroundWG sync.WaitGroup
	dataDir      string
	snapshotDB   func(context.Context, *sql.DB, string) error
	backupMu     sync.Mutex
	backups      map[string]*backupTask
}
type credentials struct {
	Username string `json:"username"`
	Password string `json:"password"`
}

func random(n int) string {
	b := make([]byte, n)
	if _, err := rand.Read(b); err != nil {
		panic(err)
	}
	return hex.EncodeToString(b)
}
func hash(s string) string { h := sha256.Sum256([]byte(s)); return hex.EncodeToString(h[:]) }
func password(s string) string {
	salt := make([]byte, 16)
	if _, err := rand.Read(salt); err != nil {
		panic(err)
	}
	h := argon2.IDKey([]byte(s), salt, 3, 64*1024, 2, 32)
	return base64.RawStdEncoding.EncodeToString(salt) + ":" + base64.RawStdEncoding.EncodeToString(h)
}
func verify(s, encoded string) bool {
	p := strings.Split(encoded, ":")
	if len(p) != 2 {
		return false
	}
	salt, e := base64.RawStdEncoding.DecodeString(p[0])
	if e != nil {
		return false
	}
	want, e := base64.RawStdEncoding.DecodeString(p[1])
	if e != nil || len(salt) != 16 || len(want) != 32 {
		return false
	}
	got := argon2.IDKey([]byte(s), salt, 3, 64*1024, 2, 32)
	return subtle.ConstantTimeCompare(got, want) == 1
}
func now() int64 { return time.Now().UTC().UnixMilli() }

// ok, fail and failFields are thin adapters over the transport package so the
// wire envelope lives in one place while the existing handler call sites stay
// unchanged.
func ok(c *gin.Context, v any) { transport.OK(c, v) }
func fail(c *gin.Context, status int, code, msg string) {
	transport.Fail(c, status, code, msg)
}

// failFields reports a validation error with per-field details as required by
// the API contract: details:[{field,reason}].
func failFields(c *gin.Context, status int, code, msg string, fields ...[2]string) {
	transport.FailFields(c, status, code, msg, fields...)
}

// collectorApplyFailed 表示配置已持久化、但采集器（或历史状态）应用失败。
// 兼容既有客户端：HTTP 状态码与文案保持不变；details 增加
// {field:"collector",reason:"sync_failed"}，客户端据此提示“重试应用”，
// 重试走 POST /system/collector/resync，只重应用不重写配置。
func collectorApplyFailed(c *gin.Context, msg string) {
	failFields(c, 500, "COLLECTOR_ERROR", msg, [2]string{"collector", "sync_failed"})
}
func (s *server) initialized() bool {
	var n int
	_ = s.db.QueryRow("SELECT count(*) FROM admin").Scan(&n)
	return n > 0
}
func sameOrigin(c *gin.Context) bool {
	origin := c.GetHeader("Origin")
	if origin == "" {
		return true
	}
	u, e := url.Parse(origin)
	return e == nil && u.Host == c.Request.Host && (u.Scheme == "http" || u.Scheme == "https")
}
func allowedHost(hostPort string) bool {
	host := hostPort
	if parsed, _, err := net.SplitHostPort(hostPort); err == nil {
		host = parsed
	} else if strings.HasPrefix(hostPort, "[") && strings.HasSuffix(hostPort, "]") {
		host = strings.Trim(hostPort, "[]")
	}
	if strings.EqualFold(host, "localhost") {
		return true
	}
	ip := net.ParseIP(host)
	return ip != nil && ip.IsLoopback()
}
func local(c *gin.Context) bool {
	host, _, e := net.SplitHostPort(c.Request.RemoteAddr)
	return e == nil && net.ParseIP(host) != nil && net.ParseIP(host).IsLoopback()
}
func remoteHost(c *gin.Context) string {
	host, _, err := net.SplitHostPort(c.Request.RemoteAddr)
	if err != nil {
		return "invalid"
	}
	return host
}

// 限流参数：保留原实现的 1 分钟窗口、每个 key 最多 5 次尝试语义，新增全局 key
// 上限与周期清扫，保证 attempts map 有界（429 文案仍由调用方给出）。
const (
	rateWindow      = time.Minute
	rateMaxAttempts = 5
	// rateMaxKeys 是 attempts map 的全局 key 上限；超限时按最旧记录淘汰。
	rateMaxKeys = 10000
	// rateSweepPeriod 是两次全局清扫的最小间隔；容量超限时也会立即清扫。
	rateSweepPeriod = time.Minute
	// rateLowWaterDivisor 决定淘汰后的低水位（maxKeys - maxKeys/10），
	// 避免刚回落到上限后每次新增 key 都触发一次清扫 + 排序。
	rateLowWaterDivisor = 10
)

// rateMaxAttemptsOverride 允许受控环境（如本地 e2e）通过
// MINISCADA_RATE_MAX_ATTEMPTS 放开每 key 每窗口的尝试上限；未设置或非法时
// 保持生产默认 5 次/分钟。
var rateMaxAttemptsOverride = sync.OnceValue(func() int {
	raw := strings.TrimSpace(os.Getenv("MINISCADA_RATE_MAX_ATTEMPTS"))
	if raw == "" {
		return rateMaxAttempts
	}
	n, err := strconv.Atoi(raw)
	if err != nil || n < 1 {
		return rateMaxAttempts
	}
	return n
})

// sweepRateAttempts 清扫 attempts map：先删除窗口外的尝试记录并删除已无记录的 key，
// 再在 key 数量仍超过 maxKeys 时按每个 key 的最新记录时间从旧到新淘汰到低水位。
// now/window 显式传入以便测试注入时间；返回删除的空 key 数与淘汰的 key 数。
func sweepRateAttempts(attempts map[string][]time.Time, now time.Time, window time.Duration, maxKeys int) (expired, evicted int) {
	for key, times := range attempts {
		kept := times[:0]
		for _, at := range times {
			if now.Sub(at) < window {
				kept = append(kept, at)
			}
		}
		if len(kept) == 0 {
			delete(attempts, key)
			expired++
			continue
		}
		attempts[key] = kept
	}
	if maxKeys <= 0 || len(attempts) <= maxKeys {
		return expired, 0
	}
	target := maxKeys - maxKeys/rateLowWaterDivisor
	if target < 1 {
		target = 1
	}
	type keyActivity struct {
		key    string
		latest time.Time
	}
	entries := make([]keyActivity, 0, len(attempts))
	for key, times := range attempts {
		entries = append(entries, keyActivity{key: key, latest: times[len(times)-1]})
	}
	sort.Slice(entries, func(i, j int) bool { return entries[i].latest.Before(entries[j].latest) })
	for _, entry := range entries {
		if len(attempts) <= target {
			break
		}
		delete(attempts, entry.key)
		evicted++
	}
	return expired, evicted
}

// allowRateAttempt 在给定时间点过滤 key 的窗口外记录后判断是否放行：未达上限则
// 记录本次尝试并返回 true，否则不记录并返回 false。调用方需保证串行访问。
func allowRateAttempt(attempts map[string][]time.Time, key string, now time.Time, window time.Duration, limit int) bool {
	a := attempts[key][:0]
	for _, at := range attempts[key] {
		if now.Sub(at) < window {
			a = append(a, at)
		}
	}
	if len(a) >= limit {
		attempts[key] = a
		return false
	}
	attempts[key] = append(a, now)
	return true
}

// rate 是限流器入口：按窗口/次数放行或拒绝，并保证 attempts map 有界。
func (s *server) rate(key string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.attempts == nil {
		s.attempts = make(map[string][]time.Time)
	}
	t := time.Now()
	// 周期清扫全局过期 key；容量超限时立即清扫，保证内存有界。
	if t.Sub(s.rateSweptAt) >= rateSweepPeriod || len(s.attempts) > rateMaxKeys {
		sweepRateAttempts(s.attempts, t, rateWindow, rateMaxKeys)
		s.rateSweptAt = t
	}
	return allowRateAttempt(s.attempts, key, t, rateWindow, rateMaxAttemptsOverride())
}
func (s *server) session(c *gin.Context) bool {
	token, e := c.Cookie("session")
	if e != nil {
		return false
	}
	var csrf string
	e = s.db.QueryRow("SELECT csrf_hash FROM sessions WHERE token_hash=? AND expires_ms>?", hash(token), now()).Scan(&csrf)
	if e != nil {
		return false
	}
	c.Set("csrfHash", csrf)
	c.Set("token", token)
	return true
}
func (s *server) auth(c *gin.Context) {
	if !s.session(c) {
		fail(c, 401, "UNAUTHORIZED", "请先登录")
		return
	}
	if c.Request.Method != "GET" && (hash(c.GetHeader("X-CSRF-Token")) != c.GetString("csrfHash") || !sameOrigin(c)) {
		fail(c, 403, "CSRF_ERROR", "请求来源或 CSRF 令牌无效")
		return
	}
	// Sessions are issued only to the singleton administrator.
	c.Set("publicationActor", "admin:1")
	c.Next()
}
func (s *server) setup(c *gin.Context) {
	if !local(c) || !sameOrigin(c) {
		fail(c, 403, "FORBIDDEN", "仅允许本机初始化")
		return
	}
	var v credentials
	if c.ShouldBindJSON(&v) != nil {
		failFields(c, 400, "VALIDATION_ERROR", "请求体无效", [2]string{"body", "invalid_json"})
		return
	}
	if len(v.Username) < 1 || len(v.Username) > 64 {
		failFields(c, 400, "VALIDATION_ERROR", "用户名必填且不超过 64 字节", [2]string{"username", "invalid"})
		return
	}
	if len(v.Password) < 12 || len(v.Password) > 256 {
		failFields(c, 400, "VALIDATION_ERROR", "密码长度应为 12 至 256 字节", [2]string{"password", "invalid"})
		return
	}
	_, e := s.db.Exec("INSERT INTO admin(id,username,password_hash,updated_ms) VALUES(1,?,?,?)", v.Username, password(v.Password), now())
	if e != nil {
		fail(c, 409, "CONFLICT", "管理员已初始化或保存失败")
		return
	}
	ok(c, gin.H{"initialized": true})
}
func (s *server) login(c *gin.Context) {
	if !sameOrigin(c) {
		fail(c, 403, "FORBIDDEN", "请求来源无效")
		return
	}
	var v credentials
	if c.ShouldBindJSON(&v) != nil {
		failFields(c, 400, "VALIDATION_ERROR", "请求无效", [2]string{"body", "invalid_json"})
		return
	}
	if len(v.Username) > 64 || len(v.Password) > 256 {
		failFields(c, 400, "VALIDATION_ERROR", "请求无效", [2]string{"username", "too_long"})
		return
	}
	if !s.rate("ip:"+remoteHost(c)) || !s.rate("account:"+strings.ToLower(v.Username)) {
		fail(c, 429, "RATE_LIMITED", "尝试次数过多，请稍后重试")
		return
	}
	var h string
	e := s.db.QueryRow("SELECT password_hash FROM admin WHERE username=?", v.Username).Scan(&h)
	if e != nil || !verify(v.Password, h) {
		fail(c, 401, "INVALID_CREDENTIALS", "用户名或密码错误")
		return
	}
	token := random(32)
	csrf := hash("mini-scada-csrf:" + token)
	_, e = s.db.Exec("INSERT INTO sessions(token_hash,csrf_hash,created_ms,expires_ms) VALUES(?,?,?,?)", hash(token), hash(csrf), now(), now()+int64((12*time.Hour)/time.Millisecond))
	if e != nil {
		fail(c, 500, "INTERNAL_ERROR", "会话创建失败")
		return
	}
	c.SetSameSite(http.SameSiteLaxMode)
	c.SetCookie("session", token, 43200, "/", "", c.Request.TLS != nil, true)
	ok(c, gin.H{"username": v.Username, "csrfToken": csrf})
}
func (s *server) routes() *gin.Engine {
	// Apply persisted ingest limits once at startup; later PATCHes update them for
	// subsequent requests without a restart.
	if s.db != nil {
		if doc, _, err := loadSystemSettings(context.Background(), s.db); err == nil {
			applyImportLimits(doc.ImportLimits)
		} else {
			applyImportLimits(nil)
		}
	} else {
		applyImportLimits(nil)
	}
	gin.SetMode(gin.ReleaseMode)
	r := gin.New()
	r.Use(gin.Recovery(), func(c *gin.Context) {
		c.Set("requestId", random(16))
		if !allowedHost(c.Request.Host) {
			fail(c, 403, "FORBIDDEN", "请求主机无效")
			return
		}
		c.Header("X-Content-Type-Options", "nosniff")
		c.Header("X-Frame-Options", "SAMEORIGIN")
		c.Next()
	})
	r.Use(jsonBodyLimit(8 << 20))
	api := r.Group("/api/v1")
	api.GET("/health/live", transport.Live)
	api.GET("/health/ready", transport.Ready(s.db,
		transport.Check{Name: "collector", Status: s.readinessCollector},
		transport.Check{Name: "historian", Status: s.readinessHistorian},
	))
	api.GET("/auth/me", func(c *gin.Context) {
		v := gin.H{"initialized": s.initialized(), "authenticated": s.session(c)}
		if v["authenticated"] == true {
			var name string
			_ = s.db.QueryRow("SELECT username FROM admin WHERE id=1").Scan(&name)
			v["username"] = name
		}
		ok(c, v)
	})
	api.POST("/auth/setup", s.setup)
	api.POST("/auth/login", s.login)
	a := api.Group("")
	a.Use(s.auth)
	a.Use(s.auditActions)
	s.registerAlarmAdmin(a)
	s.registerComponentTemplates(a)
	a.GET("/audit", transport.AuditList(s.db))
	a.POST("/audit/export", transport.AuditExport(s.db, auditExportSlot))
	a.GET("/logs", transport.ConnectionLogs(s.db))
	RegisterManagement(a, s)
	a.GET("/settings", s.systemSettings)
	a.PATCH("/settings", s.patchSettings)
	a.POST("/settings/test", s.testDependency)
	a.POST("/settings/certificate/inspect", s.inspectCertificate)
	// B13：配置已保存但采集器应用失败后，仅重应用既有配置，不重写数据库。
	a.POST("/system/collector/resync", s.resyncCollector)
	a.POST("/auth/logout", func(c *gin.Context) {
		tokenHash := hash(c.GetString("token"))
		if _, err := s.db.ExecContext(c.Request.Context(), "DELETE FROM sessions WHERE token_hash=?", tokenHash); err != nil {
			// Leave the browser session intact so the operator can retry.
			// Only terminate active streams and clear the cookie after deletion.
			fail(c, http.StatusInternalServerError, "INTERNAL_ERROR", "退出登录失败，请重试")
			return
		}
		s.closeStreams(tokenHash)
		c.SetCookie("session", "", -1, "/", "", c.Request.TLS != nil, true)
		ok(c, gin.H{})
	})
	a.POST("/auth/password", s.changePassword)
	a.GET("/auth/csrf", func(c *gin.Context) {
		// Derive a stable per-session token so opening another tab does not
		// invalidate existing tabs. The random session itself stays HttpOnly.
		csrf := hash("mini-scada-csrf:" + c.GetString("token"))
		_, e := s.db.Exec("UPDATE sessions SET csrf_hash=? WHERE token_hash=?", hash(csrf), hash(c.GetString("token")))
		if e != nil {
			fail(c, 500, "INTERNAL_ERROR", "无法更新令牌")
			return
		}
		ok(c, gin.H{"csrfToken": csrf})
	})
	a.GET("/overview", s.overview)
	scada.RegisterAdmin(a, s.db, s.closeRuntimeScreenStreams)
	importer.RegisterPreview(a)
	importer.RegisterStaged(a, s.db, os.Getenv("MINISCADA_DATA"))
	a.GET("/connections", s.connections)
	a.POST("/connections", s.createConnection)
	a.DELETE("/connections/:id", s.deleteConnection)
	a.POST("/connections/:id/start", s.startConnection)
	a.POST("/connections/:id/stop", s.stopConnection)
	a.GET("/project-images", s.projectImages)
	a.GET("/points", s.points)
	a.POST("/points/inspect", s.inspectBindingPoints)
	a.GET("/points/device-labels", s.deviceLabels)
	a.GET("/points/binding-devices", s.bindingDevices)
	a.GET("/points/template", s.pointTemplate)
	a.GET("/points/template.xlsx", s.pointTemplateXLSX)
	a.GET("/points/export", s.exportPoints)
	a.GET("/points/export.xlsx", s.exportPointsXLSX)
	a.POST("/point-imports/preview", s.previewPointImport)
	a.POST("/connection-imports/preview", s.previewConnectionImport)
	a.POST("/connection-imports/commit", s.commitConnectionImport)
	a.GET("/point-imports/:id", s.getPointImport)
	a.POST("/point-imports/:id/commit", s.commitPointImport)
	a.POST("/points", s.createPoint)
	a.DELETE("/points/:id", s.archivePoint)
	a.POST("/screens/:id/tokens", s.createViewToken)
	a.GET("/screens/:id/tokens", s.listViewTokens)
	a.DELETE("/screens/:id/tokens/:tokenId", s.revokeViewToken)
	a.POST("/values/latest", s.latest)
	a.GET("/value-stream", s.valueStream)
	historian.RegisterHistoryProvider(a, s.db, func() *historian.IoTDB {
		if s.history == nil {
			return nil
		}
		return s.history.activeStore()
	})
	historian.RegisterTrendGroups(a, s.db)
	dist, err := fs.Sub(webassets.Dist, "dist")
	if err != nil {
		panic(err)
	}
	assets, err := fs.Sub(dist, "assets")
	if err != nil {
		panic(err)
	}
	r.StaticFS("/assets", http.FS(assets))
	r.Match([]string{http.MethodGet, http.MethodHead}, "/fonts/noto-sans-sc.ttf", func(c *gin.Context) {
		c.Header("Content-Type", "font/ttf")
		c.Header("Cache-Control", "public, max-age=86400")
		http.ServeContent(c.Writer, c.Request, "noto-sans-sc.ttf", time.Time{}, render.EmbeddedFontReader())
	})
	indexHandler := func(c *gin.Context) {
		index, e := fs.ReadFile(dist, "index.html")
		if e != nil {
			fail(c, 500, "INTERNAL_ERROR", "前端不可用")
			return
		}
		c.Data(200, "text/html; charset=utf-8", index)
	}
	r.GET("/", indexHandler)
	r.GET("/view/:slug", func(c *gin.Context) {
		c.Header("Content-Security-Policy", frameAncestorsValue())
		indexHandler(c)
	})
	// Runtime routes accept an admin session or a scoped view cookie; they are
	// never mounted on the raw public router. The exchange route is the only one
	// that accepts the plaintext token.
	rt := api.Group("")
	rt.Use(s.frameAncestors)
	rt.POST("/runtime/:slug/exchange", s.exchangeViewToken)
	rt.POST("/runtime/:slug/renew", s.viewCookieAuth, s.renewViewSession)
	rtSecure := api.Group("")
	rtSecure.Use(s.frameAncestors)
	rtSecure.Use(s.viewAuth)
	scada.RegisterRuntimePublic(rtSecure, s.db)
	RegisterRuntime(rtSecure, s)
	rtSecure.GET("/runtime/:slug/stream", s.runtimeStream)
	return r
}
func (s *server) changePassword(c *gin.Context) {
	var v struct {
		OldPassword string `json:"oldPassword"`
		NewPassword string `json:"newPassword"`
	}
	if c.ShouldBindJSON(&v) != nil || len(v.NewPassword) < 12 || len(v.NewPassword) > 256 || len(v.OldPassword) > 256 {
		fail(c, 400, "VALIDATION_ERROR", "新密码长度应为 12 至 256 字节")
		return
	}
	if !s.rate("password:" + remoteHost(c)) {
		fail(c, 429, "RATE_LIMITED", "尝试次数过多，请稍后重试")
		return
	}
	var current string
	if s.db.QueryRow("SELECT password_hash FROM admin WHERE id=1").Scan(&current) != nil || !verify(v.OldPassword, current) {
		fail(c, 401, "INVALID_CREDENTIALS", "原密码错误")
		return
	}
	newHash := password(v.NewPassword)
	tx, e := s.db.Begin()
	if e != nil {
		fail(c, 500, "INTERNAL_ERROR", "修改密码失败")
		return
	}
	defer tx.Rollback()
	result, e := tx.Exec("UPDATE admin SET password_hash=?,updated_ms=? WHERE id=1 AND password_hash=?", newHash, now(), current)
	if e != nil {
		fail(c, 500, "INTERNAL_ERROR", "修改密码失败")
		return
	}
	n, _ := result.RowsAffected()
	if n != 1 {
		fail(c, 409, "CONFLICT", "密码已被修改，请重新登录")
		return
	}
	if _, e = tx.Exec("DELETE FROM sessions"); e != nil {
		fail(c, 500, "INTERNAL_ERROR", "修改密码失败")
		return
	}
	if e = tx.Commit(); e != nil {
		fail(c, 500, "INTERNAL_ERROR", "修改密码失败")
		return
	}
	s.closeStreams("")
	c.SetCookie("session", "", -1, "/", "", c.Request.TLS != nil, true)
	ok(c, gin.H{})
}
func (s *server) connections(c *gin.Context) {
	page, size, valid := pagination(c)
	if !valid {
		return
	}
	terms, supplied := c.GetQueryArray("q")
	if supplied && (len(terms) != 1 || len(terms[0]) > 120 || !utf8.ValidString(terms[0]) || strings.ContainsRune(terms[0], '\x00')) {
		fail(c, 400, "VALIDATION_ERROR", "连接搜索条件无效")
		return
	}
	term := ""
	if supplied {
		term = strings.TrimSpace(terms[0])
	}
	where, args := "1=1", []any{}
	if term != "" {
		// instr treats %, _ and SQL punctuation literally; parameters never
		// become part of the SQL expression. SQLite lower folds ASCII letters.
		where = "(instr(lower(name),lower(?))>0 OR instr(lower(group_name),lower(?))>0 OR instr(lower(description),lower(?))>0)"
		args = append(args, term, term, term)
	}
	var total int
	if e := s.db.QueryRow("SELECT count(*) FROM connections WHERE "+where, args...).Scan(&total); e != nil {
		fail(c, 500, "INTERNAL_ERROR", "读取连接失败")
		return
	}
	args = append(args, size, (page-1)*size)
	rows, e := s.db.Query("SELECT id,name,group_name,protocol,enabled,description,version FROM connections WHERE "+where+" ORDER BY created_ms DESC LIMIT ? OFFSET ?", args...)
	if e != nil {
		fail(c, 500, "INTERNAL_ERROR", "读取连接失败")
		return
	}
	defer rows.Close()
	states := map[string]string{}
	if s.collector != nil {
		states = s.collector.States()
	}
	items := []gin.H{}
	for rows.Next() {
		var id, name, group, protocol, description string
		var enabled, version int
		if rows.Scan(&id, &name, &group, &protocol, &enabled, &description, &version) != nil {
			fail(c, 500, "INTERNAL_ERROR", "读取连接失败")
			return
		}
		state, ok := states[id]
		if !ok {
			if enabled == 1 {
				state = "connecting"
			} else {
				state = "disabled"
			}
		}
		items = append(items, gin.H{"id": id, "name": name, "groupName": group, "protocol": protocol, "enabled": enabled == 1, "state": state, "description": description, "version": version})
	}
	if rows.Err() != nil {
		fail(c, 500, "INTERNAL_ERROR", "读取连接失败")
		return
	}
	ok(c, gin.H{"items": items, "total": total, "page": page, "pageSize": size})
}
func pagination(c *gin.Context) (int, int, bool) {
	return paginationWith(c, 20)
}

// paginationWith 解析 page/pageSize；默认每页条数由调用方决定（普通列表 20，
// 设备标签聚合 50），pageSize 上限统一为 200，非法值返回 400 且不读取后续参数。
func paginationWith(c *gin.Context, defaultSize int) (int, int, bool) {
	p, sz := 1, defaultSize
	var e error
	if c.Query("page") != "" {
		p, e = strconv.Atoi(c.Query("page"))
		if e != nil || p < 1 || p > 1000000 {
			failFields(c, 400, "VALIDATION_ERROR", "页码无效", [2]string{"page", "invalid"})
			return 0, 0, false
		}
	}
	if c.Query("pageSize") != "" {
		sz, e = strconv.Atoi(c.Query("pageSize"))
		if e != nil || sz < 1 || sz > 200 {
			failFields(c, 400, "VALIDATION_ERROR", "每页数量无效", [2]string{"pageSize", "invalid"})
			return 0, 0, false
		}
	}
	return p, sz, true
}
func (s *server) createConnection(c *gin.Context) {
	var v struct {
		Credentials *opcIdentity    `json:"credentials"`
		Name        string          `json:"name"`
		GroupName   string          `json:"groupName"`
		Protocol    string          `json:"protocol"`
		Description string          `json:"description"`
		Options     json.RawMessage `json:"options"`
	}
	if c.ShouldBindJSON(&v) != nil {
		failFields(c, 400, "VALIDATION_ERROR", "请求体无效", [2]string{"body", "invalid_json"})
		return
	}
	if strings.TrimSpace(v.Name) == "" || len(v.Name) > 120 {
		failFields(c, 400, "VALIDATION_ERROR", "名称无效", [2]string{"name", "invalid"})
		return
	}
	group := strings.TrimSpace(v.GroupName)
	if len(group) > 120 || !utf8.ValidString(group) || strings.ContainsRune(group, '\x00') {
		failFields(c, 400, "VALIDATION_ERROR", "分组名称无效", [2]string{"groupName", "invalid"})
		return
	}
	if v.Protocol != "simulator" && v.Protocol != "modbus_tcp" && v.Protocol != "modbus_rtu" && v.Protocol != "opcua" && v.Protocol != "mqtt" && v.Protocol != "http" {
		failFields(c, 400, "VALIDATION_ERROR", "协议无效", [2]string{"protocol", "unsupported"})
		return
	}
	id := random(16)
	options := "{}"
	var secretBlob []byte
	if v.Protocol == "modbus_rtu" {
		var err error
		options, err = canonicalOptions("modbus_rtu", v.Options)
		if err != nil {
			fail(c, 400, "VALIDATION_ERROR", "串口参数无效")
			return
		}
	}
	if v.Protocol == "http" {
		var input httpdriver.Options
		if e := decodeStrict(v.Options, &input); e != nil {
			fail(c, 400, "VALIDATION_ERROR", "HTTP 配置无效或包含不支持的字段")
			return
		}
		stored, sealed, _, e := s.applyHTTPOptions(c.Request.Context(), id, false, input)
		if e != nil {
			if !httpFail(c, e) {
				fail(c, 500, "INTERNAL_ERROR", "保存 HTTP 配置失败")
			}
			return
		}
		options, secretBlob = stored, sealed
	}
	if v.Protocol == "modbus_tcp" {
		var o struct {
			Host      string `json:"host"`
			Port      int    `json:"port"`
			TimeoutMS int    `json:"timeoutMs"`
		}
		if json.Unmarshal(v.Options, &o) != nil || strings.TrimSpace(o.Host) == "" || len(o.Host) > 253 || o.Port < 1 || o.Port > 65535 || o.TimeoutMS < 1 || o.TimeoutMS > 30000 {
			fail(c, 400, "VALIDATION_ERROR", "Modbus 主机、端口或超时无效")
			return
		}
		b, _ := json.Marshal(o)
		options = string(b)
	}
	if v.Protocol == "opcua" {
		var o opcdriver.Options
		if decodeStrict(v.Options, &o) != nil || opcdriver.ValidateOptions(o) != nil {
			fail(c, 400, "VALIDATION_ERROR", "请检查 OPC UA 地址、超时、安全策略、证书或非加密登录确认")
			return
		}
		if v.Credentials != nil {
			var ok bool
			secretBlob, ok = sealOPCIdentity(c, id, o, *v.Credentials)
			if !ok {
				return
			}
		} else if o.AuthMode == "username" || o.AuthMode == "certificate" {
			fail(c, 400, "VALIDATION_ERROR", "缺少 OPC UA 登录凭据")
			return
		}
		b, _ := json.Marshal(o)
		options = string(b)
	}
	if v.Protocol == "mqtt" {
		stored, e := canonicalMQTTOptions(v.Options, id)
		if e != nil {
			fail(c, 400, "VALIDATION_ERROR", "MQTT 地址、QoS、clientId、keepalive 或超时无效；明文连接须显式允许")
			return
		}
		var identity mqttdriver.Options
		if json.Unmarshal([]byte(stored), &identity) == nil {
			if e := checkMQTTClientIDConflict(c.Request.Context(), s.db, identity.Broker, identity.ClientID, ""); e != nil {
				fail(c, 409, "CONFLICT", e.Error())
				return
			}
		}
		options = stored
	}
	_, e := s.db.Exec("INSERT INTO connections(id,name,group_name,protocol,description,options_json,secret_blob,created_ms,updated_ms) VALUES(?,?,?,?,?,?,?,?,?)", id, v.Name, group, v.Protocol, v.Description, options, secretBlob, now(), now())
	if e != nil {
		fail(c, 409, "CONFLICT", "连接名称重复或保存失败")
		return
	}
	ok(c, gin.H{"id": id, "enabled": false, "hasSecret": len(secretBlob) > 0})
}
func (s *server) points(c *gin.Context) {
	page, size, valid := pagination(c)
	if !valid {
		return
	}
	terms, supplied := c.GetQueryArray("q")
	if supplied && (len(terms) != 1 || len(terms[0]) > 120 || !utf8.ValidString(terms[0]) || strings.ContainsRune(terms[0], '\x00')) {
		fail(c, 400, "VALIDATION_ERROR", "测点搜索条件无效")
		return
	}
	term := ""
	if supplied {
		term = strings.TrimSpace(terms[0])
	}
	archived, hasArchived := c.GetQueryArray("includeArchived")
	if hasArchived && (len(archived) != 1 || (archived[0] != "0" && archived[0] != "1")) {
		fail(c, 400, "VALIDATION_ERROR", "归档筛选条件无效")
		return
	}
	where := "archived=0"
	if hasArchived && archived[0] == "1" {
		where = "1=1"
	}
	args := []any{}
	if connFilter, ok := c.GetQuery("connectionId"); ok {
		if !runtimeIDPattern.MatchString(connFilter) {
			failFields(c, 400, "VALIDATION_ERROR", "connectionId 无效", [2]string{"connectionId", "invalid"})
			return
		}
		where += " AND connection_id=?"
		args = append(args, connFilter)
	}
	if typeFilter, ok := c.GetQuery("type"); ok {
		if typeFilter != "bool" && typeFilter != "int32" && typeFilter != "int64" && typeFilter != "float32" && typeFilter != "float64" && typeFilter != "text" {
			failFields(c, 400, "VALIDATION_ERROR", "type 无效", [2]string{"type", "invalid"})
			return
		}
		where += " AND type=?"
		args = append(args, typeFilter)
	}
	if enabledFilter, ok := c.GetQuery("enabled"); ok {
		if enabledFilter != "0" && enabledFilter != "1" {
			failFields(c, 400, "VALIDATION_ERROR", "enabled 无效", [2]string{"enabled", "invalid"})
			return
		}
		where += " AND enabled=?"
		args = append(args, enabledFilter)
	}
	// deviceLabel 为精确匹配（区分大小写），空串表示只匹配未设置设备标签的测点；
	// 重复参数按无效处理，与 q 的校验方式一致，值始终走 SQL 占位符。
	if labels, ok := c.GetQueryArray("deviceLabel"); ok {
		if len(labels) != 1 || !validDeviceLabelText(labels[0]) {
			failFields(c, 400, "VALIDATION_ERROR", "deviceLabel 无效", [2]string{"deviceLabel", "invalid"})
			return
		}
		where += " AND device_label=?"
		args = append(args, labels[0])
	}
	if term != "" {
		// instr treats %, _ and SQL punctuation literally; parameters never
		// become part of the SQL expression. SQLite lower folds ASCII letters.
		where += " AND (instr(lower(code),lower(?))>0 OR instr(lower(name),lower(?))>0 OR EXISTS (SELECT 1 FROM point_aliases pa WHERE pa.point_id=points.id AND instr(lower(pa.alias),lower(?))>0))"
		args = append(args, term, term, term)
	}
	var total int
	if e := s.db.QueryRow("SELECT count(*) FROM points WHERE "+where, args...).Scan(&total); e != nil {
		fail(c, 500, "INTERNAL_ERROR", "读取测点失败")
		return
	}
	args = append(args, size, (page-1)*size)
	order := "created_ms DESC,id ASC"
	if c.Query("order") == "code" {
		order = "code COLLATE NOCASE,id ASC"
	}
	rows, e := s.db.Query("SELECT id,connection_id,code,name,device_label,type,unit,enabled,version,archived FROM points WHERE "+where+" ORDER BY "+order+" LIMIT ? OFFSET ?", args...)
	if e != nil {
		fail(c, 500, "INTERNAL_ERROR", "读取测点失败")
		return
	}
	defer rows.Close()
	items := []gin.H{}
	for rows.Next() {
		var id, conn, code, name, label, typ, unit string
		var enabled, archived bool
		var version int
		if rows.Scan(&id, &conn, &code, &name, &label, &typ, &unit, &enabled, &version, &archived) != nil {
			fail(c, 500, "INTERNAL_ERROR", "读取测点失败")
			return
		}
		items = append(items, gin.H{"id": id, "connectionId": conn, "code": code, "name": name, "deviceLabel": label, "type": typ, "unit": unit, "enabled": enabled, "version": version, "archived": archived})
	}
	if rows.Err() != nil {
		fail(c, 500, "INTERNAL_ERROR", "读取测点失败")
		return
	}
	ok(c, gin.H{"items": items, "total": total, "page": page, "pageSize": size})
}
func (s *server) createPoint(c *gin.Context) {
	var v struct {
		ConnectionID string          `json:"connectionId"`
		Code         string          `json:"code"`
		Name         string          `json:"name"`
		DeviceLabel  string          `json:"deviceLabel"`
		Description  string          `json:"description"`
		Unit         string          `json:"unit"`
		Value        float64         `json:"value"`
		Source       json.RawMessage `json:"source"`
		Type         string          `json:"type"`
		Precision    int             `json:"precision"`
		ScanMS       int             `json:"scanMs"`
		HistoryMode  string          `json:"historyMode"`
		HistoryMS    int             `json:"historyMs"`
		Deadband     float64         `json:"deadband"`
		Invert       bool            `json:"invert"`
		Scale        string          `json:"scale"`
		Offset       string          `json:"offset"`
		Limits       json.RawMessage `json:"limits"`
		Aliases      []string        `json:"aliases"`
	}
	if c.ShouldBindJSON(&v) != nil {
		failFields(c, 400, "VALIDATION_ERROR", "请求体无效", [2]string{"body", "invalid_json"})
		return
	}
	if strings.TrimSpace(v.Code) == "" || len(v.Code) > 120 {
		failFields(c, 400, "VALIDATION_ERROR", "测点参数无效", [2]string{"code", "invalid"})
		return
	}
	if strings.TrimSpace(v.Name) == "" || len(v.Name) > 120 {
		failFields(c, 400, "VALIDATION_ERROR", "测点参数无效", [2]string{"name", "invalid"})
		return
	}
	if math.IsInf(v.Value, 0) || math.IsNaN(v.Value) {
		failFields(c, 400, "VALIDATION_ERROR", "测点参数无效", [2]string{"value", "not_finite"})
		return
	}
	var protocol string
	if s.db.QueryRow("SELECT protocol FROM connections WHERE id=?", v.ConnectionID).Scan(&protocol) != nil || (protocol != "simulator" && protocol != "modbus_tcp" && protocol != "modbus_rtu" && protocol != "opcua" && protocol != "mqtt" && protocol != "http") {
		fail(c, 400, "VALIDATION_ERROR", "请选择有效连接")
		return
	}
	source, _ := json.Marshal(map[string]any{"kind": "constant", "value": v.Value})
	typ, sourceKey, scan := "float64", v.Code, 1000
	if protocol == "simulator" && v.Type != "" {
		canonical, _, err := canonicalSource("simulator", v.Type, v.Source)
		if err != nil || v.ScanMS < 100 || v.ScanMS > 3600000 {
			fail(c, 400, "VALIDATION_ERROR", "仿真参数或采样周期无效")
			return
		}
		source = []byte(canonical)
		typ = v.Type
		scan = v.ScanMS
	}
	if protocol == "modbus_tcp" || protocol == "modbus_rtu" {
		var p struct {
			Unit    int    `json:"unit"`
			Area    string `json:"area"`
			Address int    `json:"address"`
			Type    string `json:"type"`
			Order   string `json:"order"`
		}
		if json.Unmarshal(v.Source, &p) != nil || p.Unit < 1 || p.Unit > 247 || p.Address < 0 || p.Address > 65535 || v.ScanMS < 100 || v.ScanMS > 3600000 {
			fail(c, 400, "VALIDATION_ERROR", "Modbus 点地址、站号或采样周期无效")
			return
		}
		switch p.Type {
		case "bool":
			typ = "bool"
		case "int16", "uint16", "int32":
			typ = "int32"
		case "uint32", "int64":
			typ = "int64"
		case "float32":
			typ = "float32"
		case "float64":
			typ = "float64"
		default:
			fail(c, 400, "VALIDATION_ERROR", "不支持的类型")
			return
		}
		if (p.Area == "coil" || p.Area == "discrete") && p.Type != "bool" || (p.Area != "coil" && p.Area != "discrete" && p.Area != "holding" && p.Area != "input") || ((p.Area == "holding" || p.Area == "input") && p.Type == "bool") {
			fail(c, 400, "VALIDATION_ERROR", "寄存器区与类型不匹配")
			return
		}
		if (p.Type == "int16" || p.Type == "uint16") && p.Order != "AB" && p.Order != "BA" || (p.Type == "int32" || p.Type == "uint32" || p.Type == "float32") && p.Order != "ABCD" && p.Order != "BADC" && p.Order != "CDAB" && p.Order != "DCBA" || (p.Type == "int64" || p.Type == "float64") && p.Order != "ABCD" {
			fail(c, 400, "VALIDATION_ERROR", "字节序无效")
			return
		}
		width := 1
		if p.Type == "int32" || p.Type == "uint32" || p.Type == "float32" {
			width = 2
		}
		if p.Type == "int64" || p.Type == "float64" {
			width = 4
		}
		if p.Address+width > 65536 {
			fail(c, 400, "VALIDATION_ERROR", "寄存器地址越界")
			return
		}
		source, _ = json.Marshal(p)
		sourceKey = fmt.Sprintf("%d/%s/%d/%s/%s", p.Unit, p.Area, p.Address, p.Type, p.Order)
		scan = v.ScanMS
	}
	if protocol == "opcua" {
		var p opcdriver.Source
		if json.Unmarshal(v.Source, &p) != nil || opcdriver.ValidateSource(p) != nil || v.ScanMS < 100 || v.ScanMS > 3600000 {
			fail(c, 400, "VALIDATION_ERROR", "OPC UA 命名空间、节点标识或采样周期无效")
			return
		}
		switch v.Type {
		case "bool", "int32", "int64", "float32", "float64", "text":
		default:
			fail(c, 400, "VALIDATION_ERROR", "OPC UA 标量类型无效")
			return
		}
		typ, scan = v.Type, v.ScanMS
		source, _ = json.Marshal(p)
		sourceKey = string(source)
	}
	if protocol == "mqtt" {
		var p mqttdriver.Source
		decoder := json.NewDecoder(bytes.NewReader(v.Source))
		decoder.DisallowUnknownFields()
		if decoder.Decode(&p) != nil || mqttdriver.ValidateSource(p) != nil {
			fail(c, 400, "VALIDATION_ERROR", "MQTT topic 或 JSON 字段路径无效")
			return
		}
		switch v.Type {
		case "bool", "int32", "int64", "float32", "float64", "text":
		default:
			fail(c, 400, "VALIDATION_ERROR", "MQTT 标量类型无效")
			return
		}
		// A connection holds at most its configured point ceiling. Wildcard
		// subscriptions never auto-create points, so this is the operator's
		// only way to grow the set and must be bounded. This pre-check gives a
		// fast rejection; it is re-checked inside the insert transaction below
		// because a concurrent create can pass it too.
		var optionsRaw string
		var used int
		if e := s.db.QueryRow("SELECT options_json FROM connections WHERE id=?", v.ConnectionID).Scan(&optionsRaw); e != nil || s.db.QueryRow("SELECT count(*) FROM points WHERE connection_id=? AND archived=0", v.ConnectionID).Scan(&used) != nil {
			fail(c, 500, "INTERNAL_ERROR", "读取连接配置失败")
			return
		}
		var options mqttdriver.Options
		if json.Unmarshal([]byte(optionsRaw), &options) != nil {
			fail(c, 500, "INTERNAL_ERROR", "连接配置无效")
			return
		}
		if limit := options.PointLimit(); used >= limit {
			failFields(c, 409, "POINT_LIMIT", "该 MQTT 连接已达到测点上限", [2]string{"connectionId", "point_limit"}, [2]string{"limit", fmt.Sprint(limit)})
			return
		}
		typ = v.Type
		source, _ = json.Marshal(p)
		sourceKey = string(source)
	}
	if protocol == "http" {
		if v.ScanMS < 100 || v.ScanMS > 3600000 {
			fail(c, 400, "VALIDATION_ERROR", "HTTP 采样周期无效")
			return
		}
		switch v.Type {
		case "bool", "int32", "int64", "float32", "float64", "text":
		default:
			fail(c, 400, "VALIDATION_ERROR", "HTTP 标量类型无效")
			return
		}
		canonical, key, e := canonicalSource("http", v.Type, v.Source)
		if e != nil {
			fail(c, 400, "VALIDATION_ERROR", "HTTP JSON 路径无效")
			return
		}
		source = []byte(canonical)
		sourceKey = key
		typ = v.Type
		scan = v.ScanMS
	}
	if v.HistoryMode == "" {
		v.HistoryMode = "interval"
	}
	if v.HistoryMS == 0 {
		v.HistoryMS = 10000
	}
	if (v.HistoryMode != "off" && v.HistoryMode != "interval" && v.HistoryMode != "all" && v.HistoryMode != "change") || v.HistoryMS < 100 || v.HistoryMS > 86400000 {
		fail(c, 400, "VALIDATION_ERROR", "历史策略无效")
		return
	}
	if v.Scale == "" {
		v.Scale = "1"
	}
	if v.Offset == "" {
		v.Offset = "0"
	}
	if v.Limits == nil {
		v.Limits = json.RawMessage(`{}`)
	}
	if len(v.DeviceLabel) > 120 || len(v.Description) > 2048 || len(v.Unit) > 64 || v.Precision < 0 || v.Precision > 12 || math.IsNaN(v.Deadband) || math.IsInf(v.Deadband, 0) || v.Deadband < 0 {
		failFields(c, 400, "VALIDATION_ERROR", "测点字段无效", [2]string{"precision", "invalid"})
		return
	}
	if !collector.ValidConversionNumber(v.Scale) || !collector.ValidConversionNumber(v.Offset) {
		failFields(c, 400, "VALIDATION_ERROR", "比例或偏移必须是十进制数", [2]string{"scale", "invalid"})
		return
	}
	if !collector.ValidLimitsJSON(string(v.Limits)) {
		failFields(c, 400, "VALIDATION_ERROR", "限值无效", [2]string{"limits", "invalid"})
		return
	}
	if v.Invert && typ != "bool" {
		failFields(c, 400, "VALIDATION_ERROR", "仅布尔点支持取反", [2]string{"invert", "requires_bool"})
		return
	}
	aliases, e := cleanPointAliases(v.Aliases, false)
	if e != nil {
		fail(c, 400, "VALIDATION_ERROR", "别名无效或重复")
		return
	}
	id := random(16)
	tx, e := s.db.BeginTx(c.Request.Context(), nil)
	if e != nil {
		fail(c, 500, "INTERNAL_ERROR", "保存失败")
		return
	}
	defer tx.Rollback()
	if _, e = tx.ExecContext(c.Request.Context(), "INSERT INTO points(id,connection_id,code,name,device_label,description,source_key,source_json,type,unit,precision,scan_ms,history_mode,history_ms,deadband,scale,offset,invert,limits_json,created_ms,updated_ms) VALUES(?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?)", id, v.ConnectionID, v.Code, v.Name, v.DeviceLabel, v.Description, sourceKey, string(source), typ, v.Unit, v.Precision, scan, v.HistoryMode, v.HistoryMS, v.Deadband, v.Scale, v.Offset, v.Invert, string(v.Limits), now(), now()); e != nil {
		fail(c, 409, "CONFLICT", "测点代码或源地址重复，或保存失败")
		return
	}
	if protocol == "mqtt" {
		// Authoritative point-ceiling check. The pre-check above reads outside
		// this transaction, so two concurrent creates could both pass it and
		// overfill the connection. Re-reading the used count after the INSERT
		// has taken the write lock makes the check and the insert atomic per
		// connection: the loser of the race rolls back and reports 409 instead
		// of leaving an over-limit worker that the collector must reject.
		var optionsRaw string
		if e = tx.QueryRowContext(c.Request.Context(), "SELECT options_json FROM connections WHERE id=?", v.ConnectionID).Scan(&optionsRaw); e != nil {
			fail(c, 500, "INTERNAL_ERROR", "读取连接配置失败")
			return
		}
		var options mqttdriver.Options
		if json.Unmarshal([]byte(optionsRaw), &options) != nil {
			fail(c, 500, "INTERNAL_ERROR", "连接配置无效")
			return
		}
		var used int
		if e = tx.QueryRowContext(c.Request.Context(), "SELECT count(*) FROM points WHERE connection_id=? AND archived=0", v.ConnectionID).Scan(&used); e != nil {
			fail(c, 500, "INTERNAL_ERROR", "读取测点数量失败")
			return
		}
		if limit := options.PointLimit(); used > limit {
			failFields(c, 409, "POINT_LIMIT", "该 MQTT 连接已达到测点上限", [2]string{"connectionId", "point_limit"}, [2]string{"limit", fmt.Sprint(limit)}, [2]string{"used", fmt.Sprint(used)})
			return
		}
	}
	for _, alias := range aliases {
		if _, e = tx.ExecContext(c.Request.Context(), "INSERT INTO point_aliases(point_id,alias,normalized) VALUES(?,?,?)", id, alias, strings.ToLower(alias)); e != nil {
			fail(c, 400, "VALIDATION_ERROR", "别名无效或重复")
			return
		}
	}
	if e = tx.Commit(); e != nil {
		fail(c, 409, "CONFLICT", "测点代码或源地址重复，或保存失败")
		return
	}
	if s.collector != nil {
		if e = s.syncCollector(); e != nil {
			collectorApplyFailed(c, "测点已保存，但采集器同步失败")
			return
		}
	}
	ok(c, gin.H{"id": id})
}
func (s *server) setConnection(c *gin.Context, enabled bool) {
	s.lifecycleMu.Lock()
	defer s.lifecycleMu.Unlock()
	n := 0
	if enabled {
		n = 1
	}
	result, e := s.db.Exec("UPDATE connections SET enabled=?,version=version+1,updated_ms=? WHERE id=? AND protocol IN ('simulator','modbus_tcp','modbus_rtu','opcua','mqtt','http')", n, now(), c.Param("id"))
	if e != nil {
		fail(c, 500, "INTERNAL_ERROR", "更新连接失败")
		return
	}
	count, _ := result.RowsAffected()
	if count != 1 {
		fail(c, 404, "NOT_FOUND", "连接不存在")
		return
	}
	s.collect()
	s.captureHistoryTransition()
	if s.collector != nil {
		if e = s.syncCollector(); e != nil {
			collectorApplyFailed(c, "连接状态已更新，但采集器同步失败")
			return
		}
	}
	ok(c, gin.H{"enabled": enabled})
}
func (s *server) startConnection(c *gin.Context) { s.setConnection(c, true) }
func (s *server) stopConnection(c *gin.Context)  { s.setConnection(c, false) }

// resyncCollector 重新应用已保存的配置到采集器。它只读配置表并调用
// collector.Sync，不写入任何配置、不改变版本号，因此可与“保存失败后的重试”配合
// 而不会撞版本冲突。与配置写接口共用 lifecycleMu，避免重应用与并发保存交错。
func (s *server) resyncCollector(c *gin.Context) {
	if s.collector == nil {
		fail(c, 503, "UNAVAILABLE", "采集器不可用")
		return
	}
	s.lifecycleMu.Lock()
	defer s.lifecycleMu.Unlock()
	if e := s.syncCollector(); e != nil {
		collectorApplyFailed(c, "采集器同步失败")
		return
	}
	ok(c, gin.H{"applied": true})
}
func (s *server) collect() {
	// A live collector owns simulator scheduling. The fallback below is kept
	// for embedded callers that do not start a collector manager. A failed round
	// must never leave old readings looking fresh: every affected value becomes
	// an explicit stale/null sample carrying its last good timestamp.
	if s.collector != nil {
		return
	}
	readAt := time.Now().UTC()
	rows, e := s.db.Query("SELECT p.id,p.source_json,p.type FROM points p JOIN connections c ON c.id=p.connection_id WHERE p.enabled=1 AND p.archived=0 AND c.enabled=1 AND c.protocol='simulator'")
	if e != nil {
		s.markCollectedValuesStale()
		return
	}
	defer rows.Close()
	// Copy the previous snapshot under the lock: stale projections need the last
	// good sample while the collection round is running.
	s.mu.Lock()
	previous := make(map[string]gin.H, len(s.values))
	for id, sample := range s.values {
		previous[id] = sample
	}
	s.mu.Unlock()
	values := make(map[string]gin.H, len(previous))
	failed := false
	for rows.Next() {
		var id, source, typ string
		if rows.Scan(&id, &source, &typ) != nil {
			failed = true
			break
		}
		cfg, err := simulator.Parse([]byte(source), typ)
		if err != nil {
			// One invalid/unsupported source degrades only its own point; the
			// value is cleared and the last good time is kept for the UI.
			if sample, ok := staleSample(id, previous[id]); ok {
				values[id] = sample
			}
			continue
		}
		v, err := cfg.Read(readAt)
		if err != nil {
			if sample, ok := staleSample(id, previous[id]); ok {
				values[id] = sample
			}
			continue
		}
		// Successful samples always use the simulator's real quality/source/time
		// (never a hard-coded quality).
		sample := gin.H{"pointId": id, "value": v.Value, "quality": v.Quality, "source": v.Source, "receivedTime": v.ReceivedTime.Format(time.RFC3339Nano)}
		if v.Quality == "good" {
			sample["lastGoodTime"] = v.ReceivedTime.Format(time.RFC3339Nano)
		}
		values[id] = sample
	}
	if failed || rows.Err() != nil {
		// A partially applied round could present mixed freshness; keep the last
		// good context but mark every known value stale instead.
		s.markCollectedValuesStale()
		return
	}
	s.mu.Lock()
	s.values = values
	s.mu.Unlock()
}

// markCollectedValuesStale projects every cached fallback sample as stale/null
// without dropping the last good timestamp. It is used when a whole collection
// round fails and no trustworthy snapshot can be published.
func (s *server) markCollectedValuesStale() {
	s.mu.Lock()
	defer s.mu.Unlock()
	stale := make(map[string]gin.H, len(s.values))
	for id, sample := range s.values {
		if projected, ok := staleSample(id, sample); ok {
			stale[id] = projected
		}
	}
	s.values = stale
}

// staleSample projects the last known sample of one point as an explicit
// stale/null reading and keeps the receive/last-good timestamps so the UI can
// show how old the data is. It reports false when there is no previous sample
// to age out (the point stays "unknown").
func staleSample(id string, previous gin.H) (gin.H, bool) {
	if len(previous) == 0 {
		return nil, false
	}
	projected := gin.H{"pointId": id, "value": nil, "quality": "stale"}
	if received := sampleTimestamp(previous["receivedTime"]); received != "" {
		projected["receivedTime"] = received
	}
	lastGood := sampleTimestamp(previous["lastGoodTime"])
	if lastGood == "" {
		lastGood = sampleTimestamp(previous["receivedTime"])
	}
	if lastGood != "" {
		projected["lastGoodTime"] = lastGood
	}
	if source, ok := previous["source"].(string); ok && source != "" {
		projected["source"] = source
	}
	return projected, true
}

// sampleTimestamp reads one cache timestamp either as the stored RFC3339Nano
// string or as a time.Time value. Invalid values are dropped.
func sampleTimestamp(value any) string {
	switch v := value.(type) {
	case string:
		if _, err := time.Parse(time.RFC3339Nano, v); err == nil {
			return v
		}
	case time.Time:
		if !v.IsZero() {
			return v.UTC().Format(time.RFC3339Nano)
		}
	}
	return ""
}

func (s *server) latest(c *gin.Context) {
	var v struct {
		PointIDs []string `json:"pointIds"`
	}
	if c.ShouldBindJSON(&v) != nil || len(v.PointIDs) > 1000 {
		fail(c, 400, "VALIDATION_ERROR", "测点数量无效")
		return
	}
	items := make([]gin.H, 0, len(v.PointIDs))
	s.mu.Lock()
	for _, id := range v.PointIDs {
		if sample, found := s.values[id]; found {
			items = append(items, sample)
		} else {
			items = append(items, nil)
		}
	}
	s.mu.Unlock()
	var collected []collector.Sample
	if s.collector != nil {
		collected = s.collector.Latest(v.PointIDs)
	}
	for i, id := range v.PointIDs {
		if items[i] == nil {
			if len(collected) > i && collected[i].Quality != "unknown" {
				b, _ := json.Marshal(collected[i])
				var sample gin.H
				_ = json.Unmarshal(b, &sample)
				items[i] = sample
			} else {
				items[i] = gin.H{"pointId": id, "value": nil, "quality": "unknown"}
			}
		}
	}
	ok(c, gin.H{"items": items})
}
func Run() error {
	if engine := os.Getenv("MINISCADA_STORAGE"); engine != "" && engine != "sqlite" {
		return errors.New("this build supports SQLite only; use an optional storage build or select sqlite")
	}
	return runWithStore(storage.Open, nil)
}

// RunWithLocalStore retains the standard lifecycle, data lock, authentication
// and loopback-only listener. An alternative engine must supply its own
// SQLite-compatible snapshotter; never open its live file with a second engine.
func RunWithLocalStore(open func(string) (*sql.DB, error), snapshot func(context.Context, *sql.DB, string) error) error {
	if open == nil || snapshot == nil || os.Getenv("MINISCADA_DATA") == "" {
		return errors.New("alternative storage requires an explicit data directory, opener and snapshotter")
	}
	return runWithStore(open, snapshot)
}

func runWithStore(open func(string) (*sql.DB, error), snapshot func(context.Context, *sql.DB, string) error) error {
	dir := os.Getenv("MINISCADA_DATA")
	if dir == "" {
		dir = "data"
	}
	if err := os.MkdirAll(dir, 0700); err != nil {
		return err
	}
	lock, e := acquireDataDirLock(dir)
	if e != nil {
		return e
	}
	defer lock.release()
	db, e := open(dir)
	if e != nil {
		return e
	}
	defer db.Close()
	listen := os.Getenv("MINISCADA_LISTEN")
	if listen == "" {
		listen = "127.0.0.1:8080"
	}
	host, _, err := net.SplitHostPort(listen)
	if err != nil {
		return err
	}
	if ip := net.ParseIP(host); ip == nil || !ip.IsLoopback() {
		return errors.New("this development build only listens on a loopback IP")
	}
	s := &server{db: db, startedAt: time.Now(), attempts: make(map[string][]time.Time), values: make(map[string]gin.H), collector: collector.New(), dataDir: dir, snapshotDB: snapshot}
	if e := runStartupConnectionMigrations(context.Background(), db, dir); e != nil {
		s.collector.Close()
		return e
	}
	ctx, cancel := context.WithCancel(context.Background())
	backgroundCtx, stopBackground := context.WithCancel(ctx)
	// B08 统一关闭屏障（F-02 修正顺序）：defer 注册早于所有后台组件启动，任何
	// 提前 return 也按固定顺序关停——停止后台任务 → 关闭采集器（worker 停止时
	// 发出的 disconnected/server_shutdown 终态事件此时仍能进入 recorder 队列）→
	// 限时排空并 join recorder → join GC/reconcile 协程 → 关闭 history → 取消根
	// context；db.Close 由更早注册的 defer 在最后执行，保证所有协程都不会在数据
	// 库关闭后继续访问。HTTP Shutdown 与 closeStreams 仍在下面的信号分支中执行
	// （保持现有信号行为）。
	defer s.shutdownBarrier(stopBackground, cancel)
	s.stateRecorder = newConnectionStateRecorder(db)
	s.collector.AttachStateRecorder(s.stateRecorder)
	if err := s.startAlarmRuntime(backgroundCtx); err != nil {
		return fmt.Errorf("alarm startup: %w", err)
	}
	s.history, err = startHistory(ctx, s)
	if err != nil {
		return fmt.Errorf("historian startup: %w", err)
	}
	s.startAssetGC(backgroundCtx, filepath.Join(dir, "assets"))
	s.startOriginalsGC(backgroundCtx, db, filepath.Join(dir, "import-originals"))
	// 过期 sessions/view_sessions/idempotency_keys 的低频清理；与 GC 同受
	// backgroundCtx 取消和 backgroundWG join 约束，不改变关闭屏障顺序。
	s.startSessionCleanup(backgroundCtx)
	if err := s.collector.Sync(context.Background(), db); err != nil {
		return fmt.Errorf("collector startup: %w", err)
	}
	s.backgroundWG.Add(1)
	go func() {
		defer s.backgroundWG.Done()
		ticker := time.NewTicker(10 * time.Second)
		defer ticker.Stop()
		for {
			select {
			case <-backgroundCtx.Done():
				return
			case <-ticker.C:
				// 关闭屏障在 stopBackground 之后立即关闭采集器：本协程若正好
				// 抢到 tick，Sync 会因 collector 已关闭而返回错误。ctx 已取消
				// 属于正常关停，不记录为 reconcile 失败。
				if backgroundCtx.Err() != nil {
					return
				}
				if err := s.syncCollector(); err != nil && backgroundCtx.Err() == nil {
					slog.Warn("collector reconciliation failed", "error", err)
				}
			}
		}
	}()
	fmt.Println("Mini SCADA: http://" + listen)
	server := &http.Server{Addr: listen, Handler: s.routes(), ReadHeaderTimeout: 10 * time.Second}
	signals, stopSignals := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stopSignals()
	errs := make(chan error, 1)
	go func() { errs <- server.ListenAndServe() }()
	select {
	case err := <-errs:
		if errors.Is(err, http.ErrServerClosed) {
			return nil
		}
		return err
	case <-signals.Done():
		s.closeStreams("")
		shutdownCtx, stop := context.WithTimeout(context.Background(), 10*time.Second)
		defer stop()
		if err := server.Shutdown(shutdownCtx); err != nil {
			_ = server.Close()
			return fmt.Errorf("HTTP shutdown: %w", err)
		}
		return nil
	}
}

// shutdownBarrier 是 B08 统一关闭屏障的唯一实现，顺序本身就是修复点（F-02）：
//  1. 先停止后台任务，使 GC、清理与 reconcile 不再产生新的工作；
//  2. 再关闭采集器：worker 停止时对每个连接发出的 disconnected/server_shutdown
//     终态状态事件此时仍能进入 recorder 队列（旧顺序先关 recorder，这批终态
//     事件必然被计为丢弃，连接状态日志永远缺少关停记录）；
//  3. 限时排空并 join recorder，确保第 2 步的终态事件落库；
//  4. join 其余后台协程（GC/清理/10s reconcile），关闭历史队列，最后取消根
//     context。
//
// db.Close 由 Run 中更早注册的 defer 在最后执行，因此本函数内不关闭数据库。
// 拆成方法而非内联 defer，便于 lifecycle_test.go 用真实组件验证顺序语义。
func (s *server) shutdownBarrier(stopBackground, cancel context.CancelFunc) {
	stopBackground()
	if s.collector != nil {
		s.collector.Close()
	}
	if s.stateRecorder != nil {
		drainCtx, stopDrain := context.WithTimeout(context.Background(), connectionStateRecorderDrainTimeout)
		closeErr := s.stateRecorder.Close(drainCtx)
		stopDrain()
		stats := s.stateRecorder.Stats()
		if closeErr != nil {
			slog.Warn("connection state recorder did not drain before shutdown", "error", closeErr, "written", stats.Written, "dropped", stats.Dropped, "writeFailed", stats.WriteFailed)
		} else {
			slog.Info("connection state recorder stopped", "written", stats.Written, "dropped", stats.Dropped, "writeFailed", stats.WriteFailed)
		}
	}
	s.backgroundWG.Wait()
	if s.history != nil {
		s.history.Close()
	}
	cancel()
}
