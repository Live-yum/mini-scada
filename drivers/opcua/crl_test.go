package opcua

import (
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/pem"
	"math/big"
	"strings"
	"testing"
	"time"
)

func crlTestCert(t *testing.T) (der []byte, cert *x509.Certificate, key *rsa.PrivateKey) {
	t.Helper()
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	serial, err := rand.Int(rand.Reader, new(big.Int).Lsh(big.NewInt(1), 128))
	if err != nil {
		t.Fatal(err)
	}
	publicKey, err := x509.MarshalPKIXPublicKey(&key.PublicKey)
	if err != nil {
		t.Fatal(err)
	}
	keyID := sha256.Sum256(publicKey)
	tmpl := &x509.Certificate{
		SerialNumber:          serial,
		SubjectKeyId:          keyID[:20],
		Subject:               pkix.Name{CommonName: "crl-test"},
		NotBefore:             time.Now().Add(-time.Hour),
		NotAfter:              time.Now().Add(24 * time.Hour),
		KeyUsage:              x509.KeyUsageDigitalSignature | x509.KeyUsageKeyEncipherment | x509.KeyUsageCertSign | x509.KeyUsageCRLSign,
		IsCA:                  true,
		BasicConstraintsValid: true,
	}
	der, err = x509.CreateCertificate(rand.Reader, tmpl, tmpl, &key.PublicKey, key)
	if err != nil {
		t.Fatal(err)
	}
	cert, err = x509.ParseCertificate(der)
	if err != nil {
		t.Fatal(err)
	}
	return der, cert, key
}

func clientCertPEMForTest(t *testing.T) []byte {
	t.Helper()
	der, _, _ := crlTestCert(t)
	return pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der})
}

func makeCRLPEM(t *testing.T, issuer *x509.Certificate, signer *rsa.PrivateKey, revoked []*big.Int, thisUpdate, nextUpdate time.Time) string {
	t.Helper()
	entries := make([]x509.RevocationListEntry, 0, len(revoked))
	for _, serial := range revoked {
		entries = append(entries, x509.RevocationListEntry{SerialNumber: serial, RevocationTime: thisUpdate})
	}
	tmpl := &x509.RevocationList{
		Number:                    big.NewInt(1),
		ThisUpdate:                thisUpdate,
		NextUpdate:                nextUpdate,
		RevokedCertificateEntries: entries,
	}
	der, err := x509.CreateRevocationList(rand.Reader, tmpl, issuer, signer)
	if err != nil {
		t.Fatal(err)
	}
	return string(pem.EncodeToMemory(&pem.Block{Type: "X509 CRL", Bytes: der}))
}

func TestServerCRLRevocationAndFreshness(t *testing.T) {
	der, cert, key := crlTestCert(t)
	now := time.Now()
	fp, err := sha256Fingerprint(der)
	if err != nil {
		t.Fatal(err)
	}
	// A CRL covering another serial keeps the certificate valid.
	other := big.NewInt(12345)
	fresh := makeCRLPEM(t, cert, key, []*big.Int{other}, now.Add(-time.Hour), now.Add(time.Hour))
	crl, err := parseCRLPEM(fresh)
	if err != nil {
		t.Fatal(err)
	}
	if err = verifyServerCertWithCRLAt(der, fp, now, crl); err != nil {
		t.Fatalf("unrevoked certificate rejected: %v", err)
	}
	// A CRL listing this serial revokes it.
	revoking := makeCRLPEM(t, cert, key, []*big.Int{cert.SerialNumber}, now.Add(-time.Hour), now.Add(time.Hour))
	crl, err = parseCRLPEM(revoking)
	if err != nil {
		t.Fatal(err)
	}
	if err = verifyServerCertWithCRLAt(der, fp, now, crl); err == nil || !strings.Contains(err.Error(), "revoked") {
		t.Fatalf("revoked certificate accepted: %v", err)
	}
	// A stale CRL fails closed instead of being ignored.
	stale := makeCRLPEM(t, cert, key, []*big.Int{other}, now.Add(-48*time.Hour), now.Add(-24*time.Hour))
	crl, err = parseCRLPEM(stale)
	if err != nil {
		t.Fatal(err)
	}
	if err = verifyServerCertWithCRLAt(der, fp, now, crl); err == nil || !strings.Contains(err.Error(), "expired") {
		t.Fatalf("stale CRL accepted: %v", err)
	}
	// A CRL not yet valid is rejected too.
	future := makeCRLPEM(t, cert, key, []*big.Int{other}, now.Add(time.Hour), now.Add(2*time.Hour))
	crl, err = parseCRLPEM(future)
	if err != nil {
		t.Fatal(err)
	}
	if err = verifyServerCertWithCRLAt(der, fp, now, crl); err == nil {
		t.Fatal("not-yet-valid CRL accepted")
	}
	// A CRL signed by an unrelated key cannot vouch for the certificate.
	_, _, otherKey := crlTestCert(t)
	foreign := makeCRLPEM(t, cert, otherKey, []*big.Int{other}, now.Add(-time.Hour), now.Add(time.Hour))
	crl, err = parseCRLPEM(foreign)
	if err != nil {
		t.Fatal(err)
	}
	if err = verifyServerCertWithCRLAt(der, fp, now, crl); err == nil {
		t.Fatal("foreign-signed CRL accepted")
	}
}

func TestCRLConfigurationValidation(t *testing.T) {
	der, cert, key := crlTestCert(t)
	fp, err := sha256Fingerprint(der)
	if err != nil {
		t.Fatal(err)
	}
	valid := makeCRLPEM(t, cert, key, nil, time.Now().Add(-time.Hour), time.Now().Add(time.Hour))
	base := Options{Endpoint: "opc.tcp://127.0.0.1:4840", TimeoutMS: 1000, SecurityMode: "signAndEncrypt", SecurityPolicy: "Basic256Sha256", ServerCertFingerprint: fp, ClientCertPEM: string(clientCertPEMForTest(t)), ServerCRLPEM: valid}
	if e := ValidateOptions(base); e != nil {
		t.Fatalf("valid CRL rejected: %v", e)
	}
	bad := base
	bad.ServerCRLPEM = "not a crl"
	if e := ValidateOptions(bad); e == nil {
		t.Fatal("invalid CRL accepted")
	}
	// A CRL on the insecure anonymous mode is a configuration error.
	bad = Options{Endpoint: "opc.tcp://127.0.0.1:4840", TimeoutMS: 1000, AllowInsecure: true, ServerCRLPEM: valid}
	if e := ValidateOptions(bad); e == nil {
		t.Fatal("CRL accepted without a secure channel")
	}
}

func TestCRLFreshnessRequiresNextUpdateAndMaxAge(t *testing.T) {
	der, cert, key := crlTestCert(t)
	now := time.Now()
	fp, err := sha256Fingerprint(der)
	if err != nil {
		t.Fatal(err)
	}
	// A CRL without nextUpdate is not accepted as fresh.
	if err = verifyServerCertWithCRLAt(der, fp, now, &x509.RevocationList{ThisUpdate: now}); err == nil || !strings.Contains(err.Error(), "nextUpdate") {
		t.Fatalf("CRL without nextUpdate accepted: %v", err)
	}
	// An old thisUpdate is rejected even when nextUpdate is still in the future.
	old := makeCRLPEM(t, cert, key, nil, now.Add(-30*24*time.Hour), now.Add(time.Hour))
	crl, err := parseCRLPEM(old)
	if err != nil {
		t.Fatal(err)
	}
	if err = verifyServerCertWithCRLAt(der, fp, now, crl); err == nil || !strings.Contains(err.Error(), "too old") {
		t.Fatalf("stale CRL accepted: %v", err)
	}
}
