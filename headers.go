package ginratelimit

import (
	"math"
	"strconv"
	"time"

	"github.com/gin-gonic/gin"
)

// Standard rate-limit response header names.
const (
	headerLimit      = "X-RateLimit-Limit"
	headerRemaining  = "X-RateLimit-Remaining"
	headerReset      = "X-RateLimit-Reset"
	headerRetryAfter = "Retry-After"
)

// writeRateLimitHeaders sets the informational X-RateLimit-* headers describing
// the most constraining rule for the current request.
func writeRateLimitHeaders(c *gin.Context, limit, remaining int64, resetAt time.Time) {
	if remaining < 0 {
		remaining = 0
	}
	c.Header(headerLimit, strconv.FormatInt(limit, 10))
	c.Header(headerRemaining, strconv.FormatInt(remaining, 10))
	c.Header(headerReset, strconv.FormatInt(resetAt.Unix(), 10))
}

// writeRetryAfter sets the Retry-After header in whole seconds, rounding up.
func writeRetryAfter(c *gin.Context, retryAfter time.Duration) {
	seconds := int64(math.Ceil(retryAfter.Seconds()))
	if seconds < 0 {
		seconds = 0
	}
	c.Header(headerRetryAfter, strconv.FormatInt(seconds, 10))
}
