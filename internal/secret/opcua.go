package secret

import (
	"encoding/binary"
	"errors"
	"strings"
	"unicode/utf8"
)

var (
	ErrOPCUAInvalid     = errors.New("OPC UA credentials are invalid")
	ErrOPCUAUnavailable = errors.New("OPC UA credentials are unavailable")
)

const opcuaCredentialVersion = 1

// maxClientKeyBytes bounds the PEM-encoded client private key held in the
// sealed blob. A 4096-bit RSA PKCS#1 key is well under this.
const maxClientKeyBytes = 16 << 10

// OPCUACredentials are plaintext username/password credentials and the client
// private key used for a Sign/SignAndEncrypt channel. They must never be logged
// or returned. A zero value never represents anonymous auth; absence of a
// stored credential must be represented separately by the caller.
type OPCUACredentials struct {
	Username  string
	Password  string
	ClientKey string
}

func (OPCUACredentials) String() string   { return "[redacted OPC UA credentials]" }
func (OPCUACredentials) GoString() string { return "[redacted OPC UA credentials]" }

func opcuaContext(id string) (string, bool) {
	if len(id) != 32 {
		return "", false
	}
	for _, ch := range id {
		if !(ch >= '0' && ch <= '9') && !(ch >= 'a' && ch <= 'f') {
			return "", false
		}
	}
	return "connection:" + id + ":opcua:credentials", true
}

func validOPCUAValue(value string) bool {
	return len(value) > 0 && len(value) <= maxCredentialBytes && utf8.ValidString(value) && !strings.ContainsRune(value, '\x00')
}

func validClientKey(value string) bool {
	return len(value) > 0 && len(value) <= maxClientKeyBytes && utf8.ValidString(value) && !strings.ContainsRune(value, '\x00')
}

func validOPCUAIdentity(c OPCUACredentials) bool {
	if c.Username == "" && c.Password == "" {
		return validClientKey(c.ClientKey)
	}
	return validOPCUAValue(c.Username) && validOPCUAValue(c.Password)
}

// SealOPCUA encrypts the fields together, bound to the immutable connection ID,
// protocol and field. Returned errors contain no credential data.
func (b *Box) SealOPCUA(id string, credentials OPCUACredentials) ([]byte, error) {
	context, ok := opcuaContext(id)
	if !ok || !validOPCUAIdentity(credentials) {
		return nil, ErrOPCUAInvalid
	}
	if credentials.ClientKey != "" && !validClientKey(credentials.ClientKey) {
		return nil, ErrOPCUAInvalid
	}
	if b == nil || b.aead == nil {
		return nil, ErrOPCUAUnavailable
	}
	ul, pl, kl := len(credentials.Username), len(credentials.Password), len(credentials.ClientKey)
	plain := make([]byte, 7+ul+pl+kl)
	defer clear(plain)
	plain[0] = opcuaCredentialVersion
	binary.BigEndian.PutUint16(plain[1:3], uint16(ul))
	binary.BigEndian.PutUint16(plain[3:5], uint16(pl))
	binary.BigEndian.PutUint16(plain[5:7], uint16(kl))
	copy(plain[7:], credentials.Username)
	copy(plain[7+ul:], credentials.Password)
	copy(plain[7+ul+pl:], credentials.ClientKey)
	sealed, err := b.Seal(context, plain)
	if err != nil {
		return nil, ErrOPCUAUnavailable
	}
	return sealed, nil
}

// OpenOPCUA returns no partial credential on authentication or format errors.
func (b *Box) OpenOPCUA(id string, data []byte) (OPCUACredentials, error) {
	context, ok := opcuaContext(id)
	if !ok || b == nil || b.aead == nil {
		return OPCUACredentials{}, ErrOPCUAUnavailable
	}
	plain, err := b.Open(context, data)
	if err != nil {
		return OPCUACredentials{}, ErrOPCUAUnavailable
	}
	defer clear(plain)
	if len(plain) < 7 || plain[0] != opcuaCredentialVersion {
		return OPCUACredentials{}, ErrOPCUAUnavailable
	}
	ul := int(binary.BigEndian.Uint16(plain[1:3]))
	pl := int(binary.BigEndian.Uint16(plain[3:5]))
	kl := int(binary.BigEndian.Uint16(plain[5:7]))
	if ul > maxCredentialBytes || pl > maxCredentialBytes || kl > maxClientKeyBytes || 7+ul+pl+kl != len(plain) {
		return OPCUACredentials{}, ErrOPCUAUnavailable
	}
	value := OPCUACredentials{
		Username:  string(plain[7 : 7+ul]),
		Password:  string(plain[7+ul : 7+ul+pl]),
		ClientKey: string(plain[7+ul+pl:]),
	}
	if !validOPCUAIdentity(value) || (value.ClientKey != "" && !validClientKey(value.ClientKey)) {
		return OPCUACredentials{}, ErrOPCUAUnavailable
	}
	return value, nil
}
