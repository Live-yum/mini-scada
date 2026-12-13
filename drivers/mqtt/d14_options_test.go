package mqtt

import (
	"context"
	"encoding/json"
	"fmt"
	"net"
	"strings"
	"testing"
	"time"

	"github.com/eclipse/paho.mqtt.golang/packets"
)

// D14: a stable, non-random client id is required for collection. The default
// must be deterministic for one connection and distinct across connections.
func TestDefaultClientIDStableAndUnique(t *testing.T) {
	id := strings.Repeat("a", 32)
	first := DefaultClientID(id)
	if again := DefaultClientID(id); again != first {
		t.Fatalf("default client id not stable: %q vs %q", first, again)
	}
	other := DefaultClientID(strings.Repeat("b", 32))
	if other == first {
		t.Fatal("two connection ids share one default client id")
	}
	if len(first) != 23 || !strings.HasPrefix(first, "mscada-") {
		t.Fatalf("default client id shape: %q", first)
	}
	if err := ValidateClientID(first); err != nil {
		t.Fatalf("default client id rejected: %v", err)
	}
}

func boolPtr(v bool) *bool { return &v }

// D14: bounds and interactions of the new identity/keepalive/session options.
func TestMQTTOptionsIdentityKeepaliveAndSessionValidation(t *testing.T) {
	base := Options{Broker: "tcp://127.0.0.1:1883", TimeoutMS: 1000, AllowInsecure: true}
	valid := base
	valid.ClientID = "plant-a-line-1"
	valid.KeepaliveSec = 30
	valid.CleanSession = boolPtr(false)
	if err := ValidateOptions(valid); err != nil {
		t.Fatalf("valid identity options rejected: %v", err)
	}
	for _, bad := range []Options{
		func() Options { o := base; o.ClientID = "bad id"; return o }(),
		func() Options { o := base; o.ClientID = strings.Repeat("x", 65); return o }(),
		func() Options { o := base; o.ClientID = "ok-id"; o.KeepaliveSec = -1; return o }(),
		func() Options { o := base; o.ClientID = "ok-id"; o.KeepaliveSec = 3601; return o }(),
		func() Options { o := base; o.CleanSession = boolPtr(false); return o }(),
	} {
		if err := ValidateOptions(bad); err == nil {
			t.Fatalf("invalid identity options accepted: %+v", bad)
		}
	}
	if got := base.Keepalive(); got != DefaultKeepaliveSec*time.Second {
		t.Fatalf("default keepalive: %v", got)
	}
	if !base.CleanSessionEnabled() {
		t.Fatal("clean session must default to true")
	}
	if valid.CleanSessionEnabled() {
		t.Fatal("clean session false ignored")
	}
	if got := valid.Keepalive(); got != 30*time.Second {
		t.Fatalf("configured keepalive: %v", got)
	}
}

// D14: the actual CONNECT packet must carry the configured stable identity,
// keepalive and clean-session flag; a one-shot probe must never reuse it.
func TestMQTTConnectCarriesConfiguredIdentity(t *testing.T) {
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer listener.Close()
	type captured struct {
		clientID  string
		keepalive uint16
		clean     bool
	}
	connect := make(chan captured, 1)
	go func() {
		conn, err := listener.Accept()
		if err != nil {
			return
		}
		defer conn.Close()
		_ = conn.SetDeadline(time.Now().Add(5 * time.Second))
		packet, err := packets.ReadPacket(conn)
		if err != nil {
			return
		}
		cp, ok := packet.(*packets.ConnectPacket)
		if !ok {
			return
		}
		connect <- captured{clientID: cp.ClientIdentifier, keepalive: cp.Keepalive, clean: cp.CleanSession}
		_, _ = conn.Write([]byte{0x20, 2, 0, 0})
		packet, err = packets.ReadPacket(conn)
		if err != nil {
			return
		}
		if sub, ok := packet.(*packets.SubscribePacket); ok {
			_, _ = conn.Write([]byte{0x90, 3, byte(sub.MessageID >> 8), byte(sub.MessageID), 0})
		}
	}()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	clientID := "stable-identity-7"
	options := Options{Broker: "tcp://" + listener.Addr().String(), TimeoutMS: 2000, AllowInsecure: true, ClientID: clientID, KeepaliveSec: 7, CleanSession: boolPtr(false)}
	_ = session(ctx, options, []string{"t"}, func(string, []byte) {})
	select {
	case got := <-connect:
		if got.clientID != clientID {
			t.Fatalf("CONNECT client id = %q, want %q", got.clientID, clientID)
		}
		if got.keepalive != 7 {
			t.Fatalf("CONNECT keepalive = %d, want 7", got.keepalive)
		}
		if got.clean {
			t.Fatal("CONNECT clean session = true, want false")
		}
	case <-ctx.Done():
		t.Fatal("broker never saw CONNECT")
	}
}

func TestMQTTProbeUsesThrowawayIdentity(t *testing.T) {
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer listener.Close()
	ids := make(chan string, 1)
	go func() {
		conn, err := listener.Accept()
		if err != nil {
			return
		}
		defer conn.Close()
		_ = conn.SetDeadline(time.Now().Add(5 * time.Second))
		packet, err := packets.ReadPacket(conn)
		if err != nil {
			return
		}
		if cp, ok := packet.(*packets.ConnectPacket); ok {
			ids <- cp.ClientIdentifier
		}
		_, _ = conn.Write([]byte{0x20, 2, 0, 0})
		_, _ = packets.ReadPacket(conn)
	}()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	options := Options{Broker: "tcp://" + listener.Addr().String(), TimeoutMS: 1500, AllowInsecure: true, ClientID: "stable-identity-7"}
	_ = Probe(ctx, options, nil)
	select {
	case id := <-ids:
		if id == options.ClientID || !strings.HasPrefix(id, "mini-probe-") {
			t.Fatalf("probe reused collection identity: %q", id)
		}
	case <-ctx.Done():
		t.Fatal("probe broker saw no CONNECT")
	}
}

// D14: source-time configuration must be explicit and unambiguous.
func TestMQTTSourceTimeConfigValidation(t *testing.T) {
	ok := Source{Topic: "t", JSONPath: "v", TimePath: "ts"}
	if err := ValidateSource(ok); err != nil {
		t.Fatalf("valid unix source time rejected: %v", err)
	}
	for _, bad := range []Source{
		{Topic: "t", JSONPath: "v", TimeFormat: "unix"},
		{Topic: "t", JSONPath: "v", TimePath: ".ts"},
		{Topic: "t", JSONPath: "v", TimePath: "ts", TimeFormat: "epoch"},
		{Topic: "t", JSONPath: "v", TimePath: "ts", TimeUnit: "minute"},
		{Topic: "t", JSONPath: "v", TimePath: "ts", TimeFormat: "unix", TimeZone: "UTC"},
		{Topic: "t", JSONPath: "v", TimePath: "ts", TimeFormat: "rfc3339", TimeUnit: "s"},
		{Topic: "t", JSONPath: "v", TimePath: "ts", TimeFormat: "layout"},
		{Topic: "t", JSONPath: "v", TimePath: "ts", TimeFormat: "layout", TimeLayout: "2006-01-02 15:04:05", TimeZone: "Not/AZone"},
	} {
		if err := ValidateSource(bad); err == nil {
			t.Fatalf("invalid source time accepted: %+v", bad)
		}
	}
	withZone := Source{Topic: "t", JSONPath: "v", TimePath: "ts", TimeFormat: "layout", TimeLayout: "2006-01-02 15:04:05", TimeZone: "Asia/Shanghai"}
	if err := ValidateSource(withZone); err != nil {
		t.Fatalf("valid layout source time rejected: %v", err)
	}
}

// D14: extraction keeps the value intact and converts every supported time form.
func TestMQTTExtractWithSourceTime(t *testing.T) {
	payload := []byte(`{"v":42.5,"ts":1700000000123,"rfc":"2023-11-14T22:13:20Z","local":"2023-11-15 06:13:20"}`)
	millis := Source{Topic: "t", JSONPath: "v", TimePath: "ts", TimeFormat: "unix", TimeUnit: "ms"}
	value, sourceTime, err := ExtractWithTime(payload, millis, "float64")
	if err != nil || value != 42.5 || sourceTime == nil {
		t.Fatalf("millis: %v %v %v", value, sourceTime, err)
	}
	if sourceTime.UnixMilli() != 1700000000123 {
		t.Fatalf("millis epoch: %d", sourceTime.UnixMilli())
	}
	rfc := Source{Topic: "t", JSONPath: "v", TimePath: "rfc", TimeFormat: "rfc3339"}
	_, sourceTime, err = ExtractWithTime(payload, rfc, "float64")
	if err != nil || sourceTime == nil || !sourceTime.Equal(time.Date(2023, 11, 14, 22, 13, 20, 0, time.UTC)) {
		t.Fatalf("rfc3339: %v %v", sourceTime, err)
	}
	local := Source{Topic: "t", JSONPath: "v", TimePath: "local", TimeFormat: "layout", TimeLayout: "2006-01-02 15:04:05", TimeZone: "Asia/Shanghai"}
	_, sourceTime, err = ExtractWithTime(payload, local, "float64")
	if err != nil || sourceTime == nil || !sourceTime.Equal(time.Date(2023, 11, 14, 22, 13, 20, 0, time.UTC)) {
		t.Fatalf("layout+zone: %v %v", sourceTime, err)
	}
	seconds := Source{Topic: "t", JSONPath: "v", TimePath: "ts", TimeUnit: "ms"}
	if _, sourceTime, err = ExtractWithTime(payload, seconds, "float64"); err != nil || sourceTime == nil {
		t.Fatalf("default unix format: %v %v", sourceTime, err)
	}
	noTime := Source{Topic: "t", JSONPath: "v"}
	_, sourceTime, err = ExtractWithTime(payload, noTime, "float64")
	if err != nil || sourceTime != nil {
		t.Fatalf("no source time configured must return nil: %v %v", sourceTime, err)
	}
}

// D14: a configured but missing/malformed/out-of-range source time is an error
// so the collector publishes an invalid quality instead of a good sample.
func TestMQTTSourceTimeInvalidIsAnError(t *testing.T) {
	payload := []byte(`{"v":1,"ts":"not-a-time","future":99999999999999}`)
	missing := Source{Topic: "t", JSONPath: "v", TimePath: "absent"}
	if _, _, err := ExtractWithTime(payload, missing, "float64"); err == nil {
		t.Fatal("missing source time field accepted")
	}
	malformed := Source{Topic: "t", JSONPath: "v", TimePath: "ts", TimeFormat: "unix"}
	if _, _, err := ExtractWithTime(payload, malformed, "float64"); err == nil {
		t.Fatal("non-numeric unix source time accepted")
	}
	outOfRange := Source{Topic: "t", JSONPath: "v", TimePath: "future", TimeFormat: "unix", TimeUnit: "s"}
	if _, _, err := ExtractWithTime(payload, outOfRange, "float64"); err == nil {
		t.Fatal("out-of-range source time accepted")
	}
	badRFC := Source{Topic: "t", JSONPath: "v", TimePath: "ts", TimeFormat: "rfc3339"}
	if _, _, err := ExtractWithTime(payload, badRFC, "float64"); err == nil {
		t.Fatal("invalid rfc3339 source time accepted")
	}
	// The value conversion itself still uses the same bounded scalar rules.
	var _ = json.Number("1")
	if _, err := Extract(payload, Source{Topic: "t", JSONPath: "v"}, "bool"); err == nil {
		t.Fatal("float accepted as bool")
	}
	_ = fmt.Sprintf("%v", context.Canceled)
}
