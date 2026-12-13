package transport

import (
	"strings"
	"unicode/utf8"

	"github.com/gin-gonic/gin"
)

// projectImages indexes current draft references only. The existing, version-
// scoped image endpoints remain the only way to resolve image content.
func (s *server) projectImages(c *gin.Context) {
	page, size, valid := pagination(c)
	if !valid {
		return
	}
	term := strings.TrimSpace(c.Query("q"))
	if len(term) > 256 || !utf8.ValidString(term) {
		fail(c, 400, "VALIDATION_ERROR", "搜索条件过长")
		return
	}
	rows, err := s.db.QueryContext(c.Request.Context(), `SELECT a.sha256,a.mime,s.id,s.name
 FROM screens s JOIN version_assets v ON v.version_id=s.draft_version_id
 JOIN assets a ON a.sha256=v.asset_hash
 WHERE v.kind='image' AND (?='' OR instr(lower(s.name),lower(?))>0 OR instr(a.sha256,lower(?))>0 OR instr(a.mime,lower(?))>0)
 ORDER BY a.sha256,s.id LIMIT ? OFFSET ?`, term, term, term, term, size+1, (page-1)*size)
	if err != nil {
		fail(c, 500, "INTERNAL_ERROR", "图片索引读取失败")
		return
	}
	defer rows.Close()
	items := make([]gin.H, 0, size)
	for rows.Next() {
		var hash, mime, id, name string
		if rows.Scan(&hash, &mime, &id, &name) != nil {
			fail(c, 500, "INTERNAL_ERROR", "图片索引读取失败")
			return
		}
		items = append(items, gin.H{"hash": hash, "mime": mime, "screenId": id, "name": name})
	}
	if rows.Err() != nil {
		fail(c, 500, "INTERNAL_ERROR", "图片索引读取失败")
		return
	}
	more := len(items) > size
	if more {
		items = items[:size]
	}
	ok(c, gin.H{"items": items, "more": more})
}
