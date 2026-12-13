package modbus

import (
	"math"
	"testing"
)

// TestDecodeWordOrderMatrix covers the contract's 16/32/64-bit signed values and
// word/byte orders register by register, including boundaries, because a wrong
// order silently produces plausible but wrong numbers.
func TestDecodeWordOrderMatrix(t *testing.T) {
	cases := []struct {
		name  string
		regs  []uint16
		typ   string
		order string
		want  any
	}{
		{"int16 AB min", []uint16{0x8000}, "int16", "AB", int32(-32768)},
		{"int16 BA min", []uint16{0x0080}, "int16", "BA", int32(-32768)},
		{"int16 AB max", []uint16{0x7FFF}, "int16", "AB", int32(32767)},
		{"uint16 AB max", []uint16{0xFFFF}, "uint16", "AB", int32(65535)},
		{"uint16 BA one", []uint16{0x0100}, "uint16", "BA", int32(1)},

		{"int32 ABCD min", []uint16{0x8000, 0x0000}, "int32", "ABCD", int32(-2147483648)},
		{"int32 BADC min", []uint16{0x0080, 0x0000}, "int32", "BADC", int32(-2147483648)},
		{"int32 CDAB min", []uint16{0x0000, 0x8000}, "int32", "CDAB", int32(-2147483648)},
		{"int32 DCBA min", []uint16{0x0000, 0x0080}, "int32", "DCBA", int32(-2147483648)},
		{"int32 ABCD max", []uint16{0x7FFF, 0xFFFF}, "int32", "ABCD", int32(2147483647)},
		{"uint32 ABCD max", []uint16{0xFFFF, 0xFFFF}, "uint32", "ABCD", "4294967295"},
		{"uint32 CDAB one", []uint16{0x0001, 0x0000}, "uint32", "CDAB", "1"},

		{"float32 ABCD", []uint16{0x4228, 0x0000}, "float32", "ABCD", float32(42)},
		{"float32 BADC", []uint16{0x2842, 0x0000}, "float32", "BADC", float32(42)},
		{"float32 CDAB", []uint16{0x0000, 0x4228}, "float32", "CDAB", float32(42)},
		{"float32 DCBA", []uint16{0x0000, 0x2842}, "float32", "DCBA", float32(42)},

		{"int64 ABCD -2", []uint16{0xFFFF, 0xFFFF, 0xFFFF, 0xFFFE}, "int64", "ABCD", "-2"},
		{"int64 ABCD max", []uint16{0x7FFF, 0xFFFF, 0xFFFF, 0xFFFF}, "int64", "ABCD", "9223372036854775807"},
		{"int64 ABCD min", []uint16{0x8000, 0x0000, 0x0000, 0x0000}, "int64", "ABCD", "-9223372036854775808"},
		{"float64 ABCD 42.5", []uint16{0x4045, 0x4000, 0x0000, 0x0000}, "float64", "ABCD", float64(42.5)},
		{"float64 ABCD -1.5", []uint16{0xBFF8, 0x0000, 0x0000, 0x0000}, "float64", "ABCD", float64(-1.5)},
	}
	for _, tc := range cases {
		got, err := DecodeValue(tc.regs, Point{Area: "holding", Type: tc.typ, Order: tc.order})
		if err != nil {
			t.Fatalf("%s: decode: %v", tc.name, err)
		}
		if got != tc.want {
			t.Fatalf("%s: got %#v (%T), want %#v (%T)", tc.name, got, got, tc.want, tc.want)
		}
	}
}

// TestDecodeRejectsNonFiniteAndShortBlocks proves NaN/Inf and short register
// blocks fail instead of masquerading as good numbers.
func TestDecodeRejectsNonFiniteAndShortBlocks(t *testing.T) {
	for _, tc := range []struct {
		name  string
		regs  []uint16
		typ   string
		order string
	}{
		{"float32 NaN", []uint16{0x7FC0, 0x0000}, "float32", "ABCD"},
		{"float32 +Inf", []uint16{0x7F80, 0x0000}, "float32", "ABCD"},
		{"float32 -Inf", []uint16{0xFF80, 0x0000}, "float32", "ABCD"},
		{"float64 NaN", []uint16{0x7FF8, 0x0000, 0x0000, 0x0000}, "float64", "ABCD"},
		{"float64 +Inf", []uint16{0x7FF0, 0x0000, 0x0000, 0x0000}, "float64", "ABCD"},
		{"short int64 block", []uint16{0x0000, 0x0000, 0x0000}, "int64", "ABCD"},
		{"short float64 block", []uint16{0x0000, 0x0000}, "float64", "ABCD"},
	} {
		if _, err := DecodeValue(tc.regs, Point{Area: "holding", Type: tc.typ, Order: tc.order}); err == nil {
			t.Fatalf("%s accepted", tc.name)
		}
	}
	// Raw bit patterns that are finite must still decode.
	if v, err := DecodeValue([]uint16{0x7F7F, 0xFFFF}, Point{Area: "holding", Type: "float32", Order: "ABCD"}); err != nil || math.IsInf(float64(v.(float32)), 0) {
		t.Fatalf("max finite float32 rejected: %v %v", v, err)
	}
}

// TestValidateOrderAndRangeRules records exactly which orders each width accepts
// and where the register range ends.
func TestValidateOrderAndRangeRules(t *testing.T) {
	accepted := []Point{
		{Unit: 1, Area: "holding", Address: 0, Type: "int16", Order: "AB"},
		{Unit: 247, Area: "holding", Address: 0, Type: "uint16", Order: "BA"},
		{Unit: 1, Area: "input", Address: 0, Type: "int32", Order: "ABCD"},
		{Unit: 1, Area: "input", Address: 0, Type: "uint32", Order: "BADC"},
		{Unit: 1, Area: "input", Address: 0, Type: "float32", Order: "CDAB"},
		{Unit: 1, Area: "holding", Address: 0, Type: "float32", Order: "DCBA"},
		{Unit: 1, Area: "holding", Address: 65532, Type: "int64", Order: "ABCD"},
		{Unit: 1, Area: "holding", Address: 65532, Type: "float64", Order: "ABCD"},
		{Unit: 1, Area: "coil", Address: 0, Type: "bool"},
		{Unit: 1, Area: "discrete", Address: 65535, Type: "bool"},
	}
	for _, p := range accepted {
		if err := ValidatePoint(p); err != nil {
			t.Fatalf("valid point %+v rejected: %v", p, err)
		}
	}
	rejected := []Point{
		{Unit: 0, Area: "holding", Type: "int16", Order: "AB"},
		{Unit: 248, Area: "holding", Type: "int16", Order: "AB"},
		{Unit: 1, Area: "holding", Type: "int16", Order: "ABCD"},
		{Unit: 1, Area: "holding", Type: "int32", Order: "AB"},
		{Unit: 1, Area: "holding", Type: "int32", Order: "ABCDEF"},
		{Unit: 1, Area: "holding", Type: "int64", Order: "BADC"},
		{Unit: 1, Area: "holding", Type: "int64", Order: "CDAB"},
		{Unit: 1, Area: "holding", Type: "float64", Order: "DCBA"},
		{Unit: 1, Area: "holding", Address: 65533, Type: "int64", Order: "ABCD"},
		{Unit: 1, Area: "holding", Address: 65535, Type: "int32", Order: "ABCD"},
		{Unit: 1, Area: "holding", Type: "text", Order: "AB"},
		{Unit: 1, Area: "coil", Type: "int32", Order: "ABCD"},
		{Unit: 1, Area: "invalid", Type: "int16", Order: "AB"},
	}
	for _, p := range rejected {
		if err := ValidatePoint(p); err == nil {
			t.Fatalf("invalid point %+v accepted", p)
		}
	}
	for typ, want := range map[string]uint16{"bool": 0, "int16": 1, "uint16": 1, "int32": 2, "uint32": 2, "float32": 2, "int64": 4, "float64": 4, "text": 0} {
		if got := RegistersForType(typ); got != want {
			t.Fatalf("RegistersForType(%q) = %d, want %d", typ, got, want)
		}
	}
}
