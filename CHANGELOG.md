# Changelog

All notable changes to this project will be documented in this file.

The format is based on Keep a Changelog, and this project follows Semantic
Versioning.

## [0.2.0] - 2026-12-17

### Added

- `Policy.FreshnessRemaining(now)` returning pure RFC 9111 freshness lifetime
  excluding `stale-while-revalidate` and `stale-if-error` grace windows.
- Support for RFC 9111 section 5.2.2.3 `must-understand` and RFC 9110 section
  15.5.31 status code `451`.
- Comprehensive RFC 9111 compliance test suite (`rfc9111_test.go`).

### Fixed

- Treat invalid and multiple `Expires` headers (including `0` and `-1`) as
  already expired without falling back to heuristic freshness (RFC 9111 §5.3).
- Allow fresh reuse for `must-revalidate`, shared `proxy-revalidate`, and
  shared `s-maxage` while forbidding stale reuse once expired (RFC 9111 §4.2.4,
  §5.2.2).
- Preserve the origin `Date` header in `ResponseHeaders` (synthesizing only if
  missing), strip `Proxy-Authentication-Info` (RFC 9111 §3.1), and stop
  generating obsoleted RFC 7234 `Warning: 113` headers (RFC 9111 §5.5).
- Use `FreshnessRemaining` for request `min-fresh` evaluation (RFC 9111 §5.2.1.3).
- Clamp overflowing `delta-seconds` values to `2^31` and parse whitespace-padded
  and list-based `Age` headers safely (RFC 9111 §1.2.2, §5.1).
- Enforce unsafe method write-through in `Evaluate` (RFC 9111 §4), ignore
  request `Pragma: no-cache` when `Cache-Control` is present (RFC 9111 §5.4),
  normalize OWS in `Vary` matching (RFC 9111 §4.1), and fix private/public
  heuristic freshness rules (RFC 9111 §3, §4.2.2).
- Fix revalidation weak-validator checks to inspect `Range` instead of
  `Accept-Ranges`, enforce strong comparison for strong `304` ETags, reset stale
  stored `Age` on `304` without `Age`, exclude hop-by-hop headers from `304`
  merges, and limit `stale-if-error` to `500/502/503/504` (RFC 5861 §4).

### Changed

- `DefaultOptions().ImmutableMinTimeToLive` now defaults to `0` per RFC 8246
  section 2 (`immutable` does not extend `max-age`; non-zero floors remain
  opt-in via `Options.ImmutableMinTimeToLive`).

## [0.1.0] - 2026-06-24

### Added

- Initial Go module scaffold for `github.com/REASY/http-cache-semantics-go`.
- Public `cachepolicy` API centered on `Policy`.
- Shared/private cache storeability, freshness, reuse, revalidation, response
  header rewriting, and versioned JSON persistence.
