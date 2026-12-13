// Package mqtt provides a bounded, read-only MQTT 3.1.1 subscription client.
package mqtt

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	paho "github.com/eclipse/paho.mqtt.golang"
)

type Options struct {
	Broker        string `json:"broker"`
	TimeoutMS     int    `json:"timeoutMs"`
	AllowInsecure bool   `json:"allowInsecure"`
	QoS           byte   `json:"qos"`
	// CAPEM, when provided, is the complete private trust bundle for ssl://.
	// An empty value uses the operating system's trusted roots.
	CAPEM string `json:"caPem,omitempty"`
	// MaxPoints bounds the number of points a connection may hold. A wildcard
	// subscription never auto-creates points, so this is the hard ceiling on
	// what an operator can attach to one broker connection. Zero uses
	// DefaultMaxPoints.
	MaxPoints int `json:"maxPoints,omitempty"`
	// MaxMessagesPerSecond bounds inbound application messages. Messages over
	// budget are dropped and counted instead of queueing without bound. Zero
	// uses DefaultMaxMessagesPerSecond.
	MaxMessagesPerSecond int `json:"maxMessagesPerSecond,omitempty"`
	// ClientID is the stable MQTT 3.1.1 client identifier. Collection requires a
	// stable identity so a broker sees reconnects as the same device instead of
	// leaking a new session per attempt. The transport materializes a
	// deterministic default from the immutable connection id; an empty value is
	// only acceptable for one-shot probes.
	ClientID string `json:"clientId,omitempty"`
	// KeepaliveSec is the MQTT keepalive interval in seconds. Zero uses
	// DefaultKeepaliveSec.
	KeepaliveSec int `json:"keepaliveSec,omitempty"`
	// CleanSession requests a clean MQTT session. nil means true: the read-only
	// subscription is re-created explicitly after every reconnect, so no broker
	// session state is reused. A false value requires a stable ClientID and the
	// client still re-subscribes on every reconnect.
	CleanSession *bool `json:"cleanSession,omitempty"`
}

const (
	// DefaultMaxPoints is the default per-connection MQTT point ceiling.
	DefaultMaxPoints = 1000
	// DefaultMaxMessagesPerSecond is the default inbound message rate ceiling.
	DefaultMaxMessagesPerSecond = 1000
	// DefaultKeepaliveSec is the MQTT keepalive when options leave it unset.
	DefaultKeepaliveSec = 60
)

// DefaultClientID derives the stable default client identifier from the immutable
// connection id. The explicit "mscada-" prefix plus 16 hex characters keeps the
// identifier at 23 bytes, the MQTT 3.1 limit older brokers still enforce, while
// remaining collision-free across this deployment's connection ids.
func DefaultClientID(connectionID string) string {
	sum := sha256.Sum256([]byte("mini-scada-mqtt-client:" + connectionID))
	return "mscada-" + hex.EncodeToString(sum[:8])
}

// ValidateClientID accepts the bounded ASCII identifier brokers accept in
// practice. The id is visible on the broker and in diagnostics but is not a
// credential.
func ValidateClientID(value string) error {
	if len(value) < 1 || len(value) > 64 {
		return errors.New("invalid MQTT clientId length")
	}
	for i := 0; i < len(value); i++ {
		c := value[i]
		if c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' || c == '-' || c == '_' || c == '.' {
			continue
		}
		return errors.New("invalid MQTT clientId character")
	}
	return nil
}

// Keepalive returns the effective MQTT keepalive interval.
func (o Options) Keepalive() time.Duration {
	seconds := o.KeepaliveSec
	if seconds == 0 {
		seconds = DefaultKeepaliveSec
	}
	return time.Duration(seconds) * time.Second
}

// CleanSessionEnabled reports the effective clean-session flag (default true).
func (o Options) CleanSessionEnabled() bool {
	return o.CleanSession == nil || *o.CleanSession
}

// Source selects the scalar value and, optionally, the device source time from
// one MQTT payload. Time extraction is opt-in: when TimePath is empty every
// sample uses the local receive time, exactly like a protocol without a device
// clock.
type Source struct {
	Topic    string `json:"topic"`
	JSONPath string `json:"jsonPath"`
	// TimePath is the dot-separated JSON field that carries the source time.
	TimePath string `json:"timePath,omitempty"`
	// TimeFormat is "unix" (default when TimePath is set), "rfc3339" or
	// "layout". It is only meaningful together with TimePath.
	TimeFormat string `json:"timeFormat,omitempty"`
	// TimeUnit is the epoch unit for "unix": "s" (default), "ms", "us" or "ns".
	TimeUnit string `json:"timeUnit,omitempty"`
	// TimeZone is an IANA zone name used to interpret "layout" strings. Empty
	// means UTC; rfc3339 values carry their own offset.
	TimeZone string `json:"timeZone,omitempty"`
	// TimeLayout is the Go reference layout used when TimeFormat is "layout".
	TimeLayout string `json:"timeLayout,omitempty"`
}

// sourceTimeFormats lists the allowed TimeFormat values.
var sourceTimeFormats = map[string]bool{"": true, "unix": true, "rfc3339": true, "layout": true}
var sourceTimeUnits = map[string]bool{"": true, "s": true, "ms": true, "us": true, "ns": true}

// Message is a single received MQTT application message together with the
// delivery metadata the broker attached to it. Callers that need to distinguish
// a genuine new message from a protocol-level redelivery must use this instead
// of the bare payload callback, because QoS, the DUP flag and the packet
// identifier are the only evidence the MQTT 3.1.1 wire format provides.
type Message struct {
	Topic     string
	Payload   []byte
	QoS       byte
	Duplicate bool
	Retained  bool
	MessageID uint16
}

// Credentials are runtime-only and cannot be marshaled into connection options.
// Callers must not log the fields or retain them beyond the connection lifetime.
type Credentials struct {
	Username string `json:"-"`
	Password string `json:"-"`
}

func (Credentials) String() string   { return "[redacted MQTT credentials]" }
func (Credentials) GoString() string { return "[redacted MQTT credentials]" }

func validateCredentials(o Options, credentials *Credentials) error {
	if credentials == nil {
		return nil
	}
	u, err := url.Parse(o.Broker)
	if err != nil || u.Scheme != "ssl" {
		return errors.New("MQTT credentials require TLS")
	}
	for _, value := range []string{credentials.Username, credentials.Password} {
		if len(value) == 0 || len(value) > 1024 || !utf8.ValidString(value) || strings.ContainsRune(value, '\x00') {
			return errors.New("invalid MQTT credentials")
		}
	}
	return nil
}

func ValidateOptions(o Options) error {
	u, e := url.Parse(o.Broker)
	if e != nil || u.Hostname() == "" || u.User != nil || u.Path != "" || u.RawQuery != "" || u.Fragment != "" || (u.Scheme != "tcp" && u.Scheme != "ssl") {
		return errors.New("broker must be tcp://host:port or ssl://host:port")
	}
	if u.Port() == "" {
		return errors.New("broker port required")
	}
	n, e := strconv.Atoi(u.Port())
	if e != nil || n < 1 || n > 65535 {
		return errors.New("invalid broker port")
	}
	if o.TimeoutMS < 1 || o.TimeoutMS > 30000 {
		return errors.New("invalid timeoutMs")
	}
	if o.QoS > 2 {
		return errors.New("invalid QoS")
	}
	if u.Scheme == "tcp" && !o.AllowInsecure {
		return errors.New("plaintext MQTT requires explicit allowInsecure")
	}
	if o.CAPEM != "" && u.Scheme != "ssl" {
		return errors.New("custom CA requires TLS")
	}
	if o.MaxPoints != 0 && (o.MaxPoints < 1 || o.MaxPoints > 100000) {
		return errors.New("invalid maxPoints")
	}
	if o.MaxMessagesPerSecond != 0 && (o.MaxMessagesPerSecond < 1 || o.MaxMessagesPerSecond > 1000000) {
		return errors.New("invalid maxMessagesPerSecond")
	}
	if o.ClientID != "" {
		if e := ValidateClientID(o.ClientID); e != nil {
			return e
		}
	}
	if o.KeepaliveSec != 0 && (o.KeepaliveSec < 1 || o.KeepaliveSec > 3600) {
		return errors.New("invalid keepaliveSec")
	}
	if o.CleanSession != nil && !*o.CleanSession && o.ClientID == "" {
		return errors.New("persistent MQTT session requires a clientId")
	}
	if _, err := tlsConfig(o.CAPEM); err != nil {
		return err
	}
	return nil
}

// PointLimit returns the effective point ceiling for this connection.
func (o Options) PointLimit() int {
	if o.MaxPoints > 0 {
		return o.MaxPoints
	}
	return DefaultMaxPoints
}

// MessageRateLimit returns the effective inbound message ceiling.
func (o Options) MessageRateLimit() int {
	if o.MaxMessagesPerSecond > 0 {
		return o.MaxMessagesPerSecond
	}
	return DefaultMaxMessagesPerSecond
}

// ValidateTopicFilter accepts an exact topic or a restricted subscription
// filter: at most 8 levels, at most two wildcard levels, "+" only as a whole
// level and "#" only as the final whole level. Multi-level or embedded
// wildcards are rejected so a point cannot silently subscribe to everything.
func ValidateTopicFilter(topic string) error {
	if topic == "" || len(topic) > 1024 || !utf8.ValidString(topic) || strings.ContainsRune(topic, '\x00') {
		return errors.New("invalid MQTT topic filter")
	}
	levels := strings.Split(topic, "/")
	if len(levels) > 8 {
		return errors.New("MQTT topic filter has too many levels")
	}
	wildcards := 0
	for i, level := range levels {
		if !strings.ContainsAny(level, "+#") {
			continue
		}
		switch {
		case level == "+":
			wildcards++
		case level == "#" && i == len(levels)-1:
			wildcards++
		default:
			return errors.New("wildcard must occupy a whole level and # must be last")
		}
	}
	if wildcards > 2 {
		return errors.New("too many MQTT wildcard levels")
	}
	return nil
}

// MatchTopic applies MQTT wildcard matching: '+' matches exactly one level and
// '#' matches the remaining levels (including the parent level).
func MatchTopic(filter, topic string) bool {
	fs, ts := strings.Split(filter, "/"), strings.Split(topic, "/")
	for i, level := range fs {
		if level == "#" {
			return i == len(fs)-1
		}
		if i >= len(ts) {
			return false
		}
		if level != "+" && level != ts[i] {
			return false
		}
	}
	return len(fs) == len(ts)
}

func ValidateSource(s Source) error {
	if e := ValidateTopicFilter(s.Topic); e != nil {
		return e
	}
	if e := validateJSONPath("json path", s.JSONPath, 512); e != nil {
		return e
	}
	return validateSourceTime(s)
}

func validateJSONPath(label, value string, max int) error {
	if len(value) > max || strings.ContainsAny(value, "[]\x00") || strings.HasPrefix(value, ".") || strings.HasSuffix(value, ".") || strings.Contains(value, "..") {
		return errors.New("invalid " + label)
	}
	return nil
}

// validateSourceTime rejects partial or ambiguous source-time configuration so a
// typo never silently falls back to receive time.
func validateSourceTime(s Source) error {
	configured := s.TimePath != "" || s.TimeFormat != "" || s.TimeUnit != "" || s.TimeZone != "" || s.TimeLayout != ""
	if !configured {
		return nil
	}
	if s.TimePath == "" {
		return errors.New("source time path required")
	}
	if e := validateJSONPath("source time path", s.TimePath, 256); e != nil {
		return e
	}
	if !sourceTimeFormats[s.TimeFormat] {
		return errors.New("invalid source time format")
	}
	format := s.TimeFormat
	if format == "" {
		format = "unix"
	}
	switch format {
	case "unix":
		if !sourceTimeUnits[s.TimeUnit] {
			return errors.New("invalid source time unit")
		}
		if s.TimeZone != "" || s.TimeLayout != "" {
			return errors.New("unix source time accepts no timezone or layout")
		}
	case "rfc3339":
		if s.TimeUnit != "" || s.TimeZone != "" || s.TimeLayout != "" {
			return errors.New("rfc3339 source time accepts no unit, timezone or layout")
		}
	case "layout":
		if s.TimeUnit != "" {
			return errors.New("layout source time accepts no unit")
		}
		if s.TimeLayout == "" || len(s.TimeLayout) > 64 || !utf8.ValidString(s.TimeLayout) || strings.ContainsAny(s.TimeLayout, "\x00\r\n") {
			return errors.New("invalid source time layout")
		}
		if s.TimeZone != "" {
			if len(s.TimeZone) > 64 || strings.ContainsRune(s.TimeZone, '\x00') {
				return errors.New("invalid source time zone")
			}
			if _, err := time.LoadLocation(s.TimeZone); err != nil {
				return errors.New("invalid source time zone")
			}
		}
	}
	return nil
}

// Subscribe blocks until cancelled and only subscribes. It reconnects after a
// failure; onFailure is called whenever the current subscription is unusable.
func Subscribe(ctx context.Context, o Options, topics []string, onMessage func(string, []byte), onFailure func(error)) error {
	return SubscribeWithCredentials(ctx, o, nil, topics, onMessage, onFailure)
}

// SubscribeMessages is Subscribe with delivery metadata. Callers that must
// tell a fresh message apart from a protocol-level redelivery should use this
// instead of the payload-only callback.
func SubscribeMessages(ctx context.Context, o Options, topics []string, onMessage func(Message), onFailure func(error)) error {
	return SubscribeMessagesWithCredentials(ctx, o, nil, topics, onMessage, onFailure)
}

// SubscribeWithCredentials sends credentials only on a verified TLS transport.
func SubscribeWithCredentials(ctx context.Context, o Options, credentials *Credentials, topics []string, onMessage func(string, []byte), onFailure func(error)) error {
	return SubscribeMessagesWithCredentials(ctx, o, credentials, topics, func(m Message) {
		onMessage(m.Topic, m.Payload)
	}, onFailure)
}

// SubscribeMessagesWithCredentials sends credentials only on a verified TLS
// transport and delivers each message with its QoS, DUP flag, retain flag and
// packet identifier.
func SubscribeMessagesWithCredentials(ctx context.Context, o Options, credentials *Credentials, topics []string, onMessage func(Message), onFailure func(error)) error {
	return SubscribeMessagesWithStatus(ctx, o, credentials, topics, onMessage, nil, onFailure)
}

// SubscribeMessagesWithStatus reports ready only after the broker accepts each
// subscription. Payload decoding and silence never synthesize link outcomes.
func SubscribeMessagesWithStatus(ctx context.Context, o Options, credentials *Credentials, topics []string, onMessage func(Message), onReady func(), onFailure func(error)) error {
	if e := ValidateOptions(o); e != nil {
		return e
	}
	if e := validateCredentials(o, credentials); e != nil {
		return e
	}
	if len(topics) == 0 {
		<-ctx.Done()
		return ctx.Err()
	}
	for _, t := range topics {
		if e := ValidateSource(Source{Topic: t}); e != nil {
			return e
		}
	}
	for ctx.Err() == nil {
		e := sessionWithOpenFactoryMessagesStatus(ctx, o, credentials, topics, onMessage, safeOpenConnection, onReady)
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if e == nil {
			e = errors.New("MQTT disconnected")
		}
		onFailure(e)
		timer := time.NewTimer(time.Second)
		select {
		case <-ctx.Done():
			timer.Stop()
			return ctx.Err()
		case <-timer.C:
		}
	}
	return ctx.Err()
}

// Probe performs one bounded CONNECT/DISCONNECT using the same verified TLS and
// credential rules as collection. It subscribes to nothing and publishes
// nothing, so a connectivity test never touches broker topics.
func Probe(ctx context.Context, o Options, credentials *Credentials) error {
	if e := ValidateOptions(o); e != nil {
		return e
	}
	if e := validateCredentials(o, credentials); e != nil {
		return e
	}
	sessionCtx, cancel := context.WithCancel(ctx)
	defer cancel()
	tlsOptions, err := tlsConfig(o.CAPEM)
	if err != nil {
		return err
	}
	b := make([]byte, 12)
	if _, e := rand.Read(b); e != nil {
		return e
	}
	// A probe uses its own throwaway identity: sharing the collection clientId
	// would kick the live subscription off the broker just to test connectivity.
	opts := paho.NewClientOptions().AddBroker(o.Broker).SetClientID("mini-probe-" + hex.EncodeToString(b)).SetProtocolVersion(4).SetCleanSession(true).SetKeepAlive(o.Keepalive()).SetAutoReconnect(false).SetConnectRetry(false).SetConnectTimeout(time.Duration(o.TimeoutMS) * time.Millisecond).SetWriteTimeout(time.Duration(o.TimeoutMS) * time.Millisecond).SetTLSConfig(tlsOptions)
	if credentials != nil {
		opts.SetUsername(credentials.Username).SetPassword(credentials.Password)
	}
	opts.SetCustomOpenConnectionFn(safeOpenConnection(sessionCtx))
	c := paho.NewClient(opts)
	token := c.Connect()
	if !token.WaitTimeout(time.Duration(o.TimeoutMS) * time.Millisecond) {
		return errors.New("MQTT connect timeout")
	}
	if e := token.Error(); e != nil {
		return e
	}
	c.Disconnect(250)
	return nil
}

func session(ctx context.Context, o Options, topics []string, onMessage func(string, []byte)) error {
	return sessionWithCredentials(ctx, o, nil, topics, onMessage)
}

func sessionWithCredentials(ctx context.Context, o Options, credentials *Credentials, topics []string, onMessage func(string, []byte)) error {
	return sessionWithOpenFactory(ctx, o, credentials, topics, onMessage, safeOpenConnection)
}

// Each Paho connection attempt gets its own lifetime. Connect() runs in a
// goroutine, so a timed-out session must also cancel any delayed opener and
// close a connection that was already handed to Paho.
func sessionWithOpenFactory(ctx context.Context, o Options, credentials *Credentials, topics []string, onMessage func(string, []byte), opener func(context.Context) paho.OpenConnectionFunc) error {
	return sessionWithOpenFactoryMessages(ctx, o, credentials, topics, func(m Message) {
		onMessage(m.Topic, m.Payload)
	}, opener)
}

func sessionWithOpenFactoryMessages(ctx context.Context, o Options, credentials *Credentials, topics []string, onMessage func(Message), opener func(context.Context) paho.OpenConnectionFunc) error {
	return sessionWithOpenFactoryMessagesStatus(ctx, o, credentials, topics, onMessage, opener, nil)
}

func sessionWithOpenFactoryMessagesStatus(ctx context.Context, o Options, credentials *Credentials, topics []string, onMessage func(Message), opener func(context.Context) paho.OpenConnectionFunc, onReady func()) error {
	sessionCtx, cancel := context.WithCancel(ctx)
	defer cancel()
	if err := validateCredentials(o, credentials); err != nil {
		return err
	}
	tlsOptions, err := tlsConfig(o.CAPEM)
	if err != nil {
		return err
	}
	if o.ClientID == "" {
		return errors.New("MQTT clientId required")
	}
	lost := make(chan error, 1)
	// Ordered dispatch applies backpressure instead of creating an unbounded
	// goroutine per message, and preserves broker arrival order in latest values.
	// The subscription is always established explicitly after Connect, so a
	// persistent cleanSession=false broker session is re-subscribed as well.
	opts := paho.NewClientOptions().AddBroker(o.Broker).SetClientID(o.ClientID).SetProtocolVersion(4).SetCleanSession(o.CleanSessionEnabled()).SetKeepAlive(o.Keepalive()).SetAutoReconnect(false).SetConnectRetry(false).SetConnectTimeout(time.Duration(o.TimeoutMS) * time.Millisecond).SetWriteTimeout(time.Duration(o.TimeoutMS) * time.Millisecond).SetTLSConfig(tlsOptions).SetOrderMatters(true)
	if credentials != nil {
		opts.SetUsername(credentials.Username).SetPassword(credentials.Password)
	}
	opts.SetCustomOpenConnectionFn(opener(sessionCtx))
	opts.SetConnectionLostHandler(func(_ paho.Client, e error) {
		select {
		case lost <- e:
		default:
		}
	})
	c := paho.NewClient(opts)
	token := c.Connect()
	if !token.WaitTimeout(time.Duration(o.TimeoutMS) * time.Millisecond) {
		return errors.New("MQTT connect timeout")
	}
	if e := token.Error(); e != nil {
		return e
	}
	var callbackMu sync.Mutex
	active := true
	defer func() {
		cancel()
		callbackMu.Lock()
		active = false
		callbackMu.Unlock()
		c.Disconnect(250)
	}()
	filters := map[string]byte{}
	for _, topic := range topics {
		filters[topic] = o.QoS
	}
	token = c.SubscribeMultiple(filters, func(_ paho.Client, msg paho.Message) {
		callbackMu.Lock()
		defer callbackMu.Unlock()
		if !active {
			return
		}
		payload := msg.Payload()
		if len(payload) > 1<<20 {
			payload = []byte{0xff}
		} else {
			payload = append([]byte(nil), payload...)
		}
		onMessage(Message{Topic: msg.Topic(), Payload: payload, QoS: msg.Qos(), Duplicate: msg.Duplicate(), Retained: msg.Retained(), MessageID: msg.MessageID()})
	})
	if !token.WaitTimeout(time.Duration(o.TimeoutMS) * time.Millisecond) {
		return errors.New("MQTT subscribe timeout")
	}
	if e := token.Error(); e != nil {
		return e
	}
	if sub, ok := token.(*paho.SubscribeToken); ok {
		result := sub.Result()
		for topic := range filters {
			code, exists := result[topic]
			if !exists || code > 2 {
				return fmt.Errorf("subscription rejected: %s", topic)
			}
		}
	}
	// The lost handler can win while processing SUBACK. Do not publish a
	// ready transition for a session already known to be gone.
	if err := sessionCtx.Err(); err != nil {
		return err
	}
	select {
	case e := <-lost:
		return e
	default:
	}
	if onReady != nil {
		onReady()
	}
	select {
	case <-sessionCtx.Done():
		return sessionCtx.Err()
	case e := <-lost:
		return e
	}
}

// Extract decodes a JSON scalar or a field selected by dot-separated keys.
// Raw UTF-8 strings are accepted only for text with an empty path.
func Extract(payload []byte, s Source, typ string) (any, error) {
	value, _, e := ExtractWithTime(payload, s, typ)
	return value, e
}

// ExtractWithTime decodes the scalar and the optional device source time in a
// single payload pass. A configured TimePath that is missing or malformed is an
// error: a wrong clock must never silently degrade to receive time and become a
// good sample. Callers publish the error as an invalid quality instead.
func ExtractWithTime(payload []byte, s Source, typ string) (any, *time.Time, error) {
	if e := ValidateSource(s); e != nil {
		return nil, nil, e
	}
	root, e := decodePayload(payload, typ, s)
	if e != nil {
		return nil, nil, e
	}
	value, e := lookupJSONField(root, s.JSONPath)
	if e != nil {
		return nil, nil, e
	}
	converted, e := convertScalar(value, typ)
	if e != nil || s.TimePath == "" {
		return converted, nil, e
	}
	raw, e := lookupJSONField(root, s.TimePath)
	if e != nil {
		return nil, nil, errors.New("source time field missing or malformed")
	}
	sourceTime, e := parseSourceTime(raw, s)
	if e != nil {
		return nil, nil, e
	}
	return converted, &sourceTime, nil
}

func decodePayload(payload []byte, typ string, s Source) (any, error) {
	if len(payload) > 1<<20 || !utf8.Valid(payload) {
		return nil, errors.New("payload too large or invalid UTF-8")
	}
	dec := json.NewDecoder(bytes.NewReader(payload))
	dec.UseNumber()
	var v any
	if e := dec.Decode(&v); e != nil {
		if typ == "text" && s.JSONPath == "" {
			return string(payload), nil
		}
		return nil, e
	}
	var extra any
	if e := dec.Decode(&extra); e != io.EOF {
		return nil, errors.New("trailing JSON")
	}
	return v, nil
}

func lookupJSONField(root any, path string) (any, error) {
	if path == "" {
		return root, nil
	}
	v := root
	for _, part := range strings.Split(path, ".") {
		obj, ok := v.(map[string]any)
		if !ok {
			return nil, errors.New("JSON field parent is not object")
		}
		v, ok = obj[part]
		if !ok {
			return nil, errors.New("JSON field missing")
		}
	}
	return v, nil
}

func convertScalar(v any, typ string) (any, error) {
	switch typ {
	case "bool":
		x, ok := v.(bool)
		if ok {
			return x, nil
		}
	case "text":
		x, ok := v.(string)
		if ok {
			return x, nil
		}
	case "int32", "int64":
		var text string
		switch x := v.(type) {
		case json.Number:
			text = x.String()
		case string:
			text = x
		}
		bits := 64
		if typ == "int32" {
			bits = 32
		}
		n, e := strconv.ParseInt(text, 10, bits)
		if e == nil {
			if typ == "int64" {
				return strconv.FormatInt(n, 10), nil
			}
			return int32(n), nil
		}
	case "float32", "float64":
		x, ok := v.(json.Number)
		if ok {
			bits := 64
			if typ == "float32" {
				bits = 32
			}
			n, e := strconv.ParseFloat(x.String(), bits)
			if e == nil && !math.IsInf(n, 0) && !math.IsNaN(n) {
				if typ == "float32" {
					return float32(n), nil
				}
				return n, nil
			}
		}
	}
	return nil, fmt.Errorf("MQTT payload incompatible with %s", typ)
}

// parseSourceTime converts the extracted time node into a UTC instant. Every
// ambiguous configuration was rejected by ValidateSource, so this only deals
// with the value shape and a plausibility range.
func parseSourceTime(raw any, s Source) (time.Time, error) {
	format := s.TimeFormat
	if format == "" {
		format = "unix"
	}
	var parsed time.Time
	switch format {
	case "unix":
		number, ok := raw.(json.Number)
		if !ok {
			return time.Time{}, errors.New("source time must be an epoch number")
		}
		t, e := epochTime(number, s.TimeUnit)
		if e != nil {
			return time.Time{}, e
		}
		parsed = t
	case "rfc3339":
		text, ok := raw.(string)
		if !ok {
			return time.Time{}, errors.New("source time must be an RFC 3339 string")
		}
		t, e := time.Parse(time.RFC3339Nano, text)
		if e != nil {
			return time.Time{}, errors.New("invalid RFC 3339 source time")
		}
		parsed = t
	case "layout":
		text, ok := raw.(string)
		if !ok {
			return time.Time{}, errors.New("source time must be a formatted string")
		}
		location := time.UTC
		if s.TimeZone != "" {
			loc, e := time.LoadLocation(s.TimeZone)
			if e != nil {
				return time.Time{}, errors.New("invalid source time zone")
			}
			location = loc
		}
		t, e := time.ParseInLocation(s.TimeLayout, text, location)
		if e != nil {
			return time.Time{}, errors.New("invalid formatted source time")
		}
		parsed = t
	default:
		return time.Time{}, errors.New("invalid source time format")
	}
	parsed = parsed.UTC()
	if parsed.Year() < 1970 || parsed.Year() > 9999 {
		return time.Time{}, errors.New("source time out of range")
	}
	return parsed, nil
}

// epochTime converts an epoch value using the configured unit, including
// fractional epochs and nanosecond precision without float rounding.
func epochTime(number json.Number, unit string) (time.Time, error) {
	if unit == "" {
		unit = "s"
	}
	if integer, e := number.Int64(); e == nil {
		switch unit {
		case "s":
			return time.Unix(integer, 0).UTC(), nil
		case "ms":
			return time.Unix(integer/1000, (integer%1000)*int64(time.Millisecond)).UTC(), nil
		case "us":
			return time.Unix(integer/1000000, (integer%1000000)*int64(time.Microsecond)).UTC(), nil
		case "ns":
			return time.Unix(0, integer).UTC(), nil
		}
		return time.Time{}, errors.New("invalid source time unit")
	}
	fraction, e := number.Float64()
	if e != nil || math.IsNaN(fraction) || math.IsInf(fraction, 0) {
		return time.Time{}, errors.New("invalid epoch source time")
	}
	seconds := fraction
	switch unit {
	case "ms":
		seconds = fraction / 1e3
	case "us":
		seconds = fraction / 1e6
	case "ns":
		seconds = fraction / 1e9
	}
	whole := int64(seconds)
	nanos := int64(math.Round((seconds - float64(whole)) * 1e9))
	if nanos >= int64(time.Second) {
		whole++
		nanos -= int64(time.Second)
	} else if nanos < 0 {
		whole--
		nanos += int64(time.Second)
	}
	return time.Unix(whole, nanos).UTC(), nil
}
