package opcua

import (
	"context"
	"fmt"
	"github.com/gopcua/opcua/server"
	"github.com/gopcua/opcua/ua"
	"net"
	"strconv"
	"testing"
)

func TestReadIsolatedServer(t *testing.T) {
	l, e := net.Listen("tcp", "127.0.0.1:0")
	if e != nil {
		t.Fatal(e)
	}
	_, p, _ := net.SplitHostPort(l.Addr().String())
	port, _ := strconv.Atoi(p)
	l.Close()
	s := server.New(server.EndPoint("127.0.0.1", port), server.EnableSecurity("None", ua.MessageSecurityModeNone), server.EnableAuthMode(ua.UserTokenTypeAnonymous))
	ns := server.NewMapNamespace(s, "urn:mini-scada-test")
	ns.Data["Temperature"] = float64(42.5)
	if e = s.Start(context.Background()); e != nil {
		t.Fatal(e)
	}
	defer s.Close()
	o := Options{Endpoint: fmt.Sprintf("opc.tcp://127.0.0.1:%d", port), TimeoutMS: 3000, AllowInsecure: true}
	v, e := Read(context.Background(), o, Source{NamespaceURI: "urn:mini-scada-test", Identifier: "s=Temperature"})
	if e != nil {
		t.Fatal(e)
	}
	if v.Value != float64(42.5) {
		t.Fatalf("value: %v", v.Value)
	}
	_, e = Read(context.Background(), o, Source{NamespaceURI: "urn:missing", Identifier: "s=Temperature"})
	if e == nil {
		t.Fatal("missing namespace accepted")
	}
	o.AllowInsecure = false
	if _, e = Read(context.Background(), o, Source{NamespaceURI: "urn:mini-scada-test", Identifier: "s=Temperature"}); e == nil {
		t.Fatal("insecure access without explicit consent")
	}
}
