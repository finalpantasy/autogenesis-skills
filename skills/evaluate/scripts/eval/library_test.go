package main

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"
)

func libraryFixture(t *testing.T, s *Store, suffix, project, verdict string) string {
	t.Helper()

	benchmark := regressFixtureBenchmark()
	benchmark.Plan.ID = "benchmark-" + suffix
	benchmark.Plan.Project = project
	benchmark.Plan.Goal = "verify the reviewed change"
	trial := regressFixtureTrial()
	trial.ID = "trial-" + suffix
	trial.Benchmark = benchmark.Plan.ID
	trial.PlanHash = digest(benchmark)
	trial.Evidence = "private-evidence-" + suffix
	switch verdict {
	case "reject":
		for i := range trial.Rows {
			pair := trial.Rows[i].Values["quality"]
			pair.After = pair.Before
			trial.Rows[i].Values["quality"] = pair
		}
	case "hold":
		trial.Exposed = true
	case "accept":
	default:
		t.Fatalf("unknown fixture verdict %q", verdict)
	}

	if err := s.Put("benchmarks", benchmark.Plan.ID, benchmark); err != nil {
		t.Fatalf("store benchmark: %v", err)
	}
	binding := binding{
		ID:        trial.ID,
		Benchmark: trial.Benchmark,
		PlanHash:  trial.PlanHash,
		Baseline:  trial.Baseline,
		Candidate: trial.Candidate,
	}
	bindingRaw, err := json.Marshal(binding)
	if err != nil {
		t.Fatalf("marshal binding: %v", err)
	}
	if _, err := sealTrial(s, bindingRaw); err != nil {
		t.Fatalf("seal fixture trial: %v", err)
	}
	trialRaw, err := json.Marshal(trial)
	if err != nil {
		t.Fatalf("marshal trial: %v", err)
	}
	if _, err := process(s, trialRaw, true); err != nil {
		t.Fatalf("record fixture trial: %v", err)
	}
	return trial.ID
}

func learnFixture(t *testing.T, s *Store, id, trialID, lesson, tags string) Learning {
	t.Helper()
	request := fmt.Sprintf(`{"id":%q,"trial_id":%q,"lesson":%q,"scope":"hidden benchmark cases","limitations":"Only applies to this measured change.","tags":[%q],"reviewed":true}`, id, trialID, lesson, tags)
	got, err := handleLearn(s, []byte(request))
	if err != nil {
		t.Fatalf("learn %q: %v", id, err)
	}
	entry, ok := got.(Learning)
	if !ok {
		t.Fatalf("learn returned %T, want Learning", got)
	}
	return entry
}

func TestLearnRequiresReviewAndReplayVerifiedTrialWithoutExposingEvidence(t *testing.T) {
	s := &Store{Root: t.TempDir()}
	trialID := libraryFixture(t, s, "learn", "Project Cedar", "accept")
	request := `{"id":"lesson-learn","trial_id":"trial-learn","lesson":"The guarded change improved quality.","scope":"hidden benchmark cases","limitations":"Applies only to this candidate and baseline.","tags":["quality"],"reviewed":true}`
	got, err := handleLearn(s, []byte(request))
	if err != nil {
		t.Fatalf("handleLearn returned error: %v", err)
	}
	entry, ok := got.(Learning)
	if !ok {
		t.Fatalf("handleLearn returned %T, want Learning", got)
	}
	if entry.TrialID != trialID || entry.Project != "Project Cedar" || entry.Verdict != "accept" || !entry.Reviewed {
		t.Fatalf("stored provenance = %+v", entry)
	}
	encoded, err := json.Marshal(entry)
	if err != nil {
		t.Fatalf("marshal learning response: %v", err)
	}
	if strings.Contains(string(encoded), "private-evidence-learn") || strings.Contains(string(encoded), `"evidence"`) {
		t.Fatalf("learning response exposed raw evidence data: %s", encoded)
	}

	unreviewed := strings.Replace(request, `"reviewed":true`, `"reviewed":false`, 1)
	if _, err := handleLearn(s, []byte(unreviewed)); err == nil || !strings.Contains(err.Error(), "reviewed") {
		t.Fatalf("unreviewed lesson error = %v, want reviewed requirement", err)
	}
	missingTrial := strings.Replace(request, `"trial-learn"`, `"trial-missing"`, 1)
	if _, err := handleLearn(s, []byte(missingTrial)); err == nil || !strings.Contains(err.Error(), "not replay-verified") {
		t.Fatalf("missing trial error = %v, want replay-verification error", err)
	}
}

func TestSearchKeepsRejectAndHoldDistinctAndRetirementIsAppendOnly(t *testing.T) {
	s := &Store{Root: t.TempDir()}
	acceptedTrial := libraryFixture(t, s, "accept", "Project Cedar", "accept")
	rejectedTrial := libraryFixture(t, s, "reject", "Project Birch", "reject")
	heldTrial := libraryFixture(t, s, "hold", "Project Cedar", "hold")
	accepted := learnFixture(t, s, "lesson-accept", acceptedTrial, "Guarded quality gain held on hidden cases.", "quality")
	rejected := learnFixture(t, s, "lesson-reject", rejectedTrial, "No quality gain appeared under the guard.", "negative")
	held := learnFixture(t, s, "lesson-hold", heldTrial, "Evidence was exposed, so the result is inconclusive.", "inconclusive")
	if accepted.Verdict != "accept" || rejected.Verdict != "reject" || held.Verdict != "hold" {
		t.Fatalf("verdicts were not preserved: accept=%q reject=%q hold=%q", accepted.Verdict, rejected.Verdict, held.Verdict)
	}

	filtered, err := handleSearch(s, []byte(`{"project":"project cedar","tag":"quality","query":"guarded","limit":10}`))
	if err != nil {
		t.Fatalf("filtered search: %v", err)
	}
	filteredResult := filtered.(searchResult)
	if filteredResult.Count != 1 || filteredResult.Results[0].ID != "lesson-accept" {
		t.Fatalf("filtered results = %+v", filteredResult)
	}

	negative, err := handleSearch(s, []byte(`{"tag":"negative"}`))
	if err != nil {
		t.Fatalf("negative search: %v", err)
	}
	if got := negative.(searchResult).Results; len(got) != 1 || got[0].Verdict != "reject" {
		t.Fatalf("negative result = %+v, want rejected lesson", got)
	}
	inconclusive, err := handleSearch(s, []byte(`{"query":"inconclusive"}`))
	if err != nil {
		t.Fatalf("inconclusive search: %v", err)
	}
	if got := inconclusive.(searchResult).Results; len(got) != 1 || got[0].Verdict != "hold" {
		t.Fatalf("inconclusive result = %+v, want held lesson", got)
	}

	if _, err := handleRetire(s, []byte(`{"learning_id":"lesson-accept","reason":"The benchmark design is stale."}`)); err != nil {
		t.Fatalf("retire lesson: %v", err)
	}
	active, err := handleSearch(s, []byte(`{"project":"Project Cedar"}`))
	if err != nil {
		t.Fatalf("active search after retirement: %v", err)
	}
	for _, entry := range active.(searchResult).Results {
		if entry.ID == "lesson-accept" {
			t.Fatal("retired lesson appeared in default search")
		}
	}
	all, err := handleSearch(s, []byte(`{"project":"Project Cedar","include_retired":true}`))
	if err != nil {
		t.Fatalf("inclusive search: %v", err)
	}
	foundRetired := false
	for _, entry := range all.(searchResult).Results {
		if entry.ID == "lesson-accept" {
			foundRetired = entry.Retired
		}
	}
	if !foundRetired {
		t.Fatal("include_retired did not expose retirement state")
	}
	if _, err := handleRetire(s, []byte(`{"learning_id":"lesson-accept","reason":"Retire again."}`)); err == nil || !strings.Contains(err.Error(), "already retired") {
		t.Fatalf("duplicate retirement error = %v, want already retired", err)
	}
}

func TestSearchCapsResultsAndDoesNotReturnEvidenceReferences(t *testing.T) {
	s := &Store{Root: t.TempDir()}
	for i := 0; i < 3; i++ {
		suffix := fmt.Sprintf("cap-%d", i)
		trialID := libraryFixture(t, s, suffix, "Project Birch", "accept")
		learnFixture(t, s, "lesson-"+suffix, trialID, "A short repeatable lesson.", "repeatable")
	}
	got, err := handleSearch(s, []byte(`{"query":"repeatable","limit":2}`))
	if err != nil {
		t.Fatalf("search with cap: %v", err)
	}
	result := got.(searchResult)
	if result.Count != 2 || !result.HasMore {
		t.Fatalf("capped search = %+v, want two results and has_more", result)
	}
	encoded, err := json.Marshal(result)
	if err != nil {
		t.Fatalf("marshal search: %v", err)
	}
	if strings.Contains(string(encoded), "private-evidence-") || strings.Contains(string(encoded), `"evidence"`) {
		t.Fatalf("search response exposed evidence references: %s", encoded)
	}
	if _, err := handleSearch(s, []byte(`{"limit":101}`)); err == nil || !strings.Contains(err.Error(), "between 1 and") {
		t.Fatalf("out of range limit error = %v", err)
	}
}
