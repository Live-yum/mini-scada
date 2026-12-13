package transport

import (
	"context"
	"log/slog"
	"sync"
	"time"

	"mini-scada/internal/alarm"
	"mini-scada/internal/collector"
)

type alarmRuntime struct {
	dispatch   *alarm.Dispatcher
	points     sync.Map
	endpointMu sync.Mutex
	endpoints  map[endpointIdentity]endpointLast
}

func (a *alarmRuntime) watch(id string) { a.points.Store(id, struct{}{}) }

type endpointIdentity struct {
	protocol alarm.EndpointProtocol
	id       string
}
type endpointLast struct {
	known bool
	up    bool
}

func (a *alarmRuntime) watchEndpointLink(protocol alarm.EndpointProtocol, id string) {
	if id == "" {
		return
	}
	a.endpointMu.Lock()
	defer a.endpointMu.Unlock()
	if a.endpoints == nil {
		a.endpoints = make(map[endpointIdentity]endpointLast)
	}
	// Allow the next real observation for a newly registered rule, even if the
	// endpoint has not changed since a different rule was evaluated.
	a.endpoints[endpointIdentity{protocol, id}] = endpointLast{}
}
func (a *alarmRuntime) offerEndpointLink(protocol alarm.EndpointProtocol, id string, at time.Time, up bool) {
	a.endpointMu.Lock()
	defer a.endpointMu.Unlock()
	key := endpointIdentity{protocol, id}
	last, watched := a.endpoints[key]
	if !watched || (last.known && last.up == up) {
		return
	}
	if a.dispatch.OfferEndpointLink(alarm.EndpointLinkObservation{Protocol: protocol, ConnectionID: id, At: at, Up: up}) {
		a.endpoints[key] = endpointLast{known: true, up: up}
	}
}
func (a *alarmRuntime) offer(s collector.Sample) {
	if _, enabled := a.points.Load(s.PointID); !enabled {
		return
	}
	a.dispatch.Offer(alarm.PointObservation{PointID: s.PointID, At: s.ReceivedTime, Quality: s.Quality, Value: s.Value, FreshnessExpired: s.FreshnessExpired})
}

func (s *server) startAlarmRuntime(ctx context.Context) error {
	dispatch, err := alarm.NewDispatcher(alarm.Store{DB: s.db}, 1024)
	if err != nil {
		return err
	}
	r := &alarmRuntime{dispatch: dispatch}
	rows, err := s.db.QueryContext(ctx, `SELECT DISTINCT CASE WHEN r.endpoint_link<>'' THEN p.connection_id ELSE p.id END,r.endpoint_link
 FROM alarm_rules r JOIN points p ON p.id=r.point_id WHERE p.archived=0`)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var id string
		var protocol alarm.EndpointProtocol
		if err = rows.Scan(&id, &protocol); err != nil {
			return err
		}
		if protocol != "" {
			r.watchEndpointLink(protocol, id)
		} else {
			r.watch(id)
		}
	}
	if err = rows.Err(); err != nil {
		return err
	}
	if err = rows.Close(); err != nil {
		return err
	}
	s.alarms = r
	s.collector.AttachAlarmObservation(r.offer)
	s.collector.AttachMQTTAlarmLink(func(id string, at time.Time, up bool) { r.offerEndpointLink(alarm.EndpointMQTT, id, at, up) })
	s.collector.AttachModbusTCPAlarmLink(func(id string, at time.Time, up bool) { r.offerEndpointLink(alarm.EndpointModbusTCP, id, at, up) })
	s.collector.AttachOPCUAAlarmLink(func(id string, at time.Time, up bool) { r.offerEndpointLink(alarm.EndpointOPCUA, id, at, up) })
	s.backgroundWG.Add(1)
	go func() {
		defer s.backgroundWG.Done()
		if err := dispatch.Run(ctx); err != nil && ctx.Err() == nil {
			slog.Warn("alarm observation stopped")
		}
	}()
	return nil
}
