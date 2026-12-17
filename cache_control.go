package cachepolicy

import (
	"errors"
	"math"
	"sort"
	"strconv"
	"strings"
	"time"
)

// maxDeltaSeconds is the RFC 9111 section 1.2.2 overflow ceiling (2^31 seconds,
// ~68 years). Clamping here prevents int64 and time.Duration nanosecond
// wraparound in freshness and age arithmetic.
const (
	maxDeltaSeconds  int64 = 1 << 31
	maxDeltaDuration       = time.Duration(maxDeltaSeconds) * time.Second
)

type cacheControl struct {
	directives map[string]string
	hasValue   map[string]bool
}

func parseCacheControl(values []string) cacheControl {
	var cc cacheControl
	for _, value := range values {
		for _, part := range splitHTTPList(value) {
			name, directiveValue, hadEq := strings.Cut(part, "=")
			name = strings.ToLower(strings.TrimSpace(name))
			if name == "" {
				continue
			}
			directiveValue = strings.TrimSpace(directiveValue)
			if len(directiveValue) >= 2 && directiveValue[0] == '"' && directiveValue[len(directiveValue)-1] == '"' {
				if unquoted, err := strconv.Unquote(directiveValue); err == nil {
					directiveValue = unquoted
				} else {
					directiveValue = strings.Trim(directiveValue, `"`)
				}
			}
			if _, exists := cc.directives[name]; !exists {
				if cc.directives == nil {
					cc.directives = make(map[string]string)
					cc.hasValue = make(map[string]bool)
				}
				cc.directives[name] = directiveValue
				cc.hasValue[name] = hadEq
			}
		}
	}
	return cc
}

func (cc cacheControl) has(name string) bool {
	_, ok := cc.directives[strings.ToLower(name)]
	return ok
}

func (cc cacheControl) value(name string) string {
	return cc.directives[strings.ToLower(name)]
}

func (cc cacheControl) hasArgument(name string) bool {
	return cc.hasValue[strings.ToLower(name)]
}

// delta parses a directive's delta-seconds value per RFC 9111 sections 1.2.2
// and 4.2.1. Malformed values return (0, true) so freshness directives fail
// conservatively to stale; overflowing integers clamp to maxDeltaSeconds.
func (cc cacheControl) delta(name string) (int64, bool) {
	value, ok := cc.directives[strings.ToLower(name)]
	if !ok {
		return 0, false
	}
	seconds, valid := parseDeltaSeconds(value)
	if !valid {
		return 0, true
	}
	return seconds, true
}

// parseDeltaSeconds parses an RFC 9111 section 1.2.2 non-negative integer,
// clamping overflowing values to maxDeltaSeconds.
func parseDeltaSeconds(value string) (int64, bool) {
	if value == "" {
		return 0, false
	}
	for _, r := range value {
		if r < '0' || r > '9' {
			return 0, false
		}
	}
	seconds, err := strconv.ParseInt(value, 10, 64)
	if err != nil {
		if errors.Is(err, strconv.ErrRange) {
			return maxDeltaSeconds, true
		}
		return 0, false
	}
	if seconds > maxDeltaSeconds {
		return maxDeltaSeconds, true
	}
	return seconds, true
}

// parseAgeHeader parses an RFC 9111 section 5.1 Age header field. When
// multiple list members are present, the first member is used; invalid values
// are ignored (0).
func parseAgeHeader(values []string) time.Duration {
	if len(values) == 0 {
		return 0
	}
	first := values[0]
	if member, _, ok := strings.Cut(first, ","); ok {
		first = member
	}
	seconds, valid := parseDeltaSeconds(strings.TrimSpace(first))
	if !valid {
		return 0
	}
	return deltaDuration(seconds)
}

func deltaDuration(seconds int64) time.Duration {
	if seconds <= 0 {
		return 0
	}
	if seconds >= maxDeltaSeconds {
		return maxDeltaDuration
	}
	return time.Duration(seconds) * time.Second
}

func saturatingAddDuration(a, b time.Duration) time.Duration {
	if b > 0 && a > math.MaxInt64-b {
		return math.MaxInt64
	}
	if b < 0 && a < math.MinInt64-b {
		return math.MinInt64
	}
	return a + b
}

func (cc cacheControl) String() string {
	if len(cc.directives) == 0 {
		return ""
	}
	keys := make([]string, 0, len(cc.directives))
	for key := range cc.directives {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	parts := make([]string, 0, len(keys))
	for _, key := range keys {
		value := cc.directives[key]
		if value == "" {
			parts = append(parts, key)
		} else {
			parts = append(parts, key+"="+value)
		}
	}
	return strings.Join(parts, ", ")
}

func splitHTTPList(value string) []string {
	var parts []string
	var b strings.Builder
	inQuote := false
	escaped := false
	for _, r := range value {
		switch {
		case escaped:
			b.WriteRune(r)
			escaped = false
		case r == '\\' && inQuote:
			b.WriteRune(r)
			escaped = true
		case r == '"':
			b.WriteRune(r)
			inQuote = !inQuote
		case r == ',' && !inQuote:
			if token := strings.TrimSpace(b.String()); token != "" {
				parts = append(parts, token)
			}
			b.Reset()
		default:
			b.WriteRune(r)
		}
	}
	if token := strings.TrimSpace(b.String()); token != "" {
		parts = append(parts, token)
	}
	return parts
}
