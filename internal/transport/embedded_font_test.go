package transport

import (
	"bytes"
	"net/http"
	"testing"
)

// Published screens can request the font before authenticating. It must be the
// actual embedded TTF, not the HTML fallback or an authenticated API response.
func TestEmbeddedFontPublicAndCacheable(t *testing.T) {
	h := newViewHarness(t)
	response := h.do(http.MethodGet, "/fonts/noto-sans-sc.ttf", nil, false)
	if response.Code != http.StatusOK || response.Header().Get("Content-Type") != "font/ttf" || response.Header().Get("Cache-Control") == "" {
		t.Fatalf("font response: %d, %v", response.Code, response.Header())
	}
	if response.Body.Len() < 1000000 || !bytes.Equal(response.Body.Bytes()[:4], []byte{0, 1, 0, 0}) {
		t.Fatal("response is not the embedded TrueType font")
	}
	head := h.do(http.MethodHead, "/fonts/noto-sans-sc.ttf", nil, false)
	if head.Code != http.StatusOK || head.Body.Len() != 0 || head.Header().Get("Content-Length") != response.Header().Get("Content-Length") {
		t.Fatalf("font HEAD: %d, %v", head.Code, head.Header())
	}
}
