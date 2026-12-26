package examples

import (
	"bytes"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"testing"
)

// Exercise the public CLI. A zero exit status alone cannot distinguish these outcomes.
func TestQueueWalkthrough(t *testing.T) {
	raw, err := os.ReadFile("queue.json")
	if err != nil {
		t.Fatal(err)
	}
	bin := filepath.Join(t.TempDir(), "score")
	if runtime.GOOS == "windows" {
		bin += ".exe"
	}
	if out, err := exec.Command("go", "build", "-o", bin, "../skills/evolve/scripts/score.go").CombinedOutput(); err != nil {
		t.Fatalf("build scorer: %v: %s", err, out)
	}
	for _, tc := range []struct{ name, want, reason string }{
		{"original", "reject", "check failed: p95_no_worse"},
		{"missing", "hold", "required check missing: p95_no_worse"},
		{"passing-control", "eligible", ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			input := raw
			if tc.name != "original" {
				var doc map[string]json.RawMessage
				if err := json.Unmarshal(raw, &doc); err != nil {
					t.Fatal(err)
				}
				var checks map[string]bool
				if err := json.Unmarshal(doc["checks"], &checks); err != nil {
					t.Fatal(err)
				}
				delete(checks, "p95_no_worse")
				if tc.name == "passing-control" {
					checks["p95_no_worse"] = true
				}
				var err error
				doc["checks"], err = json.Marshal(checks)
				if err != nil {
					t.Fatal(err)
				}
				input, err = json.Marshal(doc)
				if err != nil {
					t.Fatal(err)
				}
			}
			cmd := exec.Command(bin, "--require", "same_job_count", "--require", "p95_no_worse")
			cmd.Stdin = bytes.NewReader(input)
			out, err := cmd.CombinedOutput()
			if err != nil {
				t.Fatalf("score: %v: %s", err, out)
			}
			var result struct {
				Verdict string
				Reason  string
				Gain    int `json:"worst_case_gain"`
			}
			if err := json.Unmarshal(out, &result); err != nil {
				t.Fatal(err)
			}
			if result.Verdict != tc.want || result.Gain != 480 || (tc.reason != "" && result.Reason != tc.reason) {
				t.Fatalf("expected %s with 480 s gain and reason %q, got %s", tc.want, tc.reason, out)
			}
		})
	}
}

func TestGuardedScore(t *testing.T) {
	dir := t.TempDir()
	build := func(name, work, target string) string {
		bin := filepath.Join(dir, name+".exe")
		cmd := exec.Command("go", "build", "-o", bin, target)
		cmd.Dir = work
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("build %s: %v %s", name, err, out)
		}
		return bin
	}
	guard := build("eval", "../skills/evaluate/scripts/eval", ".")
	scorer := build("score", "../skills/evolve/scripts", "score.go")
	a, b := string(bytes.Repeat([]byte("a"), 64)), string(bytes.Repeat([]byte("b"), 64))
	for _, tc := range []struct{ name, run, value, observed, want string }{
		{"positive", "trip", "yes", b, "eligible"},
		{"wrong-run", "other", "yes", b, "hold"},
		{"missing-digest", "trip", "yes", "", "hold"},
		{"replaced-build", "trip", "yes", a, "reject"},
		{"miss", "trip", "no", b, "reject"},
		{"original-check", "trip", "yes", b, "reject"},
		{"forged", "trip", "yes", b, "error"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			checks := map[string]bool{"budget": tc.name != "original-check"}
			if tc.name == "forged" {
				checks["run_outcome"] = true
			}
			req := map[string]any{
				"score":     map[string]any{"direction": "min", "min_gain": 1, "best": []int{849}, "candidate": []int{369}, "checks": checks},
				"artifacts": map[string]string{"baseline": a, "candidate": b, "observed_baseline": a, "observed_candidate": tc.observed},
				"outcome":   map[string]any{"run": "trip", "expected": map[string]string{"paid": "yes"}, "observed": map[string]any{"paid": map[string]string{"run": tc.run, "value": tc.value}}},
			}
			raw, err := json.Marshal(req)
			if err != nil {
				t.Fatal(err)
			}
			cmd := exec.Command(guard, "guard-score")
			cmd.Stdin = bytes.NewReader(raw)
			prepared, err := cmd.Output()
			if tc.want == "error" {
				if err == nil || len(prepared) > 0 {
					t.Fatal("accepted prefilled evidence")
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			cmd = exec.Command(scorer, "--require", "budget")
			cmd.Stdin = bytes.NewReader(prepared)
			out, err := cmd.CombinedOutput()
			var got struct{ Verdict string }
			if err != nil || json.Unmarshal(out, &got) != nil || got.Verdict != tc.want {
				t.Fatalf("%v want %s, got %s", err, tc.want, out)
			}
		})
	}
}
