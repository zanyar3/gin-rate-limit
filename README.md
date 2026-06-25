# ginratelimit

[![Go Reference](https://pkg.go.dev/badge/github.com/zanyar3/gin-rate-limit.svg)](https://pkg.go.dev/github.com/zanyar3/gin-rate-limit)

Configurable request rate-limiting middleware for the [Gin](https://github.com/gin-gonic/gin) web framework.

- **IP and Client-ID limiting** — count requests per client IP (with trusted-proxy / `X-Forwarded-For` support) or per API-key/header.
- **General + per-endpoint rules** — apply broad quotas and override them for specific `verb:path` patterns, with wildcard matching (`*`, `get:/api/orders/*`).
- **Multiple simultaneous periods** — e.g. 10 req/sec *and* 1 000 req/day on the same endpoint.
- **Whitelisting** — bypass limiting by IP, CIDR range, client ID, or endpoint.
- **Pluggable storage** — in-memory (default, zero deps) or Redis (atomic INCR+EXPIRE via Lua); implement `CounterStore` for your own.
- **Standard headers** — `X-RateLimit-Limit`, `X-RateLimit-Remaining`, `X-RateLimit-Reset`, and `Retry-After`.
- **Configurable responses** — custom status code, JSON body, or a fully custom writer.
- **Code or file config** — functional options *or* a YAML/JSON file.

## Table of contents

- [Installation](#installation)
- [Quick start](#quick-start)
- [Usage examples](#usage-examples)
  - [1. IP rate limiting](#1-ip-rate-limiting)
  - [2. Client-ID rate limiting](#2-client-id-rate-limiting)
  - [3. Per-endpoint rules on a route group](#3-per-endpoint-rules-on-a-route-group)
  - [4. OTP / email verification throttling (per recipient)](#4-otp--email-verification-throttling-per-recipient)
  - [5. Login brute-force protection](#5-login-brute-force-protection)
  - [6. Tiered limits for a public API](#6-tiered-limits-for-a-public-api)
- [Configuration from a file](#configuration-from-a-file)
- [Redis store](#redis-store)
  - [Custom stores](#custom-stores)
- [Rule patterns](#rule-patterns)
- [Response headers](#response-headers)
- [Custom 429 responses](#custom-429-responses)
- [Concurrency & behavior notes](#concurrency--behaviour-notes)
- [License](#license)

## Installation

```bash
go get github.com/zanyar3/gin-rate-limit
```

Requires Go 1.22+. Redis support uses [`redis/go-redis/v9`](https://github.com/redis/go-redis); the in-memory store has no external dependencies.

## Quick start

```go
package main

import (
	"github.com/gin-gonic/gin"
	ginratelimit "github.com/zanyar3/gin-rate-limit"
)

func main() {
	limiter, err := ginratelimit.New(
		ginratelimit.WithGeneralRules(
			ginratelimit.Rule{Endpoint: "*", Period: "1s", Limit: 5},
		),
	)
	if err != nil {
		panic(err)
	}
	defer limiter.Close()

	r := gin.Default()
	r.Use(limiter.Middleware())
	r.GET("/ping", func(c *gin.Context) { c.String(200, "pong") })
	r.Run(":8080")
}
```

A complete runnable program lives in [`examples/basic`](examples/basic/main.go).

## Usage examples

### 1. IP rate limiting

Count requests per client IP. Behind a load balancer, trust `X-Forwarded-For` only from known proxies:

```go
limiter, _ := ginratelimit.New(
	ginratelimit.WithStrategy(ginratelimit.StrategyIP),
	ginratelimit.WithGeneralRules(
		ginratelimit.Rule{Endpoint: "*", Period: "1s", Limit: 10},
		ginratelimit.Rule{Endpoint: "*", Period: "1d", Limit: 20000},
	),
	ginratelimit.WithRealIPHeader("X-Forwarded-For"),
	ginratelimit.WithTrustedProxies("10.0.0.0/8"),
)
router.Use(limiter.Middleware())
```

### 2. Client-ID rate limiting

Identify callers by an API-key header and give trusted services unlimited access:

```go
limiter, _ := ginratelimit.New(
	ginratelimit.WithStrategy(ginratelimit.StrategyClientID),
	ginratelimit.WithClientIDHeader("X-API-Key"),
	ginratelimit.WithGeneralRules(
		ginratelimit.Rule{Endpoint: "*", Period: "1m", Limit: 100},
	),
	ginratelimit.WithClientWhitelist("internal-service"),
)
router.Use(limiter.Middleware())
```

### 3. Per-endpoint rules on a route group

General quotas apply everywhere; a specific rule tightens one endpoint. Middleware can be scoped to a group instead of the whole router:

```go
limiter, _ := ginratelimit.New(
	ginratelimit.WithGeneralRules(
		ginratelimit.Rule{Endpoint: "*", Period: "1m", Limit: 1000},
	),
	ginratelimit.WithSpecificRules(
		ginratelimit.Rule{Endpoint: "post:/api/login", Period: "15m", Limit: 5},
		ginratelimit.Rule{Endpoint: "get:/api/orders/*", Period: "1s", Limit: 2},
	),
	ginratelimit.WithEndpointWhitelist("get:/health"),
)

api := router.Group("/api")
api.Use(limiter.Middleware()) // only /api/* is limited
```

When a specific rule shares a period with a matching general rule, the specific limit wins; otherwise the periods stack.

### 4. OTP / email verification throttling (per recipient)

Throttling "send OTP" or "send email" endpoints is best done **per recipient** (the
target email/phone), so one account can't be bombed across many IPs. The recipient
normally lives in the request body, so a small middleware lifts it into a header that
a dedicated, route-scoped limiter keys on:

```go
// Runs before the limiter: copy the recipient from the JSON body into a header.
func otpKey() gin.HandlerFunc {
	return func(c *gin.Context) {
		body, _ := io.ReadAll(c.Request.Body)
		c.Request.Body = io.NopCloser(bytes.NewReader(body)) // restore for the handler

		var p struct {
			Email string `json:"email"`
			Phone string `json:"phone"`
		}
		_ = json.Unmarshal(body, &p)

		recipient := strings.ToLower(p.Email) // normalize so casing isn't a new bucket
		if recipient == "" {
			recipient = p.Phone
		}
		c.Request.Header.Set("X-OTP-Recipient", recipient)
	}
}

otpLimiter, _ := ginratelimit.New(
	ginratelimit.WithStrategy(ginratelimit.StrategyClientID),
	ginratelimit.WithClientIDHeader("X-OTP-Recipient"),
	ginratelimit.WithGeneralRules(
		ginratelimit.Rule{Endpoint: "*", Period: "10m", Limit: 3},  // 3 codes / 10 min
		ginratelimit.Rule{Endpoint: "*", Period: "1d", Limit: 10},  // hard daily cap
	),
	ginratelimit.WithQuotaExceededMessage("Too many OTP requests for this account."),
)

otp := router.Group("/api/otp")
otp.Use(otpKey(), otpLimiter.Middleware()) // recipient-keyed, only on /api/otp/*
otp.POST("/send", sendOTPHandler)
```

Validate that the recipient is non-empty *before* the limiter — an empty value makes
all such requests share one counter. Pair this with a global per-IP limiter
(example 1) for defense in depth, and use the [Redis store](#redis-store) if you run
multiple instances.

### 5. Login brute-force protection

Cap authentication attempts with a tight short window plus a daily ceiling, scoped to
the login route only:

```go
loginLimiter, _ := ginratelimit.New(
	ginratelimit.WithStrategy(ginratelimit.StrategyIP),
	ginratelimit.WithRealIPHeader("X-Forwarded-For"),
	ginratelimit.WithTrustedProxies("10.0.0.0/8"),
	ginratelimit.WithGeneralRules(
		ginratelimit.Rule{Endpoint: "*", Period: "5m", Limit: 5},   // 5 tries / 5 min
		ginratelimit.Rule{Endpoint: "*", Period: "1d", Limit: 50},  // daily ceiling
	),
	ginratelimit.WithStatusCode(http.StatusTooManyRequests),
	ginratelimit.WithQuotaExceededMessage("Too many login attempts. Try again later."),
)

router.POST("/api/login", loginLimiter.Middleware(), loginHandler)
```

### 6. Tiered limits for a public API

Apply a baseline quota to everyone, raise it for a specific path, and let trusted
internal services through unthrottled via the client whitelist:

```go
limiter, _ := ginratelimit.New(
	ginratelimit.WithStrategy(ginratelimit.StrategyClientID),
	ginratelimit.WithClientIDHeader("X-API-Key"),
	ginratelimit.WithGeneralRules(
		ginratelimit.Rule{Endpoint: "*", Period: "1m", Limit: 60},     // 60 req/min baseline
	),
	ginratelimit.WithSpecificRules(
		ginratelimit.Rule{Endpoint: "get:/api/search", Period: "1m", Limit: 600}, // hot read path
	),
	ginratelimit.WithClientWhitelist("internal-service", "monitoring"), // bypass entirely
)
router.Use(limiter.Middleware())
```

## Configuration from a file

Load rules from YAML or JSON (format chosen by extension) instead of code:

```go
limiter, err := ginratelimit.New(
	ginratelimit.WithConfigFile("config.yaml"),
	// Options after WithConfigFile still apply, e.g. a shared store:
	ginratelimit.WithStore(redisStore),
)
```

See [`examples/config.yaml`](examples/config.yaml) for a fully-commented file. The schema:

```yaml
strategy: ip                      # "ip" or "client"
client_id_header: X-ClientId
real_ip_header: X-Forwarded-For
trusted_proxies: [10.0.0.0/8]
status_code: 429
quota_exceeded_message: "API calls quota exceeded"
general_rules:
  - { endpoint: "*",                 period: "1s",  limit: 10 }
  - { endpoint: "*",                 period: "1d",  limit: 20000 }
specific_rules:
  - { endpoint: "get:/api/orders/*", period: "1s",  limit: 2 }
ip_whitelist:        [127.0.0.1, 192.168.0.0/16]
client_whitelist:    [internal-service]
endpoint_whitelist:  ["get:/health"]
```

## Redis store

For limits shared across instances, swap in the Redis store. Increment + expiry run in a single Lua script, so counters are race-free under concurrency:

```go
import (
	"github.com/redis/go-redis/v9"
	ginratelimit "github.com/zanyar3/gin-rate-limit"
	"github.com/zanyar3/gin-rate-limit/store"
)

rdb := redis.NewClient(&redis.Options{Addr: "localhost:6379"})
limiter, _ := ginratelimit.New(
	ginratelimit.WithStore(store.NewRedisStore(rdb, store.WithKeyPrefix("rl:"))),
	ginratelimit.WithGeneralRules(
		ginratelimit.Rule{Endpoint: "*", Period: "1m", Limit: 100},
	),
)
```

### Custom stores

Implement the `CounterStore` interface and pass it with `WithStore`:

```go
type CounterStore interface {
	Increment(ctx context.Context, key string, period time.Duration) (count int64, expiresAt time.Time, err error)
	Reset(ctx context.Context, key string) error
}
```

## Rule patterns

`Endpoint` is a `verb:path` pattern:

| Pattern             | Matches                                            |
|---------------------|----------------------------------------------------|
| `*`                 | every request                                      |
| `/health`           | `/health` for any verb (no verb = any)             |
| `get:/api/values`   | exactly `GET /api/values`                          |
| `*:/api/values`     | `/api/values` for any verb                         |
| `get:/api/orders/*` | `GET /api/orders/123`, `GET /api/orders/123/items` |
| `get:/files/*.json` | `GET /files/data.json`                             |

`Period` accepts `s`, `m`, `h` plus `d` (days) and `w` (weeks): `"500ms"`, `"1s"`, `"15m"`, `"12h"`, `"1d"`, `"1w"`.

## Response headers

Every limited request receives:

| Header                  | Meaning                                            |
|-------------------------|----------------------------------------------------|
| `X-RateLimit-Limit`     | limit of the most constraining matched rule        |
| `X-RateLimit-Remaining` | requests left in the current window (≥ 0)          |
| `X-RateLimit-Reset`     | Unix timestamp when the window resets              |
| `Retry-After`           | seconds until reset (only on a 429 response)       |

Headers can be disabled with `WithDisabledHeaders()`.

## Custom 429 responses

For small tweaks, override just the status code and the default message body:

```go
limiter, _ := ginratelimit.New(
	ginratelimit.WithGeneralRules(
		ginratelimit.Rule{Endpoint: "*", Period: "1m", Limit: 100},
	),
	ginratelimit.WithStatusCode(http.StatusServiceUnavailable), // 503 instead of 429
	ginratelimit.WithQuotaExceededMessage("Whoa there — slow down."),
)
```

For full control over status, body, and headers, install a `ResponseWriterFunc`. It
receives a `LimitContext` describing the rule that was violated, and is responsible
for aborting the request:

```go
limiter, _ := ginratelimit.New(
	ginratelimit.WithGeneralRules(
		ginratelimit.Rule{Endpoint: "*", Period: "1m", Limit: 100},
	),
	ginratelimit.WithResponseWriter(func(c *gin.Context, info ginratelimit.LimitContext) {
		c.AbortWithStatusJSON(http.StatusTooManyRequests, gin.H{
			"error":       "rate limit exceeded",
			"limit":       info.Limit,            // the exceeded rule's limit
			"retry_after": info.RetryAfter.Seconds(),
			"reset_at":    info.ResetAt.Unix(),   // Unix time when the window resets
			"endpoint":    info.Rule.Endpoint,    // the matched verb:path pattern
			"client":      info.Identifier,       // caller identity (IP or client ID)
		})
	}),
)
router.Use(limiter.Middleware())
```

The `LimitContext` passed to your writer exposes:

| Field        | Type            | Meaning                                  |
|--------------|-----------------|------------------------------------------|
| `Limit`      | `int64`         | the exceeded rule's limit                |
| `Remaining`  | `int64`         | requests left (0 when exceeded)          |
| `ResetAt`    | `time.Time`     | when the current window expires          |
| `RetryAfter` | `time.Duration` | how long until the window resets         |
| `Rule`       | `Rule`          | the rule that was violated               |
| `Identifier` | `string`        | the caller identity (IP or client ID)    |

When a `ResponseWriterFunc` is set it fully replaces the default JSON body and
`WithStatusCode`/`WithQuotaExceededMessage`; the `X-RateLimit-*` and `Retry-After`
headers are still written (unless disabled with `WithDisabledHeaders()`).

## Concurrency & behavior notes

- All counters are concurrency-safe (mutex-guarded map in memory; atomic Lua script in Redis).
- Counting uses a **fixed window** per period.
- The middleware **fails open**: if the store errors, the request is allowed (the error is attached via `c.Error`) rather than blocking your API on a storage outage.

## License

MIT
