package render

import (
	"fmt"

	"mini-scada/internal/mgp/internal/imgcheck"
)

// 本文件集中定义 MGP 渲染的资源预算常量与分配前校验。所有预算都是"单次
// 渲染"的硬上限：异常图纸要么被裁剪到画布/视口，要么返回明确错误；任何
// 路径都不允许"先分配、后检查"。
//
// 默认值与既有实现的上限对齐（render.go 基准画布 4096、scale≤4、输出
// ≤50M 像素；image.go 目标区域 20M；shapes.go 线性渐变 20M），并收敛为统一
// 常量：图片源图与单个中间图层的像素上限同为 20M；同时补充"解码前校验"和
// "单次渲染累计预算"两层保护。
//
// 拒绝策略：
//   - 解码前：只读容器头（DecodeConfig）并校验，超限直接返回错误，不分配
//     解码缓冲；GIF 只解码第一帧，额外帧仅统计块头。
//   - 分配前：画布/中间图层先校验宽高与像素，超限返回错误，或（对不能返回
//     错误的 newLayer）退化为空图层。
//   - 合成前：pasteAffine 把目标区域裁剪到画布，越界部分丢弃；矩阵或边界
//     非有限时直接放弃合成，避免未定义的整数转换。
//   - 累计：同一次渲染中的图片像素、中间图层像素在 canvas 上累计，超限后
//     该图元不再绘制；render.go 会把返回的错误记录为图元告警，转换继续，
//     避免异常图纸拖垮同进程的采集服务。
const (
	// maxCanvasPixels 是输出画布像素上限（宽×高），与 render.go 既有的
	// width*height*scale*scale ≤ 50M 校验一致，是最后一道防线。
	maxCanvasPixels = 50_000_000
	// maxCanvasSide 是输出画布单边上限。基准宽高 ≤4096 且 scale ≤4 时单边
	// 最大 16384。
	maxCanvasSide = 16384

	// maxImageSourcePixels 是单张图片解码后的源像素上限（RGBA 约 80MB），
	// 与 maxLayerPixels 保持一致：解码结果本身就是一个中间图层，源图预算
	// 不能比图层预算更宽松。数值与共享的 imgcheck 预算同源（见
	// internal/mgp/internal/imgcheck），convert 的内嵌图片编码复用同一上限。
	maxImageSourcePixels = imgcheck.MaxSourcePixels
	// maxImageSourceSide 是单张图片源图宽/高上限。
	maxImageSourceSide = imgcheck.MaxSourceSide

	// maxImageTargetPixels 是单张图片目标绘制区域的像素上限。
	maxImageTargetPixels = 20_000_000
	// maxImageTargetSide 是单张图片目标绘制区域单边上限。
	maxImageTargetSide = 16000

	// maxGIFFrames 是 GIF 帧表统计上限。只解首帧，但仍限制帧数量级，
	// 避免异常帧表驱动长时间扫描。
	maxGIFFrames = imgcheck.MaxGIFFrames
	// maxGIFTotalPixels 是 GIF 所有帧"声明像素"的累计上限（仅由块头计算，
	// 不解码额外帧）；超过即明确拒绝，防止恶意多帧文件。
	maxGIFTotalPixels = imgcheck.MaxGIFTotalPixels

	// maxRenderImagePixels 是单次渲染中所有图片（源图解码 + 目标缩放）
	// 累计像素预算；超过后该图片不再绘制并返回明确错误。
	maxRenderImagePixels = 64_000_000

	// maxLayerPixels 是单个中间图层（图片/渐变/文字/变换图层）的像素上限
	// （RGBA 约 80MB），与既有渐变 20M 上限一致。
	maxLayerPixels = 20_000_000
	// maxLayerSide 是单个中间图层单边上限。
	maxLayerSide = 16000

	// maxRenderLayerPixels 是单次渲染中中间图层的累计分配像素预算，防止
	// 大量超限图元把同一次转换拖垮；超过后不再合成新的中间图层。
	maxRenderLayerPixels = 192_000_000

	// maxCoordinate 是缩放后的绝对坐标上限。调用方（geom/parse）已把原始
	// 坐标限制在 ±100000，scale ≤4 时最多 ±400000；这里留出余量，仅用于
	// 在转成 int 前拒绝"有限但极大"的坐标，避免未定义的整数转换。
	maxCoordinate = 1_000_000

	// maxResampleSupport 是 Lanczos 重采样窗口的单侧上限（像素）。极端
	// 缩小比例下 Pillow 语义的窗口会随比例线性放大，这里夹取窗口大小，
	// 用轻微视觉近似换取确定的 CPU 上界；常规比例（缩小 ≤170 倍）不受影响。
	maxResampleSupport = 512
)

// pixelBudget 计算并校验 width×height。先比较单边上限、再做乘法，避免
// 极端宽高在 32 位平台上乘出负数或溢出。
func pixelBudget(width, height, sideLimit, pixelLimit int) (int, bool) {
	if width <= 0 || height <= 0 || width > sideLimit || height > sideLimit {
		return 0, false
	}
	pixels := width * height
	if pixels <= 0 || pixels > pixelLimit {
		return 0, false
	}
	return pixels, true
}

// checkCanvasSize 在分配画布像素缓冲前校验输出尺寸。
func checkCanvasSize(width, height int) error {
	if _, ok := pixelBudget(width, height, maxCanvasSide, maxCanvasPixels); !ok {
		return fmt.Errorf("画布尺寸超过预算（%d×%d，单边≤%d，像素≤%d）", width, height, maxCanvasSide, maxCanvasPixels)
	}
	return nil
}

// checkImageSourceSize 在解码像素前校验图片容器头声明的源尺寸。
// 委托共享的 imgcheck.CheckSourceSize，保证 render 与 convert 使用同一预算
// 与同一错误文案。
func checkImageSourceSize(width, height int) error {
	return imgcheck.CheckSourceSize(width, height)
}

// checkImageTargetSize 在解码/缩放前校验图片目标绘制区域尺寸。
func checkImageTargetSize(width, height int) error {
	if _, ok := pixelBudget(width, height, maxImageTargetSide, maxImageTargetPixels); !ok {
		return fmt.Errorf("图片目标尺寸超过预算（%d×%d，单边≤%d，像素≤%d）", width, height, maxImageTargetSide, maxImageTargetPixels)
	}
	return nil
}

// checkLayerSize 在分配中间图层前校验宽高与像素预算。
func checkLayerSize(width, height int) error {
	if _, ok := pixelBudget(width, height, maxLayerSide, maxLayerPixels); !ok {
		return fmt.Errorf("中间图层尺寸超过预算（%d×%d，单边≤%d，像素≤%d）", width, height, maxLayerSide, maxLayerPixels)
	}
	return nil
}

// layerSizeWithinBudget 供不能返回错误的 newLayer 使用：超出预算时返回
// false，newLayer 据此退化为空图层（绘制/合成阶段自然为空）。
func layerSizeWithinBudget(width, height int) (int, int, bool) {
	if width <= 0 || height <= 0 {
		return 0, 0, false
	}
	if width > maxLayerSide || height > maxLayerSide || width*height > maxLayerPixels {
		return 0, 0, false
	}
	return width, height, true
}
