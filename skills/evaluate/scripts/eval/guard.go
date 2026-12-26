package main

import (
	"encoding/json"
	"errors"
)

func init() { register("guard-score", guardScore) }

// Retain the scorer's exact numbers. Evolve validates the score and enforces
// the required check names independently of this evidence envelope.
func guardScore(_ *Store, raw []byte) (any, error) {
	var req struct {
		Score     map[string]json.RawMessage `json:"score"`
		Artifacts *artifactPair              `json:"artifacts"`
		Outcome   json.RawMessage            `json:"outcome"`
	}
	if err := decode(raw, &req); err != nil {
		return nil, err
	}
	if len(req.Score) == 0 || (req.Artifacts == nil && req.Outcome == nil) {
		return nil, errors.New("need a score and artifacts or outcome")
	}
	if _, ok := req.Score["required_evidence"]; ok {
		return nil, errors.New("reserved required_evidence field")
	}
	var required []string
	checks := map[string]bool{}
	if original, ok := req.Score["checks"]; ok {
		if err := decode(original, &checks); err != nil {
			return nil, err
		}
	}
	for _, name := range []string{"artifact_identity", "run_outcome"} {
		if _, ok := checks[name]; ok {
			return nil, errors.New("reserved evidence check: " + name)
		}
	}
	add := func(name string, r proofResult, err error) error {
		if err != nil {
			return err
		}
		required = append(required, name)
		switch r.Status {
		case "verified":
			checks[name] = true
		case "reject":
			checks[name] = false
		case "hold": // The scorer holds missing required evidence.
		default:
			return errors.New("unknown evidence status")
		}
		return nil
	}
	if req.Artifacts != nil {
		r, err := req.Artifacts.verify()
		if err := add("artifact_identity", r, err); err != nil {
			return nil, err
		}
	}
	if req.Outcome != nil {
		r, err := checkOutcome(req.Outcome)
		if err := add("run_outcome", r, err); err != nil {
			return nil, err
		}
	}
	encoded, err := json.Marshal(checks)
	if err != nil {
		return nil, err
	}
	req.Score["checks"] = encoded
	req.Score["required_evidence"], err = json.Marshal(required)
	if err != nil {
		return nil, err
	}
	return req.Score, nil
}
