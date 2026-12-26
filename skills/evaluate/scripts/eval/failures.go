package main

import (
	"errors"
	"regexp"
	"slices"
	"strconv"
	"strings"
)

type failuresRequest struct {
	Log *string `json:"log"`
}

type failureGroup struct {
	File   string   `json:"file"`
	Line   int      `json:"line"`
	Column int      `json:"column"`
	OSCode int      `json:"os_code"`
	Tests  []string `json:"tests"`
}

type failuresReport struct {
	SummarySeen          bool           `json:"summary_seen"`
	Groups               []failureGroup `json:"groups"`
	UnattributedFailures int            `json:"unattributed_failures"`
}

type failureKey struct {
	file   string
	line   int
	column int
	osCode int
}

type panicLocation struct {
	test   string
	file   string
	line   int
	column int
}

var (
	testStatusRE   = regexp.MustCompile(`^test (.+) \.\.\. (ok|FAILED|ignored|measured|filtered out)$`)
	failureBlockRE = regexp.MustCompile(`^---- (.+) stdout ----$`)
	panicLineRE    = regexp.MustCompile(`^thread '([^']+)'(?: \([0-9]+\))? panicked at (.+):([0-9]+):([0-9]+):$`)
	legacyPanicRE  = regexp.MustCompile(`^thread '([^']+)' panicked at '.*', (.+):([0-9]+):([0-9]+)$`)
	osCodeRE       = regexp.MustCompile(`(?i)\bos error\s+([0-9]+)\b`)
	debugOSCodeRE  = regexp.MustCompile(`\bOs\s*\{\s*code:\s*([0-9]+)\b`)
	testResultRE   = regexp.MustCompile(`^test result: (FAILED|ok)\.`)
	failedCountRE  = regexp.MustCompile(`\b([0-9]+) failed;`)
)

// handleFailures summarizes Rust cargo test failures without returning log text
// or absolute source paths. A failure is attributed only when both its panic
// location and OS error code are present.
func handleFailures(input []byte) (any, error) {
	var request failuresRequest
	if err := decode(input, &request); err != nil {
		return nil, err
	}
	if request.Log == nil || strings.TrimSpace(*request.Log) == "" {
		return nil, errors.New("log is required")
	}

	candidateGroups := make(map[failureKey]map[string]struct{})
	failedTests := make(map[string]struct{})
	attributedTests := make(map[string]struct{})
	var currentTest string
	var currentLocation *panicLocation
	outputSection := ""
	sawResult := false
	groups := make(map[failureKey]map[string]struct{})
	ungrouped := 0
	// Cargo can concatenate multiple test binaries with identical test names.
	// Match failures to diagnostics within each harness summary only.
	finishSuite := func(reported int) {
		for key, tests := range candidateGroups {
			for test := range tests {
				if _, failed := failedTests[test]; !failed {
					continue
				}
				if groups[key] == nil {
					groups[key] = make(map[string]struct{})
				}
				groups[key][test] = struct{}{}
				attributedTests[test] = struct{}{}
			}
		}
		ungrouped += max(reported, len(failedTests)) - len(attributedTests)
		clear(candidateGroups)
		clear(failedTests)
		clear(attributedTests)
	}
	for _, line := range strings.Split(*request.Log, "\n") {
		line = strings.TrimSuffix(line, "\r")
		if line == "failures:" || line == "successes:" {
			outputSection = strings.TrimSuffix(line, ":")
			currentTest = ""
			currentLocation = nil
			continue
		}
		if match := testResultRE.FindStringSubmatch(line); match != nil {
			currentLocation = nil
			currentTest = ""
			outputSection = ""
			sawResult = true
			count := 0
			if match[1] == "FAILED" {
				count = 1
				if m := failedCountRE.FindStringSubmatch(line); m != nil {
					n, err := strconv.Atoi(m[1])
					if err != nil || n > 1000000000 || ungrouped > 1000000000-n {
						return nil, errors.New("invalid failure count")
					}
					count = max(n, 1)
				}
			}
			finishSuite(count)
			continue
		}
		if outputSection == "" {
			if match := testStatusRE.FindStringSubmatch(line); match != nil {
				currentLocation = nil
				currentTest = strings.TrimSpace(match[1])
				if currentTest != "" && match[2] == "FAILED" {
					failedTests[currentTest] = struct{}{}
				}
				continue
			}
		}
		if match := failureBlockRE.FindStringSubmatch(line); match != nil {
			currentTest = strings.TrimSpace(match[1])
			currentLocation = nil
			if currentTest != "" && outputSection != "successes" {
				failedTests[currentTest] = struct{}{}
			}
			continue
		}

		if match := panicLineRE.FindStringSubmatch(line); match != nil {
			test := currentTest
			if test == "" {
				test = match[1]
			}
			lineNo, _ := strconv.Atoi(match[3])
			column, _ := strconv.Atoi(match[4])
			currentLocation = &panicLocation{test: test, file: match[2], line: lineNo, column: column}
			continue
		}
		if match := legacyPanicRE.FindStringSubmatch(line); match != nil {
			test := currentTest
			if test == "" {
				test = match[1]
			}
			lineNo, _ := strconv.Atoi(match[3])
			column, _ := strconv.Atoi(match[4])
			currentLocation = &panicLocation{test: test, file: match[2], line: lineNo, column: column}
			continue
		}

		codeMatch := osCodeRE.FindStringSubmatch(line)
		if codeMatch == nil {
			codeMatch = debugOSCodeRE.FindStringSubmatch(line)
		}
		if codeMatch == nil || currentLocation == nil {
			continue
		}
		code, err := strconv.Atoi(codeMatch[1])
		if err != nil {
			continue
		}
		key := failureKey{file: currentLocation.file, line: currentLocation.line, column: currentLocation.column, osCode: code}
		if candidateGroups[key] == nil {
			candidateGroups[key] = make(map[string]struct{})
		}
		candidateGroups[key][currentLocation.test] = struct{}{}
		currentLocation = nil
	}

	finishSuite(0)
	keys := make([]failureKey, 0, len(groups))
	for key := range groups {
		keys = append(keys, key)
	}
	slices.SortFunc(keys, func(a, b failureKey) int {
		if a.file != b.file {
			return strings.Compare(a.file, b.file)
		}
		if a.line != b.line {
			return a.line - b.line
		}
		if a.column != b.column {
			return a.column - b.column
		}
		return a.osCode - b.osCode
	})

	report := failuresReport{Groups: make([]failureGroup, 0, len(keys))}
	for _, key := range keys {
		tests := make([]string, 0, len(groups[key]))
		for test := range groups[key] {
			tests = append(tests, test)
		}
		slices.Sort(tests)
		report.Groups = append(report.Groups, failureGroup{
			File: safeFailureFile(key.file), Line: key.line, Column: key.column,
			OSCode: key.osCode, Tests: tests,
		})
	}

	report.UnattributedFailures = ungrouped
	report.SummarySeen = sawResult
	return report, nil
}

func safeFailureFile(file string) string {
	normalized := strings.ReplaceAll(file, "\\", "/")
	abs := strings.HasPrefix(normalized, "/") ||
		(len(normalized) >= 2 && ((normalized[0] >= 'A' && normalized[0] <= 'Z') || (normalized[0] >= 'a' && normalized[0] <= 'z')) && normalized[1] == ':')
	if abs {
		if slash := strings.LastIndexByte(normalized, '/'); slash >= 0 {
			normalized = normalized[slash+1:]
		}
	}
	return normalized
}
