package cachepolicy

import (
	"net/http"
	"testing"
	"time"
)

func TestUpstreamSatisfyCases(t *testing.T) {
	tests := []struct {
		name          string
		storedMethod  string
		storedURL     string
		storedHost    string
		response      http.Header
		options       Options
		newMethod     string
		newURL        string
		newHost       string
		newHeader     http.Header
		wantSatisfied bool
	}{
		{
			name:          "when URLs match",
			storedURL:     "https://example.com/",
			response:      http.Header{"Cache-Control": {"max-age=2"}},
			newURL:        "https://example.com/",
			wantSatisfied: true,
		},
		{
			name:          "not when URLs mismatch",
			storedURL:     "https://example.com/foo",
			response:      http.Header{"Cache-Control": {"max-age=2"}},
			newURL:        "https://example.com/foo?bar",
			wantSatisfied: false,
		},
		{
			name:          "when methods match",
			storedMethod:  http.MethodGet,
			storedURL:     "https://example.com/",
			response:      http.Header{"Cache-Control": {"max-age=2"}},
			newMethod:     http.MethodGet,
			newURL:        "https://example.com/",
			wantSatisfied: true,
		},
		{
			name:          "not when hosts mismatch",
			storedURL:     "https://example.com/",
			storedHost:    "foo",
			response:      http.Header{"Cache-Control": {"max-age=2"}},
			newURL:        "https://example.com/",
			newHost:       "foofoo",
			wantSatisfied: false,
		},
		{
			name:          "when methods match HEAD",
			storedMethod:  http.MethodHead,
			storedURL:     "https://example.com/",
			response:      http.Header{"Cache-Control": {"max-age=2"}},
			newMethod:     http.MethodHead,
			newURL:        "https://example.com/",
			wantSatisfied: true,
		},
		{
			name:          "not when methods mismatch",
			storedMethod:  http.MethodPost,
			storedURL:     "https://example.com/",
			response:      http.Header{"Cache-Control": {"max-age=2"}},
			newMethod:     http.MethodGet,
			newURL:        "https://example.com/",
			wantSatisfied: false,
		},
		{
			name:          "not when methods mismatch HEAD",
			storedMethod:  http.MethodHead,
			storedURL:     "https://example.com/",
			response:      http.Header{"Cache-Control": {"max-age=2"}},
			newMethod:     http.MethodGet,
			newURL:        "https://example.com/",
			wantSatisfied: false,
		},
		{
			name:          "fresh proxy-revalidate satisfies in shared cache per RFC 9111 5.2.2.8",
			storedURL:     "https://example.com/",
			response:      http.Header{"Cache-Control": {"max-age=2, proxy-revalidate"}},
			newURL:        "https://example.com/",
			wantSatisfied: true,
		},
		{
			name:      "when not a proxy revalidating",
			storedURL: "https://example.com/",
			response:  http.Header{"Cache-Control": {"max-age=2, proxy-revalidate"}},
			options: func() Options {
				opts := DefaultOptions()
				opts.Private = true
				return opts
			}(),
			newURL:        "https://example.com/",
			wantSatisfied: true,
		},
		{
			name:          "not when no-cache requesting",
			storedURL:     "https://example.com/",
			response:      http.Header{"Cache-Control": {"max-age=2"}},
			newURL:        "https://example.com/",
			newHeader:     http.Header{"Cache-Control": {"no-cache"}},
			wantSatisfied: false,
		},
		{
			name:          "not when pragma no-cache requesting",
			storedURL:     "https://example.com/",
			response:      http.Header{"Cache-Control": {"max-age=2"}},
			newURL:        "https://example.com/",
			newHeader:     http.Header{"Pragma": {"no-cache"}},
			wantSatisfied: false,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			method := tt.storedMethod
			if method == "" {
				method = http.MethodGet
			}
			req := newRequest(t, method, tt.storedURL, http.Header{})
			if tt.storedHost != "" {
				req.Header.Set("Host", tt.storedHost)
			}
			opts := tt.options
			if opts == (Options{}) {
				opts = DefaultOptions()
			}
			p := newTestPolicy(t, req, newResponse(200, tt.response), opts)

			newMethod := tt.newMethod
			if newMethod == "" {
				newMethod = http.MethodGet
			}
			nextReq := newRequest(t, newMethod, tt.newURL, tt.newHeader)
			if nextReq.Header == nil {
				nextReq.Header = http.Header{}
			}
			if tt.newHost != "" {
				nextReq.Header.Set("Host", tt.newHost)
			}
			if got := p.SatisfiesWithoutRevalidation(nextReq, testBaseTime); got != tt.wantSatisfied {
				t.Fatalf("SatisfiesWithoutRevalidation() = %v, want %v", got, tt.wantSatisfied)
			}
		})
	}
}

func TestUpstreamSatisfyWhenExpiresIsPresent(t *testing.T) {
	req := newRequest(t, http.MethodGet, "https://example.com/redirect", nil)
	resp := newResponse(302, http.Header{"Expires": {testBaseTime.Add(2 * time.Second).Format(http.TimeFormat)}})
	p := newTestPolicy(t, req, resp, DefaultOptions())
	if !p.SatisfiesWithoutRevalidation(req, testBaseTime) {
		t.Fatalf("302 with future Expires should satisfy without revalidation")
	}
}
