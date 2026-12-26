package main

import (
	"crypto/rand"
	"errors"
	"fmt"
	"math/big"
	"sort"
	"strconv"
	"strings"
	"time"
)

const (
	maxPlanCases       = 256
	maxHoldoutCases    = 128
	maxPlanMetrics     = 16
	maxPlanChecks      = 32
	maxPlanTags        = 32
	maxProjectLength   = 128
	maxGoalLength      = 2048
	maxPromptLength    = 8192
	maxPivots          = 50
	maxPivotMagnitude  = 1_000_000_000
	boundaryValueToken = "{{value}}"
	boundaryPivotToken = "{{pivot}}"
)

func init() {
	register("benchmark", handleBenchmark)
	register("public", handlePublicBenchmark)
	register("expand", handleExpandPlan)
}

type benchmarkCounts struct {
	TotalCases       int `json:"total_cases"`
	DevelopmentCases int `json:"development_cases"`
	HoldoutCases     int `json:"holdout_cases"`
}

// benchmarkExport contains the public, development-only view. The private
// Benchmark.Hidden list is never part of this response.
type benchmarkExport struct {
	Plan     Plan            `json:"plan"`
	Counts   benchmarkCounts `json:"counts"`
	PlanHash string          `json:"plan_hash"`
	Created  string          `json:"created"`
}

type expandRequest struct {
	Plan     Plan  `json:"plan"`
	Template Case  `json:"template"`
	Pivots   []int `json:"pivots"`
}

type expandResponse struct {
	Plan           Plan `json:"plan"`
	GeneratedCases int  `json:"generated_cases"`
}

// handleBenchmark validates and stores an immutable private benchmark, then
// returns only its development cases and aggregate counts.
func handleBenchmark(s *Store, raw []byte) (any, error) {
	var plan Plan
	if err := decode(raw, &plan); err != nil {
		return nil, err
	}
	if err := validatePlan(plan); err != nil {
		return nil, err
	}
	if s == nil {
		return nil, errors.New("store is required")
	}

	if err := verifyPolicy(s, plan); err != nil {
		return nil, err
	}
	hidden, err := freshSample(s, plan)
	if err != nil {
		return nil, fmt.Errorf("sample holdout cases: %w", err)
	}
	benchmark := Benchmark{Plan: plan, Hidden: hidden, Created: nowUTC()}
	if err := validateBenchmark(benchmark); err != nil {
		return nil, err
	}
	if err := s.Put("benchmarks", plan.ID, benchmark); err != nil {
		return nil, fmt.Errorf("store benchmark %q: %w", plan.ID, err)
	}
	return exportBenchmark(benchmark), nil
}

type publicRequest struct {
	ID string `json:"id"`
}

func handlePublicBenchmark(s *Store, raw []byte) (any, error) {
	var request publicRequest
	if err := decode(raw, &request); err != nil {
		return nil, err
	}
	if !validID(request.ID) {
		return nil, fmt.Errorf("invalid benchmark id %q", request.ID)
	}
	if s == nil {
		return nil, errors.New("store is required")
	}

	var benchmark Benchmark
	if err := s.Get("benchmarks", request.ID, &benchmark); err != nil {
		return nil, fmt.Errorf("load benchmark %q: %w", request.ID, err)
	}
	if benchmark.Plan.ID != request.ID {
		return nil, fmt.Errorf("stored benchmark id does not match %q", request.ID)
	}
	if err := validateBenchmark(benchmark); err != nil {
		return nil, fmt.Errorf("stored benchmark %q is invalid: %w", request.ID, err)
	}
	return exportBenchmark(benchmark), nil
}

func exportBenchmark(benchmark Benchmark) benchmarkExport {
	hidden := make(map[string]struct{}, len(benchmark.Hidden))
	for _, id := range benchmark.Hidden {
		hidden[id] = struct{}{}
	}
	publicPlan := benchmark.Plan
	publicPlan.Cases = make([]Case, 0, len(benchmark.Plan.Cases)-len(hidden))
	for _, testCase := range benchmark.Plan.Cases {
		if _, isHidden := hidden[testCase.ID]; !isHidden {
			publicPlan.Cases = append(publicPlan.Cases, testCase)
		}
	}
	counts := benchmarkCounts{
		TotalCases:       len(benchmark.Plan.Cases),
		DevelopmentCases: len(publicPlan.Cases),
		HoldoutCases:     len(benchmark.Hidden),
	}
	return benchmarkExport{
		Plan:     publicPlan,
		Counts:   counts,
		PlanHash: digest(benchmark),
		Created:  benchmark.Created,
	}
}

// validatePlan checks bounded shape and uniqueness before any holdout is
// sampled or benchmark is written. Case representativeness is limited to
// unique, nonempty examples because this schema carries no case-level labels.
func validatePlan(plan Plan) error {
	if !validID(plan.ID) {
		return fmt.Errorf("invalid plan id %q", plan.ID)
	}
	if err := validatePlanText("project", plan.Project, maxProjectLength); err != nil {
		return err
	}
	if err := validatePlanText("goal", plan.Goal, maxGoalLength); err != nil {
		return err
	}
	if len(plan.Cases) < 2 || len(plan.Cases) > maxPlanCases {
		return fmt.Errorf("cases must contain 2 to %d entries", maxPlanCases)
	}
	if plan.Holdout < 1 || plan.Holdout > maxHoldoutCases || plan.Holdout >= len(plan.Cases) {
		return fmt.Errorf("holdout must be between 1 and %d and leave at least one development case", minInt(maxHoldoutCases, len(plan.Cases)-1))
	}
	caseIDs := make(map[string]struct{}, len(plan.Cases))
	prompts := make(map[string]struct{}, len(plan.Cases))
	for index, testCase := range plan.Cases {
		if !validID(testCase.ID) {
			return fmt.Errorf("cases[%d].id %q is invalid", index, testCase.ID)
		}
		if _, exists := caseIDs[testCase.ID]; exists {
			return fmt.Errorf("duplicate case id %q", testCase.ID)
		}
		caseIDs[testCase.ID] = struct{}{}
		if err := validatePlanText(fmt.Sprintf("cases[%d].prompt", index), testCase.Prompt, maxPromptLength); err != nil {
			return err
		}
		prompt := strings.TrimSpace(testCase.Prompt)
		if _, exists := prompts[prompt]; exists {
			return fmt.Errorf("duplicate case prompt at cases[%d]", index)
		}
		prompts[prompt] = struct{}{}
	}
	if len(plan.Metrics) < 1 || len(plan.Metrics) > maxPlanMetrics {
		return fmt.Errorf("metrics must contain 1 to %d entries", maxPlanMetrics)
	}
	metricNames := make(map[string]struct{}, len(plan.Metrics))
	for index, metric := range plan.Metrics {
		if err := validateMetric(metric, index == 0); err != nil {
			return fmt.Errorf("metrics[%d]: %w", index, err)
		}
		if _, exists := metricNames[metric.Name]; exists {
			return fmt.Errorf("duplicate metric name %q", metric.Name)
		}
		metricNames[metric.Name] = struct{}{}
	}
	if len(plan.Checks) < 1 || len(plan.Checks) > maxPlanChecks {
		return fmt.Errorf("checks must contain 1 to %d entries", maxPlanChecks)
	}
	if err := validatePlanNames("checks", plan.Checks); err != nil {
		return err
	}
	if len(plan.Tags) > maxPlanTags {
		return fmt.Errorf("tags must contain at most %d entries", maxPlanTags)
	}
	if err := validatePlanNames("tags", plan.Tags); err != nil {
		return err
	}
	if plan.Policy != nil {
		if !validID(plan.Policy.ID) {
			return fmt.Errorf("invalid policy id %q", plan.Policy.ID)
		}
		if !isDigest(plan.Policy.Hash) {
			return errors.New("policy hash must be a lowercase SHA-256 digest")
		}
	}
	return nil
}

func validatePlanText(field, value string, maxLength int) error {
	if value == "" || strings.TrimSpace(value) != value {
		return fmt.Errorf("%s must be nonempty without surrounding whitespace", field)
	}
	if len(value) > maxLength {
		return fmt.Errorf("%s exceeds %d bytes", field, maxLength)
	}
	return nil
}

func validatePlanNames(field string, values []string) error {
	seen := make(map[string]struct{}, len(values))
	for index, value := range values {
		if !validID(value) {
			return fmt.Errorf("%s[%d] %q must be a valid lowercase ID", field, index, value)
		}
		if _, exists := seen[value]; exists {
			return fmt.Errorf("duplicate %s entry %q", field, value)
		}
		seen[value] = struct{}{}
	}
	return nil
}

func validateBenchmark(benchmark Benchmark) error {
	if err := validatePlan(benchmark.Plan); err != nil {
		return err
	}
	if _, err := time.Parse(time.RFC3339Nano, benchmark.Created); err != nil {
		return fmt.Errorf("created must be an RFC3339 timestamp: %w", err)
	}
	if len(benchmark.Hidden) != benchmark.Plan.Holdout {
		return fmt.Errorf("hidden case count %d does not match planned holdout %d", len(benchmark.Hidden), benchmark.Plan.Holdout)
	}
	knownCases := make(map[string]struct{}, len(benchmark.Plan.Cases))
	for _, testCase := range benchmark.Plan.Cases {
		knownCases[testCase.ID] = struct{}{}
	}
	seenHidden := make(map[string]struct{}, len(benchmark.Hidden))
	for _, id := range benchmark.Hidden {
		if _, exists := knownCases[id]; !exists {
			return fmt.Errorf("hidden case id %q is not in the plan", id)
		}
		if _, exists := seenHidden[id]; exists {
			return fmt.Errorf("duplicate hidden case id %q", id)
		}
		seenHidden[id] = struct{}{}
	}
	return nil
}

// sampleHidden uses crypto/rand and a partial Fisher-Yates shuffle to select a
// uniform, unique holdout subset without changing case order in the Plan.
func sampleHidden(cases []Case, count int) ([]string, error) {
	if count < 0 || count > len(cases) {
		return nil, errors.New("holdout count is outside the case set")
	}
	indices := make([]int, len(cases))
	for i := range indices {
		indices[i] = i
	}
	hidden := make([]string, 0, count)
	for i := 0; i < count; i++ {
		remaining := len(indices) - i
		offset, err := rand.Int(rand.Reader, big.NewInt(int64(remaining)))
		if err != nil {
			return nil, err
		}
		j := i + int(offset.Int64())
		indices[i], indices[j] = indices[j], indices[i]
		hidden = append(hidden, cases[indices[i]].ID)
	}
	return hidden, nil
}

// handleExpandPlan returns a deterministic, reviewable plan with three
// boundary cases (pivot-1, pivot, pivot+1) appended for every integer pivot.
// The prompt template must contain {{value}} and may contain {{pivot}}.
// This command does not store or freeze the returned plan.
func handleExpandPlan(_ *Store, raw []byte) (any, error) {
	var request expandRequest
	if err := decode(raw, &request); err != nil {
		return nil, err
	}
	if err := validatePlan(request.Plan); err != nil {
		return nil, fmt.Errorf("plan: %w", err)
	}
	if !validID(request.Template.ID) {
		return nil, fmt.Errorf("template id %q must be a valid lowercase ID", request.Template.ID)
	}
	if err := validatePlanText("template prompt", request.Template.Prompt, maxPromptLength); err != nil {
		return nil, err
	}
	if !strings.Contains(request.Template.Prompt, boundaryValueToken) {
		return nil, fmt.Errorf("template prompt must contain %s", boundaryValueToken)
	}
	if len(request.Pivots) == 0 || len(request.Pivots) > maxPivots {
		return nil, fmt.Errorf("pivots must contain 1 to %d integers", maxPivots)
	}
	pivots := append([]int(nil), request.Pivots...)
	sort.Ints(pivots)
	for index, pivot := range pivots {
		if pivot < -maxPivotMagnitude || pivot > maxPivotMagnitude {
			return nil, fmt.Errorf("pivots[%d] must be between -%d and %d", index, maxPivotMagnitude, maxPivotMagnitude)
		}
		if index > 0 && pivot == pivots[index-1] {
			return nil, fmt.Errorf("duplicate pivot %d", pivot)
		}
	}

	generated := make([]Case, 0, len(pivots)*3)
	for _, pivot := range pivots {
		pivotText := strconv.Itoa(pivot)
		pivotToken := pivotIDToken(pivot)
		for _, boundary := range []struct {
			delta int
			name  string
		}{{-1, "m1"}, {0, "at"}, {1, "p1"}} {
			value := pivot + boundary.delta
			id := fmt.Sprintf("%s-%s-%s", request.Template.ID, pivotToken, boundary.name)
			if !validID(id) {
				return nil, fmt.Errorf("generated case id %q is invalid; shorten template id", id)
			}
			prompt := strings.ReplaceAll(request.Template.Prompt, boundaryValueToken, strconv.Itoa(value))
			prompt = strings.ReplaceAll(prompt, boundaryPivotToken, pivotText)
			generated = append(generated, Case{ID: id, Prompt: prompt})
		}
	}

	plan := request.Plan
	plan.Cases = append(append([]Case(nil), request.Plan.Cases...), generated...)
	if err := validatePlan(plan); err != nil {
		return nil, fmt.Errorf("expanded plan: %w", err)
	}
	return expandResponse{Plan: plan, GeneratedCases: len(generated)}, nil
}

func pivotIDToken(pivot int) string {
	if pivot < 0 {
		return "n" + strconv.Itoa(-pivot)
	}
	return "p" + strconv.Itoa(pivot)
}

func minInt(a, b int) int {
	if a < b {
		return a
	}
	return b
}
