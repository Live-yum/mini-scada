package render

import (
	"bytes"
	"context"
	"image"
	"image/png"
	"math"
	"reflect"
	"testing"
)

func alphaHeight(layer *layer) int {
	top, bottom := layer.height, -1
	for y := 0; y < layer.height; y++ {
		for x := 0; x < layer.width; x++ {
			if layer.pixels[(y*layer.width+x)*4+3] != 0 {
				if y < top {
					top = y
				}
				if y > bottom {
					bottom = y
				}
			}
		}
	}
	return bottom - top + 1
}

func alphaBounds(layer *layer) image.Rectangle {
	bounds := image.Rectangle{Min: image.Pt(layer.width, layer.height)}
	for y := 0; y < layer.height; y++ {
		for x := 0; x < layer.width; x++ {
			if layer.pixels[(y*layer.width+x)*4+3] == 0 {
				continue
			}
			if x < bounds.Min.X {
				bounds.Min.X = x
			}
			if y < bounds.Min.Y {
				bounds.Min.Y = y
			}
			if x+1 > bounds.Max.X {
				bounds.Max.X = x + 1
			}
			if y+1 > bounds.Max.Y {
				bounds.Max.Y = y + 1
			}
		}
	}
	return bounds
}

func TestVerticalAutoScaleChangesAdvanceAxis(t *testing.T) {
	resetFontTestState(t)
	useNoSystemFonts(t)
	var bounds [2]image.Rectangle
	for i, ratio := range []float64{1, 0.5} {
		layer, _, _, _, err := renderNativeText(context.Background(), "ABCDE", "宋体", 24, 0, 0, 0, color{0, 0, 0, 255}, 100, 100, 2, 1, true, ratio, false)
		if err != nil {
			t.Fatal(err)
		}
		bounds[i] = alphaBounds(layer)
	}
	if bounds[0].Dy() == 0 || bounds[1].Dy() >= bounds[0].Dy()*3/4 || bounds[1].Dx() < bounds[0].Dx()*3/4 {
		t.Fatalf("竖排缩放应压缩竖直文字方向，保持横向高度：full=%v half=%v", bounds[0], bounds[1])
	}
}

func TestVerticalTextAlignmentAndScalingPivot(t *testing.T) {
	resetFontTestState(t)
	useNoSystemFonts(t)
	const width, height = 83, 125
	getBounds := func(h, v int, auto bool, ratio float64) image.Rectangle {
		t.Helper()
		layer, dx, dy, _, err := renderNativeText(context.Background(), "ABCDE", "宋体", 24, 0, h, v, color{0, 0, 0, 255}, width, height, 2, 1, auto, ratio, false)
		if err != nil {
			t.Fatal(err)
		}
		bounds := alphaBounds(layer)
		if bounds.Empty() {
			t.Fatalf("竖排文字没有可见像素：h=%d v=%d auto=%v", h, v, auto)
		}
		return bounds.Add(image.Pt(dx, dy))
	}
	for h := 0; h <= 2; h++ {
		for v := 0; v <= 2; v++ {
			full, half, rectangular := getBounds(h, v, true, 1), getBounds(h, v, true, .5), getBounds(h, v, false, 1)
			centerX := func(r image.Rectangle) float64 { return float64(r.Min.X+r.Max.X) / 2 }
			centerY := func(r image.Rectangle) float64 { return float64(r.Min.Y+r.Max.Y) / 2 }
			pivotY := float64(height*v) / 2
			if math.Abs(centerX(full)-centerX(half)) > 2 || math.Abs(centerY(half)-(pivotY+(centerY(full)-pivotY)/2)) > 3 {
				t.Errorf("缩放未围绕竖向对齐点：h=%d v=%d full=%v half=%v", h, v, full, half)
			}
			if math.Abs(centerX(full)-centerX(rectangular)) > 2 || math.Abs(centerY(full)-centerY(rectangular)) > 2 {
				t.Errorf("单位缩放锚点与矩形位置不一致：h=%d v=%d anchor=%v rect=%v", h, v, full, rectangular)
			}
		}
	}
}

func TestButtonWrapConsumesSpacesAtSoftBreak(t *testing.T) {
	resetFontTestState(t)
	useNoSystemFonts(t)
	choice, err := chooseFont("宋体", 0)
	if err != nil {
		t.Fatal(err)
	}
	lines, err := wrapRectangleText(context.Background(), []string{"ESD4级                                      注水", "ESD           1&2级关断1"}, choice.primary, choice.fallback, 40.0/3, 88)
	if err != nil {
		t.Fatal(err)
	}
	want := []string{"ESD4级", "注水", "ESD", "1&2级关断1"}
	if !reflect.DeepEqual(lines, want) {
		t.Fatalf("按钮空格换行：got %q; want %q", lines, want)
	}
}

func TestNativeRectangleWrapDiffersFromSingleLine(t *testing.T) {
	resetFontTestState(t)
	useNoSystemFonts(t)
	caption := "甲乙丙丁戊己"
	wrapped, _, _, _, err := renderNativeText(context.Background(), caption, "宋体", 16, 0, 1, 1, color{0, 0, 0, 255}, 55, 50, 0, 0, false, 1, true)
	if err != nil {
		t.Fatal(err)
	}
	unwrapped, _, _, _, err := renderNativeText(context.Background(), caption, "宋体", 16, 0, 1, 1, color{0, 0, 0, 255}, 55, 50, 0, 0, false, 1, false)
	if err != nil {
		t.Fatal(err)
	}
	if got, single := alphaHeight(wrapped), alphaHeight(unwrapped); single <= 0 || got < single+10 {
		t.Fatalf("按钮应换成多行，普通文字仍为单行：button=%d text=%d", got, single)
	}
}

func TestTextObjectUsesRectangleOnlyWithoutAutoScale(t *testing.T) {
	resetFontTestState(t)
	useNoSystemFonts(t)
	heights := make([]int, 2)
	for i, autoScale := range []int{0, 1} {
		object := testTextObject(1, 30, 20, 55, 50, "甲乙丙丁戊己", "宋体", 12, 0, 0)
		object["font_unit"] = 1
		object["auto_scale"] = autoScale
		data, _, err := RenderPNG(testTextGraph(object))
		if err != nil {
			t.Fatal(err)
		}
		picture, err := png.Decode(bytes.NewReader(data))
		if err != nil {
			t.Fatal(err)
		}
		heights[i] = inkHeight(picture)
	}
	if heights[1] <= 0 || heights[0] < heights[1]+10 {
		t.Fatalf("矩形文字应换行，自动缩放的锚点文字保持单行：rectangle=%d anchor=%d", heights[0], heights[1])
	}
}

func inkHeight(picture image.Image) int {
	bounds := picture.Bounds()
	top, bottom := bounds.Max.Y, -1
	for y := bounds.Min.Y; y < bounds.Max.Y; y++ {
		for x := bounds.Min.X; x < bounds.Max.X; x++ {
			r, g, b, _ := picture.At(x, y).RGBA()
			if r < 0xf000 && g < 0xf000 && b < 0xf000 {
				if y < top {
					top = y
				}
				if y > bottom {
					bottom = y
				}
			}
		}
	}
	return bottom - top + 1
}

func TestNativeTextRespectsOutputScale(t *testing.T) {
	resetFontTestState(t)
	useNoSystemFonts(t)
	object := testTextObject(1, 10, 10, 150, 60, "ABC中文", "宋体", 12, 0, 0)
	object["font_unit"] = 1
	graph := testTextGraph(object)
	heights := make([]int, 2)
	for i, scale := range []int{1, 2} {
		data, _, err := RenderWithOptions(graph, Options{Scale: scale, Preview: true})
		if err != nil {
			t.Fatal(err)
		}
		picture, err := png.Decode(bytes.NewReader(data))
		if err != nil {
			t.Fatal(err)
		}
		heights[i] = inkHeight(picture)
	}
	if heights[0] <= 0 || heights[1] < heights[0]*17/10 || heights[1] > heights[0]*23/10 {
		t.Fatalf("输出缩放 2 倍时文字高度应近似加倍：%v", heights)
	}
}
