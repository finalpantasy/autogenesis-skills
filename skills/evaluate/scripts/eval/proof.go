package main

import (
	"encoding/json"
	"errors"
	"slices"
	"strings"
)

func init() {
	register("artifacts", func(_ *Store, b []byte) (any, error) {
		var pair artifactPair
		if err := decode(b, &pair); err != nil {
			return nil, err
		}
		return pair.verify()
	})
	register("seal-artifacts", sealArtifacts)
	register("outcome", func(_ *Store, b []byte) (any, error) { return checkOutcome(b) })
	register("queue", func(_ *Store, b []byte) (any, error) { return handleQueue(b) })
	register("failures", func(_ *Store, b []byte) (any, error) { return handleFailures(b) })
}

type artifactPair struct {
	Baseline          string `json:"baseline"`
	Candidate         string `json:"candidate"`
	ObservedBaseline  string `json:"observed_baseline"`
	ObservedCandidate string `json:"observed_candidate"`
}

type proofResult struct {
	Status  string   `json:"status"`
	Reasons []string `json:"reasons"`
}

// A failed requirement takes precedence over missing evidence. These results
// describe the supplied receipts only. They cannot authorize a release.
func (r *proofResult) note(status, reason string) {
	if r.Status != "reject" {
		r.Status = status
	}
	r.Reasons = append(r.Reasons, reason)
}

func (p artifactPair) verify() (proofResult, error) {
	result := proofResult{"verified", []string{}}
	values := []string{p.Baseline, p.Candidate, p.ObservedBaseline, p.ObservedCandidate}
	for i, v := range values {
		if v == "" {
			result.note("hold", "missing "+[]string{"baseline", "candidate", "observed_baseline", "observed_candidate"}[i])
			continue
		}
		values[i] = strings.ToLower(v)
		if len(v) != 64 || !isDigest(values[i]) {
			return proofResult{}, errors.New("expected SHA-256 in hex")
		}
	}
	if values[0] != "" && values[0] == values[1] {
		result.note("reject", "same pinned artifact")
	}
	if values[2] != "" && values[2] == values[3] {
		result.note("reject", "same observed artifact")
	}
	for i, side := range []string{"baseline", "candidate"} {
		if values[i] != "" && values[i+2] != "" && values[i] != values[i+2] {
			result.note("reject", side+" digest changed")
		}
	}
	return result, nil
}

func sealArtifacts(s *Store, b []byte) (any, error) {
	var request struct {
		ID        string       `json:"id"`
		Benchmark string       `json:"benchmark"`
		PlanHash  string       `json:"plan_hash"`
		Artifacts artifactPair `json:"artifacts"`
	}
	if err := decode(b, &request); err != nil {
		return nil, err
	}
	result, err := request.Artifacts.verify()
	if err != nil {
		return nil, err
	}
	if result.Status != "verified" {
		return nil, errors.New(result.Status + ": " + strings.Join(result.Reasons, ", "))
	}
	k := binding{request.ID, request.Benchmark, request.PlanHash, strings.ToLower(request.Artifacts.Baseline), strings.ToLower(request.Artifacts.Candidate)}
	raw, err := json.Marshal(k)
	if err != nil {
		return nil, err
	}
	return sealTrial(s, raw)
}

type observedValue struct {
	Run   string `json:"run"`
	Value string `json:"value"`
}

func checkOutcome(raw []byte) (proofResult, error) {
	var r struct {
		Run      string                   `json:"run"`
		Expected map[string]string        `json:"expected"`
		Observed map[string]observedValue `json:"observed"`
	}
	if err := decode(raw, &r); err != nil {
		return proofResult{}, err
	}
	if !validID(r.Run) || len(r.Expected) == 0 || len(r.Expected) > 64 {
		return proofResult{}, errors.New("need a run ID and 1 to 64 named expectations")
	}
	for k := range r.Observed {
		if _, ok := r.Expected[k]; !ok {
			return proofResult{}, errors.New("unplanned observation")
		}
	}
	keys := []string{}
	for k, v := range r.Expected {
		if !validID(k) || strings.TrimSpace(v) == "" {
			return proofResult{}, errors.New("invalid expectation")
		}
		keys = append(keys, k)
	}
	slices.Sort(keys)
	result := proofResult{"verified", []string{}}
	for _, k := range keys {
		v := r.Observed[k]
		switch {
		case v.Run == "" || strings.TrimSpace(v.Value) == "":
			result.note("hold", "missing "+k)
		case !validID(v.Run):
			return proofResult{}, errors.New("invalid observation run ID")
		case v.Run != r.Run:
			result.note("hold", "wrong run for "+k)
		case v.Value != r.Expected[k]:
			result.note("reject", "mismatch for "+k)
		}
	}
	return result, nil
}
