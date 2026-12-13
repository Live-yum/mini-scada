package modbus

import (
	"context"
	"encoding/binary"
	"errors"
	"io"
	"net"
	"runtime"
	"testing"
	"time"

	mb "github.com/simonvetter/modbus"
)

// TestRTUBlockFrameReadOnly uses a loopback RTU-over-TCP frame simulator to
// prove block reads emit one read-registers frame with the requested unit,
// address and count. It does not substitute for physical serial validation.
func TestRTUBlockFrameReadOnly(t *testing.T) {
	if runtime.GOOS != "windows" {
		t.Skip("Windows COM-name normalization test")
	}
	l, e := net.Listen("tcp", "127.0.0.1:0")
	if e != nil {
		t.Fatal(e)
	}
	defer l.Close()
	result := make(chan error, 1)
	go func() {
		conn, e := l.Accept()
		if e != nil {
			result <- e
			return
		}
		defer conn.Close()
		_ = conn.SetDeadline(time.Now().Add(3 * time.Second))
		req := make([]byte, 8)
		if _, e = io.ReadFull(conn, req); e != nil {
			result <- e
			return
		}
		if req[0] != 7 || req[1] != 3 || binary.BigEndian.Uint16(req[2:4]) != 10 || binary.BigEndian.Uint16(req[4:6]) != 4 || binary.LittleEndian.Uint16(req[6:]) != crc16(req[:6]) {
			result <- errors.New("wrong RTU block frame")
			return
		}
		res := []byte{7, 3, 8, 0, 1, 0, 2, 0, 3, 0, 4, 0, 0}
		binary.LittleEndian.PutUint16(res[11:], crc16(res[:11]))
		_, e = conn.Write(res)
		result <- e
	}()
	c := RTUConfig{Port: "COM123", BaudRate: 19200, DataBits: 8, Parity: "even", StopBits: 1, TimeoutMS: 1000}
	factory := func(cfg *mb.ClientConfiguration) (rtuClient, error) {
		copyCfg := *cfg
		copyCfg.URL = "rtuovertcp://" + l.Addr().String()
		return mb.NewClient(&copyCfg)
	}
	regs, e := readRTUBlockWithFactory(context.Background(), c, 7, "holding", 10, 4, factory)
	if e != nil {
		t.Fatal(e)
	}
	if len(regs) != 4 || regs[0] != 1 || regs[3] != 4 {
		t.Fatalf("registers = %v", regs)
	}
	if e = <-result; e != nil {
		t.Fatal(e)
	}
}
