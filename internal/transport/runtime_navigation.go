package transport

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"io"
	"math"
	"mini-scada/internal/scada"
	"net/url"
	"strings"
	"unicode/utf8"

	"github.com/gin-gonic/gin"
)

var errRuntimeNavigationUnavailable = errors.New("navigation is unavailable")

// runtimeJSONObject rejects duplicate keys; losing one before checking the
// action could hide an unsupported or different target from authorization.
func runtimeJSONObject(raw []byte) (map[string]json.RawMessage, error) {
	d := json.NewDecoder(bytes.NewReader(raw))
	token, err := d.Token()
	if err != nil || token != json.Delim('{') {
		return nil, errRuntimeNavigationUnavailable
	}
	result := make(map[string]json.RawMessage)
	for d.More() {
		key, err := d.Token()
		name, ok := key.(string)
		if err != nil || !ok {
			return nil, errRuntimeNavigationUnavailable
		}
		if _, exists := result[name]; exists {
			return nil, errRuntimeNavigationUnavailable
		}
		var value json.RawMessage
		if err = d.Decode(&value); err != nil {
			return nil, errRuntimeNavigationUnavailable
		}
		result[name] = value
	}
	if token, err = d.Token(); err != nil || token != json.Delim('}') {
		return nil, errRuntimeNavigationUnavailable
	}
	if _, err = d.Token(); !errors.Is(err, io.EOF) {
		return nil, errRuntimeNavigationUnavailable
	}
	return result, nil
}

// A present non-boolean value is untrusted, including JSON null.
func runtimeOptionalVisible(object map[string]json.RawMessage) (bool, bool) {
	raw, exists := object["visible"]
	if !exists {
		return true, true
	}
	switch string(bytes.TrimSpace(raw)) {
	case "true":
		return true, true
	case "false":
		return false, true
	default:
		return false, false
	}
}

// Resolve only an explicit single click action. The input supplies no target;
// the immutable source version and its derived link must agree.
func runtimeNavigationTarget(raw []byte, objectID string) (string, error) {
	return runtimeNavigationTargetWithVisibility(raw, objectID, nil)
}

// Dynamic visibility must be trusted and true for the selected object and
// every ancestor. The callback resolves only an existing, active bool point.
func runtimeNavigationVisible(object map[string]json.RawMessage, visible func(string) bool) bool {
	raw, exists := object["bindings"]
	if !exists {
		return true
	}
	var bindings []json.RawMessage
	if bytes.Equal(bytes.TrimSpace(raw), []byte("null")) || json.Unmarshal(raw, &bindings) != nil {
		return false
	}
	found := false
	for _, rawBinding := range bindings {
		binding, err := runtimeJSONObject(rawBinding)
		if err != nil {
			return false
		}
		var property string
		if json.Unmarshal(binding["property"], &property) != nil || property == "" {
			return false
		}
		if property != "visible" {
			continue
		}
		if found {
			return false
		}
		found = true
		for key := range binding {
			if key != "id" && key != "property" && key != "op" && key != "pointIds" && key != "params" && key != "badPolicy" {
				return false
			}
		}
		if rawID, ok := binding["id"]; ok {
			var id string
			trimmed := bytes.TrimSpace(rawID)
			if len(trimmed) == 0 || trimmed[0] != '"' || json.Unmarshal(trimmed, &id) != nil || len(id) > 256 {
				return false
			}
		}
		var op string
		var ids []string
		if json.Unmarshal(binding["op"], &op) != nil || op != "bool" || json.Unmarshal(binding["pointIds"], &ids) != nil || len(ids) != 1 || !runtimeIDPattern.MatchString(ids[0]) {
			return false
		}
		if rawParams, ok := binding["params"]; ok {
			params, err := runtimeJSONObject(rawParams)
			if err != nil || len(params) != 0 {
				return false
			}
		}
		if rawPolicy, ok := binding["badPolicy"]; ok {
			var policy string
			if json.Unmarshal(rawPolicy, &policy) != nil || policy != "placeholder" {
				return false
			}
		}
		if visible == nil || !visible(ids[0]) {
			return false
		}
	}
	return true
}

func runtimeNavigationTargetWithVisibility(raw []byte, objectID string, visiblePoint func(string) bool) (string, error) {
	actions, err := runtimeNavigationActions(raw, objectID, visiblePoint, false)
	return actions["click"], err
}

// The trigger-aware path accepts only explicit navigate actions, one per
// trigger. Both paths retain the same source visibility and ancestor checks.
func runtimeNavigationActions(raw []byte, objectID string, visiblePoint func(string) bool, allowDouble bool) (map[string]string, error) {
	if len(raw) == 0 || len(raw) > scada.MaxSceneBytes {
		return nil, errRuntimeNavigationUnavailable
	}
	scene, err := runtimeJSONObject(raw)
	if err != nil {
		return nil, err
	}
	var layers []json.RawMessage
	if json.Unmarshal(scene["layers"], &layers) != nil || len(layers) > 100000 {
		return nil, errRuntimeNavigationUnavailable
	}
	visibleLayers := make(map[string]bool, len(layers))
	for _, rawLayer := range layers {
		layer, err := runtimeJSONObject(rawLayer)
		if err != nil {
			return nil, errRuntimeNavigationUnavailable
		}
		var id string
		if json.Unmarshal(layer["id"], &id) != nil || id == "" {
			return nil, errRuntimeNavigationUnavailable
		}
		if _, exists := visibleLayers[id]; exists {
			return nil, errRuntimeNavigationUnavailable
		}
		visible, ok := runtimeOptionalVisible(layer)
		if !ok {
			return nil, errRuntimeNavigationUnavailable
		}
		visibleLayers[id] = visible
	}
	var objects []json.RawMessage
	if json.Unmarshal(scene["objects"], &objects) != nil || len(objects) > scada.MaxPublishedSceneObjects {
		return nil, errRuntimeNavigationUnavailable
	}
	byID := make(map[string]map[string]json.RawMessage, len(objects))
	for _, rawObject := range objects {
		object, err := runtimeJSONObject(rawObject)
		if err != nil {
			return nil, errRuntimeNavigationUnavailable
		}
		var id string
		if json.Unmarshal(object["id"], &id) != nil || id == "" {
			return nil, errRuntimeNavigationUnavailable
		}
		if _, exists := byID[id]; exists {
			return nil, errRuntimeNavigationUnavailable
		}
		byID[id] = object
	}
	selected := byID[objectID]
	if selected == nil {
		return nil, errRuntimeNavigationUnavailable
	}
	var typ string
	if json.Unmarshal(selected["type"], &typ) != nil || (typ != "rect" && typ != "ellipse" && typ != "text" && typ != "polyline" && typ != "image") {
		return nil, errRuntimeNavigationUnavailable
	}
	seen := make(map[string]bool)
	for id, object := objectID, selected; ; {
		if seen[id] || len(seen) >= 1000 {
			return nil, errRuntimeNavigationUnavailable
		}
		seen[id] = true
		visible, ok := runtimeOptionalVisible(object)
		var layerID string
		if !ok || !visible || !runtimeNavigationVisible(object, visiblePoint) || json.Unmarshal(object["layerId"], &layerID) != nil || !visibleLayers[layerID] {
			return nil, errRuntimeNavigationUnavailable
		}
		if rawStyle, exists := object["style"]; exists {
			style, err := runtimeJSONObject(rawStyle)
			if err != nil {
				return nil, errRuntimeNavigationUnavailable
			}
			if rawOpacity, exists := style["opacity"]; exists {
				var opacity float64
				trimmed := bytes.TrimSpace(rawOpacity)
				if len(trimmed) == 0 || (trimmed[0] != '-' && (trimmed[0] < '0' || trimmed[0] > '9')) || json.Unmarshal(trimmed, &opacity) != nil || math.IsNaN(opacity) || math.IsInf(opacity, 0) || opacity <= 0 || opacity > 1 {
					return nil, errRuntimeNavigationUnavailable
				}
			}
		}
		if id != objectID {
			if rawActions, exists := object["actions"]; exists {
				var parentActions []json.RawMessage
				if bytes.Equal(bytes.TrimSpace(rawActions), []byte("null")) || json.Unmarshal(rawActions, &parentActions) != nil || len(parentActions) != 0 {
					return nil, errRuntimeNavigationUnavailable
				}
			}
		}
		rawParent, exists := object["parentId"]
		if !exists || bytes.Equal(bytes.TrimSpace(rawParent), []byte("null")) {
			break
		}
		var parentID string
		if json.Unmarshal(rawParent, &parentID) != nil {
			return nil, errRuntimeNavigationUnavailable
		}
		if parentID == "" {
			break
		}
		id, object = parentID, byID[parentID]
		if object == nil {
			return nil, errRuntimeNavigationUnavailable
		}
	}
	var actions []json.RawMessage
	if json.Unmarshal(selected["actions"], &actions) != nil || len(actions) == 0 || len(actions) > 2 || (!allowDouble && len(actions) != 1) {
		return nil, errRuntimeNavigationUnavailable
	}
	targets := make(map[string]string, len(actions))
	for _, rawAction := range actions {
		action, err := runtimeJSONObject(rawAction)
		if err != nil || len(action) != 3 || action["type"] == nil || action["trigger"] == nil || action["targetScreenId"] == nil {
			return nil, errRuntimeNavigationUnavailable
		}
		var actionType, trigger, target string
		if json.Unmarshal(action["type"], &actionType) != nil || actionType != "navigate" ||
			json.Unmarshal(action["trigger"], &trigger) != nil || (trigger != "click" && !(allowDouble && trigger == "dblclick")) ||
			json.Unmarshal(action["targetScreenId"], &target) != nil || !runtimeIDPattern.MatchString(target) || targets[trigger] != "" {
			return nil, errRuntimeNavigationUnavailable
		}
		targets[trigger] = target
	}
	return targets, nil
}

// hook is only used by tests to exercise pointer changes between reads.
func queryRuntimeNavigation(ctx context.Context, db *sql.DB, slug, version, objectID string, hook func(), samples ...func(string) gin.H) (gin.H, error) {
	return resolveRuntimeNavigation(ctx, db, slug, version, objectID, "", hook, samples...)
}

func resolveRuntimeNavigation(ctx context.Context, db *sql.DB, slug, version, objectID, trigger string, hook func(), samples ...func(string) gin.H) (gin.H, error) {
	if trigger != "" && trigger != "click" && trigger != "dblclick" {
		return nil, errRuntimeNavigationUnavailable
	}
	var sourceRevision int64
	var raw string
	err := db.QueryRowContext(ctx, `SELECT s.version,v.scene_json FROM screens s JOIN screen_versions v ON v.id=s.published_version_id AND v.screen_id=s.id WHERE s.slug=? AND s.published_version_id=?`, slug, version).Scan(&sourceRevision, &raw)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, errRuntimeSceneChanged
	}
	if err != nil {
		return nil, err
	}
	visiblePoint := func(pointID string) bool {
		if len(samples) != 1 || samples[0] == nil {
			return false
		}
		var typ string
		if err := db.QueryRowContext(ctx, `SELECT type FROM points WHERE id=? AND archived=0`, pointID).Scan(&typ); err != nil || typ != "bool" {
			return false
		}
		sample := safeRuntimeDetailSample(pointID, typ, samples[0](pointID))
		value, ok := sample["value"].(bool)
		return sample["quality"] == "good" && ok && value
	}
	explicitTrigger := trigger != ""
	if !explicitTrigger {
		trigger = "click"
	}
	actions, err := runtimeNavigationActions([]byte(raw), objectID, visiblePoint, explicitTrigger)
	if err != nil {
		return nil, err
	}
	targetID := actions[trigger]
	if targetID == "" {
		return nil, errRuntimeNavigationUnavailable
	}
	// The link index is by object and target, not by trigger. It must agree
	// with the complete set of destinations in the same published revision.
	remaining := make(map[string]bool, len(actions))
	for _, id := range actions {
		remaining[id] = true
	}
	rows, err := db.QueryContext(ctx, `SELECT l.target_screen_id,t.slug,tv.id,t.version FROM version_links l LEFT JOIN screens t ON t.id=l.target_screen_id LEFT JOIN screen_versions tv ON tv.id=t.published_version_id AND tv.screen_id=t.id WHERE l.version_id=? AND l.object_id=? LIMIT 3`, version, objectID)
	if err != nil {
		return nil, err
	}
	var targetSlug, targetVersion sql.NullString
	var targetRevision sql.NullInt64
	for rows.Next() {
		var id, slug, version sql.NullString
		var revision sql.NullInt64
		if err = rows.Scan(&id, &slug, &version, &revision); err != nil {
			rows.Close()
			return nil, err
		}
		if !id.Valid || !remaining[id.String] {
			rows.Close()
			return nil, errRuntimeNavigationUnavailable
		}
		delete(remaining, id.String)
		if id.String == targetID {
			targetSlug, targetVersion, targetRevision = slug, version, revision
		}
	}
	err = rows.Err()
	rows.Close()
	if err != nil {
		return nil, err
	}
	if len(remaining) != 0 || !targetSlug.Valid || !runtimeSlugPattern.MatchString(targetSlug.String) || !targetVersion.Valid || !runtimeIDPattern.MatchString(targetVersion.String) || !targetRevision.Valid {
		return nil, errRuntimeNavigationUnavailable
	}
	if hook != nil {
		hook()
	}
	if checked, checkErr := runtimeNavigationActions([]byte(raw), objectID, visiblePoint, explicitTrigger); checkErr != nil || checked[trigger] != targetID {
		return nil, errRuntimeNavigationUnavailable
	}
	var exists int
	err = db.QueryRowContext(ctx, `SELECT 1 FROM screens src JOIN screens dst ON dst.id=? WHERE src.slug=? AND src.published_version_id=? AND src.version=? AND dst.slug=? AND dst.published_version_id=? AND dst.version=?`, targetID, slug, version, sourceRevision, targetSlug.String, targetVersion.String, targetRevision.Int64).Scan(&exists)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, errRuntimeSceneChanged
	}
	if err != nil {
		return nil, err
	}
	result := gin.H{"versionId": version, "objectId": objectID, "targetScreenId": targetID, "targetSlug": targetSlug.String, "targetVersionId": targetVersion.String}
	if explicitTrigger {
		result["trigger"] = trigger
	}
	return result, nil
}

func (s *server) runtimeNavigation(c *gin.Context) {
	c.Header("Cache-Control", "private, no-store")
	query, parseErr := url.ParseQuery(c.Request.URL.RawQuery)
	version, objectID, slug := query.Get("version"), query.Get("objectId"), c.Param("slug")
	trigger := query.Get("trigger")
	_, explicitTrigger := query["trigger"]
	validQuery := len(query) == 2 && !explicitTrigger ||
		len(query) == 3 && explicitTrigger && len(query["trigger"]) == 1 && (trigger == "click" || trigger == "dblclick")
	if parseErr != nil || !validQuery || len(query["version"]) != 1 || len(query["objectId"]) != 1 || !runtimeIDPattern.MatchString(version) || objectID == "" || len(objectID) > 256 || !utf8.ValidString(objectID) || strings.ContainsRune(objectID, '\x00') || !runtimeSlugPattern.MatchString(slug) {
		fail(c, 400, "VALIDATION_ERROR", "画面版本或图元无效")
		return
	}
	if !requireRuntimeViewVersion(c, version) {
		return
	}
	result, err := resolveRuntimeNavigation(c.Request.Context(), s.db, slug, version, objectID, trigger, nil, s.runtimeDetailSample)
	switch {
	case errors.Is(err, errRuntimeSceneChanged):
		fail(c, 409, "SCENE_CHANGED", "源画面或目标画面已变化，请重新加载")
	case errors.Is(err, errRuntimeNavigationUnavailable):
		fail(c, 404, "NOT_FOUND", "画面跳转不可用")
	case err != nil:
		fail(c, 500, "INTERNAL_ERROR", "画面跳转读取失败")
	default:
		ok(c, result)
	}
}
