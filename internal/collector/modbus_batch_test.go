package collector

import (
	"context"
	"database/sql"
	"encoding/binary"
	"fmt"
	"io"
	"net"
	"os"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"mini-scada/drivers/modbus"
	_ "modernc.org/sqlite"
)

func modbusPoint(address uint16, typ string) modbus.Point {
	order := "AB"
	if typ == "int32" || typ == "int64" {
		order = "ABCD"
	}
	return modbus.Point{Unit: 1, Area: "holding", Address: address, Type: typ, Order: order}
}

type modbusTestRequest struct {
	unit     byte
	function byte
	address  uint16
	quantity uint16
}

func fakeModbusServer(t *testing.T, respond func(modbusTestRequest) ([]uint16, byte)) (string, int, <-chan modbusTestRequest) {
	t.Helper()
	ln, e := net.Listen("tcp", "127.0.0.1:0")
	if e != nil {
		t.Fatal(e)
	}
	t.Cleanup(func() { _ = ln.Close() })
	requests := make(chan modbusTestRequest, 256)
	go func() {
		for {
			conn, e := ln.Accept()
			if e != nil {
				return
			}
			go func(c net.Conn) {
				defer c.Close()
				_ = c.SetDeadline(time.Now().Add(10 * time.Second))
				for {
					header := make([]byte, 7)
					if _, e := io.ReadFull(c, header); e != nil {
						return
					}
					length := int(binary.BigEndian.Uint16(header[4:6]))
					if length < 2 || length > 260 {
						return
					}
					pdu := make([]byte, length-1)
					if _, e := io.ReadFull(c, pdu); e != nil {
						return
					}
					req := modbusTestRequest{unit: header[6], function: pdu[0]}
					if len(pdu) >= 5 {
						req.address = binary.BigEndian.Uint16(pdu[1:3])
						req.quantity = binary.BigEndian.Uint16(pdu[3:5])
					}
					requests <- req
					regs, exception := respond(req)
					if regs == nil && exception == 0 {
						continue
					} // test simulator suppresses reply
					var body []byte
					if exception != 0 {
						body = []byte{req.function | 0x80, exception}
					} else {
						body = []byte{req.function, byte(len(regs) * 2)}
						for _, r := range regs {
							body = append(body, byte(r>>8), byte(r))
						}
					}
					response := make([]byte, 7+len(body))
					copy(response[:2], header[:2])
					binary.BigEndian.PutUint16(response[4:6], uint16(1+len(body)))
					response[6] = header[6]
					copy(response[7:], body)
					if _, e := c.Write(response); e != nil {
						return
					}
				}
			}(conn)
		}
	}()
	host, portText, _ := net.SplitHostPort(ln.Addr().String())
	port, _ := strconv.Atoi(portText)
	return host, port, requests
}

func modbusTestDB(t *testing.T, name, host string, port int, addresses []uint16) *sql.DB {
	t.Helper()
	db, e := sql.Open("sqlite", "file:collector-"+name+"?mode=memory&cache=shared&_pragma=foreign_keys(1)")
	if e != nil {
		t.Fatal(e)
	}
	db.SetMaxOpenConns(1)
	ddl, e := os.ReadFile("../../migrations/001_init.sql")
	if e != nil {
		t.Fatal(e)
	}
	if _, e = db.Exec(strings.TrimPrefix(string(ddl), "\ufeff")); e != nil {
		t.Fatal(e)
	}
	options := fmt.Sprintf(`{"host":%q,"port":%d,"timeoutMs":1000}`, host, port)
	if _, e = db.Exec(`INSERT INTO connections(id,name,protocol,enabled,options_json,created_ms,updated_ms) VALUES('c','Modbus','modbus_tcp',1,?,0,0)`, options); e != nil {
		t.Fatal(e)
	}
	for i, address := range addresses {
		source := fmt.Sprintf(`{"unit":1,"area":"holding","address":%d,"type":"uint16","order":"AB"}`, address)
		id := fmt.Sprintf("0000000000000000000000000000000%d", i+1)
		key := fmt.Sprintf("1/holding/%d/uint16/AB", address)
		if _, e = db.Exec(`INSERT INTO points(id,connection_id,code,name,source_key,source_json,type,scan_ms,history_mode,history_ms,created_ms,updated_ms) VALUES(?,?,?,?,?,?,?,50,'off',1000,0,0)`, id, "c", fmt.Sprintf("P%d", i), fmt.Sprintf("Point %d", i), key, source, "int32"); e != nil {
			t.Fatal(e)
		}
	}
	return db
}

func waitForValue(t *testing.T, m *Manager, id string, want any) {
	t.Helper()
	deadline := time.Now().Add(4 * time.Second)
	for time.Now().Before(deadline) {
		v := m.Latest([]string{id})[0]
		if v.Quality == "good" && v.Value == want {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatalf("point %s did not reach %v: %+v", id, want, m.Latest([]string{id})[0])
}

func TestModbusDuePointsShareOneBlockRead(t *testing.T) {
	host, port, requests := fakeModbusServer(t, func(r modbusTestRequest) ([]uint16, byte) {
		regs := make([]uint16, r.quantity)
		for i := range regs {
			regs[i] = (r.address + uint16(i)) * 10
		}
		return regs, 0
	})
	db := modbusTestDB(t, "batch", host, port, []uint16{10, 11, 12})
	defer db.Close()
	m := New()
	defer m.Close()
	if e := m.Sync(context.Background(), db); e != nil {
		t.Fatal(e)
	}
	waitForValue(t, m, "00000000000000000000000000000001", int32(100))
	waitForValue(t, m, "00000000000000000000000000000002", int32(110))
	waitForValue(t, m, "00000000000000000000000000000003", int32(120))
	// The first cycle must have merged the three adjacent registers into one
	// read-only request instead of three.
	select {
	case req := <-requests:
		if req.function != 3 || req.address != 10 || req.quantity != 3 {
			t.Fatalf("first request = %+v, want one holding read of 10..12", req)
		}
	case <-time.After(time.Second):
		t.Fatal("no request observed")
	}
}

func TestModbusBlockFailureFallsBackPerPoint(t *testing.T) {
	host, port, _ := fakeModbusServer(t, func(r modbusTestRequest) ([]uint16, byte) {
		// Any merged block is rejected as an illegal address range; the single
		// address 11 then fails on its own. Neighbours must stay good.
		if r.quantity > 1 || r.address == 11 {
			return nil, 2
		}
		return []uint16{r.address * 10}, 0
	})
	db := modbusTestDB(t, "fallback", host, port, []uint16{10, 11, 12})
	defer db.Close()
	m := New()
	defer m.Close()
	if e := m.Sync(context.Background(), db); e != nil {
		t.Fatal(e)
	}
	waitForValue(t, m, "00000000000000000000000000000001", int32(100))
	waitForValue(t, m, "00000000000000000000000000000003", int32(120))
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		v := m.Latest([]string{"00000000000000000000000000000002"})[0]
		if v.Quality == "bad" {
			if v.Value != nil {
				t.Fatalf("bad point kept a value: %+v", v)
			}
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatal("failing neighbour did not become bad")
}

func TestSortedModbusRegisterGroups(t *testing.T) {
	groups := map[modbusRegisterGroup][]point{
		{unit: 2, area: "holding"}: {},
		{unit: 1, area: "input"}:   {},
		{unit: 1, area: "holding"}: {},
		{unit: 2, area: "input"}:   {},
	}
	want := []modbusRegisterGroup{
		{unit: 1, area: "holding"},
		{unit: 1, area: "input"},
		{unit: 2, area: "holding"},
		{unit: 2, area: "input"},
	}
	for attempt := 0; attempt < 20; attempt++ {
		got := sortedModbusRegisterGroups(groups)
		if len(got) != len(want) {
			t.Fatalf("group count = %d, want %d", len(got), len(want))
		}
		for i := range want {
			if got[i] != want[i] {
				t.Fatalf("group order = %v, want %v", got, want)
			}
		}
	}
}

func TestExpectedModbusPointType(t *testing.T) {
	cases := []struct {
		source, want string
	}{
		{"bool", "bool"},
		{"int16", "int32"},
		{"uint16", "int32"},
		{"int32", "int32"},
		{"uint32", "int64"},
		{"int64", "int64"},
		{"float32", "float32"},
		{"float64", "float64"},
		{"string", ""},
		{"", ""},
	}
	for _, tc := range cases {
		if got := expectedModbusPointType(tc.source); got != tc.want {
			t.Errorf("expectedModbusPointType(%q) = %q, want %q", tc.source, got, tc.want)
		}
	}
	if modbusTypeMatches(point{Source: modbus.Point{Type: "uint16"}, Type: "float64"}) {
		t.Fatal("mismatched source and point types must not match")
	}
}

func TestMergeRegisterBlocksBoundsSpan(t *testing.T) {
	points := make([]point, 0, 130)
	for address := 0; address < 130; address++ {
		points = append(points, point{Source: modbusPoint(uint16(address), "uint16")})
	}
	blocks := mergeRegisterBlocks(points)
	if len(blocks) != 2 || blocks[0].start != 0 || blocks[0].count != 120 || blocks[1].start != 120 || blocks[1].count != 10 {
		t.Fatalf("span split = %+v", blocks)
	}
}

func TestMergeRegisterBlocks(t *testing.T) {
	blocks := mergeRegisterBlocks([]point{
		{Source: modbusPoint(10, "int32")},
		{Source: modbusPoint(12, "int32")},
		{Source: modbusPoint(20, "uint16")},
		{Source: modbusPoint(40, "int64")},
	})
	if len(blocks) != 2 {
		t.Fatalf("blocks = %+v", blocks)
	}
	if blocks[0].start != 10 || blocks[0].count != 11 {
		t.Fatalf("first block = %+v", blocks[0])
	}
	if blocks[1].start != 40 || blocks[1].count != 4 {
		t.Fatalf("second block = %+v", blocks[1])
	}
}

func TestModbusTCPBadAddressIsNotLinkLoss(t *testing.T) {
	var mode atomic.Uint32
	host, port, _ := fakeModbusServer(t, func(r modbusTestRequest) ([]uint16, byte) {
		switch mode.Load() {
		case 1:
			return nil, 2 // A valid Modbus response: illegal address.
		case 2:
			return nil, 0 // No Modbus response.
		default:
			return []uint16{419}, 0
		}
	})
	db := modbusTestDB(t, "tcp-observed-link", host, port, []uint16{10})
	defer db.Close()
	if _, err := db.Exec("UPDATE connections SET options_json=json_set(options_json,'$.timeoutMs',180) WHERE id='c'"); err != nil {
		t.Fatal(err)
	}
	m := New()
	defer m.Close()
	if err := m.Sync(context.Background(), db); err != nil {
		t.Fatal(err)
	}
	const id = "00000000000000000000000000000001"
	expectState := func(quality, connection string, after uint64) Sample {
		t.Helper()
		end := time.Now().Add(6 * time.Second)
		for time.Now().Before(end) {
			latest := m.Latest([]string{id})[0]
			if latest.Revision > after && latest.Quality == quality && m.States()["c"] == connection {
				return latest
			}
			time.Sleep(10 * time.Millisecond)
		}
		t.Fatalf("want quality=%s link=%s; got %+v / %v", quality, connection, m.Latest([]string{id})[0], m.States())
		return Sample{}
	}
	good := expectState("good", "connected", 0)
	mode.Store(1)
	rejected := expectState("bad", "connected", good.Revision)
	if rejected.Value != nil {
		t.Fatalf("illegal address yielded a value: %+v", rejected)
	}
	// Wait for another bad sample to ensure status is from a completed scan,
	// not merely the last connected state before the deferred link update.
	rejected = expectState("bad", "connected", rejected.Revision)
	mode.Store(2)
	loss := expectState("bad", "reconnecting", rejected.Revision)
	if loss.Value != nil {
		t.Fatalf("no response yielded a value: %+v", loss)
	}
	mode.Store(0)
	back := expectState("good", "connected", loss.Revision)
	if back.Value != int32(419) {
		t.Fatalf("recovery value: %+v", back)
	}
}

// Independent Modbus connections must keep polling even while the driver is
// blocked waiting for another endpoint. The request barrier keeps this from
// passing just because the healthy poll happened before fault injection.
func TestModbusTCPNoReplyIsIsolatedAcrossConnections(t *testing.T) {
	var drop atomic.Bool
	var healthyValue atomic.Uint32
	healthyValue.Store(200)
	noReply := make(chan struct{}, 1)
	slowHost, slowPort, _ := fakeModbusServer(t, func(modbusTestRequest) ([]uint16, byte) {
		if drop.Load() {
			select {
			case noReply <- struct{}{}:
			default:
			}
			return nil, 0
		}
		return []uint16{100}, 0
	})
	fastHost, fastPort, _ := fakeModbusServer(t, func(modbusTestRequest) ([]uint16, byte) {
		return []uint16{uint16(healthyValue.Load())}, 0
	})
	db := modbusTestDB(t, "tcp-independent-poll", slowHost, slowPort, []uint16{10})
	defer db.Close()
	if _, err := db.Exec(`UPDATE connections SET options_json=json_set(options_json,'$.timeoutMs',1500) WHERE id='c'`); err != nil {
		t.Fatal(err)
	}
	const slow = "00000000000000000000000000000001"
	const fast = "00000000000000000000000000000002"
	isolationTestConnection(t, db, "healthy", "healthy Modbus", "modbus_tcp",
		fmt.Sprintf(`{"host":%q,"port":%d,"timeoutMs":500}`, fastHost, fastPort))
	isolationTestPoint(t, db, fast, "healthy", `{"unit":1,"area":"holding","address":10,"type":"uint16","order":"AB"}`, "int32", "off")

	m := New()
	defer m.Close()
	if err := m.Sync(context.Background(), db); err != nil {
		t.Fatal(err)
	}
	waitForValue(t, m, slow, int32(100))
	waitForValue(t, m, fast, int32(200))
	generation := isolationGeneration(t, m, "healthy")
	drop.Store(true)
	select {
	case <-noReply:
	case <-time.After(3 * time.Second):
		t.Fatal("unresponsive endpoint did not receive a poll")
	}

	// Both fresh values are set only after the slow peer received a request
	// that it will not answer. Cached samples cannot satisfy these checks.
	for _, value := range []uint32{201, 202} {
		healthyValue.Store(value)
		waitForValue(t, m, fast, int32(value))
		if state := m.States()["c"]; state != "connected" {
			t.Fatalf("healthy samples did not advance before the slow poll timed out; slow link=%s", state)
		}
	}

	deadline := time.Now().Add(5 * time.Second)
	for {
		p := m.Latest([]string{slow})[0]
		if p.Quality == "bad" && p.Value == nil && m.States()["c"] == "reconnecting" {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("unanswered endpoint did not become Bad/reconnecting: %+v / %v", p, m.States())
		}
		time.Sleep(10 * time.Millisecond)
	}
	healthyValue.Store(203)
	waitForValue(t, m, fast, int32(203))
	if state := m.States()["healthy"]; state != "connected" {
		t.Fatalf("healthy link state = %s", state)
	}

	drop.Store(false)
	waitForValue(t, m, slow, int32(100))
	if got := isolationGeneration(t, m, "healthy"); got != generation {
		t.Fatalf("healthy worker restarted: generation %d -> %d", generation, got)
	}
}
