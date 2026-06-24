package ginratelimit

import "github.com/zanyar3/gin-rate-limit/store"

// WithConfig replaces the Limiter's configuration wholesale. Apply it before
// the field-level options below, which mutate the current configuration.
func WithConfig(cfg Config) Option {
	return func(l *Limiter) error {
		l.cfg = cfg
		return nil
	}
}

// WithConfigFile loads configuration from a YAML or JSON file. See LoadConfig.
func WithConfigFile(path string) Option {
	return func(l *Limiter) error {
		cfg, err := LoadConfig(path)
		if err != nil {
			return err
		}
		l.cfg = cfg
		return nil
	}
}

// WithStore sets the counter storage backend. When omitted an in-memory store
// is created and owned by the Limiter.
func WithStore(s store.CounterStore) Option {
	return func(l *Limiter) error {
		l.store = s
		return nil
	}
}

// WithStrategy selects IP or client-id based limiting.
func WithStrategy(s Strategy) Option {
	return func(l *Limiter) error {
		l.cfg.Strategy = s
		return nil
	}
}

// WithClientIDHeader sets the header that carries the client identifier when
// using StrategyClientID.
func WithClientIDHeader(header string) Option {
	return func(l *Limiter) error {
		l.cfg.ClientIDHeader = header
		return nil
	}
}

// WithGeneralRules appends broadly-applied rules (typically endpoint "*").
func WithGeneralRules(rules ...Rule) Option {
	return func(l *Limiter) error {
		l.cfg.GeneralRules = append(l.cfg.GeneralRules, rules...)
		return nil
	}
}

// WithSpecificRules appends endpoint-specific rules that override or add to the
// matching general rules.
func WithSpecificRules(rules ...Rule) Option {
	return func(l *Limiter) error {
		l.cfg.SpecificRules = append(l.cfg.SpecificRules, rules...)
		return nil
	}
}

// WithIPWhitelist appends IPs or CIDRs that bypass limiting.
func WithIPWhitelist(entries ...string) Option {
	return func(l *Limiter) error {
		l.cfg.IPWhitelist = append(l.cfg.IPWhitelist, entries...)
		return nil
	}
}

// WithClientWhitelist appends client identifiers that bypass limiting.
func WithClientWhitelist(ids ...string) Option {
	return func(l *Limiter) error {
		l.cfg.ClientWhitelist = append(l.cfg.ClientWhitelist, ids...)
		return nil
	}
}

// WithEndpointWhitelist appends "verb:path" patterns that bypass limiting.
func WithEndpointWhitelist(patterns ...string) Option {
	return func(l *Limiter) error {
		l.cfg.EndpointWhitelist = append(l.cfg.EndpointWhitelist, patterns...)
		return nil
	}
}

// WithRealIPHeader trusts the named header (e.g. "X-Forwarded-For") for the
// client IP, but only when the direct peer is among the trusted proxies.
func WithRealIPHeader(header string) Option {
	return func(l *Limiter) error {
		l.cfg.RealIPHeader = header
		return nil
	}
}

// WithTrustedProxies lists IPs/CIDRs permitted to set the real-IP header.
func WithTrustedProxies(entries ...string) Option {
	return func(l *Limiter) error {
		l.cfg.TrustedProxies = append(l.cfg.TrustedProxies, entries...)
		return nil
	}
}

// WithStatusCode sets the HTTP status returned when a quota is exceeded.
func WithStatusCode(code int) Option {
	return func(l *Limiter) error {
		l.cfg.StatusCode = code
		return nil
	}
}

// WithQuotaExceededMessage sets the "message" field of the default JSON body.
func WithQuotaExceededMessage(msg string) Option {
	return func(l *Limiter) error {
		l.cfg.QuotaExceededMessage = msg
		return nil
	}
}

// WithResponseWriter installs a custom handler for quota-exceeded responses,
// giving full control over status code and body.
func WithResponseWriter(fn ResponseWriterFunc) Option {
	return func(l *Limiter) error {
		l.responseWriter = fn
		return nil
	}
}

// WithDisabledHeaders suppresses the X-RateLimit-* response headers.
func WithDisabledHeaders() Option {
	return func(l *Limiter) error {
		l.cfg.DisableRateLimitHeaders = true
		return nil
	}
}
