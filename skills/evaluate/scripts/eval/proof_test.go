package main

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestProofSeal(t *testing.T) {
	a, b := strings.Repeat("a", 64), strings.Repeat("b", 64)
	s, _, trial := ledgerFixture(t, nil, nil)
	for _, tc := range []struct {
		pair artifactPair
		want string
	}{
		{artifactPair{a, b, "", b}, "hold"},
		{artifactPair{a, b, b, b}, "reject"},
		{artifactPair{a, b, b, a}, "reject"},
		{artifactPair{a, strings.ToUpper(a), "", ""}, "reject"},
		{artifactPair{a, b, strings.ToUpper(a), b}, "verified"},
	} {
		result, err := tc.pair.verify()
		if err != nil || result.Status != tc.want {
			t.Fatalf("verify: %v %v", result, err)
		}
		body, _ := json.Marshal(map[string]any{"id": trial.ID, "benchmark": trial.Benchmark, "plan_hash": trial.PlanHash, "artifacts": tc.pair})
		out, err := commands["seal-artifacts"](s, body)
		if tc.want != "verified" {
			if err == nil || out != nil {
				t.Fatalf("invalid seal exposed output %v", out)
			}
			continue
		}
		if err != nil {
			t.Fatal(err)
		}
		k := out.(map[string]any)["binding"].(binding)
		if k.Baseline != a || k.Candidate != b {
			t.Fatal("seal did not bind canonical digests")
		}
		trial.Baseline, trial.Candidate = k.Baseline, k.Candidate
		if _, err := judge(s, trial); err != nil {
			t.Fatal(err)
		}
		trial.Candidate = "swapped"
		if _, err := judge(s, trial); err == nil {
			t.Fatal("substitution accepted")
		}
	}
	for _, raw := range []string{`{"baseline":"x"}`, `{"baseline":null}`, `{"baseline":"","baseline":""}`, `{"path":"/unused"}`} {
		if _, err := commands["artifacts"](s, []byte(raw)); err == nil {
			t.Fatal("bad input accepted")
		}
	}
}

func TestProofOutcome(t *testing.T) {
	for _, tc := range []struct{ obs, want string }{
		{`{}`, "hold"},
		{`{"paid":{"run":"other","value":"yes"}}`, "hold"},
		{`{"paid":{"run":"job","value":"no"}}`, "reject"},
		{`{"paid":{"run":"job","value":"yes"},"jobs":{"run":"job","value":"1"}}`, "verified"},
		{`{"unknown":{"run":"job","value":"1"}}`, "invalid"},
		{`{"paid":{"run":"job","value":"yes","value":"no"}}`, "invalid"},
	} {
		raw := `{"run":"job","expected":{"paid":"yes","jobs":"1"},"observed":` + tc.obs + `}`
		r, err := checkOutcome([]byte(raw))
		if tc.want == "invalid" && err != nil {
			continue
		}
		if err != nil || r.Status != tc.want {
			t.Fatalf("%s got %v %v", tc.obs, r, err)
		}
	}
}
