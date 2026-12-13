package transport

import (
	"github.com/gin-gonic/gin"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestRejectRebindingHost(t *testing.T) {
	for _, host := range []string{"evil.example:8080", "127.0.0.1.evil.example:8080", "localhost.evil.example:8080"} {
		s := &server{}
		req := httptest.NewRequest("POST", "http://"+host+"/api/v1/auth/setup", strings.NewReader(`{}`))
		req.RemoteAddr = "127.0.0.1:1234"
		req.Header.Set("Origin", "http://"+host)
		w := httptest.NewRecorder()
		s.routes().ServeHTTP(w, req)
		if w.Code != 403 {
			t.Fatalf("host %s: %d", host, w.Code)
		}
	}
	for _, host := range []string{"localhost:8080", "127.0.0.1:8080", "[::1]:8080"} {
		if !allowedHost(host) {
			t.Errorf("rejected loopback %s", host)
		}
	}
}

func TestRemoteHostIgnoresForwardedHeaders(t *testing.T) {
	c, _ := gin.CreateTestContext(httptest.NewRecorder())
	c.Request = httptest.NewRequest("POST", "http://localhost/", nil)
	c.Request.RemoteAddr = "127.0.0.1:4321"
	c.Request.Header.Set("X-Forwarded-For", "198.51.100.10")
	if got := remoteHost(c); got != "127.0.0.1" {
		t.Fatalf("remote host = %s", got)
	}
}
