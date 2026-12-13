package scada

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"

	"github.com/gin-gonic/gin"
	"mini-scada/internal/assets"
)

type manualBindingRequest struct {
	ExpectedVersion int             `json:"expectedVersion"`
	ObjectID        string          `json:"objectId"`
	PointID         string          `json:"pointId"`
	Property        string          `json:"property"`
	Op              string          `json:"op"`
	Params          json.RawMessage `json:"params,omitempty"`
}

// Escaped JSON can use six bytes per UTF-16 code unit. 384 KiB accommodates
// the full 128-entry enum contract, while the envelope is bounded separately.
const maxManualBindingParamsBytes = 384 << 10
const maxManualBindingRequestBytes = 512 << 10

// AddManualBinding changes only one explicitly named property of a saved draft.
// Existing bindings are never replaced implicitly.
func (s Service) AddManualBinding(screenID string, p manualBindingRequest) (string, error) {
	if !idPattern.MatchString(screenID) || !idPattern.MatchString(p.PointID) || p.ObjectID == "" || len(p.ObjectID) > 256 || p.ExpectedVersion < 1 {
		return "", errors.New("invalid binding selection")
	}
	op, params, requiredType, e := manualParameters(p)
	if e != nil {
		return "", e
	}
	raw, sourceVersion, version, e := s.DraftVersion(screenID)
	if e != nil {
		return "", e
	}
	if version != p.ExpectedVersion {
		return "", ErrConflict
	}
	var doc map[string]json.RawMessage
	if json.Unmarshal(raw, &doc) != nil {
		return "", errors.New("invalid scene")
	}
	var objects []map[string]json.RawMessage
	if json.Unmarshal(doc["objects"], &objects) != nil {
		return "", errors.New("invalid objects")
	}
	found := false
	for _, object := range objects {
		var id, typ string
		_ = json.Unmarshal(object["id"], &id)
		if id != p.ObjectID {
			continue
		}
		if found {
			return "", errors.New("ambiguous object")
		}
		found = true
		if json.Unmarshal(object["type"], &typ) != nil {
			return "", errors.New("invalid object type")
		}
		if !manualPropertySupported(p.Property, typ, object["geometry"]) {
			return "", errors.New("object does not support binding property")
		}
		var bindings []json.RawMessage
		if data := object["bindings"]; len(data) > 0 && string(data) != "null" && json.Unmarshal(data, &bindings) != nil {
			return "", errors.New("invalid existing bindings")
		}
		for _, b := range bindings {
			var existing struct {
				Property string `json:"property"`
			}
			if json.Unmarshal(b, &existing) != nil {
				return "", errors.New("invalid existing binding")
			}
			if existing.Property == p.Property || (p.Property == "text" && existing.Property == "value") {
				return "", errors.New("object property already has a binding")
			}
		}
		binding := map[string]any{"property": p.Property, "op": op, "pointIds": []string{p.PointID}}
		if len(params) > 0 {
			binding["params"] = params
		}
		encoded, _ := json.Marshal(binding)
		bindings = append(bindings, encoded)
		object["bindings"], _ = json.Marshal(bindings)
	}
	if !found {
		return "", errors.New("selected object does not exist")
	}
	doc["objects"], e = json.Marshal(objects)
	if e != nil {
		return "", e
	}
	next, e := json.Marshal(doc)
	if e != nil {
		return "", e
	}
	images, e := listVersionImages(context.Background(), s.DB, sourceVersion)
	if e != nil {
		return "", e
	}
	previews := []assets.Image{}
	for _, img := range images {
		if img.kind == "preview" {
			previews = append(previews, assets.Image{Hash: img.hash, MIME: img.mime, Size: img.size})
		}
	}
	return s.saveDraftWithPoint(screenID, p.ExpectedVersion, next, previews, p.PointID, requiredType)
}

func registerManualBindings(group *gin.RouterGroup, s Service) {
	registerManualRemovals(group, s)
	group.POST("/screens/:id/bindings", func(c *gin.Context) {
		c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, maxManualBindingRequestBytes)
		var p manualBindingRequest
		decoder := json.NewDecoder(c.Request.Body)
		decoder.DisallowUnknownFields()
		if decoder.Decode(&p) != nil || decoder.Decode(&struct{}{}) != io.EOF {
			c.JSON(400, gin.H{"error": gin.H{"code": "VALIDATION_ERROR", "message": "绑定参数无效"}})
			return
		}
		id, e := s.AddManualBinding(c.Param("id"), p)
		if e != nil {
			writeFailure(c, e)
			return
		}
		c.JSON(200, gin.H{"data": gin.H{"versionId": id, "screenId": c.Param("id"), "screenVersion": p.ExpectedVersion + 1}, "requestId": c.GetString("requestId")})
	})
}
