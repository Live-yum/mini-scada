package collector

import (
	"context"
	"errors"
	"io"
	"net"
	"testing"
	"time"

	"github.com/eclipse/paho.mqtt.golang/packets"
)

// The broker side of this test drives two sessions over the same loopback
// endpoint. Delaying the second CONNACK lets the offline state be observed
// without relying on a sleep or a race with a fast resubscription.
func TestMQTTBrokerDropResubscribesAndCloses(t *testing.T) {
	t.Setenv("ALL_PROXY", "")
	t.Setenv("all_proxy", "")
	ln, err := net.ListenTCP("tcp4", &net.TCPAddr{IP: net.IPv4(127, 0, 0, 1)})
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	m := New()
	defer m.Close()
	if err := m.Sync(context.Background(), dedupTestDB(t, "tcp://"+ln.Addr().String())); err != nil {
		t.Fatal(err)
	}

	accept := func() (*net.TCPConn, string) {
		t.Helper()
		if err := ln.SetDeadline(time.Now().Add(6 * time.Second)); err != nil {
			t.Fatal(err)
		}
		c, err := ln.AcceptTCP()
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = c.Close() })
		if err := c.SetDeadline(time.Now().Add(5 * time.Second)); err != nil {
			t.Fatal(err)
		}
		p, err := packets.ReadPacket(c)
		if err != nil {
			t.Fatal(err)
		}
		connect, ok := p.(*packets.ConnectPacket)
		if !ok || connect.ClientIdentifier == "" {
			t.Fatalf("want CONNECT with ID, got %T", p)
		}
		return c, connect.ClientIdentifier
	}
	ready := func(c *net.TCPConn) {
		t.Helper()
		connack := packets.NewControlPacket(packets.Connack).(*packets.ConnackPacket)
		if err := connack.Write(c); err != nil {
			t.Fatal(err)
		}
		p, err := packets.ReadPacket(c)
		if err != nil {
			t.Fatal(err)
		}
		sub, ok := p.(*packets.SubscribePacket)
		if !ok || len(sub.Topics) != 1 || sub.Topics[0] != "a/b" {
			t.Fatalf("want subscription to a/b, got %+v", p)
		}
		ack := packets.NewControlPacket(packets.Suback).(*packets.SubackPacket)
		ack.MessageID, ack.ReturnCodes = sub.MessageID, sub.Qoss
		if err := ack.Write(c); err != nil {
			t.Fatal(err)
		}
	}
	publish := func(c *net.TCPConn, payload string) {
		t.Helper()
		p := packets.NewControlPacket(packets.Publish).(*packets.PublishPacket)
		p.TopicName, p.Payload = "a/b", []byte(payload)
		if err := p.Write(c); err != nil {
			t.Fatal(err)
		}
	}
	first, id := accept()
	ready(first)
	publish(first, `{"v":1}`)
	waitForValue(t, m, "p1", float64(1))
	generation := isolationGeneration(t, m, "c1")
	if err := first.Close(); err != nil {
		t.Fatal(err)
	}
	second, newID := accept()
	if newID != id {
		t.Fatalf("client ID changed after reconnect: %q != %q", newID, id)
	}
	if state, _ := m.State("c1"); state != "reconnecting" {
		t.Fatalf("state before second CONNACK = %q", state)
	}
	if v := m.Latest([]string{"p1"})[0]; v.Quality != "bad" || v.Value != nil {
		t.Fatalf("offline connection exposed a live value: %+v", v)
	}
	ready(second)
	publish(second, `{"v":2}`)
	waitForValue(t, m, "p1", float64(2))
	if state, _ := m.State("c1"); state != "connected" {
		t.Fatalf("state after resubscription = %q", state)
	}
	if n := isolationGeneration(t, m, "c1"); n != generation {
		t.Fatalf("reconnect replaced collector worker: %d -> %d", generation, n)
	}

	m.Close()
	if err := second.SetReadDeadline(time.Now().Add(2 * time.Second)); err != nil {
		t.Fatal(err)
	}
	// A DISCONNECT frame is optional here; the session must close afterward.
	for {
		_, err := packets.ReadPacket(second)
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			t.Fatalf("active broker socket did not close cleanly: %v", err)
		}
	}
}
