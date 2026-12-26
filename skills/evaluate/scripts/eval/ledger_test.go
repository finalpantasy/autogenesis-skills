package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"sync"
	"testing"
)

func ledgerFixture(t *testing.T, policy *hookPolicy, edit func(*Plan)) (*Store, Benchmark, Trial) {
	t.Helper()
	s := &Store{Root: t.TempDir()}
	plan := validBenchmarkPlan("ledger-benchmark")
	if policy != nil {
		ref := storeTestPolicy(t, s, *policy)
		plan.Policy = &ref
	}
	if edit != nil {
		edit(&plan)
	}
	benchmark := Benchmark{
		Plan:    plan,
		Hidden:  []string{"case-four"},
		Created: "2026-12-26T12:00:00Z",
	}
	if err := s.Put("benchmarks", plan.ID, benchmark); err != nil {
		t.Fatal(err)
	}
	trial := Trial{
		ID:          "ledger-trial",
		Benchmark:   plan.ID,
		PlanHash:    digest(benchmark),
		Candidate:   "candidate-v2",
		Baseline:    "baseline-v1",
		Evidence:    "evidence-ledger",
		Rows:        []Row{{ID: benchmark.Hidden[0], Values: map[string]Pair{"quality": {Before: "10", After: "12"}, "latency": {Before: "20", After: "20"}}}},
		Checks:      map[string]bool{"safety": true, "format": true},
		Independent: true,
		Policy:      plan.Policy,
	}
	return s, benchmark, trial
}

func ledgerSealInput(trial Trial) []byte {
	b, _ := json.Marshal(binding{
		ID: trial.ID, Benchmark: trial.Benchmark, PlanHash: trial.PlanHash,
		Baseline: trial.Baseline, Candidate: trial.Candidate,
	})
	return b
}

func ledgerJSON(t *testing.T, value any) []byte {
	t.Helper()
	b, err := json.Marshal(value)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func TestLedgerSealRevealsOnlyPinnedPrivateCases(t *testing.T) {
	s, benchmark, trial := ledgerFixture(t, nil, nil)
	if _, err := process(s, ledgerJSON(t, trial), false); err == nil || !strings.Contains(err.Error(), "seal the exact trial") {
		t.Fatalf("unsealed process error = %v, want seal requirement", err)
	}
	result, err := sealTrial(s, ledgerSealInput(trial))
	if err != nil {
		t.Fatal(err)
	}
	sealed := result.(map[string]any)
	private := sealed["private_cases"].([]Case)
	if len(private) != len(benchmark.Hidden) || len(private) == 0 || private[0] != benchmark.Plan.Cases[3] {
		t.Fatalf("private cases = %#v, want exact hidden set %#v", private, benchmark.Hidden)
	}
	public, err := handlePublicBenchmark(s, ledgerJSON(t, map[string]string{"id": benchmark.Plan.ID}))
	if err != nil {
		t.Fatal(err)
	}
	publicCases := public.(benchmarkExport).Plan.Cases
	if got := len(publicCases); got != len(benchmark.Plan.Cases)-len(benchmark.Hidden) {
		t.Fatalf("public case count = %d, hidden cases were not withheld", got)
	}
	for _, testCase := range publicCases {
		if testCase.ID == benchmark.Hidden[0] {
			t.Fatalf("public benchmark exposed hidden case %q", testCase.ID)
		}
	}
}

func TestLedgerSealRacesPublishOneBinding(t *testing.T) {
	t.Run("same binding is idempotent", func(t *testing.T) {
		s, _, trial := ledgerFixture(t, nil, nil)
		const workers = 12
		start := make(chan struct{})
		results := make(chan error, workers)
		var wg sync.WaitGroup
		for range workers {
			wg.Add(1)
			go func() {
				defer wg.Done()
				<-start
				_, err := sealTrial(s, ledgerSealInput(trial))
				results <- err
			}()
		}
		close(start)
		wg.Wait()
		close(results)
		for err := range results {
			if err != nil {
				t.Fatalf("same binding race failed: %v", err)
			}
		}
		ids, err := s.IDs("seals")
		if err != nil || len(ids) != 1 {
			t.Fatalf("seal IDs = %v, error = %v; want one binding", ids, err)
		}
	})

	t.Run("one benchmark cannot bind two candidates", func(t *testing.T) {
		s, _, first := ledgerFixture(t, nil, nil)
		second := first
		second.ID, second.Candidate = "ledger-trial-two", "candidate-v3"
		bindings := [][]byte{ledgerSealInput(first), ledgerSealInput(second)}
		start := make(chan struct{})
		results := make(chan error, len(bindings))
		var wg sync.WaitGroup
		for _, raw := range bindings {
			wg.Add(1)
			go func(raw []byte) {
				defer wg.Done()
				<-start
				_, err := sealTrial(s, raw)
				results <- err
			}(raw)
		}
		close(start)
		wg.Wait()
		close(results)
		succeeded, rejected := 0, 0
		for err := range results {
			if err == nil {
				succeeded++
			} else if strings.Contains(err.Error(), "already bound") {
				rejected++
			} else {
				t.Fatalf("unexpected competing seal error: %v", err)
			}
		}
		ids, err := s.IDs("seals")
		if err != nil || succeeded != 1 || rejected != 1 || len(ids) != 1 {
			t.Fatalf("successes=%d rejected=%d IDs=%v error=%v; want one winner and one seal", succeeded, rejected, ids, err)
		}
	})
}

func TestLedgerBindsPolicyAndRejectsOmittedRequirements(t *testing.T) {
	policy := &hookPolicy{ID: "ledger-gate", Version: hookPolicyVersion, NoLocalLoss: []string{"quality"}, MinHiddenSamples: 1, RequiredChecks: []string{"safety"}}
	s, _, trial := ledgerFixture(t, policy, nil)
	if _, err := sealTrial(s, ledgerSealInput(trial)); err != nil {
		t.Fatal(err)
	}
	omitted := trial
	omitted.Policy = nil
	if _, err := judge(s, omitted); err == nil || !strings.Contains(err.Error(), "must match the frozen plan") {
		t.Fatalf("omitted policy error = %v, want frozen-plan binding error", err)
	}

	for _, test := range []struct {
		name string
		edit func(*Plan)
		want string
	}{
		{name: "required check", edit: func(p *Plan) { p.Checks = []string{"format"} }, want: "benchmark omits a policy check"},
		{name: "required metric", edit: func(p *Plan) {
			p.Metrics = []Metric{{Name: "latency", Direction: "max", Mode: "decimal", MinGain: "0"}}
		}, want: "benchmark omits a policy metric"},
	} {
		t.Run(test.name, func(t *testing.T) {
			s, _, trial := ledgerFixture(t, policy, test.edit)
			if _, err := sealTrial(s, ledgerSealInput(trial)); err == nil || !strings.Contains(err.Error(), test.want) {
				t.Fatalf("seal error = %v, want %q", err, test.want)
			}
		})
	}
}

func TestLedgerReplayIsIdempotentAndDetectsTampering(t *testing.T) {
	s, _, trial := ledgerFixture(t, nil, nil)
	if _, err := sealTrial(s, ledgerSealInput(trial)); err != nil {
		t.Fatal(err)
	}
	raw := ledgerJSON(t, trial)
	first, err := process(s, raw, true)
	if err != nil {
		t.Fatal(err)
	}
	second, err := process(s, raw, true)
	if err != nil {
		t.Fatal(err)
	}
	replayed, err := replayTrial(s, ledgerJSON(t, lookup{ID: trial.ID}))
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(first, second) || !reflect.DeepEqual(first, replayed) {
		t.Fatalf("repeated process/replay changed summary: first=%#v second=%#v replay=%#v", first, second, replayed)
	}

	path := filepath.Join(s.Root, "trials", trial.ID+".json")
	stored, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var box envelope
	if err := json.Unmarshal(stored, &box); err != nil {
		t.Fatal(err)
	}
	var record Record
	if err := json.Unmarshal(box.Data, &record); err != nil {
		t.Fatal(err)
	}
	record.Decision.Verdict = "reject"
	box.Data = ledgerJSON(t, record) // Preserve the old envelope hash to simulate disk tampering.
	if err := os.WriteFile(path, ledgerJSON(t, box), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := replayTrial(s, ledgerJSON(t, lookup{ID: trial.ID})); err == nil || !strings.Contains(err.Error(), "integrity mismatch") {
		t.Fatalf("tampered replay error = %v, want integrity failure", err)
	}
}

func TestLedgerStrictReviewInputAndTelemetry(t *testing.T) {
	s, _, trial := ledgerFixture(t, nil, nil)
	if _, err := sealTrial(s, ledgerSealInput(trial)); err != nil {
		t.Fatal(err)
	}
	base := ledgerJSON(t, trial)
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(base, &fields); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"exposed", "independent"} {
		delete(fields, name)
		if _, err := process(s, ledgerJSON(t, fields), false); err == nil || !strings.Contains(err.Error(), "declare both independent and exposed") {
			t.Errorf("missing %s error = %v", name, err)
		}
		fields[name] = json.RawMessage("false")
	}
	fields["unexpected"] = json.RawMessage("true")
	if _, err := process(s, ledgerJSON(t, fields), false); err == nil || !strings.Contains(err.Error(), "unknown field") {
		t.Fatalf("unknown field error = %v", err)
	}

	if _, err := process(s, base, true); err != nil {
		t.Fatal(err)
	}
	duration, cost := int64(1250), int64(4200)
	measurementRaw := ledgerJSON(t, measurement{ID: trial.ID, Duration: &duration, Cost: &cost})
	if _, err := measure(s, measurementRaw); err != nil {
		t.Fatal(err)
	}
	statsResult, err := stats(s, ledgerJSON(t, map[string]string{"project": "sample-project"}))
	if err != nil {
		t.Fatal(err)
	}
	got := statsResult.(map[string]any)
	if got["measured_trials"] != 1 || got["duration_ms"] != duration || got["cost_microusd"] != cost {
		t.Fatalf("telemetry totals = %#v", got)
	}
	verdicts := got["verdicts"].(map[string]int)
	if verdicts["accept"] != 1 {
		t.Fatalf("telemetry verdict counts = %#v", verdicts)
	}
	negative := int64(-1)
	if _, err := measure(s, ledgerJSON(t, measurement{ID: trial.ID, Duration: &negative, Cost: &cost})); err == nil || !strings.Contains(err.Error(), "supply nonnegative integer") {
		t.Fatalf("negative measurement error = %v, want validation error", err)
	}
}
