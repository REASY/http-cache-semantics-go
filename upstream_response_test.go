package cachepolicy

import (
	"net/http"
	"strings"
	"testing"
	"time"
)

func TestUpstreamResponseFreshnessCases(t *testing.T) {
	tests := []struct {
		name      string
		status    int
		headers   http.Header
		options   Options
		wantTTL   time.Duration
		wantStale bool
	}{
		{
			name:      "simple miss",
			headers:   nil,
			wantTTL:   0,
			wantStale: true,
		},
		{
			name:    "simple hit",
			headers: http.Header{"Cache-Control": {"public, max-age=999999"}},
			wantTTL: 999999 * time.Second,
		},
		{
			name:    "weird syntax",
			headers: http.Header{"Cache-Control": {",,,,max-age =  456      ,"}},
			wantTTL: 456 * time.Second,
		},
		{
			name:    "quoted syntax",
			headers: http.Header{"Cache-Control": {`  max-age = "678"      `}},
			wantTTL: 678 * time.Second,
		},
		{
			name: "IIS private plus public in private cache",
			headers: http.Header{
				"Cache-Control": {"private, public, max-age=259200"},
			},
			options: func() Options {
				opts := DefaultOptions()
				opts.Private = true
				return opts
			}(),
			wantTTL: 259200 * time.Second,
		},
		{
			name: "cache with expires",
			headers: http.Header{
				"Date":    {testBaseTime.Format(http.TimeFormat)},
				"Expires": {testBaseTime.Add(2 * time.Second).Format(http.TimeFormat)},
			},
			wantTTL: 2 * time.Second,
		},
		{
			name: "cache with expires relative to date",
			headers: http.Header{
				"Date":    {testBaseTime.Add(-3 * time.Second).Format(http.TimeFormat)},
				"Expires": {testBaseTime.Format(http.TimeFormat)},
			},
			wantTTL: 3 * time.Second,
		},
		{
			name: "no-store",
			headers: http.Header{
				"Cache-Control": {"no-store, public, max-age=1"},
			},
			wantTTL:   0,
			wantStale: true,
		},
		{
			name: "miss max-age=0",
			headers: http.Header{
				"Cache-Control": {"public, max-age=0"},
			},
			wantTTL:   0,
			wantStale: true,
		},
		{
			name:   "uncacheable 503",
			status: 503,
			headers: http.Header{
				"Cache-Control": {"public, max-age=1000"},
			},
			wantTTL:   0,
			wantStale: true,
		},
		{
			name:    "cacheable 301",
			status:  301,
			headers: http.Header{"Last-Modified": {testBaseTime.Add(-1000 * time.Second).Format(http.TimeFormat)}},
			wantTTL: 100 * time.Second,
		},
		{
			name:      "uncacheable 303",
			status:    303,
			headers:   http.Header{"Last-Modified": {testBaseTime.Add(-1000 * time.Second).Format(http.TimeFormat)}},
			wantTTL:   0,
			wantStale: true,
		},
		{
			name:    "cacheable 303",
			status:  303,
			headers: http.Header{"Cache-Control": {"max-age=1000"}},
			wantTTL: 1000 * time.Second,
		},
		{
			name:      "uncacheable 412",
			status:    412,
			headers:   http.Header{"Cache-Control": {"public, max-age=1000"}},
			wantTTL:   0,
			wantStale: true,
		},
		{
			name: "expired expires cached with max-age",
			headers: http.Header{
				"Cache-Control": {"public, max-age=9999"},
				"Expires":       {"Sat, 07 May 2016 15:35:18 GMT"},
			},
			wantTTL: 9999 * time.Second,
		},
		{
			name: "max-age wins over future expires",
			headers: http.Header{
				"Cache-Control": {"public, max-age=333"},
				"Expires":       {testBaseTime.Add(time.Hour).Format(http.TimeFormat)},
			},
			wantTTL: 333 * time.Second,
		},
	}

	req := newRequest(t, http.MethodGet, "https://example.com/data", nil)
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			status := tt.status
			if status == 0 {
				status = 200
			}
			opts := tt.options
			if opts == (Options{}) {
				opts = DefaultOptions()
			}
			p := newTestPolicy(t, req, newResponse(status, tt.headers), opts)
			if got := p.freshnessLifetime(); got != tt.wantTTL {
				t.Fatalf("freshnessLifetime() = %s, want %s", got, tt.wantTTL)
			}
			if tt.wantStale && !p.Stale(testBaseTime) {
				got := p.Stale(testBaseTime)
				t.Fatalf("Stale() = %v, want %v", got, tt.wantStale)
			}
		})
	}
}

func TestUpstreamResponseCargoCultAndPragmaCases(t *testing.T) {
	req := newRequest(t, http.MethodGet, "https://example.com/data", nil)

	t.Run("pre-check tolerated", func(t *testing.T) {
		cc := "pre-check=0, post-check=0, no-store, no-cache, max-age=100"
		p := newTestPolicy(t, req, newResponse(200, http.Header{"Cache-Control": {cc}}), DefaultOptions())
		if !p.Stale(testBaseTime) || p.Storable() {
			t.Fatalf("pre-check without ignoreCargoCult should be stale and not storable")
		}
		if got := p.ResponseHeaders(testBaseTime).Get("Cache-Control"); got != cc {
			t.Fatalf("Cache-Control = %q, want original %q", got, cc)
		}
	})

	t.Run("pre-check poison", func(t *testing.T) {
		opts := DefaultOptions()
		opts.IgnoreCargoCult = true
		origCC := "pre-check=0, post-check=0, no-cache, no-store, max-age=100, custom, foo=bar"
		p := newTestPolicy(t, req, newResponse(200, http.Header{
			"Cache-Control": {origCC},
			"Pragma":        {"no-cache"},
		}), opts)
		if p.Stale(testBaseTime) || !p.Storable() {
			t.Fatalf("ignoreCargoCult policy should be fresh and storable")
		}
		cc := p.ResponseHeaders(testBaseTime).Get("Cache-Control")
		for _, forbidden := range []string{"pre-check", "post-check", "no-store", "no-cache"} {
			if strings.Contains(cc, forbidden) {
				t.Fatalf("cleaned Cache-Control %q still contains %q", cc, forbidden)
			}
		}
		for _, required := range []string{"max-age=100", "custom", "foo=bar"} {
			if !strings.Contains(cc, required) {
				t.Fatalf("cleaned Cache-Control %q missing %q", cc, required)
			}
		}
		if got := p.ResponseHeaders(testBaseTime).Get("Pragma"); got != "" {
			t.Fatalf("Pragma = %q, want removed", got)
		}
	})

	t.Run("response pragma no-cache without cache-control", func(t *testing.T) {
		p := newTestPolicy(t, req, newResponse(200, http.Header{
			"Pragma":        {"no-cache"},
			"Last-Modified": {testBaseTime.Add(-1000 * time.Second).Format(http.TimeFormat)},
		}), DefaultOptions())
		if !p.Stale(testBaseTime) {
			t.Fatalf("Pragma:no-cache response without Cache-Control should be stale")
		}
	})

	t.Run("blank cache-control ignores pragma no-cache", func(t *testing.T) {
		p := newTestPolicy(t, req, newResponse(200, http.Header{
			"Cache-Control": {""},
			"Pragma":        {"no-cache"},
			"Last-Modified": {testBaseTime.Add(-1000 * time.Second).Format(http.TimeFormat)},
		}), DefaultOptions())
		if p.Stale(testBaseTime) {
			t.Fatalf("blank Cache-Control should prevent response Pragma from forcing stale")
		}
	})
}
