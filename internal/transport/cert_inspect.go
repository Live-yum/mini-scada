package transport

import (
	"crypto/sha256"
	"crypto/x509"
	"encoding/hex"
	"encoding/json"
	"encoding/pem"
	"io"
	"net/http"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
)

const certificateInspectLimit = 96 << 10
const certificateRevokedLimit = 100

// inspectCertificate converts an operator-provided X.509 certificate or CRL into
// the facts needed when pinning an OPC UA server: SHA-256 fingerprint, subject,
// validity and revoked serials. It never runs a trust decision and never accepts
// private keys, so a pasted key bundle cannot be stored by accident.
func (s *server) inspectCertificate(c *gin.Context) {
	c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, certificateInspectLimit)
	var request struct {
		PEM string `json:"pem"`
	}
	dec := json.NewDecoder(c.Request.Body)
	dec.DisallowUnknownFields()
	if err := dec.Decode(&request); err != nil || dec.Decode(&struct{}{}) != io.EOF || request.PEM == "" || len(request.PEM) > certificateInspectLimit || strings.Contains(request.PEM, "PRIVATE KEY") {
		fail(c, 400, "VALIDATION_ERROR", "请提供单个证书或 CRL 的 PEM，不能包含私钥")
		return
	}
	block, rest := pem.Decode([]byte(request.PEM))
	if block == nil || block.Type != "CERTIFICATE" && block.Type != "X509 CRL" {
		fail(c, 400, "VALIDATION_ERROR", "PEM 必须是证书或 CRL")
		return
	}
	if len(strings.TrimSpace(string(rest))) != 0 {
		fail(c, 400, "VALIDATION_ERROR", "一次只能检查一个 PEM 块")
		return
	}
	sum := sha256.Sum256(block.Bytes)
	if block.Type == "CERTIFICATE" {
		cert, err := x509.ParseCertificate(block.Bytes)
		if err != nil {
			fail(c, 400, "VALIDATION_ERROR", "证书无法解析")
			return
		}
		ok(c, gin.H{
			"kind":        "certificate",
			"sha256":      strings.ToLower(hex.EncodeToString(sum[:])),
			"subject":     cert.Subject.String(),
			"issuer":      cert.Issuer.String(),
			"serial":      cert.SerialNumber.String(),
			"notBefore":   cert.NotBefore.UTC().Format(time.RFC3339),
			"notAfter":    cert.NotAfter.UTC().Format(time.RFC3339),
			"expired":     time.Now().After(cert.NotAfter),
			"isCA":        cert.IsCA,
			"dnsNames":    cert.DNSNames,
			"ipAddresses": cert.IPAddresses, // rendered as strings by encoding/json
		})
		return
	}
	crl, err := x509.ParseRevocationList(block.Bytes)
	if err != nil {
		fail(c, 400, "VALIDATION_ERROR", "CRL 无法解析")
		return
	}
	revoked := make([]string, 0, certificateRevokedLimit)
	for _, entry := range crl.RevokedCertificateEntries {
		if len(revoked) >= certificateRevokedLimit {
			break
		}
		revoked = append(revoked, entry.SerialNumber.String())
	}
	result := gin.H{
		"kind":       "crl",
		"sha256":     strings.ToLower(hex.EncodeToString(sum[:])),
		"issuer":     crl.Issuer.String(),
		"thisUpdate": crl.ThisUpdate.UTC().Format(time.RFC3339),
		"revoked":    revoked,
	}
	if !crl.NextUpdate.IsZero() {
		result["nextUpdate"] = crl.NextUpdate.UTC().Format(time.RFC3339)
		result["expired"] = time.Now().After(crl.NextUpdate)
	} else {
		result["nextUpdate"] = nil
		result["expired"] = false
	}
	ok(c, result)
}
