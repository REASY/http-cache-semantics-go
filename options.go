package cachepolicy

import "time"

// Options configures cache policy construction.
type Options struct {
	// Private selects private-cache semantics. The zero value is a shared cache.
	Private bool

	// CacheHeuristic is the fraction of (Date - Last-Modified) used for
	// heuristic freshness. A zero value uses the upstream default, 0.1.
	CacheHeuristic float64

	// ImmutableMinTimeToLive is the minimum freshness lifetime for immutable
	// responses. Nil uses the upstream default, 24 hours. A non-nil zero value
	// disables the immutable floor, matching upstream's explicit
	// immutableMinTimeToLive: 0 option.
	ImmutableMinTimeToLive *time.Duration

	// IgnoreCargoCult drops cargo-cult no-cache request headers.
	IgnoreCargoCult bool
}

// DefaultOptions returns upstream-equivalent defaults for a shared cache.
func DefaultOptions() Options {
	immutableMinTimeToLive := 24 * time.Hour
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
