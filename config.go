package ginratelimit

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"gopkg.in/yaml.v3"
)

// Strategy selects which request attribute identifies a caller for the purpose
// of counting requests.
type Strategy string

const (
	// StrategyIP counts requests per client IP address.
	StrategyIP Strategy = "ip"
	// StrategyClientID counts requests per client identifier header.
	StrategyClientID Strategy = "client"
)

// Rule defines a quota: at most Limit requests to endpoints matching Endpoint
// within Period.
type Rule struct {
	// Endpoint is a "verb:path" pattern, e.g. "*", "get:/api/values" or
	// "get:/api/orders/*". A missing verb (no colon) matches any verb. The
	// path supports "*" wildcards.
	Endpoint string `yaml:"endpoint" json:"endpoint"`
	// Period is a human duration such as "1s", "15m", "12h" or "1d".
	Period string `yaml:"period" json:"period"`
	// Limit is the maximum number of requests allowed within Period.
	Limit int64 `yaml:"limit" json:"limit"`
}

// Config is the declarative configuration for a Limiter. It can be built in
// code or loaded from a YAML/JSON file.
type Config struct {
	// Strategy selects IP or client-id based limiting. Defaults to StrategyIP.
	Strategy Strategy `yaml:"strategy" json:"strategy"`

	// ClientIDHeader names the header carrying the client identifier when
	// Strategy is StrategyClientID. Defaults to "X-ClientId".
	ClientIDHeader string `yaml:"client_id_header" json:"client_id_header"`

	// RealIPHeader, when set (e.g. "X-Forwarded-For"), is consulted for the
	// client IP but only if the direct peer is a trusted proxy.
	RealIPHeader string `yaml:"real_ip_header" json:"real_ip_header"`

	// TrustedProxies lists IPs/CIDRs permitted to set RealIPHeader.
	TrustedProxies []string `yaml:"trusted_proxies" json:"trusted_proxies"`

	// GeneralRules apply broadly (typically with endpoint "*").
	GeneralRules []Rule `yaml:"general_rules" json:"general_rules"`

	// SpecificRules target particular endpoints and, per period, override or
	// add to the matching general rules.
	SpecificRules []Rule `yaml:"specific_rules" json:"specific_rules"`

	// IPWhitelist lists IPs or CIDRs that bypass limiting entirely.
	IPWhitelist []string `yaml:"ip_whitelist" json:"ip_whitelist"`

	// ClientWhitelist lists client identifiers that bypass limiting entirely.
	ClientWhitelist []string `yaml:"client_whitelist" json:"client_whitelist"`

	// EndpointWhitelist lists "verb:path" patterns that bypass limiting.
	EndpointWhitelist []string `yaml:"endpoint_whitelist" json:"endpoint_whitelist"`

	// StatusCode is returned when a quota is exceeded. Defaults to 429.
	StatusCode int `yaml:"status_code" json:"status_code"`

	// QuotaExceededMessage is the "message" field of the default JSON body.
	QuotaExceededMessage string `yaml:"quota_exceeded_message" json:"quota_exceeded_message"`

	// DisableRateLimitHeaders suppresses the X-RateLimit-* response headers.
	DisableRateLimitHeaders bool `yaml:"disable_rate_limit_headers" json:"disable_rate_limit_headers"`
}

const (
	defaultClientIDHeader = "X-ClientId"
	defaultStatusCode     = 429
	defaultQuotaMessage   = "API calls quota exceeded"
)

// withDefaults returns a copy of cfg with zero-valued fields populated.
func (c Config) withDefaults() Config {
	if c.Strategy == "" {
		c.Strategy = StrategyIP
	}
	if c.ClientIDHeader == "" {
		c.ClientIDHeader = defaultClientIDHeader
	}
	if c.StatusCode == 0 {
		c.StatusCode = defaultStatusCode
	}
	if c.QuotaExceededMessage == "" {
		c.QuotaExceededMessage = defaultQuotaMessage
	}
	return c
}

// LoadConfig reads a Config from a YAML (.yaml/.yml) or JSON (.json) file. The
// format is chosen by file extension, defaulting to YAML.
func LoadConfig(path string) (Config, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return Config{}, fmt.Errorf("read config %q: %w", path, err)
	}

	var cfg Config
	switch strings.ToLower(filepath.Ext(path)) {
	case ".json":
		if err := json.Unmarshal(data, &cfg); err != nil {
			return Config{}, fmt.Errorf("parse json config %q: %w", path, err)
		}
	default:
		if err := yaml.Unmarshal(data, &cfg); err != nil {
			return Config{}, fmt.Errorf("parse yaml config %q: %w", path, err)
		}
	}
	return cfg, nil
}

// parsePeriod parses durations including the day ("d") and week ("w") units
// that time.ParseDuration does not understand.
func parsePeriod(s string) (time.Duration, error) {
	s = strings.TrimSpace(s)
	if s == "" {
		return 0, fmt.Errorf("empty period")
	}

	last := s[len(s)-1]
	if last == 'd' || last == 'w' {
		n, err := strconv.ParseFloat(s[:len(s)-1], 64)
		if err != nil {
			return 0, fmt.Errorf("invalid period %q: %w", s, err)
		}
		unit := 24 * time.Hour
		if last == 'w' {
			unit = 7 * 24 * time.Hour
		}
		return time.Duration(n * float64(unit)), nil
	}

	d, err := time.ParseDuration(s)
	if err != nil {
		return 0, fmt.Errorf("invalid period %q: %w", s, err)
	}
	if d <= 0 {
		return 0, fmt.Errorf("period %q must be positive", s)
	}
	return d, nil
}
