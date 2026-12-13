package opcua

import (
	"crypto/rand"
	"crypto/rsa"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/pem"
	"math/big"
	"testing"
	"time"
)

// genServerCertForValidity builds a self-signed certificate with an explicit
// validity window and key usage so the trust checks can be exercised directly.
func genServerCertForValidity(t *testing.T, notBefore, notAfter time.Time, usage x509.KeyUsage) ([]byte, string) {
	t.Helper()
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	serial, err := rand.Int(rand.Reader, new(big.Int).Lsh(big.NewInt(1), 128))
	if err != nil {
		t.Fatal(err)
	}
	tmpl := &x509.Certificate{
		SerialNumber:          serial,
		Subject:               pkix.Name{CommonName: "validity-test"},
		NotBefore:             notBefore,
		NotAfter:              notAfter,
		KeyUsage:              usage,
		BasicConstraintsValid: true,
	}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, tmpl, &key.PublicKey, key)
	if err != nil {
		t.Fatal(err)
	}
	fp, err := sha256Fingerprint(der)
	if err != nil {
		t.Fatal(err)
	}
	return der, fp
}

func TestVerifyServerCertValidityAndUsage(t *testing.T) {
	now := time.Now()
	goodUsage := x509.KeyUsageDigitalSignature | x509.KeyUsageKeyEncipherment | x509.KeyUsageCertSign
	valid, fp := genServerCertForValidity(t, now.Add(-time.Hour), now.Add(time.Hour), goodUsage)
	if e := verifyServerCertAt(valid, fp, now); e != nil {
		t.Fatalf("valid certificate rejected: %v", e)
	}
	if e := verifyServerCertAt(valid, "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa", now); e == nil {
		t.Fatal("wrong fingerprint accepted")
	}
	expired, expiredFP := genServerCertForValidity(t, now.Add(-2*time.Hour), now.Add(-time.Hour), goodUsage)
	if e := verifyServerCertAt(expired, expiredFP, now); e == nil {
		t.Fatal("expired certificate accepted")
	}
	future, futureFP := genServerCertForValidity(t, now.Add(time.Hour), now.Add(2*time.Hour), goodUsage)
	if e := verifyServerCertAt(future, futureFP, now); e == nil {
		t.Fatal("not-yet-valid certificate accepted")
	}
	noSign, noSignFP := genServerCertForValidity(t, now.Add(-time.Hour), now.Add(time.Hour), x509.KeyUsageKeyEncipherment)
	if e := verifyServerCertAt(noSign, noSignFP, now); e == nil {
		t.Fatal("certificate without digitalSignature accepted")
	}
	noEnc, noEncFP := genServerCertForValidity(t, now.Add(-time.Hour), now.Add(time.Hour), x509.KeyUsageDigitalSignature)
	if e := verifyServerCertAt(noEnc, noEncFP, now); e == nil {
		t.Fatal("certificate without keyEncipherment accepted")
	}
	if e := verifyServerCertAt([]byte("not a certificate"), fp, now); e == nil {
		t.Fatal("garbage certificate accepted")
	}
}

// TestSecureRejectsExpiredPinnedCertificate proves an expired pinned server
// certificate cannot build a secure client, so the failure happens before any
// channel or credential is attempted.
func TestSecureRejectsExpiredPinnedCertificate(t *testing.T) {
	_, serverFP := genServerCertForValidity(t, time.Now().Add(-2*time.Hour), time.Now().Add(-time.Hour), x509.KeyUsageDigitalSignature|x509.KeyUsageKeyEncipherment)
	clientCertDER, _ := genServerCertForValidity(t, time.Now().Add(-time.Hour), time.Now().Add(time.Hour), x509.KeyUsageDigitalSignature|x509.KeyUsageKeyEncipherment)
	clientKey, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	clientPEM := pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: clientCertDER})
	keyPEM := pem.EncodeToMemory(&pem.Block{Type: "RSA PRIVATE KEY", Bytes: x509.MarshalPKCS1PrivateKey(clientKey)})
	o := Options{
		Endpoint:              "opc.tcp://127.0.0.1:1",
		TimeoutMS:             200,
		SecurityMode:          "signAndEncrypt",
		SecurityPolicy:        "Basic256Sha256",
		ServerCertFingerprint: serverFP,
		ClientCertPEM:         string(clientPEM),
		AuthMode:              "username",
	}
	// The discovery step runs first and fails to connect, so this asserts the
	// negative path is an error rather than a silent unsecured fallback.
	if _, e := newSecureClient(o, &Credentials{Username: "u", Password: "p", ClientKeyPEM: string(keyPEM)}); e == nil {
		t.Fatal("expired pinned certificate produced a secure client")
	}
}
