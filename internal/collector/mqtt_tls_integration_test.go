package collector

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"database/sql"
	"encoding/json"
	"encoding/pem"
	"fmt"
	"math/big"
	"net"
	"testing"
	"time"

	"github.com/eclipse/paho.mqtt.golang/packets"
	_ "modernc.org/sqlite"
)

func collectorTestCA(t *testing.T) (*x509.Certificate, *ecdsa.PrivateKey, string) {
	t.Helper()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	template := &x509.Certificate{SerialNumber: big.NewInt(1), Subject: pkix.Name{CommonName: "collector test CA"}, NotBefore: time.Now().Add(-time.Hour), NotAfter: time.Now().Add(time.Hour), IsCA: true, BasicConstraintsValid: true, KeyUsage: x509.KeyUsageCertSign}
	der, err := x509.CreateCertificate(rand.Reader, template, template, &key.PublicKey, key)
	if err != nil {
		t.Fatal(err)
	}
	ca, err := x509.ParseCertificate(der)
	if err != nil {
		t.Fatal(err)
	}
	return ca, key, string(pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der}))
}

func collectorTestServerCert(t *testing.T, ca *x509.Certificate, caKey *ecdsa.PrivateKey) tls.Certificate {
	t.Helper()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	template := &x509.Certificate{SerialNumber: big.NewInt(2), NotBefore: time.Now().Add(-time.Hour), NotAfter: time.Now().Add(time.Hour), IPAddresses: []net.IP{net.ParseIP("127.0.0.1")}, KeyUsage: x509.KeyUsageDigitalSignature, ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth}}
	der, err := x509.CreateCertificate(rand.Reader, template, ca, &key.PublicKey, caKey)
	if err != nil {
		t.Fatal(err)
	}
	return tls.Certificate{Certificate: [][]byte{der}, PrivateKey: key}
}

func TestMQTTCollectorUsesSQLiteCustomCA(t *testing.T) {
	t.Setenv("all_proxy", "")
	t.Setenv("ALL_PROXY", "")
	ca, key, bundle := collectorTestCA(t)
	_, _, wrongBundle := collectorTestCA(t)
	cert := collectorTestServerCert(t, ca, key)
	for _, tc := range []struct {
		name, trust string
		good        bool
	}{{"trusted", bundle, true}, {"wrong CA", wrongBundle, false}} {
		t.Run(tc.name, func(t *testing.T) {
			listener, err := tls.Listen("tcp", "127.0.0.1:0", &tls.Config{Certificates: []tls.Certificate{cert}, MinVersion: tls.VersionTLS12})
			if err != nil {
				t.Fatal(err)
			}
			handshake := make(chan error, 1)
			brokerDone := make(chan error, 1)
			release := make(chan struct{})
			go func() {
				conn, err := listener.Accept()
				if err != nil {
					handshake <- err
					brokerDone <- err
					return
				}
				defer conn.Close()
				_ = conn.SetDeadline(time.Now().Add(6 * time.Second))
				if err = conn.(*tls.Conn).Handshake(); err != nil {
					handshake <- err
					brokerDone <- err
					return
				}
				handshake <- nil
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
				topic, payload := []byte("t"), []byte(`{"v":42.5}`)
				frame := []byte{0x30, byte(2 + len(topic) + len(payload)), 0, byte(len(topic))}
				frame = append(frame, topic...)
				frame = append(frame, payload...)
				if _, err = conn.Write(frame); err != nil {
					brokerDone <- err
					return
				}
				<-release
				brokerDone <- nil
			}()
			db, err := sql.Open("sqlite", ":memory:")
			if err != nil {
				t.Fatal(err)
			}
			db.SetMaxOpenConns(1)
			_, err = db.Exec(`CREATE TABLE connections(id TEXT PRIMARY KEY,options_json TEXT,enabled INTEGER,protocol TEXT,secret_blob BLOB); CREATE TABLE points(id TEXT PRIMARY KEY,connection_id TEXT,source_json TEXT,scan_ms INTEGER,scale TEXT,offset TEXT,invert INTEGER,enabled INTEGER,archived INTEGER,type TEXT,limits_json TEXT,history_mode TEXT,history_ms INTEGER,deadband REAL,max_silence_ms INTEGER)`)
			if err != nil {
				t.Fatal(err)
			}
			encoded, err := json.Marshal(Options{Broker: "ssl://" + listener.Addr().String(), TimeoutMS: 1500, CAPEM: tc.trust})
			if err != nil {
				t.Fatal(err)
			}
			_, err = db.Exec(`INSERT INTO connections(id,options_json,enabled,protocol) VALUES('c',?,1,'mqtt'); INSERT INTO points VALUES('p','c','{"topic":"t","jsonPath":"v"}',1000,'1','0',0,1,0,'float64','{}','off',10000,0,60000)`, string(encoded))
			if err != nil {
				t.Fatal(err)
			}
			m := New()
			defer func() { close(release); m.Close(); _ = listener.Close(); _ = db.Close() }()
			if err = m.Sync(context.Background(), db); err != nil {
				t.Fatal(err)
			}
			select {
			case err = <-handshake:
				if (err == nil) != tc.good {
					t.Fatalf("TLS handshake: %v", err)
				}
			case <-time.After(5 * time.Second):
				t.Fatal("TLS handshake timeout")
			}
			until := time.Now().Add(5 * time.Second)
			expected := "bad"
			if tc.good {
				expected = "good"
			}
			for time.Now().Before(until) {
				sample := m.Latest([]string{"p"})[0]
				if sample.Quality == expected {
					if tc.good && (sample.Value != 42.5 || sample.Source != "mqtt") {
						t.Fatalf("unexpected good sample: %+v", sample)
					}
					if !tc.good && sample.Value != nil {
						t.Fatalf("untrusted sample has value: %+v", sample)
					}
					return
				}
				if !tc.good && sample.Quality == "good" {
					t.Fatalf("wrong CA produced good sample: %+v", sample)
				}
				select {
				case err = <-brokerDone:
					if tc.good {
						t.Fatalf("broker failed: %v", err)
					}
				default:
				}
				time.Sleep(20 * time.Millisecond)
			}
			t.Fatalf("missing %s sample: %+v", expected, m.Latest([]string{"p"})[0])
		})
	}
}
