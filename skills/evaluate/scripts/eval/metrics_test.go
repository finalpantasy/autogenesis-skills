package main

import "testing"

func TestValidateMetricRoleAndStrictThresholds(t *testing.T) {
	tests := []struct {
		name    string
		metric  Metric
		primary bool
		wantErr bool
	}{
		{name: "zero primary threshold is allowed", metric: Metric{Name: "quality", Direction: "max", Mode: "decimal", MinGain: "0"}, primary: true},
		{name: "zero guard threshold is allowed", metric: Metric{Name: "latency", Direction: "min", Mode: "relative", MaxLoss: "0"}},
		{name: "missing primary threshold", metric: Metric{Name: "quality", Direction: "max", Mode: "decimal"}, primary: true, wantErr: true},
		{name: "guard cannot set primary threshold", metric: Metric{Name: "latency", Direction: "min", Mode: "decimal", MinGain: "1"}, wantErr: true},
		{name: "primary cannot set guard threshold", metric: Metric{Name: "quality", Direction: "max", Mode: "decimal", MinGain: "1", MaxLoss: "0"}, primary: true, wantErr: true},
		{name: "negative threshold", metric: Metric{Name: "latency", Direction: "min", Mode: "decimal", MaxLoss: "-0.1"}, wantErr: true},
		{name: "negative zero threshold", metric: Metric{Name: "latency", Direction: "min", Mode: "decimal", MaxLoss: "-0"}, wantErr: true},
		{name: "unsupported direction", metric: Metric{Name: "quality", Direction: "higher", Mode: "decimal", MinGain: "1"}, primary: true, wantErr: true},
		{name: "unsupported mode", metric: Metric{Name: "quality", Direction: "max", Mode: "ratio", MinGain: "1"}, primary: true, wantErr: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := validateMetric(tt.metric, tt.primary)
			if (err != nil) != tt.wantErr {
				t.Fatalf("validateMetric() error = %v, wantErr %v", err, tt.wantErr)
			}
		})
	}

	badThresholds := []string{"", " 1", "1 ", "+1", ".5", "1.", "01", "1e3", "-1", "1.00000000000000000000000000000000000000000000000000000000000000000"}
	for _, threshold := range badThresholds {
		t.Run("reject threshold "+threshold, func(t *testing.T) {
			m := Metric{Name: "quality", Direction: "max", Mode: "decimal", MinGain: threshold}
			if err := validateMetric(m, true); err == nil {
				t.Fatalf("validateMetric() accepted invalid threshold %q", threshold)
			}
		})
	}
}

func TestScoreMetricDecimalPrimaryExactBoundary(t *testing.T) {
	m := Metric{Name: "quality", Direction: "max", Mode: "decimal", MinGain: "1"}
	rows := []Row{
		{ID: "case_b", Values: map[string]Pair{"quality": {Before: "2.25", After: "3.25"}}},
		{ID: "case_a", Values: map[string]Pair{"quality": {Before: "4", After: "5"}}},
	}
	f, err := scoreMetric(m, rows, true)
	if err != nil {
		t.Fatal(err)
	}
	if f.Gain != "1" || f.Unit != "units" || !f.Passed || len(f.Losses) != 0 {
		t.Fatalf("unexpected finding: %+v", f)
	}

	m.MinGain = "1.0000000000000000000000000000000000000000000000000000000000000001"
	f, err = scoreMetric(m, rows, true)
	if err != nil {
		t.Fatal(err)
	}
	if f.Passed {
		t.Fatalf("gain below the exact threshold passed: %+v", f)
	}

	m.MinGain = "0"
	rows[0].Values["quality"] = Pair{Before: "2", After: "2"}
	rows[1].Values["quality"] = Pair{Before: "4", After: "4"}
	f, err = scoreMetric(m, rows, true)
	if err != nil {
		t.Fatal(err)
	}
	if f.Gain != "0" || f.Passed {
		t.Fatalf("zero primary gain should fail: %+v", f)
	}
}

func TestScoreMetricMinDirectionAndSortedLosses(t *testing.T) {
	m := Metric{Name: "latency", Direction: "min", Mode: "decimal", MaxLoss: "0.5"}
	rows := []Row{
		{ID: "case_z", Values: map[string]Pair{"latency": {Before: "10", After: "11"}}},
		{ID: "case_a", Values: map[string]Pair{"latency": {Before: "1", After: "2"}}},
		{ID: "case_m", Values: map[string]Pair{"latency": {Before: "7", After: "6.5"}}},
	}
	f, err := scoreMetric(m, rows, false)
	if err != nil {
		t.Fatal(err)
	}
	if f.Gain != "-1/2" || f.Unit != "units" || !f.Passed {
		t.Fatalf("unexpected finding: %+v", f)
	}
	if len(f.Losses) != 2 || f.Losses[0] != "case_a" || f.Losses[1] != "case_z" {
		t.Fatalf("losses must be exact and sorted, got %v", f.Losses)
	}

	m.MaxLoss = "0.4999999999999999999999999999999999999999999999999999999999999999"
	f, err = scoreMetric(m, rows, false)
	if err != nil {
		t.Fatal(err)
	}
	if f.Passed {
		t.Fatalf("gain beyond the exact loss allowance passed: %+v", f)
	}
}

func TestScoreMetricPointsPoolsEventsAndChecksDenominators(t *testing.T) {
	m := Metric{Name: "success_rate", Direction: "max", Mode: "points", MinGain: "10"}
	rows := []Row{
		{ID: "case_small", Values: map[string]Pair{"success_rate": {Before: "10/100", After: "20/100"}}},
		{ID: "case_large", Values: map[string]Pair{"success_rate": {Before: "40/200", After: "60/200"}}},
	}
	f, err := scoreMetric(m, rows, true)
	if err != nil {
		t.Fatal(err)
	}
	if f.Gain != "10" || f.Unit != "percentage_points" || !f.Passed {
		t.Fatalf("unexpected pooled points finding: %+v", f)
	}

	rows[1].Values["success_rate"] = Pair{Before: "40/200", After: "60/201"}
	if _, err := scoreMetric(m, rows, true); err == nil {
		t.Fatal("scoreMetric() accepted unmatched before/after denominators")
	}
	invalidRatios := []Pair{
		{Before: "0/0", After: "0/1"},
		{Before: "2/1", After: "0/1"},
		{Before: "01/10", After: "2/10"},
		{Before: "1/10", After: "2/10"},
	}
	for i, pair := range invalidRatios {
		rows := []Row{{ID: "case_one", Values: map[string]Pair{"success_rate": pair}}}
		if i == len(invalidRatios)-1 {
			// This final ratio is valid by itself and confirms the table's error
			// cases are about syntax/range rather than a blanket rejection.
			if _, err := scoreMetric(m, rows, true); err != nil {
				t.Fatalf("valid event ratio was rejected: %v", err)
			}
			continue
		}
		if _, err := scoreMetric(m, rows, true); err == nil {
			t.Fatalf("scoreMetric() accepted invalid ratio pair %d: %+v", i, pair)
		}
	}
}

func TestScoreMetricPointsKeepsFractionalGainExact(t *testing.T) {
	m := Metric{Name: "success_rate", Direction: "max", Mode: "points", MinGain: "33.34"}
	rows := []Row{{ID: "case_one", Values: map[string]Pair{"success_rate": {Before: "1/3", After: "2/3"}}}}
	f, err := scoreMetric(m, rows, true)
	if err != nil {
		t.Fatal(err)
	}
	if f.Gain != "100/3" || f.Passed {
		t.Fatalf("expected exact 100/3 points below threshold, got %+v", f)
	}
	m.MinGain = "33.33"
	f, err = scoreMetric(m, rows, true)
	if err != nil {
		t.Fatal(err)
	}
	if !f.Passed {
		t.Fatalf("exact 100/3 points should pass 33.33, got %+v", f)
	}
}

func TestScoreMetricRelativeRequiresPositivePooledPrior(t *testing.T) {
	m := Metric{Name: "events", Direction: "max", Mode: "relative", MinGain: "100"}
	singleRow := []Row{{ID: "case_seven", Values: map[string]Pair{"events": {Before: "3/7", After: "6/7"}}}}
	f, err := scoreMetric(m, singleRow, true)
	if err != nil {
		t.Fatal(err)
	}
	if f.Gain != "100" || !f.Passed {
		t.Fatalf("3/7 to 6/7 should yield 100%% relative gain, got %+v", f)
	}

	rows := []Row{
		{ID: "case_a", Values: map[string]Pair{"events": {Before: "1/2", After: "2/2"}}},
		{ID: "case_b", Values: map[string]Pair{"events": {Before: "1/6", After: "2/6"}}},
	}
	f, err = scoreMetric(m, rows, true)
	if err != nil {
		t.Fatal(err)
	}
	if f.Gain != "100" || f.Unit != "percent" || !f.Passed || len(f.Losses) != 0 {
		t.Fatalf("unexpected relative finding: %+v", f)
	}

	rows = []Row{{ID: "case_zero", Values: map[string]Pair{"events": {Before: "0/7", After: "1/7"}}}}
	if _, err := scoreMetric(m, rows, true); err == nil {
		t.Fatal("scoreMetric() accepted a zero relative prior")
	}
}

func TestScoreMetricGuardAcceptsExactLossBoundary(t *testing.T) {
	m := Metric{Name: "errors", Direction: "max", Mode: "decimal", MaxLoss: "2"}
	rows := []Row{{ID: "case_one", Values: map[string]Pair{"errors": {Before: "5", After: "3"}}}}
	f, err := scoreMetric(m, rows, false)
	if err != nil {
		t.Fatal(err)
	}
	if f.Gain != "-2" || !f.Passed || len(f.Losses) != 1 || f.Losses[0] != "case_one" {
		t.Fatalf("unexpected guard boundary finding: %+v", f)
	}
}

func TestScoreMetricRejectsMalformedAndOversizedValues(t *testing.T) {
	m := Metric{Name: "quality", Direction: "max", Mode: "decimal", MinGain: "0"}
	values := []string{"", " 1", "+1", ".5", "1.", "01", "1e2", "--1", "1.00000000000000000000000000000000000000000000000000000000000000000", "12345678901234567890123456789012345678901234567890123456789012345"}
	for _, value := range values {
		t.Run("reject "+value, func(t *testing.T) {
			rows := []Row{{ID: "case_one", Values: map[string]Pair{"quality": {Before: "0", After: value}}}}
			if _, err := scoreMetric(m, rows, true); err == nil {
				t.Fatalf("scoreMetric() accepted malformed or oversized decimal %q", value)
			}
		})
	}
}
