// Package transport is the HTTP transport boundary for the Mini SCADA
// backend. It owns the JSON response envelope and the health probes so that
// domain packages can depend on a stable wire contract instead of gin details.
//
// The envelope shape is part of the public API contract and must not change:
//
//	success: {"data": <any>, "requestId": "<hex>"}
//	failure: {"error": {"code": "...", "message": "...", "details": [...]}, "requestId": "<hex>"}
//
// Successes never carry an "error" key and failures never carry a "data" key;
// "details" is always present (empty array when there are no field details).
package transport

import (
	"net/http"

	"github.com/gin-gonic/gin"
)

// requestIDKey is the gin context key set by the request-ID middleware in the
// transport composition root (internal/transport). Keeping the key here lets
// this helper package own the wire contract without importing its parent.
const requestIDKey = "requestId"

// OK writes the success envelope with HTTP 200.
func OK(c *gin.Context, data any) {
	c.JSON(http.StatusOK, gin.H{"data": data, "requestId": requestID(c)})
}

// Fail writes the error envelope with the given status code and aborts the
// remaining handler chain.
func Fail(c *gin.Context, status int, code, message string) {
	c.AbortWithStatusJSON(status, gin.H{
		"error":     gin.H{"code": code, "message": message, "details": []any{}},
		"requestId": requestID(c),
	})
}

// FailFields writes a validation error envelope with per-field details as
// required by the API contract: details:[{field,reason}]. The field order is
// preserved.
func FailFields(c *gin.Context, status int, code, message string, fields ...[2]string) {
	details := make([]any, 0, len(fields))
	for _, field := range fields {
		details = append(details, gin.H{"field": field[0], "reason": field[1]})
	}
	c.AbortWithStatusJSON(status, gin.H{
		"error":     gin.H{"code": code, "message": message, "details": details},
		"requestId": requestID(c),
	})
}

func requestID(c *gin.Context) string { return c.GetString(requestIDKey) }
