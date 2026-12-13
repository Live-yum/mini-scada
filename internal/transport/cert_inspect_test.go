package transport

import (
	"crypto/ed25519"
	"crypto/rand"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/json"
	"encoding/pem"
	"math/big"
	"strings"
	"testing"
	"time"
)

func ed25519CertPEM(t *testing.T, expired bool) (string, []byte) {
	t.Helper()
	public, private, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	serial, _ := rand.Int(rand.Reader, new(big.Int).Lsh(big.NewInt(1), 64))
	notBefore := time.Now().Add(-time.Hour)
	notAfter := time.Now().Add(time.Hour)
	if expired {
		notBefore = time.Now().Add(-48 * time.Hour)
		notAfter = time.Now().Add(-24 * time.Hour)
	}
	template := &x509.Certificate{
		SerialNumber: serial,
		Subject:      pkix.Name{CommonName: "opcua-test-server"},
		DNSNames:     []string{"opcua.test", "localhost"},
		NotBefore:    notBefore,
		NotAfter:     notAfter,
		KeyUsage:     x509.KeyUsageDigitalSignature | x509.KeyUsageCertSign | x509.KeyUsageCRLSign,
		IsCA:         true,
	}
	der, err := x509.CreateCertificate(rand.Reader, template, template, public, private)
	if err != nil {
		t.Fatal(err)
	}
	return string(pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der})), der
}

func TestCertificateInspectReturnsFingerprintAndMetadata(t *testing.T) {
	h := newViewHarness(t)
	certPEM, _ := ed25519CertPEM(t, false)
	res := h.do("POST", "/api/v1/settings/certificate/inspect", map[string]any{"pem": certPEM}, true)
	if res.Code != 200 || !strings.Contains(res.Body.String(), `"kind":"certificate"`) || !strings.Contains(res.Body.String(), `"expired":false`) || !strings.Contains(res.Body.String(), `"opcua.test"`) {
		t.Fatalf("inspect cert: %d %s", res.Code, res.Body)
	}
	var parsed struct {
		Data struct {
			SHA256    string   `json:"sha256"`
			Subject   string   `json:"subject"`
			DNS       []string `json:"dnsNames"`
			NotBefore string   `json:"notBefore"`
		} `json:"data"`
	}
	if err := json.Unmarshal(res.Body.Bytes(), &parsed); err != nil {
		t.Fatal(err)
	}
	if len(parsed.Data.SHA256) != 64 || parsed.Data.Subject == "" || len(parsed.Data.DNS) != 2 || parsed.Data.NotBefore == "" {
		t.Fatalf("metadata: %+v", parsed.Data)
	}
	expiredPEM, _ := ed25519CertPEM(t, true)
	res = h.do("POST", "/api/v1/settings/certificate/inspect", map[string]any{"pem": expiredPEM}, true)
	if res.Code != 200 || !strings.Contains(res.Body.String(), `"expired":true`) {
		t.Fatalf("expired cert: %d %s", res.Code, res.Body)
	}
}

func TestCertificateInspectCRLAndRejections(t *testing.T) {
	h := newViewHarness(t)
	certPEM, _ := ed25519CertPEM(t, false)
	_ = certPEM
	// Build a CRL from a fresh self-signed issuer.
	public, private, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	serial, _ := rand.Int(rand.Reader, new(big.Int).Lsh(big.NewInt(1), 64))
	template := &x509.Certificate{SerialNumber: serial, Subject: pkix.Name{CommonName: "crl-issuer"}, NotBefore: time.Now().Add(-time.Hour), NotAfter: time.Now().Add(time.Hour), KeyUsage: x509.KeyUsageCRLSign, IsCA: true}
	der, err := x509.CreateCertificate(rand.Reader, template, template, public, private)
	if err != nil {
		t.Fatal(err)
	}
	issuer, err := x509.ParseCertificate(der)
	if err != nil {
		t.Fatal(err)
	}
	revokedSerial := big.NewInt(4242)
	crlDER, err := x509.CreateRevocationList(rand.Reader, &x509.RevocationList{
		Number:                    big.NewInt(1),
		ThisUpdate:                time.Now().Add(-time.Hour),
		NextUpdate:                time.Now().Add(time.Hour),
		RevokedCertificateEntries: []x509.RevocationListEntry{{SerialNumber: revokedSerial, RevocationTime: time.Now().Add(-time.Hour)}},
	}, issuer, private)
	if err != nil {
		t.Fatal(err)
	}
	crlPEM := string(pem.EncodeToMemory(&pem.Block{Type: "X509 CRL", Bytes: crlDER}))
	res := h.do("POST", "/api/v1/settings/certificate/inspect", map[string]any{"pem": crlPEM}, true)
	if res.Code != 200 || !strings.Contains(res.Body.String(), `"kind":"crl"`) || !strings.Contains(res.Body.String(), `"4242"`) || !strings.Contains(res.Body.String(), `"expired":false`) {
		t.Fatalf("inspect crl: %d %s", res.Code, res.Body)
	}
	// A private key must never be accepted or echoed.
	_, privatePEM := func() ([]byte, string) {
		_, key, err := ed25519.GenerateKey(rand.Reader)
		if err != nil {
			t.Fatal(err)
		}
		der, err := x509.MarshalPKCS8PrivateKey(key)
		if err != nil {
			t.Fatal(err)
		}
		return der, string(pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: der}))
	}()
	res = h.do("POST", "/api/v1/settings/certificate/inspect", map[string]any{"pem": privatePEM}, true)
	if res.Code != 400 || strings.Contains(res.Body.String(), "PRIVATE KEY") {
		t.Fatalf("private key: %d %s", res.Code, res.Body)
	}
	for _, body := range []map[string]any{
		{"pem": ""},
		{"pem": "garbage"},
		{"pem": certPEM + crlPEM},
		{"pem": certPEM, "extra": 1},
		{"pem": strings.Repeat("a", certificateInspectLimit+1)},
	} {
		if res = h.do("POST", "/api/v1/settings/certificate/inspect", body, true); res.Code != 400 {
			t.Fatalf("invalid pem accepted: %d %s", res.Code, res.Body)
		}
	}
}
