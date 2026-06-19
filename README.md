# http-cache-semantics-go

`http-cache-semantics-go` is a small Go package for deciding whether HTTP
responses may be stored, reused, revalidated, or refreshed. It provides policy
decisions only; it does not implement storage, eviction, persistence, transport
wrapping, or network revalidation.

The package name is `cachepolicy` and the module path is:

```go
github.com/REASY/http-cache-semantics-go
```

## Quick Start

Shared cache:

```go
policy, err := cachepolicy.NewPolicy(req, resp, cachepolicy.DefaultOptions())
if err != nil {
	return err
}
if !policy.Storable() {
	return nil
}

if policy.SatisfiesWithoutRevalidation(nextReq, time.Now()) {
	headers := policy.ResponseHeaders(time.Now())
	_ = headers
}
```

Private cache:

```go
opts := cachepolicy.DefaultOptions()
opts.Private = true

policy, err := cachepolicy.NewPolicy(req, resp, opts)
if err != nil {
	return err
}
_ = policy
```

Revalidation:

```go
headers := policy.RevalidationHeaders(req)
// Send a request with headers, then pass the received response back:
result, err := policy.AfterResponse(req, validationResp, time.Now())
if err != nil {
	return err
}
policy = result.Policy
```

## Security Notes

The zero-value cache mode is shared-cache behavior. Shared caches are stricter:
`Authorization`, `private`, `Set-Cookie`, `Vary`, `proxy-revalidate`, and
validator handling all affect whether stored bytes can be reused safely.

`StoreDecision().Reason` is for observability. Cache implementations should use
the `Storable()` boolean as the storage gate.

`Vary: *`, shared-cache `Set-Cookie` without `public` or `immutable`, and
shared-cache `proxy-revalidate` can make an entry immediately stale without
making it non-storable.

## Porting Notes

The behavioral reference is `http-cache-semantics` v4.2.0. Intentional Go-port
differences:

- The JSON format is a Go-specific versioned schema.
- Age uses the full RFC 9111 section 4.2.3 corrected-initial-age algorithm.
- Options use `Private bool` instead of upstream's `shared` field so the zero
  value is shared-cache safe.
- `Options.ImmutableMinTimeToLive == nil` means the upstream default 24h floor;
  set it to a non-nil zero `time.Duration` to match upstream's
  `immutableMinTimeToLive: 0` behavior and disable the floor.
- `Surrogate-Control` and `only-if-cached` synthesis are not implemented.

## Development

Run the local test suite:

```sh
make test
```

Run the default local checks available without optional external tools:

```sh
make build
make vet
make test
```

Run parity and hardening checks:

```sh
make diff
make fuzz
make bench
```
