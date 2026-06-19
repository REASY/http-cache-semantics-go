package cachepolicy

import (
	"sort"
	"strconv"
	"strings"
)

type cacheControl struct {
	directives map[string]string
}

func parseCacheControl(values []string) cacheControl {
	var cc cacheControl
	for _, value := range values {
		for _, part := range splitHTTPList(value) {
			name, directiveValue, _ := strings.Cut(part, "=")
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
				}
				cc.directives[name] = directiveValue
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

func (cc cacheControl) delta(name string) (int64, bool) {
	value, ok := cc.directives[strings.ToLower(name)]
	if !ok {
		return 0, false
	}
	if value == "" {
		return 0, true
	}
	for _, r := range value {
		if r < '0' || r > '9' {
			return 0, true
		}
	}
	seconds, err := strconv.ParseInt(value, 10, 64)
	if err != nil || seconds < 0 {
		return 0, true
	}
	return seconds, true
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
