package opcua

import (
	"context"
	"errors"
	"fmt"
	"time"

	client "github.com/gopcua/opcua"
	"github.com/gopcua/opcua/ua"
)

const maxPollNodesPerRead = 64

type pollWire interface {
	Read(context.Context, *ua.ReadRequest) (*ua.ReadResponse, error)
	Close(context.Context) error
}

// PollResult is aligned to the corresponding Source in a polling request.
type PollResult struct {
	Sample Sample
	Err    error
}

// PollSession is owned by one poll worker and must not be used
// concurrently. The worker closes it on cancellation or configuration change.
type PollSession struct {
	timeout  time.Duration
	connect  func(context.Context) (pollWire, error)
	wire     pollWire
	maxNodes int
}

// NewAnonymousPollSession opens no network connections until the first read.
// Secure sessions continue to use the existing per-read certificate/CRL checks.
func NewAnonymousPollSession(o Options) (*PollSession, error) {
	if err := ValidateOptions(o); err != nil {
		return nil, err
	}
	_, secure, err := securityModeValue(o.SecurityMode)
	if err != nil {
		return nil, err
	}
	if secure || (o.AuthMode != "" && o.AuthMode != "none") || o.SampleMode == "subscription" || !o.AllowInsecure {
		return nil, errors.New("anonymous poll session requires explicitly enabled SecurityPolicy None")
	}
	return &PollSession{
		timeout: time.Duration(o.TimeoutMS) * time.Millisecond,
		connect: func(ctx context.Context) (pollWire, error) {
			c, err := client.NewClient(o.Endpoint, client.SecurityMode(ua.MessageSecurityModeNone), client.SecurityPolicy("None"), client.AuthAnonymous(), client.AutoReconnect(false))
			if err != nil {
				return nil, err
			}
			if err = c.Connect(ctx); err != nil {
				closePollWire(c)
				return nil, err
			}
			return c, nil
		},
	}, nil
}

type verifiedPollWire struct {
	pollWire
	verify func(time.Time) error
	now    func() time.Time
}

func (w *verifiedPollWire) Read(ctx context.Context, req *ua.ReadRequest) (*ua.ReadResponse, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if err := w.verify(w.now()); err != nil {
		return nil, err
	}
	return w.pollWire.Read(ctx, req)
}

// NewSecurePollSession reuses only an already verified, pinned secure channel.
// Reads recheck the captured certificate and configured CRL; every reconnect
// performs secure discovery again without fallback to a None endpoint.
func NewSecurePollSession(o Options, credentials *Credentials) (*PollSession, error) {
	if err := ValidateOptions(o); err != nil {
		return nil, err
	}
	if err := validCredentials(o, credentials); err != nil {
		return nil, err
	}
	_, secure, err := securityModeValue(o.SecurityMode)
	if err != nil {
		return nil, err
	}
	if !secure || o.SampleMode == "subscription" {
		return nil, errors.New("secure poll session requires a secure polling configuration")
	}
	return &PollSession{timeout: time.Duration(o.TimeoutMS) * time.Millisecond, connect: func(ctx context.Context) (pollWire, error) {
		c, verify, err := newVerifiedSecureClient(ctx, o, credentials)
		if err != nil {
			return nil, err
		}
		if err = c.Connect(ctx); err != nil {
			closePollWire(c)
			return nil, err
		}
		return &verifiedPollWire{pollWire: c, verify: verify, now: time.Now}, nil
	}}, nil
}

func closePollWire(w pollWire) {
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	_ = w.Close(ctx)
}

// Close releases the current client. The next read (if any) reconnects.
func (p *PollSession) Close() {
	if p.wire != nil {
		w := p.wire
		p.wire = nil
		p.maxNodes = 0
		closePollWire(w)
	}
}

type pollNode struct {
	index int
	id    *ua.ReadValueID
}

func pollNamespaces(ctx context.Context, w pollWire) (map[string]uint16, error) {
	res, err := w.Read(ctx, &ua.ReadRequest{
		NodesToRead:        []*ua.ReadValueID{{NodeID: ua.NewNumericNodeID(0, 2255), AttributeID: ua.AttributeIDValue}},
		TimestampsToReturn: ua.TimestampsToReturnBoth,
	})
	if err != nil {
		return nil, err
	}
	if res == nil || len(res.Results) != 1 || res.Results[0] == nil || res.Results[0].Value == nil || res.Results[0].Status != ua.StatusOK {
		return nil, errors.New("invalid OPC UA namespace response")
	}
	list, ok := res.Results[0].Value.Value().([]string)
	if !ok || len(list) == 0 {
		return nil, errors.New("invalid OPC UA namespace array")
	}
	ns := make(map[string]uint16, min(len(list), 65536))
	for i, uri := range list {
		if i > 65535 {
			break
		}
		if _, known := ns[uri]; !known {
			ns[uri] = uint16(i)
		}
	}
	return ns, nil
}

// Read returns poll results in source order. Workers use ReadEach so a
// slow later request does not postpone delivery of an earlier healthy chunk.
func (p *PollSession) Read(ctx context.Context, sources []Source) []PollResult {
	results := make([]PollResult, len(sources))
	p.ReadEach(ctx, sources, func(i int, result PollResult) { results[i] = result })
	return results
}

// ReadEach polls within one deadline, delivers each completed chunk before
// starting the next, and returns the source index to prioritize next time.
// -1 means there is no specific continuation. Transport failures are not
// retried in the same scan. Deliver must not call back into this session.
func (p *PollSession) ReadEach(ctx context.Context, sources []Source, deliver func(int, PollResult)) int {
	return p.ReadEachWithEndpointEvidence(ctx, sources, deliver, nil)
}

// ReadEachWithEndpointEvidence retains the polling budget and continuation.
// Reports use actual exchanges and are distinct from each per-node result.
func (p *PollSession) ReadEachWithEndpointEvidence(ctx context.Context, sources []Source, deliver func(int, PollResult), observe func(EndpointEvidence)) int {
	parent := ctx

	nodes := make([]pollNode, 0, len(sources))
	for index, src := range sources {
		if err := ValidateSource(src); err != nil {
			deliver(index, PollResult{Err: err})
			continue
		}
		id, _ := ua.ParseNodeID(src.Identifier) // validated above
		nodes = append(nodes, pollNode{index: index, id: &ua.ReadValueID{NodeID: id, AttributeID: ua.AttributeIDValue}})
	}
	if len(nodes) == 0 {
		return -1
	}
	fail := func(err error, rest []pollNode) {
		for _, node := range rest {
			deliver(node.index, PollResult{Err: err})
		}
	}
	ctx, cancel := context.WithTimeout(ctx, p.timeout)
	defer cancel()
	if err := ctx.Err(); err != nil {
		fail(err, nodes)
		return -1
	}
	if p.wire == nil {
		wire, err := p.connect(ctx)
		if err != nil {
			reportEndpointFailure(parent, observe, err)
			fail(err, nodes)
			return -1
		}
		p.wire, p.maxNodes = wire, maxPollNodesPerRead
		reportEndpointEvidence(parent, observe, EndpointResponded)
	}
	// Resolve by URI on every cycle, as in the one-shot path, so a reused
	// socket never pins stale values to namespace indices from an earlier scan.
	ns, err := pollNamespaces(ctx, p.wire)
	if err != nil {
		reportEndpointFailure(parent, observe, err)
		p.Close()
		fail(err, nodes)
		return -1
	}
	reportEndpointEvidence(parent, observe, EndpointResponded)
	resolved := nodes[:0]
	for _, node := range nodes {
		index, ok := ns[sources[node.index].NamespaceURI]
		if !ok {
			deliver(node.index, PollResult{Err: errors.New("namespace URI not found")})
			continue
		}
		if err := node.id.NodeID.SetNamespace(index); err != nil {
			deliver(node.index, PollResult{Err: err})
			continue
		}
		resolved = append(resolved, node)
	}
	ids := make([]*ua.ReadValueID, 0, min(len(resolved), p.maxNodes))
	for start := 0; start < len(resolved); {
		if err := ctx.Err(); err != nil {
			// No request was in flight when this deadline expired.
			fail(err, resolved[start:])
			return resolved[start].index
		}
		end := min(start+p.maxNodes, len(resolved))
		ids = ids[:0]
		for _, node := range resolved[start:end] {
			ids = append(ids, node.id)
		}
		r, err := p.wire.Read(ctx, &ua.ReadRequest{NodesToRead: ids, TimestampsToReturn: ua.TimestampsToReturnBoth})
		if errors.Is(err, ua.StatusBadTooManyOperations) && len(ids) > 1 {
			reportEndpointEvidence(parent, observe, EndpointResponded)
			p.maxNodes = max(1, len(ids)/2)
			continue
		}
		if err == nil && (r == nil || len(r.Results) != len(ids)) {
			err = fmt.Errorf("invalid OPC UA read response for %d nodes", len(ids))
		}
		if err != nil {
			reportEndpointFailure(parent, observe, err)
			p.Close()
			fail(err, resolved[start:])
			if start > 0 {
				// Give this chunk the full deadline on the next scan.
				return resolved[start].index
			}
			if end < len(resolved) {
				// A failed first chunk cannot keep all later nodes behind it.
				return resolved[end].index
			}
			return -1
		}
		reportEndpointEvidence(parent, observe, EndpointResponded)
		for i, dv := range r.Results {
			sample, sampleErr := sampleFromDataValue(dv)
			deliver(resolved[start+i].index, PollResult{Sample: sample, Err: sampleErr})
		}
		start = end
	}
	return -1
}
