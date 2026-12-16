package transport

import (
	"mini-scada/internal/scada"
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
		limit := maxBytes
		// Gin's matched route, not the user-supplied URL, selects the sole
		// larger JSON allocation. Admin authentication and CSRF still apply.
		if c.Request.Method == http.MethodPut && c.FullPath() == "/api/v1/screens/:id/draft" {
			limit = scada.MaxDraftRequestBytes
		}
		contentType := strings.ToLower(strings.TrimSpace(c.GetHeader("Content-Type")))
		if strings.HasPrefix(contentType, "multipart/form-data") {
			c.Next()
			return
		}
		if c.Request.ContentLength > limit {
			fail(c, http.StatusRequestEntityTooLarge, "PAYLOAD_TOO_LARGE", "请求体超出限制")
			return
		}
		c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, limit)
		c.Next()
	}
}
