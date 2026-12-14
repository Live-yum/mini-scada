package opcua

import (
	"context"
	"crypto/rsa"
	"crypto/sha256"
	"crypto/x509"
	"encoding/hex"
	"encoding/pem"
	"errors"
	"strings"
	"time"

	client "github.com/gopcua/opcua"
	"github.com/gopcua/opcua/ua"
	"github.com/gopcua/opcua/uapolicy"
)

// securityModeValue maps the configuration string to the OPC UA mode. The bool
// reports whether a secure (non-None) channel was requested.
func securityModeValue(s string) (ua.MessageSecurityMode, bool, error) {
	switch strings.ToLower(strings.TrimSpace(s)) {
	case "", "none":
		return ua.MessageSecurityModeNone, false, nil
	case "sign":
		return ua.MessageSecurityModeSign, true, nil
	case "signandencrypt":
		return ua.MessageSecurityModeSignAndEncrypt, true, nil
	default:
		return ua.MessageSecurityModeInvalid, false, errors.New("invalid OPC UA security mode")
	}
}

// validFingerprint requires a canonical 64-character lower/upper hex SHA-256.
func validFingerprint(s string) error {
	if len(s) != 64 {
		return errors.New("server certificate fingerprint must be a 64-character SHA-256 hex")
	}
	decoded, err := hex.DecodeString(s)
	if err != nil || len(decoded) != 32 {
		return errors.New("server certificate fingerprint is not valid hex")
	}
	return nil
}

// sha256Fingerprint computes the SHA-256 of the leaf certificate's DER form.
func sha256Fingerprint(certDER []byte) (string, error) {
	cert, err := uapolicy.ParseCertificate(certDER)
	if err != nil {
		return "", err
	}
	sum := sha256.Sum256(cert.Raw)
	return hex.EncodeToString(sum[:]), nil
}

// verifyServerCert pins the discovered server certificate to the configured
// SHA-256 fingerprint and checks the properties a secure OPC UA channel relies
// on: a valid RSA key, a current validity window, and the key usages required to
// sign channel messages and encrypt the password. This is the trust anchor: any
// mismatch is rejected before a single credential is sent, and there is no
// fallback.
func verifyServerCert(certDER []byte, want string) error {
	return verifyServerCertAt(certDER, want, time.Now())
}

// verifyServerCertAt is verifyServerCert with an explicit clock so validity
// boundaries can be tested deterministically.
func verifyServerCertAt(certDER []byte, want string, now time.Time) error {
	return verifyServerCertWithCRLAt(certDER, want, now, nil)
}

// parseCRLPEM decodes one PEM X.509 CRL. An empty string means no CRL was
// configured; a non-empty but invalid value is rejected rather than ignored.
func parseCRLPEM(s string) (*x509.RevocationList, error) {
	if strings.TrimSpace(s) == "" {
		return nil, nil
	}
	block, _ := pem.Decode([]byte(s))
	if block == nil || block.Type != "X509 CRL" {
		return nil, errors.New("invalid CRL PEM")
	}
	crl, err := x509.ParseRevocationList(block.Bytes)
	if err != nil {
		return nil, errors.New("invalid CRL")
	}
	return crl, nil
}

// verifyServerCertWithCRLAt additionally rejects a revoked serial or a CRL that
// is not currently valid. A missing CRL keeps the fingerprint-only behaviour.
const maxCRLAge = 7 * 24 * time.Hour

func verifyServerCertWithCRLAt(certDER []byte, want string, now time.Time, crl *x509.RevocationList, caCerts ...*x509.Certificate) error {
	if want == "" {
		return errors.New("server certificate fingerprint required for secure OPC UA")
	}
	got, err := sha256Fingerprint(certDER)
	if err != nil {
		return errors.New("server returned an unparsable certificate")
	}
	if !strings.EqualFold(got, want) {
		return errors.New("server certificate fingerprint mismatch")
	}
	cert, err := uapolicy.ParseCertificate(certDER)
	if err != nil {
		return errors.New("server returned an unparsable certificate")
	}
	if _, ok := cert.PublicKey.(*rsa.PublicKey); !ok {
		return errors.New("server certificate key is not RSA")
	}
	if now.Before(cert.NotBefore) {
		return errors.New("server certificate is not yet valid")
	}
	if now.After(cert.NotAfter) {
		return errors.New("server certificate has expired")
	}
	// Signing channel messages needs DigitalSignature; encrypting the user
	// password under Basic256Sha256 needs KeyEncipherment.
	if cert.KeyUsage != 0 {
		if cert.KeyUsage&x509.KeyUsageDigitalSignature == 0 {
			return errors.New("server certificate lacks digitalSignature key usage")
		}
		if cert.KeyUsage&x509.KeyUsageKeyEncipherment == 0 {
			return errors.New("server certificate lacks keyEncipherment key usage")
		}
	}
	crlSigner := cert
	if len(caCerts) > 0 && caCerts[0] != nil {
		ca := caCerts[0]
		if now.Before(ca.NotBefore) || now.After(ca.NotAfter) {
			return errors.New("server CA certificate is not currently valid")
		}
		if !ca.IsCA {
			return errors.New("server CA certificate is not a CA")
		}
		if cert.CheckSignatureFrom(ca) != nil {
			return errors.New("server certificate is not signed by the configured CA")
		}
		crlSigner = ca
	}
	if crl != nil {
		if now.Before(crl.ThisUpdate) {
			return errors.New("server certificate CRL is not yet valid")
		}
		if crl.NextUpdate.IsZero() {
			return errors.New("server certificate CRL has no nextUpdate")
		}
		if now.After(crl.NextUpdate) {
			return errors.New("server certificate CRL has expired")
		}
		if now.Sub(crl.ThisUpdate) > maxCRLAge {
			return errors.New("server certificate CRL is too old")
		}
		if crl.CheckSignatureFrom(crlSigner) != nil {
			return errors.New("server certificate CRL is not signed by the trusted issuer")
		}
		for _, revoked := range crl.RevokedCertificateEntries {
			if revoked.SerialNumber != nil && revoked.SerialNumber.Cmp(cert.SerialNumber) == 0 {
				return errors.New("server certificate is revoked")
			}
		}
	}
	return nil
}

// parseCACertPEM decodes one PEM CA certificate. An empty string means no CA
// certificate was configured. A non-empty but invalid or non-CA value fails
// closed.
func parseCACertPEM(s string) (*x509.Certificate, error) {
	if strings.TrimSpace(s) == "" {
		return nil, nil
	}
	block, _ := pem.Decode([]byte(s))
	if block == nil || block.Type != "CERTIFICATE" {
		return nil, errors.New("invalid server CA certificate PEM")
	}
	cert, err := x509.ParseCertificate(block.Bytes)
	if err != nil || !cert.IsCA {
		return nil, errors.New("invalid server CA certificate")
	}
	return cert, nil
}

func parseClientCertPEM(s string) ([]byte, error) {
	block, _ := pem.Decode([]byte(s))
	if block == nil || block.Type != "CERTIFICATE" {
		return nil, errors.New("invalid client certificate PEM")
	}
	if _, err := x509.ParseCertificate(block.Bytes); err != nil {
		return nil, errors.New("invalid client certificate")
	}
	return block.Bytes, nil
}

func parseClientKeyPEM(s string) (*rsa.PrivateKey, error) {
	block, _ := pem.Decode([]byte(s))
	if block == nil {
		return nil, errors.New("invalid client key PEM")
	}
	switch block.Type {
	case "RSA PRIVATE KEY":
		return x509.ParsePKCS1PrivateKey(block.Bytes)
	case "PRIVATE KEY":
		key, err := x509.ParsePKCS8PrivateKey(block.Bytes)
		if err != nil {
			return nil, errors.New("invalid client key")
		}
		rsaKey, ok := key.(*rsa.PrivateKey)
		if !ok {
			return nil, errors.New("client key is not RSA")
		}
		return rsaKey, nil
	default:
		return nil, errors.New("unsupported client key PEM type")
	}
}

func supportedPolicy(uri string) bool {
	switch uri {
	case ua.SecurityPolicyURIBasic128Rsa15, ua.SecurityPolicyURIBasic256, ua.SecurityPolicyURIBasic256Sha256, ua.SecurityPolicyURIAes128Sha256RsaOaep, ua.SecurityPolicyURIAes256Sha256RsaPss:
		return true
	}
	return false
}

// Pass exactly the chosen token to gopcua so missing credentials cannot silently fall back to anonymous.
func selectIdentity(ep *ua.EndpointDescription, kind ua.UserTokenType, allowPlain bool) error {
	if ep == nil {
		return errors.New("OPC UA endpoint missing")
	}
	var chosen *ua.UserTokenPolicy
	for _, tok := range ep.UserIdentityTokens {
		if tok == nil || tok.TokenType != kind {
			continue
		}
		policy := tok.SecurityPolicyURI
		if policy == "" {
			policy = ep.SecurityPolicyURI
		}
		if kind == ua.UserTokenTypeAnonymous {
			chosen = tok
			break
		}
		if supportedPolicy(policy) {
			if policy != ep.SecurityPolicyURI && ep.SecurityPolicyURI != ua.SecurityPolicyURINone && (policy == ua.SecurityPolicyURIBasic128Rsa15 || policy == ua.SecurityPolicyURIBasic256) {
				continue
			}
			chosen = tok
			if policy == ep.SecurityPolicyURI {
				break
			}
			continue
		}
		if chosen == nil && policy == ua.SecurityPolicyURINone && (allowPlain || ep.SecurityMode == ua.MessageSecurityModeSignAndEncrypt) {
			chosen = tok
		}
	}
	if chosen == nil {
		return errors.New("server does not offer requested user identity policy")
	}
	ep.UserIdentityTokens = []*ua.UserTokenPolicy{chosen}
	return nil
}

// newSecureClient discovers the server's endpoints, selects the configured
// secure policy and mode (never downgrading to None), pins the server
// certificate fingerprint, and returns a client that signs/encrypts the channel
// and authenticates the user. The password is only sent after the server
// certificate has been pinned and the channel is up.
func newSecureClient(o Options, credentials *Credentials) (*client.Client, error) {
	c, _, err := newVerifiedSecureClient(context.Background(), o, credentials)
	return c, err
}

// Keep the authenticated peer's verification closure so that a reused secure
// session still checks certificate and configured CRL freshness before every
// read. A reconnect must construct a new client from fresh pinned discovery.
func newVerifiedSecureClient(ctx context.Context, o Options, credentials *Credentials) (*client.Client, func(time.Time) error, error) {
	if credentials == nil || credentials.ClientKeyPEM == "" {
		return nil, nil, errors.New("OPC UA client key unavailable")
	}
	clientKey, err := parseClientKeyPEM(credentials.ClientKeyPEM)
	if err != nil {
		return nil, nil, err
	}
	clientCert, err := parseClientCertPEM(o.ClientCertPEM)
	if err != nil {
		return nil, nil, err
	}
	mode, _, err := securityModeValue(o.SecurityMode)
	if err != nil {
		return nil, nil, err
	}
	if e := validFingerprint(o.ServerCertFingerprint); e != nil {
		return nil, nil, e
	}

	// Discovery runs over an unauthenticated None channel; its certificate is
	// untrusted until pinned below.
	dctx, cancel := context.WithTimeout(ctx, time.Duration(o.TimeoutMS)*time.Millisecond)
	defer cancel()
	endpoints, err := client.GetEndpoints(dctx, o.Endpoint, client.AutoReconnect(false))
	if err != nil {
		return nil, nil, err
	}
	ep, err := client.SelectEndpoint(endpoints, o.SecurityPolicy, mode)
	if err != nil {
		// No matching endpoint: reject rather than fall back to None.
		return nil, nil, err
	}
	authType := ua.UserTokenTypeAnonymous
	switch o.AuthMode {
	case "username":
		authType = ua.UserTokenTypeUserName
	case "certificate":
		authType = ua.UserTokenTypeCertificate
	}
	if err = selectIdentity(ep, authType, o.AllowUnencryptedPassword); err != nil {
		return nil, nil, err
	}
	crl, err := parseCRLPEM(o.ServerCRLPEM)
	if err != nil {
		return nil, nil, err
	}
	ca, err := parseCACertPEM(o.ServerCACertPEM)
	if err != nil {
		return nil, nil, err
	}
	var caCerts []*x509.Certificate
	if ca != nil {
		caCerts = append(caCerts, ca)
	}
	peerDER := append([]byte(nil), ep.ServerCertificate...)
	localCertificate, err := x509.ParseCertificate(clientCert)
	if err != nil {
		return nil, nil, errors.New("invalid OPC UA client certificate")
	}
	verify := func(now time.Time) error {
		if err := verifyServerCertWithCRLAt(peerDER, o.ServerCertFingerprint, now, crl, caCerts...); err != nil {
			return err
		}
		if now.Before(localCertificate.NotBefore) || now.After(localCertificate.NotAfter) {
			return errors.New("configured OPC UA client certificate is not currently valid")
		}
		return nil
	}
	if err := verify(time.Now()); err != nil {
		return nil, nil, err
	}

	opts := []client.Option{
		client.SecurityFromEndpoint(ep, authType),
		client.Certificate(clientCert),
		client.PrivateKey(clientKey),
		client.AutoReconnect(false),
	}
	if o.AuthMode == "username" {
		opts = append(opts, client.AuthUsername(credentials.Username, credentials.Password))
	}
	if o.AuthMode == "certificate" {
		opts = append(opts, client.AuthCertificate(clientCert), client.AuthPrivateKey(clientKey))
	}
	c, err := client.NewClient(o.Endpoint, opts...)
	if err != nil {
		return nil, nil, err
	}
	return c, verify, nil
}

// CheckClientKey validates the application identity before persisting a connection.
func CheckClientKey(o Options, key string) error {
	_, secure, err := securityModeValue(o.SecurityMode)
	if err != nil {
		return err
	}
	if !secure {
		if key != "" {
			return errors.New("unexpected key for None")
		}
		return nil
	}
	k, err := parseClientKeyPEM(key)
	if err != nil {
		return err
	}
	der, err := parseClientCertPEM(o.ClientCertPEM)
	if err != nil {
		return err
	}
	cert, err := x509.ParseCertificate(der)
	if err != nil {
		return err
	}
	if !k.PublicKey.Equal(cert.PublicKey) {
		return errors.New("certificate key mismatch")
	}
	return nil
}
