package main

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestHandleQueueSummarizesAndSortsWithoutReasons(t *testing.T) {
	input := []byte(`{"threshold_secs":3600,"jobs":[{"id":9,"connected":true,"state":"waiting","waited_secs":3600,"vram_gb":9,"reason":"GPU memory: private project name"},{"id":3,"connected":true,"state":"waiting","waited_secs":7200,"vram_gb":4,"reason":"waiting for worker"},{"id":7,"connected":false,"state":"running","waited_secs":3600,"vram_gb":1,"reason":"GPU memory: another private name"}]}`)

	got, err := handleQueue(input)
	if err != nil {
		t.Fatalf("handleQueue() error = %v", err)
	}
	encoded, err := json.Marshal(got)
	if err != nil {
		t.Fatal(err)
	}
	output := string(encoded)
	for _, private := range []string{"private project name", "another private name", "waiting for worker"} {
		if strings.Contains(output, private) {
			t.Errorf("output exposed raw reason %q: %s", private, output)
		}
	}

	summary, ok := got.(queueSummary)
	if !ok {
		t.Fatalf("handleQueue() returned %T, want queueSummary", got)
	}
	if summary.ConnectedWaiting != 2 || summary.GPUBlocked != 1 {
		t.Fatalf("counts = connected waiting %d, GPU blocked %d; want 2 and 1", summary.ConnectedWaiting, summary.GPUBlocked)
	}
	if len(summary.AtOrOverThreshold) != 2 {
		t.Fatalf("at-or-over-threshold jobs = %d, want 2", len(summary.AtOrOverThreshold))
	}
	want := []queueAgeFlag{{ID: 3, WaitedSecs: 7200}, {ID: 9, WaitedSecs: 3600}}
	for i := range want {
		if summary.AtOrOverThreshold[i] != want[i] {
			t.Errorf("age flags = %#v, want %#v", summary.AtOrOverThreshold, want)
			break
		}
	}
	if summary.AgeFlagInterpretation != "investigation only; no verdict or action" {
		t.Errorf("age flag interpretation = %q", summary.AgeFlagInterpretation)
	}
}

func TestHandleQueueRejectsMissingAndInvalidInputs(t *testing.T) {
	validJob := `{"id":9,"connected":true,"state":"waiting","waited_secs":3600,"vram_gb":9,"reason":"GPU memory: private"}`
	tests := []struct {
		name  string
		input string
	}{
		{name: "empty input", input: ``},
		{name: "missing threshold", input: `{"jobs":[]}`},
		{name: "missing jobs", input: `{"threshold_secs":3600}`},
		{name: "missing job field", input: `{"threshold_secs":3600,"jobs":[{"id":9,"connected":true,"state":"waiting","waited_secs":3600,"vram_gb":9}]}`},
		{name: "negative threshold", input: `{"threshold_secs":-1,"jobs":[]}`},
		{name: "negative job ID", input: `{"threshold_secs":3600,"jobs":[{"id":-1,"connected":true,"state":"waiting","waited_secs":3600,"vram_gb":9,"reason":"GPU memory: private"}]}`},
		{name: "negative wait", input: `{"threshold_secs":3600,"jobs":[{"id":9,"connected":true,"state":"waiting","waited_secs":-1,"vram_gb":9,"reason":"GPU memory: private"}]}`},
		{name: "negative VRAM", input: `{"threshold_secs":3600,"jobs":[{"id":9,"connected":true,"state":"waiting","waited_secs":3600,"vram_gb":-1,"reason":"GPU memory: private"}]}`},
		{name: "duplicate IDs", input: `{"threshold_secs":3600,"jobs":[` + validJob + `,` + validJob + `]}`},
		{name: "unknown field", input: `{"threshold_secs":3600,"jobs":[],"unexpected":true}`},
		{name: "null jobs", input: `{"threshold_secs":3600,"jobs":null}`},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			if _, err := handleQueue([]byte(test.input)); err == nil {
				t.Fatal("handleQueue() succeeded, want error")
			}
		})
	}
}
