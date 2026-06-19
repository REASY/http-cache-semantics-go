package cachepolicy

import (
	"net/http"
	"testing"
	"time"
)

func FuzzParseCacheControl(f *testing.F) {
	for _, seed := range []string{
		"max-age=60",
		`private="Set-Cookie, X-Trace", max-age=bad`,
		`stale-if-error=30, stale-while-revalidate=10`,
	} {
		f.Add(seed)
	}

	f.Fuzz(func(_ *testing.T, value string) {
		cc := parseCacheControl([]string{value})
		_, _ = cc.delta("max-age")
		_ = cc.has("no-cache")
		_ = cc.value("private")
	})
}

func FuzzVaryMatching(f *testing.F) {
	f.Add("accept-encoding", "gzip", "gzip")
	f.Add("accept-encoding", "gzip", "br")
	f.Add("*", "gzip", "gzip")

	f.Fuzz(func(t *testing.T, vary, storedValue, newValue string) {
		req := newRequest(t, http.MethodGet, "https://example.com/data", http.Header{"Accept-Encoding": {storedValue}})
		resp := newResponse(200, http.Header{
			"Cache-Control": {"max-age=60"},
			"Vary":          {vary},
		})
		p := newTestPolicy(t, req, resp, DefaultOptions())
		nextReq := newRequest(t, http.MethodGet, "https://example.com/data", http.Header{"Accept-Encoding": {newValue}})
		_ = p.Evaluate(nextReq, testBaseTime)
	})
}

func FuzzPolicyUnmarshalJSON(f *testing.F) {
	req := newRequest(f, http.MethodGet, "https://example.com/data", nil)
	resp := newResponse(200, http.Header{"Cache-Control": {"max-age=60"}})
	p := newTestPolicy(f, req, resp, DefaultOptions())
	data, err := p.MarshalJSON()
	if err != nil {
		f.Fatalf("MarshalJSON: %v", err)
	}
	f.Add(string(data))
	f.Add(`{"schema_version":99}`)
	f.Add(`not-json`)

	f.Fuzz(func(_ *testing.T, input string) {
		_, _ = FromJSON([]byte(input))
	})
}

func FuzzHTTPDateParsingThroughPolicy(f *testing.F) {
	f.Add("Fri, 19 Jun 2026 12:00:00 GMT", "10")
	f.Add("0", "bad")
	f.Add("not-a-date", "999999999")

	f.Fuzz(func(t *testing.T, date, age string) {
		req := newRequest(t, http.MethodGet, "https://example.com/data", nil)
		resp := newResponse(200, http.Header{
			"Cache-Control": {"max-age=60"},
			"Date":          {date},
			"Age":           {age},
		})
		p := newTestPolicy(t, req, resp, DefaultOptions())
		_ = p.Age(testBaseTime.Add(time.Second))
		_ = p.TimeToLive(testBaseTime.Add(time.Second))
	})
}
