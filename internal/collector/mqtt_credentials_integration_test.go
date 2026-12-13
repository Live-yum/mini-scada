package collector

import (
	"context"
	"crypto/tls"
	"database/sql"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"net"
	"strings"
	"testing"
	"time"

	"github.com/eclipse/paho.mqtt.golang/packets"
	"mini-scada/internal/secret"
	_ "modernc.org/sqlite"
)

const authConnectionID = "0123456789abcdef0123456789abcdef"
const authTestUser = "mqtt-test-user"
const authTestPass = "mqtt-test-password"

func authTestDatabase(t *testing.T, options Options, blob []byte) *sql.DB {
	t.Helper()
	db, err := sql.Open("sqlite", ":memory:")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	db.SetMaxOpenConns(1)
	_, err = db.Exec(`CREATE TABLE connections(id TEXT PRIMARY KEY,options_json TEXT,enabled INTEGER,protocol TEXT,secret_blob BLOB); CREATE TABLE points(id TEXT PRIMARY KEY,connection_id TEXT,source_json TEXT,scan_ms INTEGER,scale TEXT,offset TEXT,invert INTEGER,enabled INTEGER,archived INTEGER,type TEXT,limits_json TEXT,history_mode TEXT,history_ms INTEGER,deadband REAL,max_silence_ms INTEGER)`)
	if err != nil {
		t.Fatal(err)
	}
	encoded, err := json.Marshal(options)
	if err != nil {
		t.Fatal(err)
	}
	_, err = db.Exec(`INSERT INTO connections(id,options_json,enabled,protocol,secret_blob) VALUES(?,?,1,'mqtt',?); INSERT INTO points VALUES('mqtt-point',?,'{"topic":"t","jsonPath":"v"}',100,'1','0',0,1,0,'float64','{}','off',1000,0,60000)`, authConnectionID, string(encoded), blob, authConnectionID)
	if err != nil {
		t.Fatal(err)
	}
	return db
}

func authTestSecret(t *testing.T, key string) []byte {
	t.Helper()
	box, err := secret.FromBase64(key)
	if err != nil {
		t.Fatal(err)
	}
	blob, err := box.SealMQTT(authConnectionID, secret.MQTTCredentials{Username: authTestUser, Password: authTestPass})
	if err != nil {
		t.Fatal(err)
	}
	return blob
}

func waitCollectorQuality(t *testing.T, m *Manager, id, expected string) Sample {
	t.Helper()
	deadline := time.Now().Add(4 * time.Second)
	for time.Now().Before(deadline) {
		sample := m.Latest([]string{id})[0]
		if sample.Quality == expected {
			return sample
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Fatalf("point %s did not become %s: %+v", id, expected, m.Latest([]string{id})[0])
	return Sample{}
}

func TestMQTTCredentialsVerifiedTLSAndFingerprint(t *testing.T) {
	t.Setenv("all_proxy", "")
	t.Setenv("ALL_PROXY", "")
	key := base64.StdEncoding.EncodeToString([]byte(strings.Repeat("K", 32)))
	t.Setenv("MINISCADA_MASTER_KEY", key)
	ca, caKey, caPEM := collectorTestCA(t)
	cert := collectorTestServerCert(t, ca, caKey)
	listener, err := tls.Listen("tcp", "127.0.0.1:0", &tls.Config{Certificates: []tls.Certificate{cert}, MinVersion: tls.VersionTLS12})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = listener.Close() })
	brokerDone := make(chan error, 1)
	release := make(chan struct{})
	t.Cleanup(func() { close(release) })
	go func() {
		conn, err := listener.Accept()
		if err != nil {
			brokerDone <- err
			return
		}
		defer conn.Close()
		_ = conn.SetDeadline(time.Now().Add(6 * time.Second))
		if err = conn.(*tls.Conn).Handshake(); err != nil {
			brokerDone <- err
			return
		}
		raw, err := packets.ReadPacket(conn)
		if err != nil {
			brokerDone <- err
			return
		}
		connect, ok := raw.(*packets.ConnectPacket)
		if !ok || !connect.UsernameFlag || !connect.PasswordFlag || connect.Username != authTestUser || string(connect.Password) != authTestPass {
			brokerDone <- fmt.Errorf("incorrect CONNECT credentials")
			return
		}
		if _, err = conn.Write([]byte{0x20, 2, 0, 0}); err != nil {
			brokerDone <- err
			return
		}
		raw, err = packets.ReadPacket(conn)
		if err != nil {
			brokerDone <- err
			return
		}
		sub, ok := raw.(*packets.SubscribePacket)
		if !ok {
			brokerDone <- fmt.Errorf("expected subscription")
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
	blob := authTestSecret(t, key)
	db := authTestDatabase(t, Options{Broker: "ssl://" + listener.Addr().String(), TimeoutMS: 1500, CAPEM: caPEM}, blob)
	first, err := load(context.Background(), db)
	if err != nil || len(first) != 1 {
		t.Fatalf("load: %v", err)
	}
	if strings.Contains(first[0].fingerprint, authTestUser) || strings.Contains(first[0].fingerprint, authTestPass) {
		t.Fatal("plaintext in fingerprint")
	}
	renewed := authTestSecret(t, key)
	if _, err = db.Exec(`UPDATE connections SET secret_blob=? WHERE id=?`, renewed, authConnectionID); err != nil {
		t.Fatal(err)
	}
	second, err := load(context.Background(), db)
	if err != nil || first[0].fingerprint == second[0].fingerprint {
		t.Fatalf("credential rotation did not change fingerprint: %v", err)
	}
	m := New()
	t.Cleanup(m.Close)
	if err = m.Sync(context.Background(), db); err != nil {
		t.Fatal(err)
	}
	sample := waitCollectorQuality(t, m, "mqtt-point", "good")
	if sample.Value != 42.5 || sample.Source != "mqtt" {
		t.Fatalf("sample: %+v", sample)
	}
	select {
	case err = <-brokerDone:
		t.Fatalf("broker terminated before test end: %v", err)
	default:
	}
}

func TestMQTTBadKeyOrCiphertextIsIsolated(t *testing.T) {
	t.Setenv("all_proxy", "")
	t.Setenv("ALL_PROXY", "")
	key := base64.StdEncoding.EncodeToString([]byte(strings.Repeat("K", 32)))
	wrong := base64.StdEncoding.EncodeToString([]byte(strings.Repeat("W", 32)))
	valid := authTestSecret(t, key)
	corrupt := append([]byte(nil), valid...)
	corrupt[len(corrupt)-1] ^= 1
	for _, tc := range []struct {
		name, key string
		blob      []byte
	}{{"missing", "", valid}, {"wrong", wrong, valid}, {"tampered", key, corrupt}, {"empty blob", key, []byte{}}} {
		t.Run(tc.name, func(t *testing.T) {
			t.Setenv("MINISCADA_MASTER_KEY", tc.key)
			listener, err := net.Listen("tcp", "127.0.0.1:0")
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { _ = listener.Close() })
			db := authTestDatabase(t, Options{Broker: "ssl://" + listener.Addr().String(), TimeoutMS: 500}, tc.blob)
			_, err = db.Exec(`INSERT INTO connections(id,options_json,enabled,protocol) VALUES('sim','{}',1,'simulator'); INSERT INTO points VALUES('sim-point','sim','{"kind":"constant","value":7}',100,'1','0',0,1,0,'float64','{}','off',1000,0,60000)`)
			if err != nil {
				t.Fatal(err)
			}
			m := New()
			t.Cleanup(m.Close)
			if err = m.Sync(context.Background(), db); err != nil {
				t.Fatal(err)
			}
			bad := waitCollectorQuality(t, m, "mqtt-point", "bad")
			if bad.Value != nil || bad.RawQuality != "read_error" {
				t.Fatalf("invalid credential sample: %+v", bad)
			}
			good := waitCollectorQuality(t, m, "sim-point", "good")
			if good.Value != float64(7) {
				t.Fatalf("unaffected connection: %+v", good)
			}
			if err = listener.(*net.TCPListener).SetDeadline(time.Now().Add(150 * time.Millisecond)); err != nil {
				t.Fatal(err)
			}
			conn, err := listener.Accept()
			if err == nil {
				_ = conn.Close()
				t.Fatal("credential failure opened network connection")
			}
		})
	}
}

func TestMQTTCredentialsRejectPlaintext(t *testing.T) {
	t.Setenv("all_proxy", "")
	t.Setenv("ALL_PROXY", "")
	key := base64.StdEncoding.EncodeToString([]byte(strings.Repeat("K", 32)))
	t.Setenv("MINISCADA_MASTER_KEY", key)
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = listener.Close() })
	db := authTestDatabase(t, Options{Broker: "tcp://" + listener.Addr().String(), TimeoutMS: 500, AllowInsecure: true}, authTestSecret(t, key))
	m := New()
	t.Cleanup(m.Close)
	if err = m.Sync(context.Background(), db); err != nil {
		t.Fatal(err)
	}
	bad := waitCollectorQuality(t, m, "mqtt-point", "bad")
	if bad.Value != nil {
		t.Fatalf("unsafe result: %+v", bad)
	}
	if err = listener.(*net.TCPListener).SetDeadline(time.Now().Add(150 * time.Millisecond)); err != nil {
		t.Fatal(err)
	}
	conn, err := listener.Accept()
	if err == nil {
		_ = conn.Close()
		t.Fatal("credentials attempted over plaintext")
	}
}

func TestMQTTCredentialsNeverReachUntrustedBroker(t *testing.T) {
	t.Setenv("all_proxy", "")
	t.Setenv("ALL_PROXY", "")
	key := base64.StdEncoding.EncodeToString([]byte(strings.Repeat("K", 32)))
	t.Setenv("MINISCADA_MASTER_KEY", key)
	ca, caKey, _ := collectorTestCA(t)
	_, _, wrongCA := collectorTestCA(t)
	cert := collectorTestServerCert(t, ca, caKey)
	listener, err := tls.Listen("tcp", "127.0.0.1:0", &tls.Config{Certificates: []tls.Certificate{cert}, MinVersion: tls.VersionTLS12})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = listener.Close() })
	brokerResult := make(chan bool, 1)
	go func() {
		conn, e := listener.Accept()
		if e != nil {
			brokerResult <- false
			return
		}
		defer conn.Close()
		_ = conn.SetDeadline(time.Now().Add(4 * time.Second))
		if e = conn.(*tls.Conn).Handshake(); e != nil {
			brokerResult <- false
			return
		}
		packet, e := packets.ReadPacket(conn)
		brokerResult <- e == nil && packet != nil
	}()
	db := authTestDatabase(t, Options{Broker: "ssl://" + listener.Addr().String(), TimeoutMS: 1000, CAPEM: wrongCA}, authTestSecret(t, key))
	m := New()
	t.Cleanup(m.Close)
	if err = m.Sync(context.Background(), db); err != nil {
		t.Fatal(err)
	}
	bad := waitCollectorQuality(t, m, "mqtt-point", "bad")
	if bad.Value != nil {
		t.Fatalf("untrusted value: %+v", bad)
	}
	select {
	case connected := <-brokerResult:
		if connected {
			t.Fatal("CONNECT was sent to an untrusted server")
		}
	case <-time.After(4 * time.Second):
		t.Fatal("broker handshake timeout")
	}
}
