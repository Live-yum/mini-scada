package opcua

import (
	"context"
	"fmt"
	"net"
	"strconv"
	"testing"

	"github.com/gopcua/opcua/server"
	"github.com/gopcua/opcua/ua"
)

func TestBrowseObjectsAndServerNode(t *testing.T) {
	l, e := net.Listen("tcp", "127.0.0.1:0")
	if e != nil {
		t.Fatal(e)
	}
	_, p, _ := net.SplitHostPort(l.Addr().String())
	port, _ := strconv.Atoi(p)
	l.Close()
	s := server.New(server.EndPoint("127.0.0.1", port), server.EnableSecurity("None", ua.MessageSecurityModeNone), server.EnableAuthMode(ua.UserTokenTypeAnonymous))
	ns := server.NewMapNamespace(s, "urn:mini-scada-browse")
	ns.Data["Temperature"] = float64(42.5)
	if e = s.Start(context.Background()); e != nil {
		t.Fatal(e)
	}
	defer s.Close()
	o := Options{Endpoint: fmt.Sprintf("opc.tcp://127.0.0.1:%d", port), TimeoutMS: 3000, AllowInsecure: true}
	nodes, truncated, e := Browse(context.Background(), o, "", 2, 100)
	if e != nil {
		t.Fatal(e)
	}
	if len(nodes) == 0 || truncated {
		t.Fatalf("objects browse: %d nodes truncated=%v", len(nodes), truncated)
	}
	seenServer := false
	for _, node := range nodes {
		if node.NodeID == "i=2253" || node.DisplayName == "Server" {
			seenServer = true
		}
		if node.BrowseName == "" {
			t.Fatalf("missing browse name: %+v", node)
		}
	}
	if !seenServer {
		t.Fatalf("Server node not found: %+v", nodes)
	}
	children, _, e := Browse(context.Background(), o, "i=2253", 1, 100)
	if e != nil || len(children) == 0 {
		t.Fatalf("server children: %d %v", len(children), e)
	}
	if _, _, e = Browse(context.Background(), o, "not-a-node", 1, 10); e == nil {
		t.Fatal("invalid root accepted")
	}
	if _, _, e = Browse(context.Background(), o, "", 0, 10); e == nil {
		t.Fatal("invalid depth accepted")
	}
	closed, cancel := context.WithCancel(context.Background())
	cancel()
	if _, _, e = Browse(closed, o, "", 1, 10); e == nil {
		t.Fatal("cancelled browse succeeded")
	}
}

func TestUsernameNoneDiscovery(t *testing.T) {
	l, e := net.Listen("tcp", "127.0.0.1:0")
	if e != nil {
		t.Fatal(e)
	}
	_, p, _ := net.SplitHostPort(l.Addr().String())
	port, _ := strconv.Atoi(p)
	l.Close()
	s := server.New(server.EndPoint("127.0.0.1", port), server.EnableSecurity("None", ua.MessageSecurityModeNone), server.EnableAuthMode(ua.UserTokenTypeUserName))
	ns := server.NewMapNamespace(s, "urn:mini-scada-browse")
	ns.Data["Temperature"] = float64(42.5)
	if e = s.Start(context.Background()); e != nil {
		t.Fatal(e)
	}
	defer s.Close()
	o := Options{Endpoint: fmt.Sprintf("opc.tcp://127.0.0.1:%d", port), TimeoutMS: 3000, AllowInsecure: true}
	// gopcua does not advertise password tokens on None by default. Model
	// a legacy server that explicitly offers this token for an isolated client.
	for _, ep := range s.Endpoints() {
		ep.UserIdentityTokens = []*ua.UserTokenPolicy{{PolicyID: "user-none", TokenType: ua.UserTokenTypeUserName, SecurityPolicyURI: ua.SecurityPolicyURINone}}
	}
	o.AuthMode = "username"
	o.AllowUnencryptedPassword = true
	credentials := &Credentials{Username: "test-user", Password: "test-password"}
	if err := ProbeWithCredentials(context.Background(), o, credentials); err != nil {
		t.Fatal(err)
	}
	nodes, _, err := BrowseWithCredentials(context.Background(), o, credentials, "i=2253", 1, 10)
	if err != nil || len(nodes) == 0 {
		t.Fatalf("username discovery: %d nodes: %v", len(nodes), err)
	}
}
