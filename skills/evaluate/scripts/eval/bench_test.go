package main

import (
	"encoding/json"
	"reflect"
	"strings"
	"testing"
)

func validBenchmarkPlan(id string) Plan {
	return Plan{
		ID:      id,
		Project: "sample-project",
		Goal:    "Improve the response while preserving the required behavior.",
		Cases: []Case{
			{ID: "case-one", Prompt: "Explain the first boundary."},
			{ID: "case-two", Prompt: "Explain the second boundary."},
			{ID: "case-three", Prompt: "Explain the third boundary."},
			{ID: "case-four", Prompt: "Explain the fourth boundary."},
		},
		Holdout: 1,
		Metrics: []Metric{
			{Name: "quality", Direction: "max", Mode: "decimal", MinGain: "0"},
			{Name: "latency", Direction: "min", Mode: "decimal", MaxLoss: "0"},
		},
		Checks: []string{"safety", "format"},
		Tags:   []string{"routing", "tool-use"},
	}
}

func TestValidatePlanRejectsAmbiguousOrUnboundedInputs(t *testing.T) {
	tests := []struct {
		name  string
		edit  func(*Plan)
		match string
	}{
		{name: "duplicate case id", edit: func(plan *Plan) { plan.Cases[1].ID = plan.Cases[0].ID }, match: "duplicate case id"},
		{name: "duplicate prompt", edit: func(plan *Plan) { plan.Cases[1].Prompt = plan.Cases[0].Prompt }, match: "duplicate case prompt"},
		{name: "missing checks", edit: func(plan *Plan) { plan.Checks = nil }, match: "checks must contain"},
		{name: "duplicate check", edit: func(plan *Plan) { plan.Checks[1] = plan.Checks[0] }, match: "duplicate checks"},
		{name: "duplicate tag", edit: func(plan *Plan) { plan.Tags[1] = plan.Tags[0] }, match: "duplicate tags"},
		{name: "holdout leaves no development case", edit: func(plan *Plan) { plan.Holdout = len(plan.Cases) }, match: "holdout must be"},
		{name: "invalid guard threshold", edit: func(plan *Plan) { plan.Metrics[1].MaxLoss = "-1" }, match: "max_loss must be"},
		{name: "duplicate metric", edit: func(plan *Plan) { plan.Metrics[1].Name = plan.Metrics[0].Name }, match: "duplicate metric name"},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			plan := validBenchmarkPlan("benchmark-test")
			test.edit(&plan)
			if err := validatePlan(plan); err == nil || !strings.Contains(err.Error(), test.match) {
				t.Fatalf("validatePlan() error = %v, want text containing %q", err, test.match)
			}
		})
	}
}

func TestValidatePlanAllowsOmittedOptionalTags(t *testing.T) {
	plan := validBenchmarkPlan("benchmark-test")
	plan.Tags = nil
	if err := validatePlan(plan); err != nil {
		t.Fatalf("validatePlan() rejected omitted optional tags: %v", err)
	}
}

func TestSampleHiddenReturnsUniqueCaseIDs(t *testing.T) {
	plan := validBenchmarkPlan("benchmark-test")
	hidden, err := sampleHidden(plan.Cases, 3)
	if err != nil {
		t.Fatalf("sampleHidden() error = %v", err)
	}
	if len(hidden) != 3 {
		t.Fatalf("sampleHidden() returned %d IDs, want 3", len(hidden))
	}
	known := make(map[string]bool, len(plan.Cases))
	for _, testCase := range plan.Cases {
		known[testCase.ID] = true
	}
	seen := make(map[string]bool, len(hidden))
	for _, id := range hidden {
		if !known[id] {
			t.Errorf("sampleHidden() returned unknown case ID %q", id)
		}
		if seen[id] {
			t.Errorf("sampleHidden() repeated case ID %q", id)
		}
		seen[id] = true
	}
}

func TestBenchmarkAndPublicReturnOnlyDevelopmentCases(t *testing.T) {
	store := &Store{Root: t.TempDir()}
	plan := validBenchmarkPlan("benchmark-test")
	rawPolicy, err := handlePolicy(store, []byte(`{"id":"policy-test","version":1,"required_checks":["safety"]}`))
	if err != nil {
		t.Fatal(err)
	}
	pin := rawPolicy.(PolicyRef)
	plan.Policy = &pin
	raw, err := json.Marshal(plan)
	if err != nil {
		t.Fatal(err)
	}

	created, err := handleBenchmark(store, raw)
	if err != nil {
		t.Fatalf("handleBenchmark() error = %v", err)
	}
	createdExport, ok := created.(benchmarkExport)
	if !ok {
		t.Fatalf("handleBenchmark() returned %T, want benchmarkExport", created)
	}
	if createdExport.Counts != (benchmarkCounts{TotalCases: 4, DevelopmentCases: 3, HoldoutCases: 1}) {
		t.Fatalf("unexpected benchmark counts: %+v", createdExport.Counts)
	}
	if createdExport.Plan.Policy == nil || *createdExport.Plan.Policy != *plan.Policy {
		t.Fatalf("export omitted the preregistered policy reference: %+v", createdExport.Plan.Policy)
	}

	var frozen Benchmark
	if err := store.Get("benchmarks", plan.ID, &frozen); err != nil {
		t.Fatalf("Store.Get() error = %v", err)
	}
	if got, want := createdExport.PlanHash, digest(frozen); got != want {
		t.Fatalf("plan_hash = %q, want digest(b) %q", got, want)
	}
	if len(frozen.Hidden) != 1 {
		t.Fatalf("stored benchmark has %d hidden IDs, want 1", len(frozen.Hidden))
	}

	publicRaw := []byte(`{"id":"benchmark-test"}`)
	first, err := handlePublicBenchmark(store, publicRaw)
	if err != nil {
		t.Fatalf("handlePublicBenchmark() error = %v", err)
	}
	second, err := handlePublicBenchmark(store, publicRaw)
	if err != nil {
		t.Fatalf("second handlePublicBenchmark() error = %v", err)
	}
	if !reflect.DeepEqual(first, second) {
		t.Fatalf("public export is not reproducible:\nfirst:  %#v\nsecond: %#v", first, second)
	}
	publicExport := first.(benchmarkExport)
	if len(publicExport.Plan.Cases) != 3 {
		t.Fatalf("public export contains %d development cases, want 3", len(publicExport.Plan.Cases))
	}
	encoded, err := json.Marshal(publicExport)
	if err != nil {
		t.Fatal(err)
	}
	text := string(encoded)
	for _, hiddenID := range frozen.Hidden {
		if strings.Contains(text, hiddenID) {
			t.Errorf("public export exposed hidden ID %q", hiddenID)
		}
		for _, testCase := range frozen.Plan.Cases {
			if testCase.ID == hiddenID && strings.Contains(text, testCase.Prompt) {
				t.Errorf("public export exposed prompt for hidden case %q", hiddenID)
			}
		}
	}
}

func TestExpandPlanSynthesizesReviewableBoundariesWithoutWriting(t *testing.T) {
	request := expandRequest{
		Plan:     validBenchmarkPlan("benchmark-expanded"),
		Template: Case{ID: "edge", Prompt: "Classify value {{value}} against pivot {{pivot}}."},
		Pivots:   []int{10, -3},
	}
	raw, err := json.Marshal(request)
	if err != nil {
		t.Fatal(err)
	}

	result, err := handleExpandPlan(nil, raw)
	if err != nil {
		t.Fatalf("handleExpandPlan() error = %v", err)
	}
	expanded := result.(expandResponse)
	if expanded.GeneratedCases != 6 || len(expanded.Plan.Cases) != len(request.Plan.Cases)+6 {
		t.Fatalf("expand result generated %d cases and has %d total, want 6 and %d", expanded.GeneratedCases, len(expanded.Plan.Cases), len(request.Plan.Cases)+6)
	}
	if expanded.Plan.Holdout != request.Plan.Holdout {
		t.Fatalf("expand changed holdout from %d to %d", request.Plan.Holdout, expanded.Plan.Holdout)
	}
	want := []Case{
		{ID: "edge-n3-m1", Prompt: "Classify value -4 against pivot -3."},
		{ID: "edge-n3-at", Prompt: "Classify value -3 against pivot -3."},
		{ID: "edge-n3-p1", Prompt: "Classify value -2 against pivot -3."},
		{ID: "edge-p10-m1", Prompt: "Classify value 9 against pivot 10."},
		{ID: "edge-p10-at", Prompt: "Classify value 10 against pivot 10."},
		{ID: "edge-p10-p1", Prompt: "Classify value 11 against pivot 10."},
	}
	got := expanded.Plan.Cases[len(request.Plan.Cases):]
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("generated cases = %#v, want %#v", got, want)
	}
}

func TestBenchmarkHandlerIsRegistered(t *testing.T) {
	for _, name := range []string{"benchmark", "public", "expand"} {
		if commands[name] == nil {
			t.Errorf("command %q is not registered", name)
		}
	}
}
