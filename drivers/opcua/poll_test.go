package opcua

import (
	"context"
	"errors"
	"fmt"
	"io"
	"reflect"
	"testing"
	"time"

	"github.com/gopcua/opcua/ua"
)

type pollFakeWire struct {
	namespace      []string
	limit          int
	sizes          []int
	nodeIDs        []string
	namespaceReads int
	closeCount     int
	fail           error
	waitForCancel  bool
	beforeValues   func() error
}

func (w *pollFakeWire) Read(ctx context.Context, req *ua.ReadRequest) (*ua.ReadResponse, error) {
	if len(req.NodesToRead) == 1 && req.NodesToRead[0].NodeID.String() == "i=2255" {
		w.namespaceReads++
		return &ua.ReadResponse{Results: []*ua.DataValue{{Value: ua.MustVariant(w.namespace)}}}, nil
	}
	w.sizes = append(w.sizes, len(req.NodesToRead))
	if w.beforeValues != nil {
		if err := w.beforeValues(); err != nil {
			return nil, err
		}
	}
	if w.waitForCancel {
		<-ctx.Done()
		return nil, ctx.Err()
	}
	if w.fail != nil {
		return nil, w.fail
	}
	if w.limit > 0 && len(req.NodesToRead) > w.limit {
		return nil, ua.StatusBadTooManyOperations
	}
	r := &ua.ReadResponse{Results: make([]*ua.DataValue, 0, len(req.NodesToRead))}
	for _, n := range req.NodesToRead {
		w.nodeIDs = append(w.nodeIDs, n.NodeID.String())
		if n.NodeID.StringID() == "Missing" {
			r.Results = append(r.Results, &ua.DataValue{Status: ua.StatusBadNodeIDUnknown})
			continue
		}
		r.Results = append(r.Results, &ua.DataValue{Value: ua.MustVariant(float64(3)), Status: ua.StatusUncertain})
	}
	return r, nil
}

func (w *pollFakeWire) Close(context.Context) error {
	w.closeCount++
	return nil
}

func TestAnonymousPollAdaptsBoundedBatchesReusesSessionAndRefreshesNamespaces(t *testing.T) {
	w := &pollFakeWire{namespace: []string{"standard", "urn:test"}, limit: 5}
	connects := 0
	p := &PollSession{timeout: time.Second, connect: func(context.Context) (pollWire, error) { connects++; return w, nil }}
	good := Source{NamespaceURI: "urn:test", Identifier: "s=Tag"}
	sources := make([]Source, 72)
	for i := range sources {
		sources[i] = good
	}
	sources[1] = Source{NamespaceURI: "urn:test", Identifier: "s=Missing"}
	sources[2] = Source{NamespaceURI: "urn:missing", Identifier: "s=Tag"}
	found := p.Read(context.Background(), sources)
	for i, r := range found {
		if i == 1 || i == 2 {
			if r.Err == nil {
				t.Errorf("source %d error was lost", i)
			}
			continue
		}
		if r.Err != nil || r.Sample.Value != float64(3) || r.Sample.Quality != "uncertain" {
			t.Errorf("source %d result: %+v", i, r)
		}
	}
	if len(w.sizes) == 0 || w.sizes[0] != maxPollNodesPerRead {
		t.Fatalf("unexpected batch sizes: %v", w.sizes)
	}
	for _, n := range w.sizes {
		if n > maxPollNodesPerRead {
			t.Fatalf("unbounded request: %d", n)
		}
	}
	prev := w.sizes[len(w.sizes)-1]
	if prev > w.limit {
		t.Fatalf("server limit was not learned: %v", w.sizes)
	}
	w.namespace = []string{"standard", "urn:other", "urn:test"}
	w.nodeIDs = nil
	before := len(w.sizes)
	found = p.Read(context.Background(), []Source{good, good, good, good})
	if !reflect.DeepEqual(w.nodeIDs, []string{"ns=2;s=Tag", "ns=2;s=Tag", "ns=2;s=Tag", "ns=2;s=Tag"}) ||
		found[0].Err != nil || w.namespaceReads != 2 || connects != 1 || w.closeCount != 0 || w.sizes[before] > w.limit {
		t.Fatalf("reuse/ns change: nodes=%v result=%+v namespaceReads=%d connects=%d closes=%d sizes=%v", w.nodeIDs, found, w.namespaceReads, connects, w.closeCount, w.sizes)
	}
	p.Close()
	p.Close()
	if w.closeCount != 1 {
		t.Fatalf("reused session did not close exactly once: %d", w.closeCount)
	}
}

func TestAnonymousPollReopensAfterTransportFailureAndCancels(t *testing.T) {
	first := &pollFakeWire{namespace: []string{"standard", "urn:test"}, fail: io.ErrUnexpectedEOF}
	second := &pollFakeWire{namespace: []string{"standard", "urn:test"}}
	connects := 0
	p := &PollSession{timeout: time.Second, connect: func(context.Context) (pollWire, error) {
		connects++
		if connects == 1 {
			return first, nil
		}
		return second, nil
	}}
	sources := []Source{{NamespaceURI: "urn:test", Identifier: "s=Tag"}}
	if r := p.Read(context.Background(), sources)[0]; !errors.Is(r.Err, io.ErrUnexpectedEOF) || first.closeCount != 1 {
		t.Fatalf("failure did not invalidate client: %+v / closes %d", r, first.closeCount)
	}
	if r := p.Read(context.Background(), sources)[0]; r.Err != nil || connects != 2 || r.Sample.Value != float64(3) {
		t.Fatalf("new transport did not recover: %+v / connects %d", r, connects)
	}
	second.waitForCancel = true
	p.timeout = 10 * time.Millisecond
	if r := p.Read(context.Background(), sources)[0]; !errors.Is(r.Err, context.DeadlineExceeded) || second.closeCount != 1 {
		t.Fatalf("deadline did not cancel read and close client: %+v / closes %d", r, second.closeCount)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if r := p.Read(ctx, sources)[0]; !errors.Is(r.Err, context.Canceled) || connects != 2 {
		t.Fatalf("cancelled worker dialed a new transport: %+v / connects %d", r, connects)
	}
}

func TestAnonymousPollRequiresOptInAndDoesNotDowngrade(t *testing.T) {
	base := Options{Endpoint: "opc.tcp://127.0.0.1:4840", TimeoutMS: 100}
	for _, o := range []Options{base,
		{Endpoint: base.Endpoint, TimeoutMS: base.TimeoutMS, AllowInsecure: true, AuthMode: "username"},
		{Endpoint: base.Endpoint, TimeoutMS: base.TimeoutMS, AllowInsecure: true, SecurityMode: "signAndEncrypt"},
		{Endpoint: base.Endpoint, TimeoutMS: base.TimeoutMS, AllowInsecure: true, SampleMode: "subscription"},
	} {
		if p, err := NewAnonymousPollSession(o); err == nil || p != nil {
			t.Fatalf("configuration unexpectedly allowed: %+v", o)
		}
	}
}

func TestAnonymousPollDeliversCompletedChunkAndRotatesAfterDeadline(t *testing.T) {
	const n = maxPollNodesPerRead * 3
	sources := make([]Source, n)
	for i := range sources {
		sources[i] = Source{NamespaceURI: "urn:test", Identifier: fmt.Sprintf("s=Point%d", i)}
	}
	first := &pollFakeWire{namespace: []string{"standard", "urn:test"}}
	second := &pollFakeWire{namespace: first.namespace}
	third := &pollFakeWire{namespace: first.namespace}
	wires := []*pollFakeWire{first, second, third}
	connects := 0
	p := &PollSession{timeout: time.Second, connect: func(context.Context) (pollWire, error) {
		w := wires[connects]
		connects++
		return w, nil
	}}
	defer p.Close()
	var good, failed []int
	deliver := func(i int, r PollResult) {
		if r.Err == nil {
			good = append(good, i)
		} else {
			failed = append(failed, i)
		}
	}
	first.beforeValues = func() error {
		if len(first.sizes) == 2 {
			if len(good) != maxPollNodesPerRead {
				t.Fatalf("first response not delivered before next wire request: %d", len(good))
			}
			return context.DeadlineExceeded
		}
		return nil
	}
	at := p.ReadEach(context.Background(), sources, deliver)
	if at != maxPollNodesPerRead || len(failed) != n-maxPollNodesPerRead || first.closeCount != 1 || connects != 1 {
		t.Fatalf("unexpected continuation or retry: next=%d failures=%d closed=%d connects=%d", at, len(failed), first.closeCount, connects)
	}

	// Resume at the failed chunk. If the first chunk itself cannot be read,
	// move past it next cycle so it cannot indefinitely block later points.
	gr := append(append([]Source(nil), sources[at:]...), sources[:at]...)
	second.beforeValues = func() error { return context.DeadlineExceeded }
	failed = nil
	step := p.ReadEach(context.Background(), gr, deliver)
	if step != maxPollNodesPerRead || len(second.sizes) != 1 || len(failed) != n || connects != 2 {
		t.Fatalf("failed first chunk retried or blocked progress: next=%d writes=%v failures=%d connects=%d", step, second.sizes, len(failed), connects)
	}
	start := (at + step) % len(sources)
	rotated := append(append([]Source(nil), sources[start:]...), sources[:start]...)
	p.ReadEach(context.Background(), rotated, deliver)
	if len(third.nodeIDs) != n || third.nodeIDs[0] != fmt.Sprintf("ns=1;s=Point%d", 2*maxPollNodesPerRead) {
		t.Fatalf("later group did not receive first dispatch: read %d, want %d", len(third.nodeIDs), n)
	}
}

func TestAnonymousPollEndpointEvidenceExcludesBadNodeAndOperatorStop(t *testing.T) {
	wire := &pollFakeWire{namespace: []string{"standard", "urn:evidence"}}
	p := &PollSession{timeout: time.Second, connect: func(context.Context) (pollWire, error) { return wire, nil }}
	defer p.Close()
	source := []Source{{NamespaceURI: "urn:evidence", Identifier: "s=Missing"}}
	var evidence []EndpointEvidence
	var result PollResult
	observe := func(e EndpointEvidence) { evidence = append(evidence, e) }
	sample := func(_ int, r PollResult) { result = r }
	p.ReadEachWithEndpointEvidence(context.Background(), source, sample, observe)
	if result.Err == nil || result.Sample.Quality != "bad" || len(evidence) == 0 {
		t.Fatalf("missing node evidence: %+v / %v", result, evidence)
	}
	for _, e := range evidence {
		if e != EndpointResponded {
			t.Fatalf("node failure declared transport failure: %v", evidence)
		}
	}
	evidence = nil
	wire.fail = io.ErrUnexpectedEOF
	p.ReadEachWithEndpointEvidence(context.Background(), source, sample, observe)
	if len(evidence) == 0 || evidence[len(evidence)-1] != EndpointUnavailable {
		t.Fatalf("wire loss not recorded: %v", evidence)
	}
	evidence = nil
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	p.ReadEachWithEndpointEvidence(ctx, source, sample, observe)
	if len(evidence) != 0 {
		t.Fatalf("intentional cancellation reported as loss: %v", evidence)
	}
}
