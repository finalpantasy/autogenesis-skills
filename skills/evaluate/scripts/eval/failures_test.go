package main

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestHandleFailuresGroupsExactLocationsAndRedactsAbsolutePaths(t *testing.T) {
	log := `running 4 tests
test zeta ... FAILED
test alpha ... FAILED
test other ... FAILED
test relative ... FAILED

failures:
---- zeta stdout ----
thread 'zeta' (42020) panicked at C:\fixture\repo\src\disk.rs:21:7:
called Result::unwrap() on an Err value: Os { code: 121, kind: TimedOut, message: "The semaphore timeout period has expired." }
---- alpha stdout ----
thread 'alpha' panicked at C:\fixture\repo\src\disk.rs:21:7:
failed to read (os error 121)
---- other stdout ----
thread 'other' panicked at C:\fixture\repo\src\disk.rs:21:7:
access denied (os error 5)
---- relative stdout ----
thread 'relative' panicked at src\other.rs:8:2:
access denied (os error 5)
test result: FAILED. 0 passed; 4 failed; 0 ignored; 0 measured; 0 filtered out; finished in 0.01s`

	got, err := handleFailures([]byte(`{"log":` + quoteJSON(log) + `}`))
	if err != nil {
		t.Fatal(err)
	}
	report, ok := got.(failuresReport)
	if !ok {
		t.Fatalf("handleFailures returned %T, want failuresReport", got)
	}
	if report.UnattributedFailures != 0 || len(report.Groups) != 3 {
		t.Fatalf("report = %#v, want three attributed groups and no unattributed failures", report)
	}
	if got, want := report.Groups[0], (failureGroup{File: "disk.rs", Line: 21, Column: 7, OSCode: 5, Tests: []string{"other"}}); !equalFailureGroup(got, want) {
		t.Fatalf("first group = %#v, want %#v", got, want)
	}
	if got, want := report.Groups[1], (failureGroup{File: "disk.rs", Line: 21, Column: 7, OSCode: 121, Tests: []string{"alpha", "zeta"}}); !equalFailureGroup(got, want) {
		t.Fatalf("second group = %#v, want %#v", got, want)
	}
	if got, want := report.Groups[2], (failureGroup{File: "src/other.rs", Line: 8, Column: 2, OSCode: 5, Tests: []string{"relative"}}); !equalFailureGroup(got, want) {
		t.Fatalf("third group = %#v, want %#v", got, want)
	}
	encodedBytes, err := json.Marshal(report)
	if err != nil {
		t.Fatal(err)
	}
	encoded := string(encodedBytes)
	if strings.Contains(encoded, "fixture") || strings.Contains(encoded, "The semaphore timeout") {
		t.Fatalf("report leaked absolute path or raw log: %s", encoded)
	}
}

func TestHandleFailuresCountsUnattributedFailuresAndDoesNotTreatIncompleteLogsAsClean(t *testing.T) {
	log := `test test_with_os_error ... FAILED
test test_without_os_error ... FAILED
---- test_with_os_error stdout ----
thread 'test_with_os_error' panicked at src\disk.rs:4:9:
OS error 121
---- test_without_os_error stdout ----
thread 'test_without_os_error' panicked at src\other.rs:9:2:
assertion failed
test result: FAILED. 0 passed; 2 failed; 0 ignored; 0 measured; 0 filtered out; finished in 0.01s`

	got, err := handleFailures([]byte(`{"log":` + quoteJSON(log) + `}`))
	if err != nil {
		t.Fatal(err)
	}
	report := got.(failuresReport)
	if report.UnattributedFailures != 1 || len(report.Groups) != 1 {
		t.Fatalf("report = %#v, want one attributed group and one unattributed failure", report)
	}

	got, err = handleFailures([]byte(`{"log":"running 2 tests"}`))
	if err != nil {
		t.Fatal(err)
	}
	if report := got.(failuresReport); report.SummarySeen || report.UnattributedFailures != 0 || len(report.Groups) != 0 {
		t.Fatalf("incomplete log report = %#v, want no summary or invented failures", report)
	}
}

func TestHandleFailuresIgnoresSuccessfulPanicOutput(t *testing.T) {
	log := `running 2 tests
test caught_panic ... ok
test expected_panic - should panic ... ok

successes:
---- caught_panic stdout ----
thread 'caught_panic' panicked at src/caught.rs:3:4:
read failed (os error 5)
---- expected_panic - should panic stdout ----
thread 'expected_panic' panicked at src/expected.rs:8:2:
Os { code: 121, kind: TimedOut, message: "timeout" }
test result: ok. 2 passed; 0 failed; 0 ignored; 0 measured; 0 filtered out; finished in 0.01s`

	got, err := handleFailures([]byte(`{"log":` + quoteJSON(log) + `}`))
	if err != nil {
		t.Fatal(err)
	}
	report := got.(failuresReport)
	if !report.SummarySeen || report.UnattributedFailures != 0 || len(report.Groups) != 0 {
		t.Fatalf("report = %#v, want a clean summary without successful-test panic diagnostics", report)
	}
}

func TestHandleFailuresAttributesChildThreadPanicToEnclosingTest(t *testing.T) {
	log := `running 1 test
test parent_case ... FAILED

failures:
---- parent_case stdout ----
thread 'spawned-worker' (42020) panicked at src/disk.rs:12:3:
read failed (os error 121)
test result: FAILED. 0 passed; 1 failed; 0 ignored; 0 measured; 0 filtered out; finished in 0.01s`

	got, err := handleFailures([]byte(`{"log":` + quoteJSON(log) + `}`))
	if err != nil {
		t.Fatal(err)
	}
	report := got.(failuresReport)
	if report.UnattributedFailures != 0 || len(report.Groups) != 1 {
		t.Fatalf("report = %#v, want one attributed failure and no child-thread pseudo-test", report)
	}
	want := failureGroup{File: "src/disk.rs", Line: 12, Column: 3, OSCode: 121, Tests: []string{"parent_case"}}
	if !equalFailureGroup(report.Groups[0], want) {
		t.Fatalf("group = %#v, want %#v", report.Groups[0], want)
	}
}

func TestHandleFailuresClearsPanicLocationAtEveryTestBoundary(t *testing.T) {
	log := `running 2 tests
test first ... FAILED
thread 'first' panicked at src/first.rs:1:1:
test healthy ... ok
read failed (os error 5)
test result: FAILED. 1 passed; 1 failed; 0 ignored; 0 measured; 0 filtered out; finished in 0.01s`

	got, err := handleFailures([]byte(`{"log":` + quoteJSON(log) + `}`))
	if err != nil {
		t.Fatal(err)
	}
	report := got.(failuresReport)
	if report.UnattributedFailures != 1 || len(report.Groups) != 0 {
		t.Fatalf("report = %#v, want the first failure unattributed with no cross-test diagnostic", report)
	}
}

func TestHandleFailuresUsesStrictRequestDecoder(t *testing.T) {
	for _, input := range []string{
		`{"log":"test result: ok. 1 passed; 0 failed;","extra":true}`,
		`{"log":"test result: ok. 1 passed; 0 failed;","log":"test result: ok. 0 passed; 0 failed;"}`,
		`{}`,
	} {
		if _, err := handleFailures([]byte(input)); err == nil {
			t.Errorf("handleFailures(%s) succeeded, want strict decode or required-field error", input)
		}
	}
}

func quoteJSON(s string) string {
	return `"` + strings.NewReplacer(`\`, `\\`, `"`, `\"`, "\n", `\n`, "\r", `\r`, "\t", `\t`).Replace(s) + `"`
}

func equalFailureGroup(a, b failureGroup) bool {
	if a.File != b.File || a.Line != b.Line || a.Column != b.Column || a.OSCode != b.OSCode || len(a.Tests) != len(b.Tests) {
		return false
	}
	for i := range a.Tests {
		if a.Tests[i] != b.Tests[i] {
			return false
		}
	}
	return true
}

func TestNoAttributionAcrossSuites(t *testing.T) {
	log := `test same ... ok
successes:
---- same stdout ----
thread 'same' panicked at caught.rs:1:2:
os error 5
test result: ok. 1 passed; 0 failed;
test same ... FAILED
test result: FAILED. 0 passed; 1 failed;`
	raw, _ := json.Marshal(map[string]string{"log": log})
	got, err := handleFailures(raw)
	if err != nil {
		t.Fatal(err)
	}
	r := got.(failuresReport)
	if len(r.Groups) != 0 || r.UnattributedFailures != 1 {
		t.Fatalf("cross-suite contamination: %+v", r)
	}
}
