package transport

import (
	"context"
	"database/sql"
	"net/http"
	"net/url"
	"os"
	"strings"

	"mini-scada/internal/scada"

	"github.com/gin-gonic/gin"
)

const viewCookieName = "view"

// viewTimezoneHeader carries the configured IANA time zone to authorized
// runtime clients. It lets a read-only view session render absolute UTC times in
// the configured zone without access to the admin /settings API. It is
// presentation metadata only: payload times stay UTC.
const viewTimezoneHeader = "X-System-Timezone"

// configuredTimezone returns the validated system time zone. A missing or
// unreadable configuration is reported as absent so callers can show an explicit
// fallback instead of inventing a zone.
func (s *server) configuredTimezone(ctx context.Context) (string, bool) {
	doc, _, err := loadSystemSettings(ctx, s.db)
	if err != nil || doc.Timezone == "" {
		return "", false
	}
	return doc.Timezone, true
}

func (s *server) setViewTimezoneHeader(c *gin.Context) {
	if zone, ok := s.configuredTimezone(c.Request.Context()); ok {
		c.Header(viewTimezoneHeader, zone)
	}
}

// Open displays renew this lease while their published link remains valid.
// Without renewal an idle cookie expires even for a non-expiring link.
const viewSessionTTL = 12 * 60 * 60 * 1000

// frameAncestorsValue resolves the CSP frame-ancestors directive. Default is
// same-origin only; MINISCADA_FRAME_ANCESTORS accepts space-separated http(s)
// origins. Invalid entries are ignored rather than silently widening policy.
func frameAncestorsValue() string {
	parts := []string{"'self'"}
	for _, raw := range strings.Fields(os.Getenv("MINISCADA_FRAME_ANCESTORS")) {
		u, e := url.Parse(raw)
		if e != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" || u.Path != "" || u.RawQuery != "" || u.User != nil {
			continue
		}
		parts = append(parts, u.Scheme+"://"+u.Host)
	}
	return "frame-ancestors " + strings.Join(parts, " ")
}

// frameAncestors applies the CSP directive to runtime responses and the view
// page so browsers refuse unauthorized embedding.
func (s *server) frameAncestors(c *gin.Context) {
	c.Header("Content-Security-Policy", frameAncestorsValue())
	c.Next()
}

// viewAuth authorizes an administrator session or a scoped view session bound to
// the requested slug. A view session can never reach admin routes because it is
// a different cookie and only this middleware accepts it.
func (s *server) viewAuth(c *gin.Context) {
	if err := ensureViewTokenVersionColumn(s.db); err != nil {
		fail(c, 500, "INTERNAL_ERROR", "画面令牌会话无效")
		return
	}
	if s.session(c) {
		s.setViewTimezoneHeader(c)
		c.Next()
		return
	}
	s.viewCookieAuth(c)
}

// Renewal requires the scoped cookie even when an administrator is signed in.
func (s *server) viewCookieAuth(c *gin.Context) {
	slug := c.Param("slug")
	if slug == "" {
		fail(c, http.StatusUnauthorized, "UNAUTHORIZED", "请先登录或使用有效的画面令牌")
		return
	}
	cookie, e := c.Cookie(viewCookieName)
	if e != nil || len(cookie) != 64 {
		fail(c, http.StatusUnauthorized, "UNAUTHORIZED", "画面令牌会话无效")
		return
	}
	var viewTokenID, screenID string
	var sessionExpires int64
	var tokenExpires, revoked sql.NullInt64
	var tokenVersion string
	err := s.db.QueryRowContext(c.Request.Context(), `SELECT vs.view_token_id,vt.screen_id,COALESCE(vt.version_id,''),vs.expires_ms,vt.expires_ms,vt.revoked_ms FROM view_sessions vs JOIN view_tokens vt ON vt.id=vs.view_token_id JOIN screens sc ON sc.id=vt.screen_id WHERE vs.token_hash=? AND sc.slug=? AND sc.published_version_id=COALESCE(vt.version_id,'')`, hash(cookie), slug).Scan(&viewTokenID, &screenID, &tokenVersion, &sessionExpires, &tokenExpires, &revoked)
	if err != nil {
		fail(c, http.StatusUnauthorized, "UNAUTHORIZED", "画面令牌会话无效")
		return
	}
	nowMS := now()
	if sessionExpires <= nowMS || revoked.Valid || (tokenExpires.Valid && tokenExpires.Int64 <= nowMS) {
		fail(c, http.StatusUnauthorized, "UNAUTHORIZED", "画面令牌已过期或已撤销")
		return
	}
	c.Set("viewTokenID", viewTokenID)
	c.Set("viewTokenExpiry", tokenExpires)
	c.Set("viewScreenID", screenID)
	c.Request = c.Request.WithContext(scada.WithRuntimeViewVersion(c.Request.Context(), tokenVersion))
	s.setViewTimezoneHeader(c)
	c.Next()
}
