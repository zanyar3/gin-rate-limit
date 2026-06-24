package ginratelimit

import (
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/alicebob/miniredis/v2"
	"github.com/gin-gonic/gin"
	"github.com/redis/go-redis/v9"
	"github.com/zanyar3/gin-rate-limit/store"
)

func TestMain(m *testing.M) {
	gin.SetMode(gin.TestMode)
	os.Exit(m.Run())
}

func TestRuleMatching(t *testing.T) {
	cases := []struct {
		pattern string
		verb    string
		path    string
		want    bool
	}{
		{"*", "get", "/anything", true},
		{"*", "delete", "/", true},
		{"get:/api/values", "get", "/api/values", true},
		{"get:/api/values", "post", "/api/values", false},
		{"get:/api/values", "get", "/api/values/", false},
		{"*:/api/values", "post", "/api/values", true},
		{"get:/api/orders/*", "get", "/api/orders/123", true},
		{"get:/api/orders/*", "get", "/api/orders/123/items", true},
		{"get:/api/orders/*", "get", "/api/orders", false},
		{"get:/api/orders/*", "post", "/api/orders/123", false},
		{"/health", "get", "/health", true},
		{"/health", "post", "/health", true},
		{"get:/files/*.json", "get", "/files/data.json", true},
		{"get:/files/*.json", "get", "/files/data.txt", false},
	}

	for _, tc := range cases {
		t.Run(tc.pattern+"|"+tc.verb+tc.path, func(t *testing.T) {
			r, err := compileRule(Rule{Endpoint: tc.pattern, Period: "1m", Limit: 1})
			if err != nil {
				t.Fatalf("compileRule: %v", err)
			}
			if got := r.matches(tc.verb, tc.path); got != tc.want {
				t.Fatalf("matches(%q,%q) = %v, want %v", tc.verb, tc.path, got, tc.want)
			}
		})
	}
}

func TestParsePeriod(t *testing.T) {
	cases := []struct {
		in      string
		want    time.Duration
		wantErr bool
	}{
		{"1s", time.Second, false},
		{"15m", 15 * time.Minute, false},
		{"12h", 12 * time.Hour, false},
		{"1d", 24 * time.Hour, false},
		{"2d", 48 * time.Hour, false},
		{"1w", 7 * 24 * time.Hour, false},
		{"100ms", 100 * time.Millisecond, false},
		{"", 0, true},
		{"abc", 0, true},
		{"-1s", 0, true},
	}
	for _, tc := range cases {
		t.Run(tc.in, func(t *testing.T) {
			got, err := parsePeriod(tc.in)
			if tc.wantErr {
				if err == nil {
					t.Fatalf("expected error for %q", tc.in)
				}
				return
			}
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if got != tc.want {
				t.Fatalf("parsePeriod(%q) = %v, want %v", tc.in, got, tc.want)
			}
		})
	}
}

func TestMemoryStoreCountAndReset(t *testing.T) {
	s := store.NewMemoryStore(store.WithCleanupInterval(0))
	ctx := context.Background()

	for i := int64(1); i <= 3; i++ {
		count, _, err := s.Increment(ctx, "k", time.Minute)
		if err != nil {
			t.Fatal(err)
		}
		if count != i {
			t.Fatalf("increment %d = %d, want %d", i, count, i)
		}
	}

	if err := s.Reset(ctx, "k"); err != nil {
		t.Fatal(err)
	}
	count, _, _ := s.Increment(ctx, "k", time.Minute)
	if count != 1 {
		t.Fatalf("after reset count = %d, want 1", count)
	}
}

func TestMemoryStoreExpiry(t *testing.T) {
	s := store.NewMemoryStore(store.WithCleanupInterval(0))
	ctx := context.Background()

	if c, _, _ := s.Increment(ctx, "k", 50*time.Millisecond); c != 1 {
		t.Fatalf("first count = %d, want 1", c)
	}
	if c, _, _ := s.Increment(ctx, "k", 50*time.Millisecond); c != 2 {
		t.Fatalf("second count = %d, want 2", c)
	}

	time.Sleep(70 * time.Millisecond)
	if c, _, _ := s.Increment(ctx, "k", 50*time.Millisecond); c != 1 {
		t.Fatalf("after expiry count = %d, want 1", c)
	}
}

func TestRedisStore(t *testing.T) {
	mr, err := miniredis.Run()
	if err != nil {
		t.Fatalf("miniredis: %v", err)
	}
	defer mr.Close()

	client := redis.NewClient(&redis.Options{Addr: mr.Addr()})
	defer client.Close()
	s := store.NewRedisStore(client)
	ctx := context.Background()

	for i := int64(1); i <= 3; i++ {
		count, expiresAt, err := s.Increment(ctx, "k", time.Minute)
		if err != nil {
			t.Fatal(err)
		}
		if count != i {
			t.Fatalf("increment %d = %d, want %d", i, count, i)
		}
		if expiresAt.Before(time.Now()) {
			t.Fatalf("expiresAt %v is in the past", expiresAt)
		}
	}

	mr.FastForward(time.Minute + time.Second)
	count, _, err := s.Increment(ctx, "k", time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	if count != 1 {
		t.Fatalf("after expiry count = %d, want 1", count)
	}
}

// newTestRouter builds a Gin engine that answers 200 on every route, guarded by
// the limiter.
func newTestRouter(l *Limiter) *gin.Engine {
	r := gin.New()
	r.Use(l.Middleware())
	h := func(c *gin.Context) { c.String(http.StatusOK, "ok") }
	r.Any("/*path", h)
	return r
}

func doReq(r http.Handler, method, path, ip string, headers map[string]string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(method, path, nil)
	req.RemoteAddr = ip + ":54321"
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)
	return w
}

func TestMiddlewareEnforcesLimitAndResets(t *testing.T) {
	l, err := New(
		WithStore(store.NewMemoryStore(store.WithCleanupInterval(0))),
		WithGeneralRules(Rule{Endpoint: "*", Period: "100ms", Limit: 2}),
	)
	if err != nil {
		t.Fatal(err)
	}
	r := newTestRouter(l)

	for i := 1; i <= 2; i++ {
		if w := doReq(r, http.MethodGet, "/api/x", "1.2.3.4", nil); w.Code != http.StatusOK {
			t.Fatalf("request %d code = %d, want 200", i, w.Code)
		}
	}

	w := doReq(r, http.MethodGet, "/api/x", "1.2.3.4", nil)
	if w.Code != http.StatusTooManyRequests {
		t.Fatalf("over-limit code = %d, want 429", w.Code)
	}
	if w.Header().Get(headerRetryAfter) == "" {
		t.Fatal("missing Retry-After header")
	}
	if got := w.Header().Get(headerLimit); got != "2" {
		t.Fatalf("X-RateLimit-Limit = %q, want 2", got)
	}
	if got := w.Header().Get(headerRemaining); got != "0" {
		t.Fatalf("X-RateLimit-Remaining = %q, want 0", got)
	}

	// A different IP keeps its own quota.
	if w := doReq(r, http.MethodGet, "/api/x", "9.9.9.9", nil); w.Code != http.StatusOK {
		t.Fatalf("other IP code = %d, want 200", w.Code)
	}

	// After the window elapses the original IP is allowed again.
	time.Sleep(130 * time.Millisecond)
	if w := doReq(r, http.MethodGet, "/api/x", "1.2.3.4", nil); w.Code != http.StatusOK {
		t.Fatalf("after reset code = %d, want 200", w.Code)
	}
}

func TestMiddlewareMultiplePeriods(t *testing.T) {
	l, err := New(
		WithStore(store.NewMemoryStore(store.WithCleanupInterval(0))),
		WithGeneralRules(
			Rule{Endpoint: "*", Period: "1s", Limit: 100},
			Rule{Endpoint: "*", Period: "1h", Limit: 2},
		),
	)
	if err != nil {
		t.Fatal(err)
	}
	r := newTestRouter(l)

	for i := 1; i <= 2; i++ {
		if w := doReq(r, http.MethodGet, "/x", "1.1.1.1", nil); w.Code != http.StatusOK {
			t.Fatalf("request %d code = %d, want 200", i, w.Code)
		}
	}
	// The hourly rule (limit 2) blocks the third request even though the
	// per-second rule (limit 100) is far from exhausted.
	if w := doReq(r, http.MethodGet, "/x", "1.1.1.1", nil); w.Code != http.StatusTooManyRequests {
		t.Fatalf("third request code = %d, want 429", w.Code)
	}
}

func TestMiddlewareSpecificOverridesGeneral(t *testing.T) {
	l, err := New(
		WithStore(store.NewMemoryStore(store.WithCleanupInterval(0))),
		WithGeneralRules(Rule{Endpoint: "*", Period: "1h", Limit: 100}),
		WithSpecificRules(Rule{Endpoint: "get:/api/expensive", Period: "1h", Limit: 1}),
	)
	if err != nil {
		t.Fatal(err)
	}
	r := newTestRouter(l)

	if w := doReq(r, http.MethodGet, "/api/expensive", "2.2.2.2", nil); w.Code != http.StatusOK {
		t.Fatalf("first code = %d, want 200", w.Code)
	}
	if w := doReq(r, http.MethodGet, "/api/expensive", "2.2.2.2", nil); w.Code != http.StatusTooManyRequests {
		t.Fatalf("second code = %d, want 429 (specific limit 1)", w.Code)
	}
	// A different endpoint still uses the general limit of 100.
	if w := doReq(r, http.MethodGet, "/api/cheap", "2.2.2.2", nil); w.Code != http.StatusOK {
		t.Fatalf("other endpoint code = %d, want 200", w.Code)
	}
}

func TestWhitelistBypass(t *testing.T) {
	l, err := New(
		WithStore(store.NewMemoryStore(store.WithCleanupInterval(0))),
		WithGeneralRules(Rule{Endpoint: "*", Period: "1h", Limit: 1}),
		WithIPWhitelist("10.0.0.0/8"),
		WithEndpointWhitelist("get:/health"),
	)
	if err != nil {
		t.Fatal(err)
	}
	r := newTestRouter(l)

	// Whitelisted IP range never gets limited.
	for i := 0; i < 5; i++ {
		if w := doReq(r, http.MethodGet, "/api/x", "10.1.2.3", nil); w.Code != http.StatusOK {
			t.Fatalf("whitelisted IP request %d code = %d, want 200", i, w.Code)
		}
	}
	// Whitelisted endpoint never gets limited even for non-whitelisted IPs.
	for i := 0; i < 5; i++ {
		if w := doReq(r, http.MethodGet, "/health", "8.8.8.8", nil); w.Code != http.StatusOK {
			t.Fatalf("whitelisted endpoint request %d code = %d, want 200", i, w.Code)
		}
	}
	// Non-whitelisted IP on a normal endpoint is limited after 1 request.
	if w := doReq(r, http.MethodGet, "/api/x", "8.8.8.8", nil); w.Code != http.StatusOK {
		t.Fatalf("first code = %d, want 200", w.Code)
	}
	if w := doReq(r, http.MethodGet, "/api/x", "8.8.8.8", nil); w.Code != http.StatusTooManyRequests {
		t.Fatalf("second code = %d, want 429", w.Code)
	}
}

func TestClientIDStrategy(t *testing.T) {
	l, err := New(
		WithStore(store.NewMemoryStore(store.WithCleanupInterval(0))),
		WithStrategy(StrategyClientID),
		WithClientIDHeader("X-ClientId"),
		WithGeneralRules(Rule{Endpoint: "*", Period: "1h", Limit: 1}),
		WithClientWhitelist("vip"),
	)
	if err != nil {
		t.Fatal(err)
	}
	r := newTestRouter(l)

	clientA := map[string]string{"X-ClientId": "alpha"}
	clientB := map[string]string{"X-ClientId": "beta"}
	vip := map[string]string{"X-ClientId": "vip"}

	if w := doReq(r, http.MethodGet, "/x", "5.5.5.5", clientA); w.Code != http.StatusOK {
		t.Fatalf("clientA first code = %d, want 200", w.Code)
	}
	if w := doReq(r, http.MethodGet, "/x", "5.5.5.5", clientA); w.Code != http.StatusTooManyRequests {
		t.Fatalf("clientA second code = %d, want 429", w.Code)
	}
	// Different client (same IP) is independent.
	if w := doReq(r, http.MethodGet, "/x", "5.5.5.5", clientB); w.Code != http.StatusOK {
		t.Fatalf("clientB code = %d, want 200", w.Code)
	}
	// Whitelisted client is never limited.
	for i := 0; i < 3; i++ {
		if w := doReq(r, http.MethodGet, "/x", "5.5.5.5", vip); w.Code != http.StatusOK {
			t.Fatalf("vip request %d code = %d, want 200", i, w.Code)
		}
	}
}

func TestCustomResponseWriterAndStatus(t *testing.T) {
	l, err := New(
		WithStore(store.NewMemoryStore(store.WithCleanupInterval(0))),
		WithGeneralRules(Rule{Endpoint: "*", Period: "1h", Limit: 1}),
		WithStatusCode(http.StatusServiceUnavailable),
		WithResponseWriter(func(c *gin.Context, info LimitContext) {
			c.AbortWithStatusJSON(http.StatusServiceUnavailable, gin.H{
				"error": "slow down",
				"limit": info.Limit,
			})
		}),
	)
	if err != nil {
		t.Fatal(err)
	}
	r := newTestRouter(l)

	doReq(r, http.MethodGet, "/x", "7.7.7.7", nil)
	w := doReq(r, http.MethodGet, "/x", "7.7.7.7", nil)
	if w.Code != http.StatusServiceUnavailable {
		t.Fatalf("code = %d, want 503", w.Code)
	}
	if body := w.Body.String(); body == "" || body == "ok" {
		t.Fatalf("custom body not used: %q", body)
	}
}

func TestTrustedProxyRealIP(t *testing.T) {
	l, err := New(
		WithStore(store.NewMemoryStore(store.WithCleanupInterval(0))),
		WithGeneralRules(Rule{Endpoint: "*", Period: "1h", Limit: 1}),
		WithRealIPHeader("X-Forwarded-For"),
		WithTrustedProxies("192.168.0.0/16"),
	)
	if err != nil {
		t.Fatal(err)
	}
	r := newTestRouter(l)

	// Same trusted proxy, different forwarded clients -> independent quotas.
	hdr1 := map[string]string{"X-Forwarded-For": "203.0.113.1"}
	hdr2 := map[string]string{"X-Forwarded-For": "203.0.113.2"}

	if w := doReq(r, http.MethodGet, "/x", "192.168.1.1", hdr1); w.Code != http.StatusOK {
		t.Fatalf("client1 first code = %d, want 200", w.Code)
	}
	if w := doReq(r, http.MethodGet, "/x", "192.168.1.1", hdr1); w.Code != http.StatusTooManyRequests {
		t.Fatalf("client1 second code = %d, want 429", w.Code)
	}
	if w := doReq(r, http.MethodGet, "/x", "192.168.1.1", hdr2); w.Code != http.StatusOK {
		t.Fatalf("client2 code = %d, want 200", w.Code)
	}

	// An untrusted peer's forwarded header is ignored (limited by peer IP).
	if w := doReq(r, http.MethodGet, "/x", "8.8.4.4", hdr1); w.Code != http.StatusOK {
		t.Fatalf("untrusted first code = %d, want 200", w.Code)
	}
	if w := doReq(r, http.MethodGet, "/x", "8.8.4.4", hdr1); w.Code != http.StatusTooManyRequests {
		t.Fatalf("untrusted second code = %d, want 429 (header ignored)", w.Code)
	}
}

func TestLoadConfigYAMLAndJSON(t *testing.T) {
	yamlBody := `
strategy: ip
status_code: 429
quota_exceeded_message: "too many"
general_rules:
  - endpoint: "*"
    period: "1m"
    limit: 60
specific_rules:
  - endpoint: "get:/api/heavy"
    period: "1h"
    limit: 10
ip_whitelist:
  - "127.0.0.1"
  - "10.0.0.0/8"
`
	jsonBody := `{
  "strategy": "client",
  "client_id_header": "X-API-Key",
  "general_rules": [{"endpoint": "*", "period": "1s", "limit": 5}]
}`

	dir := t.TempDir()
	yamlPath := filepath.Join(dir, "config.yaml")
	jsonPath := filepath.Join(dir, "config.json")
	if err := os.WriteFile(yamlPath, []byte(yamlBody), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(jsonPath, []byte(jsonBody), 0o600); err != nil {
		t.Fatal(err)
	}

	yCfg, err := LoadConfig(yamlPath)
	if err != nil {
		t.Fatalf("yaml: %v", err)
	}
	if yCfg.Strategy != StrategyIP || len(yCfg.GeneralRules) != 1 || yCfg.GeneralRules[0].Limit != 60 {
		t.Fatalf("unexpected yaml config: %+v", yCfg)
	}
	if len(yCfg.SpecificRules) != 1 || len(yCfg.IPWhitelist) != 2 {
		t.Fatalf("unexpected yaml rules/whitelist: %+v", yCfg)
	}

	jCfg, err := LoadConfig(jsonPath)
	if err != nil {
		t.Fatalf("json: %v", err)
	}
	if jCfg.Strategy != StrategyClientID || jCfg.ClientIDHeader != "X-API-Key" {
		t.Fatalf("unexpected json config: %+v", jCfg)
	}

	// A limiter must build from the loaded config without error.
	if _, err := NewFromConfig(yCfg); err != nil {
		t.Fatalf("NewFromConfig: %v", err)
	}
}

func TestInvalidRuleRejected(t *testing.T) {
	if _, err := New(WithGeneralRules(Rule{Endpoint: "*", Period: "nope", Limit: 1})); err == nil {
		t.Fatal("expected error for invalid period")
	}
}
