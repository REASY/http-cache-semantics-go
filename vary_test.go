package cachepolicy

import (
	"net/http"
	"testing"
)

func TestUpstreamVaryCases(t *testing.T) {
	tests := []struct {
		name          string
		storedHeader  http.Header
		vary          string
		newHeader     http.Header
		wantSatisfied bool
	}{
		{
			name:          "Basic",
			storedHeader:  http.Header{"Weather": {"nice"}},
			vary:          "weather",
			newHeader:     http.Header{"Weather": {"nice"}},
			wantSatisfied: true,
		},
		{
			name:          "Basic mismatch",
			storedHeader:  http.Header{"Weather": {"nice"}},
			vary:          "weather",
			newHeader:     http.Header{"Weather": {"bad"}},
			wantSatisfied: false,
		},
		{
			name:          "* doesn't match",
			storedHeader:  http.Header{"Weather": {"ok"}},
			vary:          "*",
			newHeader:     http.Header{"Weather": {"ok"}},
			wantSatisfied: false,
		},
		{
			name:          "Values are case-sensitive hit",
			storedHeader:  http.Header{"Weather": {"BAD"}},
			vary:          "Weather",
			newHeader:     http.Header{"Weather": {"BAD"}},
			wantSatisfied: true,
		},
		{
			name:          "Values are case-sensitive miss",
			storedHeader:  http.Header{"Weather": {"BAD"}},
			vary:          "Weather",
			newHeader:     http.Header{"Weather": {"bad"}},
			wantSatisfied: false,
		},
		{
			name:          "Irrelevant headers ignored",
			storedHeader:  http.Header{"Weather": {"nice"}},
			vary:          "moon-phase",
			newHeader:     http.Header{"Weather": {"bad"}},
			wantSatisfied: true,
		},
		{
			name:          "Absent varied header matches absence",
			storedHeader:  http.Header{"Weather": {"nice"}},
			vary:          "moon-phase, weather",
			newHeader:     http.Header{"Weather": {"nice"}},
			wantSatisfied: true,
		},
		{
			name:          "Absence differs from empty value",
			storedHeader:  http.Header{"Weather": {"nice"}},
			vary:          "moon-phase, weather",
			newHeader:     http.Header{"Weather": {"nice"}, "Moon-Phase": {""}},
			wantSatisfied: false,
		},
		{
			name:          "All values must match",
			storedHeader:  http.Header{"Sun": {"shining"}, "Weather": {"nice"}},
			vary:          "weather, sun",
			newHeader:     http.Header{"Sun": {"shining"}, "Weather": {"nice"}},
			wantSatisfied: true,
		},
		{
			name:          "Whitespace is OK",
			storedHeader:  http.Header{"Sun": {"shining"}, "Weather": {"nice"}},
			vary:          "    weather       ,     sun     ",
			newHeader:     http.Header{"Sun": {"shining"}, "Weather": {"nice"}},
			wantSatisfied: true,
		},
		{
			name:          "Order is irrelevant",
			storedHeader:  http.Header{"Sun": {"shining"}, "Weather": {"nice"}},
			vary:          "sun, weather",
			newHeader:     http.Header{"Weather": {"nice"}, "Sun": {"shining"}},
			wantSatisfied: true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			req := newRequest(t, http.MethodGet, "https://example.com/data", tt.storedHeader)
			resp := newResponse(200, http.Header{
				"Cache-Control": {"max-age=5"},
				"Vary":          {tt.vary},
			})
			p := newTestPolicy(t, req, resp, DefaultOptions())
			nextReq := newRequest(t, http.MethodGet, "https://example.com/data", tt.newHeader)
			if got := p.SatisfiesWithoutRevalidation(nextReq, testBaseTime); got != tt.wantSatisfied {
				t.Fatalf("SatisfiesWithoutRevalidation() = %v, want %v", got, tt.wantSatisfied)
			}
		})
	}
}

func TestUpstreamVaryStarIsStale(t *testing.T) {
	req := newRequest(t, http.MethodGet, "https://example.com/data", http.Header{"Weather": {"ok"}})
	varyStar := newTestPolicy(t, req, newResponse(200, http.Header{
		"Cache-Control": {"public, max-age=99"},
		"Vary":          {"*"},
	}), DefaultOptions())
	if !varyStar.Stale(testBaseTime) {
		t.Fatalf("Vary:* response should be immediately stale")
	}

	varyHeader := newTestPolicy(t, req, newResponse(200, http.Header{
		"Cache-Control": {"public, max-age=99"},
		"Vary":          {"weather"},
	}), DefaultOptions())
	if varyHeader.Stale(testBaseTime) {
		t.Fatalf("regular Vary response should retain freshness")
	}
}
