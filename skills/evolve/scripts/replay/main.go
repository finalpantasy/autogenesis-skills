package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"sort"
	"strconv"
	"unicode/utf8"
)

const (
	maxInputBytes       = 1 << 20
	maxLineBytes        = 64 << 10
	maxJSONDepth        = 32
	maxIDBytes          = 64
	maxDeclaredChecks   = 128
	maxUnavailableFresh = 256
	maxTrialRows        = 2000
	maxGuardEvaluations = 50000
	maxReconcileBytes   = maxInputBytes*2 + 4
)

type replayResult struct {
	Baseline      string     `json:"baseline"`
	Budget        int        `json:"budget"`
	Best          string     `json:"best"`
	Provisional   bool       `json:"provisional,omitempty"`
	PendingTrials []string   `json:"pending_trials,omitempty"`
	Spent         int        `json:"spent"`
	Remaining     int        `json:"remaining"`
	Decisions     []decision `json:"decisions"`
	StartsMatched bool       `json:"starts_matched,omitempty"`
}

type decision struct {
	ID          string   `json:"id"`
	Against     string   `json:"against"`
	Outcome     string   `json:"outcome"`
	Evidence    string   `json:"evidence"`
	ExtraChecks []string `json:"extra_checks,omitempty"`
	Fresh       string   `json:"fresh,omitempty"`
	NoFresh     bool     `json:"no_fresh,omitempty"`
	Decision    string   `json:"decision"`
	Reasons     []string `json:"reasons"`
}

type errorResult struct {
	Error string `json:"error"`
}

type runHeader struct {
	baseline         string
	budget           int
	checks           []string
	freshRequired    bool
	unavailableFresh []string
}

type trial struct {
	id          string
	against     string
	outcome     string
	checks      map[string]bool
	extraChecks []string
	evidence    string
	fresh       string
	hasFresh    bool
	noFresh     bool
}

func main() {
	reconcile := false
	if len(os.Args) > 1 {
		if len(os.Args) == 2 && os.Args[1] == "--reconcile" {
			reconcile = true
		} else {
			writeError(fmt.Errorf("command-line arguments are not supported"))
		}
	}
	inputLimit := int64(maxInputBytes + 1)
	if reconcile {
		inputLimit = maxReconcileBytes + 1
	}
	data, err := io.ReadAll(io.LimitReader(os.Stdin, inputLimit))
	if err != nil {
		writeError(fmt.Errorf("could not read stdin: %w", err))
	}
	var result replayResult
	if reconcile {
		result, err = reconcileJSONL(data)
	} else {
		result, err = auditJSONL(data)
	}
	if err != nil {
		writeError(err)
	}
	if err := json.NewEncoder(os.Stdout).Encode(result); err != nil {
		fmt.Fprintln(os.Stderr, "could not write JSON result")
		os.Exit(2)
	}
}

func reconcileJSONL(data []byte) (replayResult, error) {
	if len(data) > maxReconcileBytes {
		return replayResult{}, fmt.Errorf("malformed reconcile input: input exceeds %d bytes", maxReconcileBytes)
	}
	ledgerData, historyData, err := splitReconcileBlocks(data)
	if err != nil {
		return replayResult{}, err
	}
	if len(ledgerData) > maxInputBytes {
		return replayResult{}, fmt.Errorf("malformed reconcile input: ledger exceeds %d bytes", maxInputBytes)
	}
	if len(historyData) > maxInputBytes {
		return replayResult{}, fmt.Errorf("malformed reconcile input: history exceeds %d bytes", maxInputBytes)
	}

	ledgerHeader, ledgerRows, err := parseLedgerJSONL(ledgerData)
	if err != nil {
		return replayResult{}, fmt.Errorf("malformed reconcile input: ledger %w", err)
	}

	historyResult, err := auditJSONL(historyData)
	if err != nil {
		return replayResult{}, fmt.Errorf("malformed reconcile input: history %w", err)
	}
	historyHeaderLine := historyData
	if lineEnd := bytes.IndexByte(historyData, '\n'); lineEnd >= 0 {
		historyHeaderLine = historyData[:lineEnd]
	}
	historyHeader, err := parseHeader(historyHeaderLine)
	if err != nil {
		return replayResult{}, fmt.Errorf("malformed reconcile input: history line 1: %w", err)
	}

	if field := differingHeaderField(ledgerHeader, historyHeader); field != "" {
		return replayResult{}, fmt.Errorf("reconcile mismatch: header field %q differs", field)
	}
	limit := min(len(ledgerRows), len(historyResult.Decisions))
	for index := 0; index < limit; index++ {
		ledgerRow := ledgerRows[index]
		historyRow := historyResult.Decisions[index]
		ordinal := index + 1
		if ledgerRow.id != historyRow.ID {
			return replayResult{}, fmt.Errorf("reconcile mismatch: row %d field id differs", ordinal)
		}
		if ledgerRow.against != historyRow.Against {
			return replayResult{}, fmt.Errorf("reconcile mismatch: row %d field against differs", ordinal)
		}
		if ledgerRow.evidence != historyRow.Evidence {
			return replayResult{}, fmt.Errorf("reconcile mismatch: row %d field evidence differs", ordinal)
		}
		if !equalStringSets(ledgerRow.extraChecks, historyRow.ExtraChecks) {
			return replayResult{}, fmt.Errorf("reconcile mismatch: row %d field extra_checks differs", ordinal)
		}
		if ledgerRow.hasFresh != (historyRow.Fresh != "") || ledgerRow.fresh != historyRow.Fresh {
			return replayResult{}, fmt.Errorf("reconcile mismatch: row %d field fresh differs", ordinal)
		}
		if ledgerRow.noFresh != historyRow.NoFresh {
			return replayResult{}, fmt.Errorf("reconcile mismatch: row %d field no_fresh differs", ordinal)
		}
	}
	if len(ledgerRows) != len(historyResult.Decisions) {
		return replayResult{}, fmt.Errorf(
			"reconcile mismatch: row %d field row differs (ledger has %d rows; history has %d)",
			limit+1, len(ledgerRows), len(historyResult.Decisions),
		)
	}

	historyResult.StartsMatched = true
	return historyResult, nil
}

func splitReconcileBlocks(data []byte) ([]byte, []byte, error) {
	blankLines := 0
	separatorStart := 0
	historyStart := 0
	lineStart := 0
	previousEOLStart := -1
	for lineStart < len(data) {
		lineEnd := bytes.IndexByte(data[lineStart:], '\n')
		if lineEnd < 0 {
			break
		}
		lineEnd += lineStart
		contentEnd := lineEnd
		eolStart := lineEnd
		if contentEnd > lineStart && data[contentEnd-1] == '\r' {
			contentEnd--
			eolStart--
		}
		if contentEnd == lineStart {
			blankLines++
			if blankLines == 1 {
				// The EOL after the ledger's final row and this blank-line EOL are framing.
				separatorStart = previousEOLStart
				historyStart = lineEnd + 1
			}
		} else {
			previousEOLStart = eolStart
		}
		lineStart = lineEnd + 1
	}
	if blankLines != 1 || separatorStart <= 0 || historyStart >= len(data) {
		return nil, nil, fmt.Errorf("malformed reconcile input: expected exactly one empty line separating ledger and history")
	}
	return data[:separatorStart], data[historyStart:], nil
}

func parseLedgerJSONL(data []byte) (runHeader, []trial, error) {
	if !utf8.Valid(data) {
		return runHeader{}, nil, fmt.Errorf("input is not valid UTF-8")
	}
	headerLine := data
	var rowData []byte
	if lineEnd := bytes.IndexByte(data, '\n'); lineEnd >= 0 {
		headerLine = data[:lineEnd]
		rowData = data[lineEnd+1:]
	}
	header, err := parseHeader(headerLine)
	if err != nil {
		return runHeader{}, nil, fmt.Errorf("line 1: %w", err)
	}
	rowCount := 0
	if len(rowData) > 0 {
		rowCount = bytes.Count(rowData, []byte{'\n'})
		if rowData[len(rowData)-1] != '\n' {
			rowCount++
		}
	}
	if rowCount > maxTrialRows {
		return runHeader{}, nil, fmt.Errorf("run has %d trial rows; limit is %d", rowCount, maxTrialRows)
	}
	lines := [][]byte(nil)
	if len(rowData) > 0 {
		lines = bytes.Split(rowData, []byte{'\n'})
		if len(lines) > 0 && len(lines[len(lines)-1]) == 0 {
			lines = lines[:len(lines)-1]
		}
	}

	rows := make([]trial, 0, min(rowCount, header.budget))
	seenIDs := map[string]struct{}{header.baseline: {}}
	seenEvidence := make(map[string]struct{})
	consumedFresh := make(map[string]struct{}, len(header.unavailableFresh))
	guardEvaluations := len(header.checks) * rowCount
	if err := checkGuardEvaluationLimit(guardEvaluations, true); err != nil {
		return runHeader{}, nil, err
	}
	for _, id := range header.unavailableFresh {
		consumedFresh[id] = struct{}{}
	}
	for index, line := range lines {
		lineNumber := index + 2
		if len(line) > maxLineBytes {
			return runHeader{}, nil, fmt.Errorf("line %d exceeds %d bytes", lineNumber, maxLineBytes)
		}
		if len(bytes.Trim(line, " \t\r")) == 0 {
			return runHeader{}, nil, fmt.Errorf("line %d is blank; each line must contain one JSON object", lineNumber)
		}
		if index >= header.budget {
			return runHeader{}, nil, fmt.Errorf("line %d exceeds the declared budget of %d attempts", lineNumber, header.budget)
		}
		row, err := parseLedgerRow(line, header.checks)
		if err != nil {
			return runHeader{}, nil, fmt.Errorf("line %d: %w", lineNumber, err)
		}
		if err := validateNoFresh(row, header); err != nil {
			return runHeader{}, nil, fmt.Errorf("line %d: %w", lineNumber, err)
		}
		if _, exists := seenIDs[row.id]; exists {
			return runHeader{}, nil, fmt.Errorf("line %d: trial ID %q was already used", lineNumber, row.id)
		}
		if row.against == row.id {
			return runHeader{}, nil, fmt.Errorf("line %d: trial %q cannot compare against itself", lineNumber, row.id)
		}
		if _, exists := seenIDs[row.against]; !exists {
			return runHeader{}, nil, fmt.Errorf("line %d: comparator %q is unknown or forward; against must name the baseline or an earlier trial", lineNumber, row.against)
		}
		seenIDs[row.id] = struct{}{}
		if _, exists := seenEvidence[row.evidence]; exists {
			return runHeader{}, nil, fmt.Errorf("line %d: evidence reference %q was already used", lineNumber, row.evidence)
		}
		if _, exists := consumedFresh[row.evidence]; exists {
			return runHeader{}, nil, fmt.Errorf("line %d: evidence reference %q collides with a previously consumed fresh ID", lineNumber, row.evidence)
		}
		seenEvidence[row.evidence] = struct{}{}
		if row.hasFresh {
			consumedFresh[row.fresh] = struct{}{}
		}
		guardEvaluations += len(row.extraChecks)
		if err := checkGuardEvaluationLimit(guardEvaluations, index == len(lines)-1); err != nil {
			return runHeader{}, nil, err
		}
		rows = append(rows, row)
	}
	return header, rows, nil
}

func parseLedgerRow(line []byte, declaredChecks []string) (trial, error) {
	fields, err := strictObject(line, "id", "against", "evidence", "fresh", "no_fresh", "extra_checks")
	if err != nil {
		return trial{}, err
	}
	id, err := decodeID("id", fields["id"])
	if err != nil {
		return trial{}, err
	}
	against, err := decodeID("against", fields["against"])
	if err != nil {
		return trial{}, err
	}
	evidence, err := decodeID("evidence", fields["evidence"])
	if err != nil {
		return trial{}, err
	}
	row := trial{id: id, against: against, evidence: evidence}
	if raw, exists := fields["extra_checks"]; exists {
		row.extraChecks, err = decodeExtraChecks(raw, declaredChecks)
		if err != nil {
			return trial{}, err
		}
	}
	if raw, exists := fields["fresh"]; exists {
		row.fresh, err = decodeID("fresh", raw)
		if err != nil {
			return trial{}, err
		}
		row.hasFresh = true
	}
	if raw, exists := fields["no_fresh"]; exists {
		row.noFresh, err = decodeNoFresh(raw)
		if err != nil {
			return trial{}, err
		}
	}
	return row, nil
}

func differingHeaderField(left, right runHeader) string {
	if left.baseline != right.baseline {
		return "baseline"
	}
	if left.budget != right.budget {
		return "budget"
	}
	if left.freshRequired != right.freshRequired {
		return "fresh_required"
	}
	if !equalStringSets(left.checks, right.checks) {
		return "checks"
	}
	if !equalStringSets(left.unavailableFresh, right.unavailableFresh) {
		return "unavailable_fresh"
	}
	return ""
}

func equalStringSets(left, right []string) bool {
	if len(left) != len(right) {
		return false
	}
	values := make(map[string]struct{}, len(left))
	for _, value := range left {
		values[value] = struct{}{}
	}
	for _, value := range right {
		if _, exists := values[value]; !exists {
			return false
		}
	}
	return true
}

func checkGuardEvaluationLimit(evaluations int, totalKnown bool) error {
	if evaluations > maxGuardEvaluations {
		count := strconv.Itoa(evaluations)
		if !totalKnown {
			count = "at least " + count
		}
		return fmt.Errorf("run requires %s check/row evaluations; limit is %d", count, maxGuardEvaluations)
	}
	return nil
}

func writeError(err error) {
	if encodeErr := json.NewEncoder(os.Stdout).Encode(errorResult{Error: err.Error()}); encodeErr != nil {
		fmt.Fprintln(os.Stderr, "could not write JSON error")
	}
	os.Exit(2)
}

func auditJSONL(data []byte) (replayResult, error) {
	if len(data) > maxInputBytes {
		return replayResult{}, fmt.Errorf("input exceeds %d bytes", maxInputBytes)
	}
	if !utf8.Valid(data) {
		return replayResult{}, fmt.Errorf("input is not valid UTF-8")
	}

	headerLine := data
	var trialData []byte
	if lineEnd := bytes.IndexByte(data, '\n'); lineEnd >= 0 {
		headerLine = data[:lineEnd]
		trialData = data[lineEnd+1:]
	}
	header, err := parseHeader(headerLine)
	if err != nil {
		return replayResult{}, fmt.Errorf("line 1: %w", err)
	}
	trialRows := 0
	if len(trialData) > 0 {
		trialRows = bytes.Count(trialData, []byte{'\n'})
		if trialData[len(trialData)-1] != '\n' {
			trialRows++
		}
	}
	if trialRows > maxTrialRows {
		return replayResult{}, fmt.Errorf("run has %d trial rows; limit is %d", trialRows, maxTrialRows)
	}
	guardEvaluations := len(header.checks) * trialRows
	if err := checkGuardEvaluationLimit(guardEvaluations, true); err != nil {
		return replayResult{}, err
	}

	trialLines := [][]byte(nil)
	if len(trialData) > 0 {
		trialLines = bytes.Split(trialData, []byte{'\n'})
		if len(trialLines) > 0 && len(trialLines[len(trialLines)-1]) == 0 {
			trialLines = trialLines[:len(trialLines)-1]
		}
	}

	result := replayResult{
		Baseline:  header.baseline,
		Budget:    header.budget,
		Best:      header.baseline,
		Remaining: header.budget,
		Decisions: make([]decision, 0, min(len(trialLines), header.budget)),
	}
	seenIDs := map[string]struct{}{header.baseline: {}}
	seenEvidence := make(map[string]struct{})
	consumedFresh := make(map[string]struct{}, len(header.unavailableFresh))
	for _, id := range header.unavailableFresh {
		consumedFresh[id] = struct{}{}
	}

	for index, rawLine := range trialLines {
		lineNumber := index + 2
		if len(rawLine) > maxLineBytes {
			return replayResult{}, fmt.Errorf("line %d exceeds %d bytes", lineNumber, maxLineBytes)
		}
		if len(bytes.Trim(rawLine, " \t\r")) == 0 {
			return replayResult{}, fmt.Errorf("line %d is blank; each line must contain one JSON object", lineNumber)
		}
		if result.Spent >= header.budget {
			return replayResult{}, fmt.Errorf("line %d exceeds the declared budget of %d attempts", lineNumber, header.budget)
		}

		current, err := parseTrial(rawLine, header.checks)
		if err != nil {
			return replayResult{}, fmt.Errorf("line %d: %w", lineNumber, err)
		}
		if err := validateNoFresh(current, header); err != nil {
			return replayResult{}, fmt.Errorf("line %d: %w", lineNumber, err)
		}
		if _, exists := seenIDs[current.id]; exists {
			return replayResult{}, fmt.Errorf("line %d: trial ID %q was already used", lineNumber, current.id)
		}
		if current.against == current.id {
			return replayResult{}, fmt.Errorf("line %d: trial %q cannot compare against itself", lineNumber, current.id)
		}
		if _, exists := seenIDs[current.against]; !exists {
			return replayResult{}, fmt.Errorf("line %d: comparator %q is unknown or forward; against must name the baseline or an earlier trial", lineNumber, current.against)
		}
		seenIDs[current.id] = struct{}{}
		if _, exists := seenEvidence[current.evidence]; exists {
			return replayResult{}, fmt.Errorf("line %d: evidence reference %q was already used", lineNumber, current.evidence)
		}
		if _, exists := consumedFresh[current.evidence]; exists {
			return replayResult{}, fmt.Errorf("line %d: evidence reference %q collides with a previously consumed fresh ID", lineNumber, current.evidence)
		}
		seenEvidence[current.evidence] = struct{}{}

		freshReused := false
		freshMatchesEvidence := false
		if current.hasFresh {
			_, freshReused = consumedFresh[current.fresh]
			_, freshMatchesEvidence = seenEvidence[current.fresh]
			consumedFresh[current.fresh] = struct{}{}
		}

		guardEvaluations += len(current.extraChecks)
		if err := checkGuardEvaluationLimit(guardEvaluations, index == len(trialLines)-1); err != nil {
			return replayResult{}, err
		}
		result.Spent++
		result.Remaining = header.budget - result.Spent
		currentDecision := decide(current, result.Best, header, freshReused, freshMatchesEvidence)
		if currentDecision.Decision == "hold" && current.against == result.Best && !freshReused && !freshMatchesEvidence && !current.noFresh {
			result.Provisional = true
			result.PendingTrials = append(result.PendingTrials, current.id)
		}
		if currentDecision.Decision == "advance" {
			result.Best = current.id
		}
		result.Decisions = append(result.Decisions, currentDecision)
	}

	return result, nil
}

func parseHeader(line []byte) (runHeader, error) {
	fields, err := strictObject(line, "baseline", "budget", "checks", "fresh_required", "unavailable_fresh")
	if err != nil {
		return runHeader{}, err
	}

	baseline, err := decodeID("baseline", fields["baseline"])
	if err != nil {
		return runHeader{}, err
	}
	budgetRaw := bytes.TrimSpace(fields["budget"])
	if missingOrNull(budgetRaw) {
		return runHeader{}, fmt.Errorf("budget is required and must be a positive integer")
	}
	budget, err := strconv.Atoi(string(budgetRaw))
	if err != nil || budget <= 0 {
		return runHeader{}, fmt.Errorf("budget must be a positive integer")
	}

	checksRaw := bytes.TrimSpace(fields["checks"])
	if missingOrNull(checksRaw) {
		return runHeader{}, fmt.Errorf("checks is required and must be an array of IDs")
	}
	var checks []string
	if err := json.Unmarshal(checksRaw, &checks); err != nil || checks == nil {
		return runHeader{}, fmt.Errorf("checks must be an array of IDs")
	}
	if len(checks) > maxDeclaredChecks {
		return runHeader{}, fmt.Errorf("checks declares %d guards; limit is %d", len(checks), maxDeclaredChecks)
	}
	if len(checks) == 0 {
		return runHeader{}, fmt.Errorf("checks must declare at least one guard")
	}
	seenChecks := make(map[string]struct{}, len(checks))
	for _, name := range checks {
		if !validID(name) {
			return runHeader{}, fmt.Errorf("check name %q is not a valid short ID", name)
		}
		if _, exists := seenChecks[name]; exists {
			return runHeader{}, fmt.Errorf("check name %q was repeated", name)
		}
		seenChecks[name] = struct{}{}
	}

	freshRequired := false
	if raw, exists := fields["fresh_required"]; exists {
		if missingOrNull(raw) {
			return runHeader{}, fmt.Errorf("fresh_required must be a boolean when present")
		}
		if err := json.Unmarshal(raw, &freshRequired); err != nil {
			return runHeader{}, fmt.Errorf("fresh_required must be a boolean")
		}
	}

	unavailableFresh := []string(nil)
	if raw, exists := fields["unavailable_fresh"]; exists {
		trimmed := bytes.TrimSpace(raw)
		var entries []json.RawMessage
		if err := json.Unmarshal(trimmed, &entries); err != nil || entries == nil {
			return runHeader{}, fmt.Errorf("unavailable_fresh must be an array of IDs")
		}
		if len(entries) > maxUnavailableFresh {
			return runHeader{}, fmt.Errorf("unavailable_fresh lists %d IDs; limit is %d", len(entries), maxUnavailableFresh)
		}
		unavailableFresh = make([]string, 0, len(entries))
		seenUnavailable := make(map[string]struct{}, len(entries))
		for index, rawID := range entries {
			id, err := decodeID(fmt.Sprintf("unavailable_fresh[%d]", index), rawID)
			if err != nil {
				return runHeader{}, err
			}
			if _, exists := seenUnavailable[id]; exists {
				return runHeader{}, fmt.Errorf("unavailable_fresh ID %q was repeated", id)
			}
			seenUnavailable[id] = struct{}{}
			unavailableFresh = append(unavailableFresh, id)
		}
	}

	return runHeader{
		baseline:         baseline,
		budget:           budget,
		checks:           checks,
		freshRequired:    freshRequired,
		unavailableFresh: unavailableFresh,
	}, nil
}

func parseTrial(line []byte, declaredChecks []string) (trial, error) {
	fields, err := strictObject(line, "id", "against", "outcome", "checks", "evidence", "fresh", "no_fresh", "extra_checks")
	if err != nil {
		return trial{}, err
	}

	id, err := decodeID("id", fields["id"])
	if err != nil {
		return trial{}, err
	}
	against, err := decodeID("against", fields["against"])
	if err != nil {
		return trial{}, err
	}
	outcome, err := decodeString("outcome", fields["outcome"])
	if err != nil {
		return trial{}, err
	}
	switch outcome {
	case "better", "target", "flat", "worse", "unknown":
	default:
		return trial{}, fmt.Errorf("outcome %q is invalid", outcome)
	}
	extraChecks := []string(nil)
	if raw, exists := fields["extra_checks"]; exists {
		extraChecks, err = decodeExtraChecks(raw, declaredChecks)
		if err != nil {
			return trial{}, err
		}
	}
	selectedChecks := make([]string, 0, len(declaredChecks)+len(extraChecks))
	selectedChecks = append(selectedChecks, declaredChecks...)
	selectedChecks = append(selectedChecks, extraChecks...)
	checks, err := decodeChecks(fields["checks"], selectedChecks)
	if err != nil {
		return trial{}, err
	}
	evidence, err := decodeID("evidence", fields["evidence"])
	if err != nil {
		return trial{}, err
	}
	current := trial{id: id, against: against, outcome: outcome, checks: checks, extraChecks: extraChecks, evidence: evidence}
	if raw, exists := fields["fresh"]; exists {
		current.fresh, err = decodeID("fresh", raw)
		if err != nil {
			return trial{}, err
		}
		current.hasFresh = true
	}
	if raw, exists := fields["no_fresh"]; exists {
		current.noFresh, err = decodeNoFresh(raw)
		if err != nil {
			return trial{}, err
		}
	}
	return current, nil
}

func decodeNoFresh(raw json.RawMessage) (bool, error) {
	if !bytes.Equal(bytes.TrimSpace(raw), []byte("true")) {
		return false, fmt.Errorf("no_fresh must be literal true when present")
	}
	return true, nil
}

func validateNoFresh(current trial, header runHeader) error {
	if !current.noFresh {
		return nil
	}
	if !header.freshRequired {
		return fmt.Errorf("no_fresh requires fresh_required:true")
	}
	if current.hasFresh {
		return fmt.Errorf("no_fresh cannot be combined with fresh")
	}
	return nil
}

func decodeExtraChecks(raw json.RawMessage, declared []string) ([]string, error) {
	if missingOrNull(raw) {
		return nil, fmt.Errorf("extra_checks must be a nonempty array of IDs")
	}
	var checks []string
	if err := json.Unmarshal(raw, &checks); err != nil || checks == nil {
		return nil, fmt.Errorf("extra_checks must be a nonempty array of IDs")
	}
	if len(checks) == 0 {
		return nil, fmt.Errorf("extra_checks must declare at least one guard")
	}
	if len(declared)+len(checks) > maxDeclaredChecks {
		return nil, fmt.Errorf("combined checks declare %d guards; limit is %d", len(declared)+len(checks), maxDeclaredChecks)
	}
	declaredSet := make(map[string]struct{}, len(declared))
	for _, name := range declared {
		declaredSet[name] = struct{}{}
	}
	seen := make(map[string]struct{}, len(checks))
	for _, name := range checks {
		if !validID(name) {
			return nil, fmt.Errorf("extra check name %q is not a valid short ID", name)
		}
		if _, exists := seen[name]; exists {
			return nil, fmt.Errorf("extra check name %q was repeated", name)
		}
		if _, exists := declaredSet[name]; exists {
			return nil, fmt.Errorf("extra check name %q overlaps header checks", name)
		}
		seen[name] = struct{}{}
	}
	return checks, nil
}

func decodeChecks(raw json.RawMessage, declared []string) (map[string]bool, error) {
	if missingOrNull(raw) {
		return nil, fmt.Errorf("checks is required and must be an object")
	}
	var values map[string]json.RawMessage
	if err := json.Unmarshal(raw, &values); err != nil || values == nil {
		return nil, fmt.Errorf("checks must be an object")
	}
	declaredSet := make(map[string]struct{}, len(declared))
	for _, name := range declared {
		declaredSet[name] = struct{}{}
	}
	keys := make([]string, 0, len(values))
	for name := range values {
		keys = append(keys, name)
	}
	sort.Strings(keys)
	decoded := make(map[string]bool, len(values))
	for _, name := range keys {
		if !validID(name) {
			return nil, fmt.Errorf("check name %q is not a valid short ID", name)
		}
		if _, exists := declaredSet[name]; !exists {
			return nil, fmt.Errorf("check %q was not declared", name)
		}
		if missingOrNull(values[name]) {
			return nil, fmt.Errorf("check %q must be a boolean", name)
		}
		var passed bool
		if err := json.Unmarshal(values[name], &passed); err != nil {
			return nil, fmt.Errorf("check %q must be a boolean", name)
		}
		decoded[name] = passed
	}
	return decoded, nil
}

func decide(current trial, best string, header runHeader, freshReused, freshMatchesEvidence bool) decision {
	result := decision{
		ID:          current.id,
		Against:     current.against,
		Outcome:     current.outcome,
		Evidence:    current.evidence,
		ExtraChecks: current.extraChecks,
		Fresh:       current.fresh,
		NoFresh:     current.noFresh,
		Reasons:     make([]string, 0),
	}
	rejected := false
	held := false
	staleComparator := current.against != best
	if staleComparator {
		held = true
		result.Reasons = append(result.Reasons, staleComparatorMismatch(current.against, best))
	}
	if current.outcome == "unknown" {
		held = true
		result.Reasons = append(result.Reasons, "outcome is unknown")
	}
	for _, name := range append(append([]string(nil), header.checks...), current.extraChecks...) {
		passed, present := current.checks[name]
		if !present {
			held = true
			result.Reasons = append(result.Reasons, fmt.Sprintf("required check %q is missing", name))
			continue
		}
		if !passed {
			rejected = true
			result.Reasons = append(result.Reasons, fmt.Sprintf("check %q failed; fix the regression before advancing", name))
		}
	}
	if current.noFresh {
		held = true
		result.Reasons = append(result.Reasons, "Original records confirm no reserve was opened. This trial cannot advance.")
	} else if header.freshRequired && !current.hasFresh {
		held = true
		result.Reasons = append(result.Reasons, "fresh evidence ID is required")
	}
	if freshReused {
		held = true
		result.Reasons = append(result.Reasons, fmt.Sprintf("fresh evidence ID %q was already consumed", current.fresh))
	}
	if freshMatchesEvidence {
		held = true
		result.Reasons = append(result.Reasons, fmt.Sprintf("fresh evidence ID %q matches an ordinary evidence reference", current.fresh))
	}
	if current.outcome == "flat" || current.outcome == "worse" {
		rejected = true
		result.Reasons = append(result.Reasons, fmt.Sprintf("outcome is %s; the recorded best does not advance", current.outcome))
	}

	switch {
	case rejected:
		result.Decision = "reject"
	case held:
		result.Decision = "hold"
		if staleComparator && !current.noFresh {
			result.Reasons = append(result.Reasons, staleComparatorAdvice())
		}
		if !current.noFresh {
			result.Reasons = append(result.Reasons, "Resolve a hold only from its original receipts. Any separate trial needs a new row, positive remaining budget, and compliance with all other remaining limits.")
		}
	default:
		result.Decision = "advance"
		result.Reasons = append(result.Reasons, "declared outcome and all required guards allow the recorded best to advance")
	}
	return result
}

func staleComparatorMismatch(against, best string) string {
	return fmt.Sprintf("against is %q, while the recorded best at this row was %q", against, best)
}

func staleComparatorAdvice() string {
	return "First recover any missing or corrected results from original receipts and replay the full log in order, including earlier fresh reserve use. Replay may change the final best. Attempts stay spent and consumed fresh IDs stay unavailable. Consider a replacement row only if this comparison remains stale and a new trial would provide useful evidence against a verified final best. It must fit the cost and time limits, use an unspent attempt and protect any reserve that must stay untouched."
}

func strictObject(data []byte, allowed ...string) (map[string]json.RawMessage, error) {
	if len(data) > maxLineBytes {
		return nil, fmt.Errorf("JSON object exceeds %d bytes", maxLineBytes)
	}
	if !utf8.Valid(data) {
		return nil, fmt.Errorf("JSON object is not valid UTF-8")
	}
	if err := rejectDuplicateKeys(data); err != nil {
		return nil, fmt.Errorf("invalid JSON: %w", err)
	}
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(data, &fields); err != nil || fields == nil {
		return nil, fmt.Errorf("value must be a JSON object")
	}
	allowedSet := make(map[string]struct{}, len(allowed))
	for _, name := range allowed {
		allowedSet[name] = struct{}{}
	}
	keys := make([]string, 0, len(fields))
	for name := range fields {
		keys = append(keys, name)
	}
	sort.Strings(keys)
	for _, name := range keys {
		if _, exists := allowedSet[name]; !exists {
			return nil, fmt.Errorf("unknown or incorrectly cased field %q", name)
		}
	}
	return fields, nil
}

func rejectDuplicateKeys(data []byte) error {
	decoder := json.NewDecoder(bytes.NewReader(data))
	if err := scanJSONValue(decoder, 1); err != nil {
		return err
	}
	var extra json.RawMessage
	if err := decoder.Decode(&extra); err != io.EOF {
		if err == nil {
			return fmt.Errorf("unexpected trailing value")
		}
		return err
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

func decodeID(name string, raw json.RawMessage) (string, error) {
	value, err := decodeString(name, raw)
	if err != nil {
		return "", err
	}
	if !validID(value) {
		return "", fmt.Errorf("%s %q is not a valid short ID", name, value)
	}
	return value, nil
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

func validID(value string) bool {
	if len(value) == 0 || len(value) > maxIDBytes || !isASCIIAlphaNumeric(value[0]) {
		return false
	}
	for i := 1; i < len(value); i++ {
		c := value[i]
		if !isASCIIAlphaNumeric(c) && c != '.' && c != '_' && c != ':' && c != '-' {
			return false
		}
	}
	return true
}

func isASCIIAlphaNumeric(c byte) bool {
	return c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9'
}

func missingOrNull(raw json.RawMessage) bool {
	trimmed := bytes.TrimSpace(raw)
	return len(trimmed) == 0 || bytes.Equal(trimmed, []byte("null"))
}
