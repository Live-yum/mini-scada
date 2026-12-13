package alarm

import (
	"context"
	"time"
)

const maxEndpointLinkRules = 128

type EndpointProtocol string

const (
	EndpointMQTT      EndpointProtocol = "mqtt"
	EndpointModbusTCP EndpointProtocol = "modbus_tcp"
	EndpointOPCUA     EndpointProtocol = "opcua"
)

func (c Comparator) EndpointProtocol() EndpointProtocol {
	switch c {
	case MQTTLink:
		return EndpointMQTT
	case ModbusTCPLink:
		return EndpointModbusTCP
	case OPCUALink:
		return EndpointOPCUA
	default:
		return ""
	}
}

func (p EndpointProtocol) valid() bool {
	return p == EndpointMQTT || p == EndpointModbusTCP || p == EndpointOPCUA
}

// EndpointLinkObservation describes a protocol exchange, never a point value,
// freshness timeout, value decoding, or an intentional connection stop.
type EndpointLinkObservation struct {
	Protocol     EndpointProtocol
	ConnectionID string
	At           time.Time
	Up           bool
}

func (s Store) ObserveEndpointLink(ctx context.Context, link EndpointLinkObservation) ([]Event, error) {
	if !link.Protocol.valid() || !persistentID.MatchString(link.ConnectionID) || !validObservationTime(link.At) {
		return nil, ErrAlarmInput
	}
	return s.observeMatching(ctx, Sample{At: link.At.UTC(), EndpointUp: &link.Up}, maxEndpointLinkRules, `
 SELECT r.id FROM connections c JOIN points p ON p.connection_id=c.id
 JOIN alarm_rules r ON r.point_id=p.id AND r.endpoint_link=c.protocol
 WHERE c.id=? AND c.protocol=? AND c.enabled=1 AND p.enabled=1 AND p.archived=0
 AND r.enabled=1 AND r.effective_from_ns<=? ORDER BY r.id LIMIT ?`, link.ConnectionID, link.Protocol, link.At.UnixNano(), maxEndpointLinkRules+1)
}
