package mqtt

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/pem"
	"fmt"
	"math/big"
	"net"
	"net/url"
	"strings"
	"sync"
	"testing"
	"time"

	paho "github.com/eclipse/paho.mqtt.golang"
	"github.com/eclipse/paho.mqtt.golang/packets"
)

func testCA(t *testing.T) (*x509.Certificate, *ecdsa.PrivateKey, string) {
	t.Helper()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	tmpl := &x509.Certificate{SerialNumber: big.NewInt(1), Subject: pkix.Name{CommonName: "test CA"}, NotBefore: time.Now().Add(-time.Hour), NotAfter: time.Now().Add(time.Hour), IsCA: true, BasicConstraintsValid: true, KeyUsage: x509.KeyUsageCertSign | x509.KeyUsageCRLSign}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, tmpl, &key.PublicKey, key)
	if err != nil {
		t.Fatal(err)
	}
	cert, err := x509.ParseCertificate(der)
	if err != nil {
		t.Fatal(err)
	}
	return cert, key, string(pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der}))
}

func testServerCert(t *testing.T, ca *x509.Certificate, caKey *ecdsa.PrivateKey, ip bool) tls.Certificate {
	t.Helper()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	tmpl := &x509.Certificate{SerialNumber: big.NewInt(2), NotBefore: time.Now().Add(-time.Hour), NotAfter: time.Now().Add(time.Hour), DNSNames: []string{"broker.invalid"}, KeyUsage: x509.KeyUsageDigitalSignature, ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth}}
	if ip {
		tmpl.IPAddresses = []net.IP{net.ParseIP("127.0.0.1")}
	}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, ca, &key.PublicKey, caKey)
	if err != nil {
		t.Fatal(err)
	}
	return tls.Certificate{Certificate: [][]byte{der}, PrivateKey: key}
}

// Exercise the actual Paho session through its bounded custom TLS connection,
// not merely x509's certificate verifier.
func runTLSBroker(t *testing.T, cert tls.Certificate, ca string, succeed bool) {
	t.Helper()
	listener, err := tls.Listen("tcp", "127.0.0.1:0", &tls.Config{Certificates: []tls.Certificate{cert}, MinVersion: tls.VersionTLS12})
	if err != nil {
		t.Fatal(err)
	}
	defer listener.Close()
	brokerDone := make(chan error, 1)
	releaseBroker := make(chan struct{})
	var release sync.Once
	defer release.Do(func() { close(releaseBroker) })
	go func() {
		conn, err := listener.Accept()
		if err != nil {
			brokerDone <- err
			return
		}
		defer conn.Close()
		_ = conn.SetDeadline(time.Now().Add(5 * time.Second))
		if err = conn.(*tls.Conn).Handshake(); err != nil {
			brokerDone <- err
			return
		}
		packet, err := packets.ReadPacket(conn)
		if err != nil {
			brokerDone <- err
			return
		}
		if _, ok := packet.(*packets.ConnectPacket); !ok {
			brokerDone <- fmt.Errorf("expected CONNECT")
			return
		}
		if _, err = conn.Write([]byte{0x20, 2, 0, 0}); err != nil {
			brokerDone <- err
			return
		}
		packet, err = packets.ReadPacket(conn)
		if err != nil {
			brokerDone <- err
			return
		}
		sub, ok := packet.(*packets.SubscribePacket)
		if !ok {
			brokerDone <- fmt.Errorf("expected SUBSCRIBE")
			return
		}
		if _, err = conn.Write([]byte{0x90, 3, byte(sub.MessageID >> 8), byte(sub.MessageID), 0}); err != nil {
			brokerDone <- err
			return
		}
		_, err = conn.Write([]byte{0x30, 6, 0, 1, 't', 'o', 'k', '!'})
		if err == nil {
			<-releaseBroker
		}
		brokerDone <- err
	}()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	received := make(chan string, 1)
	err = session(ctx, Options{Broker: "ssl://" + listener.Addr().String(), TimeoutMS: 2000, CAPEM: ca, ClientID: "tls-test"}, []string{"t"}, func(_ string, p []byte) { received <- string(p); cancel() })
	if succeed {
		if err != context.Canceled {
			t.Fatalf("session: %v", err)
		}
		select {
		case msg := <-received:
			if msg != "ok!" {
				t.Fatalf("payload %q", msg)
			}
		default:
			t.Fatal("no message")
		}
		release.Do(func() { close(releaseBroker) })
		if err = <-brokerDone; err != nil {
			t.Fatal(err)
		}
	} else {
		if err == nil {
			t.Fatal("untrusted or wrong-host certificate accepted")
		}
		select {
		case <-received:
			t.Fatal("received data over rejected TLS")
		default:
		}
		if err = <-brokerDone; err == nil {
			t.Fatal("server handshake unexpectedly succeeded")
		}
	}
}

func TestCustomCATrustAndHostname(t *testing.T) {
	t.Setenv("all_proxy", "")
	t.Setenv("ALL_PROXY", "")
	ca, key, bundle := testCA(t)
	_, _, otherBundle := testCA(t)
	valid := testServerCert(t, ca, key, true)
	t.Run("trusted address", func(t *testing.T) { runTLSBroker(t, valid, bundle, true) })
	t.Run("untrusted CA", func(t *testing.T) { runTLSBroker(t, valid, otherBundle, false) })
	t.Run("wrong hostname", func(t *testing.T) { runTLSBroker(t, testServerCert(t, ca, key, false), bundle, false) })
}

func TestCustomCAValidation(t *testing.T) {
	ca, key, bundle := testCA(t)
	leaf := testServerCert(t, ca, key, true)
	leafPEM := string(pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: leaf.Certificate[0]}))
	for _, value := range []string{" ", "not a certificate", leafPEM, bundle + "garbage", strings.Repeat("a", (64<<10)+1)} {
		if _, err := tlsConfig(value); err == nil {
			t.Errorf("accepted invalid CA of length %d", len(value))
		}
	}
	if e := ValidateOptions(Options{Broker: "tcp://127.0.0.1:1883", TimeoutMS: 1000, AllowInsecure: true, CAPEM: bundle}); e == nil {
		t.Fatal("CA accepted for plaintext")
	}
	if e := ValidateOptions(Options{Broker: "ssl://127.0.0.1:8883", TimeoutMS: 1000, CAPEM: bundle}); e != nil {
		t.Fatal(e)
	}
}

func TestRejectTLSVerificationBypass(t *testing.T) {
	t.Setenv("all_proxy", "")
	t.Setenv("ALL_PROXY", "")
	for _, cfg := range []*tls.Config{{InsecureSkipVerify: true}, {ServerName: "other.example"}} {
		listener, err := net.Listen("tcp", "127.0.0.1:0")
		if err != nil {
			t.Fatal(err)
		}
		done := make(chan struct{})
		go func() {
			defer close(done)
			conn, err := listener.Accept()
			if err == nil {
				_ = conn.Close()
			}
		}()
		uri, err := url.Parse("ssl://" + listener.Addr().String())
		if err != nil {
			t.Fatal(err)
		}
		opts := paho.NewClientOptions().SetConnectTimeout(time.Second).SetTLSConfig(cfg)
		conn, err := safeOpenConnection(context.Background())(uri, *opts)
		if conn != nil {
			_ = conn.Close()
		}
		_ = listener.Close()
		<-done
		if err == nil {
			t.Fatal("TLS verification bypass accepted")
		}
	}
}
