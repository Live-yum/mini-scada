package opcua

import (
	"context"
	"errors"
	"io"
	"net"

	"github.com/gopcua/opcua/ua"
)

// EndpointEvidence is about an OPC UA session/exchange, never about a
// particular node, source quality, credential rejection or operator stop.
type EndpointEvidence uint8

const (
	EndpointUnobserved EndpointEvidence = iota
	EndpointResponded
	EndpointUnavailable
)

func reportEndpointEvidence(ctx context.Context, observe func(EndpointEvidence), evidence EndpointEvidence) {
	if observe != nil && ctx.Err() == nil && evidence != EndpointUnobserved {
		observe(evidence)
	}
}

func reportEndpointFailure(ctx context.Context, observe func(EndpointEvidence), err error) {
	if err == nil || observe == nil || ctx.Err() != nil {
		return
	}
	var netErr net.Error
	if errors.As(err, &netErr) || errors.Is(err, io.EOF) || errors.Is(err, io.ErrUnexpectedEOF) || errors.Is(err, net.ErrClosed) ||
		errors.Is(err, ua.StatusBadTimeout) || errors.Is(err, ua.StatusBadConnectionClosed) ||
		errors.Is(err, ua.StatusBadSecureChannelClosed) || errors.Is(err, ua.StatusBadServerNotConnected) {
		observe(EndpointUnavailable)
	}
	// Unknown or application-level failures do not constitute a disconnect.
	// In particular, BadNoCommunication can mean an upstream data source.
}
