package cachepolicy

import (
	"net/http"
	"testing"
	"time"
)

func BenchmarkTimeToLiveFreshResponse(b *testing.B) {
	req := newRequest(b, http.MethodGet, "https://example.com/data", http.Header{"Accept-Encoding": {"gzip"}})
	resp := newResponse(200, http.Header{
		"Cache-Control": {"max-age=60"},
		"Date":          {testBaseTime.Format(http.TimeFormat)},
		"ETag":          {`"abc"`},
		"Vary":          {"Accept-Encoding"},
	})
	p := newTestPolicy(b, req, resp, DefaultOptions())
	now := testBaseTime.Add(10 * time.Second)

	b.ReportAllocs()
	for i := 0; i < b.N; i++ {
		_ = p.TimeToLive(now)
	}
}

func BenchmarkEvaluateFreshVaryHit(b *testing.B) {
	req := newRequest(b, http.MethodGet, "https://example.com/data", http.Header{"Accept-Encoding": {"gzip"}})
	resp := newResponse(200, http.Header{
		"Cache-Control": {"max-age=60"},
		"Vary":          {"Accept-Encoding"},
	})
	p := newTestPolicy(b, req, resp, DefaultOptions())
	nextReq := newRequest(b, http.MethodGet, "https://example.com/data", http.Header{"Accept-Encoding": {"gzip"}})
	now := testBaseTime.Add(10 * time.Second)

	b.ReportAllocs()
	for i := 0; i < b.N; i++ {
		_ = p.Evaluate(nextReq, now)
	}
}

func BenchmarkNewPolicyCacheableResponse(b *testing.B) {
	req := newRequest(b, http.MethodGet, "https://example.com/data", http.Header{"Accept-Encoding": {"gzip"}})
	resp := newResponse(200, http.Header{
		"Cache-Control": {"public, max-age=60"},
		"Date":          {testBaseTime.Format(http.TimeFormat)},
	})
	opts := DefaultOptions()

	b.ReportAllocs()
	for i := 0; i < b.N; i++ {
		p, err := NewPolicyWithTimes(req, resp, testBaseTime, testBaseTime, opts)
		if err != nil {
			b.Fatalf("NewPolicyWithTimes: %v", err)
		}
		if !p.Storable() {
			b.Fatalf("policy is not storable")
		}
	}
}

func BenchmarkNewPolicyUncacheableResponse(b *testing.B) {
	req := newRequest(b, http.MethodPost, "https://example.com/api", nil)
	resp := newResponse(200, http.Header{
		"Cache-Control": {"no-store"},
		"Date":          {testBaseTime.Format(http.TimeFormat)},
	})
	opts := DefaultOptions()

	b.ReportAllocs()
	for i := 0; i < b.N; i++ {
		p, err := NewPolicyWithTimes(req, resp, testBaseTime, testBaseTime, opts)
		if err != nil {
			b.Fatalf("NewPolicyWithTimes: %v", err)
		}
		if p.Storable() {
			b.Fatalf("policy is unexpectedly storable")
		}
	}
}

func BenchmarkNewPolicyVaryValidatorsResponse(b *testing.B) {
	req := newRequest(b, http.MethodGet, "https://example.com/assets/app.js?v=123", http.Header{
		"Accept-Encoding": {"br, gzip"},
		"Accept-Language": {"en-US,en;q=0.9"},
	})
	resp := newResponse(200, http.Header{
		"Cache-Control": {"public, max-age=31536000, immutable, stale-while-revalidate=30"},
		"Date":          {testBaseTime.Format(http.TimeFormat)},
		"Last-Modified": {testBaseTime.Add(-24 * time.Hour).Format(http.TimeFormat)},
		"ETag":          {`"asset-v123"`},
		"Vary":          {"Accept-Encoding, Accept-Language"},
	})
	opts := DefaultOptions()

	b.ReportAllocs()
	for i := 0; i < b.N; i++ {
		p, err := NewPolicyWithTimes(req, resp, testBaseTime, testBaseTime, opts)
		if err != nil {
			b.Fatalf("NewPolicyWithTimes: %v", err)
		}
		if !p.Storable() {
			b.Fatalf("policy is not storable")
		}
	}
}
