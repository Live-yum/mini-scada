package modbus

import (
	"context"
	"encoding/binary"
	"io"
	"net"
	"strconv"
	"testing"
	"time"
)

func TestTCPReadOnly(t *testing.T) {
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer listener.Close()
	requests := make(chan []byte, 1)
	go func() {
		conn, err := listener.Accept()
		if err != nil {
			return
		}
		defer conn.Close()
		request := make([]byte, 12)
		if _, err = io.ReadFull(conn, request); err != nil {
			return
		}
		requests <- request
		response := []byte{request[0], request[1], 0, 0, 0, 7, request[6], 3, 4, 0x42, 0x28, 0, 0}
		_, _ = conn.Write(response)
	}()
	host, portString, _ := net.SplitHostPort(listener.Addr().String())
	port, _ := strconv.Atoi(portString)
	sample, err := Read(context.Background(), Config{Host: host, Port: port, Timeout: time.Second}, Point{Unit: 1, Area: "holding", Address: 100, Type: "float32", Order: "ABCD"})
	if err != nil {
		t.Fatal(err)
	}
	if sample.Value != float32(42) {
		t.Fatalf("value = %v", sample.Value)
	}
	q := <-requests
	if q[7] != 3 || binary.BigEndian.Uint16(q[8:10]) != 100 || binary.BigEndian.Uint16(q[10:12]) != 2 {
		t.Fatalf("unexpected request %x", q)
	}
}
func TestDecodeOrdersAndValidation(t *testing.T) {
	for _, tc := range []struct {
		regs  []uint16
		order string
	}{{[]uint16{0x4228, 0}, "ABCD"}, {[]uint16{0x2842, 0}, "BADC"}, {[]uint16{0, 0x4228}, "CDAB"}, {[]uint16{0, 0x2842}, "DCBA"}} {
		v, e := decode(tc.regs, "float32", tc.order)
		if e != nil || v != float32(42) {
			t.Fatalf("%s = %v %v", tc.order, v, e)
		}
	}
	if err := validate(Point{Unit: 1, Area: "holding", Address: 65535, Type: "float32", Order: "ABCD"}); err == nil {
		t.Fatal("out-of-range point accepted")
	}
	if err := validate(Point{Unit: 1, Area: "coil", Type: "float32"}); err == nil {
		t.Fatal("invalid bit type accepted")
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	_, err := Read(ctx, Config{}, Point{})
	if err != context.Canceled {
		t.Fatalf("cancellation = %v", err)
	}
}
