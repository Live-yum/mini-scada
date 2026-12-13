package mqtt

import (
	"bytes"
	"crypto/tls"
	"crypto/x509"
	"encoding/pem"
	"errors"
)

// tlsConfig builds an exclusive trust store when a private CA is supplied.
// The broker hostname is always taken from the URI by safeOpenConnection.
func tlsConfig(bundle string) (*tls.Config, error) {
	config := &tls.Config{MinVersion: tls.VersionTLS12}
	if bundle == "" {
		return config, nil
	}
	if len(bundle) > 64<<10 {
		return nil, errors.New("MQTT CA bundle exceeds size limit")
	}
	roots := x509.NewCertPool()
	rest := bytes.TrimSpace([]byte(bundle))
	count := 0
	for len(rest) != 0 {
		const begin = "-----BEGIN CERTIFICATE-----"
		const end = "-----END CERTIFICATE-----"
		if !bytes.HasPrefix(rest, []byte(begin)) {
			return nil, errors.New("invalid MQTT CA bundle")
		}
		endIndex := bytes.Index(rest, []byte(end))
		if endIndex < len(begin) {
			return nil, errors.New("invalid MQTT CA bundle")
		}
		block, extra := pem.Decode(rest[:endIndex+len(end)])
		if block == nil || block.Type != "CERTIFICATE" || len(block.Headers) != 0 || len(bytes.TrimSpace(extra)) != 0 {
			return nil, errors.New("invalid MQTT CA bundle")
		}
		cert, err := x509.ParseCertificate(block.Bytes)
		if err != nil || !cert.IsCA || !cert.BasicConstraintsValid || (cert.KeyUsage != 0 && cert.KeyUsage&x509.KeyUsageCertSign == 0) {
			return nil, errors.New("MQTT trust bundle must contain CA certificates")
		}
		roots.AddCert(cert)
		count++
		if count > 64 {
			return nil, errors.New("too many MQTT CA certificates")
		}
		rest = bytes.TrimSpace(rest[endIndex+len(end):])
	}
	if count == 0 {
		return nil, errors.New("empty MQTT CA bundle")
	}
	config.RootCAs = roots
	return config, nil
}
