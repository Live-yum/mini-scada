package importer

import (
	"database/sql"
	"encoding/json"
	"errors"

	"github.com/gin-gonic/gin"
	"mini-scada/internal/storage/importcommit"
	"mini-scada/internal/storage/imports"
	"mini-scada/internal/storage/staging"
)

type stagedStatusScreen struct {
	ID          string       `json:"id"`
	SourcePath  string       `json:"sourcePath"`
	Name        string       `json:"name"`
	Status      string       `json:"status"`
	ObjectCount int          `json:"objectCount"`
	Diagnostics []Diagnostic `json:"diagnostics"`
	hash        string
}

func registerStagedStatus(group *gin.RouterGroup, db *sql.DB, dataDir string) {
	group.GET("/imports", func(c *gin.Context) {
		batches, e := importcommit.ListStagedBatches(c.Request.Context(), db, 101)
		if e != nil {
			stageErr(c, 500, "INTERNAL_ERROR", "读取导入批次失败")
			return
		}
		items := []gin.H{}
		for _, batch := range batches {
			items = append(items, gin.H{"id": batch.ID, "kind": batch.Kind, "mode": batch.Mode, "status": batch.Status, "version": batch.Version, "createdMs": batch.CreatedMS})
		}
		truncated := len(items) > 100
		if truncated {
			items = items[:100]
		}
		c.JSON(200, gin.H{"data": gin.H{"items": items, "truncated": truncated}, "requestId": c.GetString("requestId")})
	})
	group.GET("/imports/:id", func(c *gin.Context) {
		id := c.Param("id")
		if !staging.ValidID(id) {
			stageErr(c, 400, "IMPORT_INVALID", "批次 ID 无效")
			return
		}
		batch, e := importcommit.SelectBatchStatus(c.Request.Context(), db, id)
		kind, mode, status, version, created := batch.Kind, batch.Mode, batch.Status, batch.Version, batch.CreatedMS
		if errors.Is(e, sql.ErrNoRows) {
			stageErr(c, 404, "NOT_FOUND", "导入批次不存在")
			return
		}
		if e != nil {
			stageErr(c, 500, "INTERNAL_ERROR", "读取导入批次失败")
			return
		}
		screenRows, e := importcommit.ListStagedScreenStatuses(c.Request.Context(), db, id, 101)
		if e != nil {
			stageErr(c, 500, "INTERNAL_ERROR", "读取导入画面失败")
			return
		}
		screens := make([]stagedStatusScreen, 0, len(screenRows))
		for _, row := range screenRows {
			screens = append(screens, stagedStatusScreen{ID: row.ID, SourcePath: row.SourcePath, Name: row.Name, Status: row.Status, Diagnostics: []Diagnostic{}, hash: row.StagingKey})
		}
		if len(screens) > 100 {
			stageErr(c, 500, "INTERNAL_ERROR", "导入画面状态无效")
			return
		}
		root := ""
		if status == "staged" {
			root, e = staging.Root(dataDir)
			if e != nil {
				stageErr(c, 500, "INTERNAL_ERROR", "暂存目录不可用")
				return
			}
		}
		for i := range screens {
			if status == "staged" {
				_, scene, err := readStagedScene(root, id, screens[i].ID, screens[i].hash)
				if err != nil {
					stageErr(c, 409, "CONFLICT", "暂存画面已损坏或不可用")
					return
				}
				screens[i].ObjectCount = len(scene.Objects)
			}
		}
		diags, e := imports.ListBatch(c.Request.Context(), db, id, 100001)
		if e != nil {
			stageErr(c, 500, "INTERNAL_ERROR", "读取导入诊断失败")
			return
		}
		if len(diags) > 100000 {
			stageErr(c, 413, "LIMIT_EXCEEDED", "导入诊断超过读取上限")
			return
		}
		byID := map[string]int{}
		for i := range screens {
			byID[screens[i].ID] = i
		}
		batchDiags := []Diagnostic{}
		for _, item := range diags {
			d := Diagnostic{Severity: item.Severity, Code: item.Code, Message: item.Message}
			if item.DetailsJSON != "" && item.DetailsJSON != "{}" && json.Valid([]byte(item.DetailsJSON)) {
				d.Details = json.RawMessage(item.DetailsJSON)
			}
			if item.SourceObjectID != nil {
				d.SourceObjectID = *item.SourceObjectID
			}
			if item.ImportScreenID != nil {
				if index, ok := byID[*item.ImportScreenID]; ok {
					screens[index].Diagnostics = append(screens[index].Diagnostics, d)
				}
			} else {
				batchDiags = append(batchDiags, d)
			}
		}
		c.JSON(200, gin.H{"data": gin.H{"id": id, "kind": kind, "mode": mode, "status": status, "version": version, "createdMs": created, "screens": screens, "diagnostics": batchDiags}, "requestId": c.GetString("requestId")})
	})
}
