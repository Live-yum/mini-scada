package opcua

import (
	"context"
	"fmt"
	"math"
	"net"
	"strconv"
	"sync/atomic"
	"testing"
	"time"

	"github.com/gopcua/opcua/server"
	"github.com/gopcua/opcua/ua"
)

func TestSubscriptionDeliversInitialAndChangedValues(t *testing.T) {
	l, e := net.Listen("tcp", "127.0.0.1:0")
	if e != nil {
		t.Fatal(e)
	}
	_, p, _ := net.SplitHostPort(l.Addr().String())
	port, _ := strconv.Atoi(p)
	l.Close()
	s := server.New(server.EndPoint("127.0.0.1", port), server.EnableSecurity("None", ua.MessageSecurityModeNone), server.EnableAuthMode(ua.UserTokenTypeAnonymous))
	ns := server.NewNodeNameSpace(s, "urn:mini-scada-sub")
	nodeID := ua.NewStringNodeID(ns.ID(), "Tag")
	// The value lives in an atomic and is served by the node callback so the
	// test's write never races with a server goroutine reading a namespace map.
	// A changed value is published with an explicit change notification, which
	// is the supported way to notify subscribers without SetAttribute.
	var valueBits atomic.Uint64
	valueBits.Store(math.Float64bits(42.5))
	ns.AddNode(server.NewVariableNode(nodeID, "Tag", func() *ua.DataValue {
		return &ua.DataValue{EncodingMask: ua.DataValueValue, Value: ua.MustVariant(math.Float64frombits(valueBits.Load()))}
	}))
	if e = s.Start(context.Background()); e != nil {
		t.Fatal(e)
	}
	defer s.Close()
	o := Options{Endpoint: fmt.Sprintf("opc.tcp://127.0.0.1:%d", port), TimeoutMS: 3000, AllowInsecure: true}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	samples := make(chan SubscriptionSample, 64)
	errc := make(chan error, 1)
	evidence := make(chan EndpointEvidence, 3)
	go func() {
		errc <- SubscribeWithEndpointEvidence(ctx, o, nil, []Source{{NamespaceURI: "urn:mini-scada-sub", Identifier: "s=Tag"}}, func(sample SubscriptionSample) {
			samples <- sample
		}, nil, func(e EndpointEvidence) { evidence <- e })
	}()
	waitValue := func(want float64) {
		t.Helper()
		deadline := time.After(4 * time.Second)
		for {
			select {
			case sample := <-samples:
				if sample.Err != nil {
					t.Fatalf("subscription sample error: %v", sample.Err)
				}
				if sample.Sample.Value == want {
					return
				}
			case <-deadline:
				t.Fatalf("no subscription value %v", want)
			}
		}
	}
	waitValue(42.5)
	select {
	case e := <-evidence:
		if e != EndpointResponded {
			t.Fatalf("want a session acknowledgement, got %v", e)
		}
	default:
		t.Fatal("successful subscription emitted no session acknowledgement")
	}
	valueBits.Store(math.Float64bits(7.5))
	s.ChangeNotification(nodeID)
	waitValue(7.5)
	cancel()
	select {
	case err := <-errc:
		if err != nil {
			t.Fatalf("subscribe returned: %v", err)
		}
	case <-time.After(4 * time.Second):
		t.Fatal("subscribe did not stop after cancel")
	}
	select {
	case e := <-evidence:
		t.Fatalf("operator cancellation emitted %v", e)
	default:
	}
}

func TestSubscriptionRejectsInvalidSources(t *testing.T) {
	o := Options{Endpoint: "opc.tcp://127.0.0.1:1", TimeoutMS: 100, AllowInsecure: true}
	ctx := context.Background()
	if e := Subscribe(ctx, o, nil, nil, func(SubscriptionSample) {}); e == nil {
		t.Fatal("empty sources accepted")
	}
	tooMany := make([]Source, 1001)
	for i := range tooMany {
		tooMany[i] = Source{NamespaceURI: "urn:x", Identifier: "s=x"}
	}
	if e := Subscribe(ctx, o, nil, tooMany, func(SubscriptionSample) {}); e == nil {
		t.Fatal("too many sources accepted")
	}
	if e := Subscribe(ctx, o, nil, []Source{{NamespaceURI: "", Identifier: "s=x"}}, func(SubscriptionSample) {}); e == nil {
		t.Fatal("invalid namespace accepted")
	}
}

func TestSubscriptionPreservesBadAndUncertainStatus(t *testing.T) {
	l, e := net.Listen("tcp", "127.0.0.1:0")
	if e != nil {
		t.Fatal(e)
	}
	_, p, _ := net.SplitHostPort(l.Addr().String())
	port, _ := strconv.Atoi(p)
	l.Close()
	s := server.New(server.EndPoint("127.0.0.1", port), server.EnableSecurity("None", ua.MessageSecurityModeNone), server.EnableAuthMode(ua.UserTokenTypeAnonymous))
	ns := server.NewNodeNameSpace(s, "urn:mini-scada-status")
	nodeID := ua.NewStringNodeID(ns.ID(), "Tag")
	var quality atomic.Uint32
	quality.Store(uint32(ua.StatusOK))
	node := server.NewVariableNode(nodeID, "Tag", func() *ua.DataValue {
		return &ua.DataValue{EncodingMask: ua.DataValueValue | ua.DataValueStatusCode,
			Value: ua.MustVariant(float64(42.5)), Status: ua.StatusCode(quality.Load())}
	})
	ns.AddNode(node)
	if e = s.Start(context.Background()); e != nil {
		t.Fatal(e)
	}
	defer s.Close()
	o := Options{Endpoint: fmt.Sprintf("opc.tcp://127.0.0.1:%d", port), TimeoutMS: 3000, AllowInsecure: true}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	samples := make(chan SubscriptionSample, 32)
	errc := make(chan error, 1)
	go func() {
		errc <- Subscribe(ctx, o, nil, []Source{{NamespaceURI: "urn:mini-scada-status", Identifier: "s=Tag"}}, func(sample SubscriptionSample) {
			samples <- sample
		})
	}()
	waitQuality := func(want string) {
		t.Helper()
		deadline := time.After(5 * time.Second)
		for {
			select {
			case sample := <-samples:
				if sample.Sample.Quality == want {
					if sample.Sample.Value != float64(42.5) {
						t.Fatalf("quality %s value %v", want, sample.Sample.Value)
					}
					return
				}
			case <-deadline:
				t.Fatalf("no %s notification", want)
			}
		}
	}
	waitQuality("good")
	quality.Store(uint32(ua.StatusBad))
	s.ChangeNotification(nodeID)
	waitQuality("bad")
	quality.Store(uint32(ua.StatusUncertain))
	s.ChangeNotification(nodeID)
	waitQuality("uncertain")
	quality.Store(uint32(ua.StatusOK))
	s.ChangeNotification(nodeID)
	waitQuality("good")
	cancel()
	select {
	case err := <-errc:
		if err != nil {
			t.Fatalf("subscribe returned: %v", err)
		}
	case <-time.After(4 * time.Second):
		t.Fatal("subscribe did not stop")
	}
}
