package cachepolicy

import "testing"

func TestParseCacheControlHandlesQuotesRepeatsAndBadDeltaSeconds(t *testing.T) {
	cc := parseCacheControl([]string{`max-age=60, private="Set-Cookie, X-Trace"`, `MAX-AGE=120`, `stale-if-error=bogus`, `immutable`})

	if !cc.has("private") {
		t.Fatalf("quoted private directive was not registered")
	}
	if !cc.has("immutable") {
		t.Fatalf("bare immutable directive was not registered")
	}
	if got, ok := cc.delta("max-age"); !ok || got != 60 {
		t.Fatalf("first max-age delta = %d/%v, want 60/true", got, ok)
	}
	if got, ok := cc.delta("stale-if-error"); !ok || got != 0 {
		t.Fatalf("invalid stale-if-error delta = %d/%v, want 0/true", got, ok)
	}
	if got := cc.value("private"); got != "Set-Cookie, X-Trace" {
		t.Fatalf("private value = %q, want quoted field list", got)
	}
}
