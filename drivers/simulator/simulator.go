// Package simulator produces explicitly simulated values without device access.
package simulator

import (
	"bytes"
	"crypto/sha256"
	"encoding/binary"
	"encoding/json"
	"errors"
	"io"
	"math"
	"time"
)

const maxMagnitude = 1e12
const maxPeriodMS int64 = 86400000
const maxEpochMS int64 = 253402300799999 // last millisecond in year 9999

// Config is immutable after Parse and may safely be read concurrently.
type Config struct {
	kind                               string
	canonical                          []byte
	value                              float64
	boolean                            bool
	offset, amplitude, phase, min, max float64
	period, epoch, seed                int64
	steps                              []float64
}

// Sample is marked so simulated values cannot be confused with field data.
type Sample struct {
	Value        any       `json:"value"`
	Quality      string    `json:"quality"`
	Source       string    `json:"source"`
	ReceivedTime time.Time `json:"receivedTime"`
}

func decodeStrict(raw []byte, dst any) error {
	d := json.NewDecoder(bytes.NewReader(raw))
	d.DisallowUnknownFields()
	if err := d.Decode(dst); err != nil {
		return err
	}
	var extra any
	if err := d.Decode(&extra); !errors.Is(err, io.EOF) {
		return errors.New("unexpected trailing JSON")
	}
	return nil
}
func validNumber(v float64) bool {
	return !math.IsNaN(v) && !math.IsInf(v, 0) && math.Abs(v) <= maxMagnitude
}
func validPeriod(v int64) bool        { return v >= 100 && v <= maxPeriodMS }
func validEpoch(v int64) bool         { return v >= 0 && v <= maxEpochMS }
func canonical(v any) ([]byte, error) { return json.Marshal(v) }

// Parse strictly validates source JSON and its point type. Numeric kinds use
// float64; the bool kind uses bool. It never evaluates user expressions.
func Parse(raw []byte, pointType string) (*Config, error) {
	if len(raw) == 0 || len(raw) > 16384 {
		return nil, errors.New("invalid simulator source size")
	}
	var selector struct {
		Kind string `json:"kind"`
	}
	if err := json.Unmarshal(raw, &selector); err != nil {
		return nil, err
	}
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(raw, &fields); err != nil {
		return nil, err
	}
	for _, field := range fields {
		if bytes.Equal(bytes.TrimSpace(field), []byte("null")) {
			return nil, errors.New("null simulator field")
		}
	}
	c := &Config{kind: selector.Kind}
	var payload any
	switch selector.Kind {
	case "constant":
		var v struct {
			Kind  string   `json:"kind"`
			Value *float64 `json:"value"`
		}
		if err := decodeStrict(raw, &v); err != nil {
			return nil, err
		}
		if pointType != "float64" || v.Value == nil || !validNumber(*v.Value) {
			return nil, errors.New("constant requires a finite float64 value")
		}
		c.value = *v.Value
		payload = v
	case "sine":
		var v struct {
			Kind      string   `json:"kind"`
			Offset    float64  `json:"offset"`
			Amplitude *float64 `json:"amplitude"`
			PeriodMS  *int64   `json:"periodMs"`
			PhaseRad  float64  `json:"phaseRad,omitempty"`
			EpochMS   int64    `json:"epochMs,omitempty"`
		}
		if err := decodeStrict(raw, &v); err != nil {
			return nil, err
		}
		if pointType != "float64" || v.Amplitude == nil || v.PeriodMS == nil || !validNumber(v.Offset) || !validNumber(*v.Amplitude) || *v.Amplitude < 0 || !validNumber(v.PhaseRad) || !validPeriod(*v.PeriodMS) || !validEpoch(v.EpochMS) {
			return nil, errors.New("invalid sine parameters")
		}
		c.offset, c.amplitude, c.period, c.phase, c.epoch = v.Offset, *v.Amplitude, *v.PeriodMS, v.PhaseRad, v.EpochMS
		payload = v
	case "step":
		var v struct {
			Kind       string    `json:"kind"`
			Values     []float64 `json:"values"`
			IntervalMS *int64    `json:"intervalMs"`
			EpochMS    int64     `json:"epochMs,omitempty"`
		}
		if err := decodeStrict(raw, &v); err != nil {
			return nil, err
		}
		if pointType != "float64" || len(v.Values) == 0 || len(v.Values) > 256 || v.IntervalMS == nil || !validPeriod(*v.IntervalMS) || !validEpoch(v.EpochMS) {
			return nil, errors.New("invalid step parameters")
		}
		for _, n := range v.Values {
			if !validNumber(n) {
				return nil, errors.New("invalid step value")
			}
		}
		c.steps = append([]float64(nil), v.Values...)
		c.period, c.epoch = *v.IntervalMS, v.EpochMS
		payload = v
	case "increment", "decrement":
		var v struct {
			Kind       string   `json:"kind"`
			Min        *float64 `json:"min"`
			Max        *float64 `json:"max"`
			Step       *float64 `json:"step"`
			IntervalMS int64    `json:"intervalMs"`
			EpochMS    int64    `json:"epochMs,omitempty"`
		}
		if err := decodeStrict(raw, &v); err != nil {
			return nil, err
		}
		if pointType != "float64" || v.Min == nil || v.Max == nil || v.Step == nil || !validNumber(*v.Min) || !validNumber(*v.Max) || !validNumber(*v.Step) || *v.Min >= *v.Max || *v.Step <= 0 || (*v.Max-*v.Min) / *v.Step > 1e12 || !validPeriod(v.IntervalMS) || !validEpoch(v.EpochMS) {
			return nil, errors.New("invalid ramp parameters")
		}
		c.min, c.max, c.value, c.period, c.epoch = *v.Min, *v.Max, *v.Step, v.IntervalMS, v.EpochMS
		payload = v
	case "random":
		var v struct {
			Kind       string   `json:"kind"`
			Min        *float64 `json:"min"`
			Max        *float64 `json:"max"`
			Seed       *int64   `json:"seed"`
			IntervalMS *int64   `json:"intervalMs"`
			EpochMS    int64    `json:"epochMs,omitempty"`
		}
		if err := decodeStrict(raw, &v); err != nil {
			return nil, err
		}
		if pointType != "float64" || v.Min == nil || v.Max == nil || v.Seed == nil || v.IntervalMS == nil || !validNumber(*v.Min) || !validNumber(*v.Max) || *v.Min > *v.Max || *v.Seed < -9007199254740991 || *v.Seed > 9007199254740991 || !validPeriod(*v.IntervalMS) || !validEpoch(v.EpochMS) {
			return nil, errors.New("invalid random parameters")
		}
		c.min, c.max, c.seed, c.period, c.epoch = *v.Min, *v.Max, *v.Seed, *v.IntervalMS, v.EpochMS
		payload = v
	case "bool":
		var v struct {
			Kind     string `json:"kind"`
			Value    *bool  `json:"value"`
			ToggleMS int64  `json:"toggleMs,omitempty"`
			EpochMS  int64  `json:"epochMs,omitempty"`
		}
		if err := decodeStrict(raw, &v); err != nil {
			return nil, err
		}
		if pointType != "bool" || v.Value == nil || (v.ToggleMS != 0 && !validPeriod(v.ToggleMS)) || !validEpoch(v.EpochMS) {
			return nil, errors.New("invalid boolean parameters")
		}
		c.boolean, c.period, c.epoch = *v.Value, v.ToggleMS, v.EpochMS
		payload = v
	default:
		return nil, errors.New("unsupported simulator kind")
	}
	var err error
	c.canonical, err = canonical(payload)
	if err != nil {
		return nil, err
	}
	return c, nil
}

// Canonical returns a copy of validated source JSON for persistence.
func (c *Config) Canonical() []byte { return append([]byte(nil), c.canonical...) }

// Read uses UTC Unix milliseconds and deterministic buckets, not global RNG
// state. Before epoch the first bucket is held; at boundaries it advances.
func (c *Config) Read(at time.Time) (Sample, error) {
	if c == nil || at.IsZero() || at.UTC().Year() < 1970 || at.UTC().Year() > 9999 {
		return Sample{}, errors.New("invalid simulator time or configuration")
	}
	ms := at.UnixMilli()
	if ms < 0 || ms > maxEpochMS {
		return Sample{}, errors.New("simulator time outside supported range")
	}
	elapsed := int64(0)
	if ms > c.epoch {
		elapsed = ms - c.epoch
	}
	var value any
	switch c.kind {
	case "constant":
		value = c.value
	case "sine":
		value = c.offset + c.amplitude*math.Sin(2*math.Pi*float64(elapsed%c.period)/float64(c.period)+c.phase)
	case "step":
		value = c.steps[(elapsed/c.period)%int64(len(c.steps))]
	case "increment", "decrement":
		// Include the boundary for one interval even when the step does not divide the range.
		steps := int64(math.Ceil(math.Nextafter((c.max-c.min)/c.value, 0)))
		pos := (elapsed / c.period) % (steps + 1)
		delta := float64(pos) * c.value
		if c.kind == "increment" {
			value = math.Min(c.max, c.min+delta)
			if pos == steps {
				value = c.max
			}
		} else {
			value = math.Max(c.min, c.max-delta)
			if pos == steps {
				value = c.min
			}
		}
	case "random":
		var input [16]byte
		binary.BigEndian.PutUint64(input[:8], uint64(c.seed))
		binary.BigEndian.PutUint64(input[8:], uint64(elapsed/c.period))
		digest := sha256.Sum256(input[:])
		unit := float64(binary.BigEndian.Uint64(digest[:8])>>11) / float64(uint64(1)<<53)
		value = c.min + (c.max-c.min)*unit
	case "bool":
		value = c.boolean != (c.period > 0 && (elapsed/c.period)%2 == 1)
	default:
		return Sample{}, errors.New("uninitialized simulator configuration")
	}
	return Sample{Value: value, Quality: "good", Source: "simulator", ReceivedTime: at.UTC()}, nil
}
