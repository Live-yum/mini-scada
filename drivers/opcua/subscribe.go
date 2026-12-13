package opcua

import (
	"context"
	"errors"
	"fmt"
	"time"

	client "github.com/gopcua/opcua"
	"github.com/gopcua/opcua/ua"
)

// statusQuality maps an OPC UA status code to the platform quality vocabulary.
// Bad and Uncertain severities are preserved even if the notification carries a
// value; only Good (including informational Good codes) becomes "good".
func statusQuality(status ua.StatusCode) string {
	switch {
	case uint32(status)&0x80000000 != 0:
		return "bad"
	case uint32(status)&0x40000000 != 0:
		return "uncertain"
	default:
		return "good"
	}
}

// SubscriptionSample delivers one monitored-item notification. Index matches the
// order of the sources passed to Subscribe; Err means the value was present but
// could not be converted to a supported scalar.
type SubscriptionSample struct {
	Index  int
	Sample Sample
	Err    error
}

// VerificationResult delivers the outcome of one periodic read-only
// verification of one monitored node. Sample carries the real receive and source
// timestamps of the read response: verification never fabricates a timestamp and
// never pretends an unchanged value was a new notification.
type VerificationResult struct {
	Index  int
	Sample Sample
	// Err is a node-level conversion error. The read request itself succeeded, so
	// the subscription link is healthy.
	Err error
}

// defaultSubscriptionVerifyInterval is the read-only node verification period
// used by SubscribeWithVerification when the caller does not configure one.
const defaultSubscriptionVerifyInterval = time.Second

// Subscribe opens one read-only monitored subscription. It never calls a write
// service: node/namespace reads and CreateSubscription/CreateMonitoredItems are
// the only server interactions. The callback is invoked from the subscription
// goroutine and must not block; the connection stays open until ctx is done or
// the subscription fails, then the caller (collector) restarts it.
func Subscribe(ctx context.Context, o Options, credentials *Credentials, sources []Source, onSample func(SubscriptionSample)) error {
	return subscribe(ctx, o, credentials, sources, 0, onSample, nil, nil)
}

// SubscribeWithVerification opens the same read-only monitored subscription as
// Subscribe and additionally verifies it with a periodic read of every monitored
// node on the same session. A change subscription only reports DataChange
// notifications, so without a verification a perfectly healthy constant value is
// indistinguishable from a dead link. The verification supplies the missing
// evidence ("the node is still readable, the value really did not change") while
// keeping the real sample timestamps untouched; unchanged values are still
// delivered to onVerify so the caller can refresh its internal freshness anchor.
//
// onSample receives DataChange notifications. onVerify receives read-only
// verification results. The returned error is non-nil when the subscription or
// the verification is no longer usable (connection loss, session failure, a
// monitored node that no longer resolves after a namespace change) and the
// caller should reconnect and take a fresh snapshot.
func SubscribeWithVerification(ctx context.Context, o Options, credentials *Credentials, sources []Source, onSample func(SubscriptionSample), onVerify func(VerificationResult)) error {
	return SubscribeWithEndpointEvidence(ctx, o, credentials, sources, onSample, onVerify, nil)
}

// SubscribeWithEndpointEvidence adds separate authenticated session/transport
// evidence. Local validation, server point statuses and cancellation are not
// passed to the observer as disconnects.
func SubscribeWithEndpointEvidence(ctx context.Context, o Options, credentials *Credentials, sources []Source, onSample func(SubscriptionSample), onVerify func(VerificationResult), observe func(EndpointEvidence)) error {

	interval := time.Duration(o.SubscriptionVerifyMS) * time.Millisecond
	if interval <= 0 {
		interval = defaultSubscriptionVerifyInterval
	}
	return subscribe(ctx, o, credentials, sources, interval, onSample, onVerify, observe)
}

func subscribe(ctx context.Context, o Options, credentials *Credentials, sources []Source, verifyInterval time.Duration, onSample func(SubscriptionSample), onVerify func(VerificationResult), observe func(EndpointEvidence)) (result error) {
	if e := ValidateOptions(o); e != nil {
		return e
	}
	if e := validCredentials(o, credentials); e != nil {
		return e
	}
	if len(sources) < 1 || len(sources) > 1000 {
		return errors.New("subscription requires 1..1000 sources")
	}
	for _, s := range sources {
		if e := ValidateSource(s); e != nil {
			return e
		}
	}
	connectCtx, cancelConnect := context.WithTimeout(ctx, time.Duration(o.TimeoutMS)*time.Millisecond)
	defer cancelConnect()
	c, e := newClient(o, credentials)
	if e != nil {
		return e
	}
	defer func() { reportEndpointFailure(ctx, observe, result) }()
	if e = c.Connect(connectCtx); e != nil {
		return e
	}
	reportEndpointEvidence(ctx, observe, EndpointResponded)
	defer func() {
		closeCtx, cancel := context.WithTimeout(context.Background(), time.Second)
		defer cancel()
		_ = c.Close(closeCtx)
	}()
	namespaces, e := serverNamespaces(connectCtx, c)
	if e != nil {
		return e
	}
	index := map[string]uint16{}
	for i, uri := range namespaces {
		if i <= 65535 {
			index[uri] = uint16(i)
		}
	}
	nodes := make([]*ua.NodeID, len(sources))
	items := make([]*ua.MonitoredItemCreateRequest, len(sources))
	for i, source := range sources {
		ns, ok := index[source.NamespaceURI]
		if !ok {
			return errors.New("namespace URI not found")
		}
		node, e := ua.ParseNodeID(source.Identifier)
		if e != nil {
			return e
		}
		if e = node.SetNamespace(ns); e != nil {
			return e
		}
		nodes[i] = node
		items[i] = client.NewMonitoredItemCreateRequestWithDefaults(node, ua.AttributeIDValue, uint32(i+1))
	}
	notifications := make(chan *client.PublishNotificationData, 64)
	sub, e := c.Subscribe(ctx, &client.SubscriptionParameters{Interval: time.Second}, notifications)
	if e != nil {
		return e
	}
	defer func() {
		closeCtx, cancel := context.WithTimeout(context.Background(), time.Second)
		defer cancel()
		_ = sub.Cancel(closeCtx)
	}()
	response, e := sub.Monitor(ctx, ua.TimestampsToReturnBoth, items...)
	if e != nil {
		return e
	}
	if response == nil || len(response.Results) != len(items) {
		return errors.New("invalid monitored item response")
	}
	for i, result := range response.Results {
		if result == nil || result.StatusCode != ua.StatusOK {
			return errors.New("monitored item rejected: " + sources[i].Identifier)
		}
	}

	// Start the read-only verification only after the monitored items exist. It
	// performs one immediate read (the reconnect snapshot) and then repeats every
	// verifyInterval. A failing read request or a node whose identity no longer
	// resolves terminates the subscription so the caller rebuilds it from the
	// server's current namespace table instead of trusting stale node indexes.
	var verifyErrs chan error
	if verifyInterval > 0 && onVerify != nil {
		verifyCtx, cancelVerify := context.WithCancel(ctx)
		verifyErrs = make(chan error, 1)
		verifyDone := make(chan struct{})
		go func() {
			defer close(verifyDone)
			verifyLoop(verifyCtx, c, nodes, expectedNamespaceIndex(sources, index), time.Duration(o.TimeoutMS)*time.Millisecond, verifyInterval, onVerify, verifyErrs)
		}()
		defer func() {
			cancelVerify()
			<-verifyDone
		}()
	}

	for {
		select {
		case <-ctx.Done():
			return nil
		case err := <-verifyErrs:
			return fmt.Errorf("OPC UA read-only subscription verification failed: %w", err)
		case note, ok := <-notifications:
			if !ok {
				return errors.New("OPC UA subscription closed")
			}
			if note.Error != nil {
				return note.Error
			}
			change, ok := note.Value.(*ua.DataChangeNotification)
			if !ok || change == nil {
				continue
			}
			for _, item := range change.MonitoredItems {
				if item == nil || int(item.ClientHandle) < 1 || int(item.ClientHandle) > len(sources) {
					continue
				}
				idx := int(item.ClientHandle) - 1
				// A valid status notification can omit the Variant. Decode it the
				// same way as read results so quality survives without a value.
				sample, err := sampleFromDataValue(item.Value)
				onSample(SubscriptionSample{Index: idx, Sample: sample, Err: err})
			}
		}
	}
}

// expectedNamespaceIndex maps every namespace URI used by a monitored node to
// the index it was resolved to for this subscription.
func expectedNamespaceIndex(sources []Source, index map[string]uint16) map[string]uint16 {
	out := make(map[string]uint16, len(sources))
	for _, source := range sources {
		if ns, ok := index[source.NamespaceURI]; ok {
			out[source.NamespaceURI] = ns
		}
	}
	return out
}

// maxVerifyNodesPerRead bounds one verification Read request. Servers only have
// to accept small batches (MaxNodesPerRead and MaxMessageSize differ), so an
// oversized batch would surface as a request error and be mistaken for a dead
// link.
const maxVerifyNodesPerRead = 128

// namespaceArrayNodeID is the Server_NamespaceArray variable (i=2255).
var namespaceArrayNodeID = ua.NewNumericNodeID(0, 2255)

// verifyLoop periodically reads every monitored node on the subscription's own
// session. The first read runs immediately after the monitored items are
// created, so a reconnected subscription publishes a snapshot of the current
// server state before the first tick.
func verifyLoop(ctx context.Context, c *client.Client, nodes []*ua.NodeID, expectedNamespaceIndex map[string]uint16, timeout, interval time.Duration, onVerify func(VerificationResult), errCh chan<- error) {
	if err := verifyNodes(ctx, c, nodes, expectedNamespaceIndex, timeout, onVerify); err != nil {
		deliverVerificationError(errCh, err)
		return
	}
	ticker := time.NewTicker(interval)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			if err := verifyNodes(ctx, c, nodes, expectedNamespaceIndex, timeout, onVerify); err != nil {
				deliverVerificationError(errCh, err)
				return
			}
		}
	}
}

// deliverVerificationError publishes one fatal verification error without
// blocking: the subscription loop is the only consumer and is about to return.
func deliverVerificationError(errCh chan<- error, err error) {
	select {
	case errCh <- err:
	default:
	}
}

// verifyNodes performs one bounded, batched read of every monitored node. The
// first batch also re-reads the server namespace array: a renumbered namespace
// table invalidates every resolved numeric node id even when a read of the old
// id still succeeds, so it must rebuild the subscription from the URIs.
func verifyNodes(ctx context.Context, c *client.Client, nodes []*ua.NodeID, expectedNamespaceIndex map[string]uint16, timeout time.Duration, onVerify func(VerificationResult)) error {
	readCtx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	for start := 0; start < len(nodes); start += maxVerifyNodesPerRead {
		end := start + maxVerifyNodesPerRead
		if end > len(nodes) {
			end = len(nodes)
		}
		probeNamespaces := start == 0
		offset := 0
		if probeNamespaces {
			offset = 1
		}
		ids := make([]*ua.ReadValueID, offset+end-start)
		if probeNamespaces {
			ids[0] = &ua.ReadValueID{NodeID: namespaceArrayNodeID, AttributeID: ua.AttributeIDValue}
		}
		for i := start; i < end; i++ {
			ids[offset+i-start] = &ua.ReadValueID{NodeID: nodes[i], AttributeID: ua.AttributeIDValue}
		}
		response, err := c.Read(readCtx, &ua.ReadRequest{NodesToRead: ids, TimestampsToReturn: ua.TimestampsToReturnBoth})
		if err != nil {
			return err
		}
		if response == nil || len(response.Results) != len(ids) {
			return errors.New("invalid OPC UA verification read response")
		}
		if probeNamespaces {
			if err := namespacesUnchanged(response.Results[0], expectedNamespaceIndex); err != nil {
				return err
			}
		}
		for i := start; i < end; i++ {
			value := response.Results[offset+i-start]
			if nodeIdentityLost(value) {
				// The monitored node reference itself is invalid now (for example the
				// server restarted with a different namespace table). Reconnecting and
				// resolving the namespace URI again is the only correct recovery.
				return fmt.Errorf("monitored node %s no longer resolves: %v", nodes[i], value.Status)
			}
			sample, sampleErr := sampleFromDataValue(value)
			onVerify(VerificationResult{Index: i, Sample: sample, Err: sampleErr})
		}
	}
	return nil
}

// namespacesUnchanged verifies that every namespace URI used by a monitored node
// still resolves to the same index as when the subscription was created. A
// renumbering or replacement invalidates the numeric node ids even when the old
// id happens to resolve to another node. The check is best effort: a server that
// does not expose the array (or returns a non-string value) leaves the verdict to
// the per-node identity checks.
func namespacesUnchanged(value *ua.DataValue, expected map[string]uint16) error {
	if value == nil || value.Value == nil || len(expected) == 0 {
		return nil
	}
	actual, ok := value.Value.Value().([]string)
	if !ok || len(actual) == 0 {
		return nil
	}
	positions := make(map[string]uint16, len(actual))
	for i, uri := range actual {
		if _, seen := positions[uri]; !seen && i <= 65535 {
			positions[uri] = uint16(i)
		}
	}
	for uri, want := range expected {
		got, ok := positions[uri]
		if !ok {
			return fmt.Errorf("server namespace %q no longer exists", uri)
		}
		if got != want {
			return fmt.Errorf("server namespace %q moved from index %d to %d", uri, want, got)
		}
	}
	return nil
}

// nodeIdentityLost reports a read status which means the monitored node
// reference is no longer valid, as opposed to a device that reports a bad value.
func nodeIdentityLost(value *ua.DataValue) bool {
	if value == nil {
		return true
	}
	switch value.Status {
	case ua.StatusBadNodeIDUnknown, ua.StatusBadNoMatch, ua.StatusBadAttributeIDInvalid:
		return true
	}
	return false
}

// sampleFromDataValue converts one read result into a Sample, preserving the
// server timestamp and status. A missing value is a node-level error, not a link
// failure: the read round-trip itself succeeded.
func sampleFromDataValue(value *ua.DataValue) (Sample, error) {
	if value == nil {
		return Sample{}, errors.New("empty OPC UA read result")
	}
	sample := Sample{Received: time.Now().UTC(), SourceTime: value.SourceTimestamp.UTC(),
		RawQuality: value.Status.Error(), Quality: statusQuality(value.Status)}
	if value.Value == nil {
		return sample, errors.New("empty OPC UA value: " + value.Status.Error())
	}
	raw := value.Value.Value()
	converted, err := scalar(raw)
	sample.Value = converted
	sample.ValueType = scalarType(raw)
	return sample, err
}
