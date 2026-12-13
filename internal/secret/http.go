package secret

import (
	"encoding/binary"
	"errors"
	"strings"
	"unicode/utf8"
)

var (
	ErrHTTPInvalid     = errors.New("HTTP credentials are invalid")
	ErrHTTPUnavailable = errors.New("HTTP credentials are unavailable")
)

const httpCredentialVersion = 1

// HTTPCredentials are plaintext and must never be logged or returned. Mode is
// "bearer" or "basic"; only the fields for that mode are set.
type HTTPCredentials struct {
	Mode     string
	Token    string
	Username string
	Password string
}

func (HTTPCredentials) String() string   { return "[redacted HTTP credentials]" }
func (HTTPCredentials) GoString() string { return "[redacted HTTP credentials]" }

func httpContext(id string) (string, bool) {
	if len(id) != 32 {
		return "", false
	}
	for _, ch := range id {
		if !(ch >= '0' && ch <= '9') && !(ch >= 'a' && ch <= 'f') {
			return "", false
		}
	}
	return "connection:" + id + ":http:credentials", true
}

func validHTTPValue(value string) bool {
	return len(value) > 0 && len(value) <= maxCredentialBytes && utf8.ValidString(value) && !strings.ContainsRune(value, '\x00')
}

func (c HTTPCredentials) valid() bool {
	switch c.Mode {
	case "bearer":
		return validHTTPValue(c.Token) && c.Username == "" && c.Password == ""
	case "basic":
		return validHTTPValue(c.Username) && validHTTPValue(c.Password) && c.Token == ""
	}
	return false
}

// SealHTTP encrypts the credential set bound to the immutable connection ID.
func (b *Box) SealHTTP(id string, credentials HTTPCredentials) ([]byte, error) {
	context, ok := httpContext(id)
	if !ok || !credentials.valid() || b == nil || b.aead == nil {
		return nil, ErrHTTPInvalid
	}
	var mode byte
	if credentials.Mode == "bearer" {
		mode = 1
	} else {
		mode = 2
	}
	u, p, t := credentials.Username, credentials.Password, credentials.Token
	plain := make([]byte, 8+len(u)+len(p)+len(t))
	defer clear(plain)
	plain[0] = httpCredentialVersion
	plain[1] = mode
	binary.BigEndian.PutUint16(plain[2:4], uint16(len(u)))
	binary.BigEndian.PutUint16(plain[4:6], uint16(len(p)))
	binary.BigEndian.PutUint16(plain[6:8], uint16(len(t)))
	copy(plain[8:], u)
	copy(plain[8+len(u):], p)
	copy(plain[8+len(u)+len(p):], t)
	sealed, err := b.Seal(context, plain)
	if err != nil {
		return nil, ErrHTTPUnavailable
	}
	return sealed, nil
}

// OpenHTTP returns no partial credential on any authentication/format error.
func (b *Box) OpenHTTP(id string, data []byte) (HTTPCredentials, error) {
	context, ok := httpContext(id)
	if !ok || b == nil || b.aead == nil {
		return HTTPCredentials{}, ErrHTTPUnavailable
	}
	plain, err := b.Open(context, data)
	if err != nil {
		return HTTPCredentials{}, ErrHTTPUnavailable
	}
	defer clear(plain)
	if len(plain) < 8 || plain[0] != httpCredentialVersion {
		return HTTPCredentials{}, ErrHTTPUnavailable
	}
	mode := plain[1]
	ul := int(binary.BigEndian.Uint16(plain[2:4]))
	pl := int(binary.BigEndian.Uint16(plain[4:6]))
	tl := int(binary.BigEndian.Uint16(plain[6:8]))
	if ul > maxCredentialBytes || pl > maxCredentialBytes || tl > maxCredentialBytes || 8+ul+pl+tl != len(plain) {
		return HTTPCredentials{}, ErrHTTPUnavailable
	}
	value := HTTPCredentials{
		Username: string(plain[8 : 8+ul]),
		Password: string(plain[8+ul : 8+ul+pl]),
		Token:    string(plain[8+ul+pl:]),
	}
	if mode == 1 {
		value.Mode = "bearer"
	} else if mode == 2 {
		value.Mode = "basic"
	}
	if !value.valid() {
		return HTTPCredentials{}, ErrHTTPUnavailable
	}
	return value, nil
}

// ---------------------------------------------------------------------------
// Sensitive custom request headers
//
// The legacy SealHTTP/OpenHTTP pair above stores only the Bearer/Basic
// credential set in a version-1 payload. Sensitive custom request headers are
// an independent secret class and use a version-2 payload that carries both the
// optional credential set and the header values in the same authenticated
// envelope. Version-1 payloads written by older releases keep opening through
// OpenHTTPBundle so an upgrade never makes an existing credential unusable.

const (
	httpBundleVersion byte = 2
	// maxHTTPHeaderCount bounds one bundle so a request cannot smuggle an
	// unbounded header set through the secret column.
	maxHTTPHeaderCount = 16
	// maxHTTPHeaderValueBytes matches the plain custom-header limit in the
	// HTTP driver.
	maxHTTPHeaderValueBytes = 4096
	maxHTTPHeaderNameBytes  = 256
)

// HTTPHeader is one plaintext custom header value. It is only ever carried in
// memory or inside a sealed bundle; callers must not log or persist it.
type HTTPHeader struct {
	Name  string
	Value string
}

func (HTTPHeader) String() string   { return "[redacted HTTP header]" }
func (HTTPHeader) GoString() string { return "[redacted HTTP header]" }

// HTTPBundle is the complete write-only HTTP secret payload for one connection:
// an optional Bearer/Basic credential set plus sensitive custom header values.
// It shares the connection-bound AES-GCM envelope with the credential-only
// payload, so an MQTT or OPC UA ciphertext can never be opened as HTTP secrets.
type HTTPBundle struct {
	Credentials HTTPCredentials
	Headers     []HTTPHeader
}

func (HTTPBundle) String() string   { return "[redacted HTTP credentials]" }
func (HTTPBundle) GoString() string { return "[redacted HTTP credentials]" }

// Empty reports whether nothing would be stored, i.e. the caller should clear
// the secret column instead of writing an empty sealed payload.
func (b HTTPBundle) Empty() bool {
	c := b.Credentials
	return len(b.Headers) == 0 && c.Mode == "" && c.Token == "" && c.Username == "" && c.Password == ""
}

func (b HTTPBundle) valid() bool {
	if len(b.Headers) > maxHTTPHeaderCount {
		return false
	}
	seen := make(map[string]bool, len(b.Headers))
	for _, h := range b.Headers {
		if !validHTTPHeaderName(h.Name) || len(h.Name) > maxHTTPHeaderNameBytes || len(h.Value) > maxHTTPHeaderValueBytes || !validHTTPHeaderValue(h.Value) {
			return false
		}
		lower := strings.ToLower(h.Name)
		if seen[lower] {
			return false
		}
		seen[lower] = true
	}
	if b.Credentials.Mode == "" {
		c := b.Credentials
		if c.Token != "" || c.Username != "" || c.Password != "" {
			return false
		}
		return len(b.Headers) > 0
	}
	return b.Credentials.valid()
}

func validHTTPHeaderName(name string) bool {
	if name == "" {
		return false
	}
	for i := 0; i < len(name); i++ {
		c := name[i]
		switch {
		case c >= 'a' && c <= 'z', c >= 'A' && c <= 'Z', c >= '0' && c <= '9':
		case c == '!' || c == '#' || c == '$' || c == '%' || c == '&' || c == 39 || c == '*' || c == '+' || c == '-' || c == '.' || c == '^' || c == '_' || c == 96 || c == '|' || c == '~':
		default:
			return false
		}
	}
	return true
}

func validHTTPHeaderValue(value string) bool {
	if len(value) > maxHTTPHeaderValueBytes || !utf8.ValidString(value) {
		return false
	}
	for i := 0; i < len(value); i++ {
		c := value[i]
		if c == 9 || c >= 0x20 && c != 0x7f {
			continue
		}
		return false
	}
	return true
}

// SealHTTPBundle stores the credential set and/or the sensitive custom header
// values. A payload without header values keeps the version-1 layout so older
// databases and readers stay compatible; adding a header upgrades it to
// version 2. An empty bundle is rejected: callers clear the column instead.
func (b *Box) SealHTTPBundle(id string, bundle HTTPBundle) ([]byte, error) {
	context, ok := httpContext(id)
	if !ok || !bundle.valid() {
		return nil, ErrHTTPInvalid
	}
	if b == nil || b.aead == nil {
		return nil, ErrHTTPUnavailable
	}
	if len(bundle.Headers) == 0 {
		return b.SealHTTP(id, bundle.Credentials)
	}
	c := bundle.Credentials
	var mode byte
	switch c.Mode {
	case "", "none":
		mode = 0
	case "bearer":
		mode = 1
	case "basic":
		mode = 2
	}
	total := 10 + len(c.Username) + len(c.Password) + len(c.Token)
	for _, h := range bundle.Headers {
		total += 4 + len(h.Name) + len(h.Value)
	}
	plain := make([]byte, total)
	defer clear(plain)
	plain[0] = httpBundleVersion
	plain[1] = mode
	binary.BigEndian.PutUint16(plain[2:4], uint16(len(c.Username)))
	binary.BigEndian.PutUint16(plain[4:6], uint16(len(c.Password)))
	binary.BigEndian.PutUint16(plain[6:8], uint16(len(c.Token)))
	binary.BigEndian.PutUint16(plain[8:10], uint16(len(bundle.Headers)))
	offset := 10
	offset += copy(plain[offset:], c.Username)
	offset += copy(plain[offset:], c.Password)
	offset += copy(plain[offset:], c.Token)
	for _, h := range bundle.Headers {
		binary.BigEndian.PutUint16(plain[offset:offset+2], uint16(len(h.Name)))
		binary.BigEndian.PutUint16(plain[offset+2:offset+4], uint16(len(h.Value)))
		offset += 4
		offset += copy(plain[offset:], h.Name)
		offset += copy(plain[offset:], h.Value)
	}
	sealed, err := b.Seal(context, plain)
	if err != nil {
		return nil, ErrHTTPUnavailable
	}
	return sealed, nil
}

// OpenHTTPBundle opens either payload version and returns every stored secret.
// It returns no partial result on authentication or format errors.
func (b *Box) OpenHTTPBundle(id string, data []byte) (HTTPBundle, error) {
	context, ok := httpContext(id)
	if !ok || b == nil || b.aead == nil {
		return HTTPBundle{}, ErrHTTPUnavailable
	}
	plain, err := b.Open(context, data)
	if err != nil {
		return HTTPBundle{}, ErrHTTPUnavailable
	}
	defer clear(plain)
	bundle, err := parseHTTPPayload(plain)
	if err != nil {
		return HTTPBundle{}, ErrHTTPUnavailable
	}
	return bundle, nil
}

func parseHTTPPayload(plain []byte) (HTTPBundle, error) {
	if len(plain) < 1 {
		return HTTPBundle{}, ErrHTTPUnavailable
	}
	switch plain[0] {
	case httpCredentialVersion:
		return parseHTTPCredentialPayload(plain)
	case httpBundleVersion:
		return parseHTTPBundlePayload(plain)
	default:
		return HTTPBundle{}, ErrHTTPUnavailable
	}
}

func parseHTTPCredentialPayload(plain []byte) (HTTPBundle, error) {
	if len(plain) < 8 {
		return HTTPBundle{}, ErrHTTPUnavailable
	}
	mode := plain[1]
	ul := int(binary.BigEndian.Uint16(plain[2:4]))
	pl := int(binary.BigEndian.Uint16(plain[4:6]))
	tl := int(binary.BigEndian.Uint16(plain[6:8]))
	if ul > maxCredentialBytes || pl > maxCredentialBytes || tl > maxCredentialBytes || 8+ul+pl+tl != len(plain) {
		return HTTPBundle{}, ErrHTTPUnavailable
	}
	value := HTTPCredentials{Username: string(plain[8 : 8+ul]), Password: string(plain[8+ul : 8+ul+pl]), Token: string(plain[8+ul+pl:])}
	switch mode {
	case 1:
		value.Mode = "bearer"
	case 2:
		value.Mode = "basic"
	}
	if !value.valid() {
		return HTTPBundle{}, ErrHTTPUnavailable
	}
	return HTTPBundle{Credentials: value}, nil
}

func parseHTTPBundlePayload(plain []byte) (HTTPBundle, error) {
	if len(plain) < 10 {
		return HTTPBundle{}, ErrHTTPUnavailable
	}
	mode := plain[1]
	ul := int(binary.BigEndian.Uint16(plain[2:4]))
	pl := int(binary.BigEndian.Uint16(plain[4:6]))
	tl := int(binary.BigEndian.Uint16(plain[6:8]))
	count := int(binary.BigEndian.Uint16(plain[8:10]))
	if ul > maxCredentialBytes || pl > maxCredentialBytes || tl > maxCredentialBytes || count > maxHTTPHeaderCount {
		return HTTPBundle{}, ErrHTTPUnavailable
	}
	offset := 10
	if offset+ul+pl+tl > len(plain) {
		return HTTPBundle{}, ErrHTTPUnavailable
	}
	bundle := HTTPBundle{}
	bundle.Credentials.Username = string(plain[offset : offset+ul])
	offset += ul
	bundle.Credentials.Password = string(plain[offset : offset+pl])
	offset += pl
	bundle.Credentials.Token = string(plain[offset : offset+tl])
	offset += tl
	switch mode {
	case 0:
	case 1:
		bundle.Credentials.Mode = "bearer"
	case 2:
		bundle.Credentials.Mode = "basic"
	default:
		return HTTPBundle{}, ErrHTTPUnavailable
	}
	bundle.Headers = make([]HTTPHeader, 0, count)
	for i := 0; i < count; i++ {
		if offset+4 > len(plain) {
			return HTTPBundle{}, ErrHTTPUnavailable
		}
		nl := int(binary.BigEndian.Uint16(plain[offset : offset+2]))
		vl := int(binary.BigEndian.Uint16(plain[offset+2 : offset+4]))
		offset += 4
		if nl > maxHTTPHeaderNameBytes || vl > maxHTTPHeaderValueBytes || offset+nl+vl > len(plain) {
			return HTTPBundle{}, ErrHTTPUnavailable
		}
		bundle.Headers = append(bundle.Headers, HTTPHeader{Name: string(plain[offset : offset+nl]), Value: string(plain[offset+nl : offset+nl+vl])})
		offset += nl + vl
	}
	if offset != len(plain) || !bundle.valid() {
		return HTTPBundle{}, ErrHTTPUnavailable
	}
	return bundle, nil
}
