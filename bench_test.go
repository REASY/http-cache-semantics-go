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
