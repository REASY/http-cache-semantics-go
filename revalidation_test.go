package cachepolicy

import (
	"net/http"
	"testing"
	"time"
)

func TestRevalidationHeadersAndAfterResponseMergeMatching304(t *testing.T) {
	req := newRequest(t, http.MethodGet, "https://example.com/resource", nil)
	resp := newResponse(200, http.Header{
		"Cache-Control":  {"max-age=1"},
		"ETag":           {`"abc"`},
		"Last-Modified":  {testBaseTime.Add(-time.Hour).Format(http.TimeFormat)},
		"Content-Length": {"10"},
		"X-Keep":         {"old"},
	})
	p := newTestPolicy(t, req, resp, DefaultOptions())

	conditional := p.RevalidationHeaders(req)
	if got := conditional.Get("If-None-Match"); got != `"abc"` {
		t.Fatalf("If-None-Match = %q, want stored ETag", got)
	}
	if got := conditional.Get("If-Modified-Since"); got == "" {
		t.Fatalf("If-Modified-Since missing")
	}
	if req.Header.Get("If-None-Match") != "" {
		t.Fatalf("RevalidationHeaders mutated caller request")
	}

	reval := newResponse(304, http.Header{
		"ETag":           {`"abc"`},
		"Cache-Control":  {"max-age=60"},
		"Content-Length": {"999"},
		"X-Keep":         {"new"},
	})
	result, err := p.AfterResponse(req, reval, testBaseTime.Add(2*time.Second))
	if err != nil {
		t.Fatalf("AfterResponse: %v", err)
	}
	if result.Modified || !result.Matches {
		t.Fatalf("AfterResponse flags = modified %v matches %v, want false/true", result.Modified, result.Matches)
	}
	if result.Policy == p {
		t.Fatalf("matching 304 should return an updated policy value")
	}
	if got := result.Headers.Get("X-Keep"); got != "new" {
		t.Fatalf("merged X-Keep = %q, want new", got)
	}
	if got := result.Headers.Get("Content-Length"); got != "10" {
		t.Fatalf("merged Content-Length = %q, want original", got)
	}
	if result.Policy.TimeToLive(testBaseTime.Add(2*time.Second)) != 60*time.Second {
		t.Fatalf("merged policy did not use 304 Cache-Control freshness")
	}
}

func TestAfterResponseReportsNonMatching304AndStaleIfError(t *testing.T) {
	req := newRequest(t, http.MethodGet, "https://example.com/resource", nil)
	p := newTestPolicy(t, req, newResponse(200, http.Header{
		"Cache-Control": {"max-age=1, stale-if-error=60"},
		"ETag":          {`"abc"`},
	}), DefaultOptions())

	result, err := p.AfterResponse(req, newResponse(304, http.Header{"ETag": {`"def"`}}), testBaseTime.Add(2*time.Second))
	if err != nil {
		t.Fatalf("non-matching 304 should not error: %v", err)
	}
	if result.Modified || result.Matches {
		t.Fatalf("non-matching 304 flags = modified %v matches %v, want false/false", result.Modified, result.Matches)
	}
	if result.Policy == p {
		t.Fatalf("non-matching response should create a new policy")
	}

	errorResult, err := p.AfterResponse(req, newResponse(500, nil), testBaseTime.Add(2*time.Second))
	if err != nil {
		t.Fatalf("stale-if-error should suppress validator error: %v", err)
	}
	if errorResult.Policy != p || errorResult.Modified || !errorResult.Matches {
		t.Fatalf("stale-if-error result = %+v, want same policy false/true", errorResult)
	}
}

func TestAfterResponseValidatorMatchBranches(t *testing.T) {
	req := newRequest(t, http.MethodGet, "https://example.com/resource", nil)

	weakETag := newTestPolicy(t, req, newResponse(200, http.Header{
		"Cache-Control": {"max-age=1"},
		"ETag":          {`W/"abc"`},
	}), DefaultOptions())
	result, err := weakETag.AfterResponse(req, newResponse(304, http.Header{"ETag": {`W/"abc"`}}), testBaseTime.Add(2*time.Second))
	if err != nil {
		t.Fatalf("weak ETag AfterResponse: %v", err)
	}
	if !result.Matches {
		t.Fatalf("weak ETag 304 should match")
	}

	lastModified := testBaseTime.Add(-time.Hour).Format(http.TimeFormat)
	lmPolicy := newTestPolicy(t, req, newResponse(200, http.Header{
		"Cache-Control": {"max-age=1"},
		"Last-Modified": {lastModified},
	}), DefaultOptions())
	result, err = lmPolicy.AfterResponse(req, newResponse(304, http.Header{"Last-Modified": {lastModified}}), testBaseTime.Add(2*time.Second))
	if err != nil {
		t.Fatalf("Last-Modified AfterResponse: %v", err)
	}
	if !result.Matches {
		t.Fatalf("Last-Modified 304 should match")
	}

	newRespResult, err := weakETag.AfterResponse(req, newResponse(200, http.Header{
		"Cache-Control": {"max-age=30"},
		"ETag":          {`"new"`},
	}), testBaseTime.Add(2*time.Second))
	if err != nil {
		t.Fatalf("modified AfterResponse: %v", err)
	}
	if !newRespResult.Modified || newRespResult.Matches {
		t.Fatalf("modified response flags = modified %v matches %v, want true/false", newRespResult.Modified, newRespResult.Matches)
	}
	if got := newRespResult.Policy.TimeToLive(testBaseTime.Add(2 * time.Second)); got != 30*time.Second {
		t.Fatalf("new policy TTL = %s, want 30s", got)
	}
}
