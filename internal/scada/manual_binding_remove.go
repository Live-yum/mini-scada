package scada

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"

	"github.com/gin-gonic/gin"
	"mini-scada/internal/assets"
)

type removeBindingRequest struct {
	ExpectedVersion int    `json:"expectedVersion"`
	ObjectID        string `json:"objectId"`
	Property        string `json:"property"`
}

// uniqueObject retains values as raw JSON and refuses ambiguous repeated keys.
func uniqueObject(raw []byte) (map[string]json.RawMessage, error) {
	d := json.NewDecoder(bytes.NewReader(raw))
	token, err := d.Token()
	if err != nil || token != json.Delim('{') {
		return nil, errors.New("invalid object")
	}
	result := map[string]json.RawMessage{}
	for d.More() {
		key, err := d.Token()
		name, ok := key.(string)
		if err != nil || !ok {
			return nil, errors.New("invalid object key")
		}
		if _, exists := result[name]; exists {
			return nil, errors.New("duplicate object key")
		}
		var value json.RawMessage
		if err = d.Decode(&value); err != nil {
			return nil, err
		}
		result[name] = value
	}
	if token, err = d.Token(); err != nil || token != json.Delim('}') {
		return nil, errors.New("invalid object end")
	}
	if _, err = d.Token(); !errors.Is(err, io.EOF) {
		return nil, errors.New("unexpected trailing input")
	}
	return result, nil
}

// rejectDuplicateKeys checks nested parameters as well as the binding itself.
// The depth bound prevents an adversarial saved scene from exhausting the stack.
func rejectDuplicateKeys(d *json.Decoder, depth int) error {
	if depth > 128 {
		return errors.New("binding nesting exceeds limit")
	}
	token, err := d.Token()
	if err != nil {
		return err
	}
	delim, compound := token.(json.Delim)
	if !compound {
		return nil
	}
	switch delim {
	case '{':
		seen := map[string]bool{}
		for d.More() {
			key, err := d.Token()
			name, ok := key.(string)
			if err != nil || !ok || seen[name] {
				return errors.New("ambiguous binding key")
			}
			seen[name] = true
			if err = rejectDuplicateKeys(d, depth+1); err != nil {
				return err
			}
		}
		end, err := d.Token()
		if err != nil || end != json.Delim('}') {
			return errors.New("invalid binding object")
		}
	case '[':
		for d.More() {
			if err := rejectDuplicateKeys(d, depth+1); err != nil {
				return err
			}
		}
		end, err := d.Token()
		if err != nil || end != json.Delim(']') {
			return errors.New("invalid binding array")
		}
	default:
		return errors.New("invalid binding structure")
	}
	return nil
}

func removableBinding(raw json.RawMessage, property, typ string, geometry json.RawMessage) error {
	decoder := json.NewDecoder(bytes.NewReader(raw))
	if err := rejectDuplicateKeys(decoder, 0); err != nil {
		return err
	}
	if _, err := decoder.Token(); !errors.Is(err, io.EOF) {
		return errors.New("invalid binding")
	}
	binding, err := uniqueObject(raw)
	if err != nil {
		return err
	}
	for key := range binding {
		switch key {
		case "id", "property", "pointIds", "op", "params", "badPolicy", "transformScript":
		default:
			return errors.New("binding contains unsupported fields")
		}
	}
	if id, present := binding["id"]; present {
		var text string
		if len(id) == 0 || id[0] != '"' || json.Unmarshal(id, &text) != nil || len(text) > 256 {
			return errors.New("invalid binding id")
		}
	}
	if policy, present := binding["badPolicy"]; present {
		var text string
		if json.Unmarshal(policy, &text) != nil || text != "placeholder" {
			return errors.New("unsupported binding quality policy")
		}
	}
	var ids []string
	var op string
	if json.Unmarshal(binding["pointIds"], &ids) != nil || len(ids) != 1 || !idPattern.MatchString(ids[0]) || json.Unmarshal(binding["op"], &op) != nil || op == "" {
		return errors.New("unsupported binding operation")
	}
	semanticProperty := property
	if property == "value" {
		semanticProperty = "text"
	}
	if !(typ == "group" && (semanticProperty == "fill" || semanticProperty == "stroke")) && !manualPropertySupported(semanticProperty, typ, geometry) {
		return errors.New("unsupported object binding")
	}
	params := binding["params"]
	if op == "enumColor" && (semanticProperty == "fill" || semanticProperty == "stroke") {
		// Existing two-color rules are valid and must remain removable; unlike
		// newly authored rules, they may use identical true/false colors.
		legacy, e := uniqueObject(params)
		if e == nil && len(legacy) == 2 {
			var yes, no string
			if json.Unmarshal(legacy["trueColor"], &yes) == nil && json.Unmarshal(legacy["falseColor"], &no) == nil && manualColor.MatchString(yes) && manualColor.MatchString(no) {
				return nil
			}
		}
	}
	_, _, _, err = manualParameters(manualBindingRequest{Property: semanticProperty, Op: op, Params: params})
	return err
}

// RemoveManualBinding removes exactly one recognizable property from an
// immutable saved draft and never alters the published snapshot.
func (s Service) RemoveManualBinding(screenID string, p removeBindingRequest) (string, error) {
	if !idPattern.MatchString(screenID) || p.ExpectedVersion < 1 || p.ObjectID == "" || len(p.ObjectID) > 256 {
		return "", errors.New("invalid binding selection")
	}
	switch p.Property {
	case "text", "value", "visible", "fill", "stroke":
	default:
		return "", errors.New("unsupported binding property")
	}
	raw, sourceVersion, version, err := s.DraftVersion(screenID)
	if err != nil {
		return "", err
	}
	if version != p.ExpectedVersion {
		return "", ErrConflict
	}
	doc, err := uniqueObject(raw)
	if err != nil {
		return "", errors.New("ambiguous scene")
	}
	var objects []json.RawMessage
	if json.Unmarshal(doc["objects"], &objects) != nil {
		return "", errors.New("invalid objects")
	}
	matched := false
	for i, rawObject := range objects {
		object, err := uniqueObject(rawObject)
		if err != nil {
			return "", errors.New("ambiguous object")
		}
		var id string
		if json.Unmarshal(object["id"], &id) != nil {
			return "", errors.New("invalid object id")
		}
		if id != p.ObjectID {
			continue
		}
		if matched {
			return "", errors.New("ambiguous object")
		}
		matched = true
		var typ string
		var bindings []json.RawMessage
		if json.Unmarshal(object["type"], &typ) != nil || json.Unmarshal(object["bindings"], &bindings) != nil {
			return "", errors.New("invalid object bindings")
		}
		index, count := -1, 0
		for j, rawBinding := range bindings {
			binding, err := uniqueObject(rawBinding)
			if err != nil {
				return "", errors.New("ambiguous existing binding")
			}
			var property string
			if json.Unmarshal(binding["property"], &property) != nil || property == "" {
				return "", errors.New("unknown existing binding property")
			}
			same := property == p.Property || ((p.Property == "text" || p.Property == "value") && (property == "text" || property == "value"))
			if same {
				count++
				if property == p.Property {
					index = j
				}
			}
		}
		if count != 1 || index < 0 {
			return "", errors.New("binding is missing or ambiguous")
		}
		if err = removableBinding(bindings[index], p.Property, typ, object["geometry"]); err != nil {
			return "", err
		}
		bindings = append(bindings[:index], bindings[index+1:]...)
		object["bindings"], err = json.Marshal(bindings)
		if err != nil {
			return "", err
		}
		objects[i], err = json.Marshal(object)
		if err != nil {
			return "", err
		}
	}
	if !matched {
		return "", errors.New("selected object does not exist")
	}
	doc["objects"], err = json.Marshal(objects)
	if err != nil {
		return "", err
	}
	next, err := json.Marshal(doc)
	if err != nil {
		return "", err
	}
	images, err := listVersionImages(context.Background(), s.DB, sourceVersion)
	if err != nil {
		return "", err
	}
	previews := []assets.Image{}
	for _, img := range images {
		if img.kind == "preview" {
			previews = append(previews, assets.Image{Hash: img.hash, MIME: img.mime, Size: img.size})
		}
	}
	return s.saveDraftWithPoint(screenID, p.ExpectedVersion, next, previews, "", "")
}

func registerManualRemovals(group *gin.RouterGroup, s Service) {
	group.POST("/screens/:id/bindings/remove", func(c *gin.Context) {
		c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, 4096)
		raw, err := io.ReadAll(c.Request.Body)
		fields, parseErr := uniqueObject(raw)
		var p removeBindingRequest
		if err != nil || parseErr != nil || len(fields) != 3 || fields["expectedVersion"] == nil || fields["objectId"] == nil || fields["property"] == nil || json.Unmarshal(raw, &p) != nil {
			c.JSON(400, gin.H{"error": gin.H{"code": "VALIDATION_ERROR", "message": "绑定移除参数无效"}, "requestId": c.GetString("requestId")})
			return
		}
		versionID, err := s.RemoveManualBinding(c.Param("id"), p)
		if err != nil {
			writeFailure(c, err)
			return
		}
		c.JSON(200, gin.H{"data": gin.H{"versionId": versionID, "screenId": c.Param("id"), "screenVersion": p.ExpectedVersion + 1}, "requestId": c.GetString("requestId")})
	})
}
