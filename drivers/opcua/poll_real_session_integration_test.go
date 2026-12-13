package opcua

import (
	"context"
	"fmt"
	"net"
	"strconv"
	"testing"
	"time"

	"github.com/gopcua/opcua/server"
	"github.com/gopcua/opcua/ua"
)

type observedPollWire struct {
	pollWire
	observe func(int)
}

func (w *observedPollWire) Read(ctx context.Context, request *ua.ReadRequest) (*ua.ReadResponse, error) {
	w.observe(len(request.NodesToRead))
	return w.pollWire.Read(ctx, request)
}

func TestRealPollSessionBatchesReusesAndResolvesNamespaceAfterReconnect(t *testing.T) {
	const count = 70
	const namespaceURI = "urn:mini-scada:isolated-poll-session"
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	port := l.Addr().(*net.TCPAddr).Port
	if err := l.Close(); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()

	start := func(base int, shifted bool) func() {
		t.Helper()
		run, stop := context.WithCancel(ctx)
		s := server.New(server.EndPoint("127.0.0.1", port),
			server.EnableSecurity("None", ua.MessageSecurityModeNone), server.EnableAuthMode(ua.UserTokenTypeAnonymous))
		add := func(uri string, first int) {
			ns := server.NewNodeNameSpace(s, uri)
			for i := 0; i < count; i++ {
				name := fmt.Sprintf("Tag%d", i)
				value := float64(first + i)
				ns.AddNode(server.NewVariableNode(ua.NewStringNodeID(ns.ID(), name), name, func() *ua.DataValue {
					return &ua.DataValue{EncodingMask: ua.DataValueValue | ua.DataValueStatusCode,
						Value: ua.MustVariant(value), Status: ua.StatusOK}
				}))
			}
		}
		if shifted {
			add("urn:mini-scada:isolated-decoy", -1000)
		}
		add(namespaceURI, base)
		if err := s.Start(run); err != nil {
			stop()
			t.Fatal(err)
		}
		closed := false
		return func() {
			if closed {
				return
			}
			closed = true
			stop()
			_ = s.Close()
		}
	}
	stopFirst := start(0, false)
	defer stopFirst()

	session, err := NewAnonymousPollSession(Options{Endpoint: "opc.tcp://127.0.0.1:" + strconv.Itoa(port), TimeoutMS: 3000, AllowInsecure: true, SampleMode: "poll"})
	if err != nil {
		t.Fatal(err)
	}
	defer session.Close()
	connect := session.connect
	connections := 0
	var requests []int
	session.connect = func(ctx context.Context) (pollWire, error) {
		wire, err := connect(ctx)
		if err != nil {
			return nil, err
		}
		connections++
		return &observedPollWire{pollWire: wire, observe: func(n int) { requests = append(requests, n) }}, nil
	}
	sources := make([]Source, count)
	for i := range sources {
		sources[i] = Source{NamespaceURI: namespaceURI, Identifier: fmt.Sprintf("s=Tag%d", i)}
	}
	check := func(base int) {
		t.Helper()
		start := len(requests)
		results := session.Read(ctx, sources)
		for i, result := range results {
			if result.Err != nil || result.Sample.Quality != "good" || result.Sample.Value != float64(base+i) {
				t.Fatalf("point %d: expected value %v; got %#v", i, float64(base+i), result)
			}
		}
		batch := requests[start:]
		if len(batch) != 3 || batch[0] != 1 || batch[1] != 64 || batch[2] != 6 {
			t.Fatalf("expected namespace and bounded 64+6 reads, got %v", batch)
		}
	}
	check(0)
	check(0)
	if connections != 1 {
		t.Fatalf("two scans opened %d sessions", connections)
	}
	stopFirst()
	for i, result := range session.Read(ctx, sources) {
		if result.Err == nil {
			t.Fatalf("stopped simulator returned a valid-looking sample at %d", i)
		}
	}
	if connections != 1 {
		t.Fatalf("a failed scan reconnected immediately: %d sessions", connections)
	}
	stopSecond := start(1000, true)
	defer stopSecond()
	check(1000)
	if connections != 2 {
		t.Fatalf("recovery required exactly one new session, got %d total", connections)
	}
}
