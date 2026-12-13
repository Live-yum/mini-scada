package opcua

import (
	"testing"

	"github.com/gopcua/opcua/ua"
)

func TestValidateOptionsAuthMode(t *testing.T) {
	base := Options{Endpoint: "opc.tcp://127.0.0.1:4840", TimeoutMS: 1000, AllowInsecure: true}
	for _, mode := range []string{"", "none"} {
		o := base
		o.AuthMode = mode
		if e := ValidateOptions(o); e != nil {
			t.Fatalf("auth mode %q rejected: %v", mode, e)
		}
	}
	// Username authentication must never be accepted on a None or Sign-only channel.
	for _, mode := range []string{"none", "sign"} {
		o := base
		o.AuthMode = "username"
		o.SecurityMode = mode
		if e := ValidateOptions(o); e == nil {
			t.Fatalf("username with security mode %q accepted", mode)
		}
	}
	der, _, _ := crlTestCert(t)
	fp, e := sha256Fingerprint(der)
	if e != nil {
		t.Fatal(e)
	}
	secure := Options{Endpoint: "opc.tcp://127.0.0.1:4840", TimeoutMS: 1000, AuthMode: "username", SecurityMode: "signAndEncrypt", SecurityPolicy: "Basic256Sha256", ServerCertFingerprint: fp, ClientCertPEM: string(clientCertPEMForTest(t))}
	if e := ValidateOptions(secure); e != nil {
		t.Fatalf("username SignAndEncrypt rejected: %v", e)
	}
	for _, mode := range []string{"basic", "cert", "invalid"} {
		o := base
		o.AuthMode = mode
		if e := ValidateOptions(o); e == nil {
			t.Fatalf("invalid auth mode %q accepted", mode)
		}
	}
}

func TestValidCredentials(t *testing.T) {
	none := Options{Endpoint: "opc.tcp://127.0.0.1:4840", TimeoutMS: 1000, AllowInsecure: true}
	if e := validCredentials(none, nil); e != nil {
		t.Fatalf("anonymous with no creds rejected: %v", e)
	}
	if e := validCredentials(none, &Credentials{Username: "u", Password: "p"}); e == nil {
		t.Fatal("credentials without auth mode accepted")
	}
	username := Options{Endpoint: "opc.tcp://127.0.0.1:4840", TimeoutMS: 1000, AuthMode: "username", SecurityMode: "signAndEncrypt", SecurityPolicy: "Basic256Sha256"}
	if e := validCredentials(username, nil); e == nil {
		t.Fatal("username mode without credentials accepted")
	}
	if e := validCredentials(username, &Credentials{Username: "u", Password: "p", ClientKeyPEM: "x"}); e != nil {
		t.Fatalf("username mode with creds rejected: %v", e)
	}
	if e := validCredentials(username, &Credentials{Username: "", Password: "p", ClientKeyPEM: "x"}); e == nil {
		t.Fatal("empty username accepted")
	}
	insecure := Options{Endpoint: "opc.tcp://127.0.0.1:4840", TimeoutMS: 1000, AllowInsecure: true, AuthMode: "username"}
	if e := validCredentials(insecure, &Credentials{Username: "u", Password: "p"}); e == nil {
		t.Fatal("username over insecure channel accepted")
	}
}

func TestNewClientAuth(t *testing.T) {
	// newClient must build a client without connecting, but never a username client
	// over an insecure channel.
	if c, e := newClient(Options{Endpoint: "opc.tcp://127.0.0.1:4840", TimeoutMS: 1000, AllowInsecure: true, AuthMode: "username"}, &Credentials{Username: "u", Password: "p"}); e == nil || c != nil {
		t.Fatalf("insecure username client accepted: %v", e)
	}
	c, e := newClient(Options{Endpoint: "opc.tcp://127.0.0.1:4840", TimeoutMS: 1000, AllowInsecure: true}, nil)
	if e != nil || c == nil {
		t.Fatalf("anonymous client: %v", e)
	}
}

func TestRequireUsernameTokenRejectsDowngrade(t *testing.T) {
	endpoint := func(tokens ...*ua.UserTokenPolicy) *ua.EndpointDescription {
		return &ua.EndpointDescription{UserIdentityTokens: tokens}
	}
	if err := requireUsernameToken(endpoint(&ua.UserTokenPolicy{TokenType: ua.UserTokenTypeAnonymous}), "Basic256Sha256", ua.MessageSecurityModeSignAndEncrypt); err == nil {
		t.Fatal("anonymous-only endpoint accepted")
	}
	if err := requireUsernameToken(endpoint(&ua.UserTokenPolicy{TokenType: ua.UserTokenTypeUserName, SecurityPolicyURI: ua.SecurityPolicyURINone}), "Basic256Sha256", ua.MessageSecurityModeSign); err == nil {
		t.Fatal("username token with policy None accepted on Sign")
	}
	if err := requireUsernameToken(endpoint(&ua.UserTokenPolicy{TokenType: ua.UserTokenTypeUserName, SecurityPolicyURI: ua.SecurityPolicyURINone}), "Basic256Sha256", ua.MessageSecurityModeSignAndEncrypt); err != nil {
		t.Fatalf("None token policy on an encrypted channel rejected: %v", err)
	}
	if err := requireUsernameToken(endpoint(&ua.UserTokenPolicy{TokenType: ua.UserTokenTypeUserName, SecurityPolicyURI: ua.SecurityPolicyURIBasic128Rsa15}), "Basic256Sha256", ua.MessageSecurityModeSignAndEncrypt); err == nil {
		t.Fatal("username token with a different policy accepted")
	}
	if err := requireUsernameToken(endpoint(&ua.UserTokenPolicy{TokenType: ua.UserTokenTypeUserName, SecurityPolicyURI: ua.SecurityPolicyURIBasic256Sha256}), "Basic256Sha256", ua.MessageSecurityModeSignAndEncrypt); err != nil {
		t.Fatalf("valid username token rejected: %v", err)
	}
	if err := requireUsernameToken(nil, "Basic256Sha256", ua.MessageSecurityModeSignAndEncrypt); err == nil {
		t.Fatal("nil endpoint accepted")
	}
}
