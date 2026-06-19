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

The module is a **public GitHub repository** with module path `github.com/REASY/http-cache-semantics-go`. The exported package name should be `cachepolicy`.

The reference implementation is `http-cache-semantics` **4.2.0** (`github.com/kornelski/http-cache-semantics`). Concrete behavioral claims in this document are anchored to that source (`index.js`) and its test suite. Intentional deviations from upstream are listed explicitly in [Porting Notes And Intentional Deviations](#porting-notes-and-intentional-deviations).

## Goals

- Provide a Go-native HTTP cache semantics engine for shared and private HTTP caches.
- Match the behavior of `http-cache-semantics` 4.2.0 closely enough that upstream-derived parity tests pass, except where this document records an intentional deviation.
- Expose a small API centered on `Policy`, not a full cache implementation.
- Make policy values serializable so callers can persist policy metadata with cached responses.
- Keep request/response handling compatible with Go's standard `net/http` types.
- Keep the implementation dependency-light and auditable.

## Non-Goals

- Do not implement a cache backend, persistence format, eviction policy, or cache warming.
- Do not implement a `net/http.RoundTripper` as the primary API.
- Do not perform HTTP requests or revalidation network I/O.
- Do not define deployment-specific cache keys, quotas, metrics, or logging.
- Do not interoperate with the JavaScript/Rust `toObject()` serialization format. The Go serialization format is its own versioned schema (see [Open Decision 1](#open-decisions)).
- Do not implement field-name stripping for `private="field"` or `no-cache="field"`. These quoted forms are treated as their bare directive, matching upstream.
- Do not synthesize a `504` for request `only-if-cached`; that is a caller/transport concern.
- Do not guarantee byte-for-byte parity for private undocumented JavaScript object serialization.

## Background

HTTP cache correctness is subtle. A response that appears fresh may still be unusable for a later request because of `Vary`, request cache directives, authentication, shared-cache restrictions, validators, or stale handling rules. Conversely, a stale response may be reusable after conditional revalidation or under specific stale extension directives.

Existing Go libraries are either RFC 7234-era, private-client oriented, transport-oriented, or not exposed as small reusable semantics engines. The JavaScript `http-cache-semantics` package is widely used and designed specifically to help build correct HTTP caches. A Go implementation provides a native, auditable semantics layer without requiring a specific transport or cache backend.

## Requirements

### Functional Requirements

1. **Shared And Private Cache Semantics**: The module must support both shared-cache and private-cache behavior through options.
2. **Storeability Decision**: The module must expose whether a response may be stored. If not storable, callers must be able to determine a coarse reason for observability. The set of reasons must correspond exactly to upstream `storable()` failure conditions (see [Reuse Decision](#reuse-decision) for what is deliberately *not* a storability failure).
3. **Freshness Decision**: The module must determine whether a cached response satisfies a later request without revalidation.
4. **Response Header Rewriting**: The module must return response headers suitable for serving a cached response, including updated `Age` and removal of hop-by-hop headers.
5. **Revalidation Support**: The module must produce conditional request headers for stale entries when validators are available.
6. **Revalidation Merge**: The module must update policy and response headers after a 304 response, and must distinguish a validator *match* from a non-matching 304.
7. **Vary Support**: The module must respect `Vary`, including `Vary: *` as not reusable.
8. **Authenticated Responses**: Shared-cache storage of responses to requests with `Authorization` must require directives that explicitly allow shared caching. Upstream permits storage only when one of `must-revalidate`, `public`, or `s-maxage` is present.
9. **Directive Coverage**: The module must cover `Cache-Control`, `Expires`, `Date`, `Age`, `ETag`, `Last-Modified`, `Pragma`, `Vary`, and hop-by-hop header filtering, matching the source library behavior. `Surrogate-Control` is **not** covered (upstream 4.2.0 does not read it; see [Open Decision 2](#open-decisions)).
10. **Stale Extensions**: The module must support `stale-if-error` and `stale-while-revalidate` compatible with the source library, including surfacing the asynchronous-revalidation signal.
11. **Persistence-Friendly Policy**: The policy must marshal and unmarshal to stable JSON so callers can persist policy metadata beside cached response bytes, and a restored policy must make identical store/reuse/revalidation decisions for a fixed `now`.

### Non-Functional Requirements

1. **Correctness First**: Behavior parity and RFC-oriented tests are more important than minimizing code size.
2. **Low Allocation Path**: Freshness/reuse checks should avoid reading response bodies, avoid unnecessary request cloning, and reuse derived policy state computed at construction/restore time.
3. **Concurrency Safe Values**: A constructed `Policy` is immutable; all read methods (`Storable`, `Age`, `TimeToLive`, `Stale`, `SatisfiesWithoutRevalidation`, `ResponseHeaders`, `RevalidationHeaders`, `Evaluate`, `MarshalJSON`) must not mutate the `Policy`, the caller-owned request/response, or any caller-owned header map. `UnmarshalJSON` is the sole mutator and may only populate a zero-value `Policy` (see [Serialization](#serialization)).
4. **No Network I/O**: The module must not perform network operations.
5. **No Persistence Side Effects**: The module must not read or write files, databases, or external systems.
6. **Stable Public API**: The initial public API must be intentionally small to preserve compatibility. Exported enum values must all be reachable by the implementation (no dead values).
7. **License Compliance**: The module must preserve BSD-2-Clause attribution from the source package and clearly document ported code origin.

## Proposed Solution

### Module Structure

```text
http-cache-semantics-go/
  go.mod
  Makefile
  LICENSE
  NOTICE
  README.md
  CHANGELOG.md
  policy.go
  options.go
  types.go
  headers.go
  cache_control.go
  serialization.go
  testdata/
    differential/        // input+expected JSON fixtures for the differential harness
  tools/
    jsref/               // Node shim that emits reference outputs from upstream 4.2.0
  policy_test.go
  cache_control_test.go
  vary_test.go
  satisfy_test.go
  revalidation_test.go
  upstream_*_test.go
  differential_test.go
  fuzz_test.go
  bench_test.go
  example_test.go
```

### Public API

```go
package cachepolicy

import (
	"net/http"
	"time"
)

type Options struct {
	// Private selects private-cache semantics. The zero value (false) is a
	// SHARED cache, matching upstream's shared=true default and failing safe:
	// a forgotten field cannot silently disable shared-cache safety gates
	// (Authorization, Set-Cookie freshness, private, proxy-revalidate).
	Private bool

	// CacheHeuristic is the fraction of (Date - Last-Modified) used for
	// heuristic freshness. Upstream default 0.1.
	CacheHeuristic float64

	// ImmutableMinTimeToLive is the minimum freshness lifetime applied to
	// responses marked Cache-Control: immutable. Nil uses the upstream default
	// 24h; a non-nil zero disables the floor, matching upstream's explicit
	// immutableMinTimeToLive: 0 option.
	ImmutableMinTimeToLive *time.Duration

	// IgnoreCargoCult drops "cargo-cult" no-cache headers (e.g. a bare
	// Expires=0 + max-age=0 combination some origins emit by reflex).
	IgnoreCargoCult bool
}

// DefaultOptions returns the upstream-equivalent defaults: a shared cache with
// CacheHeuristic=0.1 and ImmutableMinTimeToLive=24h. Callers SHOULD start from
// DefaultOptions() and override fields rather than constructing Options{}.
func DefaultOptions() Options

type Policy struct {
	// unexported immutable fields
}

type StoreDecision struct {
	Storable bool
	Reason   StoreSkipReason
}

type StoreSkipReason string

const (
	StoreSkipNone                StoreSkipReason = ""
	StoreSkipMethod              StoreSkipReason = "method"
	StoreSkipStatus              StoreSkipReason = "status"
	StoreSkipRequestNoStore      StoreSkipReason = "request-no-store"
	StoreSkipResponseNoStore     StoreSkipReason = "response-no-store"
	StoreSkipPrivate             StoreSkipReason = "private"
	StoreSkipAuthorization       StoreSkipReason = "authorization"
	StoreSkipNoExplicitFreshness StoreSkipReason = "no-explicit-freshness"
)

// EvaluateResult describes how a cached response may be used for a request,
// mirroring upstream evaluateRequest().
type EvaluateResult struct {
	// UseStored is true when the stored response may be served as-is.
	UseStored bool
	// Asynchronous is true when the stored response may be served while a
	// revalidation happens in the background (stale-while-revalidate). It is
	// only meaningful when UseStored is true.
	Asynchronous bool
	// Revalidate is true when the caller must revalidate before serving.
	Revalidate bool
}

type RevalidationResult struct {
	// Modified is true when the validation response was not a 304
	// (status != 304). Computed independently of Matches.
	Modified bool
	// Matches is true when the validation response confirms the stored
	// response (304 with a matching validator, or no validator on either
	// side). When false, Policy is a fresh policy built from the new response.
	Matches bool
	// Policy is the policy to use going forward: the merged stored policy when
	// Matches, otherwise a new policy from (req, resp).
	Policy  *Policy
	Headers http.Header
}

// NewPolicy constructs a policy capturing time.Now() as both the request and
// response time. Use NewPolicyWithTimes for deterministic tests and for
// restoring a snapshot with a known response baseline.
func NewPolicy(req *http.Request, resp *http.Response, opts Options) (*Policy, error)

// NewPolicyWithTimes constructs a policy with explicit request/response times.
// responseTime is the freshness/age baseline; requestTime is used for the
// RFC 9111 §4.2.3 response_delay term (see Freshness And Age).
func NewPolicyWithTimes(req *http.Request, resp *http.Response, requestTime, responseTime time.Time, opts Options) (*Policy, error)

func (p *Policy) StoreDecision() StoreDecision
func (p *Policy) Storable() bool
func (p *Policy) TimeToLive(now time.Time) time.Duration
func (p *Policy) Age(now time.Time) time.Duration
func (p *Policy) Stale(now time.Time) bool

func (p *Policy) SatisfiesWithoutRevalidation(req *http.Request, now time.Time) bool
func (p *Policy) Evaluate(req *http.Request, now time.Time) EvaluateResult
func (p *Policy) ResponseHeaders(now time.Time) http.Header
func (p *Policy) RevalidationHeaders(req *http.Request) http.Header
func (p *Policy) AfterResponse(req *http.Request, resp *http.Response, now time.Time) (*RevalidationResult, error)

func (p *Policy) MarshalJSON() ([]byte, error)
func (p *Policy) UnmarshalJSON(data []byte) error

// FromJSON is a convenience constructor equivalent to UnmarshalJSON into a
// fresh Policy.
func FromJSON(data []byte) (*Policy, error)
```

The API takes `now` explicitly for methods that depend on the query time, and `responseTime` explicitly at construction for the freshness/age baseline. This makes behavior deterministic in tests and avoids hidden global clocks. `SatisfiesWithoutRevalidation` is preserved as a boolean convenience wrapper (`UseStored && !Asynchronous` under `Evaluate`); callers that need the stale-while-revalidate signal use `Evaluate`. `AfterResponse` is the analog of upstream `revalidatedPolicy`.

All `*Policy` receiver methods require a non-nil, constructed policy. Nil policy receivers are caller misuse and may panic, matching the usual Go pattern for constructed objects. Cache integrations must represent a cache miss explicitly rather than calling methods on a nil `*Policy`. Nil request arguments remain ordinary input validation where documented: for example `Evaluate(nil, now)` revalidates, and `AfterResponse(nil, resp, now)` returns an error.

#### Why `NewPolicy` returns an error

`NewPolicy`/`NewPolicyWithTimes` return a non-nil error only for caller misuse or un-snapshot-able input: a nil request or response, or a request whose URL cannot be determined/parsed for method+URL matching. Nil header maps are treated as empty, so *missing* headers never produce an error — malformed header *values* (bad dates, bad delta-seconds) are tolerated exactly as upstream tolerates them (see [Freshness And Age](#freshness-and-age)). The `(*Policy, error)` signature is kept for symmetry with `AfterResponse`.

### Cacheable Status Codes

Upstream defines **two independent** status-code sets. Both are reproduced as package-level constants (not options) so the storability gate stays parity-faithful and immutable:

```go
// understoodStatuses gates storable(): a response whose status is not in this
// set is never storable (mandatory conjunct).
var understoodStatuses = map[int]bool{
	200: true, 203: true, 204: true, 300: true, 301: true, 302: true,
	303: true, 307: true, 308: true, 404: true, 405: true, 410: true,
	414: true, 501: true,
}

// statusCodeCacheableByDefault gates *heuristic* / default freshness: it is one
// of several alternatives that satisfy the explicit-freshness requirement.
var statusCodeCacheableByDefault = map[int]bool{
	200: true, 203: true, 204: true, 206: true, 300: true, 301: true,
	308: true, 404: true, 405: true, 410: true, 414: true, 501: true,
}
```

Note the deliberate asymmetry, which a single configurable map could not express:

- **206** is default-cacheable but **not** an understood status, so `206 Partial Content` is **not** storable.
- **302, 303, 307** are understood but **not** default-cacheable, so they are storable only with explicit freshness (e.g. `max-age`, `Expires`).

These sets are intentionally not configurable in the initial API. If per-deployment configuration is ever required, it must use an immutable representation (a sorted `[]int` or opaque set type), be defensively copied in the constructor, serialize to a stable non-map wire shape, and be documented as a non-parity extension. The same defensive-copy rule applies to any future reference-type `Options` field.

### Request And Response Handling

`NewPolicy` will snapshot only the request and response metadata needed for cache decisions:

- Request method
- Request URL or normalized URL string
- Request headers relevant to cache directives and `Vary`. The presence of `Authorization` is captured as a flag, and the values of `Vary`-named request headers are snapshotted (upstream stores request headers only when the response carries `Vary`; the Go port may do the same as a size optimization — it is behaviorally inert).
- Response status
- Response headers
- Request time and response time
- Options

It must not store request or response bodies.

At construction and JSON restore time, `Policy` may compute unexported derived state from the snapshotted metadata: parsed response `Cache-Control`, parsed response dates, parsed `Age`, `Vary` metadata, and freshness lifetime. This derived state is not serialized directly; it is rebuilt from the stable JSON schema on restore. The purpose is to keep repeated `Evaluate`, `TimeToLive`, `Stale`, and response-header operations on the cache-hit path low-allocation and easy to reason about.

### Header Model

Headers will use `http.Header` at API boundaries. Internally, header names will be canonicalized case-insensitively while preserving enough structure to match source-library behavior.

The module must treat comma-joinable headers according to HTTP list rules where applicable. It must be careful with `Set-Cookie`, which is not list-joinable and is unsafe for shared cache reuse. In a shared cache, `Set-Cookie` does not block storage but zeroes freshness unless the response is `public` or `immutable` (see [Freshness And Age](#freshness-and-age)).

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
- Invalid delta-seconds values (treated as `0`, never an error)
- Case-insensitive directive names
- Extension directives

A directive with a quoted value (e.g. `private="Set-Cookie"`, `no-cache="Set-Cookie"`) MUST still register the bare directive (`private`, `no-cache`). Quoted values may contain commas, so tokenization must respect quotes when splitting the header. The module does **not** act on the field-name list inside the quotes — `private="field"` is treated identically to bare `private` (the whole response is non-storable in a shared cache; no field stripping). Field-list stripping is an explicit non-goal.

Directive parsing must be independent and testable. It should expose typed helpers internally, not as a broad public API unless needed later.

### Freshness And Age

The module must implement freshness lifetime and current age calculations.

**Freshness lifetime** (`maxAge()` analog) precedence and short-circuits, matching upstream:

- A response carrying `no-cache`, or (shared cache) `Vary: *`, or (shared cache) `proxy-revalidate`, has freshness lifetime **0** (immediately stale) — these are freshness rules, not storability gates.
- **Shared cache + `Set-Cookie` + not `public` + not `immutable`** ⇒ freshness lifetime **0**. The entry is storable but immediately stale. This prevents a shared cache from serving a `Set-Cookie`/session response to a different user. It MUST NOT appear as a `StoreSkipReason`.
- `immutable` applies the `ImmutableMinTimeToLive` floor (default 24h); an explicitly configured zero floor disables this upstream compatibility behavior.
- Otherwise lifetime is the first available of: `s-maxage` (shared caches only), `max-age`, `Expires` − `Date`, or heuristic freshness.
- Heuristic freshness applies only when there is a `Last-Modified` value and the status is in `statusCodeCacheableByDefault`, using `CacheHeuristic × (Date − Last-Modified)`.

**Current age** uses the **full RFC 9111 §4.2.3** algorithm (an intentional deviation from upstream — see [Porting Notes](#porting-notes-and-intentional-deviations)):

```
apparent_age          = max(0, responseTime − Date)
response_delay        = responseTime − requestTime
corrected_age_value   = Age_header + response_delay
corrected_initial_age = max(apparent_age, corrected_age_value)
resident_time         = now − responseTime
current_age           = corrected_initial_age + resident_time
```

This consumes both `requestTime` and `responseTime`. Upstream uses the simplified `Age_header + (now − responseTime)`; when `requestTime == responseTime` the two formulas coincide, which is how upstream Age fixtures remain valid (see [Differential Tests](#differential-tests)). Malformed `Age`/`Date` values parse to `0`/absent rather than erroring; the module preserves the source behavior for bad clocks and malformed time headers.

`TimeToLive(now) = max(0, freshnessLifetime − Age(now))`. `Stale(now) = Age(now) >= freshnessLifetime`.

### Reuse Decision

`SatisfiesWithoutRevalidation` (and the richer `Evaluate`) must return "must revalidate" / false when:

- Request method or URL does not match.
- `Vary` does not match (see [Vary semantics](#vary-semantics)).
- `Vary: *` is present.
- The request carries cache directives that require revalidation (`no-cache`, `max-age=0`, a `max-age` smaller than the current age, an unmet `min-fresh`, or `no-store`).
- The cached response is stale and no stale extension allows use. When `stale-while-revalidate` applies, `Evaluate` returns `UseStored=true, Asynchronous=true`.
- The response carries `no-cache`, or `must-revalidate` (upstream forces revalidation unconditionally in 4.2.0 — `evaluateRequest` returns a miss up front — *even while still fresh*; this is preserved for parity rather than the RFC-strict "only when stale" reading).
- For **shared caches only**, `proxy-revalidate` has zeroed freshness, making the entry stale and thus non-satisfiable unless a stale extension applies. Private caches MUST ignore `proxy-revalidate`.
- `Authorization` or shared-cache restrictions are violated.

What is explicitly **not** a reuse/storability failure: `Vary: *`, `Set-Cookie` (shared), and `proxy-revalidate` (shared) do not make a response *un-storable* — they only zero freshness. `StoreDecision().Storable` MUST equal upstream `storable()`.

#### Vary semantics

- Split the `Vary` field on commas and lowercase each field name.
- For each named header, compare the request-at-construction value against the new-request value by joining repeated `http.Header` values with `", "` on both sides.
- A header absent on both sides is a match. `Vary` absent ⇒ match. `Vary: *` ⇒ never a match.
- No value normalization (no token reordering, no case folding of values).

### Revalidation

`RevalidationHeaders` must return headers for a conditional request when possible:

- `If-None-Match` from `ETag`
- `If-Modified-Since` from `Last-Modified`

`AfterResponse` (upstream `revalidatedPolicy`) must compute two independent signals and return one of three shapes:

- `Modified = (resp.StatusCode != 304)`.
- `Matches` per upstream order:
  1. If the response has a defined status and it is not 304 ⇒ `Matches = false`.
  2. Else if the new response has a strong `ETag` (present and not matching `^\s*W/`) ⇒ `Matches` is `storedETag (weak-prefix stripped) == newETag`.
  3. Else if both stored and new responses have an `ETag` ⇒ weak-prefix-stripped equality on both sides.
  4. Else if the stored response has `Last-Modified` ⇒ string equality of `Last-Modified`.
  5. Else (no validator on either side) ⇒ `Matches = true`.

The three return shapes:

1. **`stale-if-error` early return** (before any missing-validator error): `{Policy: same, Modified: false, Matches: true}`.
2. **`!Matches`**: `{Policy: new policy from (req, resp), Modified: resp.StatusCode != 304, Matches: false}`.
3. **`Matches`** (confirming 304): `{Policy: merged, Modified: false, Matches: true}`, where the merged policy replaces stored headers per-key with the 304's headers **except** `Content-Length`, `Content-Encoding`, `Transfer-Encoding`, and `Content-Range`, and reuses the original status and method.

`AfterResponse` returns an error only when revalidation is impossible (e.g. no validators present on either response and no applicable stale extension); the `stale-if-error` path returns before that error.

> Note: the Rust port surfaces `matches` on its `BeforeRequest::Stale` value rather than on its `AfterResponse` analog. Do not cite Rust as direct precedent for the `RevalidationResult.Matches` placement; it follows the JavaScript `revalidatedPolicy` return shape.

### Serialization

The Go module uses its **own** versioned JSON schema and does not interoperate with the JavaScript/Rust `toObject()` format (an intentional non-goal). The representation must be stable and versioned:

```go
type policyJSON struct {
	SchemaVersion int            `json:"schema_version"`
	Options       Options        `json:"options"`
	Request       storedRequest  `json:"request"`
	Response      storedResponse `json:"response"`
	RequestTime   time.Time      `json:"request_time"`
	ResponseTime  time.Time      `json:"response_time"`
}
```

- Schema version `1` is the initial format. Unknown future schema versions must return an error from `UnmarshalJSON`/`FromJSON` (forward-incompatible by design; this is a Go-port choice, not upstream behavior).
- The redundant serialized `parsed` summary from the original draft is removed: directives and other derived fields are rebuilt from the stored response headers on load, so there is no risk of drift between raw headers and cached derived state.
- `storedRequest` persists at least: method, URL string, the `Authorization`-presence flag, and the snapshot of `Vary`-relevant request header values — enough to reproduce `Storable`, `SatisfiesWithoutRevalidation`, and `RevalidationHeaders` decisions after restore. The `Shared`/`Private` setting is covered via the serialized `Options`.
- Marshaling must be done via the `*Policy` pointer (a value receiver would marshal an opaque struct to `{}`). Header maps must be emitted in a deterministic order so round-trips are byte-stable.
- **`UnmarshalJSON` is the only mutating method.** Mirroring upstream's reinitialize guard, it must populate only a zero-value `Policy` and return an error if called on an already-initialized one. NFR-3 (immutability) means read methods never mutate; it does not forbid deserializing into a fresh value.

### Module Boundary

The module is limited to HTTP cache semantics:

- whether a response is storable
- whether a stored response is reusable for a later request (and whether it may be served while revalidating asynchronously)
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

Upstream's suite is exactly **8 Mocha files** under `test/`, run via `mocha` with Node's `assert`. Each is ported to a named Go target. The port is complete when all cases from these files pass or appear in a documented intentional-deviation table:

| Upstream file | Size hint | Go target | Notes |
|---|---|---|---|
| `responsetest.js` | freshness/age, time-travel | `policy_test.go` | Uses the `now += delta` idiom — see translation recipe below. |
| `okhttptest.js` | densest edge cases (OkHttp/AOSP port) | `policy_test.go` | **Must not be skipped**; richest storeability/freshness coverage. |
| `satisfytest.js` | reuse | `satisfy_test.go` | Maps to `SatisfiesWithoutRevalidation`/`Evaluate`. |
| `varytest.js` | Vary | `vary_test.go` | |
| `requesttest.js` | request directives | `satisfy_test.go` | |
| `revalidatetest.js` | revalidation headers | `revalidation_test.go` | |
| `updatetest.js` | 304 merge | `revalidation_test.go` | Maps to `AfterResponse`. |
| `misctest.js` | misc | `policy_test.go` | Includes the negative `fromObject({})` "Thaw wrong object" error path and a small clock-skew case. Port the negative-restore test. |

**Time-travel translation recipe.** Upstream advances a module clock *after* construction (`let now = 1000; … now += 48*1000; assert timeToLive drops`). In Go, the construction-time `now` becomes the `responseTime` passed to `NewPolicyWithTimes`, and each subsequent `now += delta` becomes a larger `now` passed to `TimeToLive`/`Age`/`Stale`/`SatisfiesWithoutRevalidation`. Worked example (`responsetest.js` "Ages", `max-age=100`, `Age: 50`): construct with `responseTime = t0`, then assert `TimeToLive(t0) == 50s`, `TimeToLive(t0+48s) == 2s`, `Stale(t0+53s) == true`.

### Go-Native Tests

These have no positive upstream analog and are marked Go-only:

- **Serialization round-trip**: marshal → unmarshal → identical `Storable`/`SatisfiesWithoutRevalidation`/`RevalidationHeaders`/`TimeToLive` decisions for a fixed `now`. (The negative `fromObject({})` case *is* ported from `misctest.js`; only the positive round-trip is Go-only.)
- **Full RFC §4.2.3 age** with `requestTime != responseTime` (the `response_delay` term), which upstream's simplified age does not exercise.
- **Unknown schema version** ⇒ error.

### RFC-Focused Tests

Add Go-native table tests for:

- `Cache-Control: no-store`
- `Cache-Control: private` and `private="field-name"` (both ⇒ `Storable=false`/`StoreSkipPrivate` for a shared cache; also test capitalized `Private`)
- `Cache-Control: no-cache`
- `Cache-Control: max-age=0`
- `Cache-Control: s-maxage`
- `Cache-Control: must-revalidate`
- `Cache-Control: proxy-revalidate` (shared zeroes freshness; private ignores it)
- `Cache-Control: stale-if-error`
- `Cache-Control: stale-while-revalidate` (assert `Evaluate` returns `Asynchronous=true`)
- `Expires` before and after `Date`
- malformed `Date`, `Age`, and `Expires` (must not error; treated as `0`/expired)
- `Age` calculation (and that `Age(now)` depends on `RequestTime` only via `response_delay`)
- `ETag` and `Last-Modified` revalidation, including a **non-matching 304** ⇒ `{Modified:false, Matches:false}`
- `Vary: Origin`, `Vary: Accept-Encoding`, `Vary: *`
- requests with `Authorization`: a **negative** test that for a shared cache `proxy-revalidate` alone and `max-age` alone do **not** permit storage, while `must-revalidate`, `public`, or `s-maxage` do
- requests with `Cache-Control: no-cache`
- shared + `Set-Cookie` + not `public`/`immutable` ⇒ `Storable()==true` **and** `Stale()==true`; adding `public` (or `immutable`) restores freshness
- `206 Partial Content` ⇒ **not** storable (understood-status gate)
- `302`/`303`/`307` ⇒ storable only with explicit freshness

`only-if-cached` is intentionally **omitted** from parity tests: upstream `evaluateRequest` does not implement it and this module never synthesizes a `504`. It is documented as a non-goal.

### Differential Tests

Upstream has **no JSON fixtures** (all test inputs are inline JS literals), and the Go serialized format is deliberately non-interoperable with JS `toObject()`. Therefore a differential fixture is an **input record authored for this port**, not a shared serialized policy blob.

Each fixture record contains:

- **Input**: request (`method`, `url`, lowercased `headers`); response (`status`, `headers`); options (`{shared, cacheHeuristic, immutableMinTimeToLive, ignoreCargoCult}`); `responseTime`; `now`. To keep parity with upstream's simplified age, fixtures set **`requestTime == responseTime`** (the `response_delay` term is covered by Go-native tests instead).
- **Expected**: `storable`, `timeToLive` (milliseconds), `satisfiesWithoutRevalidation`, `revalidationHeaders`, `responseHeaders`.

A small committed Node shim under `tools/jsref/` drives the upstream package: for each record it monkey-patches the instance clock (`cache.now = () => now`), constructs `new CachePolicy(req, res, options)`, and emits the five outputs as JSON. The Go test diffs its outputs against the shim's. Normalize units (ttl in ms, header names lowercased). A fixture is explicitly **not** a serialized policy; Go's `Marshal`/`Unmarshal` format is out of scope for cross-runtime parity. The harness lives under `tools/` + `testdata/differential/` and need not run in normal unit tests, but the committed fixture set is part of the acceptance gate (see below).

### Fuzz Tests

Fuzz:

- `Cache-Control` parser
- HTTP date parsing wrappers
- `Vary` matching
- policy JSON unmarshal

Fuzz tests must ensure malformed input never panics.

## Acceptance Criteria

- The external module builds with `go test ./...`.
- The public API is documented with examples.
- **All cases ported from the 8 upstream test files** (`misctest`, `okhttptest`, `requesttest`, `responsetest`, `revalidatetest`, `satisfytest`, `updatetest`, `varytest`) pass, or are listed in a documented intentional-deviation table.
- **The committed differential fixture set produces zero diffs** between the Node reference (`tools/jsref/`) and the Go port for `storable`, `timeToLive`, `satisfiesWithoutRevalidation`, `revalidationHeaders`, and `responseHeaders`.
- The module has no runtime dependency on JavaScript, Node.js, Rust, cgo, or network access. (The Node shim is a dev-only differential tool, not a runtime dependency.)
- `Policy` JSON can be persisted and later restored to make identical `Storable`/`SatisfiesWithoutRevalidation`/`RevalidationHeaders`/freshness decisions for a fixed `now`.
- Callers can use the module without importing internal packages.

## Documentation Requirements

- README with quick-start examples for shared-cache and private-cache usage.
- API docs for all exported types and functions.
- Porting notes documenting source version (4.2.0) and intentional deviations (see below).
- Security notes for shared-cache use, especially `Authorization`, `Set-Cookie`, `private`, and `Vary`.
- Upgrade notes describing how to compare against future upstream package versions.

## Engineering Practices (SDLC)

The module must follow mainstream Go SDLC practices. Everything below is reproducible locally and in CI through a single `Makefile`, with no step that only exists in a CI config.

### Go Version And Module Policy

- The minimum Go version is declared in the `go` directive of `go.mod` and must be high enough for native fuzzing (`go test -fuzz`, Go ≥ 1.18). The project supports the two most recent stable minor Go releases and tests against both in CI.
- The module is a public GitHub repository with path `github.com/REASY/http-cache-semantics-go`. It is fetched through the public Go module proxy and checksum database (`proxy.golang.org`, `sum.golang.org`) — no `GOPRIVATE`, special proxy, or git auth is required by consumers. The repository must be importable with a plain `go get github.com/REASY/http-cache-semantics-go`.
- The module is dependency-light by design: zero required non-test runtime dependencies is the target. CI fails if a new runtime dependency is introduced without an explicit decision recorded in this spec. The Node differential shim lives under `tools/jsref/` and is **not** a Go dependency of the module.

### Tooling Files

The repository uses Makefile-first tooling (also reflected in [Module Structure](#module-structure)):

- `Makefile` — the single entry point for every developer/CI task.
- `CHANGELOG.md` — Keep a Changelog format.
- Pinned tool versions in the Makefile — pins `golangci-lint` and `govulncheck` so local and CI runs match. A real API-compat tool is added once a release baseline exists.
- Future CI/config files such as `.github/workflows/ci.yml`, `.golangci.yml`, `.editorconfig`, and Dependabot config may be added later; when added, they should call Makefile targets rather than duplicating command logic.

### Makefile Targets

All developer and CI workflows are exposed as Makefile targets. `make help` lists them; `make ci` reproduces the full pipeline locally.

| Target | Purpose |
|---|---|
| `make help` | List available targets (default goal). |
| `make fmt` | Format Go files with `gofmt -s`. |
| `make fmt-check` | Fail if any file is not formatted (CI gate). |
| `make lint` | Run `golangci-lint` with the pinned config. |
| `make vet` | Run `go vet ./...`. |
| `make build` | `go build ./...`. |
| `make test` | `go test -race ./...`. |
| `make cover` | Coverage report; fail below the configured threshold. |
| `make fuzz` | Run fuzz targets for a bounded duration. |
| `make bench` | Run benchmarks with `-benchmem`; supports `BENCH`, `BENCH_COUNT`, `BENCH_TIME`, `BENCH_PKG`, `CPU_PROFILE`, and `MEM_PROFILE`. Profile options also print `go tool pprof -top` summaries. |
| `make tidy` | `go mod tidy` then `go mod verify`; fail if `go.mod`/`go.sum` change. |
| `make vuln` | `govulncheck ./...`. |
| `make apidiff` | Placeholder until there is a release baseline; before release it must become a real public API compatibility check. |
| `make diff` | Run the differential harness (`tools/jsref/` ↔ Go) against committed fixtures. |
| `make ci` | Aggregate: `fmt-check lint vet build test cover vuln diff`. |

### Linting And Formatting

- Formatting is enforced, not just available: `make fmt-check` fails CI on any unformatted file.
- `golangci-lint` runs with a pinned version from the Makefile. If a `.golangci.yml` is added later, the enabled linter set should stay focused on correctness and maintainability for HTTP cache semantics; security-sensitive additions such as `gosec` can be added when they are configured without noisy false positives.

### Testing And Coverage

- `go test -race` is the default test invocation (NFR-3 concurrency-safety must be race-clean).
- A coverage threshold is enforced in CI (target ≥ 90% on the semantic core). The threshold is checked by `make cover`.
- Tests are table-driven where practical (Go idiom), and the public API ships **runnable `Example` tests** (`func ExampleXxx`) so the documented examples render on `pkg.go.dev` and are verified by `go test`.
- Native fuzz targets (see [Fuzz Tests](#fuzz-tests)) run for a bounded duration in CI; the corpus lives under `testdata/fuzz/`.
- Benchmarks cover freshness/reuse hot paths (`TimeToLive`, `Evaluate`) and policy construction paths (`NewPolicyWithTimes`) so cache-hit and store/miss costs are both visible. Allocation behavior must stay consistent with NFR-2.

### Static Analysis And Supply-Chain Security

- `make ci` runs `go vet`, `golangci-lint`, and `govulncheck`; when hosted CI is added, it should call `make ci` on every merge request.
- `go.sum` is committed; `make tidy` (`go mod tidy` + `go mod verify`) must produce no diff in CI.
- Tool versions are pinned in the Makefile so scans are reproducible.

### Semantic Versioning And Releases

- The module follows **Semantic Versioning 2.0.0**. Releases are git tags `vMAJOR.MINOR.PATCH`.
- Go module major-version rules apply: `v2` and above require the `/vN` path suffix on the module path and import paths.
- During the initial port the module stays in the `v0.y.z` pre-release range so the API can settle. **`v1.0.0` marks the start of the API-stability promise** backing NFR-6; after `v1.0.0`, any breaking public-API change requires a major-version bump.
- Before `v1.0.0`, `make apidiff` is a placeholder because there is no release baseline. Starting with the first stable release, it must run a real compatibility check (for example `gorelease`/`apidiff`) before tagging to detect unintended breaking changes; a breaking diff blocks a non-major release.
- Each release updates `CHANGELOG.md` and records which upstream `http-cache-semantics` version parity was validated against (currently 4.2.0). Tags are annotated (signed where the workflow supports it).

### CI Pipeline

- Local CI is `make ci`. A future `.github/workflows/ci.yml` should run `make ci` on every pull request and on pushes to the default branch, across the supported Go-version matrix (`actions/setup-go` with the module cache enabled). The workflow should only call Makefile targets so it is identical to local runs.
- Once hosted CI exists, the default branch should be protected: merges are blocked on required-check failures (format, lint, vet, build, race tests, coverage threshold, vuln scan, differential diff).
- A separate scheduled workflow may run the full fuzz suite for longer, and `govulncheck` on a cron so newly disclosed advisories surface even without code changes.
- A tag-triggered release workflow can run `make ci` + real `make apidiff`, publish the GitHub Release with `CHANGELOG.md` notes, and best-effort warm `proxy.golang.org`/`pkg.go.dev` for the new version.
- As a public OSS repo, the project should eventually enable Dependabot for GitHub Actions and Go modules, and may publish coverage to a public badge service. A CodeQL workflow is optional and complementary to `gosec`.

### Local Developer Workflow

- `make` (or `make help`) is the discovery entry point; `make ci` reproduces the pipeline before pushing.
- An optional pre-commit hook may run `make fmt lint` to catch issues early; it must not be required for a build to succeed.

## Porting Notes And Intentional Deviations

- **Source**: `http-cache-semantics` 4.2.0, `github.com/kornelski/http-cache-semantics`. `LICENSE` reproduces the verbatim BSD-2-Clause text, including `Copyright 2016-2018 Kornel Lesiński`, the two-clause condition list, and the AS-IS disclaimer. `NOTICE` attributes the port to `kornelski/http-cache-semantics` v4.2.0.
- **Full RFC §4.2.3 age (deviation)**: this port computes current age via the full corrected-initial-age algorithm using `requestTime` and `responseTime`. Upstream uses the simplified `Age_header + (now − responseTime)`. The two agree when `requestTime == responseTime`, which the differential harness enforces so upstream Age fixtures still pass.
- **No `trustServerDate` knob**: upstream has no such option and never trusts the server `Date` for `max-age`. (It *does* read the server `Date` inside the freshness-lifetime calc for `Expires`/`Last-Modified` lifetimes — it just exposes no toggle.) If clock-skew handling is ever wanted, add it later as an explicitly-labeled non-parity field outside `schema_version=1`, defaulting to upstream behavior.
- **`Private` instead of `shared`**: the option is inverted so the Go zero value is a (safe) shared cache, matching upstream's `shared=true` default.
- **Own serialization schema**: not interoperable with JS/Rust `toObject()` (see [Open Decision 1](#open-decisions)).
- **No `Surrogate-Control`** (see [Open Decision 2](#open-decisions)).
- **`must-revalidate` forces revalidation unconditionally** (even while fresh), preserving upstream 4.2.0 behavior rather than the RFC-strict "only when stale" reading.

## Implementation Phases

### Phase 1: Module Scaffold And API

- Create external Go module.
- Add `LICENSE` (verbatim BSD-2-Clause + copyright) and `NOTICE` attribution.
- Define public API, `Options`/`DefaultOptions`, and the two status-code constant sets.
- Add empty policy implementation returning conservative results.
- Add initial test fixture structure (`testdata/differential/`) and the `tools/jsref/` Node shim skeleton.

### Phase 2: Header And Directive Parsing

- Port `Cache-Control` parser (quoted values, repeated directives, invalid delta-seconds ⇒ 0, bare-directive registration for quoted forms).
- Implement date, age, and hop-by-hop helpers.
- Add parser and header tests.

### Phase 3: Storeability And Freshness

- Implement `NewPolicy`/`NewPolicyWithTimes`, `StoreDecision`, `Storable`, `Age` (full §4.2.3), `TimeToLive`, and `Stale`.
- Implement the two-gate storability logic and the freshness short-circuits (including shared + `Set-Cookie`).
- Port storeability and freshness tests (`responsetest.js`, `okhttptest.js`).

### Phase 4: Reuse And Vary

- Implement `Evaluate` and the `SatisfiesWithoutRevalidation` wrapper.
- Implement `ResponseHeaders`.
- Implement `Vary` matching and `Vary: *`.
- Port reuse tests (`satisfytest.js`, `requesttest.js`, `varytest.js`).

### Phase 5: Revalidation

- Implement `RevalidationHeaders`.
- Implement `AfterResponse` with the `Modified`/`Matches` split, the three return shapes, and the `stale-if-error` early return.
- Port revalidation tests (`revalidatetest.js`, `updatetest.js`).

### Phase 6: Serialization

- Implement stable JSON marshal/unmarshal with deterministic header ordering.
- Add schema versioning and the reinitialize guard on `UnmarshalJSON`.
- Add forward-compatibility tests for unknown versions and the negative `fromObject({})` port.

### Phase 7: Differential Harness

- Author the differential fixture set and the `tools/jsref/` Node shim.
- Wire the zero-diff acceptance gate.

## Open Decisions

These are resolved for the initial version but recorded for future revisiting:

1. **JS `toObject()` interop** — **Resolved: no interop.** Keep the fresh Go schema; add a JS-compatibility import/export adapter only if a real polyglot consumer appears.
2. **`Surrogate-Control`** — **Resolved: dropped from FR9.** Upstream never reads it and RFC 9111 does not define it. If CDN Surrogate-Control support is genuinely wanted, add it as an explicit non-parity extension with defined precedence vs `Cache-Control` and dedicated tests.
3. **Age algorithm** — **Resolved: full RFC §4.2.3** (deviation from upstream; differential harness pins `requestTime == responseTime`).
4. **`Options` zero-value safety** — **Resolved: invert to `Private bool`** so the zero value is a safe shared cache; provide `DefaultOptions()`.

## Risks

- **Semantic drift from upstream**: Mitigate with the committed differential fixture set and the zero-diff acceptance gate.
- **Incorrect shared-cache behavior**: Mitigate with explicit tests for `Authorization` (including the negative storage cases), `private`, `s-maxage`, `Set-Cookie` freshness, and `proxy-revalidate`.
- **Header canonicalization mismatches**: Mitigate with tests using varied header casing and repeated header lines.
- **Unsafe persistence by callers**: Mitigate with conservative defaults and documentation that `Storable=false` means callers must not persist response or associated request metadata for reuse. Note that `StoreSkipReason` is for observability only and must not be repurposed as a persistence-safety signal beyond the `Storable` boolean.
- **Overly broad API**: Mitigate by keeping parsing helpers internal until a real caller needs them.
- **Age-algorithm deviation**: Mitigate by pinning `requestTime == responseTime` in the differential harness and covering the `response_delay` term only in Go-native tests.

## References

- `http-cache-semantics` npm package: https://www.npmjs.com/package/http-cache-semantics
- Source repository: https://github.com/kornelski/http-cache-semantics
- Rust port reference: https://github.com/kornelski/rusty-http-cache-semantics
- RFC 9111: https://www.rfc-editor.org/rfc/rfc9111
- RFC 5861: https://www.rfc-editor.org/rfc/rfc5861
- Semantic Versioning 2.0.0: https://semver.org/
- Go Modules — major version suffixes: https://go.dev/ref/mod#major-version-suffixes
- Effective Go: https://go.dev/doc/effective_go
- Keep a Changelog: https://keepachangelog.com/

## Revision History

| Date | Author | Changes |
|------|--------|---------|
| 2026-06-19 | Codex | Initial draft |
| 2026-06-19 | Claude (review) | Applied grounded/adversarial review: removed `TrustServerDate`; replaced `CacheableStatusCodes` map with two fixed status-code sets; fixed `RevalidationResult` (`Modified`/`Matches`, stale-if-error); trimmed `StoreSkipReason`; added `NewPolicyWithTimes`/`Evaluate`/`DefaultOptions`/`FromJSON`; inverted `Shared`→`Private`; specified Set-Cookie/proxy-revalidate/Vary/age (full §4.2.3) semantics; named the 8 upstream test files and the Node differential shim; added measurable acceptance gates; dropped `Surrogate-Control` and `only-if-cached`. |
| 2026-06-19 | Claude | Added Engineering Practices (SDLC) section: Makefile-driven workflow, pinned linting/formatting (incl. `gosec`), `-race` tests + coverage threshold, supply-chain scanning (`govulncheck`, `go mod verify`), Semantic Versioning 2.0.0 + Go major-suffix policy + `apidiff` gate, CI on `make ci`. Added tooling files to the module tree and SemVer/Go-modules/Effective-Go/Keep-a-Changelog references. |
| 2026-06-19 | Claude | Corrected hosting: public GitHub repo `github.com/REASY/http-cache-semantics-go` (was private GitLab). Updated module path, swapped GitLab CI → GitHub Actions (`.github/workflows/ci.yml`), reversed `GOPRIVATE` guidance to public proxy/checksum-DB usage, and added public-OSS CI conventions (Dependabot, release workflow, scheduled fuzz/vuln). |
| 2026-06-19 | Codex | Synced the design to the implemented Go port: non-nil `*Policy` receiver contract, derived policy state, current Makefile benchmark/profile options, policy-construction benchmarks, placeholder `apidiff`, and the current repository layout/tooling state. |
