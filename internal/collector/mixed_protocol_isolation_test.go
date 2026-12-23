package collector

import (
	"context"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"runtime"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/eclipse/paho.mqtt.golang/packets"
	"github.com/gopcua/opcua/server"
	"github.com/gopcua/opcua/ua"
)

// Opt-in loopback exercise. All points go through Sync and the normal driver;
// accepted observations are counted directly (sampling Latest can miss gaps).
// No endpoint is taken from the environment, including in the extended mode.
const mixedScan = 250 * time.Millisecond

type mixedLink struct {
	id, protocol, options                         string
	source                                        func(int) string
	ids                                           []string
	requests, suppressed, transitions, reconnects atomic.Int64
	generation                                    uint64
	subscription                                  bool
}
type mixedLinks map[string]*mixedLink

func (l mixedLinks) RecordConnectionState(id, state, _ string) {
	if c := l[id]; c != nil {
		c.transitions.Add(1)
		if state == "reconnecting" {
			c.reconnects.Add(1)
		}
	}
}

func mixedNumber(t *testing.T, key string, fallback, lo, hi int) int {
	t.Helper()
	s := os.Getenv(key)
	if s == "" {
		return fallback
	}
	n, e := strconv.Atoi(s)
	if e != nil || n < lo || n > hi {
		t.Fatalf("%s must be in [%d,%d]", key, lo, hi)
	}
	return n
}

// Set by the Linux-only PTY test helper. Other platforms keep the existing
// variants and explicitly reject a requested PTY run rather than skipping it.
var configureMixedPTY func(*testing.T, *mixedLink, int)

func TestMixedProtocolIsolation(t *testing.T) {
	mode := os.Getenv("MINISCADA_MIXED_SMOKE")
	if mode == "" {
		t.Skip("set MINISCADA_MIXED_SMOKE=short or full")
	}
	warm, window, recovery := time.Second, 4*time.Second, 3*time.Second
	if mode == "full" {
		warm, window, recovery = time.Minute, 5*time.Minute, 2*time.Minute
	} else if mode != "short" {
		t.Fatal("expected short or full")
	}
	links := mixedNumber(t, "MINISCADA_MIXED_LINKS", 5, 5, 100)
	points := mixedNumber(t, "MINISCADA_MIXED_POINTS", 500, links, 50000)
	if points%links != 0 || points/links > 1000 {
		t.Fatal("use equal groups of at most 1000 points")
	}
	per := points / links
	variant := os.Getenv("MINISCADA_MIXED_VARIANT")
	if variant == "" {
		variant = "poll"
	}
	withPTY := variant == "subscribe-pty"
	if withPTY && (links < 6 || configureMixedPTY == nil) {
		t.Fatal("subscribe-pty needs Linux and at least six links")
	}
	sub := variant == "subscribe" || withPTY
	if !sub && variant != "poll" {
		t.Fatal("expected poll, subscribe or subscribe-pty")
	}
	t.Setenv("ALL_PROXY", "")
	t.Setenv("all_proxy", "")
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	db := connectionTestDB(t, "mixed")
	defer db.Close()
	if _, err := db.Exec("DELETE FROM points; DELETE FROM connections"); err != nil {
		t.Fatal(err)
	}
	var fault atomic.Bool
	var epoch atomic.Int64
	epoch.Store(1)
	nodes := make(mixedLinks, links)
	ordered := make([]*mixedLink, links)
	var notify func()
	for i := 0; i < links; i++ {
		c := &mixedLink{id: fmt.Sprintf("mix%02d", i)}
		ordered[i], nodes[c.id] = c, c
		typ := "float64"
		switch i {
		case 0, 1:
			c.protocol, typ = "modbus_tcp", "int32"
			host, port, seen := fakeModbusServer(t, func(req modbusTestRequest) ([]uint16, byte) {
				n := c.requests.Add(1)
				if fault.Load() && (i == 0 || n%5 == 0) {
					c.suppressed.Add(1)
					return nil, 0
				}
				if req.function != 3 || req.quantity == 0 || int(req.address)+int(req.quantity) > per {
					return nil, 2
				}
				a := make([]uint16, req.quantity)
				for k := range a {
					a[k] = req.address + uint16(k) + 1
				}
				return a, 0
			})
			go func() {
				for {
					select {
					case <-ctx.Done():
						return
					case <-seen:
					}
				}
			}()
			c.options = fmt.Sprintf(`{"host":%q,"port":%d,"timeoutMs":150}`, host, port)
			c.source = func(j int) string {
				return fmt.Sprintf(`{"unit":1,"area":"holding","address":%d,"type":"uint16","order":"AB"}`, j)
			}
		case 2:
			c.protocol = "opcua"
			c.subscription = sub
			notify = mixedOPCUA(t, c, per, &epoch)
		case 3:
			c.protocol = "http"
			h := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				c.requests.Add(1)
				w.Header().Set("Content-Type", "application/json")
				fmt.Fprint(w, `{"v":31}`)
			}))
			defer h.Close()
			c.options = fmt.Sprintf(`{"url":%q,"method":"GET","timeoutMs":2000,"allowedCidrs":["127.0.0.1/32"],"allowInsecure":true}`, h.URL)
			c.source = func(_ int) string { return `{"jsonPath":"v"}` }
		default:
			if withPTY && i == 5 {
				typ = "int32"
				configureMixedPTY(t, c, per)
			} else if sub && i == 4 {
				c.protocol = "mqtt"
				c.subscription = true
				mixedBroker(t, c, &epoch)
			} else {
				c.protocol, c.options = "simulator", "{}"
				c.source = func(j int) string { return fmt.Sprintf(`{"kind":"constant","value":%d}`, j+1) }
			}
		}
		isolationTestConnection(t, db, c.id, c.id, c.protocol, c.options)
		for j := 0; j < per; j++ {
			id := fmt.Sprintf("%032x", i*per+j+1)
			isolationTestPoint(t, db, id, c.id, c.source(j), typ, "off")
			c.ids = append(c.ids, id)
		}
	}
	if _, err := db.Exec("UPDATE points SET scan_ms=?", mixedScan.Milliseconds()); err != nil {
		t.Fatal(err)
	}
	m := New()
	defer m.Close()
	m.AttachStateRecorder(nodes)
	if err := m.Sync(ctx, db); err != nil {
		t.Fatal(err)
	}
	for _, c := range ordered {
		c.generation = isolationGeneration(t, m, c.id)
	}
	t.Logf("variant=%s mode=%s links=%d configured=%d scan=%s seed=deterministic index order", variant, mode, links, points, mixedScan)
	allGood := func(since time.Time) {
		t.Helper()
		deadline := time.Now().Add(15 * time.Second)
		for {
			count := 0
			first := ""
			for _, c := range ordered {
				for j, s := range m.Latest(c.ids) {
					var valueOK bool
					switch c.protocol {
					case "modbus_tcp", "modbus_rtu":
						valueOK = fmt.Sprint(s.Value) == strconv.Itoa(j+1)
					case "opcua", "mqtt":
						valueOK = s.Value == float64(epoch.Load())
					case "http":
						valueOK = s.Value == float64(31)
					case "simulator":
						valueOK = s.Value == float64(j+1)
					}
					if s.Quality == qualityGood && s.ReceivedTime.After(since) && valueOK {
						count++
					} else if first == "" {
						first = fmt.Sprintf("%s/%d: %+v", c.id, j, s)
					}
				}
			}
			if count == points {
				t.Logf("fresh correct values %d/%d epoch=%d", count, points, epoch.Load())
				return
			}
			if time.Now().After(deadline) {
				t.Fatalf("fresh values %d/%d, first mismatch: %s; states=%v", count, points, first, m.States())
			}
			time.Sleep(25 * time.Millisecond)
		}
	}
	allGood(time.Time{})
	time.Sleep(warm)
	// Advance both subscription sources at each boundary. An unchanged cached
	// Good value alone cannot satisfy the progress check.
	phase := func(name string, d time.Duration, inject bool) []mixedStats {
		t.Helper()
		stats := make([]mixedStats, links)
		byPoint := make(map[string]*mixedPoint, points)
		for i, c := range ordered {
			s := &stats[i]
			s.begin(c, per)
			for j, id := range c.ids {
				byPoint[id] = &s.points[j]
			}
		}
		start := time.Now()
		m.AttachAlarmObservation(func(s Sample) {
			if p := byPoint[s.PointID]; p != nil && !s.ReceivedTime.Before(start) {
				p.record(s)
			}
		})
		fault.Store(inject)
		mark := epoch.Add(1)
		notify()
		time.Sleep(d)
		m.AttachAlarmObservation(nil) // synchronizes with the last callback under m.mu
		end := time.Now()
		for i, c := range ordered {
			s := &stats[i]
			s.finish(t, c, name, start, end)
			if isolationGeneration(t, m, c.id) != c.generation {
				t.Errorf("%s changed worker generation", c.id)
			}
			if !inject || i >= 2 {
				if s.coverage != per || s.bad != 0 {
					t.Errorf("%s %s: expected all %d points Good, observed %d points, %d non-Good", name, c.id, per, s.coverage, s.bad)
				}
				if c.subscription {
					for _, sample := range m.Latest(c.ids) {
						if sample.Quality != qualityGood || sample.Value != float64(mark) {
							t.Fatalf("%s %s did not deliver epoch %d: %+v", name, c.id, mark, sample)
						}
					}
				} else if s.minGood < 2 {
					t.Errorf("%s %s: at least one point stopped polling", name, c.id)
				}
			}
		}
		mixedResources(t, name)
		return stats
	}
	baseline := phase("baseline", window, false)
	during := phase("fault", window, true)
	if during[0].drops == 0 || during[1].drops == 0 || during[0].bad == 0 || m.States()[ordered[0].id] != "reconnecting" {
		t.Fatalf("missing injection evidence: withheld=%d,%d bad=%d states=%v", during[0].drops, during[1].drops, during[0].bad, m.States())
	}
	for i := 2; i < links; i++ {
		if ordered[i].subscription || baseline[i].p95 == 0 {
			continue
		}
		ratio := float64(during[i].p95) / float64(baseline[i].p95)
		t.Logf("%s fault/control p95=%.3f worst gap=%v", ordered[i].id, ratio, during[i].worst)
		if (mode == "full" && ratio > 1.2) || during[i].worst >= 3*mixedScan {
			t.Errorf("%s outside provisional isolation gate", ordered[i].id)
		}
	}
	fault.Store(false)
	after := time.Now()
	epoch.Add(1)
	notify()
	allGood(after)
	phase("recovery", recovery, false)
	start := time.Now()
	m.Close()
	elapsed := time.Since(start)
	if len(m.States()) != 0 || elapsed > 4*time.Second {
		t.Errorf("close %s states=%v", elapsed, m.States())
	}
	t.Logf("all workers closed in %v", elapsed)
	mixedResources(t, "closed")
}

type mixedPoint struct {
	good, bad   int
	first, last time.Time
	worst       time.Duration
	gaps        *mixedGaps
}

// One bounded histogram per link. The final bucket reports the actual
// maximum as an upper bound, even for a multi-second outage.
type mixedGaps struct {
	bins    [2001]int
	n       int
	maximum time.Duration
}

func (g *mixedGaps) add(delta time.Duration) {
	ms := (max(delta, 0) + time.Millisecond - 1) / time.Millisecond
	g.bins[min(int(ms), len(g.bins)-1)]++
	g.n++
	g.maximum = max(g.maximum, delta)
}

func TestMixedGapUpperBounds(t *testing.T) {
	var g mixedGaps
	if g.percentile(95) != 0 {
		t.Fatal("empty window")
	}
	for range 19 {
		g.add(250*time.Millisecond + time.Nanosecond)
	}
	g.add(4 * time.Second)
	if g.percentile(95) != 251*time.Millisecond || g.percentile(100) != 4*time.Second {
		t.Fatal("incorrect rank, rounding or overflow")
	}
	g.add(3 * time.Second)
	if g.percentile(95) != 4*time.Second {
		t.Fatal("overflow must use the observed upper bound")
	}
}

func (g *mixedGaps) percentile(percent int) time.Duration {
	rank := (g.n*percent + 99) / 100
	for i, n := range g.bins[:len(g.bins)-1] {
		rank -= n
		if rank <= 0 {
			return time.Duration(i) * time.Millisecond
		}
	}
	return g.maximum
}

func (p *mixedPoint) record(s Sample) {
	if s.Quality != qualityGood || s.Value == nil {
		p.bad++
		return
	}
	p.good++
	if p.last.IsZero() {
		p.first = s.ReceivedTime
	} else {
		delta := s.ReceivedTime.Sub(p.last)
		p.worst = max(p.worst, delta)
		if p.gaps != nil {
			p.gaps.add(delta)
		}
	}
	p.last = s.ReceivedTime
}

type mixedStats struct {
	points                                   []mixedPoint
	gaps                                     mixedGaps
	coverage, good, bad, minGood             int
	p95, worst                               time.Duration
	requests, drops, transitions, reconnects int64
}

func (s *mixedStats) begin(c *mixedLink, n int) {
	s.points = make([]mixedPoint, n)
	s.minGood = int(^uint(0) >> 1)
	for i := range s.points {
		s.points[i].gaps = &s.gaps
	}
	s.requests = c.requests.Load()
	s.drops = c.suppressed.Load()
	s.transitions = c.transitions.Load()
	s.reconnects = c.reconnects.Load()
}
func (s *mixedStats) finish(t *testing.T, c *mixedLink, name string, start, end time.Time) {
	for _, p := range s.points {
		s.good += p.good
		s.bad += p.bad
		s.minGood = min(s.minGood, p.good)
		if p.good == 0 {
			s.worst = end.Sub(start)
			continue
		}
		s.coverage++
		s.worst = max(s.worst, p.worst, p.first.Sub(start), end.Sub(p.last))
	}
	s.requests = c.requests.Load() - s.requests
	s.drops = c.suppressed.Load() - s.drops
	s.transitions = c.transitions.Load() - s.transitions
	s.reconnects = c.reconnects.Load() - s.reconnects
	p50 := s.gaps.percentile(50)
	s.p95 = s.gaps.percentile(95)
	t.Logf("%s %s/%s good=%d bad=%d coverage=%d all-point gaps=%d p50Upper=%v p95Upper=%v all-point max silence=%v requests=%d withheld=%d transitions=%d reconnecting=%d", name, c.id, c.protocol, s.good, s.bad, s.coverage, s.gaps.n, p50, s.p95, s.worst, s.requests, s.drops, s.transitions, s.reconnects)
}

func mixedResources(t *testing.T, phase string) {
	var mem runtime.MemStats
	runtime.ReadMemStats(&mem)
	t.Logf("%s heap=%d goroutines=%d", phase, mem.HeapAlloc, runtime.NumGoroutine())
	if runtime.GOOS != "linux" {
		return
	}
	status, err := os.ReadFile("/proc/self/status")
	if err != nil {
		return
	}
	// /proc/self/stat fields 14 and 15 are cumulative CPU ticks, not wall time.
	if data, e := os.ReadFile("/proc/self/stat"); e == nil {
		_, rest, found := strings.Cut(string(data), ") ")
		if fields := strings.Fields(rest); found && len(fields) > 12 {
			t.Logf("%s CPU ticks user=%s system=%s", phase, fields[11], fields[12])
		}
	}
	fds, err := os.ReadDir("/proc/self/fd")
	if err != nil {
		return
	}
	sockets := 0
	for _, f := range fds {
		target, _ := os.Readlink("/proc/self/fd/" + f.Name())
		if strings.HasPrefix(target, "socket:[") {
			sockets++
		}
	}
	for _, line := range strings.Split(string(status), "\n") {
		if strings.HasPrefix(line, "VmRSS:") {
			t.Logf("%s %s fd=%d sockets=%d", phase, line, len(fds), sockets)
		}
	}
}

func mixedOPCUA(t *testing.T, c *mixedLink, n int, epoch *atomic.Int64) func() {
	t.Helper()
	port := freeTCPPort(t)
	s := server.New(server.EndPoint("127.0.0.1", port), server.EnableSecurity("None", ua.MessageSecurityModeNone), server.EnableAuthMode(ua.UserTokenTypeAnonymous))
	ns := server.NewNodeNameSpace(s, "urn:mixed-protocol")
	ids := make([]*ua.NodeID, n)
	for j := range ids {
		name := fmt.Sprintf("Tag%d", j)
		ids[j] = ua.NewStringNodeID(ns.ID(), name)
		ns.AddNode(server.NewVariableNode(ids[j], name, func() *ua.DataValue {
			c.requests.Add(1)
			return &ua.DataValue{EncodingMask: ua.DataValueValue | ua.DataValueStatusCode, Value: ua.MustVariant(float64(epoch.Load())), Status: ua.StatusOK}
		}))
	}
	if err := s.Start(context.Background()); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { s.Close() })
	mode := "poll"
	if c.subscription {
		mode = "subscription"
	}
	c.options = fmt.Sprintf(`{"endpoint":"opc.tcp://127.0.0.1:%d","timeoutMs":2000,"allowInsecure":true,"sampleMode":%q}`, port, mode)
	c.source = func(j int) string {
		return fmt.Sprintf(`{"namespaceUri":"urn:mixed-protocol","identifier":"s=Tag%d"}`, j)
	}
	return func() {
		if c.subscription {
			for _, id := range ids {
				s.ChangeNotification(id)
			}
		}
	}
}

// One synthetic source feeds all MQTT bindings at a deterministic cadence.
// This is a single-session fixture, not a production broker or a reconnect test.
func mixedBroker(t *testing.T, c *mixedLink, epoch *atomic.Int64) {
	t.Helper()
	ln, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	stop, done := make(chan struct{}), make(chan struct{})
	t.Cleanup(func() { close(stop); _ = ln.Close(); <-done })
	c.options = fmt.Sprintf(`{"broker":"tcp://%s","timeoutMs":2000,"allowInsecure":true,"qos":0}`, ln.Addr())
	c.source = func(_ int) string { return `{"topic":"fixture/value","jsonPath":"v"}` }
	go func() {
		defer close(done)
		conn, e := ln.Accept()
		if e != nil {
			return
		}
		defer conn.Close()
		_ = conn.SetDeadline(time.Now().Add(5 * time.Second))
		raw, e := packets.ReadPacket(conn)
		if e != nil {
			return
		}
		if _, ok := raw.(*packets.ConnectPacket); !ok {
			return
		}
		if packets.NewControlPacket(packets.Connack).Write(conn) != nil {
			return
		}
		raw, e = packets.ReadPacket(conn)
		if e != nil {
			return
		}
		sub, ok := raw.(*packets.SubscribePacket)
		if !ok || len(sub.Topics) != 1 || sub.Topics[0] != "fixture/value" {
			return
		}
		ack := packets.NewControlPacket(packets.Suback).(*packets.SubackPacket)
		ack.MessageID, ack.ReturnCodes = sub.MessageID, sub.Qoss
		if ack.Write(conn) != nil {
			return
		}
		_ = conn.SetReadDeadline(time.Time{})
		// Read keepalives separately, but serialize all outbound packets.
		ping := make(chan struct{}, 1)
		disconnected := make(chan struct{})
		go func() {
			defer close(disconnected)
			for {
				p, err := packets.ReadPacket(conn)
				if err != nil {
					return
				}
				if _, ok := p.(*packets.PingreqPacket); ok {
					select {
					case ping <- struct{}{}:
					case <-stop:
						return
					}
				}
			}
		}()
		defer func() { _ = conn.Close(); <-disconnected }()
		tick := time.NewTicker(mixedScan)
		defer tick.Stop()
		for {
			var packet packets.ControlPacket
			select {
			case <-stop:
				return
			case <-disconnected:
				return
			case <-ping:
				packet = packets.NewControlPacket(packets.Pingresp)
			case <-tick.C:
				p := packets.NewControlPacket(packets.Publish).(*packets.PublishPacket)
				p.TopicName, p.Payload = "fixture/value", []byte(fmt.Sprintf(`{"v":%d}`, epoch.Load()))
				packet = p
				c.requests.Add(1)
			}
			_ = conn.SetWriteDeadline(time.Now().Add(2 * time.Second))
			if packet.Write(conn) != nil {
				return
			}
		}
	}()
}
