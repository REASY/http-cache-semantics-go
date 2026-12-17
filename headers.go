package cachepolicy

import (
	"net/http"
	"strings"
)

func cloneHeader(h http.Header) http.Header {
	cloned := http.Header{}
	for key, values := range h {
		copied := append([]string(nil), values...)
		cloned[http.CanonicalHeaderKey(key)] = copied
	}
	return cloned
}

func joinedHeaderValue(h http.Header, name string) string {
	return strings.Join(headerValues(h, name), ", ")
}

// normalizedJoinedHeaderValue combines multiple field lines with ", " and
// normalizes linear whitespace (OWS: SP / HTAB) per RFC 9111 section 4.1.
func normalizedJoinedHeaderValue(h http.Header, name string) string {
	values := headerValues(h, name)
	if len(values) == 0 {
		return ""
	}
	if len(values) == 1 {
		return normalizeHeaderOWS(values[0])
	}
	normalized := make([]string, len(values))
	for i, v := range values {
		normalized[i] = normalizeHeaderOWS(v)
	}
	return strings.Join(normalized, ", ")
}

func normalizeHeaderOWS(value string) string {
	var b strings.Builder
	b.Grow(len(value))
	inOWS := false
	started := false
	for i := 0; i < len(value); i++ {
		c := value[i]
		if c == ' ' || c == '\t' {
			if started {
				inOWS = true
			}
			continue
		}
		if inOWS {
			b.WriteByte(' ')
			inOWS = false
		}
		started = true
		b.WriteByte(c)
	}
	return b.String()
}

func headerPresent(h http.Header, name string) bool {
	for key := range h {
		if strings.EqualFold(key, name) {
			return true
		}
	}
	return false
}

func headerGet(h http.Header, name string) string {
	if value := h.Get(name); value != "" {
		return value
	}
	for key, values := range h {
		if strings.EqualFold(key, name) && len(values) > 0 {
			return values[0]
		}
	}
	return ""
}

func headerValues(h http.Header, name string) []string {
	values := h.Values(name)
	if len(values) > 0 {
		return values
	}
	for key, keyValues := range h {
		if strings.EqualFold(key, name) {
			return append([]string(nil), keyValues...)
		}
	}
	return nil
}

func hasHeaderToken(values []string, want string) bool {
	want = strings.ToLower(want)
	for _, value := range values {
		for _, token := range splitHTTPList(value) {
			if strings.ToLower(strings.TrimSpace(token)) == want {
				return true
			}
		}
	}
	return false
}

// hopByHopHeaders returns the RFC 9110 section 7.6.1 / RFC 9111 section 3.1
// hop-by-hop and proxy-specific headers that must not be forwarded or stored.
// Date is end-to-end and is intentionally NOT included here.
func hopByHopHeaders(headers http.Header) map[string]bool {
	remove := map[string]bool{
		"Connection":                true,
		"Keep-Alive":                true,
		"Proxy-Authenticate":        true,
		"Proxy-Authentication-Info": true,
		"Proxy-Authorization":       true,
		"TE":                        true,
		"Trailer":                   true,
		"Transfer-Encoding":         true,
		"Upgrade":                   true,
	}
	for _, value := range headerValues(headers, "Connection") {
		for _, token := range splitHTTPList(value) {
			if token = strings.TrimSpace(token); token != "" {
				remove[http.CanonicalHeaderKey(token)] = true
			}
		}
	}
	return remove
}
