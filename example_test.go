package cachepolicy_test

import (
	"fmt"
	"net/http"
	"time"

	cachepolicy "github.com/REASY/http-cache-semantics-go"
)

func ExampleNewPolicy_sharedCache() {
	req, _ := http.NewRequest(http.MethodGet, "https://example.com/data", nil)
	resp := &http.Response{
		StatusCode: http.StatusOK,
		Header: http.Header{
			"Cache-Control": {"public, max-age=60"},
		},
	}

	policy, _ := cachepolicy.NewPolicyWithTimes(req, resp, time.Unix(0, 0), time.Unix(0, 0), cachepolicy.DefaultOptions())

	fmt.Println(policy.Storable())
	fmt.Println(policy.SatisfiesWithoutRevalidation(req, time.Unix(10, 0)))
	// Output:
	// true
	// true
}

func ExamplePolicy_RevalidationHeaders() {
	req, _ := http.NewRequest(http.MethodGet, "https://example.com/data", nil)
	resp := &http.Response{
		StatusCode: http.StatusOK,
		Header: http.Header{
			"Cache-Control": {"max-age=1"},
			"ETag":          {`"abc"`},
		},
	}

	policy, _ := cachepolicy.NewPolicyWithTimes(req, resp, time.Unix(0, 0), time.Unix(0, 0), cachepolicy.DefaultOptions())
	headers := policy.RevalidationHeaders(req)

	fmt.Println(headers.Get("If-None-Match"))
	// Output:
	// "abc"
}
