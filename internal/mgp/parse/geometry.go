package parse

import "math"

// Identity 对应参考实现的 IDENTITY 六元素仿射矩阵。
var Identity = [6]float64{1, 0, 0, 1, 0, 0}

func multiply(left, right [6]float64) [6]float64 {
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

// TransformPoint 对单个坐标应用六元素仿射矩阵。
func TransformPoint(matrix [6]float64, x, y float64) (float64, float64) {
	a, b, c, d, e, f := matrix[0], matrix[1], matrix[2], matrix[3], matrix[4], matrix[5]
	return a*x + c*y + e, b*x + d*y + f
}

// ObjectMatrix 合成图元自身及父组合的旋转、镜像矩阵。
func ObjectMatrix(object map[string]any, parent [6]float64, warn func(string)) ([6]float64, error) {
	matrix := Identity
	changes, _ := object["changes"].([]byte)
	changeCount := intFrom(object["change_count"])
	if len(changes) != changeCount*13 {
		return matrix, unsupported("变换记录长度不一致")
	}
	for offset := 0; offset < len(changes); offset += 13 {
		kind := changes[offset]
		parameter := float64(math.Float32frombits(readU32At(changes, offset+1)))
		x := float64(math.Float32frombits(readU32At(changes, offset+5)))
		y := float64(math.Float32frombits(readU32At(changes, offset+9)))
		if !finite(parameter) || !finite(x) || !finite(y) || math.Abs(parameter) > 100000 || math.Abs(x) > 100000 || math.Abs(y) > 100000 {
			return matrix, unsupported("变换参数无效")
		}
		var transform [6]float64
		switch kind {
		case 0:
			angle := parameter * math.Pi / 180
			cosine, sine := math.Cos(angle), math.Sin(angle)
			transform = [6]float64{cosine, sine, -sine, cosine, x - cosine*x + sine*y, y - sine*x - cosine*y}
		case 1:
			transform = [6]float64{1, 0, 0, -1, 0, 2 * parameter}
		case 2:
			transform = [6]float64{-1, 0, 0, 1, 2 * parameter, 0}
		default:
			if warn != nil {
				warn("未知变换类型 " + itoa(int(kind)))
			}
			continue
		}
		matrix = multiply(matrix, transform)
	}
	mirror := intFrom(object["mirror"])
	switch mirror {
	case 1:
		matrix = multiply(matrix, [6]float64{1, 0, 0, -1, 0, 0})
	case 2:
		matrix = multiply(matrix, [6]float64{-1, 0, 0, 1, 0, 0})
	case 3:
		matrix = multiply(matrix, [6]float64{1, 0, 0, -1, 0, 2})
		matrix = multiply(matrix, [6]float64{-1, 0, 0, 1, 2, 0})
	case 0, 0xCCCCCCCC, 0xCDCDCDCD:
	default:
		if warn != nil {
			warn("未知镜像类型 " + itoa(mirror))
		}
	}
	if value, _ := object["rotate_angle"].(float64); value != 0 && len(changes) == 0 {
		if warn != nil {
			warn("旋转角元数据缺少对应变换记录")
		}
	}
	if matrix != Identity && warn != nil {
		warn("旋转或镜像已按原厂矩阵计算，尚未经图像对照")
	}
	return multiply(parent, matrix), nil
}

func finite(value float64) bool { return !math.IsNaN(value) && !math.IsInf(value, 0) }

func readU32At(data []byte, offset int) uint32 {
	if offset < 0 || offset+4 > len(data) {
		return 0
	}
	return uint32(data[offset]) | uint32(data[offset+1])<<8 | uint32(data[offset+2])<<16 | uint32(data[offset+3])<<24
}

func intFrom(value any) int {
	switch v := value.(type) {
	case int:
		return v
	case int32:
		return int(v)
	case uint32:
		return int(v)
	case float64:
		return int(v)
	}
	return 0
}

func itoa(value int) string {
	if value == 0 {
		return "0"
	}
	negative := value < 0
	if negative {
		value = -value
	}
	var digits [20]byte
	i := len(digits)
	for value > 0 {
		i--
		digits[i] = byte('0' + value%10)
		value /= 10
	}
	if negative {
		i--
		digits[i] = '-'
	}
	return string(digits[i:])
}
