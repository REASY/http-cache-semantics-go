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

## Intentional Deviations

- Full RFC 9111 current-age calculation can make old `Date` values affect freshness. Upstream's simplified age algorithm ignores that clock-skew path.
- Go JSON serialization is versioned and intentionally not compatible with upstream `toObject()`/`fromObject()`.
- `Options.ImmutableMinTimeToLive == 0` uses the Go default through `DefaultOptions()`/normalization. Upstream allows zero to disable the immutable floor.
