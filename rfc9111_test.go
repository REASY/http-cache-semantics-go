package cachepolicy

import (
	"net/http"
	"strconv"
	"testing"
	"time"
)

func TestRFC9111InvalidExpiresNeverFallsBackToHeuristic(t *testing.T) {
	req := newRequest(t, http.MethodGet, "https://example.com/page", nil)
	lastModified := testBaseTime.Add(-365 * 24 * time.Hour).Format(http.TimeFormat)

	tests := []struct {
		name    string
		headers http.Header
		wantTTL time.Duration
	}{
		{
			name: "Expires 0 with Last-Modified is already expired",
			headers: http.Header{
				"Date":          {testBaseTime.Format(http.TimeFormat)},
				"Expires":       {"0"},
				"Last-Modified": {lastModified},
			},
			wantTTL: 0,
		},
		{
			name: "Expires -1 with Last-Modified is already expired",
			headers: http.Header{
				"Date":          {testBaseTime.Format(http.TimeFormat)},
				"Expires":       {"-1"},
				"Last-Modified": {lastModified},
			},
			wantTTL: 0,
		},
		{
			name: "unparseable Expires with Last-Modified is already expired",
			headers: http.Header{
				"Date":          {testBaseTime.Format(http.TimeFormat)},
				"Expires":       {"not-a-valid-date"},
				"Last-Modified": {lastModified},
			},
			wantTTL: 0,
		},
		{
			name: "multiple Expires header lines treated as expired",
			headers: http.Header{
				"Date": {testBaseTime.Format(http.TimeFormat)},
				"Expires": {
					testBaseTime.Add(time.Hour).Format(http.TimeFormat),
					testBaseTime.Add(2 * time.Hour).Format(http.TimeFormat),
				},
				"Last-Modified": {lastModified},
			},
			wantTTL: 0,
		},
		{
			name: "max-age still overrides invalid Expires 0",
			headers: http.Header{
				"Cache-Control": {"max-age=120"},
				"Date":          {testBaseTime.Format(http.TimeFormat)},
				"Expires":       {"0"},
			},
			wantTTL: 120 * time.Second,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			p := newTestPolicy(t, req, newResponse(200, tt.headers), DefaultOptions())
			if got := p.FreshnessRemaining(testBaseTime); got != tt.wantTTL {
				t.Fatalf("FreshnessRemaining() = %s, want %s", got, tt.wantTTL)
			}
			if tt.wantTTL == 0 && !p.Stale(testBaseTime) {
				t.Fatal("expected response to be stale")
			}
		})
	}
}

func TestRFC9111MustRevalidateProxyRevalidateSMaxAgeAndNoCacheStaleRules(t *testing.T) {
	req := newRequest(t, http.MethodGet, "https://example.com/resource", nil)
	maxStaleReq := newRequest(t, http.MethodGet, "https://example.com/resource", http.Header{
		"Cache-Control": {"max-stale=300"},
	})

	for _, tc := range []struct {
		name               string
		cc                 string
		private            bool
		wantFreshHit       bool
		wantStaleAllowed   bool
		wantTTLAtZero      time.Duration
		wantFreshnessAt0   time.Duration
		checkStaleAtOffset time.Duration
	}{
		{
			name:               "must-revalidate fresh hit but forbids stale",
			cc:                 "public, max-age=60, must-revalidate, stale-while-revalidate=120, stale-if-error=120",
			wantFreshHit:       true,
			wantStaleAllowed:   false,
			wantTTLAtZero:      60 * time.Second,
			wantFreshnessAt0:   60 * time.Second,
			checkStaleAtOffset: 65 * time.Second,
		},
		{
			name:               "shared proxy-revalidate fresh hit but forbids stale",
			cc:                 "public, max-age=60, proxy-revalidate, stale-while-revalidate=120, stale-if-error=120",
			wantFreshHit:       true,
			wantStaleAllowed:   false,
			wantTTLAtZero:      60 * time.Second,
			wantFreshnessAt0:   60 * time.Second,
			checkStaleAtOffset: 65 * time.Second,
		},
		{
			name:               "private cache ignores proxy-revalidate and allows stale",
			cc:                 "max-age=60, proxy-revalidate, stale-while-revalidate=120, stale-if-error=120",
			private:            true,
			wantFreshHit:       true,
			wantStaleAllowed:   true,
			wantTTLAtZero:      180 * time.Second,
			wantFreshnessAt0:   60 * time.Second,
			checkStaleAtOffset: 65 * time.Second,
		},
		{
			name:               "shared s-maxage fresh hit but forbids stale per RFC 9111 5.2.2.10",
			cc:                 "s-maxage=30, max-age=60, stale-while-revalidate=120, stale-if-error=120",
			wantFreshHit:       true,
			wantStaleAllowed:   false,
			wantTTLAtZero:      30 * time.Second,
			wantFreshnessAt0:   30 * time.Second,
			checkStaleAtOffset: 35 * time.Second,
		},
		{
			name:               "private cache ignores s-maxage and allows stale",
			cc:                 "s-maxage=30, max-age=60, stale-while-revalidate=120, stale-if-error=120",
			private:            true,
			wantFreshHit:       true,
			wantStaleAllowed:   true,
			wantTTLAtZero:      180 * time.Second,
			wantFreshnessAt0:   60 * time.Second,
			checkStaleAtOffset: 65 * time.Second,
		},
		{
			name:               "no-cache forbids both fresh and stale reuse",
			cc:                 "no-cache, max-age=60, stale-while-revalidate=120, stale-if-error=120",
			wantFreshHit:       false,
			wantStaleAllowed:   false,
			wantTTLAtZero:      0,
			wantFreshnessAt0:   0,
			checkStaleAtOffset: 5 * time.Second,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			opts := DefaultOptions()
			opts.Private = tc.private
			p := newTestPolicy(t, req, newResponse(200, http.Header{"Cache-Control": {tc.cc}}), opts)

			if got := p.FreshnessRemaining(testBaseTime); got != tc.wantFreshnessAt0 {
				t.Fatalf("FreshnessRemaining() = %s, want %s", got, tc.wantFreshnessAt0)
			}
			if got := p.TimeToLive(testBaseTime); got != tc.wantTTLAtZero {
				t.Fatalf("TimeToLive() = %s, want %s", got, tc.wantTTLAtZero)
			}
			if got := p.SatisfiesWithoutRevalidation(req, testBaseTime); got != tc.wantFreshHit {
				t.Fatalf("fresh SatisfiesWithoutRevalidation() = %v, want %v", got, tc.wantFreshHit)
			}

			staleTime := testBaseTime.Add(tc.checkStaleAtOffset)
			if got := p.Evaluate(req, staleTime); got.UseStored != tc.wantStaleAllowed {
				t.Fatalf("stale SWR Evaluate() = %+v, want UseStored=%v", got, tc.wantStaleAllowed)
			}
			if got := p.Evaluate(maxStaleReq, staleTime); got.UseStored != tc.wantStaleAllowed {
				t.Fatalf("stale max-stale Evaluate() = %+v, want UseStored=%v", got, tc.wantStaleAllowed)
			}
			errRes, err := p.AfterResponse(req, newResponse(503, nil), staleTime)
			if err != nil {
				t.Fatalf("AfterResponse(503): %v", err)
			}
			if servedStale := errRes.Policy == p && errRes.Matches; servedStale != tc.wantStaleAllowed {
				t.Fatalf("stale-if-error servedStale = %v, want %v", servedStale, tc.wantStaleAllowed)
			}
		})
	}
}

func TestRFC9111MinFreshUsesPureFreshnessNotStaleExtensions(t *testing.T) {
	req := newRequest(t, http.MethodGet, "https://example.com/resource", nil)
	p := newTestPolicy(t, req, newResponse(200, http.Header{
		"Cache-Control": {"max-age=10, stale-while-revalidate=3600, stale-if-error=3600"},
	}), DefaultOptions())

	if got := p.FreshnessRemaining(testBaseTime); got != 10*time.Second {
		t.Fatalf("FreshnessRemaining() = %s, want 10s", got)
	}
	if got := p.TimeToLive(testBaseTime); got != 3610*time.Second {
		t.Fatalf("TimeToLive() = %s, want 3610s", got)
	}

	minFreshHigh := newRequest(t, http.MethodGet, "https://example.com/resource", http.Header{
		"Cache-Control": {"min-fresh=60"},
	})
	if got := p.Evaluate(minFreshHigh, testBaseTime); got != (EvaluateResult{Revalidate: true}) {
		t.Fatalf("min-fresh=60 Evaluate() = %+v, want revalidate", got)
	}

	minFreshLow := newRequest(t, http.MethodGet, "https://example.com/resource", http.Header{
		"Cache-Control": {"min-fresh=5"},
	})
	if got := p.Evaluate(minFreshLow, testBaseTime); got != (EvaluateResult{UseStored: true}) {
		t.Fatalf("min-fresh=5 Evaluate() = %+v, want use stored", got)
	}
}

func TestRFC9111ResponseHeadersPreserveOriginDateAndStripProxyAuthInfo(t *testing.T) {
	originDate := testBaseTime.Add(-2 * time.Second).Format(http.TimeFormat)
	req := newRequest(t, http.MethodGet, "https://example.com/resource", nil)
	resp := newResponse(200, http.Header{
		"Cache-Control":             {"max-age=120"},
		"Date":                      {originDate},
		"Proxy-Authentication-Info": {"secret"},
	})

	p := newTestPolicy(t, req, resp, DefaultOptions())
	headers := p.ResponseHeaders(testBaseTime.Add(30 * time.Second))

	if got := headers.Get("Date"); got != originDate {
		t.Fatalf("Date = %q, want preserved origin Date %q", got, originDate)
	}
	if got := headers.Get("Age"); got != "32" {
		t.Fatalf("Age = %q, want 32", got)
	}
	if got := headers.Get("Proxy-Authentication-Info"); got != "" {
		t.Fatalf("Proxy-Authentication-Info = %q, want stripped", got)
	}

	// Missing origin Date is synthesized from responseTime, not mutated to now.
	noDate := newTestPolicy(t, req, newResponse(200, http.Header{"Cache-Control": {"max-age=120"}}), DefaultOptions())
	noDateHeaders := noDate.ResponseHeaders(testBaseTime.Add(30 * time.Second))
	if got := noDateHeaders.Get("Date"); got != testBaseTime.Format(http.TimeFormat) {
		t.Fatalf("synthesized Date = %q, want responseTime %q", got, testBaseTime.Format(http.TimeFormat))
	}
}

func TestRFC9111DeltaSecondsOverflowAndAgeParsing(t *testing.T) {
	req := newRequest(t, http.MethodGet, "https://example.com/resource", nil)

	for _, val := range []string{"99999999999999999999", "10000000000", "2147483648"} {
		p := newTestPolicy(t, req, newResponse(200, http.Header{
			"Cache-Control": {"max-age=" + val},
		}), DefaultOptions())
		if got := p.FreshnessRemaining(testBaseTime); got != maxDeltaDuration {
			t.Fatalf("max-age=%s FreshnessRemaining = %s, want %s", val, got, maxDeltaDuration)
		}
		if p.Stale(testBaseTime) {
			t.Fatalf("max-age=%s should not be stale", val)
		}
	}

	// Whitespace-padded and list-based Age values per RFC 9111 section 5.1.
	paddedAge := newTestPolicy(t, req, newResponse(200, http.Header{
		"Cache-Control": {"max-age=100"},
		"Age":           {" 25 "},
	}), DefaultOptions())
	if got := paddedAge.Age(testBaseTime); got != 25*time.Second {
		t.Fatalf("padded Age = %s, want 25s", got)
	}

	listAge := newTestPolicy(t, req, newResponse(200, http.Header{
		"Cache-Control": {"max-age=100"},
		"Age":           {"30, 999"},
	}), DefaultOptions())
	if got := listAge.Age(testBaseTime); got != 30*time.Second {
		t.Fatalf("list Age = %s, want first member 30s", got)
	}

	overflowAge := newTestPolicy(t, req, newResponse(200, http.Header{
		"Cache-Control": {"max-age=100"},
		"Age":           {"99999999999999999999"},
	}), DefaultOptions())
	if got := overflowAge.Age(testBaseTime); got != maxDeltaDuration {
		t.Fatalf("overflow Age = %s, want %s", got, maxDeltaDuration)
	}
	if got := overflowAge.ResponseHeaders(testBaseTime.Add(10 * time.Second)).Get("Age"); got != strconv.FormatInt(maxDeltaSeconds, 10) {
		t.Fatalf("overflow ResponseHeaders Age = %q, want %d", got, maxDeltaSeconds)
	}
}

func TestRFC9111MustUnderstandPrivateSMaxAgeAndPublicHeuristic(t *testing.T) {
	req := newRequest(t, http.MethodGet, "https://example.com/resource", nil)

	// RFC 9111 section 5.2.2.3: must-understand overrides response no-store for understood status codes.
	muOK := newTestPolicy(t, req, newResponse(200, http.Header{
		"Cache-Control": {"must-understand, no-store, max-age=60"},
	}), DefaultOptions())
	if !muOK.Storable() || muOK.FreshnessRemaining(testBaseTime) != 60*time.Second {
		t.Fatalf("must-understand 200 should be storable with 60s freshness (storable=%v, ttl=%s)", muOK.Storable(), muOK.FreshnessRemaining(testBaseTime))
	}

	muUnknown := newTestPolicy(t, req, newResponse(503, http.Header{
		"Cache-Control": {"must-understand, no-store, max-age=60"},
	}), DefaultOptions())
	if muUnknown.Storable() || muUnknown.StoreDecision().Reason != StoreSkipStatus {
		t.Fatalf("must-understand 503 decision = %+v, want StoreSkipStatus", muUnknown.StoreDecision())
	}

	reqNoStore := newRequest(t, http.MethodGet, "https://example.com/resource", http.Header{
		"Cache-Control": {"no-store"},
	})
	muReqNoStore := newTestPolicy(t, reqNoStore, newResponse(200, http.Header{
		"Cache-Control": {"must-understand, no-store, max-age=60"},
	}), DefaultOptions())
	if muReqNoStore.Storable() || muReqNoStore.StoreDecision().Reason != StoreSkipRequestNoStore {
		t.Fatalf("request no-store must still block storage with must-understand: %+v", muReqNoStore.StoreDecision())
	}

	// RFC 9111 section 3: private directive allows private cache to store 302; s-maxage does not.
	privOpts := DefaultOptions()
	privOpts.Private = true
	priv302 := newTestPolicy(t, req, newResponse(302, http.Header{"Cache-Control": {"private"}}), privOpts)
	if !priv302.Storable() {
		t.Fatal("private cache should be allowed to store 302 with Cache-Control: private")
	}
	privSMaxAge302 := newTestPolicy(t, req, newResponse(302, http.Header{"Cache-Control": {"s-maxage=60"}}), privOpts)
	if privSMaxAge302.Storable() {
		t.Fatal("private cache must ignore s-maxage when deciding 302 storability")
	}

	// RFC 9111 section 4.2.2 & 5.2.2.9: public enables heuristic freshness on 302.
	pub302 := newTestPolicy(t, req, newResponse(302, http.Header{
		"Cache-Control": {"public"},
		"Date":          {testBaseTime.Format(http.TimeFormat)},
		"Last-Modified": {testBaseTime.Add(-100 * time.Second).Format(http.TimeFormat)},
	}), DefaultOptions())
	if got := pub302.FreshnessRemaining(testBaseTime); got != 10*time.Second {
		t.Fatalf("public 302 heuristic freshness = %s, want 10s", got)
	}

	// RFC 9110 section 15.5.31: 451 is heuristically cacheable.
	resp451 := newTestPolicy(t, req, newResponse(451, http.Header{
		"Date":          {testBaseTime.Format(http.TimeFormat)},
		"Last-Modified": {testBaseTime.Add(-100 * time.Second).Format(http.TimeFormat)},
	}), DefaultOptions())
	if !resp451.Storable() || resp451.FreshnessRemaining(testBaseTime) != 10*time.Second {
		t.Fatalf("451 heuristic storable=%v freshness=%s, want true/10s", resp451.Storable(), resp451.FreshnessRemaining(testBaseTime))
	}
}

func TestRFC9111UnsafeMethodWriteThroughPragmaAndVaryOWS(t *testing.T) {
	// RFC 9111 section 4: unsafe POST MUST NOT be satisfied from cache.
	postReq := newRequest(t, http.MethodPost, "https://example.com/form", nil)
	postPolicy := newTestPolicy(t, postReq, newResponse(200, http.Header{
		"Cache-Control": {"public, max-age=60"},
	}), DefaultOptions())
	if got := postPolicy.Evaluate(postReq, testBaseTime); got != (EvaluateResult{Revalidate: true}) {
		t.Fatalf("POST Evaluate = %+v, want revalidate (write-through)", got)
	}

	// RFC 9111 section 5.4: request Pragma: no-cache is ignored when Cache-Control is present.
	getReq := newRequest(t, http.MethodGet, "https://example.com/data", http.Header{
		"Accept-Encoding": {"gzip,  br"},
	})
	getPolicy := newTestPolicy(t, getReq, newResponse(200, http.Header{
		"Cache-Control": {"max-age=60"},
		"Vary":          {"Accept-Encoding"},
	}), DefaultOptions())

	reqWithCCAndPragma := newRequest(t, http.MethodGet, "https://example.com/data", http.Header{
		"Accept-Encoding": {"  gzip, br\t"},
		"Cache-Control":   {"max-age=60"},
		"Pragma":          {"no-cache"},
	})
	if got := getPolicy.Evaluate(reqWithCCAndPragma, testBaseTime); got != (EvaluateResult{UseStored: true}) {
		t.Fatalf("Cache-Control + Pragma + OWS Vary Evaluate = %+v, want use stored", got)
	}

	// Empty max-stale= argument must NOT behave as bare infinite max-stale.
	malformedMaxStale := newRequest(t, http.MethodGet, "https://example.com/data", http.Header{
		"Accept-Encoding": {"gzip, br"},
		"Cache-Control":   {`max-stale=""`},
	})
	if got := getPolicy.Evaluate(malformedMaxStale, testBaseTime.Add(90*time.Second)); got != (EvaluateResult{Revalidate: true}) {
		t.Fatalf("malformed max-stale Evaluate = %+v, want revalidate", got)
	}
}

func TestRFC9111RevalidationRangeStrongETagAnd304AgeReset(t *testing.T) {
	req := newRequest(t, http.MethodGet, "https://example.com/resource", nil)
	p := newTestPolicy(t, req, newResponse(200, http.Header{
		"Cache-Control": {"max-age=10, stale-if-error=60"},
		"Age":           {"5"},
		"ETag":          {`W/"weak"`},
		"Last-Modified": {testBaseTime.Add(-time.Hour).Format(http.TimeFormat)},
	}), DefaultOptions())

	// Range request header forbids weak validators (not Accept-Ranges).
	rangeReq := newRequest(t, http.MethodGet, "https://example.com/resource", http.Header{
		"Range": {"bytes=0-100"},
	})
	rangeHeaders := p.RevalidationHeaders(rangeReq)
	if got := rangeHeaders.Get("If-None-Match"); got != "" {
		t.Fatalf("Range request retained weak If-None-Match = %q", got)
	}
	if got := rangeHeaders.Get("If-Modified-Since"); got != "" {
		t.Fatalf("Range request retained If-Modified-Since = %q", got)
	}

	// RFC 9111 section 4.3.4: strong 304 ETag must not match stored weak ETag.
	strongMismatch, err := p.AfterResponse(req, newResponse(304, http.Header{
		"ETag":          {`"weak"`},
		"Cache-Control": {"max-age=60"},
	}), testBaseTime.Add(15*time.Second))
	if err != nil {
		t.Fatalf("AfterResponse strong mismatch: %v", err)
	}
	if strongMismatch.Matches {
		t.Fatal("strong 304 ETag must not match stored weak ETag")
	}

	// RFC 9111 section 4.3.4 & 3.2: matching 304 without Age resets stored Age to 0 and strips hop-by-hop headers.
	revalTime := testBaseTime.Add(15 * time.Second)
	matched, err := p.AfterResponse(req, newResponse(304, http.Header{
		"ETag":                      {`W/"weak"`},
		"Cache-Control":             {"max-age=60"},
		"Date":                      {revalTime.Format(http.TimeFormat)},
		"Connection":                {"X-Hop"},
		"X-Hop":                     {"drop"},
		"Proxy-Authentication-Info": {"secret"},
	}), revalTime)
	if err != nil {
		t.Fatalf("AfterResponse matching 304: %v", err)
	}
	if !matched.Matches {
		t.Fatal("weak 304 ETag should match stored weak ETag")
	}
	if got := matched.Policy.Age(revalTime); got != 0 {
		t.Fatalf("refreshed policy Age = %s, want 0 (old Age must be reset)", got)
	}
	if got := matched.Policy.FreshnessRemaining(revalTime); got != 60*time.Second {
		t.Fatalf("refreshed policy FreshnessRemaining = %s, want 60s", got)
	}
	if got := matched.Headers.Get("X-Hop"); got != "" {
		t.Fatalf("304 hop-by-hop header X-Hop leaked into merged headers: %q", got)
	}
	if got := matched.Headers.Get("Proxy-Authentication-Info"); got != "" {
		t.Fatalf("304 Proxy-Authentication-Info leaked into merged headers: %q", got)
	}

	// RFC 5861 section 4: stale-if-error applies to 500/502/503/504, not 501.
	for _, status := range []int{500, 502, 503, 504} {
		res, err := p.AfterResponse(req, newResponse(status, nil), revalTime)
		if err != nil {
			t.Fatalf("AfterResponse(%d): %v", status, err)
		}
		if res.Policy != p || !res.Matches {
			t.Fatalf("stale-if-error should apply to status %d", status)
		}
	}
	res501, err := p.AfterResponse(req, newResponse(501, nil), revalTime)
	if err != nil {
		t.Fatalf("AfterResponse(501): %v", err)
	}
	if res501.Policy == p || res501.Matches {
		t.Fatal("stale-if-error must not apply to 501 Not Implemented")
	}
}
