package render

// drawWatermark 对应 render_png 的预览水印：顶部红条 + 提示文字。
func drawWatermark(image *canvas, scale int) {
	bannerHeight := minInt(image.height, maxInt(12, 24*scale))
	overlay := color{180, 0, 0, 200}
	for y := 0; y < bannerHeight; y++ {
		for x := 0; x < image.width; x++ {
			image.blend(x, y, overlay)
		}
	}
	choice, err := chooseFont("宋体", 0)
	if err != nil {
		return
	}
	fontSize := float64(maxInt(10, minInt(18*scale, bannerHeight-2)))
	message := "实验预览：内容可能不完整或未经校准"
	for _, char := range message {
		if !choice.primary.hasGlyph(char) {
			message = "EXPERIMENTAL PREVIEW - CONTENT MAY BE INCOMPLETE"
			break
		}
	}
	textLayer := newLayer(image.width, bannerHeight)
	drawTextRun(image.ctx, textLayer, choice.primary, []rune(message), 3, 0, fontSize, color{255, 255, 255, 255})
	pasteAffine(image, textLayer, 0, 0, identity, 1)
}
