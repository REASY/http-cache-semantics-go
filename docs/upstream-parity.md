# Upstream Parity Status

Behavioral reference: `http-cache-semantics` 4.2.0.

## Ported Go Coverage

- `varytest.js`: all named cases ported in `vary_test.go`.
- `satisfytest.js`: all named cases ported in `upstream_satisfy_test.go`.
- `requesttest.js`: request method, authorization, private/shared, and no-store cases covered by `policy_test.go` and `upstream_okhttp_test.go`.
- `revalidatetest.js`: validator generation, validator merging, weak-validator filtering, warning filtering, and 113 warning covered by `revalidation_test.go` and `upstream_revalidation_update_test.go`.
- `updatetest.js`: matching validators, missing/different validators, excluded body headers, and stale-if-error nil/error response covered by `revalidation_test.go` and `upstream_revalidation_update_test.go`.
- `responsetest.js`: freshness precedence, Cache-Control parsing quirks, cargo-cult cleanup, pragma behavior, status handling, cookie/private behavior, warning filtering, and hop-by-hop stripping covered by existing response tests and `upstream_response_test.go`.
- `okhttptest.js`: status-code storability table, stale extension TTL, stale-while-revalidate evaluation, and request `max-stale` behavior covered by `upstream_okhttp_test.go`.
- `misctest.js`: invalid restore/missing input paths are covered by `policy_test.go`; the GitHub small clock-skew case is intentionally not ported as a passing parity test because this Go port uses full RFC 9111 current-age calculation.

## Intentional Deviations (RFC 9111 / RFC 8246 Compliance)

- Full RFC 9111 section 4.2.3 current-age calculation and RFC 9111 section 1.2.2 `delta-seconds` overflow clamping (`2^31` seconds).
- `ResponseHeaders` preserves the origin `Date` header (synthesizing it only when missing), strips `Proxy-Authentication-Info` (RFC 9111 section 3.1), and does not generate the obsoleted RFC 7234 `Warning: 113` header (RFC 9111 section 5.5).
- `must-revalidate`, shared `proxy-revalidate`, and shared `s-maxage` permit fresh reuse and prohibit stale reuse (`max-stale`, `stale-while-revalidate`, `stale-if-error`) per RFC 9111 sections 4.2.4 and 5.2.2.
- Invalid or multiple `Expires` headers (including `0` and `-1`) are treated as already expired (`0` freshness) and never fall back to heuristic freshness (RFC 9111 section 5.3).
- `FreshnessRemaining` exposes pure freshness lifetime separate from stale extension windows and is used for request `min-fresh` (RFC 9111 section 5.2.1.3).
- Unsafe request methods (e.g. `POST`) never satisfy from cache in `Evaluate` (RFC 9111 section 4).
- `must-understand` overrides response `no-store` for understood status codes (RFC 9111 section 5.2.2.3); `451` is heuristically cacheable (RFC 9110 section 15.5.31).
- Request `Pragma: no-cache` is ignored when `Cache-Control` is present (RFC 9111 section 5.4); `Vary` matching normalizes OWS (RFC 9111 section 4.1).
- Revalidation checks `Range` (not `Accept-Ranges`) for weak-validator restrictions, uses strong comparison for strong `304` ETags (RFC 9111 section 4.3.4), resets stale stored `Age` on `304` without `Age`, excludes hop-by-hop `304` headers (RFC 9111 section 3.2), and limits `stale-if-error` to `500/502/503/504` (RFC 5861 section 4).
- `DefaultOptions().ImmutableMinTimeToLive` defaults to `0` per RFC 8246 section 2 (`immutable` does not extend `max-age`).
- Go JSON serialization is versioned and intentionally not compatible with upstream `toObject()`/`fromObject()`.
