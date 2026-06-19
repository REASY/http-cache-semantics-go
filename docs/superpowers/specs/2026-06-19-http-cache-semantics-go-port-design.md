# Go HTTP Cache Semantics Module Design

---
**Status**: Draft  
**Created**: 2026-06-19  
**Last Updated**: 2026-06-19  
**Author**: Codex  
**Reviewers**: HTTP cache semantics module maintainers  
**Related ADRs**: None  
---

## Overview

Create a greenfield external Go module that implements HTTP cache semantics, using the JavaScript `http-cache-semantics` package as the behavioral reference. The module will decide whether HTTP responses may be stored, reused, revalidated, or refreshed according to HTTP caching semantics.

The proposed module path is `gitlab.agodadev.io/strategic-pricing/http-cache-semantics-go`. The exported package name should be `cachepolicy`.

## Goals

- Provide a Go-native HTTP cache semantics engine for shared and private HTTP caches.
- Match the behavior of `http-cache-semantics` 4.2.0 closely enough that upstream-compatible tests pass.
- Expose a small API centered on `Policy`, not a full cache implementation.
- Make policy values serializable so callers can persist policy metadata with cached responses.
- Keep request/response handling compatible with Go's standard `net/http` types.
- Keep the implementation dependency-light and auditable.

## Non-Goals

- Do not implement a cache backend, persistence format, eviction policy, or cache warming.
- Do not implement a `net/http.RoundTripper` as the primary API.
- Do not perform HTTP requests or revalidation network I/O.
- Do not define deployment-specific cache keys, quotas, metrics, or logging.
- Do not guarantee byte-for-byte parity for private undocumented JavaScript object serialization.

## Background

HTTP cache correctness is subtle. A response that appears fresh may still be unusable for a later request because of `Vary`, request cache directives, authentication, shared-cache restrictions, validators, or stale handling rules. Conversely, a stale response may be reusable after conditional revalidation or under specific stale extension directives.

Existing Go libraries are either RFC 7234-era, private-client oriented, transport-oriented, or not exposed as small reusable semantics engines. The JavaScript `http-cache-semantics` package is widely used and designed specifically to help build correct HTTP caches. A Go implementation provides a native, auditable semantics layer without requiring a specific transport or cache backend.

## Requirements

### Functional Requirements

1. **Shared And Private Cache Semantics**: The module must support both shared-cache and private-cache behavior through options.
2. **Storeability Decision**: The module must expose whether a response may be stored. If not storable, callers must be able to determine a coarse reason for observability.
3. **Freshness Decision**: The module must determine whether a cached response satisfies a later request without revalidation.
4. **Response Header Rewriting**: The module must return response headers suitable for serving a cached response, including updated `Age` and removal of hop-by-hop headers.
5. **Revalidation Support**: The module must produce conditional request headers for stale entries when validators are available.
6. **Revalidation Merge**: The module must update policy and response headers after a 304 response.
7. **Vary Support**: The module must respect `Vary`, including `Vary: *` as not reusable.
8. **Authenticated Responses**: Shared-cache storage of responses to requests with `Authorization` must require directives that explicitly allow shared caching.
9. **Directive Coverage**: The module must cover `Cache-Control`, `Expires`, `Date`, `Age`, `ETag`, `Last-Modified`, `Pragma`, `Vary`, `Surrogate-Control` where compatible with the source library behavior, and hop-by-hop header filtering.
10. **Stale Extensions**: The module must support `stale-if-error` and `stale-while-revalidate` compatible with the source library.
11. **Persistence-Friendly Policy**: The policy must marshal and unmarshal to stable JSON so callers can persist policy metadata beside cached response bytes.

### Non-Functional Requirements

1. **Correctness First**: Behavior parity and RFC-oriented tests are more important than minimizing code size.
2. **Low Allocation Path**: Freshness checks should avoid reading response bodies and avoid unnecessary request cloning.
3. **Concurrency Safe Values**: `Policy` values should be immutable after construction. Methods must not mutate caller-owned request or response headers.
4. **No Network I/O**: The module must not perform network operations.
5. **No Persistence Side Effects**: The module must not read or write files, databases, or external systems.
6. **Stable Public API**: The initial public API must be intentionally small to preserve compatibility.
7. **License Compliance**: The module must preserve BSD-2-Clause attribution from the source package and clearly document ported code origin.

## Proposed Solution

### Module Structure

```text
http-cache-semantics-go/
  go.mod
  LICENSE
  NOTICE
  README.md
  policy.go
  options.go
  types.go
  headers.go
  cache_control.go
  freshness.go
  revalidation.go
  serialization.go
  internal/
    token.go
    time.go
  testdata/
    upstream/
  policy_test.go
  cache_control_test.go
  vary_test.go
  revalidation_test.go
```

### Public API

```go
package cachepolicy

import (
	"net/http"
	"time"
)

type Options struct {
	Shared                  bool
	CacheHeuristic          float64
	ImmutableMinTimeToLive  time.Duration
	IgnoreCargoCult         bool
	TrustServerDate         bool
	CacheableStatusCodes    map[int]bool
}

type Policy struct {
	// unexported immutable fields
}

type StoreDecision struct {
	Storable bool
	Reason   StoreSkipReason
}

type StoreSkipReason string

const (
	StoreSkipNone                 StoreSkipReason = ""
	StoreSkipMethod               StoreSkipReason = "method"
	StoreSkipStatus               StoreSkipReason = "status"
	StoreSkipNoStore              StoreSkipReason = "no-store"
	StoreSkipPrivate              StoreSkipReason = "private"
	StoreSkipAuthorization        StoreSkipReason = "authorization"
	StoreSkipVaryWildcard         StoreSkipReason = "vary-wildcard"
	StoreSkipNoExplicitFreshness  StoreSkipReason = "no-explicit-freshness"
	StoreSkipMalformedHeader      StoreSkipReason = "malformed-header"
)

type RevalidationResult struct {
	Modified    bool
	NotModified bool
	Policy      *Policy
	Headers     http.Header
}

func NewPolicy(req *http.Request, resp *http.Response, opts Options) (*Policy, error)

func (p *Policy) StoreDecision() StoreDecision
func (p *Policy) Storable() bool
func (p *Policy) TimeToLive(now time.Time) time.Duration
func (p *Policy) Age(now time.Time) time.Duration
func (p *Policy) Stale(now time.Time) bool

func (p *Policy) SatisfiesWithoutRevalidation(req *http.Request, now time.Time) bool
func (p *Policy) ResponseHeaders(now time.Time) http.Header
func (p *Policy) RevalidationHeaders(req *http.Request) http.Header
func (p *Policy) AfterResponse(req *http.Request, resp *http.Response, now time.Time) (*RevalidationResult, error)

func (p *Policy) MarshalJSON() ([]byte, error)
func (p *Policy) UnmarshalJSON(data []byte) error
```

The API takes `now` explicitly for methods that depend on time. This makes behavior deterministic in tests and avoids hidden global clocks.

### Request And Response Handling

`NewPolicy` will snapshot only the request and response metadata needed for cache decisions:

- Request method
- Request URL or normalized URL string
- Request headers relevant to cache directives and `Vary`
- Response status
- Response headers
- Request time and response time
- Options

It must not store request or response bodies.

### Header Model

Headers will use `http.Header` at API boundaries. Internally, header names will be canonicalized case-insensitively while preserving enough structure to match source-library behavior.

The module must treat comma-joinable headers according to HTTP list rules where applicable. It must be careful with `Set-Cookie`, which is not list-joinable and is unsafe for shared cache reuse unless the policy and caller explicitly allow the relevant case.

Hop-by-hop headers must be removed from cached response headers:

- `Connection`
- headers named by `Connection`
- `Keep-Alive`
- `Proxy-Authenticate`
- `Proxy-Authorization`
- `TE`
- `Trailer`
- `Transfer-Encoding`
- `Upgrade`

The default policy should also remove `Age` before recalculating it.

### Cache-Control Parser

The parser must support:

- Token directives
- Quoted values
- Repeated directives
- Invalid delta-seconds values
- Case-insensitive directive names
- Extension directives

Directive parsing must be independent and testable. It should expose typed helpers internally, not as a broad public API unless needed later.

### Freshness And Age

The module must implement freshness lifetime and current age calculations using:

- `Cache-Control: s-maxage`
- `Cache-Control: max-age`
- `Expires`
- `Date`
- `Age`
- heuristic freshness when allowed by options
- immutable handling compatible with the source package

The module should preserve the source behavior for bad clocks and malformed time headers. Where source behavior is ambiguous, tests should document the chosen behavior.

### Reuse Decision

`SatisfiesWithoutRevalidation` must return false when:

- Request method or URL does not match.
- `Vary` does not match.
- `Vary: *` is present.
- Request cache directives require revalidation.
- Cached response is stale and no stale extension allows use.
- Proxy revalidation directives forbid serving stale.
- `Authorization` or shared-cache restrictions are violated.

### Revalidation

`RevalidationHeaders` must return headers for a conditional request when possible:

- `If-None-Match` from `ETag`
- `If-Modified-Since` from `Last-Modified`

`AfterResponse` must:

- Treat 304 as not modified and merge allowed response headers into the cached metadata.
- Treat non-304 as modified and return a new policy based on the new response.
- Preserve correct `Age`, `Date`, `Expires`, validators, and cache directives.

### Serialization

The JSON representation must be stable and versioned:

```go
type policyJSON struct {
	SchemaVersion int                 `json:"schema_version"`
	Options       Options             `json:"options"`
	Request       storedRequest       `json:"request"`
	Response      storedResponse      `json:"response"`
	RequestTime   time.Time           `json:"request_time"`
	ResponseTime  time.Time           `json:"response_time"`
	Parsed        parsedPolicySummary `json:"parsed"`
}
```

Schema version `1` is the initial format. Unknown future schema versions must return an error.

### Module Boundary

The module is limited to HTTP cache semantics:

- whether a response is storable
- whether a stored response is reusable for a later request
- which response headers should be served with a stored response
- which request headers should be sent for conditional revalidation
- how policy metadata changes after a revalidation response

All operations are pure with respect to external systems. The module does not execute requests, persist bytes, evict entries, or observe runtime metrics.

## Alternative Approaches

### Use Existing Go Libraries

Existing Go packages are either RFC 7234-era, private-client focused, transport-focused, or not designed as small reusable HTTP cache semantics engines.

This alternative is rejected because the goal is a standalone semantics module with shared-cache coverage and no required cache backend or transport implementation.

### Embed JavaScript Or Rust

Calling the JavaScript package or the Rust port through FFI would preserve behavior but add runtime and operational complexity.

This alternative is rejected because Go callers should not need cross-runtime policy checks on the hot request path.

### Implement A Minimal Subset

A minimal subset would handle only `max-age`, `expires`, `no-store`, and `Vary`.

This alternative is rejected because the stated requirement is to respect HTTP response headers, and subtle shared-cache cases around `Authorization`, `private`, `s-maxage`, revalidation, and stale extensions are exactly where simple implementations fail.

## Trade-offs

### Benefits

- Precise behavior suitable for shared and private HTTP caches.
- No dependency on stale Go HTTP cache packages.
- Policy can be tested independently from any cache backend.
- Cache persistence and transport are outside the semantic core.
- The module can be reused by any Go cache implementation that needs HTTP cache semantics.

### Costs

- Porting requires careful test parity work.
- The module becomes maintained code, including future RFC and source-library changes.
- Some JavaScript behavior may not map directly to Go's `http.Header` model.
- Exact parity may require preserving source-library quirks that are not obvious from RFC text alone.

## Testing Strategy

### Upstream Parity Tests

Port the JavaScript package's test cases into Go before release. The initial port is complete when:

- Storeability tests match.
- Fresh/stale tests match.
- `Vary` tests match.
- Request directive tests match.
- Response directive tests match.
- Revalidation tests match.
- Serialization round-trip tests pass.

### RFC-Focused Tests

Add Go-native table tests for:

- `Cache-Control: no-store`
- `Cache-Control: private`
- `Cache-Control: private="field-name"`
- `Cache-Control: no-cache`
- `Cache-Control: max-age=0`
- `Cache-Control: s-maxage`
- `Cache-Control: must-revalidate`
- `Cache-Control: proxy-revalidate`
- `Cache-Control: stale-if-error`
- `Cache-Control: stale-while-revalidate`
- `Expires` before and after `Date`
- malformed `Date`, `Age`, and `Expires`
- `Age` calculation
- `ETag` and `Last-Modified` revalidation
- `Vary: Origin`
- `Vary: Accept-Encoding`
- `Vary: *`
- requests with `Authorization`
- requests with `Cache-Control: no-cache`
- requests with `Cache-Control: only-if-cached`
- range requests and `206 Partial Content`

### Differential Tests

For high-risk cases, run the original JavaScript package and the Go port against the same JSON fixtures and compare:

- storable
- ttl
- satisfies without revalidation
- revalidation headers
- response headers

The differential harness may live under `tools/` or `testdata/` and does not need to run in normal unit tests.

### Fuzz Tests

Fuzz:

- `Cache-Control` parser
- HTTP date parsing wrappers
- `Vary` matching
- policy JSON unmarshal

Fuzz tests must ensure malformed input never panics.

## Implementation Phases

### Phase 1: Module Scaffold And API

- Create external Go module.
- Add license and attribution.
- Define public API.
- Add empty policy implementation returning conservative results.
- Add initial test fixture structure.

### Phase 2: Header And Directive Parsing

- Port `Cache-Control` parser.
- Implement date, age, and hop-by-hop helpers.
- Add parser and header tests.

### Phase 3: Storeability And Freshness

- Implement `NewPolicy`, `StoreDecision`, `Storable`, `Age`, `TimeToLive`, and `Stale`.
- Port storeability and freshness tests.

### Phase 4: Reuse And Vary

- Implement `SatisfiesWithoutRevalidation`.
- Implement `ResponseHeaders`.
- Implement `Vary` matching and `Vary: *`.
- Port reuse tests.

### Phase 5: Revalidation

- Implement `RevalidationHeaders`.
- Implement `AfterResponse`.
- Port revalidation tests.

### Phase 6: Serialization

- Implement stable JSON marshal/unmarshal.
- Add schema versioning.
- Add forward-compatibility tests for unknown versions.

## Acceptance Criteria

- The external module builds with `go test ./...`.
- The public API is documented with examples.
- Ported upstream behavior tests pass or have documented intentional differences.
- The module has no runtime dependency on JavaScript, Node.js, Rust, cgo, or network access.
- `Policy` JSON can be persisted and later restored to make identical freshness decisions for fixed `now`.
- Callers can use the module without importing internal packages.

## Documentation Requirements

- README with quick-start examples for shared-cache and private-cache usage.
- API docs for all exported types and functions.
- Porting notes documenting source version and intentional deviations.
- Security notes for shared-cache use, especially `Authorization`, `Set-Cookie`, `private`, and `Vary`.
- Upgrade notes describing how to compare against future upstream package versions.

## Risks

- **Semantic drift from upstream**: Mitigate with fixture-based differential tests.
- **Incorrect shared-cache behavior**: Mitigate with explicit tests for `Authorization`, `private`, `s-maxage`, and `proxy-revalidate`.
- **Header canonicalization mismatches**: Mitigate with tests using varied header casing and repeated header lines.
- **Unsafe persistence by callers**: Mitigate with conservative defaults and documentation that `Storable=false` means callers must not persist response or associated request metadata for reuse.
- **Overly broad API**: Mitigate by keeping parsing helpers internal until a real caller needs them.

## References

- `http-cache-semantics` npm package: https://www.npmjs.com/package/http-cache-semantics
- Source repository: https://github.com/kornelski/http-cache-semantics
- Rust port reference: https://github.com/kornelski/rusty-http-cache-semantics
- RFC 9111: https://www.rfc-editor.org/rfc/rfc9111
- RFC 5861: https://www.rfc-editor.org/rfc/rfc5861

## Revision History

| Date | Author | Changes |
|------|--------|---------|
| 2026-06-19 | Codex | Initial draft |
