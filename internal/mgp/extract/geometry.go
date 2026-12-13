package extract

import (
	"encoding/base64"
	"encoding/binary"
	"errors"
	"math"

	"mini-scada/internal/mgp/internal/maputil"
	"mini-scada/internal/mgp/parse"
)

// degreesToRadians 与 CPython math.radians 的常量完全一致：
// 先把 π 舍入为 float64，再除以 180（对应 C 的 static const double degToRad = Py_MATH_PI / 180.0）。
var degreesToRadians = float64(math.Pi) / 180.0

var (
	// 错误文案与参考实现 geometry.py 的 ValueError 保持一致，会进入 invalid_transform 问题记录。
	errChangeLengthMismatch = errors.New("变换记录长度不一致")
	errChangeInvalid        = errors.New("变换参数无效")
)

// multiplyMatrices 与参考实现 _multiply 的运算顺序一致。
func multiplyMatrices(left, right [6]float64) [6]float64 {
	a, b, c, d, e, f := left[0], left[1], left[2], left[3], left[4], left[5]
	g, h, i, j, k, t := right[0], right[1], right[2], right[3], right[4], right[5]
	return [6]float64{
		a*g + c*h,
		b*g + d*h,
		a*i + c*j,
		b*i + d*j,
		a*k + c*t + e,
		b*k + d*t + f,
	}
}

// changeBytes 取得形变记录原始字节。parse 输出是 []byte；golden 规范化后是 base64 字符串。
func changeBytes(object map[string]any) []byte {
	switch value := object["changes"].(type) {
	case []byte:
		return value
	case string:
		if raw, err := base64.StdEncoding.DecodeString(value); err == nil {
			return raw
		}
	}
	return nil
}

// objectMatrix 对应参考实现 geometry.object_matrix：合成图元自身及父组合的旋转、镜像矩阵。
//
// e.trig 提供与参考 libm 一致（正确舍入）的 sin/cos。
//
// 实现刻意与 converter/src/mgp_parse/geometry.py 逐行对齐，而没有复用
// parse.ObjectMatrix：后者用 Go math.Sin/Cos 与 parameter*π/180 的舍入顺序，在
// 315° 等角度上与参考 libm 相差 1 ulp，会让旋转组合里的候选点坐标无法逐位对齐。
func (e *extractor) objectMatrix(object map[string]any, parent [6]float64) ([6]float64, error) {
	matrix := parse.Identity
	changes := changeBytes(object)
	changeCount, _ := maputil.Int(object["change_count"])
	if len(changes) != changeCount*13 {
		return matrix, errChangeLengthMismatch
	}
	for offset := 0; offset < len(changes); offset += 13 {
		kind := changes[offset]
		parameter := float64(math.Float32frombits(binary.LittleEndian.Uint32(changes[offset+1:])))
		x := float64(math.Float32frombits(binary.LittleEndian.Uint32(changes[offset+5:])))
		y := float64(math.Float32frombits(binary.LittleEndian.Uint32(changes[offset+9:])))
		if !finite(parameter) || !finite(x) || !finite(y) ||
			math.Abs(parameter) > 100000 || math.Abs(x) > 100000 || math.Abs(y) > 100000 {
			return matrix, errChangeInvalid
		}
		var transform [6]float64
		switch kind {
		case 0:
			angle := parameter * degreesToRadians
			cosine := e.trig.pyCos(angle)
			sine := e.trig.pySin(angle)
			transform = [6]float64{
				cosine,
				sine,
				-sine,
				cosine,
				x - cosine*x + sine*y,
				y - sine*x - cosine*y,
			}
		case 1:
			transform = [6]float64{1, 0, 0, -1, 0, 2 * parameter}
		case 2:
			transform = [6]float64{-1, 0, 0, 1, 2 * parameter, 0}
		default:
			// 参考实现对未知变换类型只发 warning（提取阶段忽略 warning），继续后续记录。
			continue
		}
		matrix = multiplyMatrices(matrix, transform)
	}
	mirror, _ := maputil.Int(object["mirror"])
	switch mirror {
	case 1:
		matrix = multiplyMatrices(matrix, [6]float64{1, 0, 0, -1, 0, 0})
	case 2:
		matrix = multiplyMatrices(matrix, [6]float64{-1, 0, 0, 1, 0, 0})
	case 3:
		matrix = multiplyMatrices(matrix, [6]float64{1, 0, 0, -1, 0, 2})
		matrix = multiplyMatrices(matrix, [6]float64{-1, 0, 0, 1, 2, 0})
	}
	// 参考实现对未知镜像类型只发 warning；rotate_angle 元数据告警在提取阶段被忽略。
	return multiplyMatrices(parent, matrix), nil
}
