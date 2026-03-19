package gateway

import (
	"net/http"

	"github.com/gin-gonic/gin"
)

// JSONError renders the platform's standard JSON error envelope.
func JSONError(c *gin.Context, status int, code, detail string) {
	c.JSON(status, gin.H{
		"error": gin.H{
			"code":   code,
			"detail": detail,
		},
	})
}

func writeHeaders(dst, src http.Header) {
	for key, values := range src {
		dst.Del(key)
		for _, value := range values {
			dst.Add(key, value)
		}
	}
}
