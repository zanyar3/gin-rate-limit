package ginratelimit

import (
	"fmt"
	"regexp"
	"strings"
	"time"
)

// compiledRule is a Rule with its period parsed and endpoint pattern compiled.
type compiledRule struct {
	endpoint string
	verb     string         // lower-case HTTP verb, or "*" for any
	pathRe   *regexp.Regexp // compiled from the path portion of the pattern
	period   time.Duration
	periodID string // original period string, used in counter keys
	limit    int64
}

// compileRule parses a Rule into a matcher.
func compileRule(r Rule) (compiledRule, error) {
	verb, pathRe, err := compileEndpoint(r.Endpoint)
	if err != nil {
		return compiledRule{}, fmt.Errorf("rule %q: %w", r.Endpoint, err)
	}
	period, err := parsePeriod(r.Period)
	if err != nil {
		return compiledRule{}, fmt.Errorf("rule %q: %w", r.Endpoint, err)
	}
	if r.Limit < 0 {
		return compiledRule{}, fmt.Errorf("rule %q: limit must not be negative", r.Endpoint)
	}
	return compiledRule{
		endpoint: r.Endpoint,
		verb:     verb,
		pathRe:   pathRe,
		period:   period,
		periodID: strings.TrimSpace(r.Period),
		limit:    r.Limit,
	}, nil
}

// matches reports whether the rule applies to a request with the given
// lower-case verb and path.
func (r compiledRule) matches(verb, path string) bool {
	if r.verb != "*" && r.verb != verb {
		return false
	}
	return r.pathRe.MatchString(path)
}

// compileEndpoint splits a "verb:path" pattern and compiles the path glob into
// an anchored regexp. A bare "*" matches everything.
func compileEndpoint(pattern string) (verb string, pathRe *regexp.Regexp, err error) {
	pattern = strings.TrimSpace(pattern)
	if pattern == "" {
		return "", nil, fmt.Errorf("empty endpoint pattern")
	}

	verb = "*"
	path := pattern
	if i := strings.Index(pattern, ":"); i >= 0 {
		verb = strings.ToLower(strings.TrimSpace(pattern[:i]))
		path = strings.TrimSpace(pattern[i+1:])
		if verb == "" {
			verb = "*"
		}
	}

	// "*" (with any verb) matches every path.
	if path == "" || path == "*" {
		return verb, regexp.MustCompile(".*"), nil
	}

	re, err := regexp.Compile("^" + globToRegexp(path) + "$")
	if err != nil {
		return "", nil, fmt.Errorf("invalid endpoint path %q: %w", path, err)
	}
	return verb, re, nil
}

// globToRegexp converts a glob (only "*" is special) into a regexp fragment,
// escaping every other regexp metacharacter.
func globToRegexp(glob string) string {
	var b strings.Builder
	for _, part := range strings.Split(glob, "*") {
		if b.Len() > 0 {
			b.WriteString(".*")
		}
		b.WriteString(regexp.QuoteMeta(part))
	}
	return b.String()
}

// endpointKey is the descriptor used when building counter keys and matching.
func endpointKey(verb, path string) string {
	return strings.ToLower(verb) + ":" + path
}
