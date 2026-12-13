package importer

import (
	"database/sql"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"time"

	"github.com/gin-gonic/gin"
	"mini-scada/internal/scada"
	"mini-scada/internal/storage/importcommit"
	"mini-scada/internal/storage/imports"
	"mini-scada/internal/storage/staging"
)

// mappingAction is one entry of a batch mapping request.
type mappingAction struct {
	CandidateID string `json:"candidateId"`
	Action      string `json:"action"`
	ObjectID    string `json:"objectId,omitempty"`
	Property    string `json:"property,omitempty"`
	PointID     string `json:"pointId,omitempty"`
}

// registerMappingBatch applies many confirm/revoke actions in one transaction.
// It exists so an operator can confirm a selected set of candidates without a
// version bump (and a partial write) per candidate; any invalid action aborts
// the whole batch.
func registerMappingBatch(group *gin.RouterGroup, db *sql.DB, dataDir string) {
	group.POST("/imports/:id/mappings/batch", func(c *gin.Context) {
		select {
		case mappingWorker <- struct{}{}:
			defer func() { <-mappingWorker }()
		default:
			stageErr(c, 429, "IMPORT_BUSY", "映射操作繁忙，请稍后重试")
			return
		}
		batchID := c.Param("id")
		c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, 64<<10)
		var req struct {
			ExpectedVersion int             `json:"expectedVersion"`
			Actions         []mappingAction `json:"actions"`
		}
		dec := json.NewDecoder(c.Request.Body)
		dec.DisallowUnknownFields()
		if dec.Decode(&req) != nil || dec.Decode(&struct{}{}) != io.EOF || !staging.ValidID(batchID) || req.ExpectedVersion < 1 || req.ExpectedVersion > maxSafeVersion || len(req.Actions) < 1 || len(req.Actions) > 100 {
			stageErr(c, 400, "IMPORT_INVALID", "批量映射参数无效")
			return
		}
		seen := map[string]bool{}
		for _, action := range req.Actions {
			if !staging.ValidID(action.CandidateID) || seen[action.CandidateID] || (action.Action != "confirm" && action.Action != "revoke") || (action.Action == "revoke" && (action.ObjectID != "" || action.Property != "" || action.PointID != "")) {
				stageErr(c, 400, "IMPORT_INVALID", "批量映射动作无效或候选重复")
				return
			}
			seen[action.CandidateID] = true
		}
		meta, err := importcommit.SelectBatchMeta(c.Request.Context(), db, batchID)
		if err != nil {
			stageErr(c, 404, "NOT_FOUND", "批次不存在")
			return
		}
		kind, mode, status, version := meta.Kind, meta.Mode, meta.Status, meta.Version
		if version != req.ExpectedVersion || kind != "MGP" || mode != "editable" || status != "staged" {
			stageErr(c, 409, "CONFLICT", "暂存批次、模式或版本已变化")
			return
		}
		ctx := c.Request.Context()
		// Resolve every candidate to its staged screen and cache scenes per screen.
		type candidateInfo struct {
			screenID string
			hash     string
		}
		info := map[string]candidateInfo{}
		for _, action := range req.Actions {
			state, err := importcommit.SelectCandidateScreenState(ctx, db, action.CandidateID, batchID)
			if err != nil || state.Status != "staged" {
				stageErr(c, 409, "CONFLICT", "候选或暂存画面已变化")
				return
			}
			info[action.CandidateID] = candidateInfo{screenID: state.ScreenID, hash: state.StagingKey}
		}
		scenes := map[string]*scada.Scene{}
		root, err := staging.Root(dataDir)
		if err != nil {
			stageErr(c, 500, "INTERNAL_ERROR", "暂存目录不可用")
			return
		}
		for _, action := range req.Actions {
			entry := info[action.CandidateID]
			if action.Action != "confirm" {
				continue
			}
			if _, ok := scenes[entry.screenID]; ok {
				continue
			}
			_, scene, err := readStagedScene(root, batchID, entry.screenID, entry.hash)
			if err != nil || scene.Mode != mode {
				stageErr(c, 409, "CONFLICT", "暂存画面不可用或已损坏")
				return
			}
			scenes[entry.screenID] = scene
		}
		tx, err := db.BeginTx(ctx, nil)
		if err != nil {
			stageErr(c, 500, "INTERNAL_ERROR", "保存映射失败")
			return
		}
		defer tx.Rollback()
		n, err := importcommit.UpdateBatchVersionEditable(ctx, tx, time.Now().UTC().UnixMilli(), batchID, req.ExpectedVersion)
		if err != nil {
			stageErr(c, 409, "CONFLICT", "映射操作与其他修改冲突，请重新读取")
			return
		}
		if n != 1 {
			stageErr(c, 409, "CONFLICT", "批次状态或版本已变化")
			return
		}
		existing, err := importcommit.CountMappingsForBatch(ctx, tx, batchID)
		if err != nil {
			stageErr(c, 500, "INTERNAL_ERROR", "保存映射失败")
			return
		}
		usedCandidate := map[string]bool{}
		usedTarget := map[string]bool{}
		results := make([]gin.H, 0, len(req.Actions))
		for _, action := range req.Actions {
			entry := info[action.CandidateID]
			// Re-check the staging key inside the transaction so a concurrent
			// staging change cannot be mapped.
			currentHash, err := importcommit.SelectCandidateScreenStagingKey(ctx, tx, action.CandidateID, entry.screenID, batchID)
			if err != nil || currentHash != entry.hash {
				stageErr(c, 409, "CONFLICT", "候选或暂存画面已变化")
				return
			}
			if action.Action == "revoke" {
				n, err := importcommit.DeleteMappingsByCandidate(ctx, tx, action.CandidateID)
				if err != nil {
					stageErr(c, 500, "INTERNAL_ERROR", "撤销映射失败")
					return
				}
				if n != 1 {
					stageErr(c, 409, "CONFLICT", "候选没有唯一的已确认映射")
					return
				}
				if err = importcommit.UpdateCandidateStatusBumpVersion(ctx, tx, "pending", action.CandidateID); err != nil {
					stageErr(c, 500, "INTERNAL_ERROR", "保存映射失败")
					return
				}
				results = append(results, gin.H{"candidateId": action.CandidateID, "action": "revoke"})
				continue
			}
			m := confirmedMapping{CandidateID: action.CandidateID, ObjectID: action.ObjectID, Property: action.Property, PointID: action.PointID}
			if usedCandidate[m.CandidateID] || usedTarget[entry.screenID+"\x00"+m.ObjectID+"\x00"+m.Property] {
				stageErr(c, 409, "CONFLICT", "批量动作内部存在重复候选或目标")
				return
			}
			if _, err = checkedMappingOp(ctx, tx, findMappingObject(scenes[entry.screenID], m.ObjectID), m); err != nil {
				stageErr(c, 400, "IMPORT_INVALID", "目标图元、属性或测点类型不兼容")
				return
			}
			count, err := importcommit.CountMappingConflicts(ctx, tx, batchID, m.CandidateID, entry.screenID, m.ObjectID, m.Property)
			if err != nil || count != 0 {
				stageErr(c, 409, "CONFLICT", "候选或目标属性已有映射，请先撤销")
				return
			}
			if existing >= maxConfirmedMappings {
				stageErr(c, 400, "IMPORT_INVALID", "确认映射数量超限")
				return
			}
			if err = importcommit.InsertMapping(ctx, tx, importcommit.ConfirmedMapping{CandidateID: m.CandidateID, ObjectID: m.ObjectID, Property: m.Property, PointID: m.PointID}, time.Now().UTC().UnixMilli()); err != nil {
				stageErr(c, 409, "CONFLICT", "映射保存失败，请重新读取")
				return
			}
			if err = importcommit.UpdateCandidateStatusBumpVersion(ctx, tx, "confirmed", m.CandidateID); err != nil {
				stageErr(c, 500, "INTERNAL_ERROR", "保存映射失败")
				return
			}
			usedCandidate[m.CandidateID] = true
			usedTarget[entry.screenID+"\x00"+m.ObjectID+"\x00"+m.Property] = true
			existing++
			results = append(results, gin.H{"candidateId": m.CandidateID, "action": "confirm", "mapping": m})
		}
		if err = tx.Commit(); err != nil {
			stageErr(c, 500, "INTERNAL_ERROR", "保存映射失败")
			return
		}
		c.Header("Cache-Control", "no-store")
		c.JSON(200, gin.H{"data": gin.H{"version": req.ExpectedVersion + 1, "results": results}, "requestId": c.GetString("requestId")})
	})
}

// registerImportReport exposes a read-only staging report: candidate status per
// screen, diagnostics by severity and code, and the unresolved candidates that
// still need a manual decision.
func registerImportReport(group *gin.RouterGroup, db *sql.DB) {
	group.GET("/imports/:id/report", func(c *gin.Context) {
		batchID := c.Param("id")
		if !staging.ValidID(batchID) {
			stageErr(c, 400, "IMPORT_INVALID", "批次 ID 无效")
			return
		}
		ctx := c.Request.Context()
		meta, err := importcommit.SelectBatchMeta(ctx, db, batchID)
		if errors.Is(err, sql.ErrNoRows) {
			stageErr(c, 404, "NOT_FOUND", "批次不存在")
			return
		}
		if err != nil {
			stageErr(c, 500, "INTERNAL_ERROR", "读取报告失败")
			return
		}
		kind, mode, status, version := meta.Kind, meta.Mode, meta.Status, meta.Version
		screenCounts, err := importcommit.ListScreenCandidateCounts(ctx, db, batchID)
		if err != nil {
			stageErr(c, 500, "INTERNAL_ERROR", "读取报告失败")
			return
		}
		screens := make([]gin.H, 0, len(screenCounts))
		var total, confirmed, pendingCandidates int
		for _, screen := range screenCounts {
			total += screen.Total
			confirmed += screen.Confirmed
			pendingCandidates += screen.Pending
			screens = append(screens, gin.H{"id": screen.ID, "name": screen.Name, "sourcePath": screen.SourcePath, "status": screen.Status, "candidates": screen.Total, "confirmed": screen.Confirmed, "pending": screen.Pending})
		}
		bySeverity := gin.H{}
		byCode := make([]gin.H, 0)
		counts, err := imports.CountsBySeverityCode(ctx, db, batchID)
		if err != nil {
			stageErr(c, 500, "INTERNAL_ERROR", "读取报告失败")
			return
		}
		for _, item := range counts {
			var current int
			if v, ok := bySeverity[item.Severity]; ok {
				current, _ = v.(int)
			}
			bySeverity[item.Severity] = current + item.Count
			byCode = append(byCode, gin.H{"severity": item.Severity, "code": item.Code, "count": item.Count})
		}
		unresolved := make([]gin.H, 0)
		unresolvedTruncated := false
		pendingCandidatesList, err := importcommit.ListPendingCandidates(ctx, db, batchID, 501)
		if err != nil {
			stageErr(c, 500, "INTERNAL_ERROR", "读取报告失败")
			return
		}
		for _, candidate := range pendingCandidatesList {
			if len(unresolved) >= 500 {
				unresolvedTruncated = true
				break
			}
			unresolved = append(unresolved, gin.H{"candidateId": candidate.ID, "name": candidate.Name, "screen": candidate.ScreenName, "sourceObjectId": candidate.SourceObjectID, "rawExpression": candidate.RawExpression, "confidence": candidate.Confidence, "x": candidate.X, "y": candidate.Y})
		}
		mappings, err := importcommit.CountMappingsForBatch(ctx, db, batchID)
		if err != nil {
			stageErr(c, 500, "INTERNAL_ERROR", "读取报告失败")
			return
		}
		c.Header("Cache-Control", "no-store")
		c.JSON(200, gin.H{"data": gin.H{
			"batch":       gin.H{"id": batchID, "kind": kind, "mode": mode, "status": status, "version": version},
			"screens":     screens,
			"candidates":  gin.H{"total": total, "confirmed": confirmed, "pending": pendingCandidates},
			"mappings":    mappings,
			"diagnostics": gin.H{"bySeverity": bySeverity, "byCode": byCode},
			"unresolved":  gin.H{"items": unresolved, "truncated": unresolvedTruncated},
		}, "requestId": c.GetString("requestId")})
	})
}
