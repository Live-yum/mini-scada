package opcua

import (
	"crypto/rand"
	"crypto/rsa"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/pem"
	"math/big"
	"strings"
	"testing"
	"time"
)

func caAndServerCert(t *testing.T) (caDER []byte, caCert *x509.Certificate, caKey *rsa.PrivateKey, leafDER []byte, leaf *x509.Certificate) {
	t.Helper()
	caKey, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	caTemplate := &x509.Certificate{
		SerialNumber:          big.NewInt(1001),
		Subject:               pkix.Name{CommonName: "mini-scada-test-ca"},
		NotBefore:             time.Now().Add(-time.Hour),
		NotAfter:              time.Now().Add(24 * time.Hour),
		KeyUsage:              x509.KeyUsageCertSign | x509.KeyUsageCRLSign,
		IsCA:                  true,
		BasicConstraintsValid: true,
	}
	caDER, err = x509.CreateCertificate(rand.Reader, caTemplate, caTemplate, &caKey.PublicKey, caKey)
	if err != nil {
		t.Fatal(err)
	}
	caCert, err = x509.ParseCertificate(caDER)
	if err != nil {
		t.Fatal(err)
	}
	leafKey, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	leafTemplate := &x509.Certificate{
		SerialNumber: big.NewInt(2002),
		Subject:      pkix.Name{CommonName: "mini-scada-test-server"},
		NotBefore:    time.Now().Add(-time.Hour),
		NotAfter:     time.Now().Add(24 * time.Hour),
		KeyUsage:     x509.KeyUsageDigitalSignature | x509.KeyUsageKeyEncipherment,
	}
	leafDER, err = x509.CreateCertificate(rand.Reader, leafTemplate, caCert, &leafKey.PublicKey, caKey)
	if err != nil {
		t.Fatal(err)
	}
	leaf, err = x509.ParseCertificate(leafDER)
	if err != nil {
		t.Fatal(err)
	}
	return caDER, caCert, caKey, leafDER, leaf
}

func TestCRLFromConfiguredCA(t *testing.T) {
	caDER, caCert, caKey, leafDER, leaf := caAndServerCert(t)
	now := time.Now()
	fp, err := sha256Fingerprint(leafDER)
	if err != nil {
		t.Fatal(err)
	}
	other := big.NewInt(9999)
	fresh := makeCRLPEM(t, caCert, caKey, []*big.Int{other}, now.Add(-time.Hour), now.Add(time.Hour))
	crl, err := parseCRLPEM(fresh)
	if err != nil {
		t.Fatal(err)
	}
	// A CA-issued CRL is accepted when the CA certificate is configured.
	if err = verifyServerCertWithCRLAt(leafDER, fp, now, crl, caCert); err != nil {
		t.Fatalf("CA-signed CRL rejected: %v", err)
	}
	// Without the CA it must not be mistaken for a leaf-signed CRL.
	if err = verifyServerCertWithCRLAt(leafDER, fp, now, crl); err == nil {
		t.Fatal("CA-signed CRL accepted without CA identity")
	}
	// A revoked serial is rejected even when signed by the configured CA.
	revoked := makeCRLPEM(t, caCert, caKey, []*big.Int{leaf.SerialNumber}, now.Add(-time.Hour), now.Add(time.Hour))
	crl, err = parseCRLPEM(revoked)
	if err != nil {
		t.Fatal(err)
	}
	if err = verifyServerCertWithCRLAt(leafDER, fp, now, crl, caCert); err == nil || !strings.Contains(err.Error(), "revoked") {
		t.Fatalf("revoked leaf accepted: %v", err)
	}
	// A different CA cannot vouch for this leaf even with a correctly signed CRL.
	_, otherCACert, otherCAKey, _, _ := caAndServerCert(t)
	foreign := makeCRLPEM(t, otherCACert, otherCAKey, []*big.Int{other}, now.Add(-time.Hour), now.Add(time.Hour))
	crl, err = parseCRLPEM(foreign)
	if err != nil {
		t.Fatal(err)
	}
	if err = verifyServerCertWithCRLAt(leafDER, fp, now, crl, otherCACert); err == nil {
		t.Fatal("leaf accepted under an unrelated CA")
	}
	// The CA PEM parser rejects non-CA material.
	if _, err = parseCACertPEM(string(pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: leafDER}))); err == nil {
		t.Fatal("leaf accepted as CA")
	}
	if _, err = parseCACertPEM(string(pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: caDER}))); err != nil {
		t.Fatalf("CA PEM rejected: %v", err)
	}
}
