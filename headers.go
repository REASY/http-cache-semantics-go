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

func hopByHopHeaders(headers http.Header) map[string]bool {
	remove := map[string]bool{
		"Connection":          true,
		"Date":                true,
		"Keep-Alive":          true,
		"Proxy-Authenticate":  true,
		"Proxy-Authorization": true,
		"TE":                  true,
		"Trailer":             true,
		"Transfer-Encoding":   true,
		"Upgrade":             true,
		"Age":                 true,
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
