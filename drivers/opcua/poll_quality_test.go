package opcua

import (
	"context"
	"fmt"
	"net"
	"strconv"
	"sync/atomic"
	"testing"

	"github.com/gopcua/opcua/server"
	"github.com/gopcua/opcua/ua"
)

func TestPollPreservesBadAndUncertainStatus(t *testing.T) {
	l, e := net.Listen("tcp", "127.0.0.1:0")
	if e != nil {
		t.Fatal(e)
	}
	_, p, _ := net.SplitHostPort(l.Addr().String())
	port, _ := strconv.Atoi(p)
	l.Close()
	s := server.New(server.EndPoint("127.0.0.1", port), server.EnableSecurity("None", ua.MessageSecurityModeNone), server.EnableAuthMode(ua.UserTokenTypeAnonymous))
	ns := server.NewNodeNameSpace(s, "urn:mini-scada-poll-quality")
	nodeID := ua.NewStringNodeID(ns.ID(), "Tag")
	var status atomic.Uint32
	status.Store(uint32(ua.StatusOK))
	node := server.NewVariableNode(nodeID, "Tag", func() *ua.DataValue {
		return &ua.DataValue{EncodingMask: ua.DataValueValue | ua.DataValueStatusCode, Value: ua.MustVariant(float64(42.5)), Status: ua.StatusCode(status.Load())}
	})
	ns.AddNode(node)
	if e = s.Start(context.Background()); e != nil {
		t.Fatal(e)
	}
	defer s.Close()
	o := Options{Endpoint: fmt.Sprintf("opc.tcp://127.0.0.1:%d", port), TimeoutMS: 3000, AllowInsecure: true}
	source := Source{NamespaceURI: "urn:mini-scada-poll-quality", Identifier: "s=Tag"}
	for _, tc := range []struct {
		status ua.StatusCode
		want   string
	}{{ua.StatusOK, "good"}, {ua.StatusUncertain, "uncertain"}, {ua.StatusBad, "bad"}} {
		status.Store(uint32(tc.status))
		sample, err := ReadWithCredentials(context.Background(), o, nil, source)
		if err != nil {
			t.Fatalf("status %v read: %v", tc.status, err)
		}
		if sample.Quality != tc.want || sample.Value != float64(42.5) {
			t.Fatalf("status %v -> quality %q value %v", tc.status, sample.Quality, sample.Value)
		}
	}
}
