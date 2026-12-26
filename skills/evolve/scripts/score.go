package main

import (
	"bytes"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"math/big"
	"os"
	"sort"
	"strconv"
	"strings"
	"unicode/utf8"
)

const (
	maxInputBytes  = 1 << 20
	maxNumberBytes = 256
	maxExponent    = 1000
	maxJSONDepth   = 32
)

type decimal struct {
	value *big.Rat
	scale int
}

type result struct {
	Verdict             string          `json:"verdict"`
	WorstCaseGain       json.RawMessage `json:"worst_case_gain"`
	Reason              string          `json:"reason"`
	Comparison          string          `json:"comparison,omitempty"`
	LimitingPercentCase string          `json:"limiting_percent_case,omitempty"`
	NumericOutcome      string          `json:"numeric_outcome,omitempty"`
	PooledGainPoints    string          `json:"pooled_gain_points,omitempty"`
	PooledGainPercent   string          `json:"pooled_gain_percent,omitempty"`
}

func compareJSON(data []byte) (result, error) {
	return compareJSONWithRequired(data, nil)
}

func compareJSONWithRequired(data []byte, requiredChecks []string) (result, error) {
	return compareJSONWithOptions(data, requiredChecks, false, nil)
}

func compareJSONWithOptions(data []byte, requiredChecks []string, paired bool, expectedCaseIDs []string) (result, error) {
	return compareScore(data, scoreOptions{
		requiredChecks:  requiredChecks,
		paired:          paired,
		expectedCaseIDs: expectedCaseIDs,
	})
}

func compareScore(data []byte, options scoreOptions) (result, error) {
	requiredChecks := options.requiredChecks
	paired := options.paired
	expectedCaseIDs := options.expectedCaseIDs
	if err := validateRequiredChecks(requiredChecks); err != nil {
		return result{}, err
	}
	if err := validateExpectedCaseIDs(expectedCaseIDs); err != nil {
		return result{}, err
	}
	if paired && options.pooledRate {
		return result{}, fmt.Errorf("--paired and --pooled-rate are mutually exclusive")
	}
	if len(expectedCaseIDs) > 0 && !paired && !options.pooledRate {
		return result{}, fmt.Errorf("--expect is only valid with --paired")
	}
	if options.pooledRate && len(expectedCaseIDs) == 0 {
		return result{}, fmt.Errorf("--pooled-rate requires at least one --expect ID")
	}
	if len(data) > maxInputBytes {
		return result{}, fmt.Errorf("input exceeds %d bytes", maxInputBytes)
	}
	if !utf8.Valid(data) {
		return result{}, fmt.Errorf("input must be valid UTF-8")
	}
	if err := rejectUnpairedSurrogateEscapes(data); err != nil {
		return result{}, err
	}
	if err := rejectDuplicateKeys(data); err != nil {
		return result{}, err
	}

	var fields map[string]json.RawMessage
	if err := json.Unmarshal(data, &fields); err != nil || fields == nil {
		return result{}, fmt.Errorf("input must be a JSON object")
	}
	for name := range fields {
		switch name {
		case "min_gain_points":
			if !options.pooledRate {
				return result{}, fmt.Errorf("unknown or incorrectly cased field %q", name)
			}
		case "direction", "min_gain", "min_gain_percent", "best", "candidate", "checks", "required_evidence":
		default:
			return result{}, fmt.Errorf("unknown or incorrectly cased field %q", name)
		}
	}

	if raw, ok := fields["required_evidence"]; ok {
		var evidence []string
		if json.Unmarshal(raw, &evidence) != nil || len(evidence) == 0 || validateRequiredChecks(evidence) != nil {
			return result{}, fmt.Errorf("invalid required_evidence")
		}
		for _, name := range evidence {
			if name != "artifact_identity" && name != "run_outcome" {
				return result{}, fmt.Errorf("unknown evidence check %q", name)
			}
			present := false
			for _, existing := range requiredChecks {
				if existing == name {
					present = true
					break
				}
			}
			if !present {
				requiredChecks = append(requiredChecks, name)
			}
		}
		options.requiredChecks = requiredChecks
	}
	direction, err := decodeString("direction", fields["direction"])
	if err != nil {
		return result{}, err
	}
	if direction != "min" && direction != "max" {
		return result{}, fmt.Errorf("invalid direction %q: expected min or max", direction)
	}
	_, hasMinGain := fields["min_gain"]
	percentRaw, hasMinGainPercent := fields["min_gain_percent"]
	pointsRaw, hasMinGainPoints := fields["min_gain_points"]
	if options.pooledRate {
		if hasMinGain {
			return result{}, fmt.Errorf("min_gain is not valid with --pooled-rate; use min_gain_points")
		}
		if hasMinGainPoints == hasMinGainPercent {
			return result{}, fmt.Errorf("pooled-rate scores require exactly one of min_gain_points or min_gain_percent")
		}
		minimumName, minimumRaw := "min_gain_points", pointsRaw
		if hasMinGainPercent {
			minimumName, minimumRaw = "min_gain_percent", percentRaw
		}
		minimum, err := decodeNumber(minimumName, minimumRaw)
		if err != nil {
			return result{}, err
		}
		if minimum.value.Sign() < 0 {
			return result{}, fmt.Errorf("%s must be >= 0", minimumName)
		}
		return comparePooledRate(fields, direction, options, hasMinGainPercent, minimum)
	}
	if hasMinGain && hasMinGainPercent {
		return result{}, fmt.Errorf("min_gain and min_gain_percent are mutually exclusive")
	}
	if paired && !hasMinGain && !hasMinGainPercent {
		return result{}, fmt.Errorf("paired scores require exactly one of min_gain or min_gain_percent")
	}
	if hasMinGainPercent && !paired {
		return result{}, fmt.Errorf("min_gain_percent is only valid with --paired")
	}
	minimumName, minimumRaw := "min_gain", fields["min_gain"]
	if hasMinGainPercent {
		minimumName, minimumRaw = "min_gain_percent", percentRaw
	}
	minimum, err := decodeNumber(minimumName, minimumRaw)
	if err != nil {
		return result{}, err
	}
	if minimum.value.Sign() < 0 {
		return result{}, fmt.Errorf("%s must be >= 0", minimumName)
	}
	var gain *big.Rat
	var gainScale int
	var worstPercentGain *big.Rat
	var limitingPercentCase string
	if paired {
		best, err := decodePairedScores("best", fields["best"])
		if err != nil {
			return result{}, err
		}
		candidate, err := decodePairedScores("candidate", fields["candidate"])
		if err != nil {
			return result{}, err
		}
		caseIDs, err := matchingCaseIDs(best, candidate, expectedCaseIDs)
		if err != nil {
			return result{}, err
		}
		gain, gainScale = worstPairedGain(direction, best, candidate, caseIDs)
		if hasMinGainPercent {
			worstPercentGain, limitingPercentCase, err = worstPairedPercentGain(direction, best, candidate, caseIDs)
			if err != nil {
				return result{}, err
			}
		}
	} else {
		best, err := decodeScores("best", fields["best"])
		if err != nil {
			return result{}, err
		}
		candidate, err := decodeScores("candidate", fields["candidate"])
		if err != nil {
			return result{}, err
		}
		if len(best) != len(candidate) {
			return result{}, fmt.Errorf("best and candidate must have the same sample count")
		}
		gain, gainScale = crossRangeGain(direction, best, candidate)
	}
	checks, err := decodeChecks(fields["checks"], len(requiredChecks) > 0)
	if err != nil {
		return result{}, err
	}
	out := result{Verdict: "reject", WorstCaseGain: json.RawMessage(formatDecimal(gain, gainScale))}
	if paired {
		out.Comparison = "paired"
	}
	if hasMinGainPercent {
		out.LimitingPercentCase = limitingPercentCase
		switch {
		case worstPercentGain.Sign() < 0:
			out.NumericOutcome = "worse"
		case worstPercentGain.Sign() > 0 && worstPercentGain.Cmp(minimum.value) >= 0:
			out.NumericOutcome = "better"
		default:
			out.NumericOutcome = "flat"
		}
	}

	checkNames := make([]string, 0, len(checks))
	for name := range checks {
		checkNames = append(checkNames, name)
	}
	sort.Strings(checkNames)
	for _, name := range checkNames {
		if !checks[name] {
			out.Reason = fmt.Sprintf("check failed: %s", name)
			return out, nil
		}
	}
	if gain.Sign() <= 0 {
		if paired {
			out.Reason = "observed paired cases show no strict improvement"
		} else {
			out.Reason = "observed samples show no strict improvement"
		}
		return out, nil
	}
	if hasMinGainPercent {
		if worstPercentGain.Cmp(minimum.value) < 0 {
			out.Reason = "observed worst paired-case percentage gain is below min_gain_percent"
			return out, nil
		}
	} else {
		if gain.Cmp(minimum.value) < 0 {
			if paired {
				out.Reason = "observed worst paired-case gain is below min_gain"
			} else {
				out.Reason = "observed worst-case gain is below min_gain"
			}
			return out, nil
		}
	}
	for _, name := range requiredChecks {
		if _, exists := checks[name]; !exists {
			out.Verdict = "hold"
			out.Reason = fmt.Sprintf("required check missing: %s", name)
			return out, nil
		}
	}
	out.Verdict = "eligible"
	if hasMinGainPercent {
		out.Reason = "observed worst paired-case percentage gain meets min_gain_percent and all supplied checks pass"
	} else if paired {
		out.Reason = "observed worst paired-case gain meets min_gain and all supplied checks pass"
	} else {
		out.Reason = "observed worst-case gain meets min_gain and all supplied checks pass"
	}
	return out, nil
}

type pooledObservation struct {
	events *big.Int
	total  *big.Int
}

func comparePooledRate(fields map[string]json.RawMessage, direction string, options scoreOptions, relative bool, minimum decimal) (result, error) {
	best, err := decodePooledScores("best", fields["best"])
	if err != nil {
		return result{}, err
	}
	candidate, err := decodePooledScores("candidate", fields["candidate"])
	if err != nil {
		return result{}, err
	}
	caseIDs, err := matchingPooledCaseIDs(best, candidate, options.expectedCaseIDs)
	if err != nil {
		return result{}, err
	}

	bestEvents, candidateEvents, total := new(big.Int), new(big.Int), new(big.Int)
	for _, caseID := range caseIDs {
		prior, current := best[caseID], candidate[caseID]
		if prior.total.Cmp(current.total) != 0 {
			return result{}, fmt.Errorf("best and candidate totals must match for case %q", caseID)
		}
		bestEvents.Add(bestEvents, prior.events)
		candidateEvents.Add(candidateEvents, current.events)
		total.Add(total, prior.total)
	}
	bestRate := new(big.Rat).SetFrac(bestEvents, total)
	candidateRate := new(big.Rat).SetFrac(candidateEvents, total)
	points := new(big.Rat)
	if direction == "min" {
		points.Sub(bestRate, candidateRate)
	} else {
		points.Sub(candidateRate, bestRate)
	}
	points.Mul(points, big.NewRat(100, 1))

	metric := points
	var percent *big.Rat
	if relative {
		if bestRate.Sign() <= 0 {
			return result{}, fmt.Errorf("pooled best rate must be > 0 when min_gain_percent is used")
		}
		percent = new(big.Rat).Quo(points, bestRate)
		metric = percent
	}

	checks, err := decodeChecks(fields["checks"], len(options.requiredChecks) > 0)
	if err != nil {
		return result{}, err
	}
	out := result{
		Verdict:          "reject",
		WorstCaseGain:    json.RawMessage("null"),
		Comparison:       "pooled-rate",
		PooledGainPoints: points.RatString(),
	}
	if percent != nil {
		out.PooledGainPercent = percent.RatString()
	}
	out.NumericOutcome = numericOutcome(metric, minimum.value)
	reasons := verdictReasons{
		noImprovement: "observed pooled rates show no strict improvement",
		belowMinimum:  "observed pooled gain is below min_gain_points",
		eligible:      "observed pooled gain meets min_gain_points and all supplied checks pass",
	}
	if relative {
		reasons.belowMinimum = "observed pooled percentage gain is below min_gain_percent"
		reasons.eligible = "observed pooled percentage gain meets min_gain_percent and all supplied checks pass"
	}

	checkNames := make([]string, 0, len(checks))
	for name := range checks {
		checkNames = append(checkNames, name)
	}
	sort.Strings(checkNames)
	for _, name := range checkNames {
		if !checks[name] {
			out.Reason = fmt.Sprintf("check failed: %s", name)
			return out, nil
		}
	}
	if points.Sign() <= 0 {
		out.Reason = reasons.noImprovement
		return out, nil
	}
	if metric.Cmp(minimum.value) < 0 {
		out.Reason = reasons.belowMinimum
		return out, nil
	}
	for _, name := range options.requiredChecks {
		if _, exists := checks[name]; !exists {
			out.Verdict = "hold"
			out.Reason = fmt.Sprintf("required check missing: %s", name)
			return out, nil
		}
	}
	out.Verdict = "eligible"
	out.Reason = reasons.eligible
	return out, nil
}

func numericOutcome(metric, minimum *big.Rat) string {
	if metric.Sign() < 0 {
		return "worse"
	}
	if metric.Sign() > 0 && metric.Cmp(minimum) >= 0 {
		return "better"
	}
	return "flat"
}

type verdictReasons struct {
	noImprovement string
	belowMinimum  string
	eligible      string
}

func decodePooledScores(name string, raw json.RawMessage) (map[string]pooledObservation, error) {
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 || trimmed[0] != '{' {
		return nil, fmt.Errorf("%s must be a non-empty object of case IDs to event counts and totals in pooled-rate mode", name)
	}
	var values map[string]json.RawMessage
	if err := json.Unmarshal(trimmed, &values); err != nil || len(values) == 0 {
		return nil, fmt.Errorf("%s must be a non-empty object of case IDs to event counts and totals in pooled-rate mode", name)
	}
	caseIDs := make([]string, 0, len(values))
	for caseID := range values {
		caseIDs = append(caseIDs, caseID)
	}
	sort.Strings(caseIDs)
	scores := make(map[string]pooledObservation, len(values))
	for _, caseID := range caseIDs {
		if !validCaseID(caseID) {
			return nil, fmt.Errorf("%s has invalid case ID %q", name, caseID)
		}
		observationRaw := bytes.TrimSpace(values[caseID])
		if len(observationRaw) == 0 || observationRaw[0] != '{' {
			return nil, fmt.Errorf("%s[%q] must be an object with exactly events and total", name, caseID)
		}
		var observationFields map[string]json.RawMessage
		if err := json.Unmarshal(observationRaw, &observationFields); err != nil || observationFields == nil {
			return nil, fmt.Errorf("%s[%q] must be an object with exactly events and total", name, caseID)
		}
		if len(observationFields) != 2 {
			return nil, fmt.Errorf("%s[%q] must have exactly events and total", name, caseID)
		}
		eventsRaw, hasEvents := observationFields["events"]
		totalRaw, hasTotal := observationFields["total"]
		if !hasEvents || !hasTotal {
			return nil, fmt.Errorf("%s[%q] must have exactly events and total", name, caseID)
		}
		events, err := decodeUnsignedInteger(fmt.Sprintf("%s[%q].events", name, caseID), eventsRaw)
		if err != nil {
			return nil, err
		}
		total, err := decodeUnsignedInteger(fmt.Sprintf("%s[%q].total", name, caseID), totalRaw)
		if err != nil {
			return nil, err
		}
		if total.Sign() == 0 {
			return nil, fmt.Errorf("%s[%q].total must be > 0", name, caseID)
		}
		if events.Cmp(total) > 0 {
			return nil, fmt.Errorf("%s[%q].events must be <= total", name, caseID)
		}
		scores[caseID] = pooledObservation{events: events, total: total}
	}
	return scores, nil
}

func decodeUnsignedInteger(name string, raw json.RawMessage) (*big.Int, error) {
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 || len(trimmed) > maxNumberBytes {
		return nil, fmt.Errorf("%s must be an unsigned integer JSON token of at most %d digits", name, maxNumberBytes)
	}
	for _, digit := range trimmed {
		if digit < '0' || digit > '9' {
			return nil, fmt.Errorf("%s must be an unsigned integer JSON token", name)
		}
	}
	value, ok := new(big.Int).SetString(string(trimmed), 10)
	if !ok {
		return nil, fmt.Errorf("%s must be an unsigned integer JSON token", name)
	}
	return value, nil
}

func matchingPooledCaseIDs(best, candidate map[string]pooledObservation, expected []string) ([]string, error) {
	if len(best) != len(candidate) {
		return nil, fmt.Errorf("best and candidate must have the same case labels")
	}
	caseIDs := make([]string, 0, len(best))
	for caseID := range best {
		caseIDs = append(caseIDs, caseID)
	}
	sort.Strings(caseIDs)
	for _, caseID := range caseIDs {
		if _, exists := candidate[caseID]; !exists {
			return nil, fmt.Errorf("candidate is missing case %q", caseID)
		}
	}
	if len(expected) != len(best) {
		return nil, fmt.Errorf("case labels must exactly match the --expect set")
	}
	expectedIDs := append([]string(nil), expected...)
	sort.Strings(expectedIDs)
	for _, caseID := range expectedIDs {
		if _, exists := best[caseID]; !exists {
			return nil, fmt.Errorf("case labels must exactly match the --expect set; missing %q", caseID)
		}
	}
	return caseIDs, nil
}

func crossRangeGain(direction string, best, candidate []decimal) (*big.Rat, int) {
	bestPrior, worstCandidate := best[0], candidate[0]
	for _, score := range best[1:] {
		cmp := score.value.Cmp(bestPrior.value)
		if direction == "min" && cmp < 0 || direction == "max" && cmp > 0 {
			bestPrior = score
		}
	}
	for _, score := range candidate[1:] {
		cmp := score.value.Cmp(worstCandidate.value)
		if direction == "min" && cmp > 0 || direction == "max" && cmp < 0 {
			worstCandidate = score
		}
	}
	gain := new(big.Rat)
	if direction == "min" {
		gain.Sub(bestPrior.value, worstCandidate.value)
	} else {
		gain.Sub(worstCandidate.value, bestPrior.value)
	}
	return gain, max(bestPrior.scale, worstCandidate.scale)
}

func worstPairedGain(direction string, best, candidate map[string]decimal, caseIDs []string) (*big.Rat, int) {
	var worst *big.Rat
	worstScale := 0
	for _, caseID := range caseIDs {
		prior, current := best[caseID], candidate[caseID]
		gain := new(big.Rat)
		if direction == "min" {
			gain.Sub(prior.value, current.value)
		} else {
			gain.Sub(current.value, prior.value)
		}
		if worst == nil || gain.Cmp(worst) < 0 {
			worst = gain
			worstScale = max(prior.scale, current.scale)
		}
	}
	return worst, worstScale
}

func worstPairedPercentGain(direction string, best, candidate map[string]decimal, caseIDs []string) (*big.Rat, string, error) {
	var worst *big.Rat
	limitingCase := ""
	for _, caseID := range caseIDs {
		prior, current := best[caseID], candidate[caseID]
		if prior.value.Sign() <= 0 {
			return nil, "", fmt.Errorf("best[%q] must be > 0 when min_gain_percent is used", caseID)
		}
		improvement := new(big.Rat)
		if direction == "min" {
			improvement.Sub(prior.value, current.value)
		} else {
			improvement.Sub(current.value, prior.value)
		}
		percentGain := new(big.Rat).Mul(improvement, big.NewRat(100, 1))
		percentGain.Quo(percentGain, prior.value)
		if worst == nil || percentGain.Cmp(worst) < 0 {
			worst = percentGain
			limitingCase = caseID
		}
	}
	return worst, limitingCase, nil
}

func validateRequiredChecks(names []string) error {
	seen := make(map[string]struct{}, len(names))
	for _, name := range names {
		if !utf8.ValidString(name) {
			return fmt.Errorf("required check names must be valid UTF-8")
		}
		if strings.TrimSpace(name) == "" {
			return fmt.Errorf("required check names must not be empty")
		}
		if _, exists := seen[name]; exists {
			return fmt.Errorf("required check %q was repeated", name)
		}
		seen[name] = struct{}{}
	}
	return nil
}

func validCaseID(name string) bool {
	if len(name) == 0 || len(name) > 64 {
		return false
	}
	for index := 0; index < len(name); index++ {
		char := name[index]
		letterOrDigit := char >= 'A' && char <= 'Z' || char >= 'a' && char <= 'z' || char >= '0' && char <= '9'
		if index == 0 {
			if !letterOrDigit {
				return false
			}
			continue
		}
		if !letterOrDigit && char != '_' && char != '.' && char != '-' {
			return false
		}
	}
	return true
}

func validateExpectedCaseIDs(names []string) error {
	seen := make(map[string]struct{}, len(names))
	for _, name := range names {
		if !validCaseID(name) {
			return fmt.Errorf("invalid case ID %q: expected an ASCII letter or digit followed by at most 63 letters, digits, underscores, periods, or hyphens", name)
		}
		if _, exists := seen[name]; exists {
			return fmt.Errorf("expected case ID %q was repeated", name)
		}
		seen[name] = struct{}{}
	}
	return nil
}

type requiredChecksFlag []string

func (names *requiredChecksFlag) String() string {
	return strings.Join(*names, ",")
}

func (names *requiredChecksFlag) Set(name string) error {
	if !utf8.ValidString(name) {
		return fmt.Errorf("--require name must be valid UTF-8")
	}
	if strings.TrimSpace(name) == "" {
		return fmt.Errorf("--require must name a check")
	}
	for _, existing := range *names {
		if existing == name {
			return fmt.Errorf("--require check %q was repeated", name)
		}
	}
	*names = append(*names, name)
	return nil
}

type expectedCaseIDsFlag struct {
	values []string
	seen   map[string]struct{}
}

func (names *expectedCaseIDsFlag) String() string {
	return strings.Join(names.values, ",")
}

func (names *expectedCaseIDsFlag) Set(name string) error {
	if !validCaseID(name) {
		return fmt.Errorf("--expect has invalid case ID %q", name)
	}
	if names.seen == nil {
		names.seen = make(map[string]struct{})
	}
	if _, exists := names.seen[name]; exists {
		return fmt.Errorf("--expect case ID %q was repeated", name)
	}
	names.seen[name] = struct{}{}
	names.values = append(names.values, name)
	return nil
}

type scoreOptions struct {
	requiredChecks  []string
	paired          bool
	pooledRate      bool
	expectedCaseIDs []string
}

func parseScoreFlags(args []string) (scoreOptions, error) {
	if err := rejectSplitFlagLikeRequiredChecks(args); err != nil {
		return scoreOptions{}, fmt.Errorf("invalid command-line arguments: %w", err)
	}
	var required requiredChecksFlag
	var expected expectedCaseIDsFlag
	flags := flag.NewFlagSet("score", flag.ContinueOnError)
	flags.SetOutput(io.Discard)
	flags.Var(&required, "require", "name of a check that must be present and true (repeatable)")
	flags.Var(&expected, "expect", "expected case ID (repeatable; requires --paired or --pooled-rate)")
	paired := flags.Bool("paired", false, "compare the same labeled cases")
	pooledRate := flags.Bool("pooled-rate", false, "compare pooled event rates")
	if err := flags.Parse(args); err != nil {
		return scoreOptions{}, fmt.Errorf("invalid command-line arguments: %w", err)
	}
	if flags.NArg() != 0 {
		return scoreOptions{}, fmt.Errorf("unexpected positional argument %q", flags.Arg(0))
	}
	if *paired && *pooledRate {
		return scoreOptions{}, fmt.Errorf("--paired and --pooled-rate are mutually exclusive")
	}
	if len(expected.values) > 0 && !*paired && !*pooledRate {
		return scoreOptions{}, fmt.Errorf("--expect requires --paired or --pooled-rate")
	}
	if *pooledRate && len(expected.values) == 0 {
		return scoreOptions{}, fmt.Errorf("--pooled-rate requires at least one --expect ID")
	}
	return scoreOptions{
		requiredChecks:  []string(required),
		paired:          *paired,
		pooledRate:      *pooledRate,
		expectedCaseIDs: append([]string(nil), expected.values...),
	}, nil
}

func rejectSplitFlagLikeRequiredChecks(args []string) error {
	for index := 0; index < len(args); index++ {
		if args[index] == "--" {
			break
		}
		if args[index] != "--require" && args[index] != "-require" {
			continue
		}
		if index+1 < len(args) && strings.HasPrefix(args[index+1], "-") {
			return fmt.Errorf("--require values beginning with '-' must use --require=<value>")
		}
		index++
	}
	return nil
}

func parseRequiredChecks(args []string) ([]string, error) {
	options, err := parseScoreFlags(args)
	if err != nil {
		return nil, err
	}
	return options.requiredChecks, nil
}

func decodeString(name string, raw json.RawMessage) (string, error) {
	if missingOrNull(raw) {
		return "", fmt.Errorf("%s is required and must be a string", name)
	}
	var value string
	if err := json.Unmarshal(raw, &value); err != nil {
		return "", fmt.Errorf("%s must be a string", name)
	}
	return value, nil
}

func decodeNumber(name string, raw json.RawMessage) (decimal, error) {
	trimmed := bytes.TrimSpace(raw)
	if missingOrNull(trimmed) {
		return decimal{}, fmt.Errorf("%s is required and must be a finite decimal number", name)
	}
	if len(trimmed) > maxNumberBytes {
		return decimal{}, fmt.Errorf("%s exceeds the %d-byte number limit", name, maxNumberBytes)
	}
	literal := string(trimmed)
	mantissa, exponentText, hasExponent := strings.Cut(strings.ToLower(literal), "e")
	exponent := 0
	if hasExponent {
		parsed, err := strconv.Atoi(exponentText)
		if err != nil || parsed < -maxExponent || parsed > maxExponent {
			return decimal{}, fmt.Errorf("%s exponent must be between -%d and %d", name, maxExponent, maxExponent)
		}
		exponent = parsed
	}
	scale := 0
	if point := strings.IndexByte(mantissa, '.'); point >= 0 {
		scale = len(mantissa) - point - 1 - exponent
	} else {
		scale = -exponent
	}
	if scale < 0 {
		scale = 0
	}
	value, ok := new(big.Rat).SetString(literal)
	if !ok {
		return decimal{}, fmt.Errorf("%s must be a finite decimal number", name)
	}
	return decimal{value: value, scale: scale}, nil
}

func decodeScores(name string, raw json.RawMessage) ([]decimal, error) {
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 || trimmed[0] != '[' {
		return nil, fmt.Errorf("%s must be a non-empty array of finite decimal numbers", name)
	}
	var values []json.RawMessage
	if err := json.Unmarshal(trimmed, &values); err != nil || len(values) == 0 {
		return nil, fmt.Errorf("%s must be a non-empty array of finite decimal numbers", name)
	}
	scores := make([]decimal, len(values))
	for index, value := range values {
		score, err := decodeNumber(fmt.Sprintf("%s[%d]", name, index), value)
		if err != nil {
			return nil, err
		}
		scores[index] = score
	}
	return scores, nil
}

func decodePairedScores(name string, raw json.RawMessage) (map[string]decimal, error) {
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 || trimmed[0] != '{' {
		return nil, fmt.Errorf("%s must be a non-empty object of case IDs to finite decimal numbers in paired mode", name)
	}
	var values map[string]json.RawMessage
	if err := json.Unmarshal(trimmed, &values); err != nil || len(values) == 0 {
		return nil, fmt.Errorf("%s must be a non-empty object of case IDs to finite decimal numbers in paired mode", name)
	}
	caseIDs := make([]string, 0, len(values))
	for caseID := range values {
		caseIDs = append(caseIDs, caseID)
	}
	sort.Strings(caseIDs)
	scores := make(map[string]decimal, len(values))
	for _, caseID := range caseIDs {
		if !validCaseID(caseID) {
			return nil, fmt.Errorf("%s has invalid case ID %q", name, caseID)
		}
		score, err := decodeNumber(fmt.Sprintf("%s[%q]", name, caseID), values[caseID])
		if err != nil {
			return nil, err
		}
		scores[caseID] = score
	}
	return scores, nil
}

func matchingCaseIDs(best, candidate map[string]decimal, expected []string) ([]string, error) {
	if len(best) != len(candidate) {
		return nil, fmt.Errorf("best and candidate must have the same paired case labels")
	}
	caseIDs := make([]string, 0, len(best))
	for caseID := range best {
		caseIDs = append(caseIDs, caseID)
	}
	sort.Strings(caseIDs)
	for _, caseID := range caseIDs {
		if _, exists := candidate[caseID]; !exists {
			return nil, fmt.Errorf("candidate is missing paired case %q", caseID)
		}
	}
	if len(expected) > 0 {
		if len(expected) != len(best) {
			return nil, fmt.Errorf("paired case labels must exactly match the --expect set")
		}
		expectedIDs := append([]string(nil), expected...)
		sort.Strings(expectedIDs)
		for _, caseID := range expectedIDs {
			if _, exists := best[caseID]; !exists {
				return nil, fmt.Errorf("paired case labels must exactly match the --expect set; missing %q", caseID)
			}
		}
	}
	return caseIDs, nil
}

func decodeChecks(raw json.RawMessage, allowEmpty bool) (map[string]bool, error) {
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 || trimmed[0] != '{' {
		return nil, fmt.Errorf("checks is required and must be a non-empty object of booleans")
	}
	var values map[string]json.RawMessage
	if err := json.Unmarshal(trimmed, &values); err != nil || (len(values) == 0 && !allowEmpty) {
		return nil, fmt.Errorf("checks is required and must be a non-empty object of booleans")
	}
	checks := make(map[string]bool, len(values))
	for name, rawValue := range values {
		if strings.TrimSpace(name) == "" {
			return nil, fmt.Errorf("check names must not be empty")
		}
		switch string(bytes.TrimSpace(rawValue)) {
		case "true":
			checks[name] = true
		case "false":
			checks[name] = false
		default:
			return nil, fmt.Errorf("check %q must be a boolean", name)
		}
	}
	return checks, nil
}

func formatDecimal(value *big.Rat, scale int) string {
	formatted := value.FloatString(scale)
	if strings.Contains(formatted, ".") {
		formatted = strings.TrimRight(strings.TrimRight(formatted, "0"), ".")
	}
	if formatted == "-0" {
		return "0"
	}
	return formatted
}

func missingOrNull(raw json.RawMessage) bool {
	return len(bytes.TrimSpace(raw)) == 0 || bytes.Equal(bytes.TrimSpace(raw), []byte("null"))
}

// encoding/json replaces unpaired UTF-16 surrogate escapes with U+FFFD while
// decoding strings. Reject those escapes first so distinct input stays distinct.
func rejectUnpairedSurrogateEscapes(data []byte) error {
	for i := 0; i < len(data); {
		if data[i] != '"' {
			i++
			continue
		}
		i++
		for i < len(data) {
			if data[i] == '"' {
				i++
				break
			}
			if data[i] != '\\' {
				i++
				continue
			}
			if i+1 >= len(data) {
				return nil
			}
			if data[i+1] != 'u' || i+6 > len(data) {
				i += 2
				continue
			}
			codeUnit, valid := parseJSONCodeUnit(data[i+2 : i+6])
			if !valid {
				i += 2
				continue
			}
			if codeUnit >= 0xDC00 && codeUnit <= 0xDFFF {
				return fmt.Errorf("invalid JSON: unpaired UTF-16 surrogate escape")
			}
			if codeUnit >= 0xD800 && codeUnit <= 0xDBFF {
				lowStart := i + 6
				if lowStart+6 > len(data) || data[lowStart] != '\\' || data[lowStart+1] != 'u' {
					return fmt.Errorf("invalid JSON: unpaired UTF-16 surrogate escape")
				}
				low, valid := parseJSONCodeUnit(data[lowStart+2 : lowStart+6])
				if !valid || low < 0xDC00 || low > 0xDFFF {
					return fmt.Errorf("invalid JSON: unpaired UTF-16 surrogate escape")
				}
				i = lowStart + 6
				continue
			}
			i += 6
		}
	}
	return nil
}

func parseJSONCodeUnit(hex []byte) (uint16, bool) {
	var value uint16
	for _, digit := range hex {
		value <<= 4
		switch {
		case digit >= '0' && digit <= '9':
			value |= uint16(digit - '0')
		case digit >= 'a' && digit <= 'f':
			value |= uint16(digit-'a') + 10
		case digit >= 'A' && digit <= 'F':
			value |= uint16(digit-'A') + 10
		default:
			return 0, false
		}
	}
	return value, true
}

func rejectDuplicateKeys(data []byte) error {
	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.UseNumber()
	if err := scanJSONValue(decoder, 1); err != nil {
		return fmt.Errorf("invalid JSON: %w", err)
	}
	var extra json.RawMessage
	if err := decoder.Decode(&extra); err != io.EOF {
		if err == nil {
			return fmt.Errorf("invalid JSON: unexpected trailing value")
		}
		return fmt.Errorf("invalid JSON: %w", err)
	}
	return nil
}

func scanJSONValue(decoder *json.Decoder, depth int) error {
	token, err := decoder.Token()
	if err != nil {
		return err
	}
	delimiter, isDelimiter := token.(json.Delim)
	if !isDelimiter {
		return nil
	}
	if depth > maxJSONDepth {
		return fmt.Errorf("JSON nesting exceeds %d", maxJSONDepth)
	}
	switch delimiter {
	case '{':
		seen := make(map[string]struct{})
		for decoder.More() {
			keyToken, err := decoder.Token()
			if err != nil {
				return err
			}
			key, ok := keyToken.(string)
			if !ok {
				return fmt.Errorf("object key is not a string")
			}
			if _, exists := seen[key]; exists {
				return fmt.Errorf("duplicate JSON key %q", key)
			}
			seen[key] = struct{}{}
			if err := scanJSONValue(decoder, depth+1); err != nil {
				return err
			}
		}
		closing, err := decoder.Token()
		if err != nil || closing != json.Delim('}') {
			return fmt.Errorf("malformed JSON object")
		}
	case '[':
		for decoder.More() {
			if err := scanJSONValue(decoder, depth+1); err != nil {
				return err
			}
		}
		closing, err := decoder.Token()
		if err != nil || closing != json.Delim(']') {
			return fmt.Errorf("malformed JSON array")
		}
	default:
		return fmt.Errorf("unexpected JSON delimiter %q", delimiter)
	}
	return nil
}

func main() {
	options, err := parseScoreFlags(os.Args[1:])
	if err != nil {
		writeResult(result{Verdict: "reject", Reason: err.Error()}, 2)
	}
	data, err := io.ReadAll(io.LimitReader(os.Stdin, maxInputBytes+1))
	if err != nil {
		writeResult(result{Verdict: "reject", Reason: "could not read stdin", Comparison: scoreComparisonMode(options)}, 2)
	}
	comparison, err := compareScore(data, options)
	if err != nil {
		writeResult(result{Verdict: "reject", Reason: err.Error(), Comparison: scoreComparisonMode(options)}, 2)
	}
	writeResult(comparison, 0)
}

func comparisonMode(paired bool) string {
	if paired {
		return "paired"
	}
	return ""
}

func scoreComparisonMode(options scoreOptions) string {
	if options.pooledRate {
		return "pooled-rate"
	}
	return comparisonMode(options.paired)
}

func writeResult(value result, exitCode int) {
	if err := json.NewEncoder(os.Stdout).Encode(value); err != nil {
		fmt.Fprintln(os.Stderr, "could not write JSON result")
		os.Exit(2)
	}
	os.Exit(exitCode)
}
