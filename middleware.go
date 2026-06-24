package ginratelimit

import (
	"net"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
)

// Middleware returns a gin.HandlerFunc enforcing the configured rules. Install
// it globally with router.Use(limiter.Middleware()) or on a specific route
// group with group.Use(limiter.Middleware()).
func (l *Limiter) Middleware() gin.HandlerFunc {
	return func(c *gin.Context) {
		verb := strings.ToLower(c.Request.Method)
		path := c.Request.URL.Path

		ipStr := l.clientIP(c)
		clientID := c.GetHeader(l.cfg.ClientIDHeader)

		if l.isWhitelisted(ipStr, clientID, verb, path) {
			c.Next()
			return
		}

		id := ipStr
		if l.cfg.Strategy == StrategyClientID {
			id = clientID
		}

		rules := l.rulesFor(verb, path)
		if len(rules) == 0 {
			c.Next()
			return
		}

		var (
			haveHeader bool
			hdrLimit   int64
			hdrRemain  int64
			hdrReset   time.Time
			blocked    *compiledRule
			blockedExp time.Time
		)

		for i := range rules {
			r := rules[i]
			key := l.counterKey(id, r)
			count, expiresAt, err := l.store.Increment(c.Request.Context(), key, r.period)
			if err != nil {
				// Fail open: a storage outage must not take down the API.
				_ = c.Error(err)
				continue
			}

			remaining := r.limit - count
			if !haveHeader || remaining < hdrRemain {
				haveHeader = true
				hdrLimit = r.limit
				hdrRemain = remaining
				hdrReset = expiresAt
			}
			if count > r.limit && blocked == nil {
				rule := r
				blocked = &rule
				blockedExp = expiresAt
			}
		}

		if !l.cfg.DisableRateLimitHeaders && haveHeader {
			writeRateLimitHeaders(c, hdrLimit, hdrRemain, hdrReset)
		}

		if blocked != nil {
			l.reject(c, id, *blocked, blockedExp)
			return
		}
		c.Next()
	}
}

// reject writes the quota-exceeded response and aborts the request.
func (l *Limiter) reject(c *gin.Context, id string, r compiledRule, expiresAt time.Time) {
	retryAfter := time.Until(expiresAt)
	if retryAfter < 0 {
		retryAfter = 0
	}
	if !l.cfg.DisableRateLimitHeaders {
		writeRetryAfter(c, retryAfter)
	}

	if l.responseWriter != nil {
		l.responseWriter(c, LimitContext{
			Limit:      r.limit,
			Remaining:  0,
			ResetAt:    expiresAt,
			RetryAfter: retryAfter,
			Rule:       Rule{Endpoint: r.endpoint, Period: r.periodID, Limit: r.limit},
			Identifier: id,
		})
		return
	}

	c.AbortWithStatusJSON(l.cfg.StatusCode, gin.H{"message": l.cfg.QuotaExceededMessage})
}

// rulesFor returns the effective rules for a request: general rules matching
// the endpoint, with any matching specific rule of the same period overriding
// or adding to them.
func (l *Limiter) rulesFor(verb, path string) []compiledRule {
	byPeriod := make(map[string]compiledRule)
	var order []string

	add := func(r compiledRule) {
		if _, seen := byPeriod[r.periodID]; !seen {
			order = append(order, r.periodID)
		}
		byPeriod[r.periodID] = r
	}

	for _, r := range l.general {
		if r.matches(verb, path) {
			add(r)
		}
	}
	for _, r := range l.specific {
		if r.matches(verb, path) {
			add(r)
		}
	}

	out := make([]compiledRule, 0, len(order))
	for _, p := range order {
		out = append(out, byPeriod[p])
	}
	return out
}

// counterKey builds the store key isolating a caller's quota for one rule.
func (l *Limiter) counterKey(id string, r compiledRule) string {
	return string(l.cfg.Strategy) + "_" + id + "_" + r.endpoint + "_" + r.periodID
}

// isWhitelisted reports whether the request bypasses limiting entirely.
func (l *Limiter) isWhitelisted(ipStr, clientID, verb, path string) bool {
	for _, w := range l.endpointWL {
		if w.matches(verb, path) {
			return true
		}
	}
	if clientID != "" {
		if _, ok := l.clientWL[clientID]; ok {
			return true
		}
	}
	if len(l.ipWL) > 0 && l.ipWL.contains(net.ParseIP(ipStr)) {
		return true
	}
	return false
}

// clientIP resolves the caller IP, honouring a trusted real-IP header when the
// direct peer is a trusted proxy.
func (l *Limiter) clientIP(c *gin.Context) string {
	remoteIP := parseHostIP(c.Request.RemoteAddr)

	if l.cfg.RealIPHeader != "" && l.trustedProxies.contains(remoteIP) {
		if h := c.GetHeader(l.cfg.RealIPHeader); h != "" {
			// X-Forwarded-For is a comma-separated list; the first entry is the
			// originating client.
			candidate := strings.TrimSpace(strings.Split(h, ",")[0])
			if net.ParseIP(candidate) != nil {
				return candidate
			}
		}
	}

	if remoteIP != nil {
		return remoteIP.String()
	}
	return c.Request.RemoteAddr
}

func parseHostIP(remoteAddr string) net.IP {
	host, _, err := net.SplitHostPort(remoteAddr)
	if err != nil {
		host = remoteAddr
	}
	return net.ParseIP(host)
}
