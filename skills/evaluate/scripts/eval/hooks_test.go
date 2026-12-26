package main

import (
	"strings"
	"testing"
)

func TestHandlePolicyStoresCanonicalVersionedPolicyAndReturnsPin(t *testing.T) {
	s := &Store{Root: t.TempDir()}
	raw := []byte(`{"id":"release_gate","version":1,"no_local_loss":["latency","quality"],"min_hidden_samples":3,"required_checks":["privacy","safety"]}`)
	got, err := handlePolicy(s, raw)
	if err != nil {
		t.Fatal(err)
	}
	ref, ok := got.(PolicyRef)
	if !ok {
		t.Fatalf("handlePolicy returned %T, want PolicyRef", got)
	}
	if ref.ID != "release_gate" || !isDigest(ref.Hash) {
		t.Fatalf("unexpected policy pin: %#v", ref)
	}

	var stored hookPolicy
	if err := s.Get("policies", ref.ID, &stored); err != nil {
		t.Fatal(err)
	}
	want := hookPolicy{
		ID:               "release_gate",
		Version:          hookPolicyVersion,
		NoLocalLoss:      []string{"latency", "quality"},
		MinHiddenSamples: 3,
		RequiredChecks:   []string{"privacy", "safety"},
	}
	if digest(stored) != digest(want) {
		t.Fatalf("stored policy = %#v, want %#v", stored, want)
	}
	if digest(stored) != ref.Hash {
		t.Fatalf("pin hash %q does not match stored policy", ref.Hash)
	}
}

func TestHandlePolicyRejectsInvalidOrEmptyPolicy(t *testing.T) {
	cases := []struct {
		name string
		body string
		want string
	}{
		{name: "unsupported version", body: `{"id":"gate","version":2,"min_hidden_samples":1}`, want: "unsupported policy version"},
		{name: "negative hidden sample count", body: `{"id":"gate","version":1,"min_hidden_samples":-1}`, want: "must be nonnegative"},
		{name: "empty policy", body: `{"id":"gate","version":1}`, want: "at least one"},
		{name: "duplicate metric", body: `{"id":"gate","version":1,"no_local_loss":["quality","quality"]}`, want: "duplicate name"},
		{name: "invalid metric id", body: `{"id":"gate","version":1,"no_local_loss":["Quality"]}`, want: "must be a valid ID"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, err := handlePolicy(&Store{Root: t.TempDir()}, []byte(tc.body))
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("handlePolicy error = %v, want substring %q", err, tc.want)
			}
		})
	}
}

func TestApplyPolicyHoldsForInsufficientHiddenSample(t *testing.T) {
	s := &Store{Root: t.TempDir()}
	ref := storeTestPolicy(t, s, hookPolicy{
		ID:               "sample_gate",
		Version:          hookPolicyVersion,
		MinHiddenSamples: 3,
	})
	b := Benchmark{Hidden: []string{"case-1", "case-2"}}
	trial := Trial{Policy: &ref}
	d := Decision{Verdict: "accept", Findings: []Finding{{Metric: "quality", Passed: true}}}

	got, err := applyPolicy(s, b, trial, d)
	if err != nil {
		t.Fatal(err)
	}
	if got.Verdict != "hold" {
		t.Fatalf("verdict = %q, want hold", got.Verdict)
	}
	if len(got.Reasons) != 1 || !strings.Contains(got.Reasons[0], "at least 3 hidden samples") {
		t.Fatalf("reasons = %#v", got.Reasons)
	}
	if d.Verdict != "accept" || len(d.Reasons) != 0 {
		t.Fatalf("input decision was mutated: %#v", d)
	}
}

func TestApplyPolicyPreservesAcceptWhenEveryRequirementPasses(t *testing.T) {
	s := &Store{Root: t.TempDir()}
	ref := storeTestPolicy(t, s, hookPolicy{
		ID:               "passing_gate",
		Version:          hookPolicyVersion,
		NoLocalLoss:      []string{"quality"},
		MinHiddenSamples: 1,
		RequiredChecks:   []string{"safety"},
	})
	b := Benchmark{
		Plan:   Plan{Metrics: []Metric{{Name: "quality"}}, Checks: []string{"safety"}},
		Hidden: []string{"case-1"},
	}
	trial := Trial{Policy: &ref, Checks: map[string]bool{"safety": true}}
	d := Decision{Verdict: "accept", Findings: []Finding{{Metric: "quality", Passed: true}}}

	got, err := applyPolicy(s, b, trial, d)
	if err != nil {
		t.Fatal(err)
	}
	if got.Verdict != "accept" || len(got.Reasons) != 0 {
		t.Fatalf("passing policy changed decision: %#v", got)
	}
}

func TestApplyPolicyRejectsLocalLossAndFailedExactCheck(t *testing.T) {
	s := &Store{Root: t.TempDir()}
	ref := storeTestPolicy(t, s, hookPolicy{
		ID:             "loss_gate",
		Version:        hookPolicyVersion,
		NoLocalLoss:    []string{"quality"},
		RequiredChecks: []string{"safety"},
	})
	b := Benchmark{Plan: Plan{
		Metrics: []Metric{{Name: "quality"}},
		Checks:  []string{"safety"},
	}}
	trial := Trial{Policy: &ref, Checks: map[string]bool{"safety": false}}
	d := Decision{Verdict: "accept", Findings: []Finding{{Metric: "quality", Losses: []string{"segment-b"}}}}

	got, err := applyPolicy(s, b, trial, d)
	if err != nil {
		t.Fatal(err)
	}
	if got.Verdict != "reject" {
		t.Fatalf("verdict = %q, want reject", got.Verdict)
	}
	if len(got.Reasons) != 2 {
		t.Fatalf("reasons = %#v, want loss and failed-check reasons", got.Reasons)
	}
}

func TestApplyPolicyRequiresExactDeclaredCheckAndFinding(t *testing.T) {
	s := &Store{Root: t.TempDir()}
	ref := storeTestPolicy(t, s, hookPolicy{
		ID:             "evidence_gate",
		Version:        hookPolicyVersion,
		NoLocalLoss:    []string{"quality"},
		RequiredChecks: []string{"safety"},
	})
	b := Benchmark{Plan: Plan{
		Metrics: []Metric{{Name: "quality"}},
		Checks:  []string{"safety"},
	}}
	trial := Trial{Policy: &ref, Checks: map[string]bool{"Safety": true}}
	d := Decision{Verdict: "accept"}

	got, err := applyPolicy(s, b, trial, d)
	if err != nil {
		t.Fatal(err)
	}
	if got.Verdict != "hold" {
		t.Fatalf("verdict = %q, want hold", got.Verdict)
	}
	if len(got.Reasons) != 2 ||
		!strings.Contains(got.Reasons[0], "requires a finding for metric \"quality\"") ||
		!strings.Contains(got.Reasons[1], "requires exact check \"safety\" to be present") {
		t.Fatalf("reasons = %#v", got.Reasons)
	}
}

func TestApplyPolicyRechecksHashPinAndNeverLoosensVerdict(t *testing.T) {
	s := &Store{Root: t.TempDir()}
	ref := storeTestPolicy(t, s, hookPolicy{
		ID:               "pin_gate",
		Version:          hookPolicyVersion,
		MinHiddenSamples: 1,
	})
	b := Benchmark{Hidden: []string{"case-1"}}
	trial := Trial{Policy: &ref}

	ref.Hash = strings.Repeat("0", 64)
	if _, err := applyPolicy(s, b, trial, Decision{Verdict: "accept"}); err == nil || !strings.Contains(err.Error(), "hash pin") {
		t.Fatalf("applyPolicy error = %v, want hash pin error", err)
	}

	ref = storeTestPolicy(t, s, hookPolicy{
		ID:               "pin_gate_hold",
		Version:          hookPolicyVersion,
		MinHiddenSamples: 1,
	})
	trial.Policy = &ref
	got, err := applyPolicy(s, b, trial, Decision{Verdict: "reject"})
	if err != nil {
		t.Fatal(err)
	}
	if got.Verdict != "reject" {
		t.Fatalf("policy loosened reject verdict to %q", got.Verdict)
	}
}

func TestApplyPolicyIsIdempotent(t *testing.T) {
	s := &Store{Root: t.TempDir()}
	ref := storeTestPolicy(t, s, hookPolicy{
		ID:               "idempotent_gate",
		Version:          hookPolicyVersion,
		MinHiddenSamples: 2,
	})
	b := Benchmark{Hidden: []string{"case-1"}}
	trial := Trial{Policy: &ref}
	d := Decision{Verdict: "accept"}

	first, err := applyPolicy(s, b, trial, d)
	if err != nil {
		t.Fatal(err)
	}
	second, err := applyPolicy(s, b, trial, first)
	if err != nil {
		t.Fatal(err)
	}
	if second.Verdict != "hold" || len(second.Reasons) != 1 {
		t.Fatalf("reapplying policy duplicated or loosened decision: %#v", second)
	}
}

func storeTestPolicy(t *testing.T, s *Store, p hookPolicy) PolicyRef {
	t.Helper()
	if err := normalizeAndValidatePolicy(&p); err != nil {
		t.Fatal(err)
	}
	if err := s.Put("policies", p.ID, p); err != nil {
		t.Fatal(err)
	}
	return PolicyRef{ID: p.ID, Hash: digest(p)}
}
