package collector

import (
	"encoding/json"
	"errors"
	"math"
	"math/big"
	"strconv"
	"strings"
	"time"

	"mini-scada/drivers/modbus"
)

// Conversion follows the contract order after a driver read: type and finite
// checks, then raw*scale+offset (or bool invert), then range limits. Integer
// points use exact rational arithmetic; a non-integral result is rejected per
// sample instead of being silently truncated.

const (
	// futureSkewTolerance and maxSourceAge bound "anomalous" source times.
	// Anomalous times are downgraded to uncertain, counted as diagnostics and
	// never overwrite a fresher live value.
	futureSkewTolerance = time.Minute
	maxSourceAge        = 24 * time.Hour
)

type rangeLimits struct {
	min *big.Rat
	max *big.Rat
}

// parseDecimal accepts plain decimal text only: optional sign, digits and an
// optional fractional part. Exponents, fractions and base prefixes are
// rejected so scale/offset settings stay portable across CSV and the API.
func parseDecimal(s string) (*big.Rat, error) {
	s = strings.TrimSpace(s)
	if s == "" {
		return nil, errors.New("empty decimal")
	}
	t := s
	if t[0] == '+' || t[0] == '-' {
		t = t[1:]
	}
	digits, dot, frac := 0, false, false
	for i := 0; i < len(t); i++ {
		c := t[i]
		switch {
		case c >= '0' && c <= '9':
			if dot {
				frac = true
			}
			digits++
		case c == '.' && !dot:
			dot = true
		default:
			return nil, errors.New("invalid decimal")
		}
	}
	if digits == 0 || (dot && !frac) {
		return nil, errors.New("invalid decimal")
	}
	r, ok := new(big.Rat).SetString(s)
	if !ok {
		return nil, errors.New("invalid decimal")
	}
	return r, nil
}

// ValidConversionNumber reports whether s is a plain decimal usable as a
// scale/offset setting (empty means the caller applies the default).
func ValidConversionNumber(s string) bool {
	if s == "" {
		return true
	}
	_, err := parseDecimal(s)
	return err == nil
}

// ValidLimitsJSON reports whether s is a usable limits setting: "{}" or an
// object with optional decimal min/max bounds.
func ValidLimitsJSON(s string) bool {
	_, err := parseLimitsJSON(s)
	return err == nil
}

// parseLimitsJSON accepts {"min":N,"max":N} with numbers or decimal strings;
// either bound may be omitted. A missing "{}" means no range check.
func parseLimitsJSON(s string) (*rangeLimits, error) {
	s = strings.TrimSpace(s)
	if s == "" || s == "{}" {
		return nil, nil
	}
	var raw map[string]json.RawMessage
	if err := json.Unmarshal([]byte(s), &raw); err != nil {
		return nil, errors.New("invalid limits json")
	}
	for k := range raw {
		if k != "min" && k != "max" {
			return nil, errors.New("limits key must be min or max")
		}
	}
	lim := &rangeLimits{}
	for _, bound := range []struct {
		key string
		dst **big.Rat
	}{{"min", &lim.min}, {"max", &lim.max}} {
		msg, ok := raw[bound.key]
		if !ok {
			continue
		}
		var text string
		if err := json.Unmarshal(msg, &text); err != nil {
			var num json.Number
			if err2 := json.Unmarshal(msg, &num); err2 != nil {
				return nil, errors.New("limits bound must be a decimal")
			}
			text = num.String()
		}
		v, err := parseDecimal(text)
		if err != nil {
			return nil, errors.New("limits bound must be a decimal")
		}
		*bound.dst = v
	}
	if lim.min == nil && lim.max == nil {
		return nil, nil
	}
	if lim.min != nil && lim.max != nil && lim.min.Cmp(lim.max) > 0 {
		return nil, errors.New("limits min exceeds max")
	}
	return lim, nil
}

// ratFromValue converts a driver value to an exact rational. Integer points
// must already be integral values; floats are accepted as-is.
func ratFromValue(v any) (*big.Rat, bool) {
	switch x := v.(type) {
	case string:
		r, err := parseDecimal(x) // int64 convention: decimal string
		if err != nil {
			return nil, false
		}
		return r, true
	case int32:
		return new(big.Rat).SetInt64(int64(x)), true
	case int64:
		return new(big.Rat).SetInt64(x), true
	case float32:
		f := float64(x)
		if math.IsNaN(f) || math.IsInf(f, 0) {
			return nil, false
		}
		return new(big.Rat).SetFloat64(f), true
	case float64:
		if math.IsNaN(x) || math.IsInf(x, 0) {
			return nil, false
		}
		return new(big.Rat).SetFloat64(x), true
	}
	return nil, false
}

func finiteNumeric(v any) bool {
	switch x := v.(type) {
	case float64:
		return !math.IsNaN(x) && !math.IsInf(x, 0)
	case float32:
		f := float64(x)
		return !math.IsNaN(f) && !math.IsInf(f, 0)
	case int32, int64, bool, string:
		return true
	}
	return false
}

// convertSample applies the contract conversion chain to one driver sample.
// The returned quality is "good" or "uncertain"; a non-nil error means the
// sample must be published as bad with a nil value (never a fake zero).
func convertSample(p point, s modbus.Sample) (modbus.Sample, string, error) {
	if s.Value != nil && !finiteNumeric(s.Value) {
		s.RawQuality = "non_finite_value"
		return s, "", errors.New("non-finite value")
	}
	if p.Invert {
		b, ok := s.Value.(bool)
		if !ok {
			s.RawQuality = "invert_requires_bool"
			return s, "", errors.New("invert requires bool")
		}
		s.Value = !b
	}
	if p.Type == "bool" || p.Type == "text" {
		if (p.Scale != "" && p.Scale != "1") || (p.Offset != "" && p.Offset != "0") {
			s.RawQuality = "conversion_not_applicable"
			return s, "", errors.New("scale/offset not applicable to this type")
		}
		limits, err := parseLimitsJSON(p.Limits)
		if err != nil {
			s.RawQuality = "invalid_limits"
			return s, "", err
		}
		if limits != nil {
			s.RawQuality = "limits_not_applicable"
			return s, "", errors.New("limits not applicable to this type")
		}
		return s, "good", nil
	}
	// A finite native value of the destination type needs no rational
	// arithmetic for an exact identity transform. Restrict this shortcut to
	// canonical defaults; unusual spellings, bounds and type conversions
	// retain the decimal validation, precision and error reporting below.
	if (p.Scale == "" || p.Scale == "1") && (p.Offset == "" || p.Offset == "0") && (p.Limits == "" || p.Limits == "{}") {
		switch v := s.Value.(type) {
		case float64:
			if p.Type == "float64" && !(v == 0 && math.Signbit(v)) {
				return s, qualityGood, nil
			}
		case float32:
			if p.Type == "float32" && !(v == 0 && math.Signbit(float64(v))) {
				return s, qualityGood, nil
			}
		case int32:
			if p.Type == "int32" {
				return s, qualityGood, nil
			}
		case int64:
			if p.Type == "int64" {
				s.Value = strconv.FormatInt(v, 10)
				return s, qualityGood, nil
			}
		}
	}
	scale, err := parseDecimal(orDefault(p.Scale, "1"))
	if err != nil {
		s.RawQuality = "invalid_scale"
		return s, "", errors.New("invalid scale")
	}
	offset, err := parseDecimal(orDefault(p.Offset, "0"))
	if err != nil {
		s.RawQuality = "invalid_offset"
		return s, "", errors.New("invalid offset")
	}
	limits, err := parseLimitsJSON(p.Limits)
	if err != nil {
		s.RawQuality = "invalid_limits"
		return s, "", err
	}
	raw, ok := ratFromValue(s.Value)
	if !ok {
		s.RawQuality = "value_type_mismatch"
		return s, "", errors.New("value does not match point type")
	}
	converted := new(big.Rat).Mul(raw, scale)
	converted.Add(converted, offset)
	switch p.Type {
	case "int32", "int64":
		if !converted.IsInt() {
			s.RawQuality = "conversion_not_integral"
			return s, "", errors.New("converted value is not integral")
		}
		i := converted.Num()
		if p.Type == "int32" {
			if !i.IsInt64() || i.Int64() < math.MinInt32 || i.Int64() > math.MaxInt32 {
				s.RawQuality = "conversion_out_of_range"
				return s, "", errors.New("converted int32 out of range")
			}
			s.Value = int32(i.Int64())
		} else {
			if !i.IsInt64() {
				s.RawQuality = "conversion_out_of_range"
				return s, "", errors.New("converted int64 out of range")
			}
			s.Value = strconv.FormatInt(i.Int64(), 10)
		}
	case "float32", "float64":
		f, _ := converted.Float64()
		if math.IsNaN(f) || math.IsInf(f, 0) {
			s.RawQuality = "conversion_out_of_range"
			return s, "", errors.New("converted float not finite")
		}
		if p.Type == "float32" {
			if math.Abs(f) > math.MaxFloat32 {
				s.RawQuality = "conversion_out_of_range"
				return s, "", errors.New("converted float32 out of range")
			}
			s.Value = float32(f)
		} else {
			s.Value = f
		}
	default:
		s.RawQuality = "unsupported_point_type"
		return s, "", errors.New("unsupported point type")
	}
	quality := "good"
	if limits != nil {
		// Out of range keeps the finite converted value but never reports good.
		outOfRange := (limits.min != nil && converted.Cmp(limits.min) < 0) ||
			(limits.max != nil && converted.Cmp(limits.max) > 0)
		if outOfRange {
			quality = "uncertain"
			if s.RawQuality == "" {
				s.RawQuality = "out_of_limits"
			} else {
				s.RawQuality += ";out_of_limits"
			}
		}
	}
	return s, quality, nil
}

// anomalousTime reports whether a source time is unusable as a normal device
// timestamp and the reason. Tolerances are engineering defaults, not vendor
// semantics: more than futureSkewTolerance ahead of receive time, or older
// than maxSourceAge behind it.
func anomalousTime(source, received time.Time) (bool, string) {
	if source.IsZero() {
		return false, ""
	}
	if source.After(received.Add(futureSkewTolerance)) {
		return true, "source_time_future"
	}
	if source.Before(received.Add(-maxSourceAge)) {
		return true, "source_time_too_old"
	}
	return false, ""
}

// staleThreshold returns the no-success window after which a point is marked
// stale. Polled points use max(3*scanMs, 3000ms); MQTT silence uses the
// per-point maxSilenceMs (default 60s, 0 disables the silence verdict).
func staleThreshold(protocol string, scanMS, maxSilenceMS int64) time.Duration {
	if protocol == "mqtt" {
		if maxSilenceMS == 0 {
			return 0
		}
		return time.Duration(maxSilenceMS) * time.Millisecond
	}
	interval := scanMS
	if interval <= 0 || interval > 3600000 {
		interval = 1000
	}
	return time.Duration(max(interval*3, 3000)) * time.Millisecond
}

// subscriptionVerifyInterval returns the period of the read-only node
// verification that keeps one OPC UA change subscription fresh. It follows the
// fastest configured point scan, so a value that stops changing is still proved
// readable at least as often as the point was meant to be sampled, bounded to
// [1s, 30s]. An explicit subscriptionVerifyMs connection option overrides the
// derived period.
func subscriptionVerifyInterval(o Options, points []point) time.Duration {
	if o.SubscriptionVerifyMS > 0 {
		d := time.Duration(o.SubscriptionVerifyMS) * time.Millisecond
		if d < 100*time.Millisecond {
			return 100 * time.Millisecond
		}
		if d > 10*time.Minute {
			return 10 * time.Minute
		}
		return d
	}
	fastest := int64(0)
	for _, p := range points {
		if p.ScanMS > 0 && p.ScanMS <= 3600000 && (fastest == 0 || p.ScanMS < fastest) {
			fastest = p.ScanMS
		}
	}
	if fastest == 0 {
		fastest = 1000
	}
	d := time.Duration(fastest) * time.Millisecond
	if d < time.Second {
		return time.Second
	}
	if d > 30*time.Second {
		return 30 * time.Second
	}
	return d
}

// subscriptionStaleThreshold returns the freshness window of a change
// subscription. A healthy constant value only becomes stale after three failed
// verification periods: sample silence alone (the normal state of a change
// subscription) is not evidence that the link died.
func subscriptionStaleThreshold(verifyEvery time.Duration) time.Duration {
	d := 3 * verifyEvery
	if d < 3*time.Second {
		return 3 * time.Second
	}
	return d
}

// pointStaleThreshold selects the freshness rule of one point. Polled points age
// with the scan interval, MQTT silence points with maxSilenceMs, and OPC UA
// change subscriptions with their read-only verification period, because only the
// last rule can distinguish an unchanged value from a dead link.
func pointStaleThreshold(c config, p point) time.Duration {
	if c.Protocol == "opcua" && c.Options.SampleMode == "subscription" {
		return subscriptionStaleThreshold(subscriptionVerifyInterval(c.Options, c.Points))
	}
	return staleThreshold(c.Protocol, p.ScanMS, p.History.MaxSilenceMS)
}

func orDefault(v, def string) string {
	if v == "" {
		return def
	}
	return v
}
