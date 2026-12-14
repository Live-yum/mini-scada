// Package opcua implements a bounded read-only OPC UA client.
package opcua

import (
	"context"
	"errors"
	"fmt"
	"math"
	"net/url"
	"strconv"
	"strings"
	"time"

	client "github.com/gopcua/opcua"
	"github.com/gopcua/opcua/ua"
)

// Options separates channel security from session identity. Plaintext password transmission requires explicit consent.
type Options struct {
	Endpoint                 string `json:"endpoint"`
	TimeoutMS                int    `json:"timeoutMs"`
	AllowInsecure            bool   `json:"allowInsecure"`
	AllowUnencryptedPassword bool   `json:"allowUnencryptedPassword,omitempty"`
	AuthMode                 string `json:"authMode,omitempty"`
	// SampleMode is "poll" (default) or "subscription". It is accepted here so
	// the same connection options round-trip through validation and the collector.
	SampleMode string `json:"sampleMode,omitempty"`
	// SubscriptionVerifyMS is the period of the read-only node verification used
	// by SubscribeWithVerification. The same session periodically reads every
	// monitored node, which distinguishes "the value did not change" from "the
	// subscription link stopped working" without fabricating sample timestamps.
	// Zero selects the driver default of one second; a configured value must be
	// between 100 and 600000 milliseconds.
	SubscriptionVerifyMS int `json:"subscriptionVerifyMs,omitempty"`
	// SecurityMode selects the secure channel mode: "" or "none" for the
	// anonymous None channel, "sign" or "signAndEncrypt" for a secure channel.
	// A secure channel additionally requires SecurityPolicy and a pinned server
	// certificate fingerprint (ServerCertFingerprint) plus a client identity.
	SecurityMode string `json:"securityMode,omitempty"`
	// SecurityPolicy is the asymmetric policy, as advertised by the server.
	SecurityPolicy string `json:"securityPolicy,omitempty"`
	// ServerCertFingerprint is the SHA-256 (hex, 64 chars) of the trusted server
	// certificate. It is the trust anchor: a mismatched or changed server
	// certificate is rejected before any credential is sent, and the channel
	// never downgrades to None.
	ServerCertFingerprint string `json:"serverCertFingerprint,omitempty"`
	// ClientCertPEM is the client's X.509 certificate (public). The matching
	// private key is supplied as a runtime Credential, never in options.
	ClientCertPEM string `json:"clientCertPem,omitempty"`
	// ServerCRLPEM, when provided, is a PEM X.509 CRL for the pinned server
	// certificate. A revoked serial or a stale CRL fails closed.
	ServerCRLPEM string `json:"serverCrlPem,omitempty"`
	// ServerCACertPEM is the PEM issuer/CA certificate used to verify a
	// CA-issued server certificate and its CRL. Without it, a CRL must be
	// signed by the pinned leaf certificate itself (self-signed deployments).
	ServerCACertPEM string `json:"serverCaCertPem,omitempty"`
}

// Credentials are runtime-only and must never be logged or returned.
type Credentials struct {
	Username     string `json:"-"`
	Password     string `json:"-"`
	ClientKeyPEM string `json:"-"`
}

func (Credentials) String() string   { return "[redacted OPC UA credentials]" }
func (Credentials) GoString() string { return "[redacted OPC UA credentials]" }

// Source uses a namespace URI and identifier (i=, s=, g= or b=). The current
// namespace index is resolved from the server on each connection.
type Source struct {
	NamespaceURI string `json:"namespaceUri"`
	Identifier   string `json:"identifier"`
}
type Sample struct {
	Value      any
	ValueType  string
	SourceTime time.Time
	Received   time.Time
	RawQuality string
	// Quality maps the OPC UA status-code severity: good, uncertain or bad.
	// A non-good status must never be republished as good even when the
	// notification still carries a decodable value.
	Quality string
}

func ValidateOptions(o Options) error {
	u, e := url.Parse(o.Endpoint)
	if e != nil || u.Scheme != "opc.tcp" || u.Hostname() == "" || u.User != nil || u.RawQuery != "" || u.Fragment != "" {
		return errors.New("invalid OPC UA endpoint")
	}
	if o.TimeoutMS < 1 || o.TimeoutMS > 30000 {
		return errors.New("invalid timeoutMs")
	}
	switch o.AuthMode {
	case "", "none":
	case "certificate":
		if strings.EqualFold(o.SecurityMode, "none") || o.SecurityMode == "" {
			return errors.New("certificate authentication requires a secure channel")
		}
	case "username":
		if !strings.EqualFold(o.SecurityMode, "signAndEncrypt") && !o.AllowUnencryptedPassword {
			return errors.New("unencrypted password requires explicit consent")
		}
	default:
		return errors.New("invalid OPC UA auth mode")
	}
	switch o.SampleMode {
	case "", "poll", "subscription":
	default:
		return errors.New("invalid OPC UA sample mode")
	}
	if o.SubscriptionVerifyMS != 0 && (o.SubscriptionVerifyMS < 100 || o.SubscriptionVerifyMS > 600000) {
		return errors.New("invalid subscriptionVerifyMs")
	}
	_, secure, e := securityModeValue(o.SecurityMode)
	if e != nil {
		return e
	}
	if !secure {
		if !o.AllowInsecure {
			return errors.New("anonymous SecurityPolicy None requires explicit allowInsecure")
		}
		if o.SecurityPolicy != "" && !strings.EqualFold(o.SecurityPolicy, "None") {
			return errors.New("security policy requires a secure channel mode")
		}
		if o.ServerCertFingerprint != "" || o.ClientCertPEM != "" || o.ServerCRLPEM != "" || o.ServerCACertPEM != "" {
			return errors.New("server fingerprint, client cert, CA and CRL require a secure channel mode")
		}
		return nil
	}
	if !supportedPolicy(ua.FormatSecurityPolicyURI(o.SecurityPolicy)) {
		return errors.New("unsupported OPC UA security policy")
	}
	if e := validFingerprint(o.ServerCertFingerprint); e != nil {
		return e
	}
	if _, e := parseClientCertPEM(o.ClientCertPEM); e != nil {
		return e
	}
	if _, e := parseCRLPEM(o.ServerCRLPEM); e != nil {
		return e
	}
	if _, e := parseCACertPEM(o.ServerCACertPEM); e != nil {
		return e
	}
	return nil
}

// validCredentials rejects a credential/mode mismatch before any network call.
func validCredentials(o Options, credentials *Credentials) error {
	_, secure, _ := securityModeValue(o.SecurityMode)
	if o.AuthMode == "username" && !strings.EqualFold(o.SecurityMode, "signAndEncrypt") && !o.AllowUnencryptedPassword {
		return errors.New("unencrypted password requires explicit consent")
	}
	if !secure {
		if o.AuthMode == "username" && o.AllowInsecure && credentials != nil && credentials.Username != "" && credentials.Password != "" && credentials.ClientKeyPEM == "" {
			return nil
		}
		if (o.AuthMode == "" || o.AuthMode == "none") && credentials == nil {
			return nil
		}
		return errors.New("invalid OPC UA credentials")
	}
	if credentials == nil || credentials.ClientKeyPEM == "" {
		return errors.New("OPC UA client key unavailable")
	}
	if o.AuthMode == "username" && (credentials.Username == "" || credentials.Password == "") {
		return errors.New("OPC UA credentials unavailable")
	}
	return nil
}

// newClient builds one client with the requested authentication. When a secure
// channel mode is configured it discovers the endpoints, pins the server
// certificate fingerprint and signs/encrypts the channel; otherwise it builds
// the anonymous SecurityPolicy None client (the password of a username session
// is not transport-encrypted on that policy).
func newClient(o Options, credentials *Credentials) (*client.Client, error) {
	_, secure, e := securityModeValue(o.SecurityMode)
	if e != nil {
		return nil, e
	}
	if secure {
		return newSecureClient(o, credentials)
	}
	if o.AuthMode == "username" {
		if err := validCredentials(o, credentials); err != nil {
			return nil, err
		}
		ctx, cancel := context.WithTimeout(context.Background(), time.Duration(o.TimeoutMS)*time.Millisecond)
		defer cancel()
		eps, err := client.GetEndpoints(ctx, o.Endpoint, client.AutoReconnect(false))
		if err != nil {
			return nil, err
		}
		ep, err := client.SelectEndpoint(eps, "None", ua.MessageSecurityModeNone)
		if err != nil {
			return nil, err
		}
		if err = selectIdentity(ep, ua.UserTokenTypeUserName, o.AllowUnencryptedPassword); err != nil {
			return nil, err
		}
		return client.NewClient(o.Endpoint, client.SecurityFromEndpoint(ep, ua.UserTokenTypeUserName), client.AuthUsername(credentials.Username, credentials.Password), client.AutoReconnect(false))
	}
	return client.NewClient(o.Endpoint, client.SecurityMode(ua.MessageSecurityModeNone), client.SecurityPolicy("None"), client.AuthAnonymous())
}
func ValidateSource(s Source) error {
	if s.NamespaceURI == "" || len(s.NamespaceURI) > 2048 || strings.ContainsAny(s.NamespaceURI, "\r\n") {
		return errors.New("namespaceUri required")
	}
	if len(s.Identifier) > 4096 || strings.HasPrefix(s.Identifier, "ns=") || strings.HasPrefix(s.Identifier, "nsu=") {
		return errors.New("identifier must not include namespace")
	}
	_, e := ua.ParseNodeID(s.Identifier)
	return e
}

func readValue(ctx context.Context, c *client.Client, id *ua.NodeID) (*ua.DataValue, error) {
	r, e := c.Read(ctx, &ua.ReadRequest{NodesToRead: []*ua.ReadValueID{{NodeID: id, AttributeID: ua.AttributeIDValue}}, TimestampsToReturn: ua.TimestampsToReturnBoth})
	if e != nil {
		return nil, e
	}
	if r == nil || len(r.Results) != 1 || r.Results[0] == nil {
		return nil, errors.New("invalid OPC UA read response")
	}
	v := r.Results[0]
	if v.Value == nil {
		return nil, fmt.Errorf("empty OPC UA value: %s", v.Status)
	}
	return v, nil
}

// Probe opens one bounded anonymous session and reads the server namespace
// array. It performs no write service call and does not need a point.
func Probe(ctx context.Context, o Options) error {
	return ProbeWithCredentials(ctx, o, nil)
}

// ProbeWithCredentials probes with the configured session authentication.
func ProbeWithCredentials(ctx context.Context, o Options, credentials *Credentials) error {
	if e := ValidateOptions(o); e != nil {
		return e
	}
	if e := validCredentials(o, credentials); e != nil {
		return e
	}
	ctx, cancel := context.WithTimeout(ctx, time.Duration(o.TimeoutMS)*time.Millisecond)
	defer cancel()
	c, e := newClient(o, credentials)
	if e != nil {
		return e
	}
	if e = c.Connect(ctx); e != nil {
		return e
	}
	defer func() {
		closeCtx, cancel := context.WithTimeout(context.Background(), time.Second)
		defer cancel()
		_ = c.Close(closeCtx)
	}()
	_, e = readValue(ctx, c, ua.NewNumericNodeID(0, 2255))
	return e
}

// Read opens one bounded anonymous session and performs only OPC UA reads.
func Read(ctx context.Context, o Options, s Source) (Sample, error) {
	return ReadWithCredentials(ctx, o, nil, s)
}

// ReadWithCredentials performs one read with the configured session auth.
func ReadWithCredentials(ctx context.Context, o Options, credentials *Credentials, s Source) (Sample, error) {
	return ReadWithEndpointEvidence(ctx, o, credentials, s, nil)
}

// ReadWithEndpointEvidence is the same read-only operation with optional
// authenticated session/transport observations alongside the point outcome.
func ReadWithEndpointEvidence(ctx context.Context, o Options, credentials *Credentials, s Source, observe func(EndpointEvidence)) (_ Sample, result error) {
	parent := ctx

	if e := ValidateOptions(o); e != nil {
		return Sample{}, e
	}
	if e := validCredentials(o, credentials); e != nil {
		return Sample{}, e
	}
	if e := ValidateSource(s); e != nil {
		return Sample{}, e
	}
	ctx, cancel := context.WithTimeout(ctx, time.Duration(o.TimeoutMS)*time.Millisecond)
	defer cancel()
	c, e := newClient(o, credentials)
	if e != nil {
		return Sample{}, e
	}
	defer func() { reportEndpointFailure(parent, observe, result) }()
	if e = c.Connect(ctx); e != nil {
		return Sample{}, e
	}
	reportEndpointEvidence(parent, observe, EndpointResponded)
	defer func() {
		closeCtx, cancel := context.WithTimeout(context.Background(), time.Second)
		defer cancel()
		_ = c.Close(closeCtx)
	}()
	list, e := serverNamespaces(ctx, c)
	if e != nil {
		return Sample{}, e
	}
	index := -1
	for i, v := range list {
		if v == s.NamespaceURI {
			index = i
			break
		}
	}
	if index < 0 || index > 65535 {
		return Sample{}, errors.New("namespace URI not found")
	}
	node, e := ua.ParseNodeID(s.Identifier)
	if e != nil {
		return Sample{}, e
	}
	if e = node.SetNamespace(uint16(index)); e != nil {
		return Sample{}, e
	}
	dv, e := readValue(ctx, c, node)
	if e != nil {
		return Sample{}, e
	}
	raw := dv.Value.Value()
	value, e := scalar(raw)
	if e != nil {
		return Sample{}, e
	}
	return Sample{Value: value, ValueType: scalarType(raw), Received: time.Now().UTC(), SourceTime: dv.SourceTimestamp.UTC(), RawQuality: dv.Status.Error(), Quality: statusQuality(dv.Status)}, nil
}

func scalarType(v any) string {
	switch v.(type) {
	case bool:
		return "bool"
	case string:
		return "text"
	case int8, int16, int32, uint8, uint16:
		return "int32"
	case uint32, int64, uint64:
		return "int64"
	case float32:
		return "float32"
	case float64:
		return "float64"
	}
	return ""
}

func scalar(v any) (any, error) {
	switch x := v.(type) {
	case bool, string, int32, float32, float64:
		switch n := v.(type) {
		case float32:
			if math.IsNaN(float64(n)) || math.IsInf(float64(n), 0) {
				return nil, errors.New("non-finite value")
			}
		case float64:
			if math.IsNaN(n) || math.IsInf(n, 0) {
				return nil, errors.New("non-finite value")
			}
		}
		return x, nil
	case int8:
		return int32(x), nil
	case int16:
		return int32(x), nil
	case uint8:
		return int32(x), nil
	case uint16:
		return int32(x), nil
	case uint32:
		return strconv.FormatUint(uint64(x), 10), nil
	case int64:
		return strconv.FormatInt(x, 10), nil
	case uint64:
		if x <= math.MaxInt64 {
			return strconv.FormatUint(x, 10), nil
		}
		return nil, errors.New("uint64 exceeds int64")
	default:
		return nil, fmt.Errorf("unsupported OPC UA scalar %T", v)
	}
}
