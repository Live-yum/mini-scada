package render

import (
	"context"
	"image/png"
	"os"
	"testing"
)

// TestRenderTextSample 在设置 MINISCADA_RENDER_SAMPLE 时输出一张文字样张，
// 便于与 Pillow 的绘制结果人工对照（默认不写文件）。
func TestRenderTextSample(t *testing.T) {
	output := os.Getenv("MINISCADA_RENDER_SAMPLE")
	if output == "" {
		t.Skip("未设置 MINISCADA_RENDER_SAMPLE")
	}
	image := newCanvas(700, 160, color{236, 233, 216, 255})
	choice, err := chooseFont("宋体", 0)
	if err != nil {
		t.Fatal(err)
	}
	layer := newLayer(700, 160)
	drawTextRun(context.Background(), layer, choice.primary, []rune("AbcABC123_中"), 8, 10, 48, color{0, 0, 0, 255})
	pasteAffine(image, layer, 0, 0, identity, 1)
	file, err := os.Create(output)
	if err != nil {
		t.Fatal(err)
	}
	defer file.Close()
	if err := png.Encode(file, image.toImage()); err != nil {
		t.Fatal(err)
	}
}
