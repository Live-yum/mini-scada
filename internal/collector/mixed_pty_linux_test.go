//go:build linux

package collector

import (
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"os"
	"testing"
	"time"

	"golang.org/x/sys/unix"
)

func init() { configureMixedPTY = mixedPTY }

// No caller-supplied path. The master/slave pair is allocated for this test
// and the only emulator behind it is this in-process, read-only value source.
func mixedPTY(t *testing.T, c *mixedLink, n int) {
	t.Helper()
	master, err := os.OpenFile("/dev/ptmx", os.O_RDWR|unix.O_NOCTTY|unix.O_NONBLOCK, 0)
	if err != nil {
		t.Fatal(err)
	}
	var slave *os.File
	var done chan error
	t.Cleanup(func() {
		if slave != nil {
			_ = slave.Close()
		}
		_ = master.Close()
		if done == nil {
			return
		}
		select {
		case err := <-done:
			if err != nil && !errors.Is(err, os.ErrClosed) && !errors.Is(err, unix.EIO) {
				t.Errorf("PTY simulator: %v", err)
			}
		case <-time.After(2 * time.Second):
			t.Error("PTY simulator did not close")
		}
		if c.requests.Load() == 0 {
			t.Error("no valid virtual serial reads")
		}
	})
	if err = unix.IoctlSetPointerInt(int(master.Fd()), unix.TIOCSPTLCK, 0); err != nil {
		t.Fatal(err)
	}
	number, err := unix.IoctlGetInt(int(master.Fd()), unix.TIOCGPTN)
	if err != nil || number < 0 {
		t.Fatalf("allocate pseudo-terminal: %v", err)
	}
	name := fmt.Sprintf("/dev/pts/%d", number)
	// Keep the PTY alive between the driver's block-scoped opens, including
	// manager shutdown. Never write to or configure any existing serial device.
	slave, err = os.OpenFile(name, os.O_RDWR|unix.O_NOCTTY|unix.O_NOFOLLOW, 0)
	if err != nil {
		t.Fatal(err)
	}
	c.protocol = "modbus_rtu"
	c.options = fmt.Sprintf(`{"serialPort":%q,"baudRate":115200,"dataBits":8,"parity":"none","stopBits":1,"timeoutMs":300,"frameDelayMs":0}`, name)
	c.source = func(i int) string {
		return fmt.Sprintf(`{"unit":7,"area":"holding","address":%d,"type":"uint16","order":"AB"}`, i)
	}
	done = make(chan error, 1)
	go func() { done <- serveMixedPTY(master, c, n) }()
}

func mixedCRC(frame []byte) uint16 {
	crc := uint16(0xffff)
	for _, v := range frame {
		crc ^= uint16(v)
		for bit := 0; bit < 8; bit++ {
			low := crc & 1
			crc >>= 1
			if low != 0 {
				crc ^= 0xa001
			}
		}
	}
	return crc
}

func serveMixedPTY(master *os.File, c *mixedLink, n int) error {
	var request [8]byte
	var response [255]byte
	for {
		if _, err := io.ReadFull(master, request[:]); err != nil {
			return err
		}
		address := int(binary.BigEndian.Uint16(request[2:4]))
		count := int(binary.BigEndian.Uint16(request[4:6]))
		if request[0] != 7 || request[1] != 3 || count < 1 || count > 125 || address+count > n || binary.LittleEndian.Uint16(request[6:]) != mixedCRC(request[:6]) {
			return fmt.Errorf("unexpected read at offset %d (count=%d)", address, count)
		}
		response[0], response[1], response[2] = 7, 3, byte(count*2)
		for i := 0; i < count; i++ {
			binary.BigEndian.PutUint16(response[3+i*2:], uint16(address+i+1))
		}
		end := 3 + count*2
		binary.LittleEndian.PutUint16(response[end:], mixedCRC(response[:end]))
		if _, err := master.Write(response[:end+2]); err != nil {
			return err
		}
		c.requests.Add(1)
	}
}
