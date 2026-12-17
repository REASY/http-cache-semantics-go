package cachepolicy

import (
	"net/http"
	"testing"
	"time"
)

func TestUpstreamRevalidationWarningCases(t *testing.T) {
	req := newRequest(t, http.MethodGet, "https://example.com/old", nil)
	resp := newResponse(200, http.Header{
		"Age":           {"259200"},
		"Date":          {testBaseTime.Format(http.TimeFormat)},
		"Last-Modified": {testBaseTime.Add(-30 * 24 * time.Hour).Format(http.TimeFormat)},
	})
	p := newTestPolicy(t, req, resp, DefaultOptions())
	// RFC 9111 section 5.5 obsoleted the Warning header (no 113 heuristic warning generated).
	if got := p.ResponseHeaders(testBaseTime).Get("Warning"); got != "" {
		t.Fatalf("heuristic old response Warning = %q, want empty per RFC 9111 section 5.5", got)
	}

	warningPolicy := newTestPolicy(t, req, newResponse(200, http.Header{
		"Cache-Control": {"max-age=60"},
		"Warning":       {"199 test danger, 299 persistent warning"},
	}), DefaultOptions())
	if got := warningPolicy.ResponseHeaders(testBaseTime).Get("Warning"); got != "299 persistent warning" {
		t.Fatalf("filtered Warning = %q, want only persistent 299 warning", got)
	}
}

func TestUpstreamRevalidationUpdateCases(t *testing.T) {
	req := newRequest(t, http.MethodGet, "https://example.com/resource", http.Header{"Host": {"www.w3c.org"}})

	t.Run("ignored if validator is missing", func(t *testing.T) {
		p := newTestPolicy(t, req, newResponse(200, http.Header{
			"Cache-Control": {"max-age=111"},
			"ETag":          {`"123456789"`},
		}), DefaultOptions())
		result, err := p.AfterResponse(req, newResponse(304, http.Header{"Cache-Control": {"max-age=111"}}), testBaseTime)
		if err != nil {
			t.Fatalf("AfterResponse: %v", err)
		}
		if result.Matches {
			t.Fatalf("304 without validator should not match a stored ETag validator")
		}
	})

	t.Run("skips update of content headers", func(t *testing.T) {
		p := newTestPolicy(t, req, newResponse(200, http.Header{
			"Cache-Control":    {"max-age=111"},
			"ETag":             {`"123456789"`},
			"Content-Length":   {"1"},
			"Content-Encoding": {"gzip"},
			"Content-Range":    {"bytes 0-1/2"},
			"X-Body-Meta":      {"old"},
		}), DefaultOptions())
		result, err := p.AfterResponse(req, newResponse(304, http.Header{
			"ETag":             {`"123456789"`},
			"Content-Length":   {"2"},
			"Content-Encoding": {"br"},
			"Content-Range":    {"bytes 0-2/3"},
			"X-Body-Meta":      {"new"},
		}), testBaseTime)
		if err != nil {
			t.Fatalf("AfterResponse: %v", err)
		}
		if got := result.Headers.Get("Content-Length"); got != "1" {
			t.Fatalf("Content-Length = %q, want original", got)
		}
		if got := result.Headers.Get("Content-Encoding"); got != "gzip" {
			t.Fatalf("Content-Encoding = %q, want original", got)
		}
		if got := result.Headers.Get("Content-Range"); got != "bytes 0-1/2" {
			t.Fatalf("Content-Range = %q, want original", got)
		}
		if got := result.Headers.Get("X-Body-Meta"); got != "new" {
			t.Fatalf("X-Body-Meta = %q, want new", got)
		}
	})

	t.Run("stale-if-error revalidate no response", func(t *testing.T) {
		p := newTestPolicy(t, req, newResponse(200, http.Header{
			"Cache-Control": {"max-age=200, stale-if-error=300"},
		}), DefaultOptions())
		result, err := p.AfterResponse(req, nil, testBaseTime.Add(250*time.Second))
		if err != nil {
			t.Fatalf("AfterResponse nil stale-if-error: %v", err)
		}
		if result.Policy != p || result.Modified || !result.Matches {
			t.Fatalf("nil stale-if-error result = %+v, want same policy false/true", result)
		}
	})
}
