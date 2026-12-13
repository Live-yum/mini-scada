package mqtt

import (
	"context"
	"net"
	"testing"
	"time"
)

func TestCancellationClosesUnderlyingConnection(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	client, peer := net.Pipe()
	defer peer.Close()
	conn, err := bindConnection(ctx, client)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	cancel()
	if err = peer.SetReadDeadline(time.Now().Add(time.Second)); err != nil {
		t.Fatal(err)
	}
	if _, err = peer.Read(make([]byte, 1)); err == nil {
		t.Fatal("cancelled connection stayed open")
	} else if netErr, ok := err.(net.Error); ok && netErr.Timeout() {
		t.Fatal("cancel did not close connection")
	}
}
