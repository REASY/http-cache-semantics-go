package cachepolicy

import (
	"encoding/json"
	"net/http"
	"testing"
	"time"
)

var testBaseTime = time.Date(2026, 6, 19, 12, 0, 0, 0, time.UTC)

type testHelper interface {
	Helper()
	Fatalf(format string, args ...any)
}

func newRequest(t testHelper, method, url string, headers http.Header) *http.Request {
	t.Helper()

	req, err := http.NewRequest(method, url, nil)
	if err != nil {
		t.Fatalf("new request: %v", err)
	}
	req.Header = headers.Clone()
	return req
}

func newResponse(status int, headers http.Header) *http.Response {
	return &http.Response{
		StatusCode: status,
		Header:     headers.Clone(),
	}
}

func newTestPolicy(t testHelper, req *http.Request, resp *http.Response, opts Options) *Policy {
	t.Helper()

	p, err := NewPolicyWithTimes(req, resp, testBaseTime, testBaseTime, opts)
	if err != nil {
		t.Fatalf("NewPolicyWithTimes: %v", err)
	}
	return p
}

func TestStoreDecisionSharedCacheSafetyAndExplicitFreshness(t *testing.T) {
	opts := DefaultOptions()
	authReq := newRequest(t, http.MethodGet, "https://example.com/resource", http.Header{
		"Authorization": {"Bearer token"},
	})

	tests := []struct {
		name   string
		req    *http.Request
		resp   *http.Response
		want   bool
		reason StoreSkipReason
	}{
		{
			name:   "post without explicit freshness is not storable",
			req:    newRequest(t, http.MethodPost, "https://example.com/resource", nil),
			resp:   newResponse(200, nil),
			want:   false,
			reason: StoreSkipMethod,
		},
		{
			name: "post with explicit freshness is storable",
			req:  newRequest(t, http.MethodPost, "https://example.com/resource", nil),
			resp: newResponse(200, http.Header{"Cache-Control": {"public, max-age=60"}}),
			want: true,
		},
		{
			name:   "partial content is not an understood storable status",
			req:    newRequest(t, http.MethodGet, "https://example.com/resource", nil),
			resp:   newResponse(206, http.Header{"Cache-Control": {"max-age=60"}}),
			want:   false,
			reason: StoreSkipStatus,
		},
		{
			name:   "request no-store blocks storage",
			req:    newRequest(t, http.MethodGet, "https://example.com/resource", http.Header{"Cache-Control": {"no-store"}}),
			resp:   newResponse(200, http.Header{"Cache-Control": {"max-age=60"}}),
			want:   false,
			reason: StoreSkipRequestNoStore,
		},
		{
			name:   "response no-store blocks storage",
			req:    newRequest(t, http.MethodGet, "https://example.com/resource", nil),
			resp:   newResponse(200, http.Header{"Cache-Control": {"no-store"}}),
			want:   false,
			reason: StoreSkipResponseNoStore,
		},
		{
			name:   "private quoted field blocks shared cache storage",
			req:    newRequest(t, http.MethodGet, "https://example.com/resource", nil),
			resp:   newResponse(200, http.Header{"Cache-Control": {`Private="Set-Cookie", max-age=60`}}),
			want:   false,
			reason: StoreSkipPrivate,
		},
		{
			name:   "authorization plus max-age alone is not storable in shared cache",
			req:    authReq,
			resp:   newResponse(200, http.Header{"Cache-Control": {"max-age=60"}}),
			want:   false,
			reason: StoreSkipAuthorization,
		},
		{
			name: "authorization plus public is storable in shared cache",
			req:  authReq,
			resp: newResponse(200, http.Header{"Cache-Control": {"public, max-age=60"}}),
			want: true,
		},
		{
			name: "authorization plus must-revalidate is storable in shared cache",
			req:  authReq,
			resp: newResponse(200, http.Header{"Cache-Control": {"must-revalidate, max-age=60"}}),
			want: true,
		},
		{
			name: "authorization plus s-maxage is storable in shared cache",
			req:  authReq,
			resp: newResponse(200, http.Header{"Cache-Control": {"s-maxage=60"}}),
			want: true,
		},
		{
			name:   "temporary redirect needs explicit freshness",
			req:    newRequest(t, http.MethodGet, "https://example.com/resource", nil),
			resp:   newResponse(302, nil),
			want:   false,
			reason: StoreSkipNoExplicitFreshness,
		},
		{
			name: "temporary redirect with max-age is storable",
			req:  newRequest(t, http.MethodGet, "https://example.com/resource", nil),
			resp: newResponse(302, http.Header{"Cache-Control": {"max-age=60"}}),
			want: true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			p := newTestPolicy(t, tt.req, tt.resp, opts)
			got := p.StoreDecision()
			if got.Storable != tt.want || got.Reason != tt.reason {
				t.Fatalf("StoreDecision() = %+v, want storable=%v reason=%q", got, tt.want, tt.reason)
			}
			if p.Storable() != tt.want {
				t.Fatalf("Storable() = %v, want %v", p.Storable(), tt.want)
			}
		})
	}
}

func TestFreshnessAgeAndSharedSetCookieRules(t *testing.T) {
	req := newRequest(t, http.MethodGet, "https://example.com/resource", nil)
	resp := newResponse(200, http.Header{
		"Cache-Control": {"max-age=100"},
		"Age":           {"50"},
		"Date":          {testBaseTime.Add(-5 * time.Second).Format(http.TimeFormat)},
	})

	p, err := NewPolicyWithTimes(req, resp, testBaseTime.Add(-2*time.Second), testBaseTime, DefaultOptions())
	if err != nil {
		t.Fatalf("NewPolicyWithTimes: %v", err)
	}

	if got := p.Age(testBaseTime); got != 52*time.Second {
		t.Fatalf("Age() = %s, want 52s", got)
	}
	if got := p.TimeToLive(testBaseTime); got != 48*time.Second {
		t.Fatalf("TimeToLive() = %s, want 48s", got)
	}
	if p.Stale(testBaseTime.Add(47 * time.Second)) {
		t.Fatalf("Stale() at exact freshness boundary before age reaches max should be false")
	}
	if !p.Stale(testBaseTime.Add(48 * time.Second)) {
		t.Fatalf("Stale() after max age should be true")
	}

	setCookie := newTestPolicy(t, req, newResponse(200, http.Header{
		"Cache-Control": {"max-age=60"},
		"Set-Cookie":    {"sid=abc"},
	}), DefaultOptions())
	if !setCookie.Storable() {
		t.Fatalf("shared Set-Cookie response should remain storable")
	}
	if !setCookie.Stale(testBaseTime) {
		t.Fatalf("shared Set-Cookie response without public/immutable should be immediately stale")
	}

	publicSetCookie := newTestPolicy(t, req, newResponse(200, http.Header{
		"Cache-Control": {"public, max-age=60"},
		"Set-Cookie":    {"sid=abc"},
	}), DefaultOptions())
	if publicSetCookie.Stale(testBaseTime) {
		t.Fatalf("public Set-Cookie response should retain freshness")
	}
}

func TestFreshnessLifetimePrecedenceAndPrivateProxyRevalidate(t *testing.T) {
	req := newRequest(t, http.MethodGet, "https://example.com/resource", nil)

	shared := newTestPolicy(t, req, newResponse(200, http.Header{
		"Cache-Control": {"s-maxage=20, max-age=60"},
	}), DefaultOptions())
	if got := shared.TimeToLive(testBaseTime); got != 20*time.Second {
		t.Fatalf("shared s-maxage TTL = %s, want 20s", got)
	}

	opts := DefaultOptions()
	opts.Private = true
	private := newTestPolicy(t, req, newResponse(200, http.Header{
		"Cache-Control": {"s-maxage=20, max-age=60, proxy-revalidate, private"},
	}), opts)
	if !private.Storable() {
		t.Fatalf("private cache should store private responses")
	}
	if got := private.TimeToLive(testBaseTime); got != 60*time.Second {
		t.Fatalf("private cache TTL = %s, want max-age 60s", got)
	}

	expires := newTestPolicy(t, req, newResponse(200, http.Header{
		"Date":    {testBaseTime.Format(http.TimeFormat)},
		"Expires": {testBaseTime.Add(45 * time.Second).Format(http.TimeFormat)},
	}), DefaultOptions())
	if got := expires.TimeToLive(testBaseTime); got != 45*time.Second {
		t.Fatalf("Expires TTL = %s, want 45s", got)
	}

	heuristic := newTestPolicy(t, req, newResponse(200, http.Header{
		"Date":          {testBaseTime.Format(http.TimeFormat)},
		"Last-Modified": {testBaseTime.Add(-100 * time.Second).Format(http.TimeFormat)},
	}), DefaultOptions())
	if got := heuristic.TimeToLive(testBaseTime); got != 10*time.Second {
		t.Fatalf("heuristic TTL = %s, want 10s", got)
	}

	immutable := newTestPolicy(t, req, newResponse(200, http.Header{
		"Cache-Control": {"immutable, max-age=1"},
	}), DefaultOptions())
	if got := immutable.TimeToLive(testBaseTime); got != 24*time.Hour {
		t.Fatalf("immutable TTL = %s, want 24h floor", got)
	}

	zeroImmutableFloor := time.Duration(0)
	immutableOpts := DefaultOptions()
	immutableOpts.ImmutableMinTimeToLive = &zeroImmutableFloor
	immutableWithoutFloor := newTestPolicy(t, req, newResponse(200, http.Header{
		"Cache-Control": {"immutable, max-age=1"},
	}), immutableOpts)
	if got := immutableWithoutFloor.TimeToLive(testBaseTime); got != time.Second {
		t.Fatalf("immutable TTL with zero floor = %s, want 1s", got)
	}
}

func TestPolicyConstructorAndNilReadMethods(t *testing.T) {
	req := newRequest(t, http.MethodGet, "https://example.com/resource", nil)
	resp := newResponse(200, http.Header{"Cache-Control": {"max-age=60"}})

	p, err := NewPolicy(req, resp, DefaultOptions())
	if err != nil {
		t.Fatalf("NewPolicy: %v", err)
	}
	if !p.Storable() {
		t.Fatalf("NewPolicy created non-storable policy")
	}

	if _, err := NewPolicyWithTimes(nil, resp, testBaseTime, testBaseTime, DefaultOptions()); err == nil {
		t.Fatalf("nil request should error")
	}
	if _, err := NewPolicyWithTimes(req, nil, testBaseTime, testBaseTime, DefaultOptions()); err == nil {
		t.Fatalf("nil response should error")
	}
	noURL := &http.Request{Method: http.MethodGet}
	if _, err := NewPolicyWithTimes(noURL, resp, testBaseTime, testBaseTime, DefaultOptions()); err == nil {
		t.Fatalf("nil request URL should error")
	}

	var nilPolicy *Policy
	if nilPolicy.Storable() || nilPolicy.TimeToLive(testBaseTime) != 0 || !nilPolicy.Stale(testBaseTime) {
		t.Fatalf("nil policy read methods returned unsafe defaults")
	}
	if got := nilPolicy.Evaluate(req, testBaseTime); got != (EvaluateResult{Revalidate: true}) {
		t.Fatalf("nil policy Evaluate = %+v, want revalidate", got)
	}
}

func TestResponseHeadersRemoveHopByHopAndRefreshAge(t *testing.T) {
	req := newRequest(t, http.MethodGet, "https://example.com/resource", nil)
	resp := newResponse(200, http.Header{
		"Cache-Control":      {"max-age=120"},
		"Connection":         {"X-Debug, keep-alive"},
		"Keep-Alive":         {"timeout=5"},
		"Transfer-Encoding":  {"chunked"},
		"X-Debug":            {"secret"},
		"X-Application-Data": {"kept"},
	})

	p := newTestPolicy(t, req, resp, DefaultOptions())
	headers := p.ResponseHeaders(testBaseTime.Add(3*time.Second + 500*time.Millisecond))

	for _, name := range []string{"Connection", "Keep-Alive", "Transfer-Encoding", "X-Debug"} {
		if got := headers.Values(name); len(got) != 0 {
			t.Fatalf("ResponseHeaders() retained %s=%v", name, got)
		}
	}
	if got := headers.Get("Age"); got != "3" {
		t.Fatalf("Age header = %q, want 3", got)
	}
	if got := headers.Get("X-Application-Data"); got != "kept" {
		t.Fatalf("X-Application-Data = %q, want kept", got)
	}
	if resp.Header.Get("Age") != "" {
		t.Fatalf("ResponseHeaders mutated caller response header")
	}
}

func TestJSONRoundTripPreservesDecisionsAndRejectsInvalidRestore(t *testing.T) {
	req := newRequest(t, http.MethodGet, "https://example.com/resource", http.Header{"Accept-Encoding": {"gzip"}})
	resp := newResponse(200, http.Header{
		"Cache-Control": {"max-age=60"},
		"ETag":          {`"abc"`},
		"Vary":          {"Accept-Encoding"},
	})

	p := newTestPolicy(t, req, resp, DefaultOptions())
	data, err := p.MarshalJSON()
	if err != nil {
		t.Fatalf("MarshalJSON: %v", err)
	}

	restored, err := FromJSON(data)
	if err != nil {
		t.Fatalf("FromJSON: %v", err)
	}

	nextReq := newRequest(t, http.MethodGet, "https://example.com/resource", http.Header{"Accept-Encoding": {"gzip"}})
	if restored.Storable() != p.Storable() {
		t.Fatalf("restored Storable = %v, want %v", restored.Storable(), p.Storable())
	}
	if restored.TimeToLive(testBaseTime.Add(10*time.Second)) != p.TimeToLive(testBaseTime.Add(10*time.Second)) {
		t.Fatalf("restored TTL differs")
	}
	if restored.SatisfiesWithoutRevalidation(nextReq, testBaseTime.Add(10*time.Second)) != p.SatisfiesWithoutRevalidation(nextReq, testBaseTime.Add(10*time.Second)) {
		t.Fatalf("restored satisfy decision differs")
	}
	if got := restored.RevalidationHeaders(nextReq).Get("If-None-Match"); got != `"abc"` {
		t.Fatalf("restored revalidation ETag = %q", got)
	}
	if string(data) != string(mustMarshalPolicy(t, restored)) {
		t.Fatalf("policy JSON is not stable across a round trip:\n%s\n%s", data, mustMarshalPolicy(t, restored))
	}

	var badVersion Policy
	if err := json.Unmarshal([]byte(`{"schema_version":99}`), &badVersion); err == nil {
		t.Fatalf("unknown schema version should fail")
	}

	var initialized Policy
	if err := json.Unmarshal(data, &initialized); err != nil {
		t.Fatalf("initial unmarshal: %v", err)
	}
	if err := json.Unmarshal(data, &initialized); err == nil {
		t.Fatalf("second unmarshal into initialized policy should fail")
	}
}

func TestJSONRoundTripPreservesExplicitZeroImmutableFloor(t *testing.T) {
	req := newRequest(t, http.MethodGet, "https://example.com/resource", nil)
	resp := newResponse(200, http.Header{"Cache-Control": {"immutable, max-age=1"}})
	zeroImmutableFloor := time.Duration(0)
	opts := DefaultOptions()
	opts.ImmutableMinTimeToLive = &zeroImmutableFloor

	p := newTestPolicy(t, req, resp, opts)
	data, err := p.MarshalJSON()
	if err != nil {
		t.Fatalf("MarshalJSON: %v", err)
	}
	restored, err := FromJSON(data)
	if err != nil {
		t.Fatalf("FromJSON: %v", err)
	}

	if got := restored.TimeToLive(testBaseTime); got != time.Second {
		t.Fatalf("restored immutable TTL with zero floor = %s, want 1s", got)
	}
}

func TestDefensiveErrorPathsAndMalformedHeaders(t *testing.T) {
	req := newRequest(t, http.MethodGet, "https://example.com/resource", nil)
	resp := newResponse(200, http.Header{
		"Cache-Control": {"max-age=60"},
		"Age":           {"not-a-number"},
		"Date":          {"not-a-date"},
	})
	p := newTestPolicy(t, req, resp, DefaultOptions())
	if got := p.Age(testBaseTime); got != 0 {
		t.Fatalf("malformed Age/Date current age = %s, want 0", got)
	}

	var nilPolicy *Policy
	if got := nilPolicy.StoreDecision(); got.Reason != StoreSkipStatus {
		t.Fatalf("nil policy StoreDecision = %+v, want status skip", got)
	}
	if got := nilPolicy.ResponseHeaders(testBaseTime); len(got) != 0 {
		t.Fatalf("nil policy ResponseHeaders = %v, want empty", got)
	}
	if got := nilPolicy.RevalidationHeaders(req); len(got) != 0 {
		t.Fatalf("nil policy RevalidationHeaders = %v, want empty", got)
	}
	if _, err := nilPolicy.MarshalJSON(); err == nil {
		t.Fatalf("nil policy MarshalJSON should error")
	}
	if _, err := FromJSON([]byte(`not-json`)); err == nil {
		t.Fatalf("invalid JSON should error")
	}
	if _, err := FromJSON([]byte(`{"schema_version":1}`)); err == nil {
		t.Fatalf("invalid policy snapshot should error")
	}

	if _, err := nilPolicy.AfterResponse(req, resp, testBaseTime); err == nil {
		t.Fatalf("nil policy AfterResponse should error")
	}
	if _, err := p.AfterResponse(nil, resp, testBaseTime); err == nil {
		t.Fatalf("nil request AfterResponse should error")
	}
	if _, err := p.AfterResponse(req, nil, testBaseTime); err == nil {
		t.Fatalf("nil response AfterResponse should error")
	}
}

func mustMarshalPolicy(t *testing.T, p *Policy) []byte {
	t.Helper()

	data, err := p.MarshalJSON()
	if err != nil {
		t.Fatalf("MarshalJSON: %v", err)
	}
	return data
}
