//go:build differential

package cachepolicy

import (
	"bytes"
	"encoding/json"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"sort"
	"strings"
	"testing"
	"time"
)

type differentialFixture struct {
	Name         string                  `json:"name"`
	Request      differentialMessage     `json:"request"`
	Response     differentialMessage     `json:"response"`
	NewRequest   differentialMessage     `json:"new_request"`
	Options      differentialOptions     `json:"options"`
	RequestTime  time.Time               `json:"request_time"`
	ResponseTime time.Time               `json:"response_time"`
	Now          time.Time               `json:"now"`
	Expected     differentialExpectation `json:"expected"`
}

type differentialMessage struct {
	Method  string            `json:"method,omitempty"`
	URL     string            `json:"url,omitempty"`
	Status  int               `json:"status,omitempty"`
	Headers map[string]string `json:"headers"`
}

type differentialOptions struct {
	Shared                 bool    `json:"shared"`
	CacheHeuristic         float64 `json:"cacheHeuristic"`
	ImmutableMinTimeToLive int64   `json:"immutableMinTimeToLive"`
	IgnoreCargoCult        bool    `json:"ignoreCargoCult"`
}

type differentialExpectation struct {
	Storable                     bool              `json:"storable"`
	TimeToLive                   int64             `json:"timeToLive"`
	SatisfiesWithoutRevalidation bool              `json:"satisfiesWithoutRevalidation"`
	RevalidationHeaders          map[string]string `json:"revalidationHeaders"`
	ResponseHeaders              map[string]string `json:"responseHeaders"`
}

func TestDifferentialFixtures(t *testing.T) {
	fixtures := loadDifferentialFixtures(t)
	jsExpected := runJSReference(t)
	if len(jsExpected) != len(fixtures) {
		t.Fatalf("JS reference returned %d fixtures, want %d", len(jsExpected), len(fixtures))
	}

	for i, fixture := range fixtures {
		t.Run(fixture.Name, func(t *testing.T) {
			if !reflect.DeepEqual(jsExpected[i], fixture.Expected) {
				t.Fatalf("committed expectation differs from JS reference\ncommitted: %#v\njs:        %#v", fixture.Expected, jsExpected[i])
			}

			actual := evaluateDifferentialFixture(t, fixture)
			expected := applyRFC9111Deviations(fixture, fixture.Expected)
			if !reflect.DeepEqual(actual, expected) {
				t.Fatalf("Go output differs from expected\nactual:   %#v\nexpected: %#v", actual, expected)
			}
		})
	}
}

func loadDifferentialFixtures(t *testing.T) []differentialFixture {
	t.Helper()

	data, err := os.ReadFile(filepath.Join("testdata", "differential", "fixtures.json"))
	if err != nil {
		t.Fatalf("read fixtures: %v", err)
	}
	var fixtures []differentialFixture
	if err := json.Unmarshal(data, &fixtures); err != nil {
		t.Fatalf("decode fixtures: %v", err)
	}
	if len(fixtures) == 0 {
		t.Fatalf("no differential fixtures found")
	}
	return fixtures
}

func runJSReference(t *testing.T) []differentialExpectation {
	t.Helper()

	cmd := exec.Command("node", filepath.Join("tools", "jsref", "index.js"), filepath.Join("testdata", "differential", "fixtures.json"))
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	out, err := cmd.Output()
	if err != nil {
		t.Fatalf("run JS reference: %v\n%s", err, stderr.String())
	}
	var expected []differentialExpectation
	if err := json.Unmarshal(out, &expected); err != nil {
		t.Fatalf("decode JS reference output: %v\n%s", err, out)
	}
	return expected
}

func evaluateDifferentialFixture(t *testing.T, fixture differentialFixture) differentialExpectation {
	t.Helper()

	req := fixture.Request.httpRequest(t)
	resp := fixture.Response.httpResponse()
	policy, err := NewPolicyWithTimes(req, resp, fixture.RequestTime, fixture.ResponseTime, fixture.Options.goOptions())
	if err != nil {
		t.Fatalf("NewPolicyWithTimes: %v", err)
	}

	nextReq := fixture.NewRequest.httpRequest(t)
	return differentialExpectation{
		Storable:                     policy.Storable(),
		TimeToLive:                   int64(policy.TimeToLive(fixture.Now) / time.Millisecond),
		SatisfiesWithoutRevalidation: policy.SatisfiesWithoutRevalidation(nextReq, fixture.Now),
		RevalidationHeaders:          lowerSingleHeader(policy.RevalidationHeaders(nextReq)),
		ResponseHeaders:              lowerSingleHeader(policy.ResponseHeaders(fixture.Now)),
	}
}

func (m differentialMessage) httpRequest(t *testing.T) *http.Request {
	t.Helper()

	method := m.Method
	if method == "" {
		method = http.MethodGet
	}
	req, err := http.NewRequest(method, m.URL, nil)
	if err != nil {
		t.Fatalf("new request: %v", err)
	}
	req.Header = mapToHeader(m.Headers)
	return req
}

func (m differentialMessage) httpResponse() *http.Response {
	return &http.Response{
		StatusCode: m.Status,
		Header:     mapToHeader(m.Headers),
	}
}

func (o differentialOptions) goOptions() Options {
	immutableMinTimeToLive := time.Duration(o.ImmutableMinTimeToLive) * time.Millisecond
	return Options{
		Private:                !o.Shared,
		CacheHeuristic:         o.CacheHeuristic,
		ImmutableMinTimeToLive: &immutableMinTimeToLive,
		IgnoreCargoCult:        o.IgnoreCargoCult,
	}
}

func mapToHeader(values map[string]string) http.Header {
	headers := http.Header{}
	for key, value := range values {
		headers.Set(key, value)
	}
	return headers
}

func lowerSingleHeader(headers http.Header) map[string]string {
	result := make(map[string]string, len(headers))
	for key, values := range headers {
		sort.Strings(values)
		result[strings.ToLower(key)] = strings.Join(values, ", ")
	}
	return result
}

// applyRFC9111Deviations adjusts the JS http-cache-semantics v4.2.0 reference
// expectation for documented RFC 9111 compliance improvements:
//   - RFC 9111 §4 / RFC 9110 §6.6.1: preserve origin Date instead of overwriting with now.
//   - RFC 9111 §4: unsafe methods (e.g. POST) must write through instead of satisfying from cache.
func applyRFC9111Deviations(fixture differentialFixture, jsExpected differentialExpectation) differentialExpectation {
	adjusted := jsExpected
	if adjusted.ResponseHeaders != nil {
		headers := make(map[string]string, len(adjusted.ResponseHeaders))
		for k, v := range adjusted.ResponseHeaders {
			headers[k] = v
		}
		if originDate, ok := fixture.Response.Headers["date"]; ok && originDate != "" {
			headers["date"] = originDate
		}
		adjusted.ResponseHeaders = headers
	}
	method := fixture.NewRequest.Method
	if method == "" {
		method = http.MethodGet
	}
	if method != http.MethodGet && method != http.MethodHead {
		adjusted.SatisfiesWithoutRevalidation = false
	}
	return adjusted
}
