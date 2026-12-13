package scada

import (
	"encoding/json"
	"errors"
	"math"
	"regexp"
	"strings"
	"unicode/utf16"
)

var manualColor = regexp.MustCompile(`^#[0-9a-fA-F]{6}$`)

func jsLength(s string) int { return len(utf16.Encode([]rune(s))) }

func manualParameters(p manualBindingRequest) (string, json.RawMessage, string, error) {
	if len(p.Params) > maxManualBindingParamsBytes {
		return "", nil, "", errors.New("binding parameters exceed limit")
	}
	op := p.Op
	if op == "" {
		if p.Property == "text" {
			op = "identity"
		} else if p.Property == "visible" {
			op = "bool"
		}
	}
	bad := func() (string, json.RawMessage, string, error) {
		return "", nil, "", errors.New("invalid binding operation or parameters")
	}
	var params map[string]json.RawMessage
	if len(p.Params) > 0 {
		if json.Unmarshal(p.Params, &params) != nil || params == nil {
			return bad()
		}
	}
	if p.Property == "flow" && op == "signedFlow" {
		if len(params) != 0 {
			return bad()
		}
		return op, nil, "number", nil
	}
	if (p.Property == "text" && op == "identity") || ((p.Property == "visible" || p.Property == "blink" || p.Property == "flow" || p.Property == "spin") && op == "bool") {
		if len(params) != 0 {
			return bad()
		}
		// The current realtime JSON transport does not preserve every int64.
		// Identity text would otherwise display a rounded value as genuine.
		required := "enum"
		if op == "bool" {
			required = "bool"
		}
		return op, nil, required, nil
	}
	if p.Property == "text" && op == "formatNumber" {
		if len(params) < 1 || len(params) > 2 || len(params["decimals"]) == 0 {
			return bad()
		}
		for key := range params {
			if key != "decimals" && key != "suffix" {
				return bad()
			}
		}
		var decimals float64
		if string(params["decimals"]) == "null" || json.Unmarshal(params["decimals"], &decimals) != nil || math.IsInf(decimals, 0) || math.IsNaN(decimals) || math.Trunc(decimals) != decimals || decimals < 0 || decimals > 6 {
			return bad()
		}
		if b, ok := params["suffix"]; ok {
			var suffix string
			if len(b) == 0 || b[0] != '"' || json.Unmarshal(b, &suffix) != nil || jsLength(suffix) > 64 {
				return bad()
			}
		}
		return op, p.Params, "number", nil
	}
	if p.Property == "text" && op == "enumText" {
		if len(params) != 1 || len(params["map"]) == 0 {
			return bad()
		}
		var values map[string]json.RawMessage
		if json.Unmarshal(params["map"], &values) != nil || len(values) == 0 || len(values) > 128 {
			return bad()
		}
		for key, raw := range values {
			var value string
			if jsLength(key) > 128 || len(raw) == 0 || raw[0] != '"' || json.Unmarshal(raw, &value) != nil || jsLength(value) > 256 {
				return bad()
			}
		}
		return op, p.Params, "enum", nil
	}
	if (p.Property == "fill" || p.Property == "stroke") && op == "enumColor" {
		if len(params) != 3 {
			return bad()
		}
		var yes, no, unknown string
		if json.Unmarshal(params["trueColor"], &yes) != nil || json.Unmarshal(params["falseColor"], &no) != nil || json.Unmarshal(params["unknownColor"], &unknown) != nil || !manualColor.MatchString(yes) || !manualColor.MatchString(no) || !manualColor.MatchString(unknown) || strings.EqualFold(yes, no) || strings.EqualFold(yes, unknown) || strings.EqualFold(no, unknown) {
			return bad()
		}
		return op, p.Params, "bool", nil
	}
	if op == "mapRange" {
		switch p.Property {
		case "position", "level", "rotation", "opacity":
			if !parseAnimationBindingParams(p.Property, p.Params) {
				return bad()
			}
			return op, p.Params, "number", nil
		}
	}
	if (p.Property == "fill" || p.Property == "stroke") && op == "rangeColor" {
		if len(params) != 3 {
			return bad()
		}
		var def, unknown string
		if json.Unmarshal(params["defaultColor"], &def) != nil || json.Unmarshal(params["unknownColor"], &unknown) != nil || !manualColor.MatchString(def) || !manualColor.MatchString(unknown) || strings.EqualFold(def, unknown) {
			return bad()
		}
		var ranges []map[string]json.RawMessage
		if json.Unmarshal(params["ranges"], &ranges) != nil || len(ranges) == 0 || len(ranges) > 64 {
			return bad()
		}
		for _, r := range ranges {
			var min, max float64
			var color string
			if len(r) != 3 || len(r["min"]) == 0 || len(r["max"]) == 0 || len(r["color"]) == 0 || string(r["min"]) == "null" || string(r["max"]) == "null" || json.Unmarshal(r["min"], &min) != nil || json.Unmarshal(r["max"], &max) != nil || json.Unmarshal(r["color"], &color) != nil || math.IsInf(min, 0) || math.IsInf(max, 0) || math.IsNaN(min) || math.IsNaN(max) || math.Abs(min) > 1e12 || math.Abs(max) > 1e12 || min >= max || !manualColor.MatchString(color) || strings.EqualFold(color, unknown) {
				return bad()
			}
		}
		return op, p.Params, "number", nil
	}
	return bad()
}

// Validate the same bounded range schemas used by the published renderer.
func parseAnimationBindingParams(property string, raw json.RawMessage) bool {
	if property == "position" {
		return positionBindingParams(raw)
	}
	field, defaultField, unknownField := "level", "defaultLevel", "unknownLevel"
	minimum, maximum := 0.0, 1.0
	switch property {
	case "rotation":
		field, defaultField, unknownField = "degrees", "defaultDegrees", "unknownDegrees"
		minimum, maximum = -3600, 3600
	case "opacity":
		field, defaultField, unknownField = "opacity", "defaultOpacity", "unknownOpacity"
	case "level":
	default:
		return false
	}
	params, err := uniqueObject(raw)
	if err != nil || len(params) != 3 {
		return false
	}
	number := func(raw json.RawMessage, min, max float64) (float64, bool) {
		var n float64
		ok := len(raw) != 0 && string(raw) != "null" && json.Unmarshal(raw, &n) == nil && !math.IsNaN(n) && !math.IsInf(n, 0)
		return n, ok && n >= min && n <= max
	}
	def, defOK := number(params[defaultField], minimum, maximum)
	unknown, unknownOK := number(params[unknownField], minimum, maximum)
	if !defOK || !unknownOK || def == unknown {
		return false
	}
	var ranges []json.RawMessage
	if json.Unmarshal(params["ranges"], &ranges) != nil || len(ranges) == 0 || len(ranges) > 64 {
		return false
	}
	for _, raw := range ranges {
		item, err := uniqueObject(raw)
		if err != nil || len(item) != 3 {
			return false
		}
		min, minOK := number(item["min"], -1e12, 1e12)
		max, maxOK := number(item["max"], -1e12, 1e12)
		_, valueOK := number(item[field], minimum, maximum)
		if !minOK || !maxOK || !valueOK || min >= max {
			return false
		}
	}
	return true
}

func spinGeometrySupported(typ string, geometry json.RawMessage) bool {
	if typ != "polyline" {
		return false
	}
	parsed, err := uniqueObject(geometry)
	return err == nil && string(parsed["closed"]) == "true"
}

func manualPropertySupported(property, typ string, geometry json.RawMessage) bool {
	if property == "position" {
		return typ == "rect" || typ == "ellipse" || typ == "text" || typ == "polyline" || typ == "image"
	}
	if property == "level" {
		return typ == "rect"
	}
	if property == "spin" {
		return spinGeometrySupported(typ, geometry)
	}
	if property == "text" {
		return typ == "text"
	}
	if property == "flow" {
		return typ == "polyline"
	}
	if property == "visible" || property == "rotation" || property == "opacity" || property == "blink" {
		return typ == "rect" || typ == "ellipse" || typ == "text" || typ == "polyline" || typ == "image" || typ == "group"
	}
	if property == "fill" {
		if typ == "rect" || typ == "ellipse" || typ == "text" {
			return true
		}
		if typ == "polyline" {
			var g struct {
				Closed bool `json:"closed"`
			}
			return json.Unmarshal(geometry, &g) == nil && g.Closed
		}
		return false
	}
	return property == "stroke" && (typ == "rect" || typ == "ellipse" || typ == "polyline")
}

// BasicManualBindingOp exposes the narrow, parameter-free rules shared by
// hand-authored bindings and confirmed imports. It never interprets source
// expressions or chooses an object or point on the caller's behalf.
func BasicManualBindingOp(property, objectType string, geometry json.RawMessage, pointType string) (string, error) {
	if !manualPropertySupported(property, objectType, geometry) {
		return "", errors.New("object does not support binding property")
	}
	switch property {
	case "visible":
		if pointType == "bool" {
			return "bool", nil
		}
	case "text":
		switch pointType {
		case "bool", "int32", "float32", "float64", "text":
			return "identity", nil
		}
	}
	return "", errors.New("point type is incompatible with binding")
}
