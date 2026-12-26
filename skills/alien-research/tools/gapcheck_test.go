package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

func jsonRecord(t *testing.T, kind, id, job, method, bridge string) string {
	t.Helper()
	fields := map[string]string{
		"kind": kind,
		"id":   id,
		"url":  "https://evidence.example.org/source",
		"note": "Evidence identifies this record.",
	}
	if job != "" {
		fields["job"] = job
	}
	if method != "" {
		fields["method"] = method
	}
	if bridge != "" {
		fields["bridge"] = bridge
	}
	encoded, err := json.Marshal(fields)
	if err != nil {
		t.Fatal(err)
	}
	return string(encoded)
}

func TestDirectMapKeepsOnlySharedBridgeWitnesses(t *testing.T) {
	records := []record{
		{kind: "need", id: "n-valid", job: "job-a", bridge: "bridge-valid"},
		{kind: "method", id: "m-valid", job: "job-a", method: "method-x", bridge: "bridge-valid"},
		{kind: "need", id: "n-unpaired", job: "job-a", bridge: "bridge-need-only"},
		{kind: "method", id: "m-unpaired", job: "job-a", method: "method-x", bridge: "bridge-method-only"},
	}

	got, err := buildResult(records)
	if err != nil {
		t.Fatalf("buildResult: %v", err)
	}
	want := []directMatch{{
		Job: "job-a", Method: "method-x",
		NeedIDs: []string{"n-valid"}, MethodIDs: []string{"m-valid"},
		Bridges: []bridgeEvidence{{
			Bridge: "bridge-valid", NeedIDs: []string{"n-valid"}, MethodIDs: []string{"m-valid"},
		}},
	}}
	if !reflect.DeepEqual(got.DirectMatches, want) {
		t.Fatalf("direct matches include non-witness records: got %#v, want %#v", got.DirectMatches, want)
	}
}

func TestMapExampleQuestionBecomesSuppressedAfterFinalRecord(t *testing.T) {
	data, err := os.ReadFile(filepath.Join("..", "references", "map.md"))
	if err != nil {
		t.Fatal(err)
	}
	text := strings.ReplaceAll(string(data), "\r\n", "\n")
	_, section, ok := strings.Cut(text, "## Try a known case\n")
	if !ok {
		t.Fatal("map.md has no known-case section")
	}
	if end := strings.Index(section, "\n## "); end >= 0 {
		section = section[:end]
	}
	_, example, ok := strings.Cut(section, "```jsonl\n")
	if !ok {
		t.Fatal("known-case section has no JSONL example")
	}
	end := strings.Index(example, "\n```")
	if end < 0 {
		t.Fatal("known-case JSONL example is not closed")
	}
	payload := example[:end]
	records := strings.Split(payload, "\n")
	if len(records) != 3 {
		t.Fatalf("known-case JSONL example has %d records, want 3", len(records))
	}

	open, err := check([]byte(strings.Join(records[:2], "\n")))
	if err != nil {
		t.Fatal(err)
	}
	if len(open.Questions) != 1 || len(open.Suppressed) != 0 {
		t.Fatalf("before final record: questions=%#v suppressed=%#v", open.Questions, open.Suppressed)
	}
	question := open.Questions[0]
	if question.Job != "same-host-rust-compiles" || question.Method != "single-flight" ||
		!equalStrings(question.NeedIDs, []string{"n1"}) || !equalStrings(question.MethodIDs, []string{"m1"}) {
		t.Fatalf("question before final record = %#v", question)
	}

	closed, err := check([]byte(payload))
	if err != nil {
		t.Fatal(err)
	}
	if len(closed.Questions) != 0 || len(closed.Suppressed) != 1 {
		t.Fatalf("after final record: questions=%#v suppressed=%#v", closed.Questions, closed.Suppressed)
	}
	pair := closed.Suppressed[0]
	if pair.Job != question.Job || pair.Method != question.Method ||
		!equalStrings(pair.NeedIDs, question.NeedIDs) || !equalStrings(pair.MethodIDs, question.MethodIDs) ||
		!equalSuppressions(pair.Suppressions, []suppression{{Kind: "covered", ID: "c1"}}) {
		t.Fatalf("suppressed pair after final record = %#v", pair)
	}
}

func TestBuildResultPairsAcrossDifferentOrUnspecifiedJobsAndDeduplicates(t *testing.T) {
	input := strings.Join([]string{
		jsonRecord(t, "need", "n2", "job-a", "", "bridge-one"),
		jsonRecord(t, "need", "n1", "job-a", "", "bridge-two"),
		jsonRecord(t, "method", "m1", "job-b", "method-x", "bridge-one"),
		jsonRecord(t, "method", "m2", "", "method-x", "bridge-two"),
		jsonRecord(t, "need", "n3", "job-b", "", "same-job"),
		jsonRecord(t, "method", "m3", "job-b", "method-same", "same-job"),
		jsonRecord(t, "method", "m4", "job-c", "method-no-bridge", "unused-bridge"),
	}, "\n")

	out, err := check([]byte(input))
	if err != nil {
		t.Fatal(err)
	}
	if len(out.Questions) != 1 || len(out.Suppressed) != 0 || len(out.DirectMatches) != 1 {
		t.Fatalf("unexpected result: %#v", out)
	}
	pair := out.Questions[0]
	if pair.Job != "job-a" || pair.Method != "method-x" {
		t.Fatalf("wrong proposed pair: %#v", pair)
	}
	if want := []string{"n1", "n2"}; !equalStrings(pair.NeedIDs, want) {
		t.Fatalf("need evidence IDs = %v, want %v", pair.NeedIDs, want)
	}
	if want := []string{"m1", "m2"}; !equalStrings(pair.MethodIDs, want) {
		t.Fatalf("method evidence IDs = %v, want %v", pair.MethodIDs, want)
	}
	if len(pair.Bridges) != 2 || pair.Bridges[0].Bridge != "bridge-one" || pair.Bridges[1].Bridge != "bridge-two" {
		t.Fatalf("bridge matches are not sorted or complete: %#v", pair.Bridges)
	}
	if !equalStrings(pair.Bridges[0].NeedIDs, []string{"n2"}) || !equalStrings(pair.Bridges[0].MethodIDs, []string{"m1"}) {
		t.Fatalf("bridge-one matched IDs = %#v", pair.Bridges[0])
	}
	if !equalStrings(pair.Bridges[1].NeedIDs, []string{"n1"}) || !equalStrings(pair.Bridges[1].MethodIDs, []string{"m2"}) {
		t.Fatalf("bridge-two matched IDs = %#v", pair.Bridges[1])
	}
	direct := out.DirectMatches[0]
	if direct.Job != "job-b" || direct.Method != "method-same" ||
		!equalStrings(direct.NeedIDs, []string{"n3"}) || !equalStrings(direct.MethodIDs, []string{"m3"}) ||
		len(direct.Bridges) != 1 || direct.Bridges[0].Bridge != "same-job" {
		t.Fatalf("same-job evidence was not retained as a direct match: %#v", direct)
	}
}

func TestCoveredAndBlockerSuppressExactPairAcrossBridges(t *testing.T) {
	input := strings.Join([]string{
		jsonRecord(t, "need", "n1", "job-a", "", "bridge-one"),
		jsonRecord(t, "method", "m1", "job-b", "method-x", "bridge-one"),
		jsonRecord(t, "need", "n2", "job-a", "", "bridge-two"),
		jsonRecord(t, "method", "m2", "job-b", "method-x", "bridge-two"),
		jsonRecord(t, "covered", "c1", "job-a", "method-x", ""),
		jsonRecord(t, "blocker", "b1", "job-a", "method-x", ""),
		jsonRecord(t, "covered", "c2", "job-other", "method-x", ""),
	}, "\n")

	out, err := check([]byte(input))
	if err != nil {
		t.Fatal(err)
	}
	if len(out.Questions) != 0 || len(out.Suppressed) != 1 || len(out.OrphanSuppressions) != 1 {
		t.Fatalf("unexpected result: %#v", out)
	}
	pair := out.Suppressed[0]
	if pair.Job != "job-a" || pair.Method != "method-x" {
		t.Fatalf("wrong suppressed pair: %#v", pair)
	}
	if want := []string{"n1", "n2"}; !equalStrings(pair.NeedIDs, want) {
		t.Fatalf("need evidence IDs = %v, want %v", pair.NeedIDs, want)
	}
	if want := []string{"m1", "m2"}; !equalStrings(pair.MethodIDs, want) {
		t.Fatalf("method evidence IDs = %v, want %v", pair.MethodIDs, want)
	}
	if len(pair.Bridges) != 2 || pair.Bridges[0].Bridge != "bridge-one" || pair.Bridges[1].Bridge != "bridge-two" {
		t.Fatalf("bridge matches are not sorted or complete: %#v", pair.Bridges)
	}
	if !equalStrings(pair.Bridges[0].NeedIDs, []string{"n1"}) || !equalStrings(pair.Bridges[0].MethodIDs, []string{"m1"}) {
		t.Fatalf("bridge-one matched IDs = %#v", pair.Bridges[0])
	}
	if !equalStrings(pair.Bridges[1].NeedIDs, []string{"n2"}) || !equalStrings(pair.Bridges[1].MethodIDs, []string{"m2"}) {
		t.Fatalf("bridge-two matched IDs = %#v", pair.Bridges[1])
	}
	if len(pair.Suppressions) != 2 || pair.Suppressions[0] != (suppression{Kind: "blocker", ID: "b1"}) || pair.Suppressions[1] != (suppression{Kind: "covered", ID: "c1"}) {
		t.Fatalf("suppression reasons = %#v", pair.Suppressions)
	}
	if !pair.ReviewRequired {
		t.Fatal("mixed covered and blocker reasons should require review")
	}
	if orphan := out.OrphanSuppressions[0]; orphan.Job != "job-other" || orphan.Method != "method-x" || orphan.Reason != "no_candidate_pair" || !equalSuppressions(orphan.Suppressions, []suppression{{Kind: "covered", ID: "c2"}}) {
		t.Fatalf("unmatched covered reason = %#v", orphan)
	}
}

func TestBuildResultDoesNotCrossJoinEvidenceFromDifferentBridges(t *testing.T) {
	input := strings.Join([]string{
		jsonRecord(t, "need", "n-one", "job-a", "", "bridge-one"),
		jsonRecord(t, "need", "n-two", "job-a", "", "bridge-two"),
		jsonRecord(t, "method", "m-one", "job-b", "method-x", "bridge-one"),
		jsonRecord(t, "method", "m-two", "job-b", "method-x", "bridge-two"),
	}, "\n")

	out, err := check([]byte(input))
	if err != nil {
		t.Fatal(err)
	}
	if len(out.Questions) != 1 {
		t.Fatalf("questions = %#v", out.Questions)
	}
	bridges := out.Questions[0].Bridges
	if len(bridges) != 2 || bridges[0].Bridge != "bridge-one" || bridges[1].Bridge != "bridge-two" {
		t.Fatalf("bridge matches = %#v", bridges)
	}
	if !equalStrings(bridges[0].NeedIDs, []string{"n-one"}) || !equalStrings(bridges[0].MethodIDs, []string{"m-one"}) {
		t.Fatalf("bridge-one has cross-joined evidence: %#v", bridges[0])
	}
	if !equalStrings(bridges[1].NeedIDs, []string{"n-two"}) || !equalStrings(bridges[1].MethodIDs, []string{"m-two"}) {
		t.Fatalf("bridge-two has cross-joined evidence: %#v", bridges[1])
	}
}

func TestDirectMatchesRequireExactVersionedJobAndSharedBridge(t *testing.T) {
	input := strings.Join([]string{
		jsonRecord(t, "need", "n-v1", "job-a:v1", "", "bridge-one"),
		jsonRecord(t, "method", "m-v1", "job-a:v1", "method-direct", "bridge-one"),
		jsonRecord(t, "method", "m-v2", "job-a:v2", "method-transfer", "bridge-one"),
		jsonRecord(t, "need", "n-no-overlap", "job-gap", "", "bridge-need-only"),
		jsonRecord(t, "method", "m-no-overlap", "job-gap", "method-no-overlap", "bridge-method-only"),
	}, "\n")

	out, err := check([]byte(input))
	if err != nil {
		t.Fatal(err)
	}
	if len(out.DirectMatches) != 1 || len(out.Questions) != 1 || len(out.Suppressed) != 0 {
		t.Fatalf("unexpected versioned or non-overlapping matches: %#v", out)
	}
	direct := out.DirectMatches[0]
	if direct.Job != "job-a:v1" || direct.Method != "method-direct" ||
		!equalStrings(direct.NeedIDs, []string{"n-v1"}) || !equalStrings(direct.MethodIDs, []string{"m-v1"}) {
		t.Fatalf("exact versioned direct match = %#v", direct)
	}
	transfer := out.Questions[0]
	if transfer.Job != "job-a:v1" || transfer.Method != "method-transfer" ||
		!equalStrings(transfer.NeedIDs, []string{"n-v1"}) || !equalStrings(transfer.MethodIDs, []string{"m-v2"}) {
		t.Fatalf("different version should remain a transfer question: %#v", transfer)
	}
}

func TestDirectAndTransferEvidenceForSamePairKeepReasonsSeparate(t *testing.T) {
	input := strings.Join([]string{
		jsonRecord(t, "need", "n1", "job-a", "", "bridge-one"),
		jsonRecord(t, "method", "m-direct", "job-a", "method-x", "bridge-one"),
		jsonRecord(t, "method", "m-transfer", "job-b", "method-x", "bridge-one"),
		jsonRecord(t, "covered", "c1", "job-a", "method-x", ""),
		jsonRecord(t, "blocker", "b1", "job-a", "method-x", ""),
	}, "\n")

	out, err := check([]byte(input))
	if err != nil {
		t.Fatal(err)
	}
	if len(out.Questions) != 0 || len(out.Suppressed) != 1 || len(out.DirectMatches) != 1 || len(out.OrphanSuppressions) != 0 {
		t.Fatalf("direct and transfer evidence were not both matched: %#v", out)
	}
	transfer := out.Suppressed[0]
	direct := out.DirectMatches[0]
	wantReasons := []suppression{{Kind: "blocker", ID: "b1"}, {Kind: "covered", ID: "c1"}}
	if transfer.Job != "job-a" || transfer.Method != "method-x" || !equalStrings(transfer.MethodIDs, []string{"m-transfer"}) ||
		!transfer.ReviewRequired || !equalSuppressions(transfer.Suppressions, wantReasons) {
		t.Fatalf("transfer evidence = %#v", transfer)
	}
	if direct.Job != "job-a" || direct.Method != "method-x" || !equalStrings(direct.MethodIDs, []string{"m-direct"}) ||
		!direct.ReviewRequired || !equalSuppressions(direct.Suppressions, wantReasons) {
		t.Fatalf("direct evidence = %#v", direct)
	}

	encoded, err := encodeResult(out)
	if err != nil {
		t.Fatal(err)
	}
	var decoded result
	if err := json.Unmarshal(encoded, &decoded); err != nil || len(decoded.DirectMatches) != 1 {
		t.Fatalf("direct_matches JSON decode: result=%#v error=%v JSON=%q", decoded, err, encoded)
	}
}

func TestBuildResultDirectMatchReceivesConflictingReasons(t *testing.T) {
	input := strings.Join([]string{
		jsonRecord(t, "need", "n1", "job-a", "", "bridge-one"),
		jsonRecord(t, "method", "m1", "job-a", "method-x", "bridge-one"),
		jsonRecord(t, "covered", "c1", "job-a", "method-x", ""),
		jsonRecord(t, "blocker", "b1", "job-a", "method-x", ""),
	}, "\n")

	out, err := check([]byte(input))
	if err != nil {
		t.Fatal(err)
	}
	if len(out.Questions) != 0 || len(out.Suppressed) != 0 || len(out.OrphanSuppressions) != 0 || len(out.DirectMatches) != 1 {
		t.Fatalf("unexpected result: %#v", out)
	}
	match := out.DirectMatches[0]
	if match.Job != "job-a" || match.Method != "method-x" {
		t.Fatalf("direct match = %#v", match)
	}
	if !match.ReviewRequired || !equalSuppressions(match.Suppressions, []suppression{{Kind: "blocker", ID: "b1"}, {Kind: "covered", ID: "c1"}}) {
		t.Fatalf("direct reasons = %#v", match)
	}
}

func TestCoveredSameHostPairLeavesDifferentCrossHostPair(t *testing.T) {
	input := strings.Join([]string{
		jsonRecord(t, "need", "n-same", "job-method-host", "", "bridge-one"),
		jsonRecord(t, "need", "n-covered", "job-covered", "", "bridge-one"),
		jsonRecord(t, "need", "n-open", "job-open", "", "bridge-one"),
		jsonRecord(t, "method", "m1", "job-method-host", "method-x", "bridge-one"),
		jsonRecord(t, "covered", "c1", "job-covered", "method-x", ""),
	}, "\n")

	out, err := check([]byte(input))
	if err != nil {
		t.Fatal(err)
	}
	if len(out.Questions) != 1 || len(out.Suppressed) != 1 || len(out.DirectMatches) != 1 {
		t.Fatalf("unexpected result: %#v", out)
	}
	if pair := out.Questions[0]; pair.Job != "job-open" || pair.Method != "method-x" || !equalStrings(pair.NeedIDs, []string{"n-open"}) {
		t.Fatalf("open cross-host pair = %#v", pair)
	}
	if pair := out.Suppressed[0]; pair.Job != "job-covered" || pair.Method != "method-x" || !equalStrings(pair.NeedIDs, []string{"n-covered"}) {
		t.Fatalf("covered cross-host pair = %#v", pair)
	}
	if match := out.DirectMatches[0]; match.Job != "job-method-host" || match.Method != "method-x" || !equalStrings(match.NeedIDs, []string{"n-same"}) {
		t.Fatalf("same-job direct match = %#v", match)
	}
}

func TestCheckRejectsMalformedRecordsAndURLs(t *testing.T) {
	validNeed := jsonRecord(t, "need", "n1", "job-a", "", "bridge-one")
	tests := []struct {
		name  string
		input string
		want  string
	}{
		{"unknown kind", strings.Replace(validNeed, `"need"`, `"unknown"`, 1), "invalid kind"},
		{"missing job", jsonRecord(t, "need", "n1", "", "", "bridge-one"), "requires a stable job key"},
		{"missing bridge", jsonRecord(t, "need", "n1", "job-a", "", ""), "requires a stable bridge key"},
		{"empty note", `{"kind":"need","id":"n1","job":"job-a","bridge":"bridge-one","url":"https://evidence.example.org/x","note":"  "}`, "must not be empty"},
		{"missing URL", `{"kind":"need","id":"n1","job":"job-a","bridge":"bridge-one","note":"Evidence."}`, "url must be"},
		{"HTTP URL", strings.Replace(validNeed, "https://", "http://", 1), "absolute HTTPS URL with a plausible external host"},
		{"credentials", strings.Replace(validNeed, "https://evidence.example.org", "https://user:secret@evidence.example.org", 1), "absolute HTTPS URL with a plausible external host"},
		{"private IP URL", strings.Replace(validNeed, "https://evidence.example.org", "https://10.0.0.1", 1), "absolute HTTPS URL with a plausible external host"},
		{"excessive port", strings.Replace(validNeed, "https://evidence.example.org", "https://evidence.example.org:65536", 1), "absolute HTTPS URL with a plausible external host"},
		{"abbreviated numeric host", strings.Replace(validNeed, "https://evidence.example.org", "https://127.1", 1), "absolute HTTPS URL with a plausible external host"},
		{"local URL", strings.Replace(validNeed, "https://evidence.example.org", "https://service.local", 1), "absolute HTTPS URL with a plausible external host"},
		{"unexpected field", strings.TrimSuffix(validNeed, "}") + `,"extra":"x"}`, `unexpected field "extra"`},
		{"duplicate JSON field", strings.TrimSuffix(validNeed, "}") + `,"id":"n2"}`, `duplicate JSON field "id"`},
		{"trailing garbage", validNeed + " garbage", "trailing JSON or garbage"},
		{"wrong field type", strings.Replace(validNeed, `"id":"n1"`, `"id":null`, 1), `field "id" must be a string`},
		// The type error must precede conversion of any nested value.
		{"nested note object", strings.Replace(validNeed, `"note":"Evidence identifies this record."`, `"note":{"nested":[1e1000]}`, 1), `field "note" must be a string`},
		{"nested URL array", strings.Replace(validNeed, `"url":"https://evidence.example.org/source"`, `"url":[{"nested":1e1000}]`, 1), `field "url" must be a string`},
		{"need with method", jsonRecord(t, "need", "n1", "job-a", "method-x", "bridge-one"), "does not accept a method field"},
		{"covered with bridge", jsonRecord(t, "covered", "c1", "job-a", "method-x", "bridge-one"), "does not accept a bridge field"},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			_, err := check([]byte(test.input))
			if err == nil || !strings.Contains(err.Error(), test.want) {
				t.Fatalf("error = %v, want substring %q", err, test.want)
			}
			if !strings.Contains(err.Error(), "line 1:") {
				t.Fatalf("error lacks line number: %v", err)
			}
		})
	}
}

func TestCheckRejectsUnpairedSurrogateEscapesBeforeBlockerSuppression(t *testing.T) {
	inputPrefix := strings.Join([]string{
		jsonRecord(t, "need", "n1", "job-a", "", "bridge-one"),
		jsonRecord(t, "method", "m1", "job-b", "method-x", "bridge-one"),
	}, "\n")
	validURL := `"https://evidence.example.org/blocker"`
	validNote := `"Blocker evidence."`
	tests := []struct {
		name     string
		urlJSON  string
		noteJSON string
		wantErr  bool
	}{
		{"high surrogate in blocker URL", `"https://evidence.example.org/\uD800"`, validNote, true},
		{"low surrogate in blocker URL", `"https://evidence.example.org/\uDC00"`, validNote, true},
		{"high surrogate in blocker note", validURL, `"unpaired \uD800"`, true},
		{"low surrogate in blocker note", validURL, `"unpaired \uDC00"`, true},
		{"paired surrogate in blocker URL", `"https://evidence.example.org/\uD83D\uDE00"`, validNote, false},
		{"paired surrogate in blocker note", validURL, `"paired \uD83D\uDE00"`, false},
		{"escaped U+FFFD in blocker note", validURL, `"replacement \uFFFD"`, false},
		{"literal U+FFFD in blocker note", validURL, `"replacement �"`, false},
		{"escaped backslash before surrogate text", validURL, `"literal \\uD800"`, false},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			blocker := `{"kind":"blocker","id":"b1","job":"job-a","method":"method-x","url":` + test.urlJSON + `,"note":` + test.noteJSON + `}`
			input := inputPrefix + "\n" + blocker
			out, err := check([]byte(input))
			if test.wantErr {
				if err == nil || !strings.Contains(err.Error(), "unpaired UTF-16 surrogate escape") {
					t.Fatalf("error = %v, want unpaired surrogate rejection", err)
				}
				if !strings.Contains(err.Error(), "line 3:") {
					t.Fatalf("error lacks blocker line number: %v", err)
				}
				return
			}
			if err != nil {
				t.Fatalf("valid blocker text rejected: %v", err)
			}
			if len(out.Questions) != 0 || len(out.Suppressed) != 1 || len(out.OrphanSuppressions) != 0 {
				t.Fatalf("valid blocker did not suppress exactly its candidate: %#v", out)
			}
			if got := out.Suppressed[0].Suppressions; !equalSuppressions(got, []suppression{{Kind: "blocker", ID: "b1"}}) {
				t.Fatalf("blocker suppressions = %#v", got)
			}
		})
	}
}

func TestCheckRejectsEmptyInvalidUTF8BlankLinesAndDuplicateIDs(t *testing.T) {
	if _, err := check(nil); err == nil || !strings.Contains(err.Error(), "line 1:") {
		t.Fatalf("empty input error = %v", err)
	}
	valid := jsonRecord(t, "need", "n1", "job-a", "", "bridge-one")
	invalidUTF8 := append([]byte(valid+"\n"), []byte{0xff, '\n'}...)
	if _, err := check(invalidUTF8); err == nil || !strings.Contains(err.Error(), "line 2: record is not valid UTF-8") {
		t.Fatalf("invalid UTF-8 error = %v", err)
	}
	if _, err := check([]byte(valid + "\n\n")); err == nil || !strings.Contains(err.Error(), "line 2: blank JSONL record") {
		t.Fatalf("blank-line error = %v", err)
	}
	duplicate := valid + "\n" + jsonRecord(t, "method", "n1", "job-b", "method-x", "bridge-one")
	if _, err := check([]byte(duplicate)); err == nil || !strings.Contains(err.Error(), `line 2: duplicate id "n1"`) {
		t.Fatalf("duplicate-ID error = %v", err)
	}
}

func TestParseRecordsCountsLinesBeforeSplittingLargeBlankInput(t *testing.T) {
	input := bytes.Repeat([]byte{'\n'}, maxInputBytes)
	_, err := parseRecords(input)
	if err == nil || !strings.Contains(err.Error(), "line 2001: record limit 2000 exceeded") {
		t.Fatalf("line-limit error = %v", err)
	}
}

func TestRunWritesNoPartialOutputOnError(t *testing.T) {
	valid := jsonRecord(t, "need", "n1", "job-a", "", "bridge-one")
	var stdout, stderr bytes.Buffer
	code := run([]string{"-"}, strings.NewReader(valid+"\n{}\n"), &stdout, &stderr)
	if code != 1 || stdout.Len() != 0 || !strings.Contains(stderr.String(), "line 2:") {
		t.Fatalf("code=%d stdout=%q stderr=%q", code, stdout.String(), stderr.String())
	}

	stdout.Reset()
	stderr.Reset()
	code = run(nil, strings.NewReader(""), &stdout, &stderr)
	if code != 2 || stdout.Len() != 0 || !strings.Contains(stderr.String(), usage) {
		t.Fatalf("usage code=%d stdout=%q stderr=%q", code, stdout.String(), stderr.String())
	}
}

func TestRunRejectsNetworkPathsAndNonRegularFiles(t *testing.T) {
	var stdout, stderr bytes.Buffer
	code := run([]string{`\\server\share\evidence.jsonl`}, strings.NewReader(""), &stdout, &stderr)
	if code != 1 || stdout.Len() != 0 || !strings.Contains(stderr.String(), "network paths") {
		t.Fatalf("network path code=%d stdout=%q stderr=%q", code, stdout.String(), stderr.String())
	}

	stdout.Reset()
	stderr.Reset()
	code = run([]string{t.TempDir()}, strings.NewReader(""), &stdout, &stderr)
	if code != 1 || stdout.Len() != 0 || !strings.Contains(stderr.String(), "regular file") {
		t.Fatalf("directory code=%d stdout=%q stderr=%q", code, stdout.String(), stderr.String())
	}
}

func TestBuildResultRejectsExcessivePairing(t *testing.T) {
	var input strings.Builder
	for i := 0; i < 317; i++ {
		if input.Len() > 0 {
			input.WriteByte('\n')
		}
		fmt.Fprintf(&input, `{"kind":"need","id":"need-%03d","job":"job-a","bridge":"bridge-one","url":"https://evidence.example.org/n","note":"Need evidence."}`, i)
	}
	for i := 0; i < 317; i++ {
		input.WriteByte('\n')
		fmt.Fprintf(&input, `{"kind":"method","id":"method-%03d","job":"job-b","method":"method-x","bridge":"bridge-one","url":"https://evidence.example.org/m","note":"Method evidence."}`, i)
	}
	_, err := check([]byte(input.String()))
	if err == nil || !strings.Contains(err.Error(), "candidate pairing limit") {
		t.Fatalf("pairing-limit error = %v", err)
	}
}

func TestBuildResultRejectsExcessiveOutputPairs(t *testing.T) {
	var input strings.Builder
	for i := 0; i < 199; i++ {
		if input.Len() > 0 {
			input.WriteByte('\n')
		}
		fmt.Fprintf(&input, `{"kind":"need","id":"need-%03d","job":"job-%03d","bridge":"bridge-one","url":"https://evidence.example.org/n","note":"Need evidence."}`, i, i)
	}
	for i := 0; i < 501; i++ {
		input.WriteByte('\n')
		fmt.Fprintf(&input, `{"kind":"method","id":"method-%03d","job":"job-origin","method":"method-%03d","bridge":"bridge-one","url":"https://evidence.example.org/m","note":"Method evidence."}`, i, i)
	}
	_, err := check([]byte(input.String()))
	if err == nil || !strings.Contains(err.Error(), "output pair limit") {
		t.Fatalf("output-limit error = %v", err)
	}
}

func TestBuildResultCombinesDirectAndTransferOutputPairLimit(t *testing.T) {
	var input strings.Builder
	for i := 0; i < 100; i++ {
		if input.Len() > 0 {
			input.WriteByte('\n')
		}
		input.WriteString(jsonRecord(t, "need", fmt.Sprintf("need-%03d", i), fmt.Sprintf("job-%03d", i), "", "bridge-one"))
	}
	for i := 0; i < 201; i++ {
		input.WriteByte('\n')
		input.WriteString(jsonRecord(t, "method", fmt.Sprintf("method-id-%03d", i), "job-000", fmt.Sprintf("method-%03d", i), "bridge-one"))
	}

	_, err := check([]byte(input.String()))
	if err == nil || !strings.Contains(err.Error(), "output pair limit") {
		t.Fatalf("combined direct and transfer output-limit error = %v", err)
	}
}

func TestBuildResultOutputOrderIsIndependentOfInputOrder(t *testing.T) {
	records := []string{
		jsonRecord(t, "need", "n-z", "job-z", "", "bridge-z"),
		jsonRecord(t, "need", "n-a", "job-a", "", "bridge-a"),
		jsonRecord(t, "need", "n-b", "job-a", "", "bridge-b"),
		jsonRecord(t, "method", "m-z", "job-origin", "method-z", "bridge-z"),
		jsonRecord(t, "method", "m-a", "job-origin", "method-a", "bridge-a"),
		jsonRecord(t, "method", "m-b", "job-origin", "method-a", "bridge-b"),
		jsonRecord(t, "method", "m-direct-z", "job-z", "method-z", "bridge-z"),
		jsonRecord(t, "method", "m-direct-a", "job-a", "method-a", "bridge-a"),
		jsonRecord(t, "covered", "c-z", "job-z", "method-z", ""),
		jsonRecord(t, "blocker", "b-a", "job-missing", "method-a", ""),
	}
	first, err := check([]byte(strings.Join(records, "\n")))
	if err != nil {
		t.Fatal(err)
	}
	for left, right := 0, len(records)-1; left < right; left, right = left+1, right-1 {
		records[left], records[right] = records[right], records[left]
	}
	second, err := check([]byte(strings.Join(records, "\n")))
	if err != nil {
		t.Fatal(err)
	}
	firstJSON, err := json.Marshal(first)
	if err != nil {
		t.Fatal(err)
	}
	secondJSON, err := json.Marshal(second)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(firstJSON, secondJSON) {
		t.Fatalf("output differs by input order:\nfirst:  %s\nsecond: %s", firstJSON, secondJSON)
	}
	if len(first.DirectMatches) != 2 || first.DirectMatches[0].Job != "job-a" || first.DirectMatches[0].Method != "method-a" ||
		first.DirectMatches[1].Job != "job-z" || first.DirectMatches[1].Method != "method-z" {
		t.Fatalf("direct matches are not sorted or complete: %#v", first.DirectMatches)
	}
}

func TestRunEmitsBridgeAndOrphanFieldsInJSON(t *testing.T) {
	input := strings.Join([]string{
		jsonRecord(t, "need", "n1", "job-a", "", "bridge-one"),
		jsonRecord(t, "method", "m1", "job-b", "method-x", "bridge-one"),
		jsonRecord(t, "covered", "c1", "job-missing", "method-x", ""),
	}, "\n")
	var stdout, stderr bytes.Buffer
	if code := run([]string{"-"}, strings.NewReader(input), &stdout, &stderr); code != 0 {
		t.Fatalf("code=%d stdout=%q stderr=%q", code, stdout.String(), stderr.String())
	}
	var got result
	if err := json.Unmarshal(stdout.Bytes(), &got); err != nil {
		t.Fatalf("invalid JSON output: %v (%q)", err, stdout.String())
	}
	if len(got.Questions) != 1 || len(got.Questions[0].Bridges) != 1 || len(got.OrphanSuppressions) != 1 {
		t.Fatalf("JSON output lost bridge or orphan evidence: %#v", got)
	}
}

func TestRunPreservesCompactJSONEncoding(t *testing.T) {
	input := strings.Join([]string{
		jsonRecord(t, "need", "n1", "job-a", "", "bridge-one"),
		jsonRecord(t, "method", "m1", "job-b", "method-x", "bridge-one"),
	}, "\n")
	var stdout, stderr bytes.Buffer
	if code := run([]string{"-"}, strings.NewReader(input), &stdout, &stderr); code != 0 {
		t.Fatalf("code=%d stdout=%q stderr=%q", code, stdout.String(), stderr.String())
	}
	want := `{"questions":[{"job":"job-a","method":"method-x","need_ids":["n1"],"method_ids":["m1"],"bridges":[{"bridge":"bridge-one","need_ids":["n1"],"method_ids":["m1"]}]}],"suppressed":[],"orphan_suppressions":[]}` + "\n"
	if stdout.String() != want {
		t.Fatalf("JSON output changed:\ngot:  %q\nwant: %q", stdout.String(), want)
	}
}

func TestRunRejectsLargeOutputWithoutPartialJSON(t *testing.T) {
	var input strings.Builder
	for i := 0; i < 100; i++ {
		if input.Len() > 0 {
			input.WriteByte('\n')
		}
		fmt.Fprintf(&input, `{"kind":"need","id":"need-%03d","job":"job-%03d","bridge":"bridge-one","url":"https://evidence.example.org/n","note":"Need evidence."}`, i, i)
	}
	for i := 0; i < 1000; i++ {
		input.WriteByte('\n')
		prefix := fmt.Sprintf("method-%04d-", i)
		id := prefix + strings.Repeat("x", maxKeyBytes-len(prefix))
		input.WriteString(jsonRecord(t, "method", id, "", "method-x", "bridge-one"))
	}
	var stdout, stderr bytes.Buffer
	code := run([]string{"-"}, strings.NewReader(input.String()), &stdout, &stderr)
	if code != 1 || stdout.Len() != 0 || !strings.Contains(stderr.String(), fmt.Sprintf("output exceeds %d-byte limit", maxOutputBytes)) {
		t.Fatalf("code=%d stdout length=%d stderr=%q", code, stdout.Len(), stderr.String())
	}
}

func TestEncodeResultAcceptsExactOutputLimitAndRejectsOneByteMore(t *testing.T) {
	out := result{
		Questions:  []pairEvidence{{Job: "", Method: "m", NeedIDs: []string{}, MethodIDs: []string{}, Bridges: []bridgeEvidence{}}},
		Suppressed: []suppressedPair{}, OrphanSuppressions: []orphanSuppressionGroup{},
	}
	base, err := encodeResult(out)
	if err != nil {
		t.Fatal(err)
	}
	if len(base) >= maxOutputBytes {
		t.Fatalf("unexpected base output length: %d", len(base))
	}
	out.Questions[0].Job = strings.Repeat("a", maxOutputBytes-len(base))
	exact, err := encodeResult(out)
	if err != nil || len(exact) != maxOutputBytes {
		t.Fatalf("exact-limit encode length=%d error=%v", len(exact), err)
	}
	out.Questions[0].Job += "a"
	if _, err := encodeResult(out); !errors.Is(err, errOutputLimit) {
		t.Fatalf("one-byte-over error = %v, want %v", err, errOutputLimit)
	}
}

func TestRunReadsOneExplicitRegularJSONLFile(t *testing.T) {
	path := t.TempDir() + string(os.PathSeparator) + "records.jsonl"
	record := jsonRecord(t, "need", "n1", "job-a", "", "bridge-one")
	if err := os.WriteFile(path, []byte(record), 0600); err != nil {
		t.Fatal(err)
	}
	var stdout, stderr bytes.Buffer
	code := run([]string{path}, strings.NewReader("ignored"), &stdout, &stderr)
	if code != 0 || stderr.Len() != 0 {
		t.Fatalf("code=%d stdout=%q stderr=%q", code, stdout.String(), stderr.String())
	}
	var got result
	if err := json.Unmarshal(stdout.Bytes(), &got); err != nil {
		t.Fatalf("invalid machine-readable output: %v (%q)", err, stdout.String())
	}
	if len(got.Questions) != 0 || len(got.Suppressed) != 0 {
		t.Fatalf("unexpected result from need-only input: %#v", got)
	}
}

func equalStrings(left, right []string) bool {
	if len(left) != len(right) {
		return false
	}
	for index := range left {
		if left[index] != right[index] {
			return false
		}
	}
	return true
}

func equalSuppressions(left, right []suppression) bool {
	if len(left) != len(right) {
		return false
	}
	for index := range left {
		if left[index] != right[index] {
			return false
		}
	}
	return true
}

func TestRunCheckRetiredReportsSortedOverlapsAndPreservesSameURLEvidence(t *testing.T) {
	rows := strings.Join([]string{
		jsonRecord(t, "need", "f2copy", "job-a", "", "bridge-one"),
		jsonRecord(t, "method", "f2", "job-a", "method-x", "bridge-one"),
	}, "\n")
	var stdout, stderr bytes.Buffer
	code := run([]string{"--check-retired", "-"}, strings.NewReader("[\"f2copy\",\"f2\"]\n"+rows), &stdout, &stderr)
	if code != 1 || stdout.Len() != 0 || stderr.String() != "gapcheck: retired evidence IDs still active: f2, f2copy\n" {
		t.Fatalf("overlap code=%d stdout=%q stderr=%q", code, stdout.String(), stderr.String())
	}

	stdout.Reset()
	stderr.Reset()
	code = run([]string{"--check-retired", "-"}, strings.NewReader("[\"bad/id\"]\n"+rows), &stdout, &stderr)
	if code != 1 || stdout.Len() != 0 || stderr.Len() == 0 {
		t.Fatalf("invalid retired ID code=%d stdout=%q stderr=%q", code, stdout.String(), stderr.String())
	}

	cleanRows := strings.Join([]string{
		jsonRecord(t, "need", "n-live", "job-a", "", "bridge-one"),
		jsonRecord(t, "method", "m-live", "job-a", "method-x", "bridge-one"),
	}, "\n")
	var ordinaryOut, ordinaryErr bytes.Buffer
	if code := run([]string{"-"}, strings.NewReader(cleanRows), &ordinaryOut, &ordinaryErr); code != 0 || ordinaryErr.Len() != 0 {
		t.Fatalf("ordinary run code=%d stdout=%q stderr=%q", code, ordinaryOut.String(), ordinaryErr.String())
	}
	stdout.Reset()
	stderr.Reset()
	code = run([]string{"--check-retired", "-"}, strings.NewReader("[\"m-retired\"]\n"+cleanRows), &stdout, &stderr)
	if code != 0 || stderr.Len() != 0 || !bytes.Equal(stdout.Bytes(), ordinaryOut.Bytes()) || !strings.Contains(stdout.String(), `"m-live"`) {
		t.Fatalf("clean run code=%d stdout=%q stderr=%q, ordinary=%q", code, stdout.String(), stderr.String(), ordinaryOut.String())
	}
}
