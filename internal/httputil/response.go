package httputil

import (
	"net/http"
	"strings"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
)

const RequestIDKey = "request_id"

// ErrorBody matches TRD machine-readable error contract.
type ErrorBody struct {
	Code      string            `json:"code"`
	Message   string            `json:"message"`
	Details   map[string]string `json:"details,omitempty"`
	RequestID string            `json:"request_id"`
}

// RequestIDMiddleware attaches a sanitized correlation ID to every request and response header.
func RequestIDMiddleware() gin.HandlerFunc {
	return func(c *gin.Context) {
		rid := sanitizeRequestID(c.GetHeader("X-Request-ID"))
		c.Set(RequestIDKey, rid)
		c.Header("X-Request-ID", rid)
		c.Next()
	}
}

func sanitizeRequestID(raw string) string {
	raw = strings.TrimSpace(raw)
	if len(raw) == 0 || len(raw) > 64 {
		return uuid.NewString()
	}
	for i := 0; i < len(raw); i++ {
		ch := raw[i]
		if (ch >= 'a' && ch <= 'z') || (ch >= 'A' && ch <= 'Z') || (ch >= '0' && ch <= '9') || ch == '.' || ch == '_' || ch == '-' {
			continue
		}
		return uuid.NewString()
	}
	return raw
}

// SecurityHeadersMiddleware adds baseline hardening headers on API responses.
func SecurityHeadersMiddleware() gin.HandlerFunc {
	return func(c *gin.Context) {
		c.Header("X-Content-Type-Options", "nosniff")
		c.Header("X-Frame-Options", "DENY")
		c.Header("Referrer-Policy", "no-referrer")
		c.Header("Content-Security-Policy", "default-src 'none'; frame-ancestors 'none'")
		c.Next()
	}
}

// MaxBodyBytesMiddleware caps non-multipart request bodies to protect memory from oversized JSON payloads.
func MaxBodyBytesMiddleware(limit int64) gin.HandlerFunc {
	return func(c *gin.Context) {
		if c.Request.Body != nil && !strings.HasPrefix(strings.ToLower(c.ContentType()), "multipart/form-data") {
			c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, limit)
		}
		c.Next()
	}
}

// IsSafeURLOrText rejects dangerous script/data URI schemes in user-supplied URLs or location strings.
// Strips embedded ASCII control characters and whitespace so schemes like "java\tscript:" cannot bypass checks.
func IsSafeURLOrText(raw string, requireHTTP bool) bool {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return true
	}
	var cleaned strings.Builder
	cleaned.Grow(len(trimmed))
	for i := 0; i < len(trimmed); i++ {
		b := trimmed[i]
		if b <= 0x20 || b == 0x7f {
			continue
		}
		cleaned.WriteByte(b)
	}
	lower := strings.ToLower(cleaned.String())
	if lower == "" {
		return !requireHTTP
	}
	for _, blocked := range []string{"javascript:", "data:", "vbscript:", "file:"} {
		if strings.HasPrefix(lower, blocked) {
			return false
		}
	}
	if requireHTTP {
		return strings.HasPrefix(lower, "https://") || strings.HasPrefix(lower, "http://")
	}
	return true
}

// IsValidUUID returns true when s parses cleanly as a UUID.
func IsValidUUID(s string) bool {
	_, err := uuid.Parse(strings.TrimSpace(s))
	return err == nil
}

// RequireUUID validates a UUID parameter/field and responds with 400 validation_error on invalid input.
func RequireUUID(c *gin.Context, raw, field string) bool {
	if !IsValidUUID(raw) {
		BadRequest(c, "validation_error", field+" must be a valid UUID")
		return false
	}
	return true
}

func RequestID(c *gin.Context) string {
	if v, ok := c.Get(RequestIDKey); ok {
		if s, ok := v.(string); ok {
			return s
		}
	}
	return ""
}

func JSON(c *gin.Context, status int, data any) {
	c.JSON(status, gin.H{
		"data":       data,
		"request_id": RequestID(c),
	})
}

func Error(c *gin.Context, status int, code, message string, details map[string]string) {
	c.AbortWithStatusJSON(status, gin.H{
		"error": ErrorBody{
			Code:      code,
			Message:   message,
			Details:   details,
			RequestID: RequestID(c),
		},
	})
}

func BadRequest(c *gin.Context, code, message string) {
	Error(c, http.StatusBadRequest, code, message, nil)
}

func Unauthorized(c *gin.Context, code, message string) {
	Error(c, http.StatusUnauthorized, code, message, nil)
}

func Forbidden(c *gin.Context, code, message string) {
	Error(c, http.StatusForbidden, code, message, nil)
}

func NotFound(c *gin.Context, code, message string) {
	Error(c, http.StatusNotFound, code, message, nil)
}

func Conflict(c *gin.Context, code, message string) {
	Error(c, http.StatusConflict, code, message, nil)
}

func InternalError(c *gin.Context, message string) {
	Error(c, http.StatusInternalServerError, "internal_error", message, nil)
}
