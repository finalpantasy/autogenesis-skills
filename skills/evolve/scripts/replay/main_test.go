package main

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestAuditAdvancesOnlyFromRecordedBest(t *testing.T) {
	input := strings.Join([]string{
		`{"baseline":"r0","budget":3,"checks":["wire"]}`,
		`{"id":"r1","against":"r0","outcome":"better","checks":{"wire":true},"evidence":"run1"}`,
		`{"id":"r2","against":"r0","outcome":"better","checks":{"wire":true},"evidence":"run2"}`,
		`{"id":"r3","against":"r1","outcome":"target","checks":{"wire":true},"evidence":"run3"}`,
	}, "\n")

	got := auditValid(t, input)
	if got.Best != "r3" || got.Spent != 3 || got.Remaining != 0 {
		t.Fatalf("unexpected final state: %+v", got)
	}
	if got.Decisions[0].Decision != "advance" || got.Decisions[1].Decision != "hold" || got.Decisions[2].Decision != "advance" {
		t.Fatalf("unexpected decisions: %+v", got.Decisions)
	}
	if !strings.Contains(strings.Join(got.Decisions[1].Reasons, " "), `against is "r0"`) {
		t.Fatalf("stale trial should explain how to recover: %+v", got.Decisions[1].Reasons)
	}
}

func TestAuditStaleAdviceReplaysOriginalReceiptsBeforeReplacement(t *testing.T) {
	first := auditValid(t, strings.Join([]string{
		`{"baseline":"v","budget":3,"checks":["wire"],"fresh_required":true}`,
		`{"id":"a","against":"v","outcome":"unknown","checks":{"wire":true},"evidence":"run-a"}`,
		`{"id":"b","against":"v","outcome":"better","checks":{"wire":true},"evidence":"run-b","fresh":"x"}`,
		`{"id":"c","against":"v","outcome":"better","checks":{"wire":true},"evidence":"run-c","fresh":"y"}`,
	}, "\n"))
	if first.Best != "b" || first.Spent != 3 || first.Remaining != 0 {
		t.Fatalf("unexpected initial replay state: %+v", first)
	}
	if first.Decisions[0].Decision != "hold" || first.Decisions[1].Decision != "advance" || first.Decisions[2].Decision != "hold" {
		t.Fatalf("unexpected initial decisions: %+v", first.Decisions)
	}
	assertPendingTrialsJSON(t, first, []string{"a"})
	staleAdvice := strings.Join(first.Decisions[2].Reasons, " ")
	for _, phrase := range []string{`against is "v"`, `recorded best at this row was "b"`, "recover", "original receipts", "replay the full log in order", "earlier fresh reserve use", "useful evidence", "verified final best", "unspent attempt", "cost", "time", "reserve that must stay untouched"} {
		if !strings.Contains(staleAdvice, phrase) {
			t.Errorf("stale advice %q is missing %q", staleAdvice, phrase)
		}
	}
	if strings.Contains(staleAdvice, "retest") || strings.Contains(staleAdvice, `use a new trial against "b"`) {
		t.Errorf("stale advice must stay conditional and avoid a row-time comparator: %v", first.Decisions[2].Reasons)
	}

	recovered := auditValid(t, strings.Join([]string{
		`{"baseline":"v","budget":3,"checks":["wire"],"fresh_required":true}`,
		`{"id":"a","against":"v","outcome":"unknown","checks":{"wire":true},"evidence":"run-a","fresh":"x"}`,
		`{"id":"b","against":"v","outcome":"better","checks":{"wire":true},"evidence":"run-b","fresh":"x"}`,
		`{"id":"c","against":"v","outcome":"better","checks":{"wire":true},"evidence":"run-c","fresh":"y"}`,
	}, "\n"))
	if recovered.Best != "c" || recovered.Spent != 3 || recovered.Remaining != 0 {
		t.Fatalf("unexpected receipt-replay state: %+v", recovered)
	}
	if recovered.Decisions[0].Decision != "hold" || recovered.Decisions[1].Decision != "hold" || recovered.Decisions[2].Decision != "advance" {
		t.Fatalf("receipt replay should hold b for a's consumed reserve and allow c: %+v", recovered.Decisions)
	}
	if !strings.Contains(strings.Join(recovered.Decisions[1].Reasons, " "), "already consumed") {
		t.Errorf("b should retain the consumed-reserve diagnostic: %v", recovered.Decisions[1].Reasons)
	}
	assertPendingTrialsJSON(t, recovered, []string{"a"})
}

func TestAuditStaleAdviceRefersToFinalReplayBest(t *testing.T) {
	got := auditValid(t, strings.Join([]string{
		`{"baseline":"v","budget":4,"checks":["wire"]}`,
		`{"id":"a","against":"v","outcome":"better","checks":{"wire":true},"evidence":"run-a"}`,
		`{"id":"b","against":"v","outcome":"better","checks":{"wire":true},"evidence":"run-b"}`,
		`{"id":"c","against":"a","outcome":"target","checks":{"wire":true},"evidence":"run-c"}`,
	}, "\n"))
	if got.Best != "c" || got.Spent != 3 || got.Remaining != 1 {
		t.Fatalf("unexpected replay state: %+v", got)
	}
	if got.Decisions[0].Decision != "advance" || got.Decisions[1].Decision != "hold" || got.Decisions[2].Decision != "advance" {
		t.Fatalf("unexpected decisions: %+v", got.Decisions)
	}
	advice := strings.Join(got.Decisions[1].Reasons, " ")
	for _, phrase := range []string{`against is "v"`, `recorded best at this row was "a"`, "original receipts", "replay the full log in order", "verified final best", "unspent attempt", "cost", "time", "reserve that must stay untouched"} {
		if !strings.Contains(advice, phrase) {
			t.Errorf("stale advice %q is missing %q", advice, phrase)
		}
	}
	if strings.Contains(advice, "retest") || strings.Contains(advice, `new trial against "a"`) {
		t.Errorf("stale advice must not target the intermediate best: %v", got.Decisions[1].Reasons)
	}
}

func TestAuditRejectedStaleComparatorKeepsMismatchWithoutRetryAdvice(t *testing.T) {
	cases := []struct {
		name    string
		outcome string
		passed  bool
	}{
		{name: "flat outcome", outcome: "flat", passed: true},
		{name: "worse outcome", outcome: "worse", passed: true},
		{name: "failed safeguard", outcome: "better", passed: false},
		{name: "delayed unknown with failed safeguard", outcome: "unknown", passed: false},
	}
	for _, test := range cases {
		t.Run(test.name, func(t *testing.T) {
			got := auditValid(t, strings.Join([]string{
				`{"baseline":"v","budget":3,"checks":["wire"]}`,
				`{"id":"a","against":"v","outcome":"better","checks":{"wire":true},"evidence":"run-a"}`,
				fmt.Sprintf(`{"id":"b","against":"v","outcome":%q,"checks":{"wire":%t},"evidence":"run-b"}`, test.outcome, test.passed),
			}, "\n"))
			if got.Decisions[1].Decision != "reject" {
				t.Fatalf("rejection must take precedence over the stale hold: %+v", got.Decisions[1])
			}
			reasons := strings.Join(got.Decisions[1].Reasons, " ")
			for _, phrase := range []string{`against is "v"`, `recorded best at this row was "a"`} {
				if !strings.Contains(reasons, phrase) {
					t.Errorf("rejected stale row lost factual mismatch %q: %s", phrase, reasons)
				}
			}
			for _, phrase := range []string{"original receipts", "replacement row", "new trial", "new test or reserve", "remaining limits"} {
				if strings.Contains(reasons, phrase) {
					t.Errorf("rejected stale row includes retry advice %q: %s", phrase, reasons)
				}
			}
		})
	}
}

func TestAuditStaleAdviceReevaluatesAfterDelayedReceipt(t *testing.T) {
	initial := auditValid(t, strings.Join([]string{
		`{"baseline":"v","budget":4,"checks":["wire"]}`,
		`{"id":"a","against":"v","outcome":"unknown","checks":{},"evidence":"run-a"}`,
		`{"id":"b","against":"v","outcome":"better","checks":{"wire":true},"evidence":"run-b"}`,
		`{"id":"c","against":"v","outcome":"better","checks":{"wire":true},"evidence":"run-c"}`,
	}, "\n"))
	if initial.Decisions[0].Decision != "hold" || initial.Decisions[1].Decision != "advance" || initial.Decisions[2].Decision != "hold" {
		t.Fatalf("unexpected decisions before the receipt arrives: %+v", initial.Decisions)
	}
	if !strings.Contains(strings.Join(initial.Decisions[2].Reasons, " "), "replay the full log in order") {
		t.Fatalf("stale held row should instruct receipt replay: %+v", initial.Decisions[2].Reasons)
	}

	completed := auditValid(t, strings.Join([]string{
		`{"baseline":"v","budget":4,"checks":["wire"]}`,
		`{"id":"a","against":"v","outcome":"better","checks":{"wire":true},"evidence":"run-a"}`,
		`{"id":"b","against":"v","outcome":"better","checks":{"wire":true},"evidence":"run-b"}`,
		`{"id":"c","against":"v","outcome":"better","checks":{"wire":true},"evidence":"run-c"}`,
	}, "\n"))
	if completed.Best != "a" || completed.Decisions[0].Decision != "advance" || completed.Decisions[1].Decision != "hold" || completed.Decisions[2].Decision != "hold" {
		t.Fatalf("late original receipt should be replayed before stale rows are reconsidered: %+v", completed)
	}
	for _, i := range []int{1, 2} {
		if completed.Decisions[i].Against != "v" || !strings.Contains(strings.Join(completed.Decisions[i].Reasons, " "), `recorded best at this row was "a"`) {
			t.Errorf("row %d must retain its original comparator and report the replayed best: %+v", i, completed.Decisions[i])
		}
	}
}

func TestAuditHoldsMissingFreshEvidence(t *testing.T) {
	got := auditValid(t, strings.Join([]string{
		`{"baseline":"r0","budget":1,"checks":["wire"],"fresh_required":true}`,
		`{"id":"r1","against":"r0","outcome":"better","checks":{"wire":true},"evidence":"run1"}`,
	}, "\n"))
	if got.Best != "r0" || got.Decisions[0].Decision != "hold" {
		t.Fatalf("missing fresh evidence must hold: %+v", got)
	}
	if !strings.Contains(strings.Join(got.Decisions[0].Reasons, " "), "fresh evidence ID is required") {
		t.Fatalf("missing reserve reason not actionable: %+v", got.Decisions[0].Reasons)
	}
}

func TestAuditConfirmedNoFreshHoldsWithoutPendingOrReserveUse(t *testing.T) {
	got := auditValid(t, strings.Join([]string{
		`{"baseline":"r0","budget":3,"checks":["wire"],"fresh_required":true}`,
		`{"id":"r1","against":"r0","outcome":"better","checks":{"wire":true},"evidence":"run1","no_fresh":true}`,
		`{"id":"r2","against":"r0","outcome":"better","checks":{"wire":true},"evidence":"run2","fresh":"reserve1"}`,
	}, "\n"))
	if got.Best != "r2" || got.Spent != 2 || got.Remaining != 1 {
		t.Fatalf("confirmed nonexposure should spend the attempt without blocking an untouched reserve: %+v", got)
	}
	if got.Decisions[0].Decision != "hold" || !got.Decisions[0].NoFresh || got.Decisions[0].Fresh != "" {
		t.Fatalf("no_fresh row should remain a marked hold with no fresh ID: %+v", got.Decisions[0])
	}
	if got.Decisions[1].Decision != "advance" || got.Provisional || len(got.PendingTrials) != 0 {
		t.Fatalf("no_fresh row must not become pending and must not consume the next reserve: %+v", got)
	}
	reasons := strings.Join(got.Decisions[0].Reasons, " ")
	if !strings.Contains(reasons, "Original records confirm no reserve was opened. This trial cannot advance.") {
		t.Fatalf("no_fresh hold should explain confirmed nonexposure: %v", got.Decisions[0].Reasons)
	}
	for _, phrase := range []string{"new row", "replacement", "separate trial", "unspent attempt", "Resolve a hold"} {
		if strings.Contains(reasons, phrase) {
			t.Errorf("confirmed absence should not suggest a replacement trial (%q): %v", phrase, got.Decisions[0].Reasons)
		}
	}

	data, err := json.Marshal(got.Decisions[0])
	if err != nil {
		t.Fatalf("marshal no_fresh decision: %v", err)
	}
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(data, &fields); err != nil {
		t.Fatalf("decode no_fresh decision JSON: %v", err)
	}
	if string(fields["no_fresh"]) != "true" {
		t.Fatalf("serialized no_fresh marker = %s, want true", fields["no_fresh"])
	}
	data, err = json.Marshal(got.Decisions[1])
	if err != nil {
		t.Fatalf("marshal ordinary decision: %v", err)
	}
	fields = nil
	if err := json.Unmarshal(data, &fields); err != nil {
		t.Fatalf("decode ordinary decision JSON: %v", err)
	}
	if _, exists := fields["no_fresh"]; exists {
		t.Fatalf("ordinary row should omit no_fresh: %s", data)
	}

	stale := auditValid(t, strings.Join([]string{
		`{"baseline":"r0","budget":2,"checks":["wire"],"fresh_required":true}`,
		`{"id":"r1","against":"r0","outcome":"better","checks":{"wire":true},"evidence":"run1","fresh":"reserve1"}`,
		`{"id":"r2","against":"r0","outcome":"better","checks":{"wire":true},"evidence":"run2","no_fresh":true}`,
	}, "\n"))
	if stale.Decisions[1].Decision != "hold" || !stale.Decisions[1].NoFresh || stale.Provisional || len(stale.PendingTrials) != 0 {
		t.Fatalf("stale no_fresh row should remain a nonpending hold: %+v", stale)
	}
	staleReasons := strings.Join(stale.Decisions[1].Reasons, " ")
	if !strings.Contains(staleReasons, `recorded best at this row was "r1"`) {
		t.Fatalf("stale row should retain its comparator explanation: %v", stale.Decisions[1].Reasons)
	}
	for _, phrase := range []string{"replacement", "new row", "separate trial", "unspent attempt", "First recover"} {
		if strings.Contains(staleReasons, phrase) {
			t.Errorf("stale confirmed absence should not suggest replacement work (%q): %v", phrase, stale.Decisions[1].Reasons)
		}
	}
}

func TestAuditNoFreshCanOnlyHoldOrBeIndependentlyRejected(t *testing.T) {
	got := auditValid(t, strings.Join([]string{
		`{"baseline":"r0","budget":1,"checks":["wire"],"fresh_required":true}`,
		`{"id":"r1","against":"r0","outcome":"better","checks":{"wire":false},"evidence":"run1","no_fresh":true}`,
	}, "\n"))
	if got.Best != "r0" || got.Decisions[0].Decision != "reject" || !got.Decisions[0].NoFresh {
		t.Fatalf("independent failed guard should reject a confirmed no_fresh row: %+v", got)
	}
	if !strings.Contains(strings.Join(got.Decisions[0].Reasons, " "), `check "wire" failed`) {
		t.Fatalf("rejection should identify the independent failed guard: %+v", got.Decisions[0].Reasons)
	}
}

func TestAuditValidatesNoFreshMarker(t *testing.T) {
	invalidMarkers := []string{
		`"no_fresh":false`,
		`"no_fresh":null`,
		`"no_fresh":"true"`,
		`"no_fresh":1`,
	}
	for _, marker := range invalidMarkers {
		t.Run(marker, func(t *testing.T) {
			input := `{"baseline":"r0","budget":1,"checks":["wire"],"fresh_required":true}` + "\n" +
				`{"id":"r1","against":"r0","outcome":"better","checks":{"wire":true},"evidence":"run1",` + marker + `}`
			if _, err := auditJSONL([]byte(input)); err == nil || !strings.Contains(err.Error(), "no_fresh must be literal true") {
				t.Fatalf("invalid no_fresh value should be rejected, got %v", err)
			}
		})
	}

	invalidContexts := []struct {
		name   string
		header string
		row    string
	}{
		{
			name:   "fresh not required",
			header: `{"baseline":"r0","budget":1,"checks":["wire"]}`,
			row:    `{"id":"r1","against":"r0","outcome":"better","checks":{"wire":true},"evidence":"run1","no_fresh":true}`,
		},
		{
			name:   "fresh explicitly not required",
			header: `{"baseline":"r0","budget":1,"checks":["wire"],"fresh_required":false}`,
			row:    `{"id":"r1","against":"r0","outcome":"better","checks":{"wire":true},"evidence":"run1","no_fresh":true}`,
		},
		{
			name:   "fresh field also present",
			header: `{"baseline":"r0","budget":1,"checks":["wire"],"fresh_required":true}`,
			row:    `{"id":"r1","against":"r0","outcome":"better","checks":{"wire":true},"evidence":"run1","fresh":"reserve1","no_fresh":true}`,
		},
	}
	for _, test := range invalidContexts {
		t.Run(test.name, func(t *testing.T) {
			if _, err := auditJSONL([]byte(test.header + "\n" + test.row)); err == nil {
				t.Fatal("no_fresh marker outside its permitted context was accepted")
			}
		})
	}
}

func TestAuditConsumesFreshIDEvenAfterRejection(t *testing.T) {
	got := auditValid(t, strings.Join([]string{
		`{"baseline":"r0","budget":2,"checks":["wire"],"fresh_required":true}`,
		`{"id":"r1","against":"r0","outcome":"worse","checks":{"wire":true},"evidence":"run1","fresh":"reserve-A"}`,
		`{"id":"r2","against":"r0","outcome":"better","checks":{"wire":true},"evidence":"run2","fresh":"reserve-A"}`,
	}, "\n"))
	if got.Best != "r0" || got.Decisions[0].Decision != "reject" || got.Decisions[1].Decision != "hold" {
		t.Fatalf("rejected trial must consume reserve and reused reserve must hold: %+v", got)
	}
	if !strings.Contains(strings.Join(got.Decisions[1].Reasons, " "), "already consumed") {
		t.Fatalf("reused reserve reason not actionable: %+v", got.Decisions[1].Reasons)
	}
	guidance := strings.Join(got.Decisions[1].Reasons, " ")
	for _, phrase := range []string{"original receipts", "new row", "remaining budget"} {
		if !strings.Contains(guidance, phrase) {
			t.Errorf("reused reserve guidance missing %q: %s", phrase, guidance)
		}
	}
	if got.Decisions[0].Fresh != "reserve-A" || got.Decisions[0].Evidence != "run1" {
		t.Fatalf("audit decisions should retain their reference IDs: %+v", got.Decisions[0])
	}
}

func TestAuditRejectedFalseExtraConsumesFreshWithoutPendingReuse(t *testing.T) {
	got := auditValid(t, strings.Join([]string{
		`{"baseline":"r0","budget":2,"checks":["parity"],"fresh_required":true}`,
		`{"id":"r1","against":"r0","outcome":"better","extra_checks":["edge_probe"],"checks":{"parity":true,"edge_probe":false},"evidence":"run1","fresh":"reserve-A"}`,
		`{"id":"r2","against":"r0","outcome":"better","checks":{"parity":true},"evidence":"run2","fresh":"reserve-A"}`,
	}, "\n"))
	if got.Best != "r0" || got.Spent != 2 || got.Decisions[0].Decision != "reject" || got.Decisions[1].Decision != "hold" {
		t.Fatalf("false selected extra should reject and its reused reserve should hold: %+v", got)
	}
	if got.Decisions[0].Fresh != "reserve-A" || got.Decisions[1].Fresh != "reserve-A" ||
		!strings.Contains(strings.Join(got.Decisions[1].Reasons, " "), "already consumed") {
		t.Fatalf("rejected extra check should consume the first row's fresh reserve: %+v", got.Decisions)
	}
	assertNoPendingTrialsJSON(t, got)
}

func TestAuditRecoveredReceiptOnRejectedFirstAttemptConsumesItsReserve(t *testing.T) {
	const header = `{"baseline":"base","budget":2,"checks":["parity"],"fresh_required":true}`
	const firstWithoutReceipt = `{"id":"a","against":"base","outcome":"worse","checks":{"parity":true},"evidence":"log-a"}`
	const firstWithSharedReceipt = `{"id":"a","against":"base","outcome":"worse","checks":{"parity":true},"evidence":"log-a","fresh":"S"}`
	const firstWithDifferentReceipt = `{"id":"a","against":"base","outcome":"worse","checks":{"parity":true},"evidence":"log-a","fresh":"other"}`
	const second = `{"id":"b","against":"base","outcome":"better","checks":{"parity":true},"evidence":"log-b","fresh":"S"}`
	run := func(first string) replayResult {
		t.Helper()
		return auditValid(t, strings.Join([]string{header, first, second}, "\n"))
	}

	for _, tc := range []struct {
		name          string
		first         string
		wantBest      string
		wantSecond    string
		wantSecondWhy string
	}{
		{name: "before receipt recovery", first: firstWithoutReceipt, wantBest: "b", wantSecond: "advance"},
		{name: "recovered first receipt matches b", first: firstWithSharedReceipt, wantBest: "base", wantSecond: "hold", wantSecondWhy: "already consumed"},
		{name: "recovered first receipt is distinct", first: firstWithDifferentReceipt, wantBest: "b", wantSecond: "advance"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got := run(tc.first)
			if got.Best != tc.wantBest || got.Spent != 2 || got.Remaining != 0 {
				t.Fatalf("unexpected replay state: %+v", got)
			}
			if got.Decisions[0].Decision != "reject" || got.Decisions[1].Decision != tc.wantSecond {
				t.Fatalf("unexpected replay decisions: %+v", got.Decisions)
			}
			if tc.wantSecondWhy != "" && !strings.Contains(strings.Join(got.Decisions[1].Reasons, " "), tc.wantSecondWhy) {
				t.Fatalf("held trial should explain the recovered reserve conflict: %+v", got.Decisions[1].Reasons)
			}
			assertNoPendingTrialsJSON(t, got)
		})
	}
}

func TestAuditRetainsInterruptedAttemptAndFinalizesItInPlace(t *testing.T) {
	log := []string{
		`{"baseline":"v0","budget":3,"checks":["parity"],"fresh_required":true}`,
		`{"id":"a","against":"v0","outcome":"unknown","checks":{},"evidence":"log-a","fresh":"sample-7"}`,
		`{"id":"b","against":"v0","outcome":"better","checks":{"parity":true},"evidence":"log-b","fresh":"sample-7"}`,
		`{"id":"c","against":"v0","outcome":"target","checks":{"parity":true},"evidence":"log-c","fresh":"sample-8"}`,
	}
	pending := auditValid(t, strings.Join(log, "\n"))
	if pending.Spent != 3 || pending.Remaining != 0 || pending.Best != "c" || len(pending.Decisions) != 3 {
		t.Fatalf("unexpected interrupted replay state: %+v", pending)
	}
	assertPendingTrialsJSON(t, pending, []string{"a"})
	if pending.Decisions[0].ID != "a" || pending.Decisions[0].Outcome != "unknown" || pending.Decisions[0].Fresh != "sample-7" || pending.Decisions[0].Decision != "hold" {
		t.Fatalf("interrupted attempt should remain pending and retain its reserve: %+v", pending.Decisions[0])
	}
	if reasons := strings.Join(pending.Decisions[0].Reasons, " "); !strings.Contains(reasons, "outcome is unknown") || !strings.Contains(reasons, `required check "parity" is missing`) {
		t.Fatalf("pending attempt should explain unresolved outcome and checks: %+v", pending.Decisions[0].Reasons)
	}
	if pending.Decisions[1].Decision != "hold" || !strings.Contains(strings.Join(pending.Decisions[1].Reasons, " "), "already consumed") {
		t.Fatalf("reuse of the interrupted attempt's reserve should hold: %+v", pending.Decisions[1])
	}
	if pending.Decisions[2].Decision != "advance" {
		t.Fatalf("independently fresh improvement should advance within budget: %+v", pending.Decisions[2])
	}

	finalizedLog := append([]string(nil), log...)
	finalizedLog[1] = `{"id":"a","against":"v0","outcome":"target","checks":{"parity":true},"evidence":"log-a","fresh":"sample-7"}`
	finalized := auditValid(t, strings.Join(finalizedLog, "\n"))
	if finalized.Spent != 3 || finalized.Remaining != 0 || finalized.Best != "a" || len(finalized.Decisions) != 3 {
		t.Fatalf("finalized replacement should count the pending attempt once and retain later attempts: %+v", finalized)
	}
	if finalized.Decisions[0].ID != pending.Decisions[0].ID || finalized.Decisions[0].Decision != "advance" {
		t.Fatalf("finalized row should update the original pending attempt: %+v", finalized.Decisions[0])
	}
	if finalized.Decisions[1].Decision != "hold" || finalized.Decisions[2].Decision != "hold" {
		t.Fatalf("later attempts should hold against their stale comparator after the first trial advances: %+v", finalized.Decisions)
	}
	assertNoPendingTrialsJSON(t, finalized)

	losingLog := append([]string(nil), log...)
	losingLog[1] = `{"id":"a","against":"v0","outcome":"worse","checks":{"parity":true},"evidence":"log-a","fresh":"sample-7"}`
	resolvedLoss := auditValid(t, strings.Join(losingLog, "\n"))
	if resolvedLoss.Spent != 3 || resolvedLoss.Remaining != 0 || resolvedLoss.Best != "c" || len(resolvedLoss.Decisions) != 3 {
		t.Fatalf("losing resolution should retain charged attempts and replay later rows: %+v", resolvedLoss)
	}
	if resolvedLoss.Decisions[0].Decision != "reject" || resolvedLoss.Decisions[1].Decision != "hold" || resolvedLoss.Decisions[2].Decision != "advance" {
		t.Fatalf("losing resolution should reject the original row and recompute later decisions: %+v", resolvedLoss.Decisions)
	}
	assertNoPendingTrialsJSON(t, resolvedLoss)
}

func TestAuditRecomputesPendingIDsWhenOneOfTwoReceiptsArrives(t *testing.T) {
	const header = `{"baseline":"v0","budget":2,"checks":["parity"]}`
	const a = `{"id":"a","against":"v0","outcome":"better","checks":{},"evidence":"log-a"}`
	const b = `{"id":"b","against":"v0","outcome":"better","checks":{},"evidence":"log-b"}`
	withReceipt := func(row string) string {
		return strings.Replace(row, `"checks":{}`, `"checks":{"parity":true}`, 1)
	}
	run := func(first, second, wantBest string) replayResult {
		t.Helper()
		got := auditValid(t, strings.Join([]string{header, first, second}, "\n"))
		if got.Best != wantBest || got.Spent != 2 || got.Remaining != 0 {
			t.Fatalf("expected %q with both attempts charged, got %+v", wantBest, got)
		}
		return got
	}
	assertPendingTrialsJSON(t, run(a, b, "v0"), []string{"a", "b"})
	assertPendingTrialsJSON(t, run(a, withReceipt(b), "b"), []string{"a"})
	// A win on the earlier trial makes b's baseline comparison stale.
	assertNoPendingTrialsJSON(t, run(withReceipt(a), b, "a"))
	assertNoPendingTrialsJSON(t, run(withReceipt(a), withReceipt(b), "a"))
}

func TestAuditProvisionalMarkersIncludeOnlyAdvanceableHeldTrials(t *testing.T) {
	got := auditValid(t, strings.Join([]string{
		`{"baseline":"r0","budget":8,"checks":["wire"],"fresh_required":true}`,
		`{"id":"unknown","against":"r0","outcome":"unknown","checks":{"wire":true},"evidence":"e-unknown","fresh":"reserve-unknown"}`,
		`{"id":"missing-check","against":"r0","outcome":"better","checks":{},"evidence":"e-check","fresh":"reserve-check"}`,
		`{"id":"missing-fresh","against":"r0","outcome":"better","checks":{"wire":true},"evidence":"e-fresh"}`,
		`{"id":"best","against":"r0","outcome":"target","checks":{"wire":true},"evidence":"e-best","fresh":"reserve-best"}`,
		`{"id":"stale","against":"r0","outcome":"unknown","checks":{"wire":true},"evidence":"e-stale","fresh":"reserve-stale"}`,
		`{"id":"rejected","against":"best","outcome":"unknown","checks":{"wire":false},"evidence":"e-rejected","fresh":"reserve-rejected"}`,
		`{"id":"reused","against":"best","outcome":"unknown","checks":{"wire":true},"evidence":"e-reused","fresh":"reserve-unknown"}`,
		`{"id":"contaminated","against":"best","outcome":"unknown","checks":{"wire":true},"evidence":"same-ref","fresh":"same-ref"}`,
	}, "\n"))
	if got.Spent != 8 || got.Remaining != 0 || got.Best != "best" || len(got.Decisions) != 8 {
		t.Fatalf("pending rows should remain provisional after exhaustion and a later advance: %+v", got)
	}
	for index, want := range []string{"hold", "hold", "hold", "advance", "hold", "reject", "hold", "hold"} {
		if got.Decisions[index].Decision != want {
			t.Errorf("decision %d (%s) = %q, want %q", index, got.Decisions[index].ID, got.Decisions[index].Decision, want)
		}
	}
	assertPendingTrialsJSON(t, got, []string{"unknown", "missing-check", "missing-fresh"})
}

func TestAuditCleanJSONOmitsProvisionalMarkers(t *testing.T) {
	got := auditValid(t, strings.Join([]string{
		`{"baseline":"r0","budget":2,"checks":["wire"]}`,
		`{"id":"r1","against":"r0","outcome":"better","checks":{"wire":true},"evidence":"run1"}`,
		`{"id":"r2","against":"r1","outcome":"target","checks":{"wire":true},"evidence":"run2"}`,
	}, "\n"))
	if got.Best != "r2" || got.Spent != 2 || got.Remaining != 0 {
		t.Fatalf("unexpected clean replay state: %+v", got)
	}
	assertNoPendingTrialsJSON(t, got)
}

func TestAuditKeepsFreshAndOrdinaryEvidenceIDsDisjoint(t *testing.T) {
	currentCollision := auditValid(t, strings.Join([]string{
		`{"baseline":"r0","budget":1,"checks":["wire"]}`,
		`{"id":"r1","against":"r0","outcome":"better","checks":{"wire":true},"evidence":"same-ref","fresh":"same-ref"}`,
	}, "\n"))
	if currentCollision.Decisions[0].Decision != "hold" || !strings.Contains(strings.Join(currentCollision.Decisions[0].Reasons, " "), "matches an ordinary evidence reference") {
		t.Fatalf("fresh ID matching current evidence should hold with a specific reason: %+v", currentCollision.Decisions[0])
	}

	failedGuardCollision := auditValid(t, strings.Join([]string{
		`{"baseline":"r0","budget":1,"checks":["wire"]}`,
		`{"id":"r1","against":"r0","outcome":"better","checks":{"wire":false},"evidence":"same-ref","fresh":"same-ref"}`,
	}, "\n"))
	if failedGuardCollision.Decisions[0].Decision != "reject" || !strings.Contains(strings.Join(failedGuardCollision.Decisions[0].Reasons, " "), "matches an ordinary evidence reference") {
		t.Fatalf("failed guard rejection should win while retaining the freshness diagnostic: %+v", failedGuardCollision.Decisions[0])
	}

	pastCollision := auditValid(t, strings.Join([]string{
		`{"baseline":"r0","budget":2,"checks":["wire"]}`,
		`{"id":"r1","against":"r0","outcome":"unknown","checks":{"wire":true},"evidence":"ordinary-1"}`,
		`{"id":"r2","against":"r0","outcome":"better","checks":{"wire":true},"evidence":"ordinary-2","fresh":"ordinary-1"}`,
	}, "\n"))
	if pastCollision.Decisions[1].Decision != "hold" || !strings.Contains(strings.Join(pastCollision.Decisions[1].Reasons, " "), "matches an ordinary evidence reference") {
		t.Fatalf("fresh ID matching past ordinary evidence should hold: %+v", pastCollision.Decisions[1])
	}

	if _, err := auditJSONL([]byte(strings.Join([]string{
		`{"baseline":"r0","budget":2,"checks":["wire"]}`,
		`{"id":"r1","against":"r0","outcome":"worse","checks":{"wire":true},"evidence":"ordinary-1","fresh":"reserve-1"}`,
		`{"id":"r2","against":"r0","outcome":"target","checks":{"wire":true},"evidence":"reserve-1"}`,
	}, "\n"))); err == nil || !strings.Contains(err.Error(), "previously consumed fresh ID") {
		t.Fatalf("ordinary evidence reusing a prior fresh ID should invalidate the log, got %v", err)
	}

	distinct := auditValid(t, strings.Join([]string{
		`{"baseline":"r0","budget":1,"checks":["wire"]}`,
		`{"id":"r1","against":"r0","outcome":"target","checks":{"wire":true},"evidence":"ordinary-1","fresh":"reserve-1"}`,
	}, "\n"))
	if distinct.Decisions[0].Decision != "advance" {
		t.Fatalf("distinct ordinary and fresh references should pass: %+v", distinct.Decisions[0])
	}
}

func TestAuditUnavailableFreshSeedsPriorRunsWithoutSpendingBudget(t *testing.T) {
	got := auditValid(t, strings.Join([]string{
		`{"baseline":"r0","budget":2,"checks":["wire"],"fresh_required":true,"unavailable_fresh":["reserve-old"]}`,
		`{"id":"r1","against":"r0","outcome":"better","checks":{"wire":true},"evidence":"run1","fresh":"reserve-old"}`,
		`{"id":"r2","against":"r0","outcome":"target","checks":{"wire":true},"evidence":"run2","fresh":"reserve-new"}`,
	}, "\n"))
	if got.Spent != 2 || got.Remaining != 0 || got.Best != "r2" {
		t.Fatalf("unavailable reserve list must not consume trial budget: %+v", got)
	}
	if got.Decisions[0].Decision != "hold" || !strings.Contains(strings.Join(got.Decisions[0].Reasons, " "), "already consumed") {
		t.Fatalf("previously spent reserve should hold when reused: %+v", got.Decisions[0])
	}
	if got.Decisions[1].Decision != "advance" {
		t.Fatalf("new independent reserve should remain safe to use: %+v", got.Decisions[1])
	}
}

func TestAuditLegacyHeaderWithoutUnavailableFreshStillAdvances(t *testing.T) {
	got := auditValid(t, strings.Join([]string{
		`{"baseline":"r0","budget":1,"checks":["wire"]}`,
		`{"id":"r1","against":"r0","outcome":"target","checks":{"wire":true},"evidence":"run1"}`,
	}, "\n"))
	if got.Spent != 1 || got.Best != "r1" || got.Decisions[0].Decision != "advance" {
		t.Fatalf("legacy header behavior changed: %+v", got)
	}
}

func TestAuditUnavailableFreshCollidesWithOrdinaryEvidence(t *testing.T) {
	input := strings.Join([]string{
		`{"baseline":"r0","budget":1,"checks":["wire"],"unavailable_fresh":["reserve-old"]}`,
		`{"id":"r1","against":"r0","outcome":"target","checks":{"wire":true},"evidence":"reserve-old","fresh":"reserve-new"}`,
	}, "\n")
	if _, err := auditJSONL([]byte(input)); err == nil || !strings.Contains(err.Error(), "previously consumed fresh ID") {
		t.Fatalf("ordinary evidence cannot reuse an unavailable fresh ID, got %v", err)
	}
}

func TestAuditValidatesUnavailableFreshList(t *testing.T) {
	invalidHeaders := []string{
		`{"baseline":"r0","budget":1,"checks":["wire"],"unavailable_fresh":null}`,
		`{"baseline":"r0","budget":1,"checks":["wire"],"unavailable_fresh":"reserve-a"}`,
		`{"baseline":"r0","budget":1,"checks":["wire"],"unavailable_fresh":["reserve-a","reserve-a"]}`,
		`{"baseline":"r0","budget":1,"checks":["wire"],"unavailable_fresh":["../reserve-a"]}`,
		`{"baseline":"r0","budget":1,"checks":["wire"],"unavailable_fresh":[1]}`,
	}
	for _, header := range invalidHeaders {
		if _, err := auditJSONL([]byte(header)); err == nil {
			t.Errorf("expected malformed unavailable_fresh header to fail: %s", header)
		}
	}

	if _, err := auditJSONL([]byte(unavailableFreshHeader(maxUnavailableFresh + 1))); err == nil || !strings.Contains(err.Error(), "unavailable_fresh") {
		t.Fatalf("expected unavailable_fresh list cap error, got %v", err)
	}
	if _, err := auditJSONL([]byte(unavailableFreshHeader(maxUnavailableFresh))); err != nil {
		t.Fatalf("list at unavailable_fresh cap should be accepted: %v", err)
	}
}

func TestAuditAllowsExactlyBudgetAndChargesEveryAttempt(t *testing.T) {
	got := auditValid(t, strings.Join([]string{
		`{"baseline":"r0","budget":2,"checks":["wire"]}`,
		`{"id":"r1","against":"r0","outcome":"flat","checks":{},"evidence":"run1"}`,
		`{"id":"r2","against":"r0","outcome":"target","checks":{"wire":true},"evidence":"run2"}`,
	}, "\n"))
	if got.Spent != 2 || got.Remaining != 0 || got.Best != "r2" || len(got.Decisions) != 2 {
		t.Fatalf("unexpected budget accounting: %+v", got)
	}
	if got.Decisions[0].Decision != "reject" || got.Decisions[1].Decision != "advance" {
		t.Fatalf("flat attempt should reject, and the final in-budget target can advance: %+v", got.Decisions)
	}
}

func TestAuditRejectsAttemptsPastBudget(t *testing.T) {
	input := strings.Join([]string{
		`{"baseline":"r0","budget":1,"checks":["wire"]}`,
		`{"id":"r1","against":"r0","outcome":"target","checks":{},"evidence":"run1"}`,
		`{"id":"r2","against":"r1","outcome":"target","checks":{},"evidence":"run2"}`,
	}, "\n")
	if _, err := auditJSONL([]byte(input)); err == nil || !strings.Contains(err.Error(), "exceeds the declared budget") {
		t.Fatalf("expected excess attempt error, got %v", err)
	}
}

func TestAuditRejectsSelfUnknownAndForwardComparators(t *testing.T) {
	for _, test := range []struct {
		name  string
		input string
	}{
		{
			name:  "self comparator",
			input: "{\"baseline\":\"r0\",\"budget\":1,\"checks\":[\"wire\"]}\n{\"id\":\"r1\",\"against\":\"r1\",\"outcome\":\"target\",\"checks\":{\"wire\":true},\"evidence\":\"e1\"}",
		},
		{
			name:  "unknown comparator",
			input: "{\"baseline\":\"r0\",\"budget\":1,\"checks\":[\"wire\"]}\n{\"id\":\"r1\",\"against\":\"missing\",\"outcome\":\"target\",\"checks\":{\"wire\":true},\"evidence\":\"e1\"}",
		},
		{
			name: "forward comparator",
			input: strings.Join([]string{
				`{"baseline":"r0","budget":2,"checks":["wire"]}`,
				`{"id":"r1","against":"r2","outcome":"target","checks":{"wire":true},"evidence":"e1"}`,
				`{"id":"r2","against":"r0","outcome":"target","checks":{"wire":true},"evidence":"e2"}`,
			}, "\n"),
		},
	} {
		t.Run(test.name, func(t *testing.T) {
			if _, err := auditJSONL([]byte(test.input)); err == nil {
				t.Fatal("expected invalid comparator error")
			}
		})
	}
}

func TestAuditResourceCapsUseDeclaredChecksAndActualRows(t *testing.T) {
	if got := auditValid(t, generatedReplay(maxDeclaredChecks, 1, maxTrialRows, true)); got.Spent != 1 {
		t.Fatalf("128 guards with one actual row should fit regardless of unused budget: %+v", got)
	}
	if _, err := auditJSONL([]byte(generatedReplay(maxDeclaredChecks+1, 0, maxTrialRows, false))); err == nil || !strings.Contains(err.Error(), "guard") {
		t.Fatalf("expected declared check cap error, got %v", err)
	}
	if got := auditValid(t, generatedReplay(1, maxTrialRows, maxTrialRows, false)); got.Spent != maxTrialRows {
		t.Fatalf("2000 rows should fit: spent %d", got.Spent)
	}
	if _, err := auditJSONL([]byte(generatedReplay(1, maxTrialRows+1, maxTrialRows+1, false))); err == nil || !strings.Contains(err.Error(), "trial rows") {
		t.Fatalf("expected trial row cap error, got %v", err)
	}
	if got := auditValid(t, generatedReplay(25, maxTrialRows, maxTrialRows, true)); got.Spent != maxTrialRows {
		t.Fatalf("exactly 50000 check/row evaluations should fit: spent %d", got.Spent)
	}
	if _, err := auditJSONL([]byte(generatedReplay(26, maxTrialRows, maxTrialRows, true))); err == nil || !strings.Contains(err.Error(), "check/row evaluations") {
		t.Fatalf("expected check/row evaluation cap error, got %v", err)
	}
}

func TestRejectDuplicateKeysEnforcesMaximumJSONDepth(t *testing.T) {
	tests := []struct {
		name  string
		depth int
		want  string
	}{
		{name: "maximum nesting is accepted", depth: maxJSONDepth},
		{name: "excessive nesting is rejected", depth: maxJSONDepth + 1, want: fmt.Sprintf("JSON nesting exceeds %d", maxJSONDepth)},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			input := strings.Repeat("[", test.depth) + "null" + strings.Repeat("]", test.depth)
			err := rejectDuplicateKeys([]byte(input))
			if test.want == "" {
				if err != nil {
					t.Fatalf("valid JSON at maximum nesting was rejected: %v", err)
				}
				return
			}
			if err == nil || !strings.Contains(err.Error(), test.want) {
				t.Fatalf("expected nesting error %q, got %v", test.want, err)
			}
		})
	}
}

func TestAuditRejectsMalformedData(t *testing.T) {
	invalid := []struct {
		name  string
		input string
	}{
		{"bad JSON", `{"baseline":"r0","budget":1,"checks":[]} trailing`},
		{"duplicate top-level key", `{"baseline":"r0","budget":1,"budget":2,"checks":[]}`},
		{"unknown header key", `{"baseline":"r0","budget":1,"checks":[],"extra":true}`},
		{"null header value", `{"baseline":"r0","budget":null,"checks":[]}`},
		{"empty declared checks", `{"baseline":"r0","budget":1,"checks":[]}`},
		{"invalid baseline ID", `{"baseline":"../r0","budget":1,"checks":[]}`},
		{"duplicate check declaration", `{"baseline":"r0","budget":1,"checks":["wire","wire"]}`},
		{"null required trial field", "{\"baseline\":\"r0\",\"budget\":1,\"checks\":[\"wire\"]}\n{\"id\":\"r1\",\"against\":\"r0\",\"outcome\":\"target\",\"checks\":{},\"evidence\":null}"},
		{"unknown trial field", "{\"baseline\":\"r0\",\"budget\":1,\"checks\":[\"wire\"]}\n{\"id\":\"r1\",\"against\":\"r0\",\"outcome\":\"target\",\"checks\":{},\"evidence\":\"run1\",\"extra\":0}"},
		{"undeclared guard", "{\"baseline\":\"r0\",\"budget\":1,\"checks\":[\"wire\"]}\n{\"id\":\"r1\",\"against\":\"r0\",\"outcome\":\"target\",\"checks\":{\"other\":true},\"evidence\":\"run1\"}"},
		{"null guard value", "{\"baseline\":\"r0\",\"budget\":1,\"checks\":[\"wire\"]}\n{\"id\":\"r1\",\"against\":\"r0\",\"outcome\":\"target\",\"checks\":{\"wire\":null},\"evidence\":\"run1\"}"},
		{"duplicate evidence", "{\"baseline\":\"r0\",\"budget\":2,\"checks\":[\"wire\"]}\n{\"id\":\"r1\",\"against\":\"r0\",\"outcome\":\"worse\",\"checks\":{},\"evidence\":\"run1\"}\n{\"id\":\"r2\",\"against\":\"r0\",\"outcome\":\"target\",\"checks\":{},\"evidence\":\"run1\"}"},
	}
	for _, test := range invalid {
		t.Run(test.name, func(t *testing.T) {
			if _, err := auditJSONL([]byte(test.input)); err == nil {
				t.Fatal("expected invalid input error")
			}
		})
	}
}

func TestAuditRejectsInvalidUTF8AndOversizedInput(t *testing.T) {
	if _, err := auditJSONL([]byte{0xff}); err == nil || !strings.Contains(err.Error(), "UTF-8") {
		t.Fatalf("expected UTF-8 error, got %v", err)
	}
	if _, err := auditJSONL(make([]byte, maxInputBytes+1)); err == nil || !strings.Contains(err.Error(), "exceeds") {
		t.Fatalf("expected input size error, got %v", err)
	}
}

func TestAuditRejectsOversizedHeaderLine(t *testing.T) {
	input := `{"baseline":"r0","budget":1,"checks":["wire"]}` + strings.Repeat(" ", maxLineBytes)
	if _, err := auditJSONL([]byte(input)); err == nil || !strings.Contains(err.Error(), "exceeds") {
		t.Fatalf("expected header line size error, got %v", err)
	}
}

func TestAuditJSONEncodingIsDeterministic(t *testing.T) {
	input := strings.Join([]string{
		`{"baseline":"r0","budget":1,"checks":["wire","edge"]}`,
		`{"id":"r1","against":"r0","outcome":"target","checks":{"edge":true,"wire":true},"evidence":"run1"}`,
	}, "\n")
	got := auditValid(t, input)
	first, err := json.Marshal(got)
	if err != nil {
		t.Fatal(err)
	}
	second, err := json.Marshal(got)
	if err != nil {
		t.Fatal(err)
	}
	if string(first) != string(second) {
		t.Fatalf("same result encoded differently: %s vs %s", first, second)
	}
}

func TestReplayReferenceExamples(t *testing.T) {
	doc, err := os.ReadFile(filepath.Join("..", "..", "references", "replay.md"))
	if err != nil {
		t.Fatalf("read replay reference examples: %v", err)
	}
	doc = []byte(strings.ReplaceAll(string(doc), "\r\n", "\n"))

	tests := []struct {
		name, heading, best, decisions, reasons string
		spent, remaining                        int
		pendingTrials                           []string
	}{
		{"worked", "## A worked example", "v1", "advance,hold,hold,reject", `against is "v0"|already consumed|check "edge" failed|fresh evidence ID is required`, 4, 1, nil},
		{"interrupted", "## An interrupted trial", "v0", "hold,hold", `outcome is unknown|required check "parity" is missing|already consumed`, 2, 0, nil},
		{"prior exposure", "## Carry prior exposure across runs", "b", "hold,advance", "already consumed", 2, 0, nil},
		{"late result", "## A late result changes the winner", "t5", "hold,hold,advance", `outcome is unknown|required check "parity" is missing|already consumed`, 3, 0, []string{"t3"}},
	}

	for _, test := range tests {
		input := documentedReplayJSONL(t, string(doc), test.heading)
		for _, newline := range []string{"\n", "\r\n"} {
			got, err := auditJSONL([]byte(strings.ReplaceAll(input, "\n", newline)))
			if err != nil {
				t.Fatalf("%s replay (%q): %v", test.name, newline, err)
			}
			if got.Best != test.best || got.Spent != test.spent || got.Remaining != test.remaining {
				t.Errorf("%s replay summary: %+v", test.name, got)
			}
			var decisions, reasons []string
			for _, decision := range got.Decisions {
				decisions = append(decisions, decision.Decision)
				reasons = append(reasons, strings.Join(decision.Reasons, " "))
			}
			if strings.Join(decisions, ",") != test.decisions {
				t.Errorf("%s decisions = %v, want %s", test.name, decisions, test.decisions)
			}
			for _, reason := range strings.Split(test.reasons, "|") {
				if !strings.Contains(strings.Join(reasons, " "), reason) {
					t.Errorf("%s reasons %v missing %q", test.name, reasons, reason)
				}
			}
			if test.pendingTrials != nil {
				assertPendingTrialsJSON(t, got, test.pendingTrials)
			}
			if test.name == "late result" {
				if len(got.Decisions) != 3 {
					t.Fatalf("late result example has %d decisions, want 3", len(got.Decisions))
				}
				if got.Decisions[0].ID != "t3" || got.Decisions[0].Decision != "hold" {
					t.Errorf("late result example should retain t3 as held: %+v", got.Decisions[0])
				}
				for _, reason := range []string{"outcome is unknown", `required check "parity" is missing`} {
					if !strings.Contains(strings.Join(got.Decisions[0].Reasons, " "), reason) {
						t.Errorf("t3 reasons %v missing %q", got.Decisions[0].Reasons, reason)
					}
				}
				if got.Decisions[1].ID != "t4" || got.Decisions[1].Decision != "hold" || !strings.Contains(strings.Join(got.Decisions[1].Reasons, " "), "already consumed") {
					t.Errorf("late result example should hold t4 for its unavailable reserve: %+v", got.Decisions[1])
				}
			}
		}
	}
}

func documentedReplayJSONL(t *testing.T, doc, heading string) string {
	t.Helper()
	_, section, ok := strings.Cut(doc, heading+"\n")
	if !ok {
		t.Fatalf("replay reference is missing section %q", heading)
	}
	if nextSection := strings.Index(section, "\n## "); nextSection >= 0 {
		section = section[:nextSection]
	}
	_, section, ok = strings.Cut(section, "```")
	if !ok {
		t.Fatalf("section %q has no code example", heading)
	}
	fence, _, ok := strings.Cut(section, "```")
	if !ok {
		t.Fatalf("section %q has an unclosed code example", heading)
	}
	language, code, ok := strings.Cut(fence, "\n")
	if !ok {
		t.Fatalf("section %q has an empty code example", heading)
	}
	code = strings.TrimSuffix(code, "\n")
	if language == "powershell" {
		const prefix = "@'\n"
		const suffix = "\n'@ | go run ./scripts/replay/main.go"
		if !strings.HasPrefix(code, prefix) || !strings.HasSuffix(code, suffix) {
			t.Fatalf("section %q must pipe its JSONL here-string to go run ./scripts/replay/main.go", heading)
		}
		code = strings.TrimSuffix(strings.TrimPrefix(code, prefix), suffix)
	} else if language != "jsonl" {
		t.Fatalf("section %q uses unexpected code fence %q", heading, language)
	}
	return code
}

func auditValid(t *testing.T, input string) replayResult {
	t.Helper()
	got, err := auditJSONL([]byte(input))
	if err != nil {
		t.Fatal(err)
	}
	return got
}

func assertPendingTrialsJSON(t *testing.T, got replayResult, want []string) {
	t.Helper()
	data, err := json.Marshal(got)
	if err != nil {
		t.Fatalf("marshal replay result: %v", err)
	}
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(data, &fields); err != nil {
		t.Fatalf("decode replay result JSON: %v", err)
	}
	provisionalRaw, ok := fields["provisional"]
	if !ok {
		t.Fatalf("provisional marker is missing from JSON: %s", data)
	}
	var provisional bool
	if err := json.Unmarshal(provisionalRaw, &provisional); err != nil || !provisional {
		t.Fatalf("provisional marker should be true, got %s (decode error %v)", provisionalRaw, err)
	}
	trialsRaw, ok := fields["pending_trials"]
	if !ok {
		t.Fatalf("pending_trials marker is missing from JSON: %s", data)
	}
	var trials []string
	if err := json.Unmarshal(trialsRaw, &trials); err != nil {
		t.Fatalf("decode pending_trials marker %s: %v", trialsRaw, err)
	}
	if len(trials) != len(want) {
		t.Fatalf("pending trials = %v, want %v", trials, want)
	}
	for index := range want {
		if trials[index] != want[index] {
			t.Fatalf("pending trials = %v, want %v in original row order", trials, want)
		}
	}
}

func assertNoPendingTrialsJSON(t *testing.T, got replayResult) {
	t.Helper()
	data, err := json.Marshal(got)
	if err != nil {
		t.Fatalf("marshal replay result: %v", err)
	}
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(data, &fields); err != nil {
		t.Fatalf("decode replay result JSON: %v", err)
	}
	for _, name := range []string{"provisional", "pending_trials"} {
		if _, ok := fields[name]; ok {
			t.Errorf("clean replay JSON should omit %q, got %s", name, data)
		}
	}
}

func generatedReplay(checkCount, rowCount, budget int, includeChecks bool) string {
	var input strings.Builder
	fmt.Fprintf(&input, `{"baseline":"r0","budget":%d,"checks":[`, budget)
	for check := 0; check < checkCount; check++ {
		if check > 0 {
			input.WriteByte(',')
		}
		fmt.Fprintf(&input, `"c%d"`, check)
	}
	input.WriteString("]}")
	for row := 1; row <= rowCount; row++ {
		input.WriteByte('\n')
		fmt.Fprintf(&input, `{"id":"r%d","against":"r0","outcome":"unknown","checks":{`, row)
		if includeChecks {
			for check := 0; check < checkCount; check++ {
				if check > 0 {
					input.WriteByte(',')
				}
				fmt.Fprintf(&input, `"c%d":true`, check)
			}
		}
		fmt.Fprintf(&input, `},"evidence":"e%d"}`, row)
	}
	return input.String()
}

func unavailableFreshHeader(count int) string {
	var input strings.Builder
	fmt.Fprintf(&input, `{"baseline":"r0","budget":1,"checks":["wire"],"unavailable_fresh":[`)
	for i := 0; i < count; i++ {
		if i > 0 {
			input.WriteByte(',')
		}
		fmt.Fprintf(&input, `"reserve-%d"`, i)
	}
	input.WriteString("]}")
	return input.String()
}

func TestReconcileMatchesStartsAndSerializesPublicMarker(t *testing.T) {
	ledger := strings.Join([]string{
		`{"baseline":"r0","budget":2,"checks":["wire"]}`,
		`{"id":"r1","against":"r0","evidence":"run1","fresh":"reserve1"}`,
		`{"id":"r2","against":"r1","evidence":"run2"}`,
	}, "\n")
	history := strings.Join([]string{
		`{"baseline":"r0","budget":2,"checks":["wire"]}`,
		`{"id":"r1","against":"r0","outcome":"better","checks":{"wire":true},"evidence":"run1","fresh":"reserve1"}`,
		`{"id":"r2","against":"r1","outcome":"target","checks":{"wire":true},"evidence":"run2"}`,
	}, "\n")

	got, err := reconcileJSONL([]byte(ledger + "\n\n" + history))
	if err != nil {
		t.Fatalf("reconcile matching starts: %v", err)
	}
	assertReconciledResultJSON(t, got, "r2", 2, 0)
}

func TestReconcileMatchesNoFreshDeclarations(t *testing.T) {
	header := `{"baseline":"r0","budget":1,"checks":["wire"],"fresh_required":true}`
	ledger := header + "\n" + `{"id":"r1","against":"r0","evidence":"run1","no_fresh":true}`
	history := header + "\n" + `{"id":"r1","against":"r0","outcome":"better","checks":{"wire":true},"evidence":"run1","no_fresh":true}`
	got, err := reconcileJSONL([]byte(ledger + "\n\n" + history))
	if err != nil {
		t.Fatalf("matching no_fresh declarations should reconcile: %v", err)
	}
	if !got.StartsMatched || got.Spent != 1 || got.Best != "r0" || got.Decisions[0].Decision != "hold" || !got.Decisions[0].NoFresh {
		t.Fatalf("reconciled no_fresh row should stay a marked hold and count as an attempt: %+v", got)
	}
	if got.Provisional || len(got.PendingTrials) != 0 {
		t.Fatalf("reconciled no_fresh row must never be pending: %+v", got)
	}

	for _, test := range []struct {
		name       string
		ledgerRow  string
		historyRow string
	}{
		{
			name:       "history omits declaration",
			ledgerRow:  `{"id":"r1","against":"r0","evidence":"run1","no_fresh":true}`,
			historyRow: `{"id":"r1","against":"r0","outcome":"better","checks":{"wire":true},"evidence":"run1"}`,
		},
		{
			name:       "history adds declaration",
			ledgerRow:  `{"id":"r1","against":"r0","evidence":"run1"}`,
			historyRow: `{"id":"r1","against":"r0","outcome":"better","checks":{"wire":true},"evidence":"run1","no_fresh":true}`,
		},
	} {
		t.Run(test.name, func(t *testing.T) {
			mismatchedLedger := header + "\n" + test.ledgerRow
			mismatchedHistory := header + "\n" + test.historyRow
			if _, err := reconcileJSONL([]byte(mismatchedLedger + "\n\n" + mismatchedHistory)); err == nil ||
				!strings.Contains(err.Error(), "row 1 field no_fresh") {
				t.Fatalf("mismatched no_fresh declaration should be identified, got %v", err)
			}
		})
	}
}

func TestReconcileRejectsReorderedStarts(t *testing.T) {
	ledger := strings.Join([]string{
		`{"baseline":"r0","budget":2,"checks":["wire"]}`,
		`{"id":"r1","against":"r0","evidence":"run1"}`,
		`{"id":"r2","against":"r0","evidence":"run2"}`,
	}, "\n")
	history := strings.Join([]string{
		`{"baseline":"r0","budget":2,"checks":["wire"]}`,
		`{"id":"r2","against":"r0","outcome":"unknown","checks":{},"evidence":"run2"}`,
		`{"id":"r1","against":"r0","outcome":"unknown","checks":{},"evidence":"run1"}`,
	}, "\n")

	if _, err := reconcileJSONL([]byte(ledger + "\n\n" + history)); err == nil {
		t.Fatal("reconcile accepted a history whose starts were reordered")
	}
}

func TestReconcileAllowsPartialHistoryRepairWithCRLF(t *testing.T) {
	ledger := strings.Join([]string{
		`{"baseline":"r0","budget":1,"checks":["wire","speed"]}`,
		`{"id":"r1","against":"r0","evidence":"run1","fresh":"reserve1"}`,
	}, "\n")
	partialHistory := strings.Join([]string{
		`{"baseline":"r0","budget":1,"checks":["wire","speed"]}`,
		`{"id":"r1","against":"r0","outcome":"unknown","checks":{},"evidence":"run1","fresh":"reserve1"}`,
	}, "\n")
	partial, err := reconcileJSONL([]byte(ledger + "\n\n" + partialHistory))
	if err != nil {
		t.Fatalf("reconcile partial history: %v", err)
	}
	assertReconciledResultJSON(t, partial, "r0", 1, 0)

	repairedHistory := strings.Join([]string{
		`{"baseline":"r0","budget":1,"checks":["speed","wire"],"fresh_required":false,"unavailable_fresh":[]}`,
		`{"id":"r1","against":"r0","outcome":"better","checks":{"wire":true,"speed":true},"evidence":"run1","fresh":"reserve1"}`,
	}, "\r\n")
	crlfInput := strings.ReplaceAll(ledger, "\n", "\r\n") + "\r\n\r\n" + repairedHistory + "\r\n"
	repaired, err := reconcileJSONL([]byte(crlfInput))
	if err != nil {
		t.Fatalf("reconcile repaired CRLF history: %v", err)
	}
	assertReconciledResultJSON(t, repaired, "r1", 1, 0)
}

func assertReconciledResultJSON(t *testing.T, got replayResult, best string, spent, remaining int) {
	t.Helper()
	data, err := json.Marshal(got)
	if err != nil {
		t.Fatalf("marshal reconciled result: %v", err)
	}
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(data, &fields); err != nil {
		t.Fatalf("decode reconciled result JSON: %v", err)
	}
	var startsMatched bool
	if raw, ok := fields["starts_matched"]; !ok {
		t.Fatalf("reconciled result is missing starts_matched: %s", data)
	} else if err := json.Unmarshal(raw, &startsMatched); err != nil || !startsMatched {
		t.Fatalf("starts_matched should be true, got %s (decode error %v)", raw, err)
	}
	var gotBest string
	if err := json.Unmarshal(fields["best"], &gotBest); err != nil || gotBest != best {
		t.Fatalf("best = %q, want %q (decode error %v)", gotBest, best, err)
	}
	var gotSpent, gotRemaining int
	if err := json.Unmarshal(fields["spent"], &gotSpent); err != nil || gotSpent != spent {
		t.Fatalf("spent = %d, want %d (decode error %v)", gotSpent, spent, err)
	}
	if err := json.Unmarshal(fields["remaining"], &gotRemaining); err != nil || gotRemaining != remaining {
		t.Fatalf("remaining = %d, want %d (decode error %v)", gotRemaining, remaining, err)
	}
}

func TestAuditRowExtraChecksRejectMissingAndAcceptLateCompletion(t *testing.T) {
	rows := []string{
		`{"baseline":"v0","budget":3,"checks":["parity"]}`,
		`{"id":"v1","against":"v0","outcome":"better","extra_checks":["edge_probe"],"checks":{"edge_probe":false},"evidence":"run1"}`,
		`{"id":"v2","against":"v0","outcome":"better","checks":{"parity":true},"evidence":"run2"}`,
		`{"id":"v3","against":"v2","outcome":"better","extra_checks":["edge_probe"],"checks":{"parity":true},"evidence":"run3"}`,
	}
	got := auditValid(t, strings.Join(rows, "\n"))
	if got.Best != "v2" || got.Spent != 3 || got.Remaining != 0 {
		t.Fatalf("false extra must reject, the unselected later row advances, and the missing extra holds: %+v", got)
	}
	if got.Decisions[0].Decision != "reject" || got.Decisions[1].Decision != "advance" || got.Decisions[2].Decision != "hold" {
		t.Fatalf("unexpected row-extra decisions: %+v", got.Decisions)
	}
	if !strings.Contains(strings.Join(got.Decisions[0].Reasons, " "), `check "edge_probe" failed`) ||
		!strings.Contains(strings.Join(got.Decisions[0].Reasons, " "), `required check "parity" is missing`) {
		t.Fatalf("a false selected extra must reject despite another missing required result: %+v", got.Decisions[0].Reasons)
	}
	if !got.Provisional || len(got.PendingTrials) != 1 || got.PendingTrials[0] != "v3" {
		t.Fatalf("missing selected extra should leave v3 pending: %+v", got)
	}
	assertDecisionExtraChecksJSON(t, got.Decisions[0], []string{"edge_probe"})
	assertDecisionExtraChecksJSON(t, got.Decisions[2], []string{"edge_probe"})
	assertDecisionHasNoExtraChecksJSON(t, got.Decisions[1])

	rows[3] = `{"id":"v3","against":"v2","outcome":"better","extra_checks":["edge_probe"],"checks":{"parity":true,"edge_probe":true},"evidence":"run3"}`
	completed := auditValid(t, strings.Join(rows, "\n"))
	if completed.Best != "v3" || completed.Spent != 3 || completed.Decisions[2].Decision != "advance" {
		t.Fatalf("completing the original selected extra should advance without changing spend: %+v", completed)
	}
	assertNoPendingTrialsJSON(t, completed)
}

func TestAuditValidatesExtraChecksAndKeepsThemRowScoped(t *testing.T) {
	invalid := []struct {
		name string
		row  string
	}{
		{"empty", `{"id":"v1","against":"v0","outcome":"better","extra_checks":[],"checks":{},"evidence":"run1"}`},
		{"null", `{"id":"v1","against":"v0","outcome":"better","extra_checks":null,"checks":{},"evidence":"run1"}`},
		{"not an array", `{"id":"v1","against":"v0","outcome":"better","extra_checks":"edge","checks":{},"evidence":"run1"}`},
		{"invalid ID", `{"id":"v1","against":"v0","outcome":"better","extra_checks":[".edge"],"checks":{},"evidence":"run1"}`},
		{"duplicate", `{"id":"v1","against":"v0","outcome":"better","extra_checks":["edge","edge"],"checks":{},"evidence":"run1"}`},
		{"overlaps header", `{"id":"v1","against":"v0","outcome":"better","extra_checks":["parity"],"checks":{},"evidence":"run1"}`},
	}
	for _, test := range invalid {
		t.Run(test.name, func(t *testing.T) {
			input := `{"baseline":"v0","budget":1,"checks":["parity"]}` + "\n" + test.row
			if _, err := auditJSONL([]byte(input)); err == nil {
				t.Fatal("invalid extra_checks declaration was accepted")
			}
		})
	}

	if _, err := auditJSONL([]byte(`{"baseline":"v0","budget":1,"checks":["parity"],"extra_checks":["edge"]}`)); err == nil {
		t.Fatal("header must not accept extra_checks")
	}

	caseDistinct := auditValid(t, strings.Join([]string{
		`{"baseline":"v0","budget":1,"checks":["parity"]}`,
		`{"id":"v1","against":"v0","outcome":"better","extra_checks":["edge","Edge"],"checks":{},"evidence":"run1"}`,
	}, "\n"))
	assertDecisionExtraChecksJSON(t, caseDistinct.Decisions[0], []string{"edge", "Edge"})

	_, err := auditJSONL([]byte(strings.Join([]string{
		`{"baseline":"v0","budget":2,"checks":["parity"]}`,
		`{"id":"v1","against":"v0","outcome":"better","extra_checks":["edge"],"checks":{"parity":true,"edge":true},"evidence":"run1"}`,
		`{"id":"v2","against":"v1","outcome":"better","checks":{"parity":true,"edge":true},"evidence":"run2"}`,
	}, "\n")))
	if err == nil {
		t.Fatal("later row must not reuse an earlier row's extra declaration")
	}
}

func TestReconcileComparesExtraChecksAsPerRowSets(t *testing.T) {
	header := `{"baseline":"v0","budget":2,"checks":["parity"]}`
	match := strings.Join([]string{
		`{"id":"v1","against":"v0","evidence":"run1","extra_checks":["edge","surface"]}`,
		`{"id":"v2","against":"v1","evidence":"run2"}`,
	}, "\n")
	history := strings.Join([]string{
		`{"id":"v1","against":"v0","outcome":"unknown","checks":{},"evidence":"run1","extra_checks":["surface","edge"]}`,
		`{"id":"v2","against":"v1","outcome":"unknown","checks":{},"evidence":"run2"}`,
	}, "\n")
	got, err := reconcileJSONL([]byte(header + "\n" + match + "\n\n" + header + "\n" + history))
	if err != nil || !got.StartsMatched {
		t.Fatalf("same row selections in a different order should reconcile: result=%+v error=%v", got, err)
	}

	tests := []struct {
		name        string
		ledgerRows  []string
		historyRows []string
		wantRow     string
	}{
		{
			name: "ledger declaration missing in history",
			ledgerRows: []string{
				`{"id":"v1","against":"v0","evidence":"run1","extra_checks":["edge"]}`,
			},
			historyRows: []string{
				`{"id":"v1","against":"v0","outcome":"unknown","checks":{},"evidence":"run1"}`,
			},
			wantRow: "row 1",
		},
		{
			name: "history adds a declaration",
			ledgerRows: []string{
				`{"id":"v1","against":"v0","evidence":"run1"}`,
			},
			historyRows: []string{
				`{"id":"v1","against":"v0","outcome":"unknown","checks":{},"evidence":"run1","extra_checks":["edge"]}`,
			},
			wantRow: "row 1",
		},
		{
			name: "selections switched across rows",
			ledgerRows: []string{
				`{"id":"v1","against":"v0","evidence":"run1","extra_checks":["edge"]}`,
				`{"id":"v2","against":"v0","evidence":"run2","extra_checks":["surface"]}`,
			},
			historyRows: []string{
				`{"id":"v1","against":"v0","outcome":"unknown","checks":{},"evidence":"run1","extra_checks":["surface"]}`,
				`{"id":"v2","against":"v0","outcome":"unknown","checks":{},"evidence":"run2","extra_checks":["edge"]}`,
			},
			wantRow: "row 1",
		},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			ledger := header + "\n" + strings.Join(test.ledgerRows, "\n")
			history := header + "\n" + strings.Join(test.historyRows, "\n")
			if _, err := reconcileJSONL([]byte(ledger + "\n\n" + history)); err == nil ||
				!strings.Contains(err.Error(), "reconcile mismatch") ||
				!strings.Contains(err.Error(), test.wantRow) ||
				!strings.Contains(err.Error(), "extra_checks") {
				t.Fatalf("expected row-specific extra_checks mismatch, got %v", err)
			}
		})
	}
}

func TestAuditCountsRowExtraChecksAtExactCaps(t *testing.T) {
	const overLimitMessage = "run requires at least 50025 check/row evaluations; limit is 50000"

	if got := auditValid(t, generatedExtraChecksReplay(127, 1)); got.Spent != 1 {
		t.Fatalf("128 combined checks on one row should fit: %+v", got)
	}
	if _, err := auditJSONL([]byte(generatedExtraChecksReplay(128, 1))); err == nil {
		t.Fatalf("129 combined checks on one row should fail its row cap, got %v", err)
	}

	if got := auditValid(t, generatedExtraChecksReplay(24, maxTrialRows)); got.Spent != maxTrialRows {
		t.Fatalf("25 declared checks on each of 2000 rows should fit exactly 50000 evaluations even with absent results: spent %d", got.Spent)
	}
	if _, err := auditJSONL([]byte(generatedExtraChecksReplay(25, maxTrialRows))); err == nil || err.Error() != overLimitMessage {
		t.Fatalf("early over-cap audit error = %v, want %q", err, overLimitMessage)
	}
}

func TestReconcileCountsGuardEvaluationsInEachBlock(t *testing.T) {
	const overLimitMessage = "run requires at least 50025 check/row evaluations; limit is 50000"

	if got, err := reconcileJSONL([]byte(generatedExtraLedger(24, maxTrialRows) + "\n\n" + generatedExtraChecksReplay(24, maxTrialRows))); err != nil || !got.StartsMatched {
		t.Fatalf("each block should accept exactly 50000 evaluations: result=%+v error=%v", got, err)
	}

	for _, test := range []struct {
		name          string
		ledgerExtras  int
		historyExtras int
	}{
		{name: "ledger", ledgerExtras: 25},
		{name: "history", historyExtras: 25},
	} {
		t.Run(test.name, func(t *testing.T) {
			_, err := reconcileJSONL([]byte(generatedExtraLedger(test.ledgerExtras, maxTrialRows) + "\n\n" + generatedExtraChecksReplay(test.historyExtras, maxTrialRows)))
			want := "malformed reconcile input: " + test.name + " " + overLimitMessage
			if err == nil || err.Error() != want {
				t.Fatalf("early over-cap %s error = %v, want %q", test.name, err, want)
			}
		})
	}
}

func generatedExtraChecksReplay(extraCount, rowCount int) string {
	var input strings.Builder
	fmt.Fprintf(&input, `{"baseline":"r0","budget":%d,"checks":["parity"]}`, rowCount)
	for row := 1; row <= rowCount; row++ {
		input.WriteByte('\n')
		fmt.Fprintf(&input, `{"id":"r%d","against":"r0","outcome":"unknown","checks":{},"evidence":"e%d"`, row, row)
		if extraCount > 0 {
			input.WriteString(`,"extra_checks":[`)
			for extra := 0; extra < extraCount; extra++ {
				if extra > 0 {
					input.WriteByte(',')
				}
				fmt.Fprintf(&input, `"g%d"`, extra)
			}
			input.WriteByte(']')
		}
		input.WriteByte('}')
	}
	return input.String()
}

func generatedExtraLedger(extraCount, rowCount int) string {
	var input strings.Builder
	fmt.Fprintf(&input, `{"baseline":"r0","budget":%d,"checks":["parity"]}`, rowCount)
	for row := 1; row <= rowCount; row++ {
		input.WriteByte('\n')
		fmt.Fprintf(&input, `{"id":"r%d","against":"r0","evidence":"e%d"`, row, row)
		if extraCount > 0 {
			input.WriteString(`,"extra_checks":[`)
			for extra := 0; extra < extraCount; extra++ {
				if extra > 0 {
					input.WriteByte(',')
				}
				fmt.Fprintf(&input, `"g%d"`, extra)
			}
			input.WriteByte(']')
		}
		input.WriteByte('}')
	}
	return input.String()
}

func assertDecisionExtraChecksJSON(t *testing.T, got decision, want []string) {
	t.Helper()
	data, err := json.Marshal(got)
	if err != nil {
		t.Fatalf("marshal decision: %v", err)
	}
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(data, &fields); err != nil {
		t.Fatalf("decode decision JSON: %v", err)
	}
	var selected []string
	if raw, ok := fields["extra_checks"]; !ok {
		t.Fatalf("selected row's extra_checks missing from decision: %s", data)
	} else if err := json.Unmarshal(raw, &selected); err != nil || strings.Join(selected, "\x00") != strings.Join(want, "\x00") {
		t.Fatalf("decision extra_checks = %v, want %v (decode error %v)", selected, want, err)
	}
}

func assertDecisionHasNoExtraChecksJSON(t *testing.T, got decision) {
	t.Helper()
	data, err := json.Marshal(got)
	if err != nil {
		t.Fatalf("marshal decision: %v", err)
	}
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(data, &fields); err != nil {
		t.Fatalf("decode decision JSON: %v", err)
	}
	if _, ok := fields["extra_checks"]; ok {
		t.Fatalf("row without selected extras should omit extra_checks: %s", data)
	}
}
