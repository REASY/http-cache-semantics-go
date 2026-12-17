package cachepolicy

import "time"

// Options configures cache policy construction.
type Options struct {
	// Private selects private-cache semantics. The zero value is a shared cache.
	Private bool

	// CacheHeuristic is the fraction of (Date - Last-Modified) used for
	// heuristic freshness. A zero value uses the RFC 9111 section 4.2.2 typical
	// default, 0.1.
	CacheHeuristic float64

	// ImmutableMinTimeToLive is an optional minimum freshness lifetime floor for
	// responses carrying Cache-Control: immutable. Per RFC 8246 section 2,
	// immutable does not extend max-age, so nil and zero both disable the floor.
	// Callers wanting http-cache-semantics' 24h floor can set it explicitly.
	ImmutableMinTimeToLive *time.Duration

	// IgnoreCargoCult drops legacy Microsoft pre-check/post-check cargo-cult
	// response headers.
	IgnoreCargoCult bool
}

// DefaultOptions returns RFC 9111 / RFC 8246 compliant defaults for a shared cache.
func DefaultOptions() Options {
	immutableMinTimeToLive := time.Duration(0)
	return Options{
		CacheHeuristic:         0.1,
		ImmutableMinTimeToLive: &immutableMinTimeToLive,
	}
}

func normalizeOptions(opts Options) Options {
	defaults := DefaultOptions()
	if opts.CacheHeuristic == 0 {
		opts.CacheHeuristic = defaults.CacheHeuristic
	}
	if opts.ImmutableMinTimeToLive == nil {
		opts.ImmutableMinTimeToLive = defaults.ImmutableMinTimeToLive
	}
	return opts
}
