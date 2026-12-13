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

func startVerificationServer(t *testing.T) (*server.Server, int) {
	t.Helper()
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	_, portText, _ := net.SplitHostPort(l.Addr().String())
	port, _ := strconv.Atoi(portText)
	l.Close()
	s := server.New(server.EndPoint("127.0.0.1", port), server.EnableSecurity("None", ua.MessageSecurityModeNone), server.EnableAuthMode(ua.UserTokenTypeAnonymous))
	ns := server.NewMapNamespace(s, "urn:mini-scada-verify")
	ns.Data["Tag"] = float64(42.5)
	if err = s.Start(context.Background()); err != nil {
		t.Fatal(err)
	}
	return s, port
}

// TestSubscriptionVerificationReportsHealthyConstantValue proves the D01
// driver-level building block: the periodic read-only verification keeps
// producing real read results for a value that never changes (so the collector
// can distinguish "unchanged" from "dead"), and the DataChange subscription
// still delivers the initial notification.
func TestSubscriptionVerificationReportsHealthyConstantValue(t *testing.T) {
	s, port := startVerificationServer(t)
	defer s.Close()
	o := Options{Endpoint: fmt.Sprintf("opc.tcp://127.0.0.1:%d", port), TimeoutMS: 2000, AllowInsecure: true, SubscriptionVerifyMS: 100}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	verified := make(chan VerificationResult, 64)
	samples := make(chan SubscriptionSample, 16)
	errc := make(chan error, 1)
	go func() {
		errc <- SubscribeWithVerification(ctx, o, nil,
			[]Source{{NamespaceURI: "urn:mini-scada-verify", Identifier: "s=Tag"}},
			func(sample SubscriptionSample) {
				select {
				case samples <- sample:
				default:
				}
			},
			func(result VerificationResult) {
				select {
				case verified <- result:
				default:
				}
			})
	}()

	deadline := time.After(6 * time.Second)
	for count := 0; count < 3; {
		select {
		case result := <-verified:
			if result.Err != nil {
				t.Fatalf("verification result error: %v", result.Err)
			}
			if result.Index != 0 || result.Sample.Value != float64(42.5) || result.Sample.ValueType != "float64" || result.Sample.Quality != "good" {
				t.Fatalf("unexpected verification result: %+v", result)
			}
			if result.Sample.Received.IsZero() || time.Since(result.Sample.Received) > time.Minute {
				t.Fatalf("verification fabricated/absent receive time: %+v", result.Sample)
			}
			count++
		case <-deadline:
			t.Fatalf("only %d read-only verification results", count)
		}
	}
	select {
	case sample := <-samples:
		if sample.Err != nil || sample.Sample.Value != float64(42.5) {
			t.Fatalf("DataChange notification: %+v", sample)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("no DataChange notification for the initial value")
	}

	cancel()
	select {
	case err := <-errc:
		if err != nil {
			t.Fatalf("SubscribeWithVerification returned after cancel: %v", err)
		}
	case <-time.After(4 * time.Second):
		t.Fatal("SubscribeWithVerification did not stop after cancel")
	}
}

// TestSubscriptionVerificationReportsLinkLoss proves a dead link is detected by
// the read-only verification (instead of silently keeping the last value).
func TestSubscriptionVerificationReportsLinkLoss(t *testing.T) {
	s, port := startVerificationServer(t)
	o := Options{Endpoint: fmt.Sprintf("opc.tcp://127.0.0.1:%d", port), TimeoutMS: 1000, AllowInsecure: true, SubscriptionVerifyMS: 100}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	verified := make(chan VerificationResult, 8)
	errc := make(chan error, 1)
	go func() {
		errc <- SubscribeWithVerification(ctx, o, nil,
			[]Source{{NamespaceURI: "urn:mini-scada-verify", Identifier: "s=Tag"}},
			func(SubscriptionSample) {},
			func(result VerificationResult) {
				select {
				case verified <- result:
				default:
				}
			})
	}()
	deadline := time.After(6 * time.Second)
	for {
		select {
		case result := <-verified:
			if result.Err == nil && result.Sample.Value == float64(42.5) {
				goto healthy
			}
		case <-deadline:
			t.Fatal("no healthy verification result before link loss")
		}
	}
healthy:
	s.Close()
	select {
	case err := <-errc:
		if err == nil {
			t.Fatal("SubscribeWithVerification returned nil after the server stopped")
		}
	case <-time.After(10 * time.Second):
		t.Fatal("subscription verification did not detect the dead link")
	}
}

// TestNamespacesUnchanged pins the namespace-table guard: a renumbered or
// replaced namespace table must be detected so the subscription is rebuilt from
// the configured URIs instead of trusting stale numeric node ids.
func TestNamespacesUnchanged(t *testing.T) {
	expected := map[string]uint16{"urn:a": 1, "urn:b": 2}
	makeValue := func(list []string) *ua.DataValue {
		return &ua.DataValue{EncodingMask: ua.DataValueValue, Value: ua.MustVariant(list)}
	}
	if err := namespacesUnchanged(makeValue([]string{"http://opcfoundation.org/UA/", "urn:a", "urn:b"}), expected); err != nil {
		t.Fatalf("unchanged table rejected: %v", err)
	}
	// Appending a new namespace does not move the used indices.
	if err := namespacesUnchanged(makeValue([]string{"http://opcfoundation.org/UA/", "urn:a", "urn:b", "urn:c"}), expected); err != nil {
		t.Fatalf("appended namespace rejected: %v", err)
	}
	if err := namespacesUnchanged(makeValue([]string{"http://opcfoundation.org/UA/", "urn:b", "urn:a"}), expected); err == nil {
		t.Fatal("renumbered namespace table accepted")
	}
	if err := namespacesUnchanged(makeValue([]string{"http://opcfoundation.org/UA/"}), expected); err == nil {
		t.Fatal("removed namespace accepted")
	}
	// Best effort: servers that do not expose a readable array are not a verdict.
	if err := namespacesUnchanged(&ua.DataValue{}, expected); err != nil {
		t.Fatalf("missing namespace array treated as a change: %v", err)
	}
	if err := namespacesUnchanged(nil, expected); err != nil {
		t.Fatalf("nil namespace array treated as a change: %v", err)
	}
}

func TestValidateSubscriptionVerifyMS(t *testing.T) {
	base := Options{Endpoint: "opc.tcp://127.0.0.1:4840", TimeoutMS: 1000, AllowInsecure: true}
	for _, value := range []int{0, 100, 1000, 600000} {
		o := base
		o.SubscriptionVerifyMS = value
		if err := ValidateOptions(o); err != nil {
			t.Fatalf("subscriptionVerifyMs=%d rejected: %v", value, err)
		}
	}
	for _, value := range []int{-1, 1, 99, 600001} {
		o := base
		o.SubscriptionVerifyMS = value
		if err := ValidateOptions(o); err == nil {
			t.Fatalf("subscriptionVerifyMs=%d accepted", value)
		}
	}
}
