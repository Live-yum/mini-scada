package importer

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"time"

	"github.com/gin-gonic/gin"
	"mini-scada/internal/scada"
	"mini-scada/internal/storage/importcommit"
	"mini-scada/internal/storage/staging"
)

const maxConfirmedMappings = 1000
const maxSafeVersion = 9007199254740990

var mappingWorker = make(chan struct{}, 1)

type confirmedMapping struct {
	CandidateID string `json:"-"`
	ObjectID    string `json:"objectId"`
	Property    string `json:"property"`
	PointID     string `json:"pointId"`
}

type mappingRequest struct {
	ExpectedVersion int    `json:"expectedVersion"`
	CandidateID     string `json:"candidateId"`
	Action          string `json:"action"`
	ObjectID        string `json:"objectId,omitempty"`
	Property        string `json:"property,omitempty"`
	PointID         string `json:"pointId,omitempty"`
}

func findMappingObject(scene *scada.Scene, id string) *scada.Object {
	for i := range scene.Objects {
		if scene.Objects[i].ID == id {
			return &scene.Objects[i]
		}
	}
	return nil
}

func checkedMappingOp(ctx context.Context, tx *sql.Tx, object *scada.Object, m confirmedMapping) (string, error) {
	if !staging.ValidID(m.PointID) || m.ObjectID == "" || len(m.ObjectID) > 256 || (m.Property != "text" && m.Property != "visible") {
		return "", errors.New("invalid mapping selection")
	}
	if object == nil || object.ID != m.ObjectID || len(object.Bindings) != 0 {
		return "", errors.New("selected object is unavailable or already bound")
	}
	typ, err := pointType(ctx, tx, m.PointID)
	if err != nil {
		return "", errors.New("selected point is unavailable")
	}
	return scada.BasicManualBindingOp(m.Property, object.Type, object.Geometry, typ)
}

func registerMappings(group *gin.RouterGroup, db *sql.DB, dataDir string) {
	group.POST("/imports/:id/mappings", func(c *gin.Context) {
		select {
		case mappingWorker <- struct{}{}:
			defer func() { <-mappingWorker }()
		default:
			stageErr(c, 429, "IMPORT_BUSY", "映射操作繁忙，请稍后重试")
			return
		}
		batchID := c.Param("id")
		c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, 4096)
		var req mappingRequest
		dec := json.NewDecoder(c.Request.Body)
		dec.DisallowUnknownFields()
		if dec.Decode(&req) != nil || dec.Decode(&struct{}{}) != io.EOF || !staging.ValidID(batchID) || !staging.ValidID(req.CandidateID) || req.ExpectedVersion < 1 || req.ExpectedVersion > maxSafeVersion || (req.Action != "confirm" && req.Action != "revoke") || (req.Action == "revoke" && (req.ObjectID != "" || req.Property != "" || req.PointID != "")) {
			stageErr(c, 400, "IMPORT_INVALID", "映射参数无效")
			return
		}
		candidate, err := importcommit.SelectMappingCandidate(c.Request.Context(), db, req.CandidateID, batchID)
		screenID, hash, mode, version := candidate.ScreenID, candidate.StagingKey, candidate.Mode, candidate.Version
		if err != nil || version != req.ExpectedVersion || mode != "editable" {
			stageErr(c, 409, "CONFLICT", "暂存批次、候选或版本已变化，或模式不支持映射")
			return
		}
		var scene *scada.Scene
		if req.Action == "confirm" {
			root, err := staging.Root(dataDir)
			if err == nil {
				_, scene, err = readStagedScene(root, batchID, screenID, hash)
			}
			if err != nil || scene.Mode != mode {
				stageErr(c, 409, "CONFLICT", "暂存画面不可用或已损坏")
				return
			}
		}
		tx, err := db.BeginTx(c.Request.Context(), nil)
		if err != nil {
			stageErr(c, 500, "INTERNAL_ERROR", "保存映射失败")
			return
		}
		defer tx.Rollback()
		n, err := importcommit.UpdateBatchVersionEditable(c.Request.Context(), tx, time.Now().UTC().UnixMilli(), batchID, req.ExpectedVersion)
		if err != nil {
			stageErr(c, 409, "CONFLICT", "映射操作与其他修改冲突，请重新读取")
			return
		}
		if n != 1 {
			stageErr(c, 409, "CONFLICT", "批次状态或版本已变化")
			return
		}
		currentHash, err := importcommit.SelectCandidateScreenStagingKey(c.Request.Context(), tx, req.CandidateID, screenID, batchID)
		if err != nil || currentHash != hash {
			stageErr(c, 409, "CONFLICT", "候选或暂存画面已变化")
			return
		}
		var mapping any
		if req.Action == "revoke" {
			count, err := importcommit.DeleteMappingsByCandidate(c.Request.Context(), tx, req.CandidateID)
			if err != nil {
				stageErr(c, 500, "INTERNAL_ERROR", "撤销映射失败")
				return
			}
			if count != 1 {
				stageErr(c, 409, "CONFLICT", "候选没有唯一的已确认映射")
				return
			}
		} else {
			m := confirmedMapping{CandidateID: req.CandidateID, ObjectID: req.ObjectID, Property: req.Property, PointID: req.PointID}
			if _, err = checkedMappingOp(c.Request.Context(), tx, findMappingObject(scene, m.ObjectID), m); err != nil {
				stageErr(c, 400, "IMPORT_INVALID", "目标图元、属性或测点类型不兼容")
				return
			}
			count, err := importcommit.CountMappingConflicts(c.Request.Context(), tx, batchID, req.CandidateID, screenID, m.ObjectID, m.Property)
			if err != nil || count != 0 {
				stageErr(c, 409, "CONFLICT", "候选或目标属性已有映射，请先撤销")
				return
			}
			if count, err = importcommit.CountMappingsForBatch(c.Request.Context(), tx, batchID); err != nil || count >= maxConfirmedMappings {
				stageErr(c, 400, "IMPORT_INVALID", "确认映射数量超限")
				return
			}
			if err = importcommit.InsertMapping(c.Request.Context(), tx, importcommit.ConfirmedMapping{CandidateID: m.CandidateID, ObjectID: m.ObjectID, Property: m.Property, PointID: m.PointID}, time.Now().UTC().UnixMilli()); err != nil {
				stageErr(c, 409, "CONFLICT", "映射保存失败，请重新读取")
				return
			}
			mapping = m
		}
		status := "pending"
		if req.Action == "confirm" {
			status = "confirmed"
		}
		if err = importcommit.UpdateCandidateStatusBumpVersion(c.Request.Context(), tx, status, req.CandidateID); err != nil || tx.Commit() != nil {
			stageErr(c, 500, "INTERNAL_ERROR", "映射保存失败，请重新读取")
			return
		}
		c.Header("Cache-Control", "no-store")
		c.JSON(200, gin.H{"data": gin.H{"version": req.ExpectedVersion + 1, "candidateId": req.CandidateID, "mapping": mapping}, "requestId": c.GetString("requestId")})
	})
}

// applyConfirmedMappings copies JSON rather than re-encoding Scene structs so
// unknown extensions stay inert and unchanged. The staged file is never edited.
func applyConfirmedMappings(ctx context.Context, tx *sql.Tx, screenID string, raw []byte, scene *scada.Scene) ([]byte, *scada.Scene, string, error) {
	mappings, err := importcommit.SelectConfirmedMappings(ctx, tx, screenID, maxConfirmedMappings+1)
	if err != nil {
		return nil, nil, "", err
	}
	if len(mappings) > maxConfirmedMappings {
		return nil, nil, "", errors.New("invalid mapping count")
	}
	if len(mappings) == 0 {
		sum := sha256.Sum256(raw)
		return raw, scene, hex.EncodeToString(sum[:]), nil
	}
	if scene.Mode != "editable" {
		return nil, nil, "", errors.New("unsupported mapping mode")
	}
	var doc map[string]json.RawMessage
	var objects []map[string]json.RawMessage
	if json.Unmarshal(raw, &doc) != nil || json.Unmarshal(doc["objects"], &objects) != nil {
		return nil, nil, "", errors.New("invalid staged scene")
	}
	byID := make(map[string]map[string]json.RawMessage, len(objects))
	typedByID := make(map[string]*scada.Object, len(scene.Objects))
	for i := range scene.Objects {
		typedByID[scene.Objects[i].ID] = &scene.Objects[i]
	}
	for _, object := range objects {
		var id string
		if json.Unmarshal(object["id"], &id) != nil {
			return nil, nil, "", errors.New("invalid object")
		}
		byID[id] = object
	}
	seenCandidates, seenProperties := map[string]bool{}, map[string]bool{}
	for _, selected := range mappings {
		m := confirmedMapping{CandidateID: selected.CandidateID, ObjectID: selected.ObjectID, Property: selected.Property, PointID: selected.PointID}
		key := m.ObjectID + "\x00" + m.Property
		if seenCandidates[m.CandidateID] || seenProperties[key] {
			return nil, nil, "", errors.New("duplicate mapping")
		}
		seenCandidates[m.CandidateID] = true
		seenProperties[key] = true
		op, err := checkedMappingOp(ctx, tx, typedByID[m.ObjectID], m)
		if err != nil {
			return nil, nil, "", err
		}
		object := byID[m.ObjectID]
		if object == nil {
			return nil, nil, "", errors.New("missing object")
		}
		var bindings []json.RawMessage
		if value := object["bindings"]; len(value) > 0 && string(value) != "null" && json.Unmarshal(value, &bindings) != nil {
			return nil, nil, "", errors.New("invalid bindings")
		}
		binding, err := json.Marshal(map[string]any{"property": m.Property, "op": op, "pointIds": []string{m.PointID}})
		if err != nil {
			return nil, nil, "", err
		}
		bindings = append(bindings, binding)
		object["bindings"], err = json.Marshal(bindings)
		if err != nil {
			return nil, nil, "", err
		}
	}
	doc["objects"], err = json.Marshal(objects)
	if err != nil {
		return nil, nil, "", err
	}
	next, err := json.Marshal(doc)
	if err != nil {
		return nil, nil, "", err
	}
	validated, err := scada.Validate(next)
	if err != nil {
		return nil, nil, "", err
	}
	sum := sha256.Sum256(next)
	return next, validated, hex.EncodeToString(sum[:]), nil
}
