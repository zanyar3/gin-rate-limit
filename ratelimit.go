// Package ginratelimit provides configurable request rate limiting middleware
// for the Gin web framework: IP- and client-based limiting, general and
// per-endpoint rules with multiple simultaneous periods, IP/CIDR/client
// whitelisting, pluggable counter storage (in-memory or Redis), and
// configurable quota-exceeded responses.
package ginratelimit

import (
	"fmt"
	"io"
	"net"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/zanyar3/gin-rate-limit/store"
)

// Limiter holds the compiled configuration and storage backend. Create one
// with New and install it with Middleware. A Limiter is safe for concurrent
// use.
type Limiter struct {
	cfg            Config
	store          store.CounterStore
	ownsStore      bool
	general        []compiledRule
	specific       []compiledRule
	endpointWL     []compiledRule
	clientWL       map[string]struct{}
	ipWL           ipSet
	trustedProxies ipSet
	responseWriter ResponseWriterFunc
}

// LimitContext describes the rule that produced a quota-exceeded response. It
// is passed to a custom ResponseWriterFunc.
type LimitContext struct {
	Limit      int64         // the exceeded rule's limit
	Remaining  int64         // requests left (0 when exceeded)
	ResetAt    time.Time     // when the window expires
	RetryAfter time.Duration // how long until the window resets
	Rule       Rule          // the rule that was violated
	Identifier string        // the caller identity (IP or client id)
}

// ResponseWriterFunc fully controls the HTTP response when a quota is
// exceeded. When set via WithResponseWriter it replaces the default JSON body
// and status code; the implementation is responsible for aborting the request.
type ResponseWriterFunc func(c *gin.Context, info LimitContext)

// Option configures a Limiter during New.
type Option func(*Limiter) error

// New constructs a Limiter from the given options. Without options it limits
// by IP using an in-memory store and no rules (i.e. allows everything until
// rules are added).
func New(opts ...Option) (*Limiter, error) {
	l := &Limiter{}
	for _, opt := range opts {
		if err := opt(l); err != nil {
			return nil, err
		}
	}
	if err := l.finalize(); err != nil {
		return nil, err
	}
	return l, nil
}

// NewFromConfig is a convenience wrapper that applies cfg before any further
// options.
func NewFromConfig(cfg Config, opts ...Option) (*Limiter, error) {
	return New(append([]Option{WithConfig(cfg)}, opts...)...)
}

func (l *Limiter) finalize() error {
	l.cfg = l.cfg.withDefaults()

	if l.store == nil {
		l.store = store.NewMemoryStore()
		l.ownsStore = true
	}

	var err error
	if l.general, err = compileRules(l.cfg.GeneralRules); err != nil {
		return fmt.Errorf("general rules: %w", err)
	}
	if l.specific, err = compileRules(l.cfg.SpecificRules); err != nil {
		return fmt.Errorf("specific rules: %w", err)
	}

	l.endpointWL = make([]compiledRule, 0, len(l.cfg.EndpointWhitelist))
	for _, pattern := range l.cfg.EndpointWhitelist {
		verb, pathRe, err := compileEndpoint(pattern)
		if err != nil {
			return fmt.Errorf("endpoint whitelist: %w", err)
		}
		l.endpointWL = append(l.endpointWL, compiledRule{verb: verb, pathRe: pathRe})
	}

	l.clientWL = make(map[string]struct{}, len(l.cfg.ClientWhitelist))
	for _, id := range l.cfg.ClientWhitelist {
		l.clientWL[id] = struct{}{}
	}

	if l.ipWL, err = parseIPSet(l.cfg.IPWhitelist); err != nil {
		return fmt.Errorf("ip whitelist: %w", err)
	}
	if l.trustedProxies, err = parseIPSet(l.cfg.TrustedProxies); err != nil {
		return fmt.Errorf("trusted proxies: %w", err)
	}
	return nil
}

func compileRules(rules []Rule) ([]compiledRule, error) {
	out := make([]compiledRule, 0, len(rules))
	for _, r := range rules {
		cr, err := compileRule(r)
		if err != nil {
			return nil, err
		}
		out = append(out, cr)
	}
	return out, nil
}

// Store returns the counter store in use, useful for manual resets or sharing.
func (l *Limiter) Store() store.CounterStore { return l.store }

// Close releases resources owned by the Limiter. If the Limiter created its own
// store (no WithStore option) and that store is an io.Closer, it is closed.
func (l *Limiter) Close() error {
	if l.ownsStore {
		if c, ok := l.store.(io.Closer); ok {
			return c.Close()
		}
	}
	return nil
}

// ipSet matches an IP against a list of single IPs and CIDR networks.
type ipSet []*net.IPNet

func parseIPSet(entries []string) (ipSet, error) {
	set := make(ipSet, 0, len(entries))
	for _, e := range entries {
		if e == "" {
			continue
		}
		if _, network, err := net.ParseCIDR(e); err == nil {
			set = append(set, network)
			continue
		}
		ip := net.ParseIP(e)
		if ip == nil {
			return nil, fmt.Errorf("invalid IP or CIDR %q", e)
		}
		bits := 32
		if ip.To4() == nil {
			bits = 128
		}
		set = append(set, &net.IPNet{IP: ip, Mask: net.CIDRMask(bits, bits)})
	}
	return set, nil
}

func (s ipSet) contains(ip net.IP) bool {
	if ip == nil {
		return false
	}
	for _, network := range s {
		if network.Contains(ip) {
			return true
		}
	}
	return false
}
