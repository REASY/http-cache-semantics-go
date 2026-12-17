package cachepolicy

import (
	"errors"
	"math"
	"net/http"
	"strconv"
	"strings"
	"time"
)

// Policy is an immutable snapshot of request/response metadata used for HTTP
// cache semantics decisions.
type Policy struct {
	initialized  bool
	opts         Options
	req          storedRequest
	resp         storedResponse
	requestTime  time.Time
	responseTime time.Time
	decision     StoreDecision
	derived      derivedPolicyState
}

type derivedPolicyState struct {
	responseCC                  cacheControl
	responseCacheControlPresent bool
	responsePragmaNoCacheValue  bool
	responseDate                time.Time
	responseDateOK              bool
	responseExpiresPresent      bool
	responseExpires             time.Time
	responseExpiresOK           bool
	responseLastModified        time.Time
	responseLastModifiedOK      bool
	responseAge                 time.Duration
	varyStar                    bool
	varyNames                   []string
	freshness                   time.Duration
}

type storedRequest struct {
	Method        string      `json:"method"`
	URL           string      `json:"url"`
	Header        http.Header `json:"headers"`
	Authorization bool        `json:"authorization"`
}

type storedResponse struct {
	StatusCode int         `json:"status_code"`
	Header     http.Header `json:"headers"`
}

// NewPolicy constructs a policy using the current time for request and
// response timestamps.
func NewPolicy(req *http.Request, resp *http.Response, opts Options) (*Policy, error) {
	now := time.Now()
	return NewPolicyWithTimes(req, resp, now, now, opts)
}

// NewPolicyWithTimes constructs a policy with explicit request and response
// timestamps.
func NewPolicyWithTimes(req *http.Request, resp *http.Response, requestTime, responseTime time.Time, opts Options) (*Policy, error) {
	if req == nil {
		return nil, errors.New("cachepolicy: nil request")
	}
	if resp == nil {
		return nil, errors.New("cachepolicy: nil response")
	}
	if req.URL == nil {
		return nil, errors.New("cachepolicy: nil request URL")
	}

	p := &Policy{
		initialized: true,
		opts:        normalizeOptions(opts),
		req: storedRequest{
			Method:        req.Method,
			URL:           req.URL.String(),
			Header:        cloneHeader(req.Header),
			Authorization: req.Header.Get("Authorization") != "",
		},
		resp: storedResponse{
			StatusCode: resp.StatusCode,
			Header:     cloneHeader(resp.Header),
		},
		requestTime:  requestTime,
		responseTime: responseTime,
	}
	p.rebuildDerived()
	if p.applyIgnoreCargoCult() {
		p.rebuildDerived()
	}
	p.decision = p.computeStoreDecision()
	p.derived.freshness = p.computeFreshnessLifetime()
	return p, nil
}

// StoreDecision returns whether this response can be stored.
func (p *Policy) StoreDecision() StoreDecision {
	return p.decision
}

// Storable reports whether this response can be stored.
func (p *Policy) Storable() bool {
	return p.decision.Storable
}

// Age returns the current age using RFC 9111 section 4.2.3.
func (p *Policy) Age(now time.Time) time.Duration {
	apparentAge := time.Duration(0)
	if p.derived.responseDateOK {
		if d := p.responseTime.Sub(p.derived.responseDate); d > 0 {
			apparentAge = d
		}
	}

	responseDelay := p.responseTime.Sub(p.requestTime)
	if responseDelay < 0 {
		responseDelay = 0
	}
	correctedAgeValue := saturatingAddDuration(p.derived.responseAge, responseDelay)
	correctedInitialAge := apparentAge
	if correctedAgeValue > correctedInitialAge {
		correctedInitialAge = correctedAgeValue
	}

	residentTime := now.Sub(p.responseTime)
	if residentTime < 0 {
		residentTime = 0
	}
	return saturatingAddDuration(correctedInitialAge, residentTime)
}

// FreshnessRemaining returns the remaining pure freshness lifetime at now
// (excluding stale-while-revalidate and stale-if-error grace windows) per
// RFC 9111 section 4.2.
func (p *Policy) FreshnessRemaining(now time.Time) time.Duration {
	remaining := p.freshnessLifetime() - p.Age(now)
	if remaining < 0 {
		return 0
	}
	return remaining
}

// TimeToLive returns the remaining usable lifetime at now, including any
// permitted stale-while-revalidate or stale-if-error grace windows.
// Directives that forbid stale reuse (no-cache, must-revalidate, and in shared
// caches proxy-revalidate and s-maxage) suppress those stale windows per
// RFC 9111 sections 4.2.4 and 5.2.2.
func (p *Policy) TimeToLive(now time.Time) time.Duration {
	ageRemaining := p.freshnessLifetime() - p.Age(now)
	ttl := ageRemaining
	if !p.forbidsStaleReuse() {
		respCC := p.responseCacheControl()
		if seconds, ok := respCC.delta("stale-if-error"); ok {
			if extended := saturatingAddDuration(ageRemaining, deltaDuration(seconds)); extended > ttl {
				ttl = extended
			}
		}
		if seconds, ok := respCC.delta("stale-while-revalidate"); ok {
			if extended := saturatingAddDuration(ageRemaining, deltaDuration(seconds)); extended > ttl {
				ttl = extended
			}
		}
	}
	if ttl < 0 {
		return 0
	}
	return ttl
}

// Stale reports whether the response is stale at now.
func (p *Policy) Stale(now time.Time) bool {
	return p.Age(now) >= p.freshnessLifetime()
}

// SatisfiesWithoutRevalidation reports whether req can be served directly.
func (p *Policy) SatisfiesWithoutRevalidation(req *http.Request, now time.Time) bool {
	result := p.Evaluate(req, now)
	return result.UseStored && !result.Asynchronous
}

// Evaluate describes whether req can use this stored response.
func (p *Policy) Evaluate(req *http.Request, now time.Time) EvaluateResult {
	if req == nil || req.URL == nil {
		return EvaluateResult{Revalidate: true}
	}
	// RFC 9111 section 4: unsafe methods MUST write through to the origin server.
	if req.Method != http.MethodGet && req.Method != http.MethodHead {
		return EvaluateResult{Revalidate: true}
	}
	if !p.Storable() || req.Method != p.req.Method || req.URL.String() != p.req.URL {
		return EvaluateResult{Revalidate: true}
	}
	if !sameHeaderFieldValue(p.req.Header, req.Header, "Host") {
		return EvaluateResult{Revalidate: true}
	}
	if !p.varyMatches(req) {
		return EvaluateResult{Revalidate: true}
	}

	reqCCPresent := headerPresent(req.Header, "Cache-Control")
	reqCC := parseCacheControl(headerValues(req.Header, "Cache-Control"))
	// RFC 9111 section 5.4: Pragma is ignored when Cache-Control is present.
	if reqCC.has("no-cache") || reqCC.has("no-store") || (!reqCCPresent && hasHeaderToken(headerValues(req.Header, "Pragma"), "no-cache")) {
		return EvaluateResult{Revalidate: true}
	}
	age := p.Age(now)
	if maxAge, ok := reqCC.delta("max-age"); ok && age >= deltaDuration(maxAge) {
		return EvaluateResult{Revalidate: true}
	}
	// RFC 9111 section 5.2.1.3: min-fresh applies to pure freshness, not stale extensions.
	if minFresh, ok := reqCC.delta("min-fresh"); ok && p.FreshnessRemaining(now) < deltaDuration(minFresh) {
		return EvaluateResult{Revalidate: true}
	}

	respCC := p.responseCacheControl()
	if respCC.has("no-cache") || p.responsePragmaNoCache() {
		return EvaluateResult{Revalidate: true}
	}
	// Fresh responses satisfy directly — including responses with must-revalidate,
	// proxy-revalidate, or s-maxage (RFC 9111 sections 5.2.2.2, 5.2.2.8, 5.2.2.10).
	if !p.Stale(now) {
		return EvaluateResult{UseStored: true}
	}
	// RFC 9111 section 4.2.4: disallow serving stale when prohibited by response directives.
	if p.forbidsStaleReuse() {
		return EvaluateResult{Revalidate: true}
	}
	if reqCC.has("max-stale") {
		staleBy := age - p.freshnessLifetime()
		if !reqCC.hasArgument("max-stale") {
			return EvaluateResult{UseStored: true}
		}
		if seconds, ok := parseDeltaSeconds(reqCC.value("max-stale")); ok && staleBy < deltaDuration(seconds) {
			return EvaluateResult{UseStored: true}
		}
	}
	if swr, ok := respCC.delta("stale-while-revalidate"); ok && swr > 0 {
		if age < saturatingAddDuration(p.freshnessLifetime(), deltaDuration(swr)) {
			return EvaluateResult{UseStored: true, Asynchronous: true}
		}
	}
	return EvaluateResult{Revalidate: true}
}

// ResponseHeaders returns cached response headers with hop-by-hop fields
// removed, origin Date preserved (synthesized only if absent), and Age updated
// per RFC 9111 sections 3.1, 4, and 5.1.
func (p *Policy) ResponseHeaders(now time.Time) http.Header {
	headers := cloneHeader(p.resp.Header)
	for name := range hopByHopHeaders(headers) {
		headers.Del(name)
	}
	filterWarnings(headers)

	ageSeconds := int64(p.Age(now) / time.Second)
	if ageSeconds < 0 {
		ageSeconds = 0
	}
	if ageSeconds > maxDeltaSeconds {
		ageSeconds = maxDeltaSeconds
	}
	headers.Set("Age", strconv.FormatInt(ageSeconds, 10))

	if !headerPresent(headers, "Date") {
		originDate := p.responseTime
		if originDate.IsZero() {
			originDate = now
		}
		headers.Set("Date", originDate.UTC().Format(http.TimeFormat))
	}
	return headers
}

// RevalidationHeaders returns request headers for a conditional revalidation.
func (p *Policy) RevalidationHeaders(req *http.Request) http.Header {
	headers := http.Header{}
	if req != nil {
		headers = cloneHeader(req.Header)
	}
	for name := range hopByHopHeaders(headers) {
		headers.Del(name)
	}
	headers.Del("If-Range")
	if req == nil || !p.revalidationRequestMatches(req) || !p.Storable() {
		headers.Del("If-None-Match")
		headers.Del("If-Modified-Since")
		return headers
	}

	if etag := headerGet(p.resp.Header, "ETag"); etag != "" {
		if incoming := headers.Get("If-None-Match"); incoming != "" {
			headers.Set("If-None-Match", incoming+", "+etag)
		} else {
			headers.Set("If-None-Match", etag)
		}
	}

	if p.revalidationForbidsWeakValidators(headers) {
		headers.Del("If-Modified-Since")
		if incoming := headers.Get("If-None-Match"); incoming != "" {
			strong := strongETagList(incoming)
			if strong == "" {
				headers.Del("If-None-Match")
			} else {
				headers.Set("If-None-Match", strong)
			}
		}
	} else if lastModified := headerGet(p.resp.Header, "Last-Modified"); lastModified != "" && headers.Get("If-Modified-Since") == "" {
		headers.Set("If-Modified-Since", lastModified)
	}
	return headers
}

// AfterResponse evaluates a validation response and returns the policy to use
// going forward.
func (p *Policy) AfterResponse(req *http.Request, resp *http.Response, now time.Time) (*RevalidationResult, error) {
	if req == nil {
		return nil, errors.New("cachepolicy: nil request")
	}
	if resp == nil {
		if p.staleIfErrorAllows(now) {
			return &RevalidationResult{
				Modified: false,
				Matches:  true,
				Policy:   p,
				Headers:  p.ResponseHeaders(now),
			}, nil
		}
		return nil, errors.New("cachepolicy: nil response")
	}

	if p.staleIfErrorApplies(resp.StatusCode, now) {
		return &RevalidationResult{
			Modified: false,
			Matches:  true,
			Policy:   p,
			Headers:  p.ResponseHeaders(now),
		}, nil
	}

	modified := resp.StatusCode != http.StatusNotModified
	matches := p.revalidationMatches(resp)
	if !matches {
		newPolicy, err := NewPolicyWithTimes(req, resp, now, now, p.opts)
		if err != nil {
			return nil, err
		}
		return &RevalidationResult{
			Modified: modified,
			Matches:  false,
			Policy:   newPolicy,
			Headers:  cloneHeader(resp.Header),
		}, nil
	}

	mergedHeaders := p.mergedHeaders(resp.Header)
	mergedResp := &http.Response{
		StatusCode: p.resp.StatusCode,
		Header:     mergedHeaders,
	}
	mergedPolicy, err := NewPolicyWithTimes(req, mergedResp, now, now, p.opts)
	if err != nil {
		return nil, err
	}
	return &RevalidationResult{
		Modified: false,
		Matches:  true,
		Policy:   mergedPolicy,
		Headers:  mergedHeaders,
	}, nil
}

func (p *Policy) computeStoreDecision() StoreDecision {
	respCC := p.responseCacheControl()
	if p.req.Method != http.MethodGet && p.req.Method != http.MethodHead && (p.req.Method != http.MethodPost || !p.hasExplicitExpiration(respCC)) {
		return StoreDecision{Reason: StoreSkipMethod}
	}
	if !understoodStatuses[p.resp.StatusCode] {
		return StoreDecision{Reason: StoreSkipStatus}
	}

	reqCC := p.requestCacheControl()
	if reqCC.has("no-store") {
		return StoreDecision{Reason: StoreSkipRequestNoStore}
	}
	// RFC 9111 section 5.2.2.3: when must-understand is present and the cache
	// understands the response status code, ignore response no-store.
	if respCC.has("no-store") && !respCC.has("must-understand") {
		return StoreDecision{Reason: StoreSkipResponseNoStore}
	}
	if !p.opts.Private && respCC.has("private") {
		return StoreDecision{Reason: StoreSkipPrivate}
	}
	if !p.opts.Private && p.req.Authorization {
		if !respCC.has("must-revalidate") && !respCC.has("public") && !respCC.has("s-maxage") {
			return StoreDecision{Reason: StoreSkipAuthorization}
		}
	}
	if !p.hasExplicitFreshness(respCC) {
		return StoreDecision{Reason: StoreSkipNoExplicitFreshness}
	}
	return StoreDecision{Storable: true}
}

func (p *Policy) hasExplicitFreshness(respCC cacheControl) bool {
	if (!p.opts.Private && respCC.has("s-maxage")) || respCC.has("max-age") || respCC.has("public") || respCC.has("immutable") {
		return true
	}
	if p.opts.Private && respCC.has("private") {
		return true
	}
	if p.derived.responseExpiresPresent {
		return true
	}
	return statusCodeCacheableByDefault[p.resp.StatusCode]
}

func (p *Policy) hasExplicitExpiration(respCC cacheControl) bool {
	if !p.opts.Private && respCC.has("s-maxage") {
		return true
	}
	return respCC.has("max-age") || p.derived.responseExpiresPresent
}

func (p *Policy) freshnessLifetime() time.Duration {
	return p.derived.freshness
}

func (p *Policy) forbidsStaleReuse() bool {
	respCC := p.responseCacheControl()
	if respCC.has("no-cache") || respCC.has("must-revalidate") || p.responsePragmaNoCache() {
		return true
	}
	if !p.opts.Private && (respCC.has("proxy-revalidate") || respCC.has("s-maxage")) {
		return true
	}
	return false
}

func (p *Policy) computeFreshnessLifetime() time.Duration {
	respCC := p.responseCacheControl()
	if !p.Storable() || respCC.has("no-cache") || p.responsePragmaNoCache() {
		return 0
	}
	if !p.opts.Private && p.hasVaryStar() {
		return 0
	}
	if !p.opts.Private && headerGet(p.resp.Header, "Set-Cookie") != "" && !respCC.has("public") && !respCC.has("immutable") {
		return 0
	}

	lifetime := time.Duration(-1)
	if !p.opts.Private {
		if seconds, ok := respCC.delta("s-maxage"); ok {
			lifetime = deltaDuration(seconds)
		}
	}
	if lifetime < 0 {
		if seconds, ok := respCC.delta("max-age"); ok {
			lifetime = deltaDuration(seconds)
		}
	}
	if lifetime < 0 && p.derived.responseExpiresPresent {
		if p.derived.responseExpiresOK {
			date := p.responseTime
			if p.derived.responseDateOK {
				date = p.derived.responseDate
			}
			lifetime = p.derived.responseExpires.Sub(date)
			if lifetime < 0 {
				lifetime = 0
			}
		} else {
			// RFC 9111 section 5.3: invalid Expires (including "0", "-1", or
			// multiple conflicting lines) MUST be treated as already expired
			// and MUST NOT fall back to heuristic freshness.
			lifetime = 0
		}
	}
	if lifetime < 0 {
		lifetime = p.heuristicFreshness()
	}
	if respCC.has("immutable") && p.opts.ImmutableMinTimeToLive != nil && *p.opts.ImmutableMinTimeToLive > 0 && lifetime < *p.opts.ImmutableMinTimeToLive {
		lifetime = *p.opts.ImmutableMinTimeToLive
	}
	if lifetime < 0 {
		return 0
	}
	return lifetime
}

func (p *Policy) heuristicFreshness() time.Duration {
	if !statusCodeCacheableByDefault[p.resp.StatusCode] && !p.responseCacheControl().has("public") {
		return 0
	}
	if !p.derived.responseLastModifiedOK {
		return 0
	}
	date := p.responseTime
	if p.derived.responseDateOK {
		date = p.derived.responseDate
	}
	ageBasis := date.Sub(p.derived.responseLastModified)
	if ageBasis <= 0 {
		return 0
	}
	return time.Duration(math.Floor(float64(ageBasis) * p.opts.CacheHeuristic))
}

func (p *Policy) headerTime(name string) (time.Time, bool) {
	value := headerGet(p.resp.Header, name)
	if value == "" {
		return time.Time{}, false
	}
	parsed, err := http.ParseTime(value)
	if err != nil {
		return time.Time{}, false
	}
	return parsed, true
}

func (p *Policy) rebuildDerived() {
	p.derived.responseCC = parseCacheControl(headerValues(p.resp.Header, "Cache-Control"))
	p.derived.responseCacheControlPresent = headerPresent(p.resp.Header, "Cache-Control")
	p.derived.responsePragmaNoCacheValue = !p.derived.responseCacheControlPresent &&
		hasHeaderToken(headerValues(p.resp.Header, "Pragma"), "no-cache") &&
		!p.derived.responseCC.has("no-cache")

	p.derived.responseDate, p.derived.responseDateOK = p.headerTime("Date")

	expiresValues := headerValues(p.resp.Header, "Expires")
	p.derived.responseExpiresPresent = len(expiresValues) > 0
	p.derived.responseExpires = time.Time{}
	p.derived.responseExpiresOK = false
	if len(expiresValues) == 1 {
		if parsed, err := http.ParseTime(strings.TrimSpace(expiresValues[0])); err == nil {
			p.derived.responseExpires = parsed
			p.derived.responseExpiresOK = true
		}
	}

	p.derived.responseLastModified, p.derived.responseLastModifiedOK = p.headerTime("Last-Modified")
	p.derived.responseAge = parseAgeHeader(headerValues(p.resp.Header, "Age"))

	p.derived.varyStar = false
	p.derived.varyNames = p.derived.varyNames[:0]
	for _, value := range headerValues(p.resp.Header, "Vary") {
		for _, name := range splitHTTPList(value) {
			name = strings.TrimSpace(name)
			if name == "" {
				continue
			}
			if strings.EqualFold(name, "*") {
				p.derived.varyStar = true
				continue
			}
			p.derived.varyNames = append(p.derived.varyNames, name)
		}
	}
}

func (p *Policy) requestCacheControl() cacheControl {
	return parseCacheControl(headerValues(p.req.Header, "Cache-Control"))
}

func (p *Policy) responseCacheControl() cacheControl {
	return p.derived.responseCC
}

func (p *Policy) responsePragmaNoCache() bool {
	return p.derived.responsePragmaNoCacheValue
}

func (p *Policy) applyIgnoreCargoCult() bool {
	if !p.opts.IgnoreCargoCult {
		return false
	}
	cc := p.responseCacheControl()
	if !cc.has("pre-check") || !cc.has("post-check") {
		return false
	}
	for _, name := range []string{"pre-check", "post-check", "no-cache", "no-store", "must-revalidate"} {
		delete(cc.directives, name)
		delete(cc.hasValue, name)
	}
	if len(cc.directives) == 0 {
		p.resp.Header.Del("Cache-Control")
	} else {
		p.resp.Header.Set("Cache-Control", cc.String())
	}
	p.resp.Header.Del("Expires")
	p.resp.Header.Del("Pragma")
	return true
}

func (p *Policy) hasVaryStar() bool {
	return p.derived.varyStar
}

func (p *Policy) varyMatches(req *http.Request) bool {
	if p.hasVaryStar() {
		return false
	}
	for _, name := range p.derived.varyNames {
		if !sameHeaderFieldValue(p.req.Header, req.Header, name) {
			return false
		}
	}
	return true
}

func sameHeaderFieldValue(a, b http.Header, name string) bool {
	aPresent := headerPresent(a, name)
	bPresent := headerPresent(b, name)
	if aPresent != bPresent {
		return false
	}
	return normalizedJoinedHeaderValue(a, name) == normalizedJoinedHeaderValue(b, name)
}

func (p *Policy) revalidationRequestMatches(req *http.Request) bool {
	if req == nil || req.URL == nil {
		return false
	}
	methodMatches := req.Method == "" || req.Method == p.req.Method || req.Method == http.MethodHead
	if !methodMatches {
		return false
	}
	if p.req.URL != "" && req.URL.String() != p.req.URL {
		return false
	}
	if joinedHeaderValue(p.req.Header, "Host") != "" && normalizedJoinedHeaderValue(p.req.Header, "Host") != normalizedJoinedHeaderValue(req.Header, "Host") {
		return false
	}
	return p.varyMatches(req)
}

// revalidationForbidsWeakValidators reports whether strong validation is
// required per RFC 9110 section 13.1 (Range, If-Match, If-Unmodified-Since, or
// methods other than GET/HEAD).
func (p *Policy) revalidationForbidsWeakValidators(headers http.Header) bool {
	return headerGet(headers, "Range") != "" ||
		headerGet(headers, "If-Match") != "" ||
		headerGet(headers, "If-Unmodified-Since") != "" ||
		(p.req.Method != "" && p.req.Method != http.MethodGet && p.req.Method != http.MethodHead)
}

// staleIfErrorApplies reports whether RFC 5861 section 4 permits serving a
// stale response for status (500, 502, 503, 504).
func (p *Policy) staleIfErrorApplies(status int, now time.Time) bool {
	switch status {
	case http.StatusInternalServerError, http.StatusBadGateway, http.StatusServiceUnavailable, http.StatusGatewayTimeout:
		return p.staleIfErrorAllows(now)
	default:
		return false
	}
}

func (p *Policy) staleIfErrorAllows(now time.Time) bool {
	if p.forbidsStaleReuse() {
		return false
	}
	seconds, ok := p.responseCacheControl().delta("stale-if-error")
	if !ok || seconds <= 0 {
		return false
	}
	return p.Age(now) < saturatingAddDuration(p.freshnessLifetime(), deltaDuration(seconds))
}

// revalidationMatches implements RFC 9111 section 4.3.4 validator matching.
func (p *Policy) revalidationMatches(resp *http.Response) bool {
	if resp.StatusCode != http.StatusNotModified {
		return false
	}

	storedETag := strings.TrimSpace(headerGet(p.resp.Header, "ETag"))
	newETag := strings.TrimSpace(headerGet(resp.Header, "ETag"))
	if newETag != "" && !isWeakETag(newETag) {
		// Strong validator in 304 requires strong comparison (both must be strong and equal).
		return storedETag != "" && !isWeakETag(storedETag) && storedETag == newETag
	}
	if storedETag != "" && newETag != "" {
		return stripWeakETag(storedETag) == stripWeakETag(newETag)
	}
	if storedETag != "" {
		return false
	}
	if storedLM := headerGet(p.resp.Header, "Last-Modified"); storedLM != "" {
		return storedLM == headerGet(resp.Header, "Last-Modified")
	}
	return true
}

// mergedHeaders updates stored response headers from a 304 validation response
// per RFC 9111 sections 3.1, 3.2, and 4.3.4.
func (p *Policy) mergedHeaders(newHeaders http.Header) http.Header {
	merged := cloneHeader(p.resp.Header)
	// Reset stale Age from the original stored response unless the 304 carries a new Age.
	merged.Del("Age")
	hopByHop := hopByHopHeaders(newHeaders)
	for key, values := range newHeaders {
		canonicalKey := http.CanonicalHeaderKey(key)
		if isExcluded304Header(canonicalKey) || hopByHop[canonicalKey] {
			continue
		}
		copied := append([]string(nil), values...)
		merged[canonicalKey] = copied
	}
	return merged
}

func isExcluded304Header(name string) bool {
	switch http.CanonicalHeaderKey(name) {
	case "Content-Length", "Content-Encoding", "Transfer-Encoding", "Content-Range":
		return true
	default:
		return false
	}
}

func isWeakETag(value string) bool {
	return strings.HasPrefix(strings.TrimSpace(value), "W/")
}

func stripWeakETag(value string) string {
	value = strings.TrimSpace(value)
	if strings.HasPrefix(value, "W/") {
		return strings.TrimSpace(strings.TrimPrefix(value, "W/"))
	}
	return value
}

func strongETagList(value string) string {
	var strong []string
	for _, etag := range splitHTTPList(value) {
		etag = strings.TrimSpace(etag)
		if etag == "" || isWeakETag(etag) {
			continue
		}
		strong = append(strong, etag)
	}
	return strings.Join(strong, ", ")
}

func filterWarnings(headers http.Header) {
	warnings := headerValues(headers, "Warning")
	if len(warnings) == 0 {
		return
	}
	var kept []string
	for _, value := range warnings {
		for _, warning := range splitHTTPList(value) {
			warning = strings.TrimSpace(warning)
			if warning == "" || isOneHundredLevelWarning(warning) {
				continue
			}
			kept = append(kept, warning)
		}
	}
	headers.Del("Warning")
	if len(kept) > 0 {
		headers.Set("Warning", strings.Join(kept, ", "))
	}
}

func isOneHundredLevelWarning(warning string) bool {
	warning = strings.TrimSpace(warning)
	return len(warning) >= 3 && warning[0] == '1' && warning[1] >= '0' && warning[1] <= '9' && warning[2] >= '0' && warning[2] <= '9'
}
