package collector

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"net"
	"testing"
	"time"

	"github.com/eclipse/paho.mqtt.golang/packets"
	_ "modernc.org/sqlite"
)

type fakeBrokerFrame struct {
	topic   string
	payload string
	qos     byte
	dup     bool
	delay   time.Duration
}

func runFakeBroker(listener net.Listener, frames []fakeBrokerFrame, release chan struct{}, done chan error) {
	go func() {
		conn, err := listener.Accept()
		if err != nil {
			done <- err
			return
		}
		defer conn.Close()
		_ = conn.SetDeadline(time.Now().Add(10 * time.Second))
		if _, err = packets.ReadPacket(conn); err != nil {
			done <- err
			return
		}
		if _, err = conn.Write([]byte{0x20, 2, 0, 0}); err != nil {
			done <- err
			return
		}
		raw, err := packets.ReadPacket(conn)
		if err != nil {
			done <- err
			return
		}
		sub, ok := raw.(*packets.SubscribePacket)
		if !ok {
			done <- errors.New("expected subscription")
			return
		}
		ack := []byte{0x90, 3, byte(sub.MessageID >> 8), byte(sub.MessageID)}
		for range sub.Topics {
			ack = append(ack, sub.Qoss[0])
		}
		if _, err = conn.Write(ack); err != nil {
			done <- err
			return
		}
		for _, f := range frames {
			if f.delay > 0 {
				time.Sleep(f.delay)
			}
			topic := []byte(f.topic)
			payload := []byte(f.payload)
			header := byte(0x30) | (f.qos << 1)
			if f.dup {
				header |= 0x08
			}
			var rest []byte
			if f.qos > 0 {
				rest = append(rest, 0, 1)
			}
			frame := []byte{header, byte(2 + len(topic) + len(rest) + len(payload)), byte(len(topic) >> 8), byte(len(topic))}
			frame = append(frame, topic...)
			frame = append(frame, rest...)
			frame = append(frame, payload...)
			if _, err = conn.Write(frame); err != nil {
				done <- err
				return
			}
		}
		<-release
		done <- nil
	}()
}

func dedupTestDB(t *testing.T, broker string) *sql.DB {
	t.Helper()
	db, err := sql.Open("sqlite", ":memory:")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	db.SetMaxOpenConns(1)
	opts, err := json.Marshal(Options{Broker: broker, TimeoutMS: 1500, AllowInsecure: true, QoS: 1})
	if err != nil {
		t.Fatal(err)
	}
	_, err = db.Exec(
		"CREATE TABLE connections(id TEXT PRIMARY KEY,options_json TEXT,enabled INTEGER,protocol TEXT,secret_blob BLOB);"+
			"CREATE TABLE points(id TEXT PRIMARY KEY,connection_id TEXT,source_json TEXT,scan_ms INTEGER,scale TEXT,offset TEXT,invert INTEGER,enabled INTEGER,archived INTEGER,type TEXT,limits_json TEXT,history_mode TEXT,history_ms INTEGER,deadband REAL,max_silence_ms INTEGER);"+
			"INSERT INTO connections(id,options_json,enabled,protocol) VALUES(?,?,1,'mqtt');"+
			"INSERT INTO points VALUES('p1','c1','{\"topic\":\"a/b\",\"jsonPath\":\"v\"}',100,'1','0',0,1,0,'float64','{}','all',1000,0,60000);",
		"c1", string(opts))
	if err != nil {
		t.Fatal(err)
	}
	return db
}

func TestMQTTDedupDoesNotDropSameValueSamples(t *testing.T) {
	t.Setenv("all_proxy", "")
	t.Setenv("ALL_PROXY", "")
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = listener.Close() })

	frames := []fakeBrokerFrame{
		{topic: "a/b", payload: `{"v":42}`, qos: 0},
		{topic: "a/b", payload: `{"v":42}`, qos: 0, delay: 20 * time.Millisecond},
		{topic: "a/b", payload: `{"v":43}`, qos: 1, delay: 20 * time.Millisecond},
		{topic: "a/b", payload: `{"v":43}`, qos: 1, dup: true, delay: 20 * time.Millisecond},
	}
	release := make(chan struct{})
	done := make(chan error, 1)
	t.Cleanup(func() { close(release) })
	runFakeBroker(listener, frames, release, done)

	db := dedupTestDB(t, "tcp://"+listener.Addr().String())
	m := New()
	t.Cleanup(m.Close)
	sink := &recordingSink{}
	if err = m.AttachHistory(sink); err != nil {
		t.Fatal(err)
	}
	if err = m.Sync(context.Background(), db); err != nil {
		t.Fatal(err)
	}
	waitCollectorQuality(t, m, "p1", "good")
	deadline := time.Now().Add(4 * time.Second)
	for sink.count() < 3 && time.Now().Before(deadline) {
		time.Sleep(20 * time.Millisecond)
	}
	if got := sink.count(); got != 3 {
		t.Fatalf("history events = %d, want 3 (two QoS 0 + one QoS 1, DUP suppressed)", got)
	}
	if v := m.Latest([]string{"p1"})[0]; v.Value != float64(43) {
		t.Fatalf("live value = %v, want 43", v.Value)
	}
	select {
	case err = <-done:
		t.Fatalf("broker terminated early: %v", err)
	default:
	}
}
