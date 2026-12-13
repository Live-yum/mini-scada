// Package httpjson implements a bounded read-only HTTP JSON driver.
package httpjson

import (
	"context"
	"crypto/x509"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"mini-scada/drivers/mqtt"
)

const maxBody = 1 << 20

// AllowedCIDRs must explicitly authorize every network to which this driver
// may connect. No implicit access is granted to loopback or private networks.
// URL query parameters and userinfo are forbidden because configuration is not
// a secret store.
type Options struct {
	URL           string   `json:"url"`
	Method        string   `json:"method,omitempty"`
	Body          string   `json:"body,omitempty"`
	Headers       []Header `json:"headers,omitempty"`
	TimeoutMS     int      `json:"timeoutMs"`
	AllowedCIDRs  []string `json:"allowedCidrs"`
	AllowInsecure bool     `json:"allowInsecure"`
	// AuthMode selects the Authorization header: ""/"none", "bearer" or
	// "basic". Credentials themselves are never stored here.
	AuthMode string `json:"authMode,omitempty"`
	// CAPEM, when provided, is the complete private trust bundle for HTTPS.
	// An empty value uses the operating system's trusted roots.
	CAPEM string `json:"caPem,omitempty"`
}

// Header is one user-supplied request header. The driver rejects any name that
// would override a transport- or security-critical header, so callers can attach
// ordinary application headers (for example X-ProjectID) without being able to
// smuggle Host, Authorization or framing headers.
//
// A header whose name looks like a credential (X-API-KEY, Authorization, ...) is
// sensitive even without an explicit marker. Sensitive values are write-only:
// options_json stores only {name, secret:true} while the value lives encrypted in
// connections.secret_blob. HasSecret is a read-only API projection and must be
// cleared before persisting.
type Header struct {
	Name  string `json:"name"`
	Value string `json:"value,omitempty"`
	// Secret marks the value as stored in the connection's sealed secret blob.
	Secret bool `json:"secret,omitempty"`
	// HasSecret is a read-only reply field: true when a value is stored.
	HasSecret bool `json:"hasSecret,omitempty"`
}

// sensitiveHeaderNames and sensitiveHeaderFragments classify header names whose
// values are credentials. Matching is case-insensitive; the fragment list is
// deliberately conservative and every match is a real credential-shaped header.
var sensitiveHeaderNames = map[string]bool{
	"authorization":       true,
	"proxy-authorization": true,
	"cookie":              true,
	"set-cookie":          true,
	"x-api-key":           true,
	"api-key":             true,
	"apikey":              true,
	"x-auth-token":        true,
	"x-access-token":      true,
}

var sensitiveHeaderFragments = []string{
	"token", "secret", "password", "passwd", "apikey", "api-key",
	"access-key", "accesskey", "private-key", "privatekey", "credential", "auth",
}

// IsSensitiveHeaderName reports whether a header name is treated as a
// credential. The classification is stable so a later release cannot silently
// start writing an existing plaintext header value to options_json.
func IsSensitiveHeaderName(name string) bool {
	lower := strings.ToLower(strings.TrimSpace(name))
	if sensitiveHeaderNames[lower] {
		return true
	}
	for _, fragment := range sensitiveHeaderFragments {
		if strings.Contains(lower, fragment) {
			return true
		}
	}
	return false
}

// IsSensitiveHeader reports whether a header entry must be stored encrypted.
// An explicit Secret marker can promote any otherwise ordinary header.
func IsSensitiveHeader(h Header) bool {
	return h.Secret || IsSensitiveHeaderName(h.Name)
}

// Credentials are runtime-only and must never be logged or returned. Headers
// carries the plaintext values of custom headers declared secret in Options; the
// driver refuses values for undeclared names and refuses a declared secret whose
// value is missing.
type Credentials struct {
	Mode     string   `json:"-"`
	Token    string   `json:"-"`
	Username string   `json:"-"`
	Password string   `json:"-"`
	Headers  []Header `json:"-"`
}

func (Credentials) String() string   { return "[redacted HTTP credentials]" }
func (Credentials) GoString() string { return "[redacted HTTP credentials]" }

type Source struct {
	JSONPath string `json:"jsonPath"`
}
type Sample struct {
	Value    any
	Received time.Time
}

// ValidateOptions validates the stored/runtime form of the options. Sensitive
// headers must be marked secret with their value omitted: the driver supplies
// the value at request time from the runtime credential bundle, so a plaintext
// value in stored options is a validation error rather than a fallback.
func ValidateOptions(o Options) error {
	u, e := validateBaseOptions(o)
	if e != nil {
		return e
	}
	return validateStoredHeaders(u, o.Headers)
}

// ValidateInputOptions validates a create/update request. Unlike stored options,
// a request may carry a plaintext value for a sensitive header; the transport
// encrypts it before persisting and never writes it to options_json.
func ValidateInputOptions(o Options) error {
	u, e := validateBaseOptions(o)
	if e != nil {
		return e
	}
	return validateInputHeaders(u, o.Headers)
}

func validateBaseOptions(o Options) (*url.URL, error) {
	if len(o.URL) > 2048 {
		return nil, errors.New("URL too long")
	}
	u, e := url.Parse(o.URL)
	if e != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Hostname() == "" || u.User != nil || u.Fragment != "" || u.RawQuery != "" || u.ForceQuery || u.Opaque != "" || strings.ContainsAny(u.Hostname(), "%\\ \t\r\n") {
		return nil, errors.New("invalid HTTP URL")
	}
	if u.Scheme == "http" && !o.AllowInsecure {
		return nil, errors.New("plaintext HTTP requires explicit allowInsecure")
	}
	if o.CAPEM != "" && u.Scheme != "https" {
		return nil, errors.New("custom CA requires HTTPS")
	}
	if _, e := caPool(o.CAPEM); e != nil {
		return nil, e
	}
	switch o.AuthMode {
	case "", "none":
	case "bearer", "basic":
		if u.Scheme != "https" {
			return nil, errors.New("HTTP credentials require HTTPS")
		}
	default:
		return nil, errors.New("invalid HTTP auth mode")
	}
	if port := u.Port(); port != "" {
		n, e := strconv.Atoi(port)
		if e != nil || n < 1 || n > 65535 {
			return nil, errors.New("invalid port")
		}
	}
	if o.TimeoutMS < 1 || o.TimeoutMS > 30000 {
		return nil, errors.New("timeout must be 1..30000 ms")
	}
	if len(o.AllowedCIDRs) == 0 || len(o.AllowedCIDRs) > 32 {
		return nil, errors.New("explicit allowed CIDRs required")
	}
	if _, e := parseAllowedPrefixes(o.AllowedCIDRs); e != nil {
		return nil, e
	}
	method := o.Method
	if method == "" {
		method = http.MethodGet
	}
	if method != http.MethodGet && method != http.MethodPost {
		return nil, errors.New("method must be GET or POST")
	}
	if o.Body != "" {
		if method != http.MethodPost {
			return nil, errors.New("request body requires POST")
		}
		if len(o.Body) > 65536 {
			return nil, errors.New("request body too large")
		}
		if !utf8.ValidString(o.Body) || !json.Valid([]byte(o.Body)) {
			return nil, errors.New("request body must be valid JSON")
		}
	}
	if len(o.Headers) > 16 {
		return nil, errors.New("too many custom headers")
	}
	return u, nil
}

// validateStoredHeaders validates the persisted options form: names are unique,
// reserved names stay forbidden, plaintext values may only exist for ordinary
// headers, and sensitive headers are accepted only over HTTPS.
func validateStoredHeaders(u *url.URL, headers []Header) error {
	if e := validateHeaderCount(headers); e != nil {
		return e
	}
	seen := make(map[string]bool, len(headers))
	for _, h := range headers {
		if e := validateHeader(h); e != nil {
			return e
		}
		lower := strings.ToLower(h.Name)
		if seen[lower] {
			return fmt.Errorf("duplicate custom header %q", h.Name)
		}
		seen[lower] = true
		if IsSensitiveHeader(h) {
			if !h.Secret || h.Value != "" {
				return fmt.Errorf("sensitive header %q must be stored encrypted", h.Name)
			}
			if u.Scheme != "https" {
				return fmt.Errorf("sensitive header %q requires HTTPS", h.Name)
			}
		}
	}
	return nil
}

// validateInputHeaders validates a write request before encryption. A sensitive
// header may carry its new plaintext value; an empty value means "keep the stored
// value" and the transport resolves that against the current secret bundle.
func validateInputHeaders(u *url.URL, headers []Header) error {
	if e := validateHeaderCount(headers); e != nil {
		return e
	}
	seen := make(map[string]bool, len(headers))
	for _, h := range headers {
		if e := validateHeader(h); e != nil {
			return e
		}
		lower := strings.ToLower(h.Name)
		if seen[lower] {
			return fmt.Errorf("duplicate custom header %q", h.Name)
		}
		seen[lower] = true
		if IsSensitiveHeader(h) && u.Scheme != "https" {
			return fmt.Errorf("sensitive header %q requires HTTPS", h.Name)
		}
	}
	return nil
}

func validateHeaderCount(headers []Header) error {
	if len(headers) > 16 {
		return errors.New("too many custom headers")
	}
	return nil
}

// NormalizeStoredOptions returns the safe stored projection: a header whose name
// is credential-shaped is marked secret and its value is dropped, including for
// rows written by older releases before the migration ran. Ordinary headers are
// returned unchanged. Callers must not persist the returned hasSecret field.
func NormalizeStoredOptions(o Options) Options {
	out := o
	if len(o.Headers) == 0 {
		return out
	}
	out.Headers = make([]Header, 0, len(o.Headers))
	for _, h := range o.Headers {
		h.HasSecret = false
		if IsSensitiveHeader(h) {
			h.Secret = true
			h.Value = ""
		} else {
			h.Secret = false
		}
		out.Headers = append(out.Headers, h)
	}
	return out
}

// RedactOptionHeaders projects the normalized stored options onto a read reply,
// setting hasSecret for secret headers whose value is confirmed present.
func RedactOptionHeaders(o Options, hasValue func(name string) bool) Options {
	out := NormalizeStoredOptions(o)
	for i := range out.Headers {
		if out.Headers[i].Secret {
			out.Headers[i].HasSecret = hasValue != nil && hasValue(out.Headers[i].Name)
		}
	}
	return out
}

// validateHeader rejects names that are not HTTP tokens, values that contain
// CR/LF, and any name the driver itself owns or that could smuggle framing or
// credentials.
func validateHeader(h Header) error {
	if !validHTTPToken(h.Name) || len(h.Name) > 256 {
		return errors.New("invalid custom header name")
	}
	if !validHeaderValue(h.Value) {
		return errors.New("invalid custom header value")
	}
	if reservedHeaders[strings.ToLower(h.Name)] {
		return fmt.Errorf("reserved header %q", h.Name)
	}
	return nil
}

// validHTTPToken matches the RFC 7230 token production without importing a
// networking package.
func validHTTPToken(s string) bool {
	if s == "" {
		return false
	}
	for i := 0; i < len(s); i++ {
		c := s[i]
		switch {
		case c >= 'a' && c <= 'z', c >= 'A' && c <= 'Z', c >= '0' && c <= '9':
		case c == '!' || c == '#' || c == '$' || c == '%' || c == '&' || c == '\'' || c == '*' || c == '+' || c == '-' || c == '.' || c == '^' || c == '_' || c == '`' || c == '|' || c == '~':
		default:
			return false
		}
	}
	return true
}

// validHeaderValue enforces the RFC 7230 field-value shape: no CR/LF/NUL or
// other control bytes, bounded length and valid UTF-8. Header injection through
// a secret or ordinary value is therefore rejected before any request exists.
func validHeaderValue(value string) bool {
	if len(value) > 4096 || !utf8.ValidString(value) {
		return false
	}
	for i := 0; i < len(value); i++ {
		c := value[i]
		if c == '\t' || c >= 0x20 && c != 0x7f {
			continue
		}
		return false
	}
	return true
}

// reservedHeaders are driver-owned or otherwise dangerous to let configuration
// override. Authorization is set only through the encrypted credentials path.
var reservedHeaders = map[string]bool{
	"host":                true,
	"content-length":      true,
	"content-type":        true,
	"content-encoding":    true,
	"accept":              true,
	"accept-encoding":     true,
	"connection":          true,
	"transfer-encoding":   true,
	"user-agent":          true,
	"cookie":              true,
	"authorization":       true,
	"proxy-authorization": true,
	"referer":             true,
	"origin":              true,
	"upgrade":             true,
	"range":               true,
	"expect":              true,
	"trailer":             true,
	"te":                  true,
}

func ValidateSource(s Source) error {
	return mqtt.ValidateSource(mqtt.Source{Topic: "http", JSONPath: s.JSONPath})
}

func caPool(bundle string) (*x509.CertPool, error) {
	if strings.TrimSpace(bundle) == "" {
		return nil, nil
	}
	pool := x509.NewCertPool()
	if !pool.AppendCertsFromPEM([]byte(bundle)) {
		return nil, errors.New("invalid CA PEM")
	}
	return pool, nil
}

// Probe performs one bounded GET and validates status and body framing without
// decoding a field. It follows the same address and redirect rules as Read and
// sends no credentials.
func Probe(parent context.Context, o Options) error {
	return ProbeWithCredentials(parent, o, nil)
}

// ProbeWithCredentials probes with the same Authorization header as Read.
func ProbeWithCredentials(parent context.Context, o Options, credentials *Credentials) error {
	_, e := fetch(parent, o, credentials)
	return e
}

// Read performs one GET only. Each resolved address is checked against the
// configured CIDRs immediately before dialing, including subsequent DNS lookups.
// Proxy environment variables are deliberately ignored and redirects are rejected.
func Read(parent context.Context, o Options, s Source, typ string) (Sample, error) {
	return ReadWithCredentials(parent, o, nil, s, typ)
}

// ReadWithCredentials performs one GET and adds a Bearer/Basic header only when
// the configured mode matches the supplied runtime credentials.
func ReadWithCredentials(parent context.Context, o Options, credentials *Credentials, s Source, typ string) (Sample, error) {
	if e := ValidateSource(s); e != nil {
		return Sample{}, e
	}
	if typ != "bool" && typ != "int32" && typ != "int64" && typ != "float32" && typ != "float64" && typ != "text" {
		return Sample{}, errors.New("invalid scalar type")
	}
	body, e := fetch(parent, o, credentials)
	if e != nil {
		return Sample{}, e
	}
	value, e := mqtt.Extract(body, mqtt.Source{Topic: "http", JSONPath: s.JSONPath}, typ)
	if e != nil {
		return Sample{}, e
	}
	return Sample{Value: value, Received: time.Now().UTC()}, nil
}

func validCredentials(o Options, credentials *Credentials) error {
	declared := make(map[string]bool, len(o.Headers))
	secretCount := 0
	for _, h := range o.Headers {
		if h.Secret {
			declared[strings.ToLower(h.Name)] = true
			secretCount++
		}
	}
	if credentials == nil {
		if secretCount > 0 {
			return errors.New("HTTP header credentials unavailable")
		}
		if mode := o.AuthMode; mode != "" && mode != "none" {
			return errors.New("HTTP credentials unavailable")
		}
		return nil
	}
	provided := make(map[string]bool, len(credentials.Headers))
	for _, h := range credentials.Headers {
		lower := strings.ToLower(h.Name)
		if !declared[lower] {
			return errors.New("unexpected HTTP header credentials")
		}
		if provided[lower] {
			return errors.New("duplicate HTTP header credentials")
		}
		if !validHeaderValue(h.Value) {
			return errors.New("invalid HTTP header credentials")
		}
		provided[lower] = true
	}
	if len(provided) != secretCount {
		return errors.New("HTTP header credentials unavailable")
	}
	mode := o.AuthMode
	if mode == "" || mode == "none" {
		if credentials.Mode != "" && credentials.Mode != "none" {
			return errors.New("credentials supplied without auth mode")
		}
		if credentials.Token != "" || credentials.Username != "" || credentials.Password != "" {
			return errors.New("credentials supplied without auth mode")
		}
		return nil
	}
	if credentials.Mode != mode {
		return errors.New("HTTP credentials unavailable")
	}
	if mode == "bearer" && (credentials.Token == "" || credentials.Username != "" || credentials.Password != "") {
		return errors.New("invalid bearer credentials")
	}
	if mode == "basic" && (credentials.Username == "" || credentials.Password == "" || credentials.Token != "") {
		return errors.New("invalid basic credentials")
	}
	return nil
}

func fetch(parent context.Context, o Options, credentials *Credentials) ([]byte, error) {
	if e := ValidateOptions(o); e != nil {
		return nil, e
	}
	if e := validCredentials(o, credentials); e != nil {
		return nil, e
	}
	ctx, cancel := context.WithTimeout(parent, time.Duration(o.TimeoutMS)*time.Millisecond)
	defer cancel()
	// 传输层按连接配置从有界缓存复用：不再每请求新建 Transport/Client，也不再
	// 每请求关闭空闲连接。请求超时仍由 context 控制；DialContext 中的 DNS/CIDR
	// 校验、禁跳转、TLS、压缩与响应头大小限制见 client_cache.go。
	client, e := cachedClientFor(o)
	if e != nil {
		return nil, e
	}
	method := o.Method
	if method == "" {
		method = http.MethodGet
	}
	var requestBody io.Reader
	if o.Body != "" {
		requestBody = strings.NewReader(o.Body)
	}
	req, e := http.NewRequestWithContext(ctx, method, o.URL, requestBody)
	if e != nil {
		return nil, e
	}
	req.Header.Set("Accept", "application/json")
	if o.Body != "" {
		req.Header.Set("Content-Type", "application/json")
	}
	secretNames := make(map[string]string, len(o.Headers))
	for _, h := range o.Headers {
		if h.Secret {
			secretNames[strings.ToLower(h.Name)] = h.Name
			continue
		}
		req.Header.Add(h.Name, h.Value)
	}
	if credentials != nil {
		for _, h := range credentials.Headers {
			name, ok := secretNames[strings.ToLower(h.Name)]
			if !ok {
				return nil, errors.New("unexpected HTTP header credentials")
			}
			req.Header.Set(name, h.Value)
		}
		switch credentials.Mode {
		case "bearer":
			req.Header.Set("Authorization", "Bearer "+credentials.Token)
		case "basic":
			req.SetBasicAuth(credentials.Username, credentials.Password)
		}
	}
	response, e := client.Do(req)
	if e != nil {
		return nil, e
	}
	defer response.Body.Close()
	if response.StatusCode < 200 || response.StatusCode >= 300 {
		return nil, fmt.Errorf("HTTP status %d", response.StatusCode)
	}
	if response.ContentLength > maxBody {
		return nil, errors.New("response too large")
	}
	if enc := response.Header.Get("Content-Encoding"); enc != "" && !strings.EqualFold(enc, "identity") {
		return nil, errors.New("encoded response unsupported")
	}
	body, e := io.ReadAll(io.LimitReader(response.Body, maxBody+1))
	if e != nil {
		return nil, e
	}
	if len(body) > maxBody {
		return nil, errors.New("response too large")
	}
	if !utf8.Valid(body) || !json.Valid(body) {
		return nil, errors.New("invalid UTF-8 JSON")
	}
	return body, nil
}
