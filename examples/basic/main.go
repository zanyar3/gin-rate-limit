// Command basic is a runnable demonstration of the ginratelimit middleware.
//
// Run it with:
//
//	go run ./examples/basic
//
// then hammer an endpoint to see 429 responses and X-RateLimit-* headers:
//
//	for i in $(seq 1 12); do curl -i localhost:8080/api/ping; done
package main

import (
	"log"
	"net/http"

	"github.com/gin-gonic/gin"
	ginratelimit "github.com/zanyar3/gin-rate-limit"
)

func main() {
	limiter, err := ginratelimit.New(
		// Limit by client IP using the default in-memory store.
		ginratelimit.WithStrategy(ginratelimit.StrategyIP),

		// 5 requests/second and 100 requests/minute for everything.
		ginratelimit.WithGeneralRules(
			ginratelimit.Rule{Endpoint: "*", Period: "1s", Limit: 5},
			ginratelimit.Rule{Endpoint: "*", Period: "1m", Limit: 100},
		),

		// A tighter, endpoint-specific quota that overrides the general rules.
		ginratelimit.WithSpecificRules(
			ginratelimit.Rule{Endpoint: "get:/api/expensive", Period: "1m", Limit: 3},
		),

		// Health checks and loopback traffic bypass limiting entirely.
		ginratelimit.WithEndpointWhitelist("get:/health"),
		ginratelimit.WithIPWhitelist("127.0.0.1", "::1"),

		ginratelimit.WithQuotaExceededMessage("Whoa there — slow down."),
	)
	if err != nil {
		log.Fatalf("build limiter: %v", err)
	}
	defer limiter.Close()

	r := gin.Default()
	r.Use(limiter.Middleware())

	r.GET("/health", func(c *gin.Context) { c.String(http.StatusOK, "ok") })
	r.GET("/api/ping", func(c *gin.Context) { c.JSON(http.StatusOK, gin.H{"pong": true}) })
	r.GET("/api/expensive", func(c *gin.Context) { c.JSON(http.StatusOK, gin.H{"result": 42}) })

	log.Println("listening on :8080")
	if err := r.Run(":8080"); err != nil {
		log.Fatal(err)
	}
}
