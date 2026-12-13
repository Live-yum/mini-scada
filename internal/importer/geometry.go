package importer

import (
	"bytes"
	"encoding/json"
	"fmt"
	"math"
	"regexp"
	"sort"
	"strconv"
	"strings"
)

var colorPattern = regexp.MustCompile(`^#([0-9a-fA-F]{3}|[0-9a-fA-F]{4}|[0-9a-fA-F]{6}|[0-9a-fA-F]{8})$`)
var rgbaPattern = regexp.MustCompile(`^rgba\(\s*([0-9]{1,3})\s*,\s*([0-9]{1,3})\s*,\s*([0-9]{1,3})\s*,\s*([0-9]+(?:\.[0-9]+)?|\.[0-9]+)\s*\)$`)
var fontPattern = regexp.MustCompile(`(?i)([0-9]+(?:\.[0-9]+)?)px\s+["']?([^"']+)["']?`)

// sceneColor keeps the renderer's bounded hexadecimal colour contract. The
// MGP exporter emits rgba(...) for alpha colours; dropping those values here
// previously made transparent lines/text/fills disappear from editable imports.
// Deliberately do not accept arbitrary CSS expressions, variables or URLs.
func sceneColor(value string) (string, bool) {
	if colorPattern.MatchString(value) {
		return value, true
	}
	if len(value) > 128 {
		return "", false
	}
	parts := rgbaPattern.FindStringSubmatch(value)
	if len(parts) != 5 {
		return "", false
	}
	var channels [3]int
	for i := range channels {
		n, err := strconv.Atoi(parts[i+1])
		if err != nil || n > 255 {
			return "", false
		}
		channels[i] = n
	}
	alpha, err := strconv.ParseFloat(parts[4], 64)
	if err != nil || math.IsNaN(alpha) || math.IsInf(alpha, 0) || alpha < 0 || alpha > 1 {
		return "", false
	}
	return fmt.Sprintf("#%02x%02x%02x%02x", channels[0], channels[1], channels[2], int(math.Round(alpha*255))), true
}

func sceneDashPattern(raw json.RawMessage) ([]float64, bool) {
	var values []any
	if json.Unmarshal(raw, &values) != nil || len(values) < 2 || len(values) > 64 || len(values)%2 != 0 {
		return nil, false
	}
	pattern := make([]float64, len(values))
	for i, rawValue := range values {
		value, valid := rawValue.(float64)
		if !valid || math.IsNaN(value) || math.IsInf(value, 0) || value < 0 || value > 1000 {
			return nil, false
		}
		pattern[i] = value
	}
	return pattern, true
}

func linearGradient(o htObject, typ string) (string, string, bool) {
	if typ != "polyline" {
		return "", "", false
	}
	direction := stringField(o.S, "shape.gradient")
	_, baseOK := sceneColor(stringField(o.S, "shape.background"))
	end, ok := sceneColor(stringField(o.S, "shape.gradient.color"))
	return direction, end, baseOK && ok && (direction == "linear.east" || direction == "linear.south")
}

// unconvertedShapeStyles lists fields the Scene renderer cannot reproduce.
// Keep the source in compat and expose the missing visual semantics instead
// of letting a successfully parsed HT style imply a faithful rendered result.
func unconvertedShapeStyles(o htObject, typ string) []string {
	var keys []string
	for key, raw := range o.S {
		if !strings.HasPrefix(key, "shape.") {
			continue
		}
		supported := false
		switch key {
		case "shape.background":
			_, supported = sceneColor(stringField(o.S, key))
			supported = supported || strings.TrimSpace(string(raw)) == "null"
		case "shape.border.color":
			_, supported = sceneColor(stringField(o.S, key))
		case "shape.border.width":
			width, valid := number(o.S, key)
			supported = valid && width >= 0 && width <= 1024
		case "shape.gradient", "shape.gradient.color":
			_, _, supported = linearGradient(o, typ)
		case "shape.border.pattern":
			_, valid := sceneDashPattern(raw)
			supported = valid && typ == "polyline"
		}
		if !supported {
			keys = append(keys, key)
		}
	}
	sort.Strings(keys)
	return keys
}

// convertGeometry maps only static, explicitly recognised fields. HT shape
// points in the supplied exports are absolute canvas coordinates.
func convertGeometry(o htObject, x, y, w, h float64) (string, map[string]any, map[string]any, []float64) {
	typ := "placeholder"
	geometry := map[string]any{"width": w, "height": h, "label": o.Class}
	style := map[string]any{}
	transform := []float64{1, 0, 0, 1, x - w/2, y - h/2}
	if o.Class == "ht.Data" || o.Class == "ht.Block" {
		return "group", geometry, style, []float64{1, 0, 0, 1, 0, 0}
	}
	if _, hasImage := o.P["image"]; hasImage {
		rotation, _ := number(o.P, "rotation")
		if rotation != 0 {
			c, s := math.Cos(rotation), math.Sin(rotation)
			transform = []float64{c, s, -s, c, x - c*w/2 + s*h/2, y - s*w/2 - c*h/2}
		}
		return typ, geometry, style, transform
	}
	rotation, _ := number(o.P, "rotation")
	switch o.Class {
	case "ht.Node":
		shape := stringField(o.S, "shape")
		if shape == "rect" {
			typ = "rect"
		} else if shape == "oval" || shape == "ellipse" {
			typ = "ellipse"
		}
	case "ht.Text":
		text, ok := o.S["text"]
		var value string
		if !ok || json.Unmarshal(text, &value) != nil {
			return typ, geometry, style, transform
		}
		typ = "text"
		geometry["text"] = value
		style["htText"] = true
		if c, valid := sceneColor(stringField(o.S, "text.color")); valid {
			style["fill"] = c
		}
		fontStr := stringField(o.S, "text.font")
		if m := fontPattern.FindStringSubmatch(fontStr); len(m) == 3 {
			if size, e := strconv.ParseFloat(m[1], 64); e == nil && size > 0 && size <= 512 {
				style["fontSize"] = size
			}
			family := strings.TrimSpace(m[2])
			if len(family) <= 128 && !strings.ContainsAny(family, "()\\;{}") {
				style["fontFamily"] = family
			}
		}
		lowerFont := strings.ToLower(fontStr)
		if strings.Contains(lowerFont, "bold") {
			style["fontWeight"] = "bold"
		}
		if strings.Contains(lowerFont, "italic") {
			style["fontStyle"] = "italic"
		}
		switch stringField(o.S, "text.align") {
		case "left", "center", "right":
			style["textAlign"] = strings.ToLower(stringField(o.S, "text.align"))
		}
		switch stringField(o.S, "text.vAlign") {
		case "top", "middle", "bottom":
			style["textVAlign"] = strings.ToLower(stringField(o.S, "text.vAlign"))
		}
		if raw, found := o.S["text.wrap"]; found && string(bytes.TrimSpace(raw)) == "false" {
			style["textWrap"] = "none"
		}
	case "ht.Shape":
		if _, hasSegments := o.P["segments"]; hasSegments || rotation != 0 {
			return typ, geometry, style, transform
		}
		var points struct {
			Items []struct {
				X *float64 `json:"x"`
				Y *float64 `json:"y"`
			} `json:"__a"`
		}
		if json.Unmarshal(o.P["points"], &points) != nil || len(points.Items) < 2 || len(points.Items) > 100000 {
			return typ, geometry, style, transform
		}
		for _, p := range points.Items {
			if p.X == nil || p.Y == nil || math.IsNaN(*p.X) || math.IsInf(*p.X, 0) || math.IsNaN(*p.Y) || math.IsInf(*p.Y, 0) {
				return typ, geometry, style, transform
			}
		}
		typ = "polyline"
		geometry["points"] = points.Items
		var closed bool
		_ = json.Unmarshal(o.P["closePath"], &closed)
		geometry["closed"] = closed
		transform = []float64{1, 0, 0, 1, 0, 0}
	}
	if typ == "rect" || typ == "ellipse" || typ == "polyline" {
		if c, valid := sceneColor(stringField(o.S, "shape.background")); valid {
			style["fill"] = c
			// HT fills the implicit closing edge without stroking it.
			if typ == "polyline" && geometry["closed"] == false {
				style["fillOpenPath"] = true
			}
		}
		if c, valid := sceneColor(stringField(o.S, "shape.border.color")); valid {
			style["stroke"] = c
		}
		if v, ok := number(o.S, "shape.border.width"); ok && v >= 0 && v <= 1024 {
			style["strokeWidth"] = v
		}
		if typ == "polyline" {
			if axis, end, ok := linearGradient(o, typ); ok {
				style["gradientDirection"] = axis
				style["gradientColor"] = end
			}
			if pattern, valid := sceneDashPattern(o.S["shape.border.pattern"]); valid {
				style["dashPattern"] = pattern
			}
		}
	}
	if (typ == "text" || typ == "rect" || typ == "ellipse") && rotation != 0 {
		c, s := math.Cos(rotation), math.Sin(rotation)
		transform = []float64{c, s, -s, c, x - c*w/2 + s*h/2, y - s*w/2 - c*h/2}
	}
	return typ, geometry, style, transform
}
