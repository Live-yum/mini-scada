package transport

import (
	"database/sql"
	"errors"
	"net/http"
	"os"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/gin-gonic/gin"
)

// viewTokenPattern accepts the plaintext token format used by exchange.
const viewTokenHex = 64

// ensureViewTokenVersionColumn upgrades pre-version-pin databases in place. New
// databases get the column from 001_init; existing deployments are migrated on
// first token operation without a separate migration runner.
var viewTokenSchemaMu sync.Mutex

func ensureViewTokenVersionColumn(db *sql.DB) error {
	viewTokenSchemaMu.Lock()
	defer viewTokenSchemaMu.Unlock()
	var table string
	if err := db.QueryRow("SELECT name FROM sqlite_master WHERE type='table' AND name='view_tokens'").Scan(&table); errors.Is(err, sql.ErrNoRows) {
		return nil
	} else if err != nil {
		return err
	}
	rows, err := db.Query("PRAGMA table_info(view_tokens)")
	if err != nil {
		return err
	}
	defer rows.Close()
	found := false
	for rows.Next() {
		var cid, notnull, pk int
		var name, typ string
		var dflt any
		if err = rows.Scan(&cid, &name, &typ, &notnull, &dflt, &pk); err != nil {
			return err
		}
		if name == "version_id" {
			found = true
		}
	}
	if err = rows.Err(); err != nil {
		return err
	}
	if found {
		return nil
	}
	_, err = db.Exec("ALTER TABLE view_tokens ADD COLUMN version_id TEXT REFERENCES screen_versions(id)")
	return err
}

// createViewToken issues one read-only screen token. The plaintext is returned
// exactly once here and never stored; only its SHA-256 digest is persisted.
func (s *server) createViewToken(c *gin.Context) {
	if err := ensureViewTokenVersionColumn(s.db); err != nil {
		fail(c, 500, "INTERNAL_ERROR", "读取画面失败")
		return
	}
	var req struct {
		ExpiresInHours *int `json:"expiresInHours"`
	}
	c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, 4096)
	if c.Request.ContentLength != 0 {
		if e := c.ShouldBindJSON(&req); e != nil {
			fail(c, 400, "VALIDATION_ERROR", "请求体无效")
			return
		}
	}
	var expiresArg sql.NullInt64
	if req.ExpiresInHours != nil {
		hours := *req.ExpiresInHours
		if hours < 1 || hours > 8760 {
			fail(c, 400, "VALIDATION_ERROR", "有效期必须为 1 至 8760 小时")
			return
		}
		expiresArg = sql.NullInt64{Int64: time.Now().UTC().Add(time.Duration(hours) * time.Hour).UnixMilli(), Valid: true}
	}
	id := random(16)
	plain := random(32)
	// Bind the token to the exact published version read in this transaction.
	// Publishing updates the screen and revokes tokens in one transaction, so a
	// token can never be inserted for an old version after the new version is
	// published without carrying the old version id (and being rejected later).
	tx, e := s.db.BeginTx(c.Request.Context(), nil)
	if e != nil {
		fail(c, 500, "INTERNAL_ERROR", "创建令牌失败")
		return
	}
	defer tx.Rollback()
	var screenID, published string
	if e = tx.QueryRowContext(c.Request.Context(), `SELECT id,COALESCE(published_version_id,'') FROM screens WHERE id=?`, c.Param("id")).Scan(&screenID, &published); errors.Is(e, sql.ErrNoRows) {
		fail(c, 404, "NOT_FOUND", "画面不存在")
		return
	} else if e != nil {
		fail(c, 500, "INTERNAL_ERROR", "读取画面失败")
		return
	} else if published == "" {
		fail(c, 409, "CONFLICT", "画面尚未发布，不能签发只读令牌")
		return
	}
	if _, e = tx.ExecContext(c.Request.Context(), `INSERT INTO view_tokens(id,screen_id,version_id,token_hash,expires_ms,created_ms) VALUES(?,?,?,?,?,?)`, id, screenID, published, hash(plain), expiresArg, now()); e != nil {
		fail(c, 500, "INTERNAL_ERROR", "创建令牌失败")
		return
	}
	if e = tx.Commit(); e != nil {
		fail(c, 500, "INTERNAL_ERROR", "创建令牌失败")
		return
	}
	result := gin.H{"id": id, "token": plain, "createdMs": now(), "version": published}
	if expiresArg.Valid {
		result["expiresMs"] = expiresArg.Int64
	}
	ok(c, result)
}

// listViewTokens returns metadata only; the token hash and plaintext never leave
// the server.
func (s *server) listViewTokens(c *gin.Context) {
	rows, e := s.db.QueryContext(c.Request.Context(), `SELECT id,expires_ms,revoked_ms,created_ms FROM view_tokens WHERE screen_id=? ORDER BY created_ms DESC LIMIT 200`, c.Param("id"))
	if e != nil {
		fail(c, 500, "INTERNAL_ERROR", "读取令牌失败")
		return
	}
	defer rows.Close()
	items := make([]gin.H, 0)
	for rows.Next() {
		var id string
		var expires, revoked sql.NullInt64
		var created int64
		if e = rows.Scan(&id, &expires, &revoked, &created); e != nil {
			fail(c, 500, "INTERNAL_ERROR", "读取令牌失败")
			return
		}
		item := gin.H{"id": id, "createdMs": created, "revoked": revoked.Valid}
		if expires.Valid {
			item["expiresMs"] = expires.Int64
		}
		items = append(items, item)
	}
	ok(c, gin.H{"items": items, "total": len(items)})
}

// revokeViewToken stops a token and deletes its exchanged sessions immediately.
func (s *server) revokeViewToken(c *gin.Context) {
	tx, e := s.db.BeginTx(c.Request.Context(), nil)
	if e != nil {
		fail(c, 500, "INTERNAL_ERROR", "撤销令牌失败")
		return
	}
	defer tx.Rollback()
	res, e := tx.ExecContext(c.Request.Context(), `UPDATE view_tokens SET revoked_ms=? WHERE id=? AND screen_id=? AND revoked_ms IS NULL`, now(), c.Param("tokenId"), c.Param("id"))
	if e != nil {
		fail(c, 500, "INTERNAL_ERROR", "撤销令牌失败")
		return
	}
	if n, e := res.RowsAffected(); e != nil || n != 1 {
		fail(c, 409, "CONFLICT", "令牌不存在或已撤销")
		return
	}
	// Collect the session hashes so the streams opened with them can be closed
	// after the transaction commits.
	var sessionHashes []string
	rows, e := tx.QueryContext(c.Request.Context(), `SELECT token_hash FROM view_sessions WHERE view_token_id=?`, c.Param("tokenId"))
	if e != nil {
		fail(c, 500, "INTERNAL_ERROR", "撤销令牌失败")
		return
	}
	for rows.Next() {
		var h string
		if rows.Scan(&h) != nil {
			rows.Close()
			fail(c, 500, "INTERNAL_ERROR", "撤销令牌失败")
			return
		}
		sessionHashes = append(sessionHashes, h)
	}
	rows.Close()
	if _, e = tx.ExecContext(c.Request.Context(), `DELETE FROM view_sessions WHERE view_token_id=?`, c.Param("tokenId")); e != nil {
		fail(c, 500, "INTERNAL_ERROR", "撤销令牌失败")
		return
	}
	if e = tx.Commit(); e != nil {
		fail(c, 500, "INTERNAL_ERROR", "撤销令牌失败")
		return
	}
	s.closeStreamsForHashes(sessionHashes)
	ok(c, gin.H{"revoked": true})
}

func setViewCookie(c *gin.Context, slug, secret string, sessionExpires, nowMS int64) {
	http.SetCookie(c.Writer, &http.Cookie{Name: viewCookieName, Value: secret, Path: "/api/v1/runtime/" + slug, HttpOnly: true, Secure: c.Request.TLS != nil, SameSite: http.SameSiteLaxMode, MaxAge: int((sessionExpires - nowMS + 999) / 1000)})
}

// Extend the existing session only. Never recreate a revoked or expired row.
func (s *server) renewViewSession(c *gin.Context) {
	if !sameOrigin(c) {
		fail(c, 403, "FORBIDDEN", "请求来源无效")
		return
	}
	secret, _ := c.Cookie(viewCookieName)
	nowMS := now()
	deadline := nowMS + viewSessionTTL
	expiry := c.MustGet("viewTokenExpiry").(sql.NullInt64)
	if expiry.Valid && expiry.Int64 < deadline {
		deadline = expiry.Int64
	}
	res, err := s.db.ExecContext(c.Request.Context(), `UPDATE view_sessions SET expires_ms=?
  WHERE token_hash=? AND view_token_id=? AND expires_ms>? AND EXISTS (
   SELECT 1 FROM view_tokens vt JOIN screens sc ON sc.id=vt.screen_id
   WHERE vt.id=view_sessions.view_token_id AND vt.revoked_ms IS NULL
   AND (vt.expires_ms IS NULL OR vt.expires_ms>?) AND sc.slug=? AND sc.published_version_id=vt.version_id
  )`, deadline, hash(secret), c.GetString("viewTokenID"), nowMS, nowMS, c.Param("slug"))
	if err != nil {
		fail(c, 500, "INTERNAL_ERROR", "画面会话续期失败")
		return
	}
	if n, err := res.RowsAffected(); err != nil || n != 1 {
		fail(c, 401, "UNAUTHORIZED", "画面会话已失效")
		return
	}
	setViewCookie(c, c.Param("slug"), secret, deadline, nowMS)
	ok(c, gin.H{"expiresMs": deadline})
}

// exchangeViewToken trades the one-time-displayed token for a scoped HttpOnly
// cookie session. It is the only runtime route that accepts the plaintext token.
func (s *server) exchangeViewToken(c *gin.Context) {
	if err := ensureViewTokenVersionColumn(s.db); err != nil {
		fail(c, 500, "INTERNAL_ERROR", "建立画面会话失败")
		return
	}
	if !sameOrigin(c) {
		fail(c, 403, "FORBIDDEN", "请求来源无效")
		return
	}
	if !s.rate("view-exchange:" + remoteHost(c)) {
		fail(c, 429, "RATE_LIMITED", "尝试次数过多，请稍后重试")
		return
	}
	var req struct {
		Token string `json:"token"`
	}
	c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, 4096)
	if e := c.ShouldBindJSON(&req); e != nil || len(req.Token) != viewTokenHex || strings.Trim(req.Token, "0123456789abcdef") != "" {
		fail(c, 400, "VALIDATION_ERROR", "令牌格式无效")
		return
	}
	slug := c.Param("slug")
	var tokenID, published, tokenVersion string
	var expires sql.NullInt64
	var revoked sql.NullInt64
	e := s.db.QueryRowContext(c.Request.Context(), `SELECT vt.id,COALESCE(sc.published_version_id,''),COALESCE(vt.version_id,''),vt.expires_ms,vt.revoked_ms FROM view_tokens vt JOIN screens sc ON sc.id=vt.screen_id WHERE vt.token_hash=? AND sc.slug=?`, hash(req.Token), slug).Scan(&tokenID, &published, &tokenVersion, &expires, &revoked)
	if e != nil {
		fail(c, 401, "UNAUTHORIZED", "令牌无效")
		return
	}
	nowMS := now()
	if revoked.Valid || (expires.Valid && expires.Int64 <= nowMS) {
		fail(c, 401, "UNAUTHORIZED", "令牌已过期或已撤销")
		return
	}
	if published == "" {
		fail(c, 409, "SCENE_CHANGED", "画面已取消发布")
		return
	}
	if tokenVersion == "" || tokenVersion != published {
		fail(c, 401, "UNAUTHORIZED", "画面版本已更新，请重新获取令牌")
		return
	}
	secret := random(32)
	sessionExpires := nowMS + viewSessionTTL
	if expires.Valid && expires.Int64 < sessionExpires {
		sessionExpires = expires.Int64
	}
	if _, e = s.db.ExecContext(c.Request.Context(), `INSERT INTO view_sessions(token_hash,view_token_id,expires_ms) VALUES(?,?,?)`, hash(secret), tokenID, sessionExpires); e != nil {
		fail(c, 500, "INTERNAL_ERROR", "建立画面会话失败")
		return
	}
	setViewCookie(c, slug, secret, sessionExpires, nowMS)
	result := gin.H{"slug": slug, "version": published, "expiresMs": sessionExpires}
	// The token exchange is the only authorized runtime call a fresh read-only
	// session makes before it has a scene; include the configured IANA zone so
	// the client never has to call the admin /settings API. On unreadable
	// settings the field is omitted and the client must show an explicit UTC
	// fallback rather than pretend the zone was loaded.
	if zone, ok := s.configuredTimezone(c.Request.Context()); ok {
		result["timezone"] = zone
	}
	ok(c, result)
}

// ensure strconv/os remain referenced if future edits trim the imports.
var _ = strconv.Itoa
var _ = os.Getenv
