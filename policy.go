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
	if p == nil {
		return StoreDecision{Reason: StoreSkipStatus}
	}
	return p.decision
}

// Storable reports whether this response can be stored.
func (p *Policy) Storable() bool {
	return p != nil && p.decision.Storable
}

// Age returns the current age using RFC 9111 section 4.2.3.
func (p *Policy) Age(now time.Time) time.Duration {
	if p == nil {
		return 0
	}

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
	correctedAgeValue := p.derived.responseAge + responseDelay
	correctedInitialAge := apparentAge
	if correctedAgeValue > correctedInitialAge {
		correctedInitialAge = correctedAgeValue
	}

	residentTime := now.Sub(p.responseTime)
	if residentTime < 0 {
		residentTime = 0
	}
	return correctedInitialAge + residentTime
}

// TimeToLive returns the remaining freshness lifetime at now.
func (p *Policy) TimeToLive(now time.Time) time.Duration {
	if p == nil {
		return 0
	}
	ageRemaining := p.freshnessLifetime() - p.Age(now)
	ttl := ageRemaining
	respCC := p.responseCacheControl()
	if seconds, ok := respCC.delta("stale-if-error"); ok && ageRemaining+time.Duration(seconds)*time.Second > ttl {
		ttl = ageRemaining + time.Duration(seconds)*time.Second
	}
	if seconds, ok := respCC.delta("stale-while-revalidate"); ok && ageRemaining+time.Duration(seconds)*time.Second > ttl {
		ttl = ageRemaining + time.Duration(seconds)*time.Second
	}
	if ttl < 0 {
		return 0
	}
	return ttl
}

// Stale reports whether the response is stale at now.
func (p *Policy) Stale(now time.Time) bool {
	if p == nil {
		return true
	}
	return p.Age(now) >= p.freshnessLifetime()
}

// SatisfiesWithoutRevalidation reports whether req can be served directly.
func (p *Policy) SatisfiesWithoutRevalidation(req *http.Request, now time.Time) bool {
	result := p.Evaluate(req, now)
	return result.UseStored && !result.Asynchronous
}

// Evaluate describes whether req can use this stored response.
func (p *Policy) Evaluate(req *http.Request, now time.Time) EvaluateResult {
	if p == nil || req == nil || req.URL == nil {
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

	reqCC := parseCacheControl(req.Header.Values("Cache-Control"))
	if reqCC.has("no-cache") || reqCC.has("no-store") || hasHeaderToken(headerValues(req.Header, "Pragma"), "no-cache") {
		return EvaluateResult{Revalidate: true}
	}
	age := p.Age(now)
	if maxAge, ok := reqCC.delta("max-age"); ok && age >= time.Duration(maxAge)*time.Second {
		return EvaluateResult{Revalidate: true}
	}
	if minFresh, ok := reqCC.delta("min-fresh"); ok && p.TimeToLive(now) < time.Duration(minFresh)*time.Second {
		return EvaluateResult{Revalidate: true}
	}

	respCC := p.responseCacheControl()
	if respCC.has("no-cache") || respCC.has("must-revalidate") {
		return EvaluateResult{Revalidate: true}
	}
	if !p.Stale(now) {
		return EvaluateResult{UseStored: true}
	}
	if reqCC.has("max-stale") {
		staleBy := age - p.freshnessLifetime()
		maxStaleValue := reqCC.value("max-stale")
		if maxStaleValue == "" {
			return EvaluateResult{UseStored: true}
		}
		if seconds, ok := reqCC.delta("max-stale"); ok && staleBy < time.Duration(seconds)*time.Second {
			return EvaluateResult{UseStored: true}
		}
	}
	if swr, ok := respCC.delta("stale-while-revalidate"); ok {
		if age < p.freshnessLifetime()+time.Duration(swr)*time.Second {
			return EvaluateResult{UseStored: true, Asynchronous: true}
		}
	}
	return EvaluateResult{Revalidate: true}
}

// ResponseHeaders returns cached response headers with hop-by-hop fields
// removed and Age recalculated.
func (p *Policy) ResponseHeaders(now time.Time) http.Header {
	if p == nil {
		return http.Header{}
	}
	headers := cloneHeader(p.resp.Header)
	for name := range hopByHopHeaders(headers) {
		headers.Del(name)
	}
	filterWarnings(headers)
	if p.shouldAddHeuristicWarning(now) {
		if existing := headers.Get("Warning"); existing != "" {
			headers.Set("Warning", existing+`, 113 - "rfc7234 5.5.4"`)
		} else {
			headers.Set("Warning", `113 - "rfc7234 5.5.4"`)
		}
	}
	headers.Set("Age", strconv.FormatInt(int64(p.Age(now)/time.Second), 10))
	headers.Set("Date", now.UTC().Format(http.TimeFormat))
	return headers
}

// RevalidationHeaders returns request headers for a conditional revalidation.
func (p *Policy) RevalidationHeaders(req *http.Request) http.Header {
	if p == nil {
		return http.Header{}
	}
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
	if p == nil {
		return nil, errors.New("cachepolicy: nil policy")
	}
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
	if respCC.has("no-store") {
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
	if respCC.has("s-maxage") || respCC.has("max-age") || respCC.has("public") || respCC.has("immutable") {
		return true
	}
	if p.derived.responseExpiresOK || headerGet(p.resp.Header, "Expires") != "" {
		return true
	}
	return statusCodeCacheableByDefault[p.resp.StatusCode]
}

func (p *Policy) hasExplicitExpiration(respCC cacheControl) bool {
	if !p.opts.Private && respCC.has("s-maxage") {
		return true
	}
	return respCC.has("max-age") || p.derived.responseExpiresOK || headerGet(p.resp.Header, "Expires") != ""
}

func (p *Policy) freshnessLifetime() time.Duration {
	return p.derived.freshness
}

func (p *Policy) computeFreshnessLifetime() time.Duration {
	respCC := p.responseCacheControl()
	if !p.Storable() || respCC.has("no-cache") || p.responsePragmaNoCache() {
		return 0
	}
	if !p.opts.Private && p.hasVaryStar() {
		return 0
	}
	if !p.opts.Private && respCC.has("proxy-revalidate") {
		return 0
	}
	if !p.opts.Private && headerGet(p.resp.Header, "Set-Cookie") != "" && !respCC.has("public") && !respCC.has("immutable") {
		return 0
	}

	lifetime := time.Duration(-1)
	if !p.opts.Private {
		if seconds, ok := respCC.delta("s-maxage"); ok {
			lifetime = time.Duration(seconds) * time.Second
		}
	}
	if lifetime < 0 {
		if seconds, ok := respCC.delta("max-age"); ok {
			lifetime = time.Duration(seconds) * time.Second
		}
	}
	if lifetime < 0 {
		if p.derived.responseExpiresOK {
			date := p.responseTime
			if p.derived.responseDateOK {
				date = p.derived.responseDate
			}
			lifetime = p.derived.responseExpires.Sub(date)
			if lifetime < 0 {
				lifetime = 0
			}
		}
	}
	if lifetime < 0 {
		lifetime = p.heuristicFreshness()
	}
	if respCC.has("immutable") && lifetime < *p.opts.ImmutableMinTimeToLive {
		lifetime = *p.opts.ImmutableMinTimeToLive
	}
	if lifetime < 0 {
		return 0
	}
	return lifetime
}

func (p *Policy) heuristicFreshness() time.Duration {
	if !statusCodeCacheableByDefault[p.resp.StatusCode] {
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
	p.derived.responseExpires, p.derived.responseExpiresOK = p.headerTime("Expires")
	p.derived.responseLastModified, p.derived.responseLastModifiedOK = p.headerTime("Last-Modified")

	ageCC := cacheControl{directives: map[string]string{"age": headerGet(p.resp.Header, "Age")}}
	ageSeconds, _ := ageCC.delta("age")
	p.derived.responseAge = time.Duration(ageSeconds) * time.Second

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
	return joinedHeaderValue(a, name) == joinedHeaderValue(b, name)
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
	if joinedHeaderValue(p.req.Header, "Host") != "" && joinedHeaderValue(p.req.Header, "Host") != joinedHeaderValue(req.Header, "Host") {
		return false
	}
	return p.varyMatches(req)
}

func (p *Policy) revalidationForbidsWeakValidators(headers http.Header) bool {
	return headerGet(headers, "Accept-Ranges") != "" ||
		headerGet(headers, "If-Match") != "" ||
		headerGet(headers, "If-Unmodified-Since") != "" ||
		(p.req.Method != "" && p.req.Method != http.MethodGet)
}

func (p *Policy) staleIfErrorApplies(status int, now time.Time) bool {
	if status < 500 || status > 599 {
		return false
	}
	return p.staleIfErrorAllows(now)
}

func (p *Policy) staleIfErrorAllows(now time.Time) bool {
	seconds, ok := p.responseCacheControl().delta("stale-if-error")
	if !ok {
		return false
	}
	return p.Age(now) < p.freshnessLifetime()+time.Duration(seconds)*time.Second
}

func (p *Policy) revalidationMatches(resp *http.Response) bool {
	if resp.StatusCode != http.StatusNotModified {
		return false
	}

	storedETag := headerGet(p.resp.Header, "ETag")
	newETag := headerGet(resp.Header, "ETag")
	if newETag != "" && !isWeakETag(newETag) {
		return stripWeakETag(storedETag) == stripWeakETag(newETag)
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

func (p *Policy) mergedHeaders(newHeaders http.Header) http.Header {
	merged := cloneHeader(p.resp.Header)
	for key, values := range newHeaders {
		if isExcluded304Header(key) {
			continue
		}
		copied := append([]string(nil), values...)
		merged[http.CanonicalHeaderKey(key)] = copied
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

func (p *Policy) shouldAddHeuristicWarning(now time.Time) bool {
	if p.hasExplicitExpiration(p.responseCacheControl()) {
		return false
	}
	return p.Age(now) > 24*time.Hour && p.freshnessLifetime() > 24*time.Hour
}
