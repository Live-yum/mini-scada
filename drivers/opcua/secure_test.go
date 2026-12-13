package opcua

import (
	"context"
	"crypto/rand"
	"crypto/rsa"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/pem"
	"math/big"
	"net"
	"net/url"
	"strconv"
	"testing"
	"time"

	"github.com/gopcua/opcua/server"
	"github.com/gopcua/opcua/ua"
)

// genTestCert produces a self-signed RSA 2048 certificate for a test peer. It
// returns the DER form (for the server and fingerprint), the private key, and
// PEM encodings (for the client identity).
func genTestCert(t *testing.T, cn string) (der []byte, key *rsa.PrivateKey, certPEM, keyPEM []byte) {
	t.Helper()
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	serial, err := rand.Int(rand.Reader, new(big.Int).Lsh(big.NewInt(1), 128))
	if err != nil {
		t.Fatal(err)
	}
	appURI, err := url.Parse("urn:mini-scada-test:" + cn)
	if err != nil {
		t.Fatal(err)
	}
	tmpl := &x509.Certificate{
		SerialNumber:          serial,
		Subject:               pkix.Name{CommonName: cn, Organization: []string{"mini-scada-test"}},
		NotBefore:             time.Now().Add(-time.Hour),
		NotAfter:              time.Now().Add(24 * time.Hour),
		KeyUsage:              x509.KeyUsageContentCommitment | x509.KeyUsageKeyEncipherment | x509.KeyUsageDigitalSignature | x509.KeyUsageDataEncipherment | x509.KeyUsageCertSign,
		ExtKeyUsage:           []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth, x509.ExtKeyUsageClientAuth},
		BasicConstraintsValid: true,
		DNSNames:              []string{cn},
		IPAddresses:           []net.IP{net.ParseIP("127.0.0.1")},
		URIs:                  []*url.URL{appURI},
	}
	der, err = x509.CreateCertificate(rand.Reader, tmpl, tmpl, &key.PublicKey, key)
	if err != nil {
		t.Fatal(err)
	}
	certPEM = pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der})
	keyPEM = pem.EncodeToMemory(&pem.Block{Type: "RSA PRIVATE KEY", Bytes: x509.MarshalPKCS1PrivateKey(key)})
	return der, key, certPEM, keyPEM
}

func TestSecureReadSignAndEncrypt(t *testing.T) {
	l, e := net.Listen("tcp", "127.0.0.1:0")
	if e != nil {
		t.Fatal(e)
	}
	_, p, _ := net.SplitHostPort(l.Addr().String())
	port, _ := strconv.Atoi(p)
	l.Close()

	serverDER, serverKey, _, _ := genTestCert(t, "test-server")
	_, _, clientCertPEM, clientKeyPEM := genTestCert(t, "test-client")

	s := server.New(
		server.EndPoint("127.0.0.1", port),
		server.EnableSecurity("Basic256Sha256", ua.MessageSecurityModeSignAndEncrypt),
		server.Certificate(serverDER),
		server.PrivateKey(serverKey),
		server.EnableAuthMode(ua.UserTokenTypeUserName),
		server.EnableAuthMode(ua.UserTokenTypeAnonymous),
	)
	ns := server.NewMapNamespace(s, "urn:mini-scada-test")
	ns.Data["Temperature"] = float64(42.5)
	if e = s.Start(context.Background()); e != nil {
		t.Fatal(e)
	}
	defer s.Close()

	fp, err := sha256Fingerprint(serverDER)
	if err != nil {
		t.Fatal(err)
	}
	o := Options{
		Endpoint:              "opc.tcp://127.0.0.1:" + strconv.Itoa(port),
		TimeoutMS:             5000,
		SecurityMode:          "signAndEncrypt",
		SecurityPolicy:        "Basic256Sha256",
		ServerCertFingerprint: fp,
		ClientCertPEM:         string(clientCertPEM),
		AuthMode:              "username",
	}
	creds := &Credentials{Username: "test-user", Password: "test-pass", ClientKeyPEM: string(clientKeyPEM)}

	v, e := ReadWithCredentials(context.Background(), o, creds, Source{NamespaceURI: "urn:mini-scada-test", Identifier: "s=Temperature"})
	if e != nil {
		t.Fatalf("secure read: %v", e)
	}
	if v.Value != float64(42.5) {
		t.Fatalf("value: %v", v.Value)
	}
}

func TestSecureRejectsWrongServerFingerprint(t *testing.T) {
	l, e := net.Listen("tcp", "127.0.0.1:0")
	if e != nil {
		t.Fatal(e)
	}
	_, p, _ := net.SplitHostPort(l.Addr().String())
	port, _ := strconv.Atoi(p)
	l.Close()

	serverDER, serverKey, _, _ := genTestCert(t, "test-server")
	_, _, clientCertPEM, clientKeyPEM := genTestCert(t, "test-client")

	s := server.New(
		server.EndPoint("127.0.0.1", port),
		server.EnableSecurity("Basic256Sha256", ua.MessageSecurityModeSignAndEncrypt),
		server.Certificate(serverDER),
		server.PrivateKey(serverKey),
		server.EnableAuthMode(ua.UserTokenTypeUserName),
	)
	ns := server.NewMapNamespace(s, "urn:mini-scada-test")
	ns.Data["Temperature"] = float64(42.5)
	if e = s.Start(context.Background()); e != nil {
		t.Fatal(e)
	}
	defer s.Close()

	// A wrong fingerprint must be rejected before any credential is sent.
	o := Options{
		Endpoint:              "opc.tcp://127.0.0.1:" + strconv.Itoa(port),
		TimeoutMS:             5000,
		SecurityMode:          "signAndEncrypt",
		SecurityPolicy:        "Basic256Sha256",
		ServerCertFingerprint: "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa",
		ClientCertPEM:         string(clientCertPEM),
		AuthMode:              "username",
	}
	creds := &Credentials{Username: "test-user", Password: "test-pass", ClientKeyPEM: string(clientKeyPEM)}
	if _, e = ReadWithCredentials(context.Background(), o, creds, Source{NamespaceURI: "urn:mini-scada-test", Identifier: "s=Temperature"}); e == nil {
		t.Fatal("wrong server fingerprint accepted")
	}
}

func TestSecureRejectsDowngradeToNone(t *testing.T) {
	l, e := net.Listen("tcp", "127.0.0.1:0")
	if e != nil {
		t.Fatal(e)
	}
	_, p, _ := net.SplitHostPort(l.Addr().String())
	port, _ := strconv.Atoi(p)
	l.Close()

	// A server that only advertises the anonymous None policy.
	s := server.New(server.EndPoint("127.0.0.1", port), server.EnableSecurity("None", ua.MessageSecurityModeNone), server.EnableAuthMode(ua.UserTokenTypeAnonymous))
	ns := server.NewMapNamespace(s, "urn:mini-scada-test")
	ns.Data["Temperature"] = float64(42.5)
	if e = s.Start(context.Background()); e != nil {
		t.Fatal(e)
	}
	defer s.Close()

	_, _, clientCertPEM, clientKeyPEM := genTestCert(t, "test-client")
	o := Options{
		Endpoint:              "opc.tcp://127.0.0.1:" + strconv.Itoa(port),
		TimeoutMS:             3000,
		SecurityMode:          "signAndEncrypt",
		SecurityPolicy:        "Basic256Sha256",
		ServerCertFingerprint: "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa",
		ClientCertPEM:         string(clientCertPEM),
		AuthMode:              "username",
	}
	creds := &Credentials{Username: "test-user", Password: "test-pass", ClientKeyPEM: string(clientKeyPEM)}
	// SelectEndpoint finds no SignAndEncrypt endpoint, so the channel must not
	// silently fall back to None.
	if _, e = ReadWithCredentials(context.Background(), o, creds, Source{NamespaceURI: "urn:mini-scada-test", Identifier: "s=Temperature"}); e == nil {
		t.Fatal("secure client downgraded to None")
	}
}
func TestSecureReconnectRevalidatesPinnedCertificate(t *testing.T) {
	l, e := net.Listen("tcp", "127.0.0.1:0")
	if e != nil {
		t.Fatal(e)
	}
	_, p, _ := net.SplitHostPort(l.Addr().String())
	port, _ := strconv.Atoi(p)
	l.Close()
	certA, keyA, _, _ := genTestCert(t, "server-a")
	certB, keyB, _, _ := genTestCert(t, "server-b")
	fpA, _ := sha256Fingerprint(certA)
	_, _, clientCertPEM, clientKeyPEM := genTestCert(t, "client")
	o := Options{
		Endpoint:              "opc.tcp://127.0.0.1:" + strconv.Itoa(port),
		TimeoutMS:             3000,
		SecurityMode:          "signAndEncrypt",
		SecurityPolicy:        "Basic256Sha256",
		ServerCertFingerprint: fpA,
		ClientCertPEM:         string(clientCertPEM),
	}
	creds := &Credentials{ClientKeyPEM: string(clientKeyPEM)}
	sA := server.New(
		server.EndPoint("127.0.0.1", port),
		server.EnableSecurity("Basic256Sha256", ua.MessageSecurityModeSignAndEncrypt),
		server.Certificate(certA),
		server.PrivateKey(keyA),
		server.EnableAuthMode(ua.UserTokenTypeAnonymous),
	)
	nsA := server.NewMapNamespace(sA, "urn:mini-scada-reconnect")
	nsA.Data["Temperature"] = float64(42.5)
	if e = sA.Start(context.Background()); e != nil {
		t.Fatal(e)
	}
	if _, e = ReadWithCredentials(context.Background(), o, creds, Source{NamespaceURI: "urn:mini-scada-reconnect", Identifier: "s=Temperature"}); e != nil {
		sA.Close()
		t.Fatalf("first secure read: %v", e)
	}
	sA.Close()
	sB := server.New(
		server.EndPoint("127.0.0.1", port),
		server.EnableSecurity("Basic256Sha256", ua.MessageSecurityModeSignAndEncrypt),
		server.Certificate(certB),
		server.PrivateKey(keyB),
		server.EnableAuthMode(ua.UserTokenTypeAnonymous),
	)
	nsB := server.NewMapNamespace(sB, "urn:mini-scada-reconnect")
	nsB.Data["Temperature"] = float64(42.5)
	if e = sB.Start(context.Background()); e != nil {
		t.Fatal(e)
	}
	defer sB.Close()
	if _, e = ReadWithCredentials(context.Background(), o, creds, Source{NamespaceURI: "urn:mini-scada-reconnect", Identifier: "s=Temperature"}); e == nil {
		t.Fatal("changed server certificate accepted on reconnect")
	}
}

func TestUsernameAuthenticationRejectedWhenEndpointOnlyOffersAnonymous(t *testing.T) {
	l, e := net.Listen("tcp", "127.0.0.1:0")
	if e != nil {
		t.Fatal(e)
	}
	_, p, _ := net.SplitHostPort(l.Addr().String())
	port, _ := strconv.Atoi(p)
	l.Close()
	serverDER, serverKey, _, _ := genTestCert(t, "anonymous-only")
	_, _, clientCertPEM, clientKeyPEM := genTestCert(t, "client")
	s := server.New(
		server.EndPoint("127.0.0.1", port),
		server.EnableSecurity("Basic256Sha256", ua.MessageSecurityModeSignAndEncrypt),
		server.Certificate(serverDER),
		server.PrivateKey(serverKey),
		server.EnableAuthMode(ua.UserTokenTypeAnonymous),
	)
	if e = s.Start(context.Background()); e != nil {
		t.Fatal(e)
	}
	defer s.Close()
	fp, err := sha256Fingerprint(serverDER)
	if err != nil {
		t.Fatal(err)
	}
	o := Options{
		Endpoint:              "opc.tcp://127.0.0.1:" + strconv.Itoa(port),
		TimeoutMS:             3000,
		SecurityMode:          "signAndEncrypt",
		SecurityPolicy:        "Basic256Sha256",
		ServerCertFingerprint: fp,
		ClientCertPEM:         string(clientCertPEM),
		AuthMode:              "username",
	}
	creds := &Credentials{Username: "u", Password: "p", ClientKeyPEM: string(clientKeyPEM)}
	if _, e = ReadWithCredentials(context.Background(), o, creds, Source{NamespaceURI: "urn:anonymous-only", Identifier: "s=x"}); e == nil {
		t.Fatal("username session accepted against an anonymous-only endpoint")
	}
}
