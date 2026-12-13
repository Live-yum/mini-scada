package secret

import (
	"encoding/base64"
	"encoding/binary"
	"errors"
	"strings"
	"unicode/utf8"
)

var (
	ErrMasterKeyMissing = errors.New("master key is not configured")
	ErrMasterKeyInvalid = errors.New("master key is invalid")
	ErrMQTTInvalid      = errors.New("MQTT credentials are invalid")
	ErrMQTTUnavailable  = errors.New("MQTT credentials are unavailable")
)

const maxCredentialBytes = 1024
const mqttCredentialVersion = 1

// FromBase64 accepts only canonical padded RFC 4648 standard Base64 encoding
// of a 32-byte master key. It never generates or persists a key.
func FromBase64(value string) (*Box, error) {
	if value == "" {
		return nil, ErrMasterKeyMissing
	}
	if len(value) != 44 {
		return nil, ErrMasterKeyInvalid
	}
	key, err := base64.StdEncoding.Strict().DecodeString(value)
	if err != nil || len(key) != 32 || base64.StdEncoding.EncodeToString(key) != value {
		clear(key)
		return nil, ErrMasterKeyInvalid
	}
	defer clear(key)
	box, err := New(key)
	if err != nil {
		return nil, ErrMasterKeyInvalid
	}
	return box, nil
}

// MQTTCredentials are plaintext and must be kept out of logs and API replies.
// A zero value never represents anonymous authentication; absence of a stored
// credential must be represented separately by the caller.
type MQTTCredentials struct {
	Username string
	Password string
}

func (MQTTCredentials) String() string   { return "[redacted MQTT credentials]" }
func (MQTTCredentials) GoString() string { return "[redacted MQTT credentials]" }

func mqttContext(id string) (string, bool) {
	if len(id) != 32 {
		return "", false
	}
	for _, ch := range id {
		if !(ch >= '0' && ch <= '9') && !(ch >= 'a' && ch <= 'f') {
			return "", false
		}
	}
	return "connection:" + id + ":mqtt:credentials", true
}

func validMQTTValue(value string) bool {
	return len(value) > 0 && len(value) <= maxCredentialBytes && utf8.ValidString(value) && !strings.ContainsRune(value, '\x00')
}

// SealMQTT encrypts both fields together, bound to the immutable connection ID,
// protocol and field. The binary payload is versioned independently of the
// outer AES-GCM envelope. Returned errors contain no credential data.
func (b *Box) SealMQTT(id string, credentials MQTTCredentials) ([]byte, error) {
	context, ok := mqttContext(id)
	if !ok || !validMQTTValue(credentials.Username) || !validMQTTValue(credentials.Password) {
		return nil, ErrMQTTInvalid
	}
	if b == nil || b.aead == nil {
		return nil, ErrMQTTUnavailable
	}
	usernameLen, passwordLen := len(credentials.Username), len(credentials.Password)
	plain := make([]byte, 5+usernameLen+passwordLen)
	defer clear(plain)
	plain[0] = mqttCredentialVersion
	binary.BigEndian.PutUint16(plain[1:3], uint16(usernameLen))
	binary.BigEndian.PutUint16(plain[3:5], uint16(passwordLen))
	copy(plain[5:], credentials.Username)
	copy(plain[5+usernameLen:], credentials.Password)
	sealed, err := b.Seal(context, plain)
	if err != nil {
		return nil, ErrMQTTUnavailable
	}
	return sealed, nil
}

// OpenMQTT returns no partial credential on authentication or format errors.
func (b *Box) OpenMQTT(id string, data []byte) (MQTTCredentials, error) {
	context, ok := mqttContext(id)
	if !ok || b == nil || b.aead == nil {
		return MQTTCredentials{}, ErrMQTTUnavailable
	}
	plain, err := b.Open(context, data)
	if err != nil {
		return MQTTCredentials{}, ErrMQTTUnavailable
	}
	defer clear(plain)
	if len(plain) < 5 || plain[0] != mqttCredentialVersion {
		return MQTTCredentials{}, ErrMQTTUnavailable
	}
	usernameLen, passwordLen := int(binary.BigEndian.Uint16(plain[1:3])), int(binary.BigEndian.Uint16(plain[3:5]))
	if usernameLen == 0 || usernameLen > maxCredentialBytes || passwordLen == 0 || passwordLen > maxCredentialBytes || 5+usernameLen+passwordLen != len(plain) {
		return MQTTCredentials{}, ErrMQTTUnavailable
	}
	value := MQTTCredentials{Username: string(plain[5 : 5+usernameLen]), Password: string(plain[5+usernameLen:])}
	if !validMQTTValue(value.Username) || !validMQTTValue(value.Password) {
		return MQTTCredentials{}, ErrMQTTUnavailable
	}
	return value, nil
}
