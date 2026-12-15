// Package modbus provides read-only Modbus access. It exposes no write operations.
package modbus

import (
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"log"
	"math"
	"net"
	"net/url"
	"strconv"
	"time"

	mb "github.com/simonvetter/modbus"
)

// Point uses zero-based Modbus addresses. Type is bool, int16, uint16, int32,
// uint32, float32, int64, or float64. Order is AB/BA for 16-bit and
// ABCD/BADC/CDAB/DCBA for 32-bit; 64-bit values currently require ABCD.
type Point struct {
	Unit    uint8  `json:"unit"`
	Area    string `json:"area"`
	Address uint16 `json:"address"`
	Type    string `json:"type"`
	Order   string `json:"order"`
}
type Config struct {
	Host    string        `json:"host"`
	Port    int           `json:"port"`
	Timeout time.Duration `json:"-"`
}
type Sample struct {
	Value      any
	Received   time.Time
	SourceTime time.Time
	RawQuality string
	// Quality optionally carries a driver-decoded status quality (currently OPC
	// UA). Empty means the caller's normal conversion rules apply.
	Quality string
}

// RegistersForType reports how many 16-bit registers one value occupies.
func RegistersForType(typ string) uint16 {
	switch typ {
	case "int16", "uint16":
		return 1
	case "int32", "uint32", "float32":
		return 2
	case "int64", "float64":
		return 4
	}
	return 0
}

// DecodeValue decodes one point from the front of a register block. It is the
// batch counterpart of the per-point decode used by Read.
func DecodeValue(regs []uint16, p Point) (any, error) {
	n := RegistersForType(p.Type)
	if n == 0 || len(regs) < int(n) {
		return nil, errors.New("register block too short")
	}
	return decode(regs[:n], p.Type, p.Order)
}

func validateBlock(unit uint8, area string, address, count uint16) error {
	if unit == 0 || unit > 247 {
		return errors.New("unit must be 1..247")
	}
	if area != "holding" && area != "input" {
		return errors.New("block reads require a register area")
	}
	if count < 1 || count > 120 {
		return errors.New("block size must be 1..120 registers")
	}
	if int(address)+int(count) > 65536 {
		return errors.New("block exceeds register range")
	}
	return nil
}

func openTCPClient(ctx context.Context, cfg Config) (*mb.ModbusClient, error) {
	if cfg.Host == "" || cfg.Port < 1 || cfg.Port > 65535 {
		return nil, errors.New("invalid host or port")
	}
	if cfg.Timeout <= 0 || cfg.Timeout > 30*time.Second {
		return nil, errors.New("timeout must be between 0 and 30 seconds")
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if deadline, ok := ctx.Deadline(); ok {
		left := time.Until(deadline)
		if left <= 0 {
			return nil, context.DeadlineExceeded
		}
		if left < cfg.Timeout {
			cfg.Timeout = left
		}
	}
	u := url.URL{Scheme: "tcp", Host: net.JoinHostPort(cfg.Host, strconv.Itoa(cfg.Port))}
	client, err := mb.NewClient(&mb.ClientConfiguration{URL: u.String(), Timeout: cfg.Timeout, Logger: log.New(io.Discard, "", 0)})
	if err != nil {
		return nil, err
	}
	if err = client.Open(); err != nil {
		return nil, err
	}
	return client, nil
}

// TCPEvidence is about the configured Modbus TCP endpoint, not the value
// or the reachability of a downstream unit behind a gateway.
type TCPEvidence uint8

const (
	TCPUnobserved TCPEvidence = iota
	TCPUnavailable
	TCPResponded
)

// tcpEvidence must receive the raw SDK exchange error, never point validation,
// value decoding, or conversion errors. Cancellation is not a link failure.
func tcpEvidence(ctx context.Context, err error) TCPEvidence {
	if ctx.Err() != nil {
		return TCPUnobserved
	}
	if err == nil {
		return TCPResponded
	}
	for _, reply := range []error{mb.ErrIllegalFunction, mb.ErrIllegalDataAddress, mb.ErrIllegalDataValue,
		mb.ErrServerDeviceFailure, mb.ErrAcknowledge, mb.ErrServerDeviceBusy, mb.ErrMemoryParityError,
		mb.ErrGWPathUnavailable, mb.ErrGWTargetFailedToRespond} {
		if errors.Is(err, reply) {
			return TCPResponded
		}
	}
	var netErr net.Error
	if errors.As(err, &netErr) || errors.Is(err, io.EOF) || errors.Is(err, io.ErrUnexpectedEOF) ||
		errors.Is(err, net.ErrClosed) || errors.Is(err, mb.ErrRequestTimedOut) {
		return TCPUnavailable
	}
	// A response with a mismatched unit, transaction or protocol ID is not
	// evidence about the configured endpoint. Leave the prior state alone.
	return TCPUnobserved
}

// IsTCPRequestTimeout reports an expired SDK exchange, distinct from a
// rejected address, unit exception, or failure to open the connection.
func IsTCPRequestTimeout(err error) bool {
	return errors.Is(err, mb.ErrRequestTimedOut)
}

// ReadBlock reads one contiguous register block with a single read request.
func ReadBlock(ctx context.Context, cfg Config, unit uint8, area string, address, count uint16) ([]uint16, error) {
	regs, _, err := ReadTCPBlockWithEvidence(ctx, cfg, unit, area, address, count)
	return regs, err
}

func ReadTCPBlockWithEvidence(ctx context.Context, cfg Config, unit uint8, area string, address, count uint16) ([]uint16, TCPEvidence, error) {
	if err := validateBlock(unit, area, address, count); err != nil {
		return nil, TCPUnobserved, err
	}
	client, err := openTCPClient(ctx, cfg)
	if err != nil {
		return nil, tcpEvidence(ctx, err), err
	}
	defer client.Close()
	if err = client.SetUnitId(unit); err != nil {
		return nil, TCPUnobserved, err
	}
	regType := mb.HOLDING_REGISTER
	if area == "input" {
		regType = mb.INPUT_REGISTER
	}
	regs, err := client.ReadRegisters(address, count, regType)
	if ctx.Err() != nil {
		return nil, TCPUnobserved, ctx.Err()
	}
	return regs, tcpEvidence(ctx, err), err
}

// Read creates one isolated connection, reads a single value and closes it.
// The SDK has no context API. In-flight requests are bounded by Timeout.
func Read(ctx context.Context, cfg Config, p Point) (Sample, error) {
	sample, _, err := ReadTCPWithEvidence(ctx, cfg, p)
	return sample, err
}

func ReadTCPWithEvidence(ctx context.Context, cfg Config, p Point) (Sample, TCPEvidence, error) {
	if err := ctx.Err(); err != nil {
		return Sample{}, TCPUnobserved, err
	}
	if err := validate(p); err != nil {
		return Sample{}, TCPUnobserved, err
	}
	client, err := openTCPClient(ctx, cfg)
	if err != nil {
		return Sample{}, tcpEvidence(ctx, err), err
	}
	defer client.Close()
	return readOpenedEvidence(ctx, client, p)
}

// ProbeTCP checks that the configured host and port accept a TCP connection.
// It never sends a Modbus frame, so no register is read and nothing is written;
// protocol-level verification still requires real points.
func ProbeTCP(ctx context.Context, cfg Config) error {
	if cfg.Host == "" || cfg.Port < 1 || cfg.Port > 65535 {
		return errors.New("invalid host or port")
	}
	if cfg.Timeout <= 0 || cfg.Timeout > 30*time.Second {
		return errors.New("timeout must be between 0 and 30 seconds")
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	dialer := net.Dialer{Timeout: cfg.Timeout}
	conn, err := dialer.DialContext(ctx, "tcp", net.JoinHostPort(cfg.Host, strconv.Itoa(cfg.Port)))
	if err != nil {
		return err
	}
	return conn.Close()
}

type readClient interface {
	SetUnitId(uint8) error
	ReadCoil(uint16) (bool, error)
	ReadDiscreteInput(uint16) (bool, error)
	ReadRegisters(uint16, uint16, mb.RegType) ([]uint16, error)
}

func readOpened(ctx context.Context, client readClient, p Point) (Sample, error) {
	sample, _, err := readOpenedEvidence(ctx, client, p)
	return sample, err
}

func readOpenedEvidence(ctx context.Context, client readClient, p Point) (Sample, TCPEvidence, error) {
	if err := ctx.Err(); err != nil {
		return Sample{}, TCPUnobserved, err
	}
	if err := client.SetUnitId(p.Unit); err != nil {
		return Sample{}, TCPUnobserved, err
	}
	var value any
	var exchange, decodeErr error
	switch p.Area {
	case "coil":
		value, exchange = client.ReadCoil(p.Address)
	case "discrete":
		value, exchange = client.ReadDiscreteInput(p.Address)
	default:
		area := mb.HOLDING_REGISTER
		if p.Area == "input" {
			area = mb.INPUT_REGISTER
		}
		count := RegistersForType(p.Type)
		var regs []uint16
		regs, exchange = client.ReadRegisters(p.Address, count, area)
		if exchange == nil {
			value, decodeErr = decode(regs, p.Type, p.Order)
		}
	}
	if ctx.Err() != nil {
		return Sample{}, TCPUnobserved, ctx.Err()
	}
	evidence := tcpEvidence(ctx, exchange)
	if exchange != nil {
		return Sample{}, evidence, exchange
	}
	if decodeErr != nil {
		return Sample{}, evidence, decodeErr
	}
	return Sample{Value: value, Received: time.Now().UTC()}, evidence, nil
}
func validate(p Point) error {
	if p.Unit == 0 || p.Unit > 247 {
		return errors.New("unit must be 1..247")
	}
	if p.Area == "coil" || p.Area == "discrete" {
		if p.Type != "bool" {
			return errors.New("bit areas require bool")
		}
		return nil
	}
	if p.Area != "holding" && p.Area != "input" {
		return errors.New("unsupported register area")
	}
	var n uint32
	switch p.Type {
	case "int16", "uint16":
		n = 1
		if p.Order != "AB" && p.Order != "BA" {
			return errors.New("16-bit order must be AB or BA")
		}
	case "int32", "uint32", "float32":
		n = 2
		switch p.Order {
		case "ABCD", "BADC", "CDAB", "DCBA":
		default:
			return errors.New("invalid 32-bit order")
		}
	case "int64", "float64":
		n = 4
		if p.Order != "ABCD" {
			return errors.New("64-bit order must be ABCD")
		}
	default:
		return errors.New("unsupported type")
	}
	if uint32(p.Address)+n > 65536 {
		return errors.New("address exceeds register range")
	}
	return nil
}

// ValidatePoint checks a point configuration without contacting the device.
func ValidatePoint(p Point) error { return validate(p) }
func decode(regs []uint16, typ, order string) (any, error) {
	b := make([]byte, len(regs)*2)
	for i, r := range regs {
		binary.BigEndian.PutUint16(b[i*2:], r)
	}
	if order == "BA" || order == "BADC" || order == "DCBA" {
		for i := 0; i < len(b); i += 2 {
			b[i], b[i+1] = b[i+1], b[i]
		}
	}
	if order == "CDAB" || order == "DCBA" {
		b[0], b[1], b[2], b[3] = b[2], b[3], b[0], b[1]
	}
	switch typ {
	case "int16":
		return int32(int16(binary.BigEndian.Uint16(b))), nil
	case "uint16":
		return int32(binary.BigEndian.Uint16(b)), nil
	case "int32":
		return int32(binary.BigEndian.Uint32(b)), nil
	case "uint32":
		return strconv.FormatUint(uint64(binary.BigEndian.Uint32(b)), 10), nil
	case "float32":
		v := math.Float32frombits(binary.BigEndian.Uint32(b))
		if math.IsNaN(float64(v)) || math.IsInf(float64(v), 0) {
			return nil, errors.New("non-finite float")
		}
		return v, nil
	case "int64":
		return strconv.FormatInt(int64(binary.BigEndian.Uint64(b)), 10), nil
	case "float64":
		v := math.Float64frombits(binary.BigEndian.Uint64(b))
		if math.IsNaN(v) || math.IsInf(v, 0) {
			return nil, errors.New("non-finite float")
		}
		return v, nil
	}
	return nil, fmt.Errorf("unsupported type %s", typ)
}
