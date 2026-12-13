package importer

import (
	"database/sql"
	"errors"
	"sort"
	"strconv"
	"strings"

	"github.com/gin-gonic/gin"
	"golang.org/x/text/cases"
	"golang.org/x/text/unicode/norm"
	"mini-scada/internal/storage/importcommit"
	"mini-scada/internal/storage/staging"
)

type candidatePoint struct {
	ID           string `json:"id"`
	Code         string `json:"code"`
	Name         string `json:"name"`
	ConnectionID string `json:"connectionId"`
	Connection   string `json:"connection"`
	Device       string `json:"device"`
	Address      string `json:"address"`
	Type         string `json:"type"`
	Enabled      bool   `json:"enabled"`
	Match        string `json:"match"`
	rank         int
}

// Matching scans point names and aliases; limit aggregate work across batches.
var candidateMatchWorker = make(chan struct{}, 1)

func normalizedCandidate(s string, sensitive bool) string {
	s = norm.NFC.String(strings.TrimSpace(s))
	if !sensitive {
		s = norm.NFC.String(cases.Fold().String(s))
	}
	return s
}

// These endpoints only inspect staged data. They never create a mapping or binding.
func registerCandidateMatches(group *gin.RouterGroup, db *sql.DB) {
	group.GET("/imports/:id/screens/:screen/candidates", func(c *gin.Context) {
		batch, screen := c.Param("id"), c.Param("screen")
		if !staging.ValidID(batch) || !staging.ValidID(screen) {
			stageErr(c, 400, "IMPORT_INVALID", "批次或画面 ID 无效")
			return
		}
		offset := 0
		if s := c.Query("offset"); s != "" {
			var e error
			offset, e = strconv.Atoi(s)
			if e != nil || offset < 0 || offset > 10000 {
				stageErr(c, 400, "IMPORT_INVALID", "候选偏移量无效")
				return
			}
		}
		tx, e := db.BeginTx(c.Request.Context(), &sql.TxOptions{ReadOnly: true})
		if e != nil {
			stageErr(c, 500, "INTERNAL_ERROR", "读取候选失败")
			return
		}
		defer tx.Rollback()
		version, e := importcommit.SelectStagedScreenVersion(c.Request.Context(), tx, screen, batch)
		if errors.Is(e, sql.ErrNoRows) {
			stageErr(c, 404, "NOT_FOUND", "暂存画面不存在")
			return
		}
		if e != nil {
			stageErr(c, 500, "INTERNAL_ERROR", "读取暂存画面失败")
			return
		}
		candidates, e := importcommit.SelectCandidateMappings(c.Request.Context(), tx, screen, offset)
		if e != nil {
			stageErr(c, 500, "INTERNAL_ERROR", "读取候选失败")
			return
		}
		items := []gin.H{}
		seen := map[string]bool{}
		for _, candidate := range candidates {
			if seen[candidate.ID] {
				stageErr(c, 500, "INTERNAL_ERROR", "读取候选失败")
				return
			}
			seen[candidate.ID] = true
			var px, py any
			if candidate.X.Valid {
				px = candidate.X.Float64
			}
			if candidate.Y.Valid {
				py = candidate.Y.Float64
			}
			var mapping any
			if candidate.ObjectID.Valid && candidate.Property.Valid && candidate.PointID.Valid {
				mapping = gin.H{"objectId": candidate.ObjectID.String, "property": candidate.Property.String, "pointId": candidate.PointID.String}
			}
			items = append(items, gin.H{"id": candidate.ID, "name": candidate.Name, "objectId": candidate.SourceObjectID, "source": candidate.Source, "confidence": candidate.Confidence, "x": px, "y": py, "mapping": mapping})
		}
		if tx.Commit() != nil {
			stageErr(c, 500, "INTERNAL_ERROR", "读取候选失败")
			return
		}
		more := len(items) > 100
		if more {
			items = items[:100]
		}
		c.Header("Cache-Control", "no-store")
		c.JSON(200, gin.H{"data": gin.H{"items": items, "more": more, "offset": offset, "version": version}, "requestId": c.GetString("requestId")})
	})
	group.GET("/imports/:id/candidates/:candidate/matches", func(c *gin.Context) {
		if c.Request.Context().Err() != nil {
			return
		}
		select {
		case <-c.Request.Context().Done():
			return
		case candidateMatchWorker <- struct{}{}:
			defer func() { <-candidateMatchWorker }()
		default:
			stageErr(c, 429, "IMPORT_BUSY", "候选匹配正在进行，请稍后重试")
			return
		}
		batch, id := c.Param("id"), c.Param("candidate")
		connection := c.Query("connectionId")
		sensitive := false
		if !staging.ValidID(batch) || !staging.ValidID(id) || (connection != "" && !staging.ValidID(connection)) {
			stageErr(c, 400, "IMPORT_INVALID", "标识无效")
			return
		}
		if raw := c.Query("caseSensitive"); raw != "" {
			var e error
			sensitive, e = strconv.ParseBool(raw)
			if e != nil {
				stageErr(c, 400, "IMPORT_INVALID", "大小写设置无效")
				return
			}
		}
		name, e := importcommit.SelectCandidateStagedName(c.Request.Context(), db, id, batch)
		if errors.Is(e, sql.ErrNoRows) {
			stageErr(c, 404, "NOT_FOUND", "暂存候选不存在")
			return
		}
		if e != nil {
			stageErr(c, 500, "INTERNAL_ERROR", "读取候选失败")
			return
		}
		points, e := loadCandidatePoints(c.Request.Context(), db, connection)
		if e != nil {
			if c.Request.Context().Err() != nil {
				return
			}
			stageErr(c, 500, "INTERNAL_ERROR", "读取测点失败")
			return
		}
		if len(points) > 200000 {
			stageErr(c, 413, "LIMIT_EXCEEDED", "测点及别名过多，请限定连接后重试")
			return
		}
		matches := map[string]candidatePoint{}
		target := normalizedCandidate(name, sensitive)
		for _, row := range points {
			p := candidatePoint{ID: row.ID, Code: row.Code, Name: row.Name, ConnectionID: row.ConnectionID, Connection: row.Connection, Device: row.Device, Address: row.Address, Type: row.Type, Enabled: row.Enabled}
			alias := row.Alias
			if connection != "" && (p.Code == name || p.Address == name) {
				p.rank = 1
				p.Match = "代码或地址精确匹配"
			} else if p.Name == name || (alias.Valid && alias.String == name) {
				p.rank = 2
				p.Match = "名称或别名精确匹配"
			} else if target != "" && (normalizedCandidate(p.Name, sensitive) == target || (alias.Valid && normalizedCandidate(alias.String, sensitive) == target)) {
				p.rank = 3
				p.Match = "名称或别名规范化匹配"
			} else if p.Code == name {
				// A code match is weaker than a name match: point names are usually
				// human-facing while codes can collide across devices.
				p.rank = 4
				p.Match = "代码精确匹配（未限定连接）"
			} else if p.Address == name {
				p.rank = 5
				p.Match = "地址精确匹配（未限定连接）"
			} else if target != "" && normalizedCandidate(p.Code, sensitive) == target {
				p.rank = 6
				p.Match = "代码规范化匹配"
			} else if target != "" && normalizedCandidate(p.Address, sensitive) == target {
				p.rank = 7
				p.Match = "地址规范化匹配"
			}
			if p.rank > 0 {
				old, ok := matches[p.ID]
				if !ok || p.rank < old.rank {
					matches[p.ID] = p
				}
			}
		}
		items := make([]candidatePoint, 0, len(matches))
		for _, p := range matches {
			items = append(items, p)
		}
		sort.Slice(items, func(i, j int) bool {
			if items[i].rank != items[j].rank {
				return items[i].rank < items[j].rank
			}
			return items[i].ID < items[j].ID
		})
		total := len(items)
		if total > 100 {
			items = items[:100]
		}
		c.Header("Cache-Control", "no-store")
		c.JSON(200, gin.H{"data": gin.H{"items": items, "total": total, "truncated": total > 100, "bindingSupported": false}, "requestId": c.GetString("requestId")})
	})
}
