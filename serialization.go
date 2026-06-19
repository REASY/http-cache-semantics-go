package cachepolicy

import (
	"encoding/json"
	"errors"
	"time"
)

const policySchemaVersion = 1

type policyJSON struct {
	SchemaVersion int            `json:"schema_version"`
	Options       Options        `json:"options"`
	Request       storedRequest  `json:"request"`
	Response      storedResponse `json:"response"`
	RequestTime   time.Time      `json:"request_time"`
	ResponseTime  time.Time      `json:"response_time"`
}

// MarshalJSON marshals the policy to the versioned Go schema.
func (p *Policy) MarshalJSON() ([]byte, error) {
	if p == nil || !p.initialized {
		return nil, errors.New("cachepolicy: cannot marshal uninitialized policy")
	}
	return json.Marshal(policyJSON{
		SchemaVersion: policySchemaVersion,
		Options:       p.opts,
		Request: storedRequest{
			Method:        p.req.Method,
			URL:           p.req.URL,
			Header:        cloneHeader(p.req.Header),
			Authorization: p.req.Authorization,
		},
		Response: storedResponse{
			StatusCode: p.resp.StatusCode,
			Header:     cloneHeader(p.resp.Header),
		},
		RequestTime:  p.requestTime,
		ResponseTime: p.responseTime,
	})
}

// UnmarshalJSON restores a policy from the versioned Go schema.
func (p *Policy) UnmarshalJSON(data []byte) error {
	if p == nil {
		return errors.New("cachepolicy: nil policy")
	}
	if p.initialized {
		return errors.New("cachepolicy: policy already initialized")
	}

	var decoded policyJSON
	if err := json.Unmarshal(data, &decoded); err != nil {
		return err
	}
	if decoded.SchemaVersion != policySchemaVersion {
		return errors.New("cachepolicy: unsupported policy schema version")
	}
	if decoded.Request.Method == "" || decoded.Request.URL == "" || decoded.Response.StatusCode == 0 {
		return errors.New("cachepolicy: invalid policy snapshot")
	}
	decoded.Options = normalizeOptions(decoded.Options)
	decoded.Request.Header = cloneHeader(decoded.Request.Header)
	decoded.Response.Header = cloneHeader(decoded.Response.Header)

	p.initialized = true
	p.opts = decoded.Options
	p.req = decoded.Request
	p.resp = decoded.Response
	p.requestTime = decoded.RequestTime
	p.responseTime = decoded.ResponseTime
	p.rebuildDerived()
	p.decision = p.computeStoreDecision()
	p.derived.freshness = p.computeFreshnessLifetime()
	return nil
}

// FromJSON restores a policy from the versioned Go schema.
func FromJSON(data []byte) (*Policy, error) {
	var p Policy
	if err := p.UnmarshalJSON(data); err != nil {
		return nil, err
	}
	return &p, nil
}
