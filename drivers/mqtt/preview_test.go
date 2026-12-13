package mqtt

import (
	"context"
	"fmt"
	"net"
	"testing"
	"time"

	"github.com/eclipse/paho.mqtt.golang/packets"
)

func TestExtractCandidates(t *testing.T) {
	cases := []struct {
		payload string
		want    []Candidate
	}{
		{`{"temp":42.5,"count":7,"name":"pump","on":true,"nested":{"a":1},"arr":[1,2]}`, []Candidate{{"arr", "array"}, {"count", "int64"}, {"name", "text"}, {"nested.a", "int64"}, {"on", "bool"}, {"temp", "float64"}}},
		{`{"big":9223372036854775807}`, []Candidate{{"big", "int64"}}},
		{`{"e":1e3}`, []Candidate{{"e", "float64"}}},
		{`{"n":null}`, []Candidate{{"n", "null"}}},
		{`not json`, nil},
		{`[1,2,3]`, nil},
	}
	for _, tc := range cases {
		got := extractCandidates([]byte(tc.payload))
		if len(got) != len(tc.want) {
			t.Fatalf("%q: got %v want %v", tc.payload, got, tc.want)
		}
		for i := range got {
			if got[i] != tc.want[i] {
				t.Fatalf("%q: candidate %d = %v, want %v", tc.payload, i, got[i], tc.want[i])
			}
		}
	}
}

func TestPreviewBoundsAndValidation(t *testing.T) {
	o := Options{Broker: "tcp://127.0.0.1:1", TimeoutMS: 200, AllowInsecure: true, ClientID: "preview-test"}
	if _, e := Preview(context.Background(), o, nil, nil, 5, time.Second); e == nil {
		t.Fatal("empty topics accepted")
	}
	if _, e := Preview(context.Background(), o, nil, []string{"a/b"}, 0, time.Second); e == nil {
		t.Fatal("zero message count accepted")
	}
	if _, e := Preview(context.Background(), o, nil, []string{"a/b"}, 5, 0); e == nil {
		t.Fatal("zero window accepted")
	}
	if _, e := Preview(context.Background(), o, nil, []string{"a/b"}, MaxPreviewMessages+1, time.Second); e == nil {
		t.Fatal("too many messages accepted")
	}
	if _, e := Preview(context.Background(), o, nil, []string{"a/#"}, 5, MaxPreviewWindow+time.Second); e == nil {
		t.Fatal("long window accepted")
	}
}

func TestPreviewCollectsRealMessages(t *testing.T) {
	t.Setenv("all_proxy", "")
	t.Setenv("ALL_PROXY", "")
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer listener.Close()
	done := make(chan error, 1)
	go func() {
		conn, e := listener.Accept()
		if e != nil {
			done <- e
			return
		}
		defer conn.Close()
		_ = conn.SetDeadline(time.Now().Add(10 * time.Second))
		if _, e = packets.ReadPacket(conn); e != nil {
			done <- e
			return
		}
		if _, e = conn.Write([]byte{0x20, 2, 0, 0}); e != nil {
			done <- e
			return
		}
		raw, e := packets.ReadPacket(conn)
		if e != nil {
			done <- e
			return
		}
		sub, ok := raw.(*packets.SubscribePacket)
		if !ok {
			done <- fmt.Errorf("expected subscription")
			return
		}
		ack := []byte{0x90, 3, byte(sub.MessageID >> 8), byte(sub.MessageID), sub.Qoss[0]}
		if _, e = conn.Write(ack); e != nil {
			done <- e
			return
		}
		publish := func(topic, payload string) error {
			tb, pb := []byte(topic), []byte(payload)
			frame := []byte{0x30, byte(2 + len(tb) + len(pb)), byte(len(tb) >> 8), byte(len(tb))}
			frame = append(frame, tb...)
			frame = append(frame, pb...)
			_, e := conn.Write(frame)
			return e
		}
		for _, msg := range []struct{ topic, payload string }{
			{"plant/a", `{"temp":1.5,"on":true}`},
			{"plant/b", `{"count":7}`},
		} {
			if e = publish(msg.topic, msg.payload); e != nil {
				done <- e
				return
			}
		}
		time.Sleep(500 * time.Millisecond)
		done <- nil
	}()
	o := Options{Broker: "tcp://" + listener.Addr().String(), TimeoutMS: 2000, AllowInsecure: true, ClientID: "preview-broker-test"}
	samples, err := Preview(context.Background(), o, nil, []string{"plant/+"}, 10, 2*time.Second)
	if err != nil {
		t.Fatalf("preview: %v", err)
	}
	if len(samples) != 2 {
		t.Fatalf("samples = %d, want 2: %+v", len(samples), samples)
	}
	byTopic := map[string]PreviewSample{}
	for _, s := range samples {
		byTopic[s.Topic] = s
	}
	a, ok := byTopic["plant/a"]
	if !ok || len(a.Candidates) == 0 {
		t.Fatalf("plant/a candidates missing: %+v", a)
	}
	if a.Candidates[0].Path != "on" || a.Candidates[1].Path != "temp" {
		t.Fatalf("plant/a candidate order = %+v", a.Candidates)
	}
	if a.Candidates[0].Type != "bool" || a.Candidates[1].Type != "float64" {
		t.Fatalf("plant/a candidate types = %+v", a.Candidates)
	}
	b, ok := byTopic["plant/b"]
	if !ok || len(b.Candidates) != 1 || b.Candidates[0].Path != "count" || b.Candidates[0].Type != "int64" {
		t.Fatalf("plant/b candidates = %+v", b)
	}
	select {
	case e := <-done:
		if e != nil {
			t.Fatal(e)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("broker did not finish")
	}
}
