package mqtt

import (
	"context"
	"crypto/tls"
	"errors"
	"fmt"
	"io"
	"net"
	"net/url"
	"os"
	"sync"

	paho "github.com/eclipse/paho.mqtt.golang"
	"golang.org/x/net/proxy"
)

// A PUBLISH can contain a 1 MiB payload, a two-byte topic length, a topic of
// at most 1024 bytes (ValidateSource), and a two-byte QoS packet identifier.
// Applying this bound to every inbound MQTT packet also limits Paho's
// allocation for malformed/non-PUBLISH packet types.
const maxRemainingLength = (1 << 20) + 2 + 1024 + 2

var errPacketTooLarge = errors.New("MQTT packet exceeds inbound size limit")
var errMalformedLength = errors.New("malformed MQTT remaining length")

// A cancelled worker must not leave an established or handshaking connection
// alive while Paho finishes its asynchronous connection attempt.
type contextConn struct {
	net.Conn
	done chan struct{}
	once sync.Once
}

func (c *contextConn) Close() error {
	c.once.Do(func() { close(c.done) })
	return c.Conn.Close()
}

func bindConnection(ctx context.Context, conn net.Conn) (net.Conn, error) {
	if err := ctx.Err(); err != nil {
		_ = conn.Close()
		return nil, err
	}
	if ctx.Done() == nil {
		return conn, nil
	}
	bound := &contextConn{Conn: conn, done: make(chan struct{})}
	go func() {
		select {
		case <-ctx.Done():
			_ = bound.Close()
		case <-bound.done:
		}
	}()
	if err := ctx.Err(); err != nil {
		_ = bound.Close()
		return nil, err
	}
	return bound, nil
}

// limitedConn validates a whole fixed header before returning any of its bytes
// to Paho. Once admitted it relays only that packet's remaining bytes, then
// repeats the validation for the next packet. It never buffers packet bodies.
type limitedConn struct {
	net.Conn
	readMu               sync.Mutex
	header               [5]byte
	headerLen, headerPos int
	remaining            int
	terminal             error
}

func (c *limitedConn) Read(p []byte) (int, error) {
	if len(p) == 0 {
		return 0, nil
	}
	c.readMu.Lock()
	defer c.readMu.Unlock()
	if c.terminal != nil {
		return 0, c.terminal
	}
	if c.headerPos < c.headerLen {
		n := copy(p, c.header[c.headerPos:c.headerLen])
		c.headerPos += n
		return n, nil
	}
	if c.remaining > 0 {
		if len(p) > c.remaining {
			p = p[:c.remaining]
		}
		n, e := c.Conn.Read(p)
		c.remaining -= n
		if e != nil {
			c.terminal = e
		}
		return n, e
	}
	if _, e := io.ReadFull(c.Conn, c.header[:1]); e != nil {
		c.terminal = e
		return 0, e
	}
	c.headerLen = 1
	c.headerPos = 0
	remaining, multiplier := 0, 1
	for i := 0; i < 4; i++ {
		if _, e := io.ReadFull(c.Conn, c.header[c.headerLen:c.headerLen+1]); e != nil {
			c.terminal = e
			return 0, e
		}
		b := c.header[c.headerLen]
		c.headerLen++
		remaining += int(b&127) * multiplier
		if remaining > maxRemainingLength {
			c.terminal = errPacketTooLarge
			_ = c.Conn.Close()
			return 0, c.terminal
		}
		if b&128 == 0 {
			if i > 0 && b == 0 {
				c.terminal = errMalformedLength
				_ = c.Conn.Close()
				return 0, c.terminal
			}
			c.remaining = remaining
			n := copy(p, c.header[:c.headerLen])
			c.headerPos = n
			return n, nil
		}
		multiplier *= 128
	}
	c.terminal = errMalformedLength
	_ = c.Conn.Close()
	return 0, c.terminal
}

// safeOpenConnection retains the client's TLS trust and bounded connection
// timeout while interposing the packet limit before Paho's first read.
func safeOpenConnection(parent context.Context) paho.OpenConnectionFunc {
	return func(uri *url.URL, options paho.ClientOptions) (net.Conn, error) {
		if uri == nil || (uri.Scheme != "tcp" && uri.Scheme != "ssl") {
			return nil, errors.New("unsupported MQTT transport")
		}
		if options.ConnectTimeout <= 0 {
			return nil, errors.New("invalid MQTT connection timeout")
		}
		ctx, cancel := context.WithTimeout(parent, options.ConnectTimeout)
		defer cancel()
		dialer := &net.Dialer{Timeout: options.ConnectTimeout}
		var conn net.Conn
		var e error
		if os.Getenv("all_proxy") != "" {
			p := proxy.FromEnvironmentUsing(dialer)
			contextDialer, ok := p.(proxy.ContextDialer)
			if !ok {
				return nil, errors.New("MQTT proxy does not support bounded dialing")
			}
			conn, e = contextDialer.DialContext(ctx, "tcp", uri.Host)
		} else {
			conn, e = dialer.DialContext(ctx, "tcp", uri.Host)
		}
		if e != nil {
			return nil, e
		}
		if uri.Scheme == "ssl" {
			cfg := &tls.Config{MinVersion: tls.VersionTLS12}
			if options.TLSConfig != nil {
				cfg = options.TLSConfig.Clone()
			}
			if cfg.InsecureSkipVerify || (cfg.ServerName != "" && cfg.ServerName != uri.Hostname()) {
				_ = conn.Close()
				return nil, errors.New("MQTT TLS must verify the broker hostname")
			}
			cfg.ServerName = uri.Hostname()
			if cfg.MinVersion < tls.VersionTLS12 {
				cfg.MinVersion = tls.VersionTLS12
			}
			secured := tls.Client(conn, cfg)
			if e = secured.HandshakeContext(ctx); e != nil {
				_ = conn.Close()
				return nil, fmt.Errorf("MQTT TLS handshake: %w", e)
			}
			conn = secured
		}
		return bindConnection(parent, &limitedConn{Conn: conn})
	}
}
