package transport

import (
	"bytes"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"
)

func TestJSONBodyLimitExemptsMultipartButRejectsLargeJSON(t *testing.T) {
	gin.SetMode(gin.TestMode)
	engine := gin.New()
	engine.Use(jsonBodyLimit(1024))
	engine.POST("/x", func(c *gin.Context) {
		if _, err := c.Request.Body.Read(make([]byte, 1)); err != nil && err.Error() != "EOF" {
			// body read is not required; success only means middleware admitted it
		}
		c.Status(http.StatusOK)
	})
	large := bytes.Repeat([]byte("x"), 4096)
	multipart := httptest.NewRequest("POST", "/x", bytes.NewReader(large))
	multipart.Header.Set("Content-Type", "multipart/form-data; boundary=----x")
	multipartResponse := httptest.NewRecorder()
	engine.ServeHTTP(multipartResponse, multipart)
	if multipartResponse.Code != http.StatusOK {
		t.Fatalf("multipart rejected: %d %s", multipartResponse.Code, multipartResponse.Body)
	}
	jsonRequest := httptest.NewRequest("POST", "/x", bytes.NewReader(large))
	jsonRequest.Header.Set("Content-Type", "application/json")
	jsonResponse := httptest.NewRecorder()
	engine.ServeHTTP(jsonResponse, jsonRequest)
	if jsonResponse.Code != http.StatusRequestEntityTooLarge || !strings.Contains(jsonResponse.Body.String(), "PAYLOAD_TOO_LARGE") {
		t.Fatalf("json body not rejected: %d %s", jsonResponse.Code, jsonResponse.Body)
	}
}
