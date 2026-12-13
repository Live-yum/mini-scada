package modbus

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"time"

	mb "github.com/simonvetter/modbus"
)

// RTUConfig describes a local serial port. Credentials and control commands
// are intentionally absent. Port paths are canonicalized before locking.
type RTUConfig struct {
	Port         string `json:"serialPort"`
	BaudRate     int    `json:"baudRate"`
	DataBits     int    `json:"dataBits"`
	Parity       string `json:"parity"`
	StopBits     int    `json:"stopBits"`
	TimeoutMS    int    `json:"timeoutMs"`
	FrameDelayMS int    `json:"frameDelayMs"`
}

var windowsPort = regexp.MustCompile(`^COM([1-9][0-9]{0,4})$`)
var unixDevice = regexp.MustCompile(`^/dev/(tty[^/]+|pts/[0-9]+)$`)

func serialName(port string) (key, device string, err error) {
	if runtime.GOOS == "windows" {
		value := strings.ToUpper(strings.TrimSpace(port))
		value = strings.TrimPrefix(value, `\\.\`)
		match := windowsPort.FindStringSubmatch(value)
		if match == nil {
			return "", "", errors.New("invalid Windows serial port")
		}
		n, _ := strconv.Atoi(match[1])
		if n > 65535 {
			return "", "", errors.New("invalid Windows serial port")
		}
		return value, `\\.\` + value, nil
	}
	if !filepath.IsAbs(port) || strings.ContainsRune(port, 0) {
		return "", "", errors.New("serial port must be an absolute device path")
	}
	resolved, e := filepath.EvalSymlinks(port)
	if e != nil {
		return "", "", fmt.Errorf("resolve serial device: %w", e)
	}
	resolved = filepath.Clean(resolved)
	if !unixDevice.MatchString(filepath.ToSlash(resolved)) {
		return "", "", errors.New("serial path is not an allowed tty device")
	}
	info, e := os.Stat(resolved)
	if e != nil {
		return "", "", fmt.Errorf("inspect serial device: %w", e)
	}
	if info.Mode()&os.ModeDevice == 0 || info.Mode()&os.ModeCharDevice == 0 {
		return "", "", errors.New("serial path is not a character device")
	}
	return resolved, resolved, nil
}

// ValidateRTUConfig validates configuration without opening the port.
func ValidateRTUConfig(c RTUConfig) error {
	if strings.TrimSpace(c.Port) == "" || len(c.Port) > 512 {
		return errors.New("serial port is required")
	}
	if c.BaudRate < 1200 || c.BaudRate > 4000000 {
		return errors.New("baudRate must be 1200..4000000")
	}
	if c.DataBits != 7 && c.DataBits != 8 {
		return errors.New("dataBits must be 7 or 8")
	}
	if c.Parity != "none" && c.Parity != "even" && c.Parity != "odd" {
		return errors.New("parity must be none, even or odd")
	}
	if c.StopBits != 1 && c.StopBits != 2 {
		return errors.New("stopBits must be 1 or 2")
	}
	if c.TimeoutMS < 1 || c.TimeoutMS > 30000 || c.FrameDelayMS < 0 || c.FrameDelayMS > 10000 {
		return errors.New("timeout or frame delay out of range")
	}
	if runtime.GOOS == "windows" {
		_, _, e := serialName(c.Port)
		return e
	}
	if !filepath.IsAbs(c.Port) || !strings.HasPrefix(filepath.ToSlash(filepath.Clean(c.Port)), "/dev/") || strings.ContainsRune(c.Port, 0) {
		return errors.New("serial port must be inside /dev")
	}
	return nil
}

type portEntry struct {
	token chan struct{}
	refs  int
}

var portRegistry = struct {
	sync.Mutex
	entries map[string]*portEntry
}{entries: make(map[string]*portEntry)}

// acquireSerial serializes every access to the same physical port within the
// application process, including old/new worker generations and connections.
func acquireSerial(ctx context.Context, key string) (func(), error) {
	if e := ctx.Err(); e != nil {
		return nil, e
	}
	portRegistry.Lock()
	entry := portRegistry.entries[key]
	if entry == nil {
		entry = &portEntry{token: make(chan struct{}, 1)}
		entry.token <- struct{}{}
		portRegistry.entries[key] = entry
	}
	entry.refs++
	portRegistry.Unlock()
	unref := func() {
		portRegistry.Lock()
		entry.refs--
		if entry.refs == 0 {
			delete(portRegistry.entries, key)
		}
		portRegistry.Unlock()
	}
	select {
	case <-ctx.Done():
		unref()
		return nil, ctx.Err()
	case <-entry.token:
	}
	if e := ctx.Err(); e != nil {
		entry.token <- struct{}{}
		unref()
		return nil, e
	}
	return func() { entry.token <- struct{}{}; unref() }, nil
}

type rtuClient interface {
	readClient
	Open() error
	Close() error
}
type rtuFactory func(*mb.ClientConfiguration) (rtuClient, error)

// ProbeRTU validates the configuration and opens then closes the serial port
// under the same process-wide lock used by reads. It sends no frame, so the
// device is neither read nor written.
func ProbeRTU(ctx context.Context, c RTUConfig) error {
	if e := ValidateRTUConfig(c); e != nil {
		return e
	}
	if e := ctx.Err(); e != nil {
		return e
	}
	key, device, e := serialName(c.Port)
	if e != nil {
		return e
	}
	release, e := acquireSerial(ctx, key)
	if e != nil {
		return e
	}
	defer release()
	timeout := time.Duration(c.TimeoutMS) * time.Millisecond
	if deadline, ok := ctx.Deadline(); ok {
		if left := time.Until(deadline); left > 0 && left < timeout {
			timeout = left
		}
	}
	parity := mb.PARITY_NONE
	if c.Parity == "even" {
		parity = mb.PARITY_EVEN
	} else if c.Parity == "odd" {
		parity = mb.PARITY_ODD
	}
	client, e := mb.NewClient(&mb.ClientConfiguration{URL: "rtu://" + device, Speed: uint(c.BaudRate), DataBits: uint(c.DataBits), Parity: parity, StopBits: uint(c.StopBits), Timeout: timeout, Logger: log.New(io.Discard, "", 0)})
	if e != nil {
		return e
	}
	if e = client.Open(); e != nil {
		return e
	}
	return client.Close()
}

// ReadRTU opens and closes the configured port for one read. SDK operations
// are timeout-bounded, but cancellation cannot interrupt a driver call already
// in progress; operating-system serial behavior must be validated on site.
func ReadRTU(ctx context.Context, c RTUConfig, p Point) (Sample, error) {
	return readRTU(ctx, c, p, func(cfg *mb.ClientConfiguration) (rtuClient, error) { return mb.NewClient(cfg) })
}
func readRTU(ctx context.Context, c RTUConfig, p Point, factory rtuFactory) (Sample, error) {
	if e := ValidateRTUConfig(c); e != nil {
		return Sample{}, e
	}
	if e := ValidatePoint(p); e != nil {
		return Sample{}, e
	}
	client, closeFn, e := openRTUWithFactory(ctx, c, factory)
	if e != nil {
		return Sample{}, e
	}
	defer closeFn()
	return readOpened(ctx, client, p)
}

// ReadRTUBlock reads one contiguous register block with a single RTU frame. It
// only uses the read-registers function code and shares the process-wide serial
// lock with ReadRTU.
func ReadRTUBlock(ctx context.Context, c RTUConfig, unit uint8, area string, address, count uint16) ([]uint16, error) {
	return readRTUBlockWithFactory(ctx, c, unit, area, address, count, func(cfg *mb.ClientConfiguration) (rtuClient, error) { return mb.NewClient(cfg) })
}

func readRTUBlockWithFactory(ctx context.Context, c RTUConfig, unit uint8, area string, address, count uint16, factory rtuFactory) ([]uint16, error) {
	if e := ValidateRTUConfig(c); e != nil {
		return nil, e
	}
	if e := validateBlock(unit, area, address, count); e != nil {
		return nil, e
	}
	client, closeFn, e := openRTUWithFactory(ctx, c, factory)
	if e != nil {
		return nil, e
	}
	defer closeFn()
	if e = client.SetUnitId(unit); e != nil {
		return nil, e
	}
	regType := mb.HOLDING_REGISTER
	if area == "input" {
		regType = mb.INPUT_REGISTER
	}
	regs, e := client.ReadRegisters(address, count, regType)
	if ctx.Err() != nil {
		return nil, ctx.Err()
	}
	return regs, e
}

// openRTUWithFactory validates and opens the serial port under the process-wide
// lock. The returned close function keeps the protocol's 3.5-character silence
// before releasing the port, so two connections cannot overlap frames.
func openRTUWithFactory(ctx context.Context, c RTUConfig, factory rtuFactory) (rtuClient, func(), error) {
	if e := ValidateRTUConfig(c); e != nil {
		return nil, nil, e
	}
	if e := ctx.Err(); e != nil {
		return nil, nil, e
	}
	key, device, e := serialName(c.Port)
	if e != nil {
		return nil, nil, e
	}
	release, e := acquireSerial(ctx, key)
	if e != nil {
		return nil, nil, e
	}
	quiet := time.Duration((int64(time.Second) * int64(11) * 35) / (int64(c.BaudRate) * 10))
	if quiet < 1750*time.Microsecond {
		quiet = 1750 * time.Microsecond
	}
	if d := time.Duration(c.FrameDelayMS) * time.Millisecond; d > quiet {
		quiet = d
	}
	releasePort := func() { time.Sleep(quiet); release() }
	timeout := time.Duration(c.TimeoutMS) * time.Millisecond
	if deadline, ok := ctx.Deadline(); ok {
		left := time.Until(deadline)
		if left <= 0 {
			releasePort()
			return nil, nil, context.DeadlineExceeded
		}
		if left < timeout {
			timeout = left
		}
	}
	parity := mb.PARITY_NONE
	if c.Parity == "even" {
		parity = mb.PARITY_EVEN
	} else if c.Parity == "odd" {
		parity = mb.PARITY_ODD
	}
	client, e := factory(&mb.ClientConfiguration{URL: "rtu://" + device, Speed: uint(c.BaudRate), DataBits: uint(c.DataBits), Parity: parity, StopBits: uint(c.StopBits), Timeout: timeout, Logger: log.New(io.Discard, "", 0)})
	if e != nil {
		releasePort()
		return nil, nil, e
	}
	if e = client.Open(); e != nil {
		_ = client.Close()
		releasePort()
		return nil, nil, e
	}
	return client, func() {
		_ = client.Close()
		releasePort()
	}, nil
}
