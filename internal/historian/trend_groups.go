package historian

import (
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/hex"
	"errors"
	"net/http"
	"regexp"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/gin-gonic/gin"
)

// Trend groups are currently administrator-owned. The application has no user
// or group authorization model, so this API makes no sharing promises.
type trendGroup struct {
	ID          string       `json:"id"`
	Name        string       `json:"name"`
	Description string       `json:"description"`
	Version     int64        `json:"version"`
	Points      []trendPoint `json:"points"`
}
type trendPoint struct {
	ID           string `json:"id"`
	ConnectionID string `json:"connectionId"`
	Code         string `json:"code"`
	Name         string `json:"name"`
	Type         string `json:"type"`
	Unit         string `json:"unit"`
	Enabled      bool   `json:"enabled"`
	Archived     bool   `json:"archived"`
	Version      int64  `json:"version"`
	DeviceLabel  string `json:"deviceLabel"`
}
type trendInput struct {
	Name            string   `json:"name"`
	Description     string   `json:"description"`
	PointIDs        []string `json:"pointIds"`
	ExpectedVersion int64    `json:"expectedVersion"`
}

var trendID = regexp.MustCompile(`^[0-9a-f]{32}$`)

func trendTextValid(value string, max int, required bool) bool {
	if !utf8.ValidString(value) || (required && strings.TrimSpace(value) == "") || utf8.RuneCountInString(value) > max {
		return false
	}
	for _, r := range value {
		if unicode.IsControl(r) && r != '\n' && r != '\r' && r != '\t' {
			return false
		}
	}
	return true
}
func validTrendInput(v trendInput) bool {
	if !trendTextValid(v.Name, 20, true) || !trendTextValid(v.Description, 200, false) || len(v.PointIDs) > 20 {
		return false
	}
	seen := map[string]bool{}
	for _, id := range v.PointIDs {
		if !trendID.MatchString(id) || seen[id] {
			return false
		}
		seen[id] = true
	}
	return true
}
func trendError(c *gin.Context, status int, code, message string) {
	c.JSON(status, gin.H{"error": gin.H{"code": code, "message": message, "details": []any{}}, "requestId": c.GetString("requestId")})
}
func trendSuccess(c *gin.Context, value any) {
	c.JSON(http.StatusOK, gin.H{"data": value, "requestId": c.GetString("requestId")})
}

// readTrendGroup reads current point metadata, including archived points, so
// saved groups do not present stale names or silently substitute values.
func readTrendGroup(ctx context.Context, db *sql.DB, id string) (trendGroup, error) {
	g := trendGroup{Points: []trendPoint{}}
	tx, err := db.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	if err != nil {
		return g, err
	}
	defer tx.Rollback()
	err = tx.QueryRowContext(ctx, "SELECT id,name,description,version FROM trend_groups WHERE id=?", id).Scan(&g.ID, &g.Name, &g.Description, &g.Version)
	if err != nil {
		return g, err
	}
	rows, err := tx.QueryContext(ctx, `SELECT p.id,p.connection_id,p.code,p.name,p.type,p.unit,p.enabled,p.archived,p.version,p.device_label
		FROM trend_group_points gp JOIN points p ON p.id=gp.point_id WHERE gp.group_id=? ORDER BY gp.position`, id)
	if err != nil {
		return g, err
	}
	for rows.Next() {
		var p trendPoint
		if err = rows.Scan(&p.ID, &p.ConnectionID, &p.Code, &p.Name, &p.Type, &p.Unit, &p.Enabled, &p.Archived, &p.Version, &p.DeviceLabel); err != nil {
			break
		}
		g.Points = append(g.Points, p)
	}
	if err == nil {
		err = rows.Err()
	}
	rows.Close()
	if err != nil {
		return g, err
	}
	return g, tx.Commit()
}

// RegisterTrendGroups must be mounted on the authenticated CSRF-protected
// admin group. Updates/deletes use optimistic versions and transactionally
// replace the point set, leaving the old group untouched on invalid input.
func RegisterTrendGroups(r *gin.RouterGroup, db *sql.DB) {
	r.GET("/trend-groups", func(c *gin.Context) {
		rows, err := db.QueryContext(c.Request.Context(), "SELECT id,name,description,version FROM trend_groups ORDER BY name COLLATE NOCASE,id LIMIT 201")
		if err != nil {
			trendError(c, 500, "INTERNAL_ERROR", "读取趋势组失败")
			return
		}
		groups := []trendGroup{}
		for rows.Next() {
			var g trendGroup
			g.Points = []trendPoint{}
			if err = rows.Scan(&g.ID, &g.Name, &g.Description, &g.Version); err != nil {
				break
			}
			groups = append(groups, g)
		}
		if err == nil {
			err = rows.Err()
		}
		rows.Close()
		if err != nil {
			trendError(c, 500, "INTERNAL_ERROR", "读取趋势组失败")
			return
		}
		if len(groups) > 200 {
			trendError(c, 500, "INTERNAL_ERROR", "趋势组数量超过支持上限")
			return
		}
		trendSuccess(c, gin.H{"items": groups})
	})
	r.GET("/trend-groups/:id", func(c *gin.Context) {
		if !trendID.MatchString(c.Param("id")) {
			trendError(c, 400, "VALIDATION_ERROR", "趋势组标识无效")
			return
		}
		g, err := readTrendGroup(c.Request.Context(), db, c.Param("id"))
		if errors.Is(err, sql.ErrNoRows) {
			trendError(c, 404, "NOT_FOUND", "趋势组不存在")
			return
		}
		if err != nil {
			trendError(c, 500, "INTERNAL_ERROR", "读取趋势组失败")
			return
		}
		trendSuccess(c, g)
	})
	r.POST("/trend-groups", func(c *gin.Context) {
		var v trendInput
		if c.ShouldBindJSON(&v) != nil || !validTrendInput(v) || len(v.PointIDs) != 0 {
			trendError(c, 400, "VALIDATION_ERROR", "趋势组名称或描述无效")
			return
		}
		var raw [16]byte
		if _, err := rand.Read(raw[:]); err != nil {
			trendError(c, 500, "INTERNAL_ERROR", "创建趋势组失败")
			return
		}
		id := hex.EncodeToString(raw[:])
		now := time.Now().UnixMilli()
		result, err := db.ExecContext(c.Request.Context(), `INSERT INTO trend_groups(id,name,description,version,created_ms,updated_ms) SELECT ?,?,?,1,?,? WHERE (SELECT COUNT(*) FROM trend_groups)<200`, id, strings.TrimSpace(v.Name), strings.TrimSpace(v.Description), now, now)
		if err != nil {
			trendError(c, 500, "INTERNAL_ERROR", "创建趋势组失败")
			return
		}
		n, err := result.RowsAffected()
		if err != nil || n != 1 {
			trendError(c, 409, "CONFLICT", "趋势组数量已达上限")
			return
		}
		trendSuccess(c, trendGroup{ID: id, Name: strings.TrimSpace(v.Name), Description: strings.TrimSpace(v.Description), Version: 1, Points: []trendPoint{}})
	})
	r.PUT("/trend-groups/:id", func(c *gin.Context) {
		id := c.Param("id")
		var v trendInput
		if !trendID.MatchString(id) || c.ShouldBindJSON(&v) != nil || !validTrendInput(v) || v.ExpectedVersion < 1 {
			trendError(c, 400, "VALIDATION_ERROR", "趋势组参数无效")
			return
		}
		tx, err := db.BeginTx(c.Request.Context(), nil)
		if err != nil {
			trendError(c, 500, "INTERNAL_ERROR", "保存趋势组失败")
			return
		}
		defer tx.Rollback()
		var version int64
		err = tx.QueryRowContext(c.Request.Context(), "SELECT version FROM trend_groups WHERE id=?", id).Scan(&version)
		if errors.Is(err, sql.ErrNoRows) {
			trendError(c, 404, "NOT_FOUND", "趋势组不存在")
			return
		}
		if err != nil {
			trendError(c, 500, "INTERNAL_ERROR", "保存趋势组失败")
			return
		}
		if version != v.ExpectedVersion {
			trendError(c, 409, "CONFLICT", "趋势组已被修改，请重新加载")
			return
		}
		for _, pointID := range v.PointIDs {
			var exists int
			err = tx.QueryRowContext(c.Request.Context(), "SELECT 1 FROM points WHERE id=?", pointID).Scan(&exists)
			if errors.Is(err, sql.ErrNoRows) {
				trendError(c, 400, "VALIDATION_ERROR", "所选测点不存在，请重新选择")
				return
			}
			if err != nil {
				trendError(c, 500, "INTERNAL_ERROR", "读取测点失败")
				return
			}
		}
		_, err = tx.ExecContext(c.Request.Context(), "UPDATE trend_groups SET name=?,description=?,version=version+1,updated_ms=? WHERE id=?", strings.TrimSpace(v.Name), strings.TrimSpace(v.Description), time.Now().UnixMilli(), id)
		if err == nil {
			_, err = tx.ExecContext(c.Request.Context(), "DELETE FROM trend_group_points WHERE group_id=?", id)
		}
		for i, pointID := range v.PointIDs {
			if err != nil {
				break
			}
			_, err = tx.ExecContext(c.Request.Context(), "INSERT INTO trend_group_points(group_id,point_id,position) VALUES(?,?,?)", id, pointID, i)
		}
		if err != nil || tx.Commit() != nil {
			trendError(c, 500, "INTERNAL_ERROR", "保存趋势组失败")
			return
		}
		g, err := readTrendGroup(c.Request.Context(), db, id)
		if err != nil {
			trendError(c, 500, "INTERNAL_ERROR", "读取趋势组失败")
			return
		}
		trendSuccess(c, g)
	})
	r.DELETE("/trend-groups/:id", func(c *gin.Context) {
		id := c.Param("id")
		var v struct {
			ExpectedVersion int64 `json:"expectedVersion"`
		}
		if !trendID.MatchString(id) || c.ShouldBindJSON(&v) != nil || v.ExpectedVersion < 1 {
			trendError(c, 400, "VALIDATION_ERROR", "趋势组参数无效")
			return
		}
		result, err := db.ExecContext(c.Request.Context(), "DELETE FROM trend_groups WHERE id=? AND version=?", id, v.ExpectedVersion)
		if err != nil {
			trendError(c, 500, "INTERNAL_ERROR", "删除趋势组失败")
			return
		}
		n, err := result.RowsAffected()
		if err != nil {
			trendError(c, 500, "INTERNAL_ERROR", "删除趋势组失败")
			return
		}
		if n == 0 {
			trendError(c, 409, "CONFLICT", "趋势组已更改或不存在，请重新加载")
			return
		}
		trendSuccess(c, gin.H{"deleted": true})
	})
}
