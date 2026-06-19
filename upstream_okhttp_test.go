package cachepolicy

import (
	"net/http"
	"testing"
	"time"
)

func TestUpstreamOkHTTPStatusCodeStorageTable(t *testing.T) {
	cacheable := map[int]bool{
		200: true, 203: true, 204: true, 300: true, 301: true, 302: true,
		307: true, 308: true, 404: true, 405: true, 410: true, 414: true, 501: true,
	}
	statuses := []int{
		100, 101, 102, 200, 201, 202, 203, 204, 205, 206, 207,
		300, 301, 302, 304, 305, 306, 307, 308,
		400, 401, 402, 403, 404, 405, 406, 408, 409, 410, 411, 412, 413, 414, 415, 416, 417, 418, 429,
		500, 501, 502, 503, 504, 505, 506,
	}
	req := newRequest(t, http.MethodGet, "https://example.com/status", nil)
	for _, status := range statuses {
		t.Run(http.StatusText(status), func(t *testing.T) {
			resp := newResponse(status, http.Header{
				"Last-Modified": {"Fri, 19 Jun 2026 11:00:00 GMT"},
				"Expires":       {"Fri, 19 Jun 2026 13:00:00 GMT"},
			})
			opts := DefaultOptions()
			opts.Private = true
			p := newTestPolicy(t, req, resp, opts)
			if got := p.Storable(); got != cacheable[status] {
				t.Fatalf("Storable() for %d = %v, want %v", status, got, cacheable[status])
			}
		})
	}
}

func TestUpstreamOkHTTPStaleExtensionsAffectTimeToLiveAndEvaluation(t *testing.T) {
	req := newRequest(t, http.MethodGet, "https://example.com/stale", nil)
	opts := DefaultOptions()
	opts.Private = true

	staleIfError := newTestPolicy(t, req, newResponse(200, http.Header{
		"Cache-Control": {"max-age=60, stale-if-error=200"},
	}), opts)
	if got := staleIfError.TimeToLive(testBaseTime); got != 260*time.Second {
		t.Fatalf("stale-if-error TimeToLive() = %s, want 260s", got)
	}

	staleWhileRevalidate := newTestPolicy(t, req, newResponse(200, http.Header{
		"Cache-Control": {"max-age=60, stale-while-revalidate=200"},
	}), opts)
	if got := staleWhileRevalidate.TimeToLive(testBaseTime); got != 260*time.Second {
		t.Fatalf("stale-while-revalidate TimeToLive() = %s, want 260s", got)
	}

	stale := newTestPolicy(t, req, newResponse(200, http.Header{
		"Age":           {"100"},
		"Cache-Control": {"max-age=60, stale-while-revalidate=200"},
	}), opts)
	if !stale.Stale(testBaseTime) {
		t.Fatalf("fixture should be stale")
	}
	if stale.SatisfiesWithoutRevalidation(req, testBaseTime) {
		t.Fatalf("stale-while-revalidate requires revalidation for boolean satisfy wrapper")
	}
	if got := stale.Evaluate(req, testBaseTime); got != (EvaluateResult{UseStored: true, Asynchronous: true}) {
		t.Fatalf("Evaluate() = %+v, want async stale use", got)
	}
}

func TestUpstreamOkHTTPRequestMaxStale(t *testing.T) {
	req := newRequest(t, http.MethodGet, "https://example.com/stale", nil)
	opts := DefaultOptions()
	opts.Private = true

	p := newTestPolicy(t, req, newResponse(200, http.Header{
		"Age":           {"240"},
		"Cache-Control": {"max-age=120"},
	}), opts)
	if !p.Stale(testBaseTime) {
		t.Fatalf("fixture should be stale")
	}
	if !p.SatisfiesWithoutRevalidation(newRequest(t, http.MethodGet, "https://example.com/stale", http.Header{"Cache-Control": {"max-stale=180"}}), testBaseTime) {
		t.Fatalf("max-stale=180 should allow reuse")
	}
	if !p.SatisfiesWithoutRevalidation(newRequest(t, http.MethodGet, "https://example.com/stale", http.Header{"Cache-Control": {"max-stale"}}), testBaseTime) {
		t.Fatalf("bare max-stale should allow reuse")
	}
	if p.SatisfiesWithoutRevalidation(newRequest(t, http.MethodGet, "https://example.com/stale", http.Header{"Cache-Control": {"max-stale=10"}}), testBaseTime) {
		t.Fatalf("max-stale=10 should not allow reuse")
	}

	mustRevalidate := newTestPolicy(t, req, newResponse(200, http.Header{
		"Age":           {"360"},
		"Cache-Control": {"max-age=120, must-revalidate"},
	}), opts)
	if mustRevalidate.SatisfiesWithoutRevalidation(newRequest(t, http.MethodGet, "https://example.com/stale", http.Header{"Cache-Control": {"max-stale=180"}}), testBaseTime) {
		t.Fatalf("max-stale must not override must-revalidate")
	}
}
