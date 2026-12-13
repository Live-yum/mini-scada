package modbus

import (
	"context"
	"encoding/binary"
	"errors"
	mb "github.com/simonvetter/modbus"
	"io"
	"net"
	"strconv"
	"testing"
	"time"
)

type modbusRequest struct {
	unit     byte
	function byte
	address  uint16
	quantity uint16
}

// fakeModbus serves MBAP-framed requests on loopback. It is an isolated
// protocol simulator, not a claim about a physical device.
func fakeModbus(t *testing.T, respond func(modbusRequest) ([]uint16, byte)) (string, int, <-chan modbusRequest) {
	t.Helper()
	ln, e := net.Listen("tcp", "127.0.0.1:0")
	if e != nil {
		t.Fatal(e)
	}
	t.Cleanup(func() { _ = ln.Close() })
	requests := make(chan modbusRequest, 128)
	go func() {
		for {
			conn, e := ln.Accept()
			if e != nil {
				return
			}
			go func(c net.Conn) {
				defer c.Close()
				_ = c.SetDeadline(time.Now().Add(10 * time.Second))
				for {
					header := make([]byte, 7)
					if _, e := io.ReadFull(c, header); e != nil {
						return
					}
					length := int(binary.BigEndian.Uint16(header[4:6]))
					if length < 2 || length > 260 {
						return
					}
					pdu := make([]byte, length-1)
					if _, e := io.ReadFull(c, pdu); e != nil {
						return
					}
					req := modbusRequest{unit: header[6], function: pdu[0]}
					if len(pdu) >= 5 {
						req.address = binary.BigEndian.Uint16(pdu[1:3])
						req.quantity = binary.BigEndian.Uint16(pdu[3:5])
					}
					requests <- req
					regs, exception := respond(req)
					var body []byte
					if exception != 0 {
						body = []byte{req.function | 0x80, exception}
					} else if req.function == 3 || req.function == 4 {
						body = []byte{req.function, byte(len(regs) * 2)}
						for _, r := range regs {
							body = append(body, byte(r>>8), byte(r))
						}
					} else {
						body = []byte{req.function | 0x80, 1}
					}
					response := make([]byte, 7+len(body))
					copy(response[:2], header[:2])
					binary.BigEndian.PutUint16(response[4:6], uint16(1+len(body)))
					response[6] = req.unit
					copy(response[7:], body)
					if _, e := c.Write(response); e != nil {
						return
					}
				}
			}(conn)
		}
	}()
	host, portText, _ := net.SplitHostPort(ln.Addr().String())
	port, _ := strconv.Atoi(portText)
	return host, port, requests
}

func TestReadBlockSingleReadOnlyRequest(t *testing.T) {
	host, port, requests := fakeModbus(t, func(modbusRequest) ([]uint16, byte) {
		return []uint16{0x0001, 0x0002, 0x0003, 0x0004}, 0
	})
	regs, e := ReadBlock(context.Background(), Config{Host: host, Port: port, Timeout: time.Second}, 7, "input", 100, 4)
	if e != nil {
		t.Fatal(e)
	}
	if len(regs) != 4 || regs[0] != 1 || regs[3] != 4 {
		t.Fatalf("registers = %v", regs)
	}
	req := <-requests
	if req.unit != 7 || req.function != 4 || req.address != 100 || req.quantity != 4 {
		t.Fatalf("request = %+v", req)
	}
}

func TestBlockValidationBoundaries(t *testing.T) {
	cases := []struct {
		name    string
		unit    uint8
		area    string
		address uint16
		count   uint16
	}{
		{"zero unit", 0, "holding", 0, 1},
		{"unit above 247", 248, "holding", 0, 1},
		{"coil area", 1, "coil", 0, 1},
		{"discrete area", 1, "discrete", 0, 1},
		{"zero count", 1, "holding", 0, 0},
		{"count above 120", 1, "holding", 0, 121},
		{"span past 65535", 1, "holding", 65535, 2},
	}
	for _, tc := range cases {
		if e := validateBlock(tc.unit, tc.area, tc.address, tc.count); e == nil {
			t.Errorf("%s: accepted", tc.name)
		}
	}
	if e := validateBlock(247, "holding", 65532, 4); e != nil {
		t.Fatalf("top of range rejected: %v", e)
	}
}

func TestUnitsDoNotCrosstalk(t *testing.T) {
	host, port, requests := fakeModbus(t, func(r modbusRequest) ([]uint16, byte) {
		switch r.unit {
		case 1:
			return []uint16{111}, 0
		case 2:
			return []uint16{222}, 0
		default:
			return nil, 2
		}
	})
	cfg := Config{Host: host, Port: port, Timeout: time.Second}
	for _, tc := range []struct {
		unit byte
		want int32
	}{{1, 111}, {2, 222}} {
		sample, e := Read(context.Background(), cfg, Point{Unit: tc.unit, Area: "holding", Address: 7, Type: "uint16", Order: "AB"})
		if e != nil {
			t.Fatal(e)
		}
		if sample.Value != tc.want {
			t.Fatalf("unit %d value = %v want %d", tc.unit, sample.Value, tc.want)
		}
	}
	seen := map[byte]uint16{}
	for i := 0; i < 2; i++ {
		req := <-requests
		seen[req.unit] = req.address
	}
	if seen[1] != 7 || seen[2] != 7 {
		t.Fatalf("unit/address pairs = %v", seen)
	}
}

func TestDecodeValueTypesAndRegisters(t *testing.T) {
	cases := []struct {
		typ   string
		regs  []uint16
		order string
		want  any
	}{
		{"int16", []uint16{0xfffe}, "AB", int32(-2)},
		{"uint16", []uint16{0xffff}, "AB", int32(65535)},
		{"uint16", []uint16{0x00ff}, "AB", int32(255)},
		{"uint16", []uint16{0x00ff}, "BA", int32(65280)},
		{"int32", []uint16{0xffff, 0xfffe}, "ABCD", int32(-2)},
		{"uint32", []uint16{0xffff, 0xffff}, "ABCD", "4294967295"},
		{"float32", []uint16{0x4228, 0}, "ABCD", float32(42)},
		{"int64", []uint16{0xffff, 0xffff, 0xffff, 0xfffe}, "ABCD", "-2"},
		{"float64", []uint16{0x4045, 0x4000, 0, 0}, "ABCD", 42.5},
	}
	for _, tc := range cases {
		got, e := DecodeValue(tc.regs, Point{Type: tc.typ, Order: tc.order})
		if e != nil || got != tc.want {
			t.Errorf("%s %v = %v,%v want %v", tc.typ, tc.order, got, e, tc.want)
		}
	}
	for typ, want := range map[string]uint16{"int16": 1, "uint16": 1, "int32": 2, "uint32": 2, "float32": 2, "int64": 4, "float64": 4, "bool": 0, "text": 0} {
		if got := RegistersForType(typ); got != want {
			t.Errorf("RegistersForType(%s) = %d want %d", typ, got, want)
		}
	}
	if _, e := DecodeValue([]uint16{0}, Point{Type: "float32", Order: "ABCD"}); e == nil {
		t.Fatal("short block accepted")
	}
}

func TestTCPEvidenceUsesRepliesNotPointQuality(t *testing.T) {
	host, port, _ := fakeModbus(t, func(r modbusRequest) ([]uint16, byte) {
		if r.address == 100 {
			return nil, 2
		}
		if r.address == 101 {
			return nil, 0x0b
		}
		return []uint16{41}, 0
	})
	cfg := Config{Host: host, Port: port, Timeout: time.Second}
	p := Point{Unit: 7, Area: "holding", Address: 99, Type: "uint16", Order: "AB"}
	if val, signal, err := ReadTCPWithEvidence(context.Background(), cfg, p); err != nil || signal != TCPResponded || val.Value != int32(41) {
		t.Fatalf("valid: %+v %v %v", val, signal, err)
	}
	for addr, want := range map[uint16]error{100: mb.ErrIllegalDataAddress, 101: mb.ErrGWTargetFailedToRespond} {
		_, signal, err := ReadTCPBlockWithEvidence(context.Background(), cfg, p.Unit, p.Area, addr, 1)
		if !errors.Is(err, want) || signal != TCPResponded {
			t.Fatalf("exception at %d: %v %v", addr, signal, err)
		}
	}
	p.Unit = 0
	if _, signal, err := ReadTCPWithEvidence(context.Background(), cfg, p); err == nil || signal != TCPUnobserved {
		t.Fatalf("invalid config: %v %v", signal, err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, signal, err := ReadTCPBlockWithEvidence(ctx, cfg, 7, "holding", 99, 1); !errors.Is(err, context.Canceled) || signal != TCPUnobserved {
		t.Fatalf("cancelled: %v %v", signal, err)
	}
}
