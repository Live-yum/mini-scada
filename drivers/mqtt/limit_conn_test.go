package mqtt

import (
	"bytes"
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"errors"
	"fmt"
	"io"
	"math/big"
	"net"
	"net/url"
	"testing"
	"time"

	paho "github.com/eclipse/paho.mqtt.golang"
	"github.com/eclipse/paho.mqtt.golang/packets"
)

type bufferConn struct {
	*bytes.Reader
	closed    bool
	readBytes int
}

func (c *bufferConn) Read(p []byte) (int, error) {
	n, e := c.Reader.Read(p)
	c.readBytes += n
	return n, e
}
func (c *bufferConn) Write(p []byte) (int, error)      { return len(p), nil }
func (c *bufferConn) Close() error                     { c.closed = true; return nil }
func (c *bufferConn) LocalAddr() net.Addr              { return &net.TCPAddr{} }
func (c *bufferConn) RemoteAddr() net.Addr             { return &net.TCPAddr{} }
func (c *bufferConn) SetDeadline(time.Time) error      { return nil }
func (c *bufferConn) SetReadDeadline(time.Time) error  { return nil }
func (c *bufferConn) SetWriteDeadline(time.Time) error { return nil }

func encodeRemaining(n int) []byte {
	var b []byte
	for {
		digit := byte(n % 128)
		n /= 128
		if n > 0 {
			digit |= 0x80
		}
		b = append(b, digit)
		if n == 0 {
			return b
		}
	}
}

func TestPacketLimitFragmentationAndBoundaries(t *testing.T) {
	// The first PUBLISH has a two-byte remaining-length encoding; PINGRESP is
	// coalesced immediately after its body. A byte-wise reader must receive the
	// exact original stream even when each underlying write is fragmented.
	frame := append([]byte{0x30, 0x80, 0x01}, bytes.Repeat([]byte{0x55}, 128)...)
	frame = append(frame, 0xd0, 0x00)
	client, server := net.Pipe()
	defer client.Close()
	done := make(chan error, 1)
	go func() {
		defer server.Close()
		for _, b := range frame {
			if _, e := server.Write([]byte{b}); e != nil {
				done <- e
				return
			}
		}
		done <- nil
	}()
	limited := &limitedConn{Conn: client}
	var got []byte
	buf := make([]byte, 1)
	for {
		n, e := limited.Read(buf)
		got = append(got, buf[:n]...)
		if errors.Is(e, io.EOF) {
			break
		}
		if e != nil {
			t.Fatal(e)
		}
	}
	if e := <-done; e != nil {
		t.Fatal(e)
	}
	if !bytes.Equal(got, frame) {
		t.Fatal("fragmented stream changed")
	}
	// An exact-bound packet is admitted, even if the body arrives separately.
	body := bytes.Repeat([]byte{0x61}, maxRemainingLength)
	raw := append([]byte{0x30}, encodeRemaining(len(body))...)
	raw = append(raw, body...)
	underlying := &bufferConn{Reader: bytes.NewReader(raw)}
	read, err := io.ReadAll(&limitedConn{Conn: underlying})
	if err != nil || !bytes.Equal(read, raw) {
		t.Fatalf("boundary packet: bytes=%d err=%v", len(read), err)
	}
}

func TestPacketLimitRejectsBeforePahoAllocation(t *testing.T) {
	for _, tc := range []struct {
		name   string
		header []byte
		want   error
	}{
		{"one over limit", append([]byte{0x30}, encodeRemaining(maxRemainingLength+1)...), errPacketTooLarge},
		{"mqtt max", []byte{0x30, 0xff, 0xff, 0xff, 0x7f}, errPacketTooLarge},
		{"four continuation bytes", []byte{0x30, 0x80, 0x80, 0x80, 0x80}, errMalformedLength},
		{"noncanonical length", []byte{0x30, 0x80, 0x00}, errMalformedLength},
	} {
		t.Run(tc.name, func(t *testing.T) {
			underlying := &bufferConn{Reader: bytes.NewReader(append(tc.header, bytes.Repeat([]byte{0xaa}, 32)...))}
			_, err := packets.ReadPacket(&limitedConn{Conn: underlying})
			if !errors.Is(err, tc.want) {
				t.Fatalf("got %v want %v", err, tc.want)
			}
			if !underlying.closed {
				t.Fatal("invalid connection not closed")
			}
			if underlying.readBytes > len(tc.header) {
				t.Fatalf("read body before rejecting header: %d", underlying.readBytes)
			}
		})
	}
}

func TestPacketHeaderNotExposedUntilLengthValidated(t *testing.T) {
	client, server := net.Pipe()
	defer client.Close()
	defer server.Close()
	limited := &limitedConn{Conn: client}
	started := make(chan struct{})
	result := make(chan error, 1)
	go func() { close(started); one := make([]byte, 1); _, e := limited.Read(one); result <- e }()
	<-started
	if _, e := server.Write([]byte{0x30, 0x80}); e != nil {
		t.Fatal(e)
	}
	select {
	case e := <-result:
		t.Fatalf("header exposed before validation: %v", e)
	case <-time.After(50 * time.Millisecond):
	}
	if _, e := server.Write([]byte{0x01}); e != nil {
		t.Fatal(e)
	}
	select {
	case e := <-result:
		if e != nil {
			t.Fatal(e)
		}
	case <-time.After(time.Second):
		t.Fatal("header was not delivered after validation")
	}
}

func certificate(t *testing.T) (tls.Certificate, *x509.CertPool) {
	t.Helper()
	key, e := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if e != nil {
		t.Fatal(e)
	}
	tmpl := &x509.Certificate{SerialNumber: big.NewInt(1), Subject: pkix.Name{CommonName: "localhost"}, NotBefore: time.Now().Add(-time.Hour), NotAfter: time.Now().Add(time.Hour), DNSNames: []string{"localhost"}, IPAddresses: []net.IP{net.ParseIP("127.0.0.1")}, KeyUsage: x509.KeyUsageDigitalSignature, ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth}, BasicConstraintsValid: true, IsCA: true}
	der, e := x509.CreateCertificate(rand.Reader, tmpl, tmpl, &key.PublicKey, key)
	if e != nil {
		t.Fatal(e)
	}
	parsed, e := x509.ParseCertificate(der)
	if e != nil {
		t.Fatal(e)
	}
	pool := x509.NewCertPool()
	pool.AddCert(parsed)
	return tls.Certificate{Certificate: [][]byte{der}, PrivateKey: key}, pool
}
func TestSafeOpenConnectionTLSValidationAndTimeout(t *testing.T) {
	t.Setenv("all_proxy", "")
	t.Setenv("ALL_PROXY", "")
	cert, roots := certificate(t)
	listener, e := tls.Listen("tcp", "127.0.0.1:0", &tls.Config{Certificates: []tls.Certificate{cert}, MinVersion: tls.VersionTLS12})
	if e != nil {
		t.Fatal(e)
	}
	defer listener.Close()
	go func() {
		for {
			c, e := listener.Accept()
			if e != nil {
				return
			}
			go func() {
				defer c.Close()
				_ = c.SetDeadline(time.Now().Add(2 * time.Second))
				_ = c.(*tls.Conn).Handshake()
			}()
		}
	}()
	uri, _ := url.Parse("ssl://" + listener.Addr().String())
	open := safeOpenConnection(context.Background())
	opts := paho.NewClientOptions().SetConnectTimeout(time.Second).SetTLSConfig(&tls.Config{MinVersion: tls.VersionTLS12, RootCAs: roots})
	conn, e := open(uri, *opts)
	if e != nil {
		t.Fatalf("trusted hostname: %v", e)
	}
	_ = conn.Close()
	opts.TLSConfig = opts.TLSConfig.Clone()
	opts.TLSConfig.ServerName = "wrong.invalid"
	if c, e := open(uri, *opts); e == nil {
		_ = c.Close()
		t.Fatal("wrong hostname accepted")
	}
	opts.TLSConfig = &tls.Config{MinVersion: tls.VersionTLS12, RootCAs: x509.NewCertPool()}
	if c, e := open(uri, *opts); e == nil {
		_ = c.Close()
		t.Fatal("untrusted certificate accepted")
	}
	blackhole, e := net.Listen("tcp", "127.0.0.1:0")
	if e != nil {
		t.Fatal(e)
	}
	defer blackhole.Close()
	stop := make(chan struct{})
	defer close(stop)
	go func() {
		c, e := blackhole.Accept()
		if e == nil {
			defer c.Close()
			<-stop
		}
	}()
	stalled, _ := url.Parse("ssl://" + blackhole.Addr().String())
	opts.SetConnectTimeout(120 * time.Millisecond)
	start := time.Now()
	if c, e := open(stalled, *opts); e == nil {
		_ = c.Close()
		t.Fatal("stalled TLS handshake accepted")
	}
	if elapsed := time.Since(start); elapsed > 2*time.Second {
		t.Fatalf("TLS timeout took %s", elapsed)
	}
}

func TestOversizedPacketDisconnectsAndReconnects(t *testing.T) {
	t.Setenv("all_proxy", "")
	t.Setenv("ALL_PROXY", "")
	listener, e := net.Listen("tcp", "127.0.0.1:0")
	if e != nil {
		t.Fatal(e)
	}
	defer listener.Close()
	brokerErr := make(chan error, 1)
	go func() {
		for attempt := 0; attempt < 2; attempt++ {
			conn, e := listener.Accept()
			if e != nil {
				brokerErr <- e
				return
			}
			_ = conn.SetDeadline(time.Now().Add(5 * time.Second))
			p, e := packets.ReadPacket(conn)
			_, isConnect := p.(*packets.ConnectPacket)
			if e != nil || !isConnect {
				conn.Close()
				brokerErr <- fmt.Errorf("CONNECT: %v", e)
				return
			}
			if _, e = conn.Write([]byte{0x20, 2, 0, 0}); e != nil {
				conn.Close()
				brokerErr <- e
				return
			}
			p, e = packets.ReadPacket(conn)
			if e != nil {
				conn.Close()
				brokerErr <- e
				return
			}
			sub, ok := p.(*packets.SubscribePacket)
			if !ok {
				conn.Close()
				brokerErr <- errors.New("expected SUBSCRIBE")
				return
			}
			id := sub.MessageID
			if _, e = conn.Write([]byte{0x90, 3, byte(id >> 8), byte(id), 0}); e != nil {
				conn.Close()
				brokerErr <- e
				return
			}
			if attempt == 0 {
				time.Sleep(80 * time.Millisecond)
				_, e = conn.Write([]byte{0x30, 0xff, 0xff, 0xff, 0x7f})
				if e != nil {
					conn.Close()
					brokerErr <- e
					return
				}
				var one [1]byte
				_, _ = conn.Read(one[:])
				conn.Close()
			} else {
				topic := []byte("test/value")
				payload := []byte("42")
				frame := append([]byte{0x30, byte(2 + len(topic) + len(payload)), 0, byte(len(topic))}, topic...)
				frame = append(frame, payload...)
				_, e = conn.Write(frame)
				if e != nil {
					conn.Close()
					brokerErr <- e
					return
				}
				time.Sleep(200 * time.Millisecond)
				conn.Close()
			}
		}
		brokerErr <- nil
	}()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	values := make(chan string, 1)
	failures := make(chan error, 2)
	done := make(chan error, 1)
	go func() {
		done <- Subscribe(ctx, Options{Broker: "tcp://" + listener.Addr().String(), TimeoutMS: 1000, AllowInsecure: true, ClientID: "limit-test"}, []string{"test/value"}, func(_ string, p []byte) {
			select {
			case values <- string(p):
			default:
			}
		}, func(e error) {
			select {
			case failures <- e:
			default:
			}
		})
	}()
	select {
	case <-failures:
	case <-ctx.Done():
		t.Fatal("oversize did not trigger disconnect")
	}
	select {
	case v := <-values:
		if v != "42" {
			t.Fatalf("reconnect payload %q", v)
		}
	case <-ctx.Done():
		t.Fatal("reconnect did not deliver valid message")
	}
	cancel()
	<-done
	if e := <-brokerErr; e != nil {
		t.Fatal(e)
	}
}
