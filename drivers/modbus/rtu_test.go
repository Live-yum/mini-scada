package modbus

import (
	"context"
	"encoding/binary"
	"errors"
	"io"
	"net"
	"runtime"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	mb "github.com/simonvetter/modbus"
)

func crc16(data []byte) uint16 {
	crc := uint16(0xffff)
	for _, v := range data {
		crc ^= uint16(v)
		for i := 0; i < 8; i++ {
			if crc&1 != 0 {
				crc = crc>>1 ^ 0xa001
			} else {
				crc >>= 1
			}
		}
	}
	return crc
}

// This uses a local TCP transport only as an isolated RTU frame simulator;
// it does not claim to test a physical serial device or platform driver.
func TestRTUReadFramesWithIsolatedSimulator(t *testing.T) {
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
		if req[0] != 7 || req[1] != 3 || binary.BigEndian.Uint16(req[2:4]) != 10 || binary.BigEndian.Uint16(req[4:6]) != 2 || binary.LittleEndian.Uint16(req[6:]) != crc16(req[:6]) {
			result <- errors.New("wrong RTU read frame")
			return
		}
		res := []byte{7, 3, 4, 0x42, 0x28, 0, 0, 0, 0}
		binary.LittleEndian.PutUint16(res[7:], crc16(res[:7]))
		_, e = conn.Write(res)
		result <- e
	}()
	c := RTUConfig{Port: "COM123", BaudRate: 19200, DataBits: 8, Parity: "even", StopBits: 1, TimeoutMS: 1000}
	p := Point{Unit: 7, Area: "holding", Address: 10, Type: "float32", Order: "ABCD"}
	factory := func(cfg *mb.ClientConfiguration) (rtuClient, error) {
		copyCfg := *cfg
		copyCfg.URL = "rtuovertcp://" + l.Addr().String()
		return mb.NewClient(&copyCfg)
	}
	sample, e := readRTU(context.Background(), c, p, factory)
	if e != nil {
		t.Fatal(e)
	}
	if sample.Value != float32(42) {
		t.Fatalf("value %v", sample.Value)
	}
	if e = <-result; e != nil {
		t.Fatal(e)
	}
}

func TestSerialLockCancellationAndCleanup(t *testing.T) {
	release, e := acquireSerial(context.Background(), "test-port")
	if e != nil {
		t.Fatal(e)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, e = acquireSerial(ctx, "test-port"); !errors.Is(e, context.Canceled) {
		t.Fatalf("cancellation: %v", e)
	}
	ctx, cancel = context.WithTimeout(context.Background(), 20*time.Millisecond)
	defer cancel()
	if _, e = acquireSerial(ctx, "test-port"); !errors.Is(e, context.DeadlineExceeded) {
		t.Fatalf("timeout: %v", e)
	}
	release()
	portRegistry.Lock()
	_, found := portRegistry.entries["test-port"]
	portRegistry.Unlock()
	if found {
		t.Fatal("port lock entry was not released")
	}
}

type fakeRTU struct {
	active  *atomic.Int32
	maximum *atomic.Int32
	conf    *mb.ClientConfiguration
}

func (f *fakeRTU) Open() error {
	n := f.active.Add(1)
	for {
		old := f.maximum.Load()
		if n <= old || f.maximum.CompareAndSwap(old, n) {
			break
		}
	}
	return nil
}
func (f *fakeRTU) Close() error { f.active.Add(-1); return nil }
func (f *fakeRTU) SetUnitId(id uint8) error {
	if id != 7 {
		return errors.New("wrong station")
	}
	return nil
}
func (f *fakeRTU) ReadCoil(uint16) (bool, error)          { return false, errors.New("wrong read") }
func (f *fakeRTU) ReadDiscreteInput(uint16) (bool, error) { return false, errors.New("wrong read") }
func (f *fakeRTU) ReadRegisters(addr, count uint16, typ mb.RegType) ([]uint16, error) {
	if addr != 10 || count != 2 || typ != mb.HOLDING_REGISTER {
		return nil, errors.New("wrong request")
	}
	time.Sleep(5 * time.Millisecond)
	return []uint16{0x4228, 0}, nil
}

func TestRTUConcurrentConnectionsUseOnePort(t *testing.T) {
	// The injected client never opens a device; COM names let this run without
	// a physical serial port on Windows. Unix canonicalization needs a real tty.
	if runtime.GOOS != "windows" {
		t.Skip("Windows COM-name normalization test")
	}
	c := RTUConfig{Port: "COM123", BaudRate: 19200, DataBits: 8, Parity: "even", StopBits: 1, TimeoutMS: 1000}
	p := Point{Unit: 7, Area: "holding", Address: 10, Type: "float32", Order: "ABCD"}
	var active, maximum atomic.Int32
	factory := func(cfg *mb.ClientConfiguration) (rtuClient, error) {
		if cfg.URL != `rtu://\\.\COM123` || cfg.Speed != 19200 || cfg.Parity != mb.PARITY_EVEN || cfg.StopBits != 1 {
			return nil, errors.New("bad serial configuration")
		}
		return &fakeRTU{active: &active, maximum: &maximum, conf: cfg}, nil
	}
	var wg sync.WaitGroup
	errs := make(chan error, 8)
	for i := 0; i < 8; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			cfg := c
			if i%2 == 1 {
				cfg.Port = `\\.\com123`
			}
			sample, e := readRTU(context.Background(), cfg, p, factory)
			if e == nil && sample.Value != float32(42) {
				e = errors.New("wrong value")
			}
			errs <- e
		}(i)
	}
	wg.Wait()
	close(errs)
	for e := range errs {
		if e != nil {
			t.Fatal(e)
		}
	}
	if n := maximum.Load(); n != 1 {
		t.Fatalf("same serial port had %d parallel readers", n)
	}
}

func TestRTUValidation(t *testing.T) {
	c := RTUConfig{Port: "COM1", BaudRate: 9600, DataBits: 8, Parity: "none", StopBits: 1, TimeoutMS: 1000}
	if runtime.GOOS != "windows" {
		c.Port = "/dev/ttyS0"
	}
	if e := ValidateRTUConfig(c); e != nil {
		t.Fatal(e)
	}
	for _, bad := range []RTUConfig{{Port: c.Port, BaudRate: 0, DataBits: 8, Parity: "none", StopBits: 1, TimeoutMS: 1000}, {Port: c.Port, BaudRate: 9600, DataBits: 9, Parity: "none", StopBits: 1, TimeoutMS: 1000}, {Port: c.Port, BaudRate: 9600, DataBits: 8, Parity: "mark", StopBits: 1, TimeoutMS: 1000}, {Port: c.Port, BaudRate: 9600, DataBits: 8, Parity: "none", StopBits: 1, TimeoutMS: 0}} {
		if e := ValidateRTUConfig(bad); e == nil {
			t.Fatalf("accepted %+v", bad)
		}
	}
}
