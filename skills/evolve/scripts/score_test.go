package main

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"reflect"
	"regexp"
	"strings"
	"testing"
	"time"
)

func TestCompareRepeatableImprovement(t *testing.T) {
	got := compareValid(t, `{"direction":"min","min_gain":2,"best":[84,85,84],"candidate":[62,61,62],"checks":{"contract":true,"held_out":true}}`)
	if got.Verdict != "eligible" || gainText(t, got) != "22" {
		t.Fatalf("unexpected result: %+v", got)
	}
}

func TestCompareMaxDirection(t *testing.T) {
	got := compareValid(t, `{"direction":"max","min_gain":2,"best":[7,8],"candidate":[10,11],"checks":{"contract":true}}`)
	if got.Verdict != "eligible" || gainText(t, got) != "2" {
		t.Fatalf("unexpected result: %+v", got)
	}
}

func TestCompareExactDecimalThreshold(t *testing.T) {
	got := compareValid(t, `{"direction":"min","min_gain":0.1,"best":[0.3],"candidate":[0.2],"checks":{"ok":true}}`)
	if got.Verdict != "eligible" || gainText(t, got) != "0.1" {
		t.Fatalf("unexpected result: %+v", got)
	}
}

func TestCompareExactGainAtExponentBounds(t *testing.T) {
	tests := []struct {
		name, input, want string
	}{
		{"positive 999", `{"direction":"max","min_gain":1e999,"best":[1e999],"candidate":[2e999],"checks":{"ok":true}}`, "1" + strings.Repeat("0", 999)},
		{"positive 1000", `{"direction":"max","min_gain":1e1000,"best":[1e1000],"candidate":[2e1000],"checks":{"ok":true}}`, "1" + strings.Repeat("0", 1000)},
		{"negative 999", `{"direction":"min","min_gain":1e-999,"best":[2e-999],"candidate":[1e-999],"checks":{"ok":true}}`, "0." + strings.Repeat("0", 998) + "1"},
		{"negative 1000", `{"direction":"min","min_gain":1e-1000,"best":[2e-1000],"candidate":[1e-1000],"checks":{"ok":true}}`, "0." + strings.Repeat("0", 999) + "1"},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			got := compareValid(t, test.input)
			if got.Verdict != "eligible" || gainText(t, got) != test.want {
				t.Fatalf("unexpected result: verdict=%s, gain has %d bytes, want exact gain %d bytes", got.Verdict, len(gainText(t, got)), len(test.want))
			}
		})
	}
}

func TestCompareRejectsExponentBeyondBounds(t *testing.T) {
	for _, input := range []string{
		`{"direction":"max","min_gain":0,"best":[1e1001],"candidate":[2],"checks":{"ok":true}}`,
		`{"direction":"min","min_gain":0,"best":[2],"candidate":[1e-1001],"checks":{"ok":true}}`,
	} {
		if _, err := compareJSON([]byte(input)); err == nil || !strings.Contains(err.Error(), "exponent must be between") {
			t.Fatalf("expected exponent-bound error, got %v", err)
		}
	}
}

func TestCompareRejectsInvalidUTF8BeforeDecoding(t *testing.T) {
	input := append([]byte(`{"direction":"min","min_gain":0,"best":[1],"candidate":[0],"checks":{"ok`), 0xff)
	input = append(input, []byte(`":true}}`)...)
	if _, err := compareJSON(input); err == nil || !strings.Contains(err.Error(), "valid UTF-8") {
		t.Fatalf("expected UTF-8 error, got %v", err)
	}
}

func TestCompareDoesNotRoundRegressionIntoWin(t *testing.T) {
	got := compareValid(t, `{"direction":"min","min_gain":0,"best":[1.0000000000000000000000000000000000000],"candidate":[1.0000000000000000000000000000000000001],"checks":{"ok":true}}`)
	if got.Verdict != "reject" || gainText(t, got) != "-0.0000000000000000000000000000000000001" {
		t.Fatalf("unexpected result: %+v", got)
	}
}

func TestCompareRejectsOverlappingObservedRanges(t *testing.T) {
	got := compareValid(t, `{"direction":"min","min_gain":0,"best":[10,12],"candidate":[9,10],"checks":{"ok":true}}`)
	if got.Verdict != "reject" || gainText(t, got) != "0" || got.Reason != "observed samples show no strict improvement" {
		t.Fatalf("unexpected result: %+v", got)
	}
}

func TestCompareRejectsFailedCheck(t *testing.T) {
	got := compareValid(t, `{"direction":"max","min_gain":0,"best":[7,8],"candidate":[10,11],"checks":{"held_out":false}}`)
	if got.Verdict != "reject" || gainText(t, got) != "2" || got.Reason != "check failed: held_out" {
		t.Fatalf("unexpected result: %+v", got)
	}
}

func TestRequiredChecksHoldWhenCallerRequirementIsMissing(t *testing.T) {
	got, err := compareJSONWithRequired([]byte(`{"direction":"min","min_gain":0,"best":[100],"candidate":[60],"checks":{"roundtrip":true}}`), []string{"roundtrip", "edge"})
	if err != nil {
		t.Fatal(err)
	}
	if got.Verdict != "hold" || gainText(t, got) != "40" || got.Reason != "required check missing: edge" {
		t.Fatalf("unexpected result: %+v", got)
	}
}

func TestRequiredChecksAllowEmptyObjectForPendingSafeguards(t *testing.T) {
	tests := []struct {
		name, input, wantGain string
		required              []string
		paired                bool
	}{
		{
			name:     "unpaired absolute",
			input:    `{"direction":"min","min_gain":2,"best":[100],"candidate":[60],"checks":{}}`,
			wantGain: "40",
			required: []string{"edge"},
		},
		{
			name:     "paired absolute",
			input:    `{"direction":"max","min_gain":2,"best":{"caseA":3,"caseB":10},"candidate":{"caseA":5,"caseB":13},"checks":{}}`,
			wantGain: "2",
			required: []string{"parity"},
			paired:   true,
		},
		{
			name:     "paired percentage",
			input:    `{"direction":"min","min_gain_percent":10,"best":{"caseA":100,"caseB":200},"candidate":{"caseA":80,"caseB":170},"checks":{}}`,
			wantGain: "20",
			required: []string{"roundtrip"},
			paired:   true,
		},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			got, err := compareJSONWithOptions([]byte(test.input), test.required, test.paired, nil)
			if err != nil {
				t.Fatal(err)
			}
			if got.Verdict != "hold" || gainText(t, got) != test.wantGain || got.Reason != "required check missing: "+test.required[0] {
				t.Fatalf("unexpected result: %+v", got)
			}
		})
	}
}

func TestRequiredChecksKeepKnownGainFailuresRejectedWithEmptyObject(t *testing.T) {
	for _, test := range []struct {
		name, input, wantGain, wantReason string
	}{
		{
			name:       "nonpositive gain",
			input:      `{"direction":"min","min_gain":0,"best":[10],"candidate":[10],"checks":{}}`,
			wantGain:   "0",
			wantReason: "observed samples show no strict improvement",
		},
		{
			name:       "below threshold",
			input:      `{"direction":"min","min_gain":2,"best":[10],"candidate":[9],"checks":{}}`,
			wantGain:   "1",
			wantReason: "observed worst-case gain is below min_gain",
		},
	} {
		t.Run(test.name, func(t *testing.T) {
			got, err := compareJSONWithRequired([]byte(test.input), []string{"edge"})
			if err != nil {
				t.Fatal(err)
			}
			if got.Verdict != "reject" || gainText(t, got) != test.wantGain || got.Reason != test.wantReason {
				t.Fatalf("unexpected result: %+v", got)
			}
		})
	}
}

func TestRequiredChecksStillRejectMissingOrInvalidChecksObject(t *testing.T) {
	for _, test := range []struct{ name, input string }{
		{"omitted", `{"direction":"min","min_gain":0,"best":[10],"candidate":[5]}`},
		{"null", `{"direction":"min","min_gain":0,"best":[10],"candidate":[5],"checks":null}`},
		{"array", `{"direction":"min","min_gain":0,"best":[10],"candidate":[5],"checks":[]}`},
		{"non-boolean member", `{"direction":"min","min_gain":0,"best":[10],"candidate":[5],"checks":{"edge":null}}`},
	} {
		t.Run(test.name, func(t *testing.T) {
			if _, err := compareJSONWithRequired([]byte(test.input), []string{"edge"}); err == nil {
				t.Fatal("expected invalid checks input error")
			}
		})
	}
}

func TestRequiredChecksDoNotMaskKnownFailures(t *testing.T) {
	tests := []struct {
		name, input, wantGain, wantReason string
	}{
		{
			name:       "tie",
			input:      `{"direction":"min","min_gain":0,"best":[10],"candidate":[10],"checks":{"contract":true}}`,
			wantGain:   "0",
			wantReason: "observed samples show no strict improvement",
		},
		{
			name:       "loss",
			input:      `{"direction":"min","min_gain":0,"best":[10],"candidate":[11],"checks":{"contract":true}}`,
			wantGain:   "-1",
			wantReason: "observed samples show no strict improvement",
		},
		{
			name:       "below minimum gain",
			input:      `{"direction":"min","min_gain":2,"best":[10],"candidate":[9],"checks":{"contract":true}}`,
			wantGain:   "1",
			wantReason: "observed worst-case gain is below min_gain",
		},
		{
			name:       "failed supplied check",
			input:      `{"direction":"min","min_gain":0,"best":[10],"candidate":[5],"checks":{"contract":false}}`,
			wantGain:   "5",
			wantReason: "check failed: contract",
		},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			got, err := compareJSONWithRequired([]byte(test.input), []string{"missing"})
			if err != nil {
				t.Fatal(err)
			}
			if got.Verdict != "reject" || gainText(t, got) != test.wantGain || got.Reason != test.wantReason {
				t.Fatalf("unexpected result: %+v", got)
			}
		})
	}
}

func TestRequiredChecksAllowAllPass(t *testing.T) {
	got, err := compareJSONWithRequired([]byte(`{"direction":"min","min_gain":2,"best":[100],"candidate":[60],"checks":{"roundtrip":true,"edge":true}}`), []string{"roundtrip", "edge"})
	if err != nil {
		t.Fatal(err)
	}
	if got.Verdict != "eligible" || gainText(t, got) != "40" {
		t.Fatalf("unexpected result: %+v", got)
	}
}

func TestRequiredFalseCheckRejects(t *testing.T) {
	got, err := compareJSONWithRequired([]byte(`{"direction":"min","min_gain":2,"best":[100],"candidate":[60],"checks":{"roundtrip":true,"edge":false}}`), []string{"roundtrip", "edge"})
	if err != nil {
		t.Fatal(err)
	}
	if got.Verdict != "reject" || got.Reason != "check failed: edge" {
		t.Fatalf("unexpected result: %+v", got)
	}
}

func TestNoRequiredChecksKeepsLegacyBehavior(t *testing.T) {
	got := compareValid(t, `{"direction":"min","min_gain":0,"best":[100],"candidate":[60],"checks":{"roundtrip":true}}`)
	if got.Verdict != "eligible" {
		t.Fatalf("unexpected result: %+v", got)
	}
}

func TestParseRequiredChecks(t *testing.T) {
	got, err := parseRequiredChecks([]string{"--require", "roundtrip", "--require=edge"})
	if err != nil || len(got) != 2 || got[0] != "roundtrip" || got[1] != "edge" {
		t.Fatalf("got %v, %v; want both repeatable requirements", got, err)
	}

	invalid := []struct {
		name string
		args []string
	}{
		{"duplicate requirement", []string{"--require", "edge", "--require", "edge"}},
		{"empty requirement", []string{"--require", ""}},
		{"blank requirement", []string{"--require", "  \t"}},
		{"missing value", []string{"--require"}},
		{"long flag-like value", []string{"--require", "--paired"}},
		{"short flag-like value", []string{"-require", "--paired"}},
		{"invalid UTF-8 requirement", []string{"--require", string([]byte{0xff})}},
		{"unknown flag", []string{"--required", "edge"}},
		{"unexpected positional argument", []string{"edge"}},
	}
	for _, test := range invalid {
		t.Run(test.name, func(t *testing.T) {
			if _, err := parseRequiredChecks(test.args); err == nil {
				t.Fatal("expected invalid command-line arguments")
			}
		})
	}
	if got, err := parseRequiredChecks([]string{"--require=--paired"}); err != nil || len(got) != 1 || got[0] != "--paired" {
		t.Fatalf("explicit flag-like requirement = %v, %v; want [--paired]", got, err)
	}
}

func TestRequiredChecksRejectInvalidInputAndDirectInvalidNames(t *testing.T) {
	if _, err := compareJSONWithRequired([]byte(`{"direction":"min"`), []string{"edge"}); err == nil {
		t.Fatal("expected malformed input error")
	}
	valid := []byte(`{"direction":"min","min_gain":0,"best":[100],"candidate":[60],"checks":{}}`)
	for _, names := range [][]string{{" "}, {"edge", "edge"}, {string([]byte{0xff})}} {
		if _, err := compareJSONWithRequired(valid, names); err == nil {
			t.Fatalf("expected invalid required names error for %q", names)
		}
	}
}

func TestCompareRejectsInvalidInput(t *testing.T) {
	invalid := []struct {
		name string
		json string
	}{
		{"malformed", `{"direction":"min"`},
		{"unknown field", `{"direction":"min","min_gain":0,"best":[1],"candidate":[0],"checks":{"ok":true},"extra":1}`},
		{"case alias", `{"direction":"min","min_gain":0,"best":[1],"candidate":[0],"checks":{"ok":true},"CHECKS":{"bypass":true}}`},
		{"invalid direction", `{"direction":"avg","min_gain":0,"best":[1],"candidate":[0],"checks":{"ok":true}}`},
		{"null score", `{"direction":"min","min_gain":0,"best":[1],"candidate":[null],"checks":{"ok":true}}`},
		{"non-finite score", `{"direction":"min","min_gain":0,"best":[1],"candidate":[NaN],"checks":{"ok":true}}`},
		{"extreme exponent", `{"direction":"min","min_gain":0,"best":[1e1001],"candidate":[0],"checks":{"ok":true}}`},
		{"mismatched samples", `{"direction":"min","min_gain":0,"best":[1,2],"candidate":[0],"checks":{"ok":true}}`},
		{"missing checks", `{"direction":"min","min_gain":0,"best":[1],"candidate":[0]}`},
		{"empty checks", `{"direction":"min","min_gain":0,"best":[1],"candidate":[0],"checks":{}}`},
		{"non-boolean check", `{"direction":"min","min_gain":0,"best":[1],"candidate":[0],"checks":{"ok":1}}`},
		{"duplicate check", `{"direction":"min","min_gain":0,"best":[1],"candidate":[0],"checks":{"ok":true,"ok":false}}`},
	}
	for _, test := range invalid {
		t.Run(test.name, func(t *testing.T) {
			if _, err := compareJSON([]byte(test.json)); err == nil {
				t.Fatal("expected invalid input error")
			}
		})
	}
}

func TestCompareCheckKeyUnicodeSurrogateEscapes(t *testing.T) {
	tests := []struct {
		name, checkMembers, required string
		wantError                    bool
	}{
		{"lone high cannot alias U+FFFD", `"\uD800":true`, "\uFFFD", true},
		{"lone low", `"\uDC00":true`, "\uFFFD", true},
		{"high without low", `"\uD800\u0041":true`, "\uFFFD", true},
		{"low before high", `"\uDC00\uD800":true`, "\uFFFD", true},
		{"valid pair", `"\uD83D\uDE00":true`, "\U0001F600", false},
		{"literal U+FFFD", `"�":true`, "\uFFFD", false},
		{"escaped U+FFFD", `"\uFFFD":true`, "\uFFFD", false},
		{"literal backslash before uD800", `"\\uD800":true`, "\\uD800", false},
		{"surrogate pair duplicates literal non-BMP key", `"\uD83D\uDE00":true,"😀":false`, "\U0001F600", true},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			input := `{"direction":"min","min_gain":0,"best":[10],"candidate":[8],"checks":{` + test.checkMembers + `}}`
			got, err := compareJSONWithRequired([]byte(input), []string{test.required})
			if test.wantError {
				if err == nil {
					t.Fatalf("invalid surrogate key was accepted: %+v", got)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			if got.Verdict != "eligible" || gainText(t, got) != "2" {
				t.Fatalf("unexpected result: %+v", got)
			}
		})
	}
}

func TestScoreJSONNestingDepthLimit(t *testing.T) {
	nestedJSON := func(depth int) []byte {
		return []byte(strings.Repeat("[", depth) + "0" + strings.Repeat("]", depth))
	}
	if err := rejectDuplicateKeys(nestedJSON(32)); err != nil {
		t.Fatalf("32 nested containers should be accepted: %v", err)
	}
	if err := rejectDuplicateKeys(nestedJSON(33)); err == nil || !strings.Contains(err.Error(), "nesting exceeds 32") {
		t.Fatalf("33 nested containers should exceed the depth limit, got %v", err)
	}
}

func TestCompareBoundsInputSize(t *testing.T) {
	if _, err := compareJSON(make([]byte, maxInputBytes+1)); err == nil || !strings.Contains(err.Error(), "exceeds") {
		t.Fatalf("expected input size error, got %v", err)
	}
}

func compareValid(t *testing.T, input string) result {
	t.Helper()
	got, err := compareJSON([]byte(input))
	if err != nil {
		t.Fatal(err)
	}
	return got
}

func gainText(t *testing.T, got result) string {
	t.Helper()
	if len(got.WorstCaseGain) == 0 {
		t.Fatal("missing worst_case_gain")
	}
	return string(got.WorstCaseGain)
}

func TestScreenControls(t *testing.T) {
	for _, trial := range []struct{ name, data, want string }{
		{"baseline as candidate", `{"direction":"min","min_gain":0,"best":[588],"candidate":[588],"checks":{"wire":true}}`, "reject"},
		{"loses required keys", `{"direction":"min","min_gain":147,"best":[588],"candidate":[278],"checks":{"wire":false}}`, "reject"},
		{"meets contract", `{"direction":"min","min_gain":147,"best":[588],"candidate":[324],"checks":{"wire":true,"independent":true}}`, "eligible"},
		{"just short", `{"direction":"min","min_gain":147,"best":[588],"candidate":[442],"checks":{"wire":true}}`, "reject"},
	} {
		t.Run(trial.name, func(t *testing.T) {
			if got := compareValid(t, trial.data); got.Verdict != trial.want {
				t.Fatalf("got %s, want %s", got.Verdict, trial.want)
			}
		})
	}
}

func TestComparePairedUsesExactMinimumDirectedGain(t *testing.T) {
	got := comparePairedValid(t,
		`{"direction":"min","min_gain":1.1,"best":{"case-A.1_b":10.25,"caseB":100},"candidate":{"caseB":80,"case-A.1_b":9.15},"checks":{"contract":true}}`,
		[]string{"case-A.1_b", "caseB"}, nil)
	if got.Verdict != "eligible" || got.Comparison != "paired" || gainText(t, got) != "1.1" {
		t.Fatalf("unexpected paired result: %+v", got)
	}
}

func TestComparePairedMaxDirection(t *testing.T) {
	got := comparePairedValid(t,
		`{"direction":"max","min_gain":2.25,"best":{"caseA":3.25,"caseB":10},"candidate":{"caseB":12.5,"caseA":5.5},"checks":{"contract":true}}`,
		[]string{"caseA", "caseB"}, nil)
	if got.Verdict != "eligible" || got.Comparison != "paired" || gainText(t, got) != "2.25" {
		t.Fatalf("unexpected paired result: %+v", got)
	}
}

func TestComparePairedPercentUsesExactPerCaseGainAndKeepsAbsoluteGain(t *testing.T) {
	got := comparePairedValid(t,
		`{"direction":"min","min_gain_percent":10,"best":{"A":100.01,"B":200},"candidate":{"A":90.01,"B":180},"checks":{"ok":true}}`,
		[]string{"A", "B"}, nil)
	if got.Verdict != "reject" || got.Comparison != "paired" || gainText(t, got) != "10" || got.LimitingPercentCase != "A" || got.NumericOutcome != "flat" {
		t.Fatalf("unexpected exact percentage result: %+v", got)
	}
	encoded, err := json.Marshal(got)
	if err != nil {
		t.Fatal(err)
	}
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(encoded, &fields); err != nil {
		t.Fatal(err)
	}
	if string(fields["limiting_percent_case"]) != `"A"` {
		t.Fatalf("percentage result omitted or changed limiting_percent_case: %s", encoded)
	}
	if string(fields["numeric_outcome"]) != `"flat"` {
		t.Fatalf("percentage result omitted or changed numeric_outcome: %s", encoded)
	}
}

func TestComparePairedPercentNumericOutcomeIgnoresFailedGuards(t *testing.T) {
	for _, test := range []struct {
		name, input, wantOutcome string
	}{
		{
			name:        "larger relative gain meets threshold",
			input:       `{"direction":"min","min_gain_percent":10,"best":{"small":100,"large":1000},"candidate":{"small":80,"large":890},"checks":{"p":false}}`,
			wantOutcome: "better",
		},
		{
			name:        "smaller relative gain misses threshold",
			input:       `{"direction":"min","min_gain_percent":10,"best":{"small":100,"large":1000},"candidate":{"small":80,"large":910},"checks":{"p":false}}`,
			wantOutcome: "flat",
		},
	} {
		t.Run(test.name, func(t *testing.T) {
			got := comparePairedValid(t, test.input, []string{"small", "large"}, nil)
			if got.Verdict != "reject" || got.Reason != "check failed: p" || gainText(t, got) != "20" || got.LimitingPercentCase != "large" || got.NumericOutcome != test.wantOutcome {
				t.Fatalf("failed guard changed or omitted numeric outcome: %+v", got)
			}
		})
	}
}

func TestComparePairedPercentNumericOutcomeAtExactThreshold(t *testing.T) {
	got := comparePairedValid(t,
		`{"direction":"min","min_gain_percent":10,"best":{"a":100},"candidate":{"a":90},"checks":{"ok":true}}`,
		[]string{"a"}, nil)
	if got.Verdict != "eligible" || gainText(t, got) != "10" || got.NumericOutcome != "better" {
		t.Fatalf("exact-threshold gain should be better: %+v", got)
	}
}

func TestComparePairedPercentLimiterCanDifferFromAbsoluteLimiter(t *testing.T) {
	got := comparePairedValid(t,
		`{"direction":"min","min_gain_percent":10,"best":{"large":1000,"small":100},"candidate":{"large":900,"small":89},"checks":{"ok":true}}`,
		[]string{"large", "small"}, nil)
	if got.Verdict != "eligible" || gainText(t, got) != "11" || got.LimitingPercentCase != "large" || got.NumericOutcome != "better" {
		t.Fatalf("unexpected relative limiter result: %+v", got)
	}
}

func TestComparePairedPercentSupportsMaxAndLexicalTieBreak(t *testing.T) {
	got := comparePairedValid(t,
		`{"direction":"max","min_gain_percent":10,"best":{"z":0.3,"a":0.3},"candidate":{"z":0.33,"a":0.33},"checks":{"ok":true}}`,
		[]string{"z", "a"}, nil)
	if got.Verdict != "eligible" || gainText(t, got) != "0.03" || got.LimitingPercentCase != "a" || got.NumericOutcome != "better" {
		t.Fatalf("unexpected max percentage result or tie break: %+v", got)
	}
}

func TestComparePairedPercentZeroThresholdStillRequiresStrictImprovement(t *testing.T) {
	got := comparePairedValid(t,
		`{"direction":"min","min_gain_percent":0,"best":{"a":100,"b":100},"candidate":{"a":100,"b":99},"checks":{"ok":true}}`,
		[]string{"a", "b"}, nil)
	if got.Verdict != "reject" || gainText(t, got) != "0" || got.LimitingPercentCase != "a" || got.NumericOutcome != "flat" {
		t.Fatalf("zero threshold accepted a tied case or lost its limiter: %+v", got)
	}
	if got.Reason != "observed paired cases show no strict improvement" {
		t.Fatalf("zero threshold changed strict-improvement precedence: %+v", got)
	}
}

func TestComparePairedPercentNumericOutcomeMarksLossWorse(t *testing.T) {
	got := comparePairedValid(t,
		`{"direction":"min","min_gain_percent":0,"best":{"a":100},"candidate":{"a":101},"checks":{"ok":true}}`,
		[]string{"a"}, nil)
	if got.Verdict != "reject" || gainText(t, got) != "-1" || got.NumericOutcome != "worse" {
		t.Fatalf("negative percentage gain should be worse: %+v", got)
	}
}

func TestNumericOutcomeOmittedOutsideValidPercentageComparison(t *testing.T) {
	absolute := compareValid(t, `{"direction":"min","min_gain":1,"best":[10],"candidate":[8],"checks":{"ok":true}}`)
	if absolute.NumericOutcome != "" {
		t.Fatalf("absolute comparison unexpectedly has a numeric outcome: %+v", absolute)
	}

	invalid, err := compareJSONWithOptions(
		[]byte(`{"direction":"min","min_gain_percent":10,"best":{"a":0},"candidate":{"a":-1},"checks":{"ok":true}}`),
		nil, true, nil)
	if err == nil || invalid.NumericOutcome != "" {
		t.Fatalf("invalid percentage input returned an outcome: result=%+v err=%v", invalid, err)
	}

	for _, value := range []result{absolute, invalid} {
		encoded, err := json.Marshal(value)
		if err != nil {
			t.Fatal(err)
		}
		var fields map[string]json.RawMessage
		if err := json.Unmarshal(encoded, &fields); err != nil {
			t.Fatal(err)
		}
		if _, exists := fields["numeric_outcome"]; exists {
			t.Fatalf("nonpercentage or invalid output unexpectedly contains numeric_outcome: %s", encoded)
		}
	}
}

func TestComparePairedPercentValidation(t *testing.T) {
	for _, test := range []struct {
		name   string
		input  string
		paired bool
	}{
		{
			name:   "percentage requires paired mode",
			input:  `{"direction":"min","min_gain_percent":10,"best":[10],"candidate":[9],"checks":{"ok":true}}`,
			paired: false,
		},
		{
			name:   "absolute and percentage thresholds are exclusive",
			input:  `{"direction":"min","min_gain":1,"min_gain_percent":10,"best":{"a":10},"candidate":{"a":9},"checks":{"ok":true}}`,
			paired: true,
		},
		{
			name:   "percentage threshold is nonnegative",
			input:  `{"direction":"min","min_gain_percent":-0.1,"best":{"a":10},"candidate":{"a":9},"checks":{"ok":true}}`,
			paired: true,
		},
		{
			name:   "one threshold remains required",
			input:  `{"direction":"min","best":{"a":10},"candidate":{"a":9},"checks":{"ok":true}}`,
			paired: true,
		},
		{
			name:   "best values must be positive",
			input:  `{"direction":"min","min_gain_percent":10,"best":{"a":0},"candidate":{"a":-1},"checks":{"ok":true}}`,
			paired: true,
		},
		{
			name:   "negative best values are invalid",
			input:  `{"direction":"max","min_gain_percent":10,"best":{"a":-1},"candidate":{"a":0},"checks":{"ok":true}}`,
			paired: true,
		},
	} {
		t.Run(test.name, func(t *testing.T) {
			if _, err := compareJSONWithOptions([]byte(test.input), nil, test.paired, nil); err == nil {
				t.Fatal("expected percentage-mode validation error")
			}
		})
	}
}

func TestMissingThresholdExplainsAvailableModes(t *testing.T) {
	const input = `{"direction":"min","best":{"a":10},"candidate":{"a":9},"checks":{"ok":true}}`
	for _, paired := range []bool{false, true} {
		_, err := compareJSONWithOptions([]byte(input), nil, paired, nil)
		if err == nil || !strings.Contains(err.Error(), "min_gain") || strings.Contains(err.Error(), "min_gain_percent") != paired {
			t.Fatalf("missing threshold for paired=%v should list only supported modes, got %v", paired, err)
		}
	}
}

func TestComparePairedPercentPreservesCheckPrecedence(t *testing.T) {
	falseCheck, err := compareJSONWithOptions(
		[]byte(`{"direction":"min","min_gain_percent":0,"best":{"a":10},"candidate":{"a":9},"checks":{"gate":false}}`),
		[]string{"gate", "missing"}, true, []string{"a"})
	if err != nil {
		t.Fatal(err)
	}
	if falseCheck.Verdict != "reject" || falseCheck.Reason != "check failed: gate" {
		t.Fatalf("false check must reject before missing required check can hold: %+v", falseCheck)
	}

	belowThreshold, err := compareJSONWithOptions(
		[]byte(`{"direction":"min","min_gain_percent":10,"best":{"a":100.01},"candidate":{"a":90.01},"checks":{"gate":true}}`),
		[]string{"missing"}, true, []string{"a"})
	if err != nil {
		t.Fatal(err)
	}
	if belowThreshold.Verdict != "reject" || belowThreshold.Reason != "observed worst paired-case percentage gain is below min_gain_percent" {
		t.Fatalf("below-threshold percentage gain must reject before missing required check can hold: %+v", belowThreshold)
	}

	hold, err := compareJSONWithOptions(
		[]byte(`{"direction":"min","min_gain_percent":10,"best":{"a":10},"candidate":{"a":9},"checks":{"gate":true}}`),
		[]string{"missing"}, true, []string{"a"})
	if err != nil {
		t.Fatal(err)
	}
	if hold.Verdict != "hold" || hold.Reason != "required check missing: missing" || hold.NumericOutcome != "better" {
		t.Fatalf("qualifying percentage gain with a missing required check should hold: %+v", hold)
	}
}

func TestComparePairedRejectsRegressionsAndBelowMinimumGain(t *testing.T) {
	for _, test := range []struct {
		name, input, wantGain, wantReason string
	}{
		{
			name:       "regression",
			input:      `{"direction":"min","min_gain":0,"best":{"a":10},"candidate":{"a":11},"checks":{"ok":true}}`,
			wantGain:   "-1",
			wantReason: "observed paired cases show no strict improvement",
		},
		{
			name:       "below minimum",
			input:      `{"direction":"min","min_gain":1.01,"best":{"a":10},"candidate":{"a":9},"checks":{"ok":true}}`,
			wantGain:   "1",
			wantReason: "observed worst paired-case gain is below min_gain",
		},
	} {
		t.Run(test.name, func(t *testing.T) {
			got, err := compareJSONWithOptions([]byte(test.input), nil, true, []string{"a"})
			if err != nil {
				t.Fatal(err)
			}
			if got.Verdict != "reject" || got.Comparison != "paired" || gainText(t, got) != test.wantGain || got.Reason != test.wantReason {
				t.Fatalf("unexpected result: %+v", got)
			}
		})
	}
}

func TestComparePairedRequiresIdenticalLabelsAndExactPlan(t *testing.T) {
	invalid := []struct {
		name     string
		input    string
		expected []string
	}{
		{
			name:     "missing candidate label",
			input:    `{"direction":"min","min_gain":0,"best":{"a":10,"b":20},"candidate":{"a":9},"checks":{"ok":true}}`,
			expected: nil,
		},
		{
			name:     "planned label missing on both sides",
			input:    `{"direction":"min","min_gain":0,"best":{"a":10},"candidate":{"a":9},"checks":{"ok":true}}`,
			expected: []string{"a", "planned"},
		},
		{
			name:     "planned label missing from candidate",
			input:    `{"direction":"min","min_gain":0,"best":{"a":10,"planned":20},"candidate":{"a":9},"checks":{"ok":true}}`,
			expected: []string{"a", "planned"},
		},
		{
			name:     "planned label missing from best",
			input:    `{"direction":"min","min_gain":0,"best":{"a":10},"candidate":{"a":9,"planned":19},"checks":{"ok":true}}`,
			expected: []string{"a", "planned"},
		},
	}
	for _, test := range invalid {
		t.Run(test.name, func(t *testing.T) {
			if _, err := compareJSONWithOptions([]byte(test.input), nil, true, test.expected); err == nil {
				t.Fatal("expected paired case label or plan error")
			}
		})
	}
}

func TestComparePairedRejectsDuplicateAndMalformedInput(t *testing.T) {
	for _, test := range []struct {
		name   string
		input  string
		paired bool
	}{
		{
			"duplicate best key",
			`{"direction":"min","min_gain":0,"best":{"a":10,"a":11},"candidate":{"a":9},"checks":{"ok":true}}`,
			true,
		},
		{
			"malformed JSON",
			`{"direction":"min","min_gain":0,"best":{"a":10},"candidate":{"a":9},"checks":{"ok":true}`,
			true,
		},
		{
			"array scores in paired mode",
			`{"direction":"min","min_gain":0,"best":[10],"candidate":[9],"checks":{"ok":true}}`,
			true,
		},
		{
			"object scores in legacy mode",
			`{"direction":"min","min_gain":0,"best":{"a":10},"candidate":{"a":9},"checks":{"ok":true}}`,
			false,
		},
	} {
		t.Run(test.name, func(t *testing.T) {
			if _, err := compareJSONWithOptions([]byte(test.input), nil, test.paired, nil); err == nil {
				t.Fatal("expected invalid paired input error")
			}
		})
	}
}

func TestComparePairedCaseIDSyntaxAndLength(t *testing.T) {
	validID := strings.Repeat("a", 64)
	valid := `{"direction":"min","min_gain":1,"best":{"` + validID + `":10},"candidate":{"` + validID + `":9},"checks":{"ok":true}}`
	if got := comparePairedValid(t, valid, []string{validID}, nil); got.Verdict != "eligible" || gainText(t, got) != "1" {
		t.Fatalf("64-character case ID should be accepted: %+v", got)
	}

	for _, id := range []string{"_bad", "bad id", strings.Repeat("a", 65)} {
		input := `{"direction":"min","min_gain":0,"best":{"` + id + `":10},"candidate":{"` + id + `":9},"checks":{"ok":true}}`
		if _, err := compareJSONWithOptions([]byte(input), nil, true, nil); err == nil {
			t.Errorf("expected invalid case ID %q to be rejected", id)
		}
	}
}

func TestComparePairedPreservesRequiredCheckPriority(t *testing.T) {
	falseCheck, err := compareJSONWithOptions(
		[]byte(`{"direction":"min","min_gain":0,"best":{"a":10},"candidate":{"a":9},"checks":{"gate":false}}`),
		[]string{"gate", "missing"}, true, []string{"a"})
	if err != nil {
		t.Fatal(err)
	}
	if falseCheck.Verdict != "reject" || falseCheck.Reason != "check failed: gate" {
		t.Fatalf("false check must reject before missing required check can hold: %+v", falseCheck)
	}

	hold, err := compareJSONWithOptions(
		[]byte(`{"direction":"min","min_gain":0,"best":{"a":10},"candidate":{"a":9},"checks":{"gate":true}}`),
		[]string{"missing"}, true, []string{"a"})
	if err != nil {
		t.Fatal(err)
	}
	if hold.Verdict != "hold" || hold.Reason != "required check missing: missing" {
		t.Fatalf("missing required check should hold after paired gain passes: %+v", hold)
	}
}

func TestParseScoreFlagsForPairedMode(t *testing.T) {
	got, err := parseScoreFlags([]string{"--paired", "--expect", "caseB", "--require", "wire", "--expect=caseA"})
	if err != nil {
		t.Fatal(err)
	}
	if !got.paired || len(got.expectedCaseIDs) != 2 || got.expectedCaseIDs[0] != "caseB" || got.expectedCaseIDs[1] != "caseA" || len(got.requiredChecks) != 1 || got.requiredChecks[0] != "wire" {
		t.Fatalf("unexpected parsed score options: %+v", got)
	}

	invalid := []struct {
		name string
		args []string
	}{
		{"expect without paired", []string{"--expect", "caseA"}},
		{"missing expected ID", []string{"--paired", "--expect"}},
		{"invalid expected ID", []string{"--paired", "--expect", "bad id"}},
		{"duplicate expected ID", []string{"--paired", "--expect", "caseA", "--expect", "caseA"}},
		{"unknown flag", []string{"--unknown"}},
		{"unexpected positional argument", []string{"--paired", "caseA"}},
	}
	for _, test := range invalid {
		t.Run(test.name, func(t *testing.T) {
			if _, err := parseScoreFlags(test.args); err == nil {
				t.Fatal("expected invalid command-line arguments")
			}
		})
	}
}

func TestComparePooledRateUsesWeightedExactRates(t *testing.T) {
	input := []byte(`{"direction":"min","min_gain_points":2,"best":{"small":{"events":9,"total":10},"large":{"events":11,"total":90}},"candidate":{"small":{"events":10,"total":10},"large":{"events":8,"total":90}},"checks":{"parity":true}}`)
	options := scoreOptions{pooledRate: true, expectedCaseIDs: []string{"small", "large"}, requiredChecks: []string{"parity"}}
	got, err := compareScore(input, options)
	if err != nil {
		t.Fatal(err)
	}
	if got.Verdict != "eligible" || got.Comparison != "pooled-rate" || string(got.WorstCaseGain) != "null" || got.PooledGainPoints != "2" || got.PooledGainPercent != "" || got.NumericOutcome != "better" {
		t.Fatalf("unexpected pooled point result: %+v", got)
	}

	// The small case regresses from 90% to 100%, while the larger case improves.
	// Pooled mode reports the combined 20% to 18% rate change (2 points).
	relativeInput := strings.Replace(string(input), `"min_gain_points":2`, `"min_gain_percent":10`, 1)
	relative, err := compareScore([]byte(relativeInput), options)
	if err != nil {
		t.Fatal(err)
	}
	if relative.Verdict != "eligible" || relative.PooledGainPoints != "2" || relative.PooledGainPercent != "10" || relative.NumericOutcome != "better" {
		t.Fatalf("unexpected pooled relative result: %+v", relative)
	}

	maxInput := strings.Replace(string(input), `"direction":"min"`, `"direction":"max"`, 1)
	maxResult, err := compareScore([]byte(maxInput), options)
	if err != nil {
		t.Fatal(err)
	}
	if maxResult.Verdict != "reject" || maxResult.PooledGainPoints != "-2" || maxResult.NumericOutcome != "worse" {
		t.Fatalf("max direction did not reverse pooled gain: %+v", maxResult)
	}
}

func TestComparePooledRateRejectsInvalidCountsAndPlans(t *testing.T) {
	validOptions := scoreOptions{pooledRate: true, expectedCaseIDs: []string{"a", "b"}}
	valid := `{"direction":"max","min_gain_points":0,"best":{"a":{"events":1,"total":10},"b":{"events":2,"total":20}},"candidate":{"a":{"events":2,"total":10},"b":{"events":3,"total":20}},"checks":{"ok":true}}`
	cases := []struct {
		name, input, wantError string
	}{
		{"changed case total", strings.Replace(valid, `"total":10`, `"total":11`, 1), "totals must match"},
		{"events exceed total", strings.Replace(valid, `"events":1`, `"events":11`, 1), "events must be <= total"},
		{"zero total", strings.Replace(valid, `"total":10`, `"total":0`, 1), "total must be > 0"},
		{"fractional event count", strings.Replace(valid, `"events":1`, `"events":1.0`, 1), "unsigned integer JSON token"},
		{"expected IDs do not match", strings.ReplaceAll(valid, `"b":`, `"c":`), "exactly match the --expect set"},
		{"missing threshold", strings.Replace(valid, `,"min_gain_points":0`, ``, 1), "exactly one of min_gain_points or min_gain_percent"},
		{"both thresholds", strings.Replace(valid, `,"min_gain_points":0`, `,"min_gain_points":0,"min_gain_percent":0`, 1), "exactly one of min_gain_points or min_gain_percent"},
	}
	for _, test := range cases {
		t.Run(test.name, func(t *testing.T) {
			_, err := compareScore([]byte(test.input), validOptions)
			if err == nil || !strings.Contains(err.Error(), test.wantError) {
				t.Fatalf("compareScore() error = %v, want substring %q", err, test.wantError)
			}
		})
	}
}

func TestParseScoreFlagsForPooledRate(t *testing.T) {
	got, err := parseScoreFlags([]string{"--pooled-rate", "--expect", "small", "--expect=large", "--require", "parity"})
	if err != nil {
		t.Fatal(err)
	}
	if !got.pooledRate || got.paired || len(got.expectedCaseIDs) != 2 || got.expectedCaseIDs[0] != "small" || got.expectedCaseIDs[1] != "large" || len(got.requiredChecks) != 1 || got.requiredChecks[0] != "parity" {
		t.Fatalf("unexpected pooled score options: %+v", got)
	}
	for _, args := range [][]string{
		{"--pooled-rate"},
		{"--pooled-rate", "--paired", "--expect", "small"},
		{"--expect", "small"},
		{"--pooled-rate", "--expect", "small", "--expect", "small"},
		{"--pooled-rate", "--expect", "bad id"},
	} {
		if _, err := parseScoreFlags(args); err == nil {
			t.Errorf("parseScoreFlags(%q) unexpectedly succeeded", args)
		}
	}
}

func TestRunGuidePooledRateExampleThroughCLI(t *testing.T) {
	data, err := os.ReadFile("../references/run.md")
	if err != nil {
		t.Fatal(err)
	}
	document := strings.ReplaceAll(string(data), "\r\n", "\n")
	section := regexp.MustCompile(`(?ms)^### Pooled rate screen[ \t]*\n(.*?)(?:^#{1,3}[ \t]|\z)`).FindStringSubmatch(document)
	if len(section) != 2 {
		t.Fatal("pooled rate screen section not found in run guide")
	}
	blocks := regexp.MustCompile("(?ms)^```powershell\\n(.*?)^```[ \\t]*$").FindAllStringSubmatch(section[1], -1)
	if len(blocks) != 1 {
		t.Fatalf("found %d pooled PowerShell examples, want exactly one", len(blocks))
	}
	example := regexp.MustCompile(`(?ms)^@'\n(.*?)\n'@ \| go run \.\/scripts\/score\.go(.*)$`).FindStringSubmatch(strings.TrimSpace(blocks[0][1]))
	if len(example) != 3 {
		t.Fatalf("pooled example must pipe one JSON here-string to the shipped CLI; got %q", blocks[0][1])
	}
	args := strings.Fields(example[2])
	options, err := parseScoreFlags(args)
	if err != nil || !options.pooledRate || options.paired {
		t.Fatalf("pooled example flags %q: options=%+v error=%v", args, options, err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	commandArgs := append([]string{"run", "./score.go"}, args...)
	cmd := exec.CommandContext(ctx, "go", commandArgs...)
	cmd.Stdin = strings.NewReader(example[1])
	var stdout, stderr strings.Builder
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	err = cmd.Run()
	if errors.Is(ctx.Err(), context.DeadlineExceeded) {
		t.Fatal("pooled CLI example timed out after 30 seconds")
	}
	if err != nil {
		t.Fatalf("run pooled CLI example: %v; stderr: %s", err, stderr.String())
	}
	var got result
	if err := json.Unmarshal([]byte(stdout.String()), &got); err != nil {
		t.Fatalf("decode pooled CLI JSON %q: %v", stdout.String(), err)
	}
	if got.Verdict != "eligible" || got.Comparison != "pooled-rate" || string(got.WorstCaseGain) != "null" || got.PooledGainPoints != "2" || got.NumericOutcome != "better" {
		t.Fatalf("pooled CLI result = %+v", got)
	}
}

func TestRunGuideNumericPowerShellScoreExamples(t *testing.T) {
	data, err := os.ReadFile("../references/run.md")
	if err != nil {
		t.Fatal(err)
	}
	document := strings.ReplaceAll(string(data), "\r\n", "\n")
	section := regexp.MustCompile(`(?ms)^### Numeric screen[ \t]*\n(.*?)(?:^#{1,3}[ \t]|\z)`).FindStringSubmatch(document)
	if len(section) != 2 {
		t.Fatal("numeric screen section not found in run guide")
	}
	blocks := regexp.MustCompile("(?ms)^```powershell\\n(.*?)^```[ \\t]*$").FindAllStringSubmatch(section[1], -1)
	command := regexp.MustCompile(`(?m)^[ \t]*'(\{[^'\r\n]*\})'[ \t]*\|[ \t]*go run[ \t]+\./scripts/score\.go(?:[ \t]+(.*))?[ \t]*$`)
	wantOptions := map[string]scoreOptions{
		"unpaired absolute": {requiredChecks: []string{"contract", "held_out"}},
		"paired absolute":   {requiredChecks: []string{"parity"}, paired: true, expectedCaseIDs: []string{"light-1", "heavy-1"}},
		"paired percent":    {requiredChecks: []string{"ok"}, paired: true, expectedCaseIDs: []string{"A", "B"}},
	}
	wantResults := map[string]struct {
		verdict, gain, limitingCase string
	}{
		"unpaired absolute": {verdict: "eligible", gain: "22"},
		"paired absolute":   {verdict: "eligible", gain: "15"},
		"paired percent":    {verdict: "reject", gain: "10", limitingCase: "A"},
	}
	found := make(map[string]int)
	for _, block := range blocks {
		for _, match := range command.FindAllStringSubmatch(block[1], -1) {
			args := strings.Fields(match[2])
			options, err := parseScoreFlags(args)
			if err != nil {
				t.Fatalf("score flags %q: %v", args, err)
			}
			var fields map[string]json.RawMessage
			if err := json.Unmarshal([]byte(match[1]), &fields); err != nil {
				t.Fatalf("decode scorer example: %v", err)
			}
			mode := "unpaired absolute"
			if options.paired {
				mode = "paired absolute"
			}
			if _, hasPercentThreshold := fields["min_gain_percent"]; hasPercentThreshold {
				if !options.paired {
					t.Fatal("percentage scorer example must use --paired")
				}
				mode = "paired percent"
			}
			want, ok := wantOptions[mode]
			if !ok || found[mode] > 0 {
				t.Fatalf("unexpected or duplicate scorer example mode %q", mode)
			}
			found[mode]++
			if !reflect.DeepEqual(options, want) {
				t.Errorf("parsed options = %+v, want %+v", options, want)
				continue
			}
			got, err := compareJSONWithOptions([]byte(match[1]), options.requiredChecks, options.paired, options.expectedCaseIDs)
			if err != nil {
				t.Fatalf("compare guide example: %v", err)
			}
			wantResult := wantResults[mode]
			if got.Verdict != wantResult.verdict || gainText(t, got) != wantResult.gain || got.LimitingPercentCase != wantResult.limitingCase {
				t.Errorf("got verdict %s, gain %s, limiting case %q; want verdict %s, gain %s, limiting case %q",
					got.Verdict, gainText(t, got), got.LimitingPercentCase,
					wantResult.verdict, wantResult.gain, wantResult.limitingCase)
			}
		}
	}
	for mode := range wantOptions {
		if found[mode] != 1 {
			t.Fatalf("found scorer examples by mode %v, want one %q example", found, mode)
		}
	}
}

func TestLegacyOutputRemainsUnpaired(t *testing.T) {
	got := compareValid(t, `{"direction":"min","min_gain":0,"best":[100],"candidate":[60],"checks":{"ok":true}}`)
	if got.Comparison != "" {
		t.Fatalf("legacy result unexpectedly identifies paired comparison: %+v", got)
	}
	encoded, err := json.Marshal(got)
	if err != nil {
		t.Fatal(err)
	}
	want := `{"verdict":"eligible","worst_case_gain":40,"reason":"observed worst-case gain meets min_gain and all supplied checks pass"}`
	if string(encoded) != want {
		t.Fatalf("legacy JSON output changed: got %s, want %s", encoded, want)
	}
}

func TestPairedDiagnosticsAreStableWithMultipleCaseIDFailures(t *testing.T) {
	for _, test := range []struct {
		name, input, wantError string
	}{
		{
			name:      "multiple invalid IDs",
			input:     `{"direction":"min","min_gain":0,"best":{"_bad":1,"!bad":2},"candidate":{"_bad":0,"!bad":1},"checks":{"ok":true}}`,
			wantError: `best has invalid case ID "!bad"`,
		},
		{
			name:      "multiple labels missing from candidate",
			input:     `{"direction":"min","min_gain":0,"best":{"c":3,"a":1},"candidate":{"d":2,"b":4},"checks":{"ok":true}}`,
			wantError: `candidate is missing paired case "a"`,
		},
	} {
		t.Run(test.name, func(t *testing.T) {
			for attempt := 0; attempt < 32; attempt++ {
				if _, err := compareJSONWithOptions([]byte(test.input), nil, true, nil); err == nil || err.Error() != test.wantError {
					t.Fatalf("attempt %d: got error %v, want %q", attempt+1, err, test.wantError)
				}
			}
		})
	}
}

func comparePairedValid(t *testing.T, input string, expected, required []string) result {
	t.Helper()
	got, err := compareJSONWithOptions([]byte(input), required, true, expected)
	if err != nil {
		t.Fatal(err)
	}
	return got
}

func TestEvidenceRequirements(t *testing.T) {
	const prefix = `{"direction":"min","min_gain":1,"best":[4],"candidate":[2],"checks":{"other":true},"required_evidence":`
	for _, bad := range []string{`null`, `[]`, `["other"]`, `["run_outcome","run_outcome"]`, `"run_outcome"`} {
		if _, err := compareJSON([]byte(prefix + bad + "}")); err == nil {
			t.Errorf("accepted %s", bad)
		}
	}
	got, err := compareJSONWithRequired([]byte(prefix+`["run_outcome"]}`), []string{"run_outcome"})
	if err != nil || got.Verdict != "hold" {
		t.Fatalf("explicit and embedded requirement: %v %v", got, err)
	}
}

func TestEvidenceAllScoringModes(t *testing.T) {
	for _, tc := range []struct {
		name, metrics string
		options       scoreOptions
	}{
		{"basic", `"min_gain":1,"best":[10],"candidate":[8]`, scoreOptions{}},
		{"paired", `"min_gain_percent":10,"best":{"trip":10},"candidate":{"trip":8}`, scoreOptions{paired: true, expectedCaseIDs: []string{"trip"}}},
		{"pooled", `"min_gain_points":1,"best":{"trip":{"events":4,"total":10}},"candidate":{"trip":{"events":2,"total":10}}`, scoreOptions{pooledRate: true, expectedCaseIDs: []string{"trip"}}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			for _, e := range []struct{ checks, want string }{
				{`{}`, "hold"},
				{`{"run_outcome":true}`, "hold"},
				{`{"artifact_identity":false}`, "reject"},
				{`{"artifact_identity":true,"run_outcome":true}`, "eligible"},
			} {
				input := `{"direction":"min",` + tc.metrics + `,"required_evidence":["run_outcome","artifact_identity"],"checks":` + e.checks + `}`
				got, err := compareScore([]byte(input), tc.options)
				if err != nil || got.Verdict != e.want {
					t.Errorf("%s: want %s, got %+v %v", e.checks, e.want, got, err)
				}
			}
		})
	}
}
