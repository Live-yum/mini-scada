package templates

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"math"
	"regexp"
	"strings"
	"unicode"
	"unicode/utf8"
)

const (
	SchemaVersion    = 1
	MaxDocumentBytes = 256 * 1024
	MaxObjects       = 50
	maxTotalPoints   = 4000
)

var ErrInput = errors.New("invalid component template")
var colour = regexp.MustCompile(`^(#[0-9a-fA-F]{3}|#[0-9a-fA-F]{4}|#[0-9a-fA-F]{6}|#[0-9a-fA-F]{8}|transparent|none|black|white)$`)

type Document struct {
	SchemaVersion int      `json:"schemaVersion"`
	Objects       []Object `json:"objects"`
}
type Object struct {
	Type      string    `json:"type"`
	Name      string    `json:"name,omitempty"`
	Transform []float64 `json:"transform"`
	Pivot     []float64 `json:"pivot,omitempty"`
	Geometry  *Geometry `json:"geometry"`
	Style     *Style    `json:"style"`
}
type Point struct {
	X *float64 `json:"x"`
	Y *float64 `json:"y"`
}
type Geometry struct {
	Width  *float64 `json:"width"`
	Height *float64 `json:"height"`
	Text   *string  `json:"text,omitempty"`
	Points []Point  `json:"points,omitempty"`
	Closed *bool    `json:"closed,omitempty"`
}
type Style struct {
	Fill           string    `json:"fill,omitempty"`
	Stroke         string    `json:"stroke,omitempty"`
	StrokeWidth    *float64  `json:"strokeWidth,omitempty"`
	Opacity        *float64  `json:"opacity,omitempty"`
	Radius         *float64  `json:"radius,omitempty"`
	FontSize       *float64  `json:"fontSize,omitempty"`
	FontFamily     string    `json:"fontFamily,omitempty"`
	FontWeight     string    `json:"fontWeight,omitempty"`
	TextAlign      string    `json:"textAlign,omitempty"`
	VerticalAlign  string    `json:"textVAlign,omitempty"`
	TextWrap       string    `json:"textWrap,omitempty"`
	DashPattern    []float64 `json:"dashPattern,omitempty"`
	FontStyle      string    `json:"fontStyle,omitempty"`
	TextLineHeight *float64  `json:"textLineHeight,omitempty"`
}

func textValue(s string, max int, multiline bool) bool {
	if !utf8.ValidString(s) || utf8.RuneCountInString(s) > max {
		return false
	}
	return strings.IndexFunc(s, func(r rune) bool {
		if multiline && (r == '\n' || r == '\t') {
			return false
		}
		return unicode.IsControl(r) || unicode.Is(unicode.Cf, r)
	}) == -1
}
func NormalizeName(s string) (string, error) {
	s = strings.TrimSpace(s)
	if s == "" || !textValue(s, 80, false) {
		return "", ErrInput
	}
	return s, nil
}
func bound(n, min, max float64) bool {
	return !math.IsNaN(n) && !math.IsInf(n, 0) && n >= min && n <= max
}
func validOptional(n *float64, min, max float64) bool { return n == nil || bound(*n, min, max) }
func oneOf(v string, allowed ...string) bool {
	if v == "" {
		return true
	}
	for _, a := range allowed {
		if v == a {
			return true
		}
	}
	return false
}
func (style Style) valid(text bool) bool {
	if style.Fill != "" && !colour.MatchString(style.Fill) || style.Stroke != "" && !colour.MatchString(style.Stroke) ||
		!validOptional(style.StrokeWidth, 0, 200) || !validOptional(style.Opacity, 0, 1) || !validOptional(style.Radius, 0, 10000) ||
		len(style.DashPattern) > 16 {
		return false
	}
	for _, n := range style.DashPattern {
		if !bound(n, 0.01, 2000) {
			return false
		}
	}
	if !text {
		return style.FontSize == nil && style.FontFamily == "" && style.FontWeight == "" && style.TextAlign == "" && style.VerticalAlign == "" && style.TextWrap == "" && style.FontStyle == "" && style.TextLineHeight == nil
	}
	return validOptional(style.FontSize, 1, 512) && len(style.FontFamily) <= 120 && strings.IndexFunc(style.FontFamily, func(r rune) bool {
		return !(unicode.IsLetter(r) || unicode.IsDigit(r) || r == ' ' || r == '-' || r == ',' || r == '_')
	}) == -1 &&
		oneOf(style.FontWeight, "normal", "bold", "100", "200", "300", "400", "500", "600", "700", "800", "900") &&
		oneOf(style.TextAlign, "left", "center", "right") && oneOf(style.VerticalAlign, "top", "middle", "bottom") &&
		oneOf(style.TextWrap, "none") && oneOf(style.FontStyle, "normal", "italic") && validOptional(style.TextLineHeight, 0.01, 4096)
}

// Normalize is intentionally not a scene parser: unknown fields (including
// device IDs, bindings, scripts, topology and assets) cannot pass or persist.
func Normalize(raw []byte) (Document, []byte, error) {
	var doc Document
	if len(raw) == 0 || len(raw) > MaxDocumentBytes || !utf8.Valid(raw) {
		return doc, nil, ErrInput
	}
	r := json.NewDecoder(bytes.NewReader(raw))
	r.DisallowUnknownFields()
	if r.Decode(&doc) != nil || r.Decode(new(json.RawMessage)) != io.EOF ||
		doc.SchemaVersion != SchemaVersion || len(doc.Objects) == 0 || len(doc.Objects) > MaxObjects {
		return Document{}, nil, ErrInput
	}
	points := 0
	for _, o := range doc.Objects {
		g := o.Geometry
		if !textValue(o.Name, 80, false) || len(o.Transform) != 6 || o.Style == nil || !o.Style.valid(o.Type == "text") || g == nil || g.Width == nil || g.Height == nil || !bound(*g.Width, 0, 100000) || !bound(*g.Height, 0, 100000) {
			return Document{}, nil, ErrInput
		}
		for i, n := range o.Transform {
			limit := 1000.0
			if i >= 4 {
				limit = 100000
			}
			if !bound(n, -limit, limit) {
				return Document{}, nil, ErrInput
			}
		}
		a, b, c, d := o.Transform[0], o.Transform[1], o.Transform[2], o.Transform[3]
		if math.Abs(a*d-b*c) < 1e-9 {
			return Document{}, nil, ErrInput
		}
		if len(o.Pivot) != 0 && (len(o.Pivot) != 2 || !bound(o.Pivot[0], 0, 1) || !bound(o.Pivot[1], 0, 1)) {
			return Document{}, nil, ErrInput
		}
		switch o.Type {
		case "rect", "ellipse", "text":
			if *g.Width <= 0 || *g.Height <= 0 || g.Closed != nil || len(g.Points) != 0 {
				return Document{}, nil, ErrInput
			}
			if o.Type == "text" && (g.Text == nil || !textValue(*g.Text, 2048, true)) || o.Type != "text" && g.Text != nil {
				return Document{}, nil, ErrInput
			}
		case "polyline":
			if g.Text != nil || len(g.Points) < 2 || len(g.Points) > 1000 || *g.Width == 0 && *g.Height == 0 {
				return Document{}, nil, ErrInput
			}
			points += len(g.Points)
			if points > maxTotalPoints {
				return Document{}, nil, ErrInput
			}
			for _, pt := range g.Points {
				if pt.X == nil || pt.Y == nil || !bound(*pt.X, -100000, 100000) || !bound(*pt.Y, -100000, 100000) {
					return Document{}, nil, ErrInput
				}
			}
		default:
			return Document{}, nil, ErrInput
		}
	}
	out, err := json.Marshal(doc)
	if err != nil || len(out) > MaxDocumentBytes {
		return Document{}, nil, ErrInput
	}
	return doc, out, nil
}
