package cachepolicy

import (
	"net/http"
	"testing"
	"time"
)

func TestEvaluateHonorsVaryRequestDirectivesAndStaleWhileRevalidate(t *testing.T) {
	req := newRequest(t, http.MethodGet, "https://example.com/resource", http.Header{"Accept-Encoding": {"gzip"}})
	resp := newResponse(200, http.Header{
		"Cache-Control": {"max-age=5, stale-while-revalidate=20"},
		"Vary":          {"Accept-Encoding"},
	})
	p := newTestPolicy(t, req, resp, DefaultOptions())

	matching := newRequest(t, http.MethodGet, "https://example.com/resource", http.Header{"Accept-Encoding": {"gzip"}})
	if got := p.Evaluate(matching, testBaseTime.Add(2*time.Second)); got != (EvaluateResult{UseStored: true}) {
		t.Fatalf("fresh matching Evaluate = %+v, want use stored", got)
	}
	if !p.SatisfiesWithoutRevalidation(matching, testBaseTime.Add(2*time.Second)) {
		t.Fatalf("fresh matching request should satisfy without revalidation")
	}

	mismatch := newRequest(t, http.MethodGet, "https://example.com/resource", http.Header{"Accept-Encoding": {"br"}})
	if got := p.Evaluate(mismatch, testBaseTime.Add(2*time.Second)); got != (EvaluateResult{Revalidate: true}) {
		t.Fatalf("vary mismatch Evaluate = %+v, want revalidate", got)
	}

	noCache := newRequest(t, http.MethodGet, "https://example.com/resource", http.Header{
		"Accept-Encoding": {"gzip"},
		"Cache-Control":   {"no-cache"},
	})
	if got := p.Evaluate(noCache, testBaseTime.Add(2*time.Second)); got != (EvaluateResult{Revalidate: true}) {
		t.Fatalf("request no-cache Evaluate = %+v, want revalidate", got)
	}

	pragmaNoCache := newRequest(t, http.MethodGet, "https://example.com/resource", http.Header{
		"Accept-Encoding": {"gzip"},
		"Pragma":          {"no-cache"},
	})
	if got := p.Evaluate(pragmaNoCache, testBaseTime.Add(2*time.Second)); got != (EvaluateResult{Revalidate: true}) {
		t.Fatalf("request Pragma:no-cache Evaluate = %+v, want revalidate", got)
	}

	if got := p.Evaluate(matching, testBaseTime.Add(10*time.Second)); got != (EvaluateResult{UseStored: true, Asynchronous: true}) {
		t.Fatalf("stale-while-revalidate Evaluate = %+v, want async stored use", got)
	}
	if p.SatisfiesWithoutRevalidation(matching, testBaseTime.Add(10*time.Second)) {
		t.Fatalf("async stale use should not satisfy the boolean wrapper")
	}
	if got := p.Evaluate(matching, testBaseTime.Add(30*time.Second)); got != (EvaluateResult{Revalidate: true}) {
		t.Fatalf("expired stale-while-revalidate Evaluate = %+v, want revalidate", got)
	}
}

func TestEvaluateForcesRevalidationForVaryStarNoCacheAndStaleMustRevalidate(t *testing.T) {
	req := newRequest(t, http.MethodGet, "https://example.com/resource", nil)

	noCache := newTestPolicy(t, req, newResponse(200, http.Header{"Cache-Control": {"no-cache, max-age=60"}}), DefaultOptions())
	if got := noCache.Evaluate(req, testBaseTime); got != (EvaluateResult{Revalidate: true}) {
		t.Fatalf("no-cache Evaluate = %+v, want revalidate", got)
	}

	// RFC 9111 section 5.2.2.2: must-revalidate allows fresh reuse and forbids stale reuse.
	mustRevalidate := newTestPolicy(t, req, newResponse(200, http.Header{"Cache-Control": {"must-revalidate, max-age=60"}}), DefaultOptions())
	if got := mustRevalidate.Evaluate(req, testBaseTime); got != (EvaluateResult{UseStored: true}) {
		t.Fatalf("fresh must-revalidate Evaluate = %+v, want use stored", got)
	}
	staleReq := newRequest(t, http.MethodGet, "https://example.com/resource", http.Header{"Cache-Control": {"max-stale=60"}})
	if got := mustRevalidate.Evaluate(staleReq, testBaseTime.Add(61*time.Second)); got != (EvaluateResult{Revalidate: true}) {
		t.Fatalf("stale must-revalidate Evaluate = %+v, want revalidate", got)
	}

	varyStar := newTestPolicy(t, req, newResponse(200, http.Header{
		"Cache-Control": {"max-age=60"},
		"Vary":          {"*"},
	}), DefaultOptions())
	if got := varyStar.Evaluate(req, testBaseTime); got != (EvaluateResult{Revalidate: true}) {
		t.Fatalf("Vary:* Evaluate = %+v, want revalidate", got)
	}
}

func TestEvaluateRejectsMethodURLAndRequestFreshnessConstraints(t *testing.T) {
	req := newRequest(t, http.MethodGet, "https://example.com/resource", nil)
	p := newTestPolicy(t, req, newResponse(200, http.Header{"Cache-Control": {"max-age=60"}}), DefaultOptions())

	post := newRequest(t, http.MethodPost, "https://example.com/resource", nil)
	if got := p.Evaluate(post, testBaseTime); got != (EvaluateResult{Revalidate: true}) {
		t.Fatalf("method mismatch Evaluate = %+v, want revalidate", got)
	}

	otherURL := newRequest(t, http.MethodGet, "https://example.com/other", nil)
	if got := p.Evaluate(otherURL, testBaseTime); got != (EvaluateResult{Revalidate: true}) {
		t.Fatalf("URL mismatch Evaluate = %+v, want revalidate", got)
	}

	maxAgeTooSmall := newRequest(t, http.MethodGet, "https://example.com/resource", http.Header{"Cache-Control": {"max-age=5"}})
	if got := p.Evaluate(maxAgeTooSmall, testBaseTime.Add(10*time.Second)); got != (EvaluateResult{Revalidate: true}) {
		t.Fatalf("request max-age Evaluate = %+v, want revalidate", got)
	}

	minFreshUnmet := newRequest(t, http.MethodGet, "https://example.com/resource", http.Header{"Cache-Control": {"min-fresh=55"}})
	if got := p.Evaluate(minFreshUnmet, testBaseTime.Add(10*time.Second)); got != (EvaluateResult{Revalidate: true}) {
		t.Fatalf("request min-fresh Evaluate = %+v, want revalidate", got)
	}
}
