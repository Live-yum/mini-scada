package collector

import (
	"context"
	"database/sql"
	"fmt"
	"net"
	"strconv"
	"testing"
	"time"

	"github.com/gopcua/opcua/server"
	"github.com/gopcua/opcua/ua"
	_ "modernc.org/sqlite"
)

// D01 regression suite: an OPC UA change subscription must keep a healthy
// constant value good far beyond 3x the scan interval. Subscription freshness is
// anchored on subscription health plus a periodic read-only node verification,
// never on a fabricated sample/source timestamp.

func freeTCPPort(t *testing.T) int {
	t.Helper()
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	_, portText, _ := net.SplitHostPort(l.Addr().String())
	port, _ := strconv.Atoi(portText)
	if err = l.Close(); err != nil {
		t.Fatal(err)
	}
	return port
}

// startConstantOPCUAServer starts an embedded read-only OPC UA server whose
// point never changes. extraNamespaces are created before namespaceURI so a
// restart can move the target URI to a different namespace index.
func startConstantOPCUAServer(t *testing.T, port int, namespaceURI, nodeName string, value float64, extraNamespaces ...string) *server.Server {
	t.Helper()
	s := server.New(server.EndPoint("127.0.0.1", port), server.EnableSecurity("None", ua.MessageSecurityModeNone), server.EnableAuthMode(ua.UserTokenTypeAnonymous))
	for _, uri := range extraNamespaces {
		server.NewNodeNameSpace(s, uri)
	}
	ns := server.NewNodeNameSpace(s, namespaceURI)
	nodeID := ua.NewStringNodeID(ns.ID(), nodeName)
	node := server.NewVariableNode(nodeID, nodeName, func() *ua.DataValue {
		return &ua.DataValue{EncodingMask: ua.DataValueValue | ua.DataValueStatusCode, Value: ua.MustVariant(value), Status: ua.StatusOK}
	})
	ns.AddNode(node)
	if err := s.Start(context.Background()); err != nil {
		t.Fatal(err)
	}
	return s
}

// newSubscriptionCollector starts one collector manager with a single OPC UA
// subscription point against an already running embedded server.
func newSubscriptionCollector(t *testing.T, port int, namespaceURI, nodeName, pointType string, scanMS int64) *Manager {
	t.Helper()
	db, err := sql.Open("sqlite", ":memory:")
	if err != nil {
		t.Fatal(err)
	}
	db.SetMaxOpenConns(1)
	t.Cleanup(func() { db.Close() })
	if _, err = db.Exec(`CREATE TABLE connections(id TEXT PRIMARY KEY,options_json TEXT,enabled INTEGER,protocol TEXT,secret_blob BLOB); CREATE TABLE points(id TEXT PRIMARY KEY,connection_id TEXT,source_json TEXT,scan_ms INTEGER,scale TEXT,offset TEXT,invert INTEGER,enabled INTEGER,archived INTEGER,type TEXT,limits_json TEXT)`); err != nil {
		t.Fatal(err)
	}
	options := fmt.Sprintf(`{"endpoint":"opc.tcp://127.0.0.1:%d","timeoutMs":2000,"allowInsecure":true,"sampleMode":"subscription"}`, port)
	source := fmt.Sprintf(`{"namespaceUri":%q,"identifier":"s=%s"}`, namespaceURI, nodeName)
	if _, err = db.Exec(`INSERT INTO connections(id,options_json,enabled,protocol) VALUES('c',?,1,'opcua')`, options); err != nil {
		t.Fatal(err)
	}
	if _, err = db.Exec(`INSERT INTO points VALUES('p','c',?,?,'1','0',0,1,0,?,'{}')`, source, scanMS, pointType); err != nil {
		t.Fatal(err)
	}
	addHistoryColumns(t, db)
	m := New()
	t.Cleanup(m.Close)
	if err = m.Sync(context.Background(), db); err != nil {
		t.Fatal(err)
	}
	return m
}

func latestSubscriptionSample(t *testing.T, m *Manager) Sample {
	t.Helper()
	return m.Latest([]string{"p"})[0]
}

func waitSubscriptionQuality(t *testing.T, m *Manager, want string, timeout time.Duration) Sample {
	t.Helper()
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		if sample := latestSubscriptionSample(t, m); sample.Quality == want {
			return sample
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Fatalf("latest quality did not become %q: %+v", want, latestSubscriptionSample(t, m))
	return Sample{}
}

func waitSubscriptionValue(t *testing.T, m *Manager, want any, timeout time.Duration) Sample {
	t.Helper()
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		if sample := latestSubscriptionSample(t, m); sample.Quality == qualityGood && sample.Value == want {
			return sample
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Fatalf("latest did not become good/%v: %+v", want, latestSubscriptionSample(t, m))
	return Sample{}
}

// TestOPCUASubscriptionConstantValueStaysGood is the D01 acceptance case: a real
// embedded OPC UA server keeps 42.5 unchanged, the link stays connected, yet the
// old sample-age rule expired the value after ~3x scan. The value must stay
// good/null-free because the periodic read-only verification proves the node is
// still readable; its real receive/source timestamps must not be rewritten.
func TestOPCUASubscriptionConstantValueStaysGood(t *testing.T) {
	t.Parallel()
	const scanMS = int64(1000)
	var s *server.Server
	t.Cleanup(func() {
		if s != nil {
			s.Close()
		}
	})
	port := freeTCPPort(t)
	s = startConstantOPCUAServer(t, port, "urn:collector-d01-stable", "Tag", 42.5)
	m := newSubscriptionCollector(t, port, "urn:collector-d01-stable", "Tag", "float64", scanMS)
	_ = waitSubscriptionValue(t, m, 42.5, 6*time.Second)
	// Hold the value far beyond the old 3x scan (3s) freshness window while the
	// server and the subscription remain healthy.
	time.Sleep(4300 * time.Millisecond)
	got := latestSubscriptionSample(t, m)
	if got.Quality != qualityGood || got.Value != 42.5 {
		t.Fatalf("healthy constant subscription expired: %+v", got)
	}
	if got.ConnectionState != "connected" {
		t.Fatalf("connection state not connected: %+v", got)
	}
	if got.LastGoodTime == nil {
		t.Fatalf("good sample lost lastGoodTime: %+v", got)
	}
	if got.LastGoodTime.After(got.ReceivedTime) {
		t.Fatalf("lastGoodTime fabricated after receive time: %+v", got)
	}
	if got.SourceTime != nil && got.SourceTime.After(got.ReceivedTime.Add(time.Second)) {
		t.Fatalf("source time fabricated: %+v", got)
	}
	// The live value is good although the last real DataChange on the wire is
	// already older than the old stale window: freshness comes from verification
	// health, not from a rewritten sample timestamp.
	if age := time.Since(*got.LastGoodTime); age <= time.Duration(scanMS)*3*time.Millisecond {
		t.Fatalf("test did not outlive the old stale window, lastGood age %v", age)
	}
	// The cached sample is a real received sample: a good sample's receive time
	// and its lastGoodTime agree, and neither is a verification-invented time.
	if !got.ReceivedTime.Equal(*got.LastGoodTime) {
		t.Fatalf("receive time and lastGoodTime disagree: %+v", got)
	}
}

// TestOPCUASubscriptionLinkLossAndNamespaceChangeRecovers covers link loss,
// quality degradation and recovery after the server restarts with the same
// namespace URI at a different namespace index and a new value: the collector
// must re-resolve the namespace, report good again with the new snapshot and
// never resurrect the old value.
func TestOPCUASubscriptionLinkLossAndNamespaceChangeRecovers(t *testing.T) {
	t.Parallel()
	var s1, s2 *server.Server
	t.Cleanup(func() {
		if s2 != nil {
			s2.Close()
		}
		if s1 != nil {
			s1.Close()
		}
	})
	port := freeTCPPort(t)
	s1 = startConstantOPCUAServer(t, port, "urn:collector-d01-recover", "Tag", 21.5)
	m := newSubscriptionCollector(t, port, "urn:collector-d01-recover", "Tag", "float64", 1000)
	waitSubscriptionValue(t, m, 21.5, 6*time.Second)

	s1.Close()
	s1 = nil
	// A dead subscription link must change the quality promptly instead of
	// leaving a good value displayed as current.
	bad := waitSubscriptionQuality(t, m, qualityBad, 8*time.Second)
	if bad.Value != nil {
		t.Fatalf("bad sample kept a stale value: %+v", bad)
	}

	// Restart on the same port. The target URI now lives at a different
	// namespace index and carries another value, so recovery requires a fresh
	// namespace resolution/snapshot rather than an in-place session repair.
	s2 = startConstantOPCUAServer(t, port, "urn:collector-d01-recover", "Tag", 42.5, "urn:collector-d01-other")
	recovered := waitSubscriptionValue(t, m, 42.5, 12*time.Second)
	if recovered.Value == 21.5 {
		t.Fatalf("old generation value polluted the new subscription: %+v", recovered)
	}
	if recovered.ConnectionState != "connected" {
		t.Fatalf("recovered connection state: %+v", recovered)
	}
	if recovered.LastGoodTime == nil || recovered.LastGoodTime.Before(bad.ReceivedTime) {
		t.Fatalf("recovered lastGoodTime not newer than the bad transition: bad=%+v recovered=%+v", bad, recovered)
	}
}

func TestOPCUARepeatedVerifiedRecoveriesKeepOneWorker(t *testing.T) {
	t.Parallel()
	const uri = "urn:collector-repeated-verified"
	port := freeTCPPort(t)
	current := startConstantOPCUAServer(t, port, uri, "Tag", 1)
	t.Cleanup(func() {
		if current != nil {
			current.Close()
		}
	})
	m := newSubscriptionCollector(t, port, uri, "Tag", "float64", 1000)
	m.mu.Lock()
	generation := m.workers["c"].generation
	m.mu.Unlock()
	last := waitSubscriptionValue(t, m, 1.0, 8*time.Second)
	for round := 1; round <= 3; round++ {
		// Prove recovery by a fresh periodic read, not just a successful dial,
		// endpoint state, initial notification or wall-clock sleep.
		deadline := time.Now().Add(8 * time.Second)
		for {
			m.mu.Lock()
			verified := m.subscriptionVerified["p"].After(last.ReceivedTime)
			same := len(m.workers) == 1 && m.workers["c"].generation == generation
			m.mu.Unlock()
			if !same {
				t.Fatalf("round %d: worker ownership changed", round)
			}
			if verified {
				break
			}
			if time.Now().After(deadline) {
				t.Fatalf("round %d: no full read after recovery", round)
			}
			time.Sleep(20 * time.Millisecond)
		}
		current.Close()
		current = nil
		bad := waitSubscriptionQuality(t, m, qualityBad, 8*time.Second)
		if bad.Value != nil {
			t.Fatal("lost subscription retained a current value")
		}
		restart := time.Now()
		want := float64(round + 1)
		var extras []string
		if round%2 != 0 {
			extras = []string{"urn:collector-shift"}
		}
		current = startConstantOPCUAServer(t, port, uri, "Tag", want, extras...)
		last = waitSubscriptionValue(t, m, want, 10*time.Second)
		if last.ConnectionState != "connected" || last.LastGoodTime == nil || !last.LastGoodTime.After(bad.ReceivedTime) {
			t.Fatalf("round %d: stale restart snapshot", round)
		}
		t.Logf("verified outage %d: new namespace snapshot after %v", round, time.Since(restart))
	}
}
