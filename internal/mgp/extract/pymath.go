package extract

import (
	"math"
	"math/big"
)

// Python 参考实现的组合矩阵用 libm 的 sin/cos 计算，而 Go math.Sin/Cos 在 90/180/270/315
// 等角度上与 libm 相差 1 ulp；候选点坐标要求与参考 JSON 逐位一致，因此这里用高精度算术
// 计算 sin/cos 并正确舍入到 float64。
//
// 参考数据表明 libm 在这些角度上给出的是正确舍入结果（已用 150 位 Decimal 验算），
// 所以正确舍入的实现可以与参考逐位对齐。已知 libm 并非处处正确舍入（例如 sin(45°)
// 比正确舍入值大 1 ulp），若后续画面出现这类角度，坐标可能相差 1 ulp —— 这是本移植
// 的已知残余风险，需要针对新画面重新核对，而不是伪造成功。
//
// 三角函数缓存挂在 extractor 上（而非包级变量），保证 ExtractPoints 是纯函数、
// 多次调用结果不受调用顺序影响。

const trigPrecision = 256

var (
	piValue      *big.Float
	halfPiValue  *big.Float
	quarterPiVal *big.Float
)

func init() {
	piValue = computePi(trigPrecision)
	two := new(big.Float).SetPrec(trigPrecision).SetInt64(2)
	four := new(big.Float).SetPrec(trigPrecision).SetInt64(4)
	halfPiValue = new(big.Float).SetPrec(trigPrecision).Quo(piValue, two)
	quarterPiVal = new(big.Float).SetPrec(trigPrecision).Quo(piValue, four)
}

// computePi 用 Machin 公式 pi = 16*atan(1/5) - 4*atan(1/239) 计算高精度 pi。
func computePi(precision uint) *big.Float {
	one := new(big.Float).SetPrec(precision).SetInt64(1)
	atanInverse := func(divisor int64) *big.Float {
		xf := new(big.Float).SetPrec(precision).SetInt64(divisor)
		x := new(big.Float).SetPrec(precision).Quo(one, xf)
		square := new(big.Float).SetPrec(precision).Mul(x, x)
		term := new(big.Float).SetPrec(precision).Set(x)
		sum := new(big.Float).SetPrec(precision).Set(x)
		for index := int64(1); ; index++ {
			term.Mul(term, square)
			divisorValue := new(big.Float).SetPrec(precision).SetInt64(2*index + 1)
			added := new(big.Float).SetPrec(precision).Quo(term, divisorValue)
			if added.Sign() == 0 || added.MantExp(nil) < -int(precision)-8 {
				break
			}
			if index%2 == 1 {
				sum.Sub(sum, added)
			} else {
				sum.Add(sum, added)
			}
		}
		return sum
	}
	first := atanInverse(5)
	first.Mul(first, new(big.Float).SetPrec(precision).SetInt64(16))
	second := atanInverse(239)
	second.Mul(second, new(big.Float).SetPrec(precision).SetInt64(4))
	return new(big.Float).SetPrec(precision).Sub(first, second)
}

// trigCache 保存一次 ExtractPoints 内的 sin/cos 结果，避免重复高精度计算。
type trigCache struct {
	sin map[uint64]float64
	cos map[uint64]float64
}

func newTrigCache() *trigCache {
	return &trigCache{sin: map[uint64]float64{}, cos: map[uint64]float64{}}
}

// pySin 对应 CPython math.sin（libm），按正确舍入返回 float64。
func (c *trigCache) pySin(angle float64) float64 {
	return c.value(angle, true)
}

// pyCos 对应 CPython math.cos（libm），按正确舍入返回 float64。
func (c *trigCache) pyCos(angle float64) float64 {
	return c.value(angle, false)
}

func (c *trigCache) value(angle float64, wantSin bool) float64 {
	if angle == 0 {
		if wantSin {
			return 0
		}
		return 1
	}
	bits := math.Float64bits(angle)
	cache := c.sin
	if !wantSin {
		cache = c.cos
	}
	if cached, ok := cache[bits]; ok {
		return cached
	}
	value := trigUncached(angle, wantSin)
	cache[bits] = value
	return value
}

func trigUncached(angle float64, wantSin bool) float64 {
	precision := uint(trigPrecision)
	input := new(big.Float).SetPrec(precision).SetFloat64(angle)
	quadrant := int64(math.Round(angle / (math.Pi / 2)))
	remainder := new(big.Float)
	for {
		offset := new(big.Float).SetPrec(precision).SetInt64(quadrant)
		offset.Mul(offset, halfPiValue)
		remainder = new(big.Float).SetPrec(precision).Sub(input, offset)
		if remainder.Cmp(quarterPiVal) > 0 {
			quadrant++
			continue
		}
		negatedQuarter := new(big.Float).SetPrec(precision).Neg(quarterPiVal)
		if remainder.Cmp(negatedQuarter) < 0 {
			quadrant--
			continue
		}
		break
	}
	sine, cosine := bigSinCos(remainder, precision)
	switch ((quadrant % 4) + 4) % 4 {
	case 0:
		if wantSin {
			return asFloat64(sine)
		}
		return asFloat64(cosine)
	case 1:
		if wantSin {
			return asFloat64(cosine)
		}
		return -asFloat64(sine)
	case 2:
		if wantSin {
			return -asFloat64(sine)
		}
		return -asFloat64(cosine)
	default:
		if wantSin {
			return -asFloat64(cosine)
		}
		return asFloat64(sine)
	}
}

func asFloat64(value *big.Float) float64 {
	result, _ := value.Float64()
	return result
}

// bigSinCos 在 |r| <= pi/4 上用泰勒级数计算 sin(r)、cos(r)，按相对精度截断。
func bigSinCos(remainder *big.Float, precision uint) (sine, cosine *big.Float) {
	square := new(big.Float).SetPrec(precision).Mul(remainder, remainder)
	sine = new(big.Float).SetPrec(precision).Set(remainder)
	term := new(big.Float).SetPrec(precision).Set(remainder)
	for index := int64(1); ; index++ {
		term.Mul(term, square)
		divisor := new(big.Float).SetPrec(precision).SetInt64((2 * index) * (2*index + 1))
		term.Quo(term, divisor)
		term.Neg(term)
		if term.Sign() == 0 || term.MantExp(nil) < sine.MantExp(nil)-int(precision)-8 {
			break
		}
		sine.Add(sine, term)
	}
	cosine = new(big.Float).SetPrec(precision).SetInt64(1)
	term = new(big.Float).SetPrec(precision).SetInt64(1)
	for index := int64(1); ; index++ {
		term.Mul(term, square)
		divisor := new(big.Float).SetPrec(precision).SetInt64((2*index - 1) * (2 * index))
		term.Quo(term, divisor)
		term.Neg(term)
		if term.Sign() == 0 || term.MantExp(nil) < cosine.MantExp(nil)-int(precision)-8 {
			break
		}
		cosine.Add(cosine, term)
	}
	return sine, cosine
}
