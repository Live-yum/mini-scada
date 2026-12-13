package mqtt

import (
	"context"
	"errors"
	"io"
	"net"
	"net/url"
	"sync"
	"testing"
	"time"

	paho "github.com/eclipse/paho.mqtt.golang"
)

// A delayed opener models a dial that returns after Paho's token timed out.
// The worker context remains alive throughout: only the session has ended.
func TestTimedOutSessionCannotSendLateConnect(t *testing.T) {
	client, broker := net.Pipe()
	defer broker.Close()
	defer client.Close()
	entered := make(chan struct{})
	release := make(chan struct{})
	var once sync.Once
	defer once.Do(func() { close(release) })
	returned := make(chan error, 1)
	opener := func(ctx context.Context) paho.OpenConnectionFunc {
		return func(_ *url.URL, _ paho.ClientOptions) (net.Conn, error) {
			close(entered)
			<-release
			return bindConnection(ctx, client)
		}
	}
	go func() {
		returned <- sessionWithOpenFactory(context.Background(), Options{Broker: "ssl://broker.invalid:8883", TimeoutMS: 200, ClientID: "cancel-test"}, &Credentials{Username: "test", Password: "test"}, []string{"topic"}, func(string, []byte) {}, opener)
	}()
	select {
	case <-entered:
	case <-time.After(3 * time.Second):
		t.Fatal("connection attempt did not start")
	}
	select {
	case err := <-returned:
		if err == nil {
			t.Fatal("timed out session returned success")
		}
	case <-time.After(3 * time.Second):
		t.Fatal("session did not time out")
	}
	once.Do(func() { close(release) })
	_ = broker.SetReadDeadline(time.Now().Add(2 * time.Second))
	buffer := make([]byte, 1)
	n, err := broker.Read(buffer)
	if n != 0 || !errors.Is(err, io.EOF) {
		t.Fatalf("expired attempt wrote data or left connection open: bytes=%d err=%v", n, err)
	}
}

func TestCancelClosesInFlightTLSHandshake(t *testing.T) {
	t.Setenv("all_proxy", "")
	t.Setenv("ALL_PROXY", "")
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer listener.Close()
	gotHello := make(chan struct{})
	brokerDone := make(chan error, 1)
	go func() {
		conn, err := listener.Accept()
		if err != nil {
			brokerDone <- err
			return
		}
		defer conn.Close()
		_ = conn.SetReadDeadline(time.Now().Add(4 * time.Second))
		buf := make([]byte, 4096)
		if _, err = conn.Read(buf); err != nil {
			brokerDone <- err
			return
		}
		close(gotHello)
		// Never complete TLS. Drain the ClientHello and observe peer closure.
		_, err = io.Copy(io.Discard, conn)
		brokerDone <- err
	}()
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	done := make(chan error, 1)
	go func() {
		done <- sessionWithCredentials(ctx, Options{Broker: "ssl://" + listener.Addr().String(), TimeoutMS: 3000, ClientID: "cancel-tls-test"}, &Credentials{Username: "test", Password: "test"}, []string{"topic"}, func(string, []byte) {})
	}()
	select {
	case <-gotHello:
	case <-time.After(3 * time.Second):
		t.Fatal("TLS handshake did not start")
	}
	cancel()
	select {
	case err = <-done:
		if err == nil {
			t.Fatal("cancelled handshake succeeded")
		}
	case <-time.After(2 * time.Second):
		t.Fatal("cancelled session did not return")
	}
	select {
	case err = <-brokerDone:
		if err != nil {
			t.Fatalf("TLS connection did not close: %v", err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("TLS connection remained open")
	}
}
