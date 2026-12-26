package main

import (
	"fmt"
	"sort"
	"strings"
)

// decide evaluates a trial using only the benchmark's hidden case IDs. It
// returns structural input errors separately from a valid hold or rejection so
// callers can distinguish malformed records from incomplete evidence.
func decide(b Benchmark, t Trial) (Decision, error) {
	if t.Benchmark != b.Plan.ID {
		return Decision{}, fmt.Errorf("trial benchmark does not match the loaded benchmark")
	}
	if b.Plan.Holdout < 1 || len(b.Hidden) != b.Plan.Holdout {
		return Decision{}, fmt.Errorf("benchmark hidden case count does not match its holdout")
	}

	hidden := make(map[string]struct{}, len(b.Hidden))
	for _, id := range b.Hidden {
		if id == "" {
			return Decision{}, fmt.Errorf("benchmark contains an empty hidden case ID")
		}
		if _, exists := hidden[id]; exists {
			return Decision{}, fmt.Errorf("benchmark contains duplicate hidden case IDs")
		}
		hidden[id] = struct{}{}
	}

	if len(b.Plan.Metrics) == 0 {
		return Decision{}, fmt.Errorf("benchmark has no metrics")
	}
	if len(b.Plan.Checks) == 0 {
		return Decision{}, fmt.Errorf("benchmark has no required checks")
	}

	metricByName := make(map[string]Metric, len(b.Plan.Metrics))
	for _, metric := range b.Plan.Metrics {
		if metric.Name == "" {
			return Decision{}, fmt.Errorf("benchmark contains a metric without a name")
		}
		if _, exists := metricByName[metric.Name]; exists {
			return Decision{}, fmt.Errorf("benchmark contains duplicate metric names")
		}
		metricByName[metric.Name] = metric
	}

	checks := make(map[string]struct{}, len(b.Plan.Checks))
	for _, check := range b.Plan.Checks {
		if check == "" {
			return Decision{}, fmt.Errorf("benchmark contains a required check without a name")
		}
		if _, exists := checks[check]; exists {
			return Decision{}, fmt.Errorf("benchmark contains duplicate required checks")
		}
		checks[check] = struct{}{}
	}

	rowsByID := make(map[string]Row, len(t.Rows))
	for _, row := range t.Rows {
		if row.ID == "" {
			return Decision{}, fmt.Errorf("trial contains a row without a case ID")
		}
		if _, exists := rowsByID[row.ID]; exists {
			return Decision{}, fmt.Errorf("trial contains duplicate row IDs")
		}
		if _, expected := hidden[row.ID]; !expected {
			return Decision{}, fmt.Errorf("trial contains a row outside the benchmark hidden set")
		}
		unknownMetrics := unknownKeys(row.Values, metricByName)
		if len(unknownMetrics) != 0 {
			return Decision{}, fmt.Errorf("trial row contains undeclared metric %q", unknownMetrics[0])
		}
		rowsByID[row.ID] = row
	}

	unknownChecks := unknownKeys(t.Checks, checks)
	if len(unknownChecks) != 0 {
		return Decision{}, fmt.Errorf("trial contains undeclared check %q", unknownChecks[0])
	}

	// Exposure or lack of independence disqualifies the evaluation outright.
	// Keep structural input validation above, but do not score evidence from a
	// disqualified trial or let its contents turn the hold into a rejection.
	if t.Exposed || !t.Independent {
		result := Decision{Verdict: "hold", Reasons: make([]string, 0, 2), Findings: make([]Finding, 0)}
		if t.Exposed {
			result.Reasons = append(result.Reasons, "evaluation evidence was exposed")
		}
		if !t.Independent {
			result.Reasons = append(result.Reasons, "evaluation was not independent")
		}
		return result, nil
	}

	orderedIDs := append([]string(nil), b.Hidden...)
	sort.Strings(orderedIDs)
	orderedRows := make([]Row, 0, len(orderedIDs))
	missingRows := false
	for _, id := range orderedIDs {
		row, found := rowsByID[id]
		if !found {
			missingRows = true
			continue
		}
		orderedRows = append(orderedRows, row)
	}

	result := Decision{Reasons: make([]string, 0), Findings: make([]Finding, 0, len(b.Plan.Metrics))}
	held := false
	rejected := false

	if strings.TrimSpace(t.Evidence) == "" {
		held = true
		result.Reasons = append(result.Reasons, "evidence reference is required")
	}
	if strings.TrimSpace(t.Candidate) == "" || strings.TrimSpace(t.Baseline) == "" {
		held = true
		result.Reasons = append(result.Reasons, "candidate and baseline version identities are required")
	} else if t.Candidate == t.Baseline {
		rejected = true
		result.Reasons = append(result.Reasons, "candidate and baseline must identify distinct versions")
	}
	if missingRows {
		held = true
		result.Reasons = append(result.Reasons, "one or more hidden case rows are missing")
	}

	for _, check := range b.Plan.Checks {
		passed, present := t.Checks[check]
		if !present {
			held = true
			result.Reasons = append(result.Reasons, fmt.Sprintf("required check %q is missing", check))
			continue
		}
		if !passed {
			rejected = true
			result.Reasons = append(result.Reasons, fmt.Sprintf("required check %q failed", check))
		}
	}

	metricComplete := make([]bool, len(b.Plan.Metrics))
	missingMetricEvidence := false
	for index, metric := range b.Plan.Metrics {
		metricComplete[index] = !missingRows
		if !metricComplete[index] {
			continue
		}
		for _, row := range orderedRows {
			if _, present := row.Values[metric.Name]; !present {
				metricComplete[index] = false
				missingMetricEvidence = true
				break
			}
		}
	}
	if missingMetricEvidence {
		held = true
		result.Reasons = append(result.Reasons, "one or more hidden case rows are missing metric evidence")
	}

	metricValid := make([]bool, len(b.Plan.Metrics))
	for index, metric := range b.Plan.Metrics {
		primary := index == 0
		threshold := metric.MinGain
		thresholdName := "min_gain"
		metricRole := "primary metric"
		if !primary {
			threshold = metric.MaxLoss
			thresholdName = "max_loss"
			metricRole = "guard metric"
		}
		if strings.TrimSpace(threshold) == "" {
			rejected = true
			result.Reasons = append(result.Reasons, fmt.Sprintf("%s %q is missing its required %s threshold", metricRole, metric.Name, thresholdName))
			continue
		}
		if err := validateMetric(metric, primary); err != nil {
			return Decision{}, fmt.Errorf("invalid metric %q: %w", metric.Name, err)
		}
		metricValid[index] = true
	}

	for index, metric := range b.Plan.Metrics {
		if !metricComplete[index] || !metricValid[index] {
			continue
		}
		finding, err := scoreMetric(metric, orderedRows, index == 0)
		if err != nil {
			// Scoring errors may contain hidden case IDs and submitted values.
			// Return only a stable class for pair-related failures.
			return Decision{}, fmt.Errorf("invalid pair class %q for metric %q", redactedMetricErrorClass(err), metric.Name)
		}
		finding.Losses = append([]string(nil), finding.Losses...)
		sort.Strings(finding.Losses)
		result.Findings = append(result.Findings, finding)
		if !finding.Passed {
			rejected = true
			if index == 0 {
				result.Reasons = append(result.Reasons, fmt.Sprintf("primary metric %q failed its minimum-gain threshold", metric.Name))
			} else {
				result.Reasons = append(result.Reasons, fmt.Sprintf("guard metric %q failed its maximum-loss threshold", metric.Name))
			}
		}
	}

	switch {
	case rejected:
		result.Verdict = "reject"
	case held:
		result.Verdict = "hold"
	default:
		result.Verdict = "accept"
		result.Reasons = append(result.Reasons, "all hidden evidence and required checks support the candidate")
	}
	return result, nil
}

// redactedMetricErrorClass maps internal scoring errors to safe, stable
// categories. scoreMetric errors can include hidden row IDs and pair values,
// so callers must not return their text directly.
func redactedMetricErrorClass(err error) string {
	message := err.Error()
	switch {
	case strings.Contains(message, "invalid decimal syntax"):
		return "decimal syntax"
	case strings.Contains(message, "expected events/total"), strings.Contains(message, "invalid events/total"):
		return "event ratio syntax"
	case strings.Contains(message, "events/total requires"):
		return "event ratio range"
	case strings.Contains(message, "unmatched denominators"):
		return "event ratio denominator mismatch"
	case strings.Contains(message, "relative prior must be positive"):
		return "nonpositive relative prior"
	default:
		return "metric evidence"
	}
}

// unknownKeys returns unknown map keys in stable order for deterministic
// diagnostics. The values are intentionally not included in the error.
func unknownKeys[T any, U any](values map[string]T, allowed map[string]U) []string {
	unknown := make([]string, 0)
	for key := range values {
		if _, found := allowed[key]; !found {
			unknown = append(unknown, key)
		}
	}
	sort.Strings(unknown)
	return unknown
}
