package cachepolicy

import "net/http"

// StoreDecision describes whether a response can be stored and, if not, why.
type StoreDecision struct {
	Storable bool
	Reason   StoreSkipReason
}

// StoreSkipReason is a coarse non-store reason for observability.
type StoreSkipReason string

const (
	StoreSkipNone                StoreSkipReason = ""
	StoreSkipMethod              StoreSkipReason = "method"
	StoreSkipStatus              StoreSkipReason = "status"
	StoreSkipRequestNoStore      StoreSkipReason = "request-no-store"
	StoreSkipResponseNoStore     StoreSkipReason = "response-no-store"
	StoreSkipPrivate             StoreSkipReason = "private"
	StoreSkipAuthorization       StoreSkipReason = "authorization"
	StoreSkipNoExplicitFreshness StoreSkipReason = "no-explicit-freshness"
)

// EvaluateResult describes how a stored response may be used for a request.
type EvaluateResult struct {
	UseStored    bool
	Asynchronous bool
	Revalidate   bool
}

// RevalidationResult describes a policy update after a validation response.
type RevalidationResult struct {
	Modified bool
	Matches  bool
	Policy   *Policy
	Headers  http.Header
}

var understoodStatuses = map[int]bool{
	200: true,
	203: true,
	204: true,
	300: true,
	301: true,
	302: true,
	303: true,
	307: true,
	308: true,
	404: true,
	405: true,
	410: true,
	414: true,
	451: true,
	501: true,
}

var statusCodeCacheableByDefault = map[int]bool{
	200: true,
	203: true,
	204: true,
	206: true,
	300: true,
	301: true,
	308: true,
	404: true,
	405: true,
	410: true,
	414: true,
	451: true,
	501: true,
}
