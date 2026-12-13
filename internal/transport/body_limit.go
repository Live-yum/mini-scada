package transport

import (
	"net/http"
	"strings"

	"github.com/gin-gonic/gin"
)

// jsonBodyLimit rejects oversized JSON bodies with 413. Multipart uploads are
// exempt because import/asset handlers apply their own, often larger, streaming
// limits; applying the generic JSON cap here would reject valid 8–50 MiB ZIP
// uploads before the handler runs.
func jsonBodyLimit(maxBytes int64) gin.HandlerFunc {
	return func(c *gin.Context) {
		contentType := strings.ToLower(strings.TrimSpace(c.GetHeader("Content-Type")))
		if strings.HasPrefix(contentType, "multipart/form-data") {
			c.Next()
			return
		}
		if c.Request.ContentLength > maxBytes {
			fail(c, http.StatusRequestEntityTooLarge, "PAYLOAD_TOO_LARGE", "请求体超出限制")
			return
		}
		c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, maxBytes)
		c.Next()
	}
}
