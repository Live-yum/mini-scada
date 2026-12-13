package opcua

import (
	"context"
	"fmt"
	"net"
	"testing"
	"time"

	"github.com/gopcua/opcua/server"
	"github.com/gopcua/opcua/ua"
)

func TestSecurePollReusesPinnedChannelAndChecksTrustOnEachRead(t *testing.T) {
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	port := listener.Addr().(*net.TCPAddr).Port
	if err = listener.Close(); err != nil {
		t.Fatal(err)
	}
	peer, peerKey, _, _ := genTestCert(t, "polled-peer")
	_, _, local, localKey := genTestCert(t, "polling-reader")
	s := server.New(server.EndPoint("127.0.0.1", port), server.EnableSecurity("Basic256Sha256", ua.MessageSecurityModeSignAndEncrypt),
		server.Certificate(peer), server.PrivateKey(peerKey), server.EnableAuthMode(ua.UserTokenTypeUserName))
	const uri = "urn:mini-scada:isolated-pinned-poll"
	ns := server.NewMapNamespace(s, uri)
	ns.Data["A"] = float64(31.25)
	ns.Data["B"] = float64(52.75)
	ctx, cancel := context.WithTimeout(context.Background(), 35*time.Second)
	defer cancel()
	if err := s.Start(ctx); err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	fingerprint, err := sha256Fingerprint(peer)
	if err != nil {
		t.Fatal(err)
	}
	options := Options{Endpoint: fmt.Sprintf("opc.tcp://127.0.0.1:%d", port), TimeoutMS: 5000, SampleMode: "poll",
		SecurityMode: "signAndEncrypt", SecurityPolicy: "Basic256Sha256", ServerCertFingerprint: fingerprint,
		ClientCertPEM: string(local), AuthMode: "username"}
	session, err := NewSecurePollSession(options, &Credentials{ClientKeyPEM: string(localKey), Username: "test-reader", Password: "test-only"})
	if err != nil {
		t.Fatal(err)
	}
	defer session.Close()
	connect := session.connect
	count := 0
	session.connect = func(ctx context.Context) (pollWire, error) {
		count++
		return connect(ctx)
	}
	sources := []Source{{NamespaceURI: uri, Identifier: "s=A"}, {NamespaceURI: uri, Identifier: "s=B"}}
	check := func() {
		t.Helper()
		for i, result := range session.Read(ctx, sources) {
			if result.Err != nil || result.Sample.Quality != "good" || result.Sample.Value != []float64{31.25, 52.75}[i] {
				t.Fatalf("secure point %d not read correctly: %#v", i, result)
			}
		}
	}
	check()
	check()
	if count != 1 {
		t.Fatalf("two reads used %d connections", count)
	}
	wire, ok := session.wire.(*verifiedPollWire)
	if !ok {
		t.Fatal("secure wire does not expose per-exchange trust checks")
	}
	wire.now = func() time.Time { return time.Now().Add(25 * time.Hour) }
	for i, result := range session.Read(ctx, sources) {
		if result.Err == nil || result.Sample.Value != nil || result.Sample.Quality == "good" {
			t.Fatalf("expired peer certificate returned a usable sample %d: %#v", i, result)
		}
	}
	if count != 1 || session.wire != nil {
		t.Fatal("an invalid current channel must be closed without retrying the same scan")
	}
	check()
	if count != 2 {
		t.Fatalf("expect fresh verified discovery on the next scan, got %d connects", count)
	}
}
