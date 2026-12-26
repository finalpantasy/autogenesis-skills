package main

import (
	"encoding/json"
	"testing"
)

func TestOutcomeExactStrings(t *testing.T) {
	for _, tc := range []struct{ expected, got, want string }{
		{`\ud800`, `\ud801`, "error"},
		{`\uDC00`, `\ufffd`, "error"},
		{`\ud800\u1234`, `x`, "error"},
		{`\ud83d\ude80`, "🚀", "verified"},
		{`\\ud800`, `\\ud801`, "reject"},
		{"é", `e\u0301`, "reject"},
	} {
		raw := []byte(`{"run":"job","expected":{"id":"` + tc.expected + `"},"observed":{"id":{"run":"job","value":"` + tc.got + `"}}}`)
		r, err := checkOutcome(raw)
		if tc.want == "error" && err != nil {
			continue
		}
		if err != nil || r.Status != tc.want {
			t.Errorf("%s vs %s: want %s, got %v %v", tc.expected, tc.got, tc.want, r, err)
		}
	}
}

func TestGuardPreservesScore(t *testing.T) {
	const raw = `{"score":{"best":[9007199254740993],"candidate":[0.0000000000000000001],"checks":{"existing":false}},"outcome":{"run":"job","expected":{"paid":"yes"}}}`
	result, err := guardScore(nil, []byte(raw))
	if err != nil {
		t.Fatal(err)
	}
	got := result.(map[string]json.RawMessage)
	for k, want := range map[string]string{"best": "[9007199254740993]", "candidate": "[0.0000000000000000001]", "checks": `{"existing":false}`, "required_evidence": `["run_outcome"]`} {
		if string(got[k]) != want {
			t.Errorf("%s = %s, want %s", k, got[k], want)
		}
	}
}

func TestGuardBadInput(t *testing.T) {
	for _, raw := range []string{
		`{"score":{"best":[1]}}`,
		`{"score":{"required_evidence":[]},"artifacts":{}}`,
		`{"score":{"checks":{"artifact_identity":true}},"artifacts":{}}`,
		`{"score":{"checks":{"a":true,"a":false}},"artifacts":{}}`,
		`{"score":{"checks":{"a":"true"}},"artifacts":{}}`,
		`{"score":{"checks":{}},"artifacts":{"baseline":"bad"}}`,
		`{"score":{"checks":{}},"outcome":{"run":"job","expected":{"paid":"yes"},"observed":{"paid":{"run":"job","value":"yes","Value":"no"}}}}`,
	} {
		if got, err := guardScore(nil, []byte(raw)); err == nil || got != nil {
			t.Errorf("accepted %s", raw)
		}
	}
}
