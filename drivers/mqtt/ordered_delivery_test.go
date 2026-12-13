package mqtt

import (
	"context"
	"fmt"
	"net"
	"runtime"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/eclipse/paho.mqtt.golang/packets"
)

// The broker sends a burst while the first callback is blocked. Delivery must
// stay ordered without creating one waiting goroutine per incoming message.
func TestSlowCallbackMaintainsOrderAndBoundedConcurrency(t *testing.T) {
	t.Setenv("all_proxy", "")
	t.Setenv("ALL_PROXY", "")
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer listener.Close()
	published := make(chan struct{})
	brokerDone := make(chan error, 1)
	releaseBroker := make(chan struct{})
	go func() {
		conn, e := listener.Accept()
		if e != nil {
			brokerDone <- e
			return
		}
		defer conn.Close()
		_ = conn.SetDeadline(time.Now().Add(10 * time.Second))
		packet, e := packets.ReadPacket(conn)
		if _, ok := packet.(*packets.ConnectPacket); e != nil || !ok {
			brokerDone <- fmt.Errorf("CONNECT: %v", e)
			return
		}
		if _, e = conn.Write([]byte{0x20, 2, 0, 0}); e != nil {
			brokerDone <- e
			return
		}
		packet, e = packets.ReadPacket(conn)
		sub, ok := packet.(*packets.SubscribePacket)
		if e != nil || !ok {
			brokerDone <- fmt.Errorf("SUBSCRIBE: %v", e)
			return
		}
		if _, e = conn.Write([]byte{0x90, 3, byte(sub.MessageID >> 8), byte(sub.MessageID), 0}); e != nil {
			brokerDone <- e
			return
		}
		topic := []byte("test/order")
		for i := 0; i < 80; i++ {
			payload := []byte(fmt.Sprintf("%03d", i))
			frame := []byte{0x30, byte(2 + len(topic) + len(payload)), 0, byte(len(topic))}
			frame = append(frame, topic...)
			frame = append(frame, payload...)
			if _, e = conn.Write(frame); e != nil {
				brokerDone <- e
				return
			}
		}
		close(published)
		<-releaseBroker
		brokerDone <- nil
	}()
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	started := make(chan struct{})
	release := make(chan struct{})
	delivered := make(chan string, 80)
	done := make(chan error, 1)
	var active, maxActive atomic.Int32
	var releaseOnce, brokerOnce sync.Once
	defer func() {
		cancel()
		releaseOnce.Do(func() { close(release) })
		brokerOnce.Do(func() { close(releaseBroker) })
	}()
	go func() {
		done <- Subscribe(ctx, Options{Broker: "tcp://" + listener.Addr().String(), TimeoutMS: 2000, AllowInsecure: true, ClientID: "ordered-test"}, []string{"test/order"}, func(_ string, p []byte) {
			n := active.Add(1)
			for {
				old := maxActive.Load()
				if n <= old || maxActive.CompareAndSwap(old, n) {
					break
				}
			}
			if string(p) == "000" {
				close(started)
				<-release
			}
			time.Sleep(time.Millisecond)
			delivered <- string(p)
			active.Add(-1)
		}, func(error) {})
	}()
	select {
	case <-started:
	case <-ctx.Done():
		t.Fatal("first message not delivered")
	}
	baseline := runtime.NumGoroutine()
	select {
	case <-published:
	case <-ctx.Done():
		t.Fatal("broker did not finish burst")
	}
	time.Sleep(150 * time.Millisecond)
	if extra := runtime.NumGoroutine() - baseline; extra > 20 {
		releaseOnce.Do(func() { close(release) })
		cancel()
		brokerOnce.Do(func() { close(releaseBroker) })
		<-done
		<-brokerDone
		t.Fatalf("unbounded callback goroutines: +%d", extra)
	}
	releaseOnce.Do(func() { close(release) })
	for i := 0; i < 80; i++ {
		select {
		case v := <-delivered:
			if v != fmt.Sprintf("%03d", i) {
				t.Errorf("message %d delivered as %q", i, v)
			}
		case <-ctx.Done():
			t.Fatalf("only %d messages delivered", i)
		}
	}
	if maxActive.Load() != 1 {
		t.Errorf("concurrent callbacks: %d", maxActive.Load())
	}
	cancel()
	brokerOnce.Do(func() { close(releaseBroker) })
	<-done
	if err := <-brokerDone; err != nil {
		t.Fatal(err)
	}
}
