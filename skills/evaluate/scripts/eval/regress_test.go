package main

import (
	"strings"
	"testing"
)

func regressFixtureBenchmark() Benchmark {
	return Benchmark{
		Plan: Plan{
			ID:      "benchmark-one",
			Holdout: 2,
			Cases: []Case{
				{ID: "public-case", Prompt: "not used by regression scoring"},
				{ID: "hidden-a", Prompt: "private prompt a"},
				{ID: "hidden-b", Prompt: "private prompt b"},
			},
			Metrics: []Metric{
				{Name: "quality", Direction: "max", Mode: "decimal", MinGain: "1"},
				{Name: "latency", Direction: "min", Mode: "decimal", MaxLoss: "1"},
			},
			Checks: []string{"smoke"},
		},
		Hidden:  []string{"hidden-b", "hidden-a"},
		Created: "2026-12-26T12:00:00Z",
	}
}

func regressFixtureTrial() Trial {
	return Trial{
		ID:        "trial-one",
		Benchmark: "benchmark-one",
		Candidate: "candidate-v2",
		Baseline:  "baseline-v1",
		Evidence:  "evidence-one",
		Rows: []Row{
			{ID: "hidden-a", Values: map[string]Pair{
				"quality": {Before: "10", After: "12"},
				"latency": {Before: "20", After: "20.2"},
			}},
			{ID: "hidden-b", Values: map[string]Pair{
				"quality": {Before: "15", After: "17"},
				"latency": {Before: "25", After: "25.2"},
			}},
		},
		Checks:      map[string]bool{"smoke": true},
		Independent: true,
	}
}

func TestDecideAcceptsCompleteIndependentHiddenEvidence(t *testing.T) {
	benchmark := regressFixtureBenchmark()
	trial := regressFixtureTrial()

	decision, err := decide(benchmark, trial)
	if err != nil {
		t.Fatalf("decide returned error: %v", err)
	}
	if decision.Verdict != "accept" {
		t.Fatalf("verdict = %q, want accept; reasons: %v", decision.Verdict, decision.Reasons)
	}
	if len(decision.Findings) != len(benchmark.Plan.Metrics) {
		t.Fatalf("got %d findings, want %d", len(decision.Findings), len(benchmark.Plan.Metrics))
	}
	for _, finding := range decision.Findings {
		if !finding.Passed {
			t.Errorf("finding %q unexpectedly failed: %+v", finding.Metric, finding)
		}
	}
}

func TestDecideHoldsWhenEvidenceIsIncompleteOrIneligible(t *testing.T) {
	tests := []struct {
		name   string
		change func(*Trial)
	}{
		{name: "missing evidence reference", change: func(trial *Trial) { trial.Evidence = "" }},
		{name: "missing candidate identity", change: func(trial *Trial) { trial.Candidate = "" }},
		{name: "missing hidden row", change: func(trial *Trial) { trial.Rows = trial.Rows[:1] }},
		{name: "missing required check", change: func(trial *Trial) { delete(trial.Checks, "smoke") }},
		{name: "missing metric pair", change: func(trial *Trial) { delete(trial.Rows[0].Values, "quality") }},
		{name: "exposed evidence", change: func(trial *Trial) { trial.Exposed = true }},
		{name: "non-independent evaluation", change: func(trial *Trial) { trial.Independent = false }},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			trial := regressFixtureTrial()
			test.change(&trial)

			decision, err := decide(regressFixtureBenchmark(), trial)
			if err != nil {
				t.Fatalf("decide returned error: %v", err)
			}
			if decision.Verdict != "hold" {
				t.Fatalf("verdict = %q, want hold; reasons: %v", decision.Verdict, decision.Reasons)
			}
		})
	}
}

func TestDecideDisqualifiedTrialsHoldWithoutFindings(t *testing.T) {
	tests := []struct {
		name   string
		change func(*Trial)
	}{
		{name: "exposed", change: func(trial *Trial) { trial.Exposed = true }},
		{name: "not independent", change: func(trial *Trial) { trial.Independent = false }},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			trial := regressFixtureTrial()
			trial.Candidate = trial.Baseline
			trial.Checks["smoke"] = false
			trial.Rows[0].Values["quality"] = Pair{Before: "private-pair-before", After: "private-pair-after"}
			test.change(&trial)

			decision, err := decide(regressFixtureBenchmark(), trial)
			if err != nil {
				t.Fatalf("decide returned error: %v", err)
			}
			if decision.Verdict != "hold" {
				t.Fatalf("verdict = %q, want hold; reasons: %v", decision.Verdict, decision.Reasons)
			}
			if len(decision.Findings) != 0 {
				t.Fatalf("disqualified trial returned findings: %+v", decision.Findings)
			}
		})
	}
}

func TestDecideScoresCompleteGuardWhenPrimaryEvidenceIsMissing(t *testing.T) {
	tests := []struct {
		name       string
		guardAfter string
		verdict    string
		guardPass  bool
	}{
		{name: "passing guard", guardAfter: "20.2", verdict: "hold", guardPass: true},
		{name: "failing guard", guardAfter: "25", verdict: "reject", guardPass: false},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			benchmark := regressFixtureBenchmark()
			trial := regressFixtureTrial()
			delete(trial.Rows[0].Values, "quality")
			pair := trial.Rows[0].Values["latency"]
			pair.After = test.guardAfter
			trial.Rows[0].Values["latency"] = pair

			decision, err := decide(benchmark, trial)
			if err != nil {
				t.Fatalf("decide returned error: %v", err)
			}
			if decision.Verdict != test.verdict {
				t.Fatalf("verdict = %q, want %q; reasons: %v", decision.Verdict, test.verdict, decision.Reasons)
			}
			if len(decision.Findings) != 1 {
				t.Fatalf("got %d findings, want only the complete guard metric: %+v", len(decision.Findings), decision.Findings)
			}
			finding := decision.Findings[0]
			if finding.Metric != "latency" || finding.Passed != test.guardPass {
				t.Fatalf("unexpected guard finding: %+v", finding)
			}
		})
	}
}

func TestDecideReportsRedactedInvalidPairClasses(t *testing.T) {
	tests := []struct {
		name    string
		class   string
		change  func(*Benchmark, *Trial)
		private []string
	}{
		{
			name:  "decimal syntax",
			class: "decimal syntax",
			change: func(_ *Benchmark, trial *Trial) {
				trial.Rows[0].Values["quality"] = Pair{Before: "private-pair-before", After: "private-pair-after"}
			},
			private: []string{"hidden-a", "private-pair-before", "private-pair-after"},
		},
		{
			name:  "event ratio syntax",
			class: "event ratio syntax",
			change: func(benchmark *Benchmark, trial *Trial) {
				benchmark.Plan.Metrics[0].Mode = "points"
				trial.Rows[0].Values["quality"] = Pair{Before: "01/10", After: "2/10"}
			},
			private: []string{"hidden-a", "01/10"},
		},
		{
			name:  "event ratio range",
			class: "event ratio range",
			change: func(benchmark *Benchmark, trial *Trial) {
				benchmark.Plan.Metrics[0].Mode = "points"
				trial.Rows[0].Values["quality"] = Pair{Before: "11/10", After: "12/10"}
			},
			private: []string{"hidden-a", "11/10", "12/10"},
		},
		{
			name:  "event ratio denominator mismatch",
			class: "event ratio denominator mismatch",
			change: func(benchmark *Benchmark, trial *Trial) {
				benchmark.Plan.Metrics[0].Mode = "points"
				trial.Rows[0].Values["quality"] = Pair{Before: "10/20", After: "11/21"}
			},
			private: []string{"hidden-a", "10/20", "11/21"},
		},
		{
			name:  "nonpositive relative prior",
			class: "nonpositive relative prior",
			change: func(benchmark *Benchmark, trial *Trial) {
				benchmark.Plan.Metrics[0].Mode = "relative"
				trial.Rows[0].Values["quality"] = Pair{Before: "0/10", After: "1/10"}
				trial.Rows[1].Values["quality"] = Pair{Before: "0/10", After: "1/10"}
			},
			private: []string{"hidden-a", "0/10", "1/10"},
		},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			benchmark := regressFixtureBenchmark()
			trial := regressFixtureTrial()
			test.change(&benchmark, &trial)

			_, err := decide(benchmark, trial)
			if err == nil {
				t.Fatal("decide succeeded for invalid metric pair evidence")
			}
			if !strings.Contains(err.Error(), `invalid pair class "`+test.class+`"`) {
				t.Errorf("error does not report class %q: %v", test.class, err)
			}
			for _, private := range test.private {
				if strings.Contains(err.Error(), private) {
					t.Errorf("error exposed hidden pair data %q: %v", private, err)
				}
			}
		})
	}
}

func TestDecideRejectsFailedChecksThresholdsAndVersionReuse(t *testing.T) {
	tests := []struct {
		name   string
		change func(*Benchmark, *Trial)
	}{
		{
			name:   "failed required check",
			change: func(_ *Benchmark, trial *Trial) { trial.Checks["smoke"] = false },
		},
		{
			name:   "missing primary threshold",
			change: func(benchmark *Benchmark, _ *Trial) { benchmark.Plan.Metrics[0].MinGain = "" },
		},
		{
			name:   "missing guard threshold",
			change: func(benchmark *Benchmark, _ *Trial) { benchmark.Plan.Metrics[1].MaxLoss = "" },
		},
		{
			name: "guard regression",
			change: func(_ *Benchmark, trial *Trial) {
				trial.Rows[0].Values["latency"] = Pair{Before: "20", After: "25"}
			},
		},
		{
			name:   "same candidate and baseline",
			change: func(_ *Benchmark, trial *Trial) { trial.Baseline = trial.Candidate },
		},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			benchmark := regressFixtureBenchmark()
			trial := regressFixtureTrial()
			test.change(&benchmark, &trial)

			decision, err := decide(benchmark, trial)
			if err != nil {
				t.Fatalf("decide returned error: %v", err)
			}
			if decision.Verdict != "reject" {
				t.Fatalf("verdict = %q, want reject; reasons: %v", decision.Verdict, decision.Reasons)
			}
		})
	}
}

func TestDecideRejectsDuplicateOrUnexpectedIDsAndUnknownMembership(t *testing.T) {
	tests := []struct {
		name   string
		change func(*Benchmark, *Trial)
	}{
		{
			name:   "duplicate benchmark hidden ID",
			change: func(benchmark *Benchmark, _ *Trial) { benchmark.Hidden[1] = benchmark.Hidden[0] },
		},
		{
			name:   "duplicate row ID",
			change: func(_ *Benchmark, trial *Trial) { trial.Rows[1].ID = trial.Rows[0].ID },
		},
		{
			name: "row outside hidden set",
			change: func(_ *Benchmark, trial *Trial) {
				trial.Rows[0].ID = "public-case"
			},
		},
		{
			name: "unknown metric",
			change: func(_ *Benchmark, trial *Trial) {
				trial.Rows[0].Values["private-extra"] = Pair{Before: "1", After: "2"}
			},
		},
		{
			name:   "unknown check",
			change: func(_ *Benchmark, trial *Trial) { trial.Checks["private-extra"] = true },
		},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			benchmark := regressFixtureBenchmark()
			trial := regressFixtureTrial()
			test.change(&benchmark, &trial)

			_, err := decide(benchmark, trial)
			if err == nil {
				t.Fatal("decide succeeded for structurally invalid input")
			}
		})
	}
}

func TestDecideDoesNotExposeHiddenIDsInReasonsOrErrors(t *testing.T) {
	benchmark := regressFixtureBenchmark()
	trial := regressFixtureTrial()
	trial.Exposed = true
	decision, err := decide(benchmark, trial)
	if err != nil {
		t.Fatalf("decide returned error: %v", err)
	}
	for _, reason := range decision.Reasons {
		if strings.Contains(reason, "hidden-a") || strings.Contains(reason, "hidden-b") {
			t.Errorf("reason exposed hidden case ID: %q", reason)
		}
	}

	trial = regressFixtureTrial()
	trial.Rows = append(trial.Rows, Row{ID: "secret-outside", Values: map[string]Pair{}})
	_, err = decide(benchmark, trial)
	if err == nil {
		t.Fatal("expected unexpected row error")
	}
	if strings.Contains(err.Error(), "secret-outside") || strings.Contains(err.Error(), "hidden-a") || strings.Contains(err.Error(), "hidden-b") {
		t.Errorf("error exposed hidden case data: %q", err)
	}
}
