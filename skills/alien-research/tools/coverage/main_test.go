package main

import (
	"bytes"
	"encoding/json"
	"os"
	"reflect"
	"runtime"
	"sort"
	"strconv"
	"strings"
	"testing"
)

const exampleOne = `{"routes":["names","counter"],"controls":["known"]}
{"id":"q1","route":"names","index":"crossref","status":"ok","inspected":2,"families":["study-one"],"recovered":["known"]}
{"id":"q2","route":"counter","index":"arxiv","status":"ok","inspected":0}
{"id":"q3","route":"names","index":"openalex","status":"partial","inspected":1,"families":["study-one"]}`

const exampleTwo = `{"routes":["names","counter"],"controls":["known","seed"]}
{"id":"q10","route":"names","index":"crossref","status":"partial","inspected":1,"families":["candidate"]}
{"id":"q11","route":"counter","index":"arxiv","status":"failed","inspected":0}`

type serializedOffRouteRecovery struct {
	Query   string `json:"query"`
	Control string `json:"control"`
}

type serializedControlCoverage struct {
	MissingCompleteRoutes []string                     `json:"missing_complete_routes"`
	MissedControls        []string                     `json:"missed_controls"`
	ArtifactFamilies      []string                     `json:"artifact_families"`
	RepeatedFamilies      []string                     `json:"repeated_families"`
	OffRouteRecoveries    []serializedOffRouteRecovery `json:"off_route_recoveries"`
	OffIndexQueries       []string                     `json:"off_index_queries"`
	ControlReceipts       []serializedControlReceipt   `json:"control_receipts"`
}

func TestCheckExampleOneAndDeterministicOutput(t *testing.T) {
	want := result{
		CompletedQueries:       []string{"q1", "q2"},
		PartialQueries:         []string{"q3"},
		FailedQueries:          []string{},
		EmptySuccessfulScreens: []string{"q2"},
		MissingCompleteRoutes:  []string{},
		MissedControls:         []string{},
		IndexesAttempted:       []string{"arxiv", "crossref", "openalex"},
		IndexesWithEvidence:    []string{"crossref", "openalex"},
		ArtifactFamilies:       []string{"study-one"},
		RepeatedFamilies:       []string{"study-one"},
		ControlReceipts: []controlReceipt{
			{Query: "q1", Route: "names", Index: "crossref", Status: "ok", Accepted: []string{"known"}},
		},
	}
	var output, errorOutput bytes.Buffer
	if code := run(nil, strings.NewReader(exampleOne), &output, &errorOutput); code != 0 {
		t.Fatalf("run code = %d, stderr = %q", code, errorOutput.String())
	}
	var got result
	if err := json.Unmarshal(output.Bytes(), &got); err != nil {
		t.Fatalf("decode result: %v; output=%q", err, output.String())
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("result = %#v, want %#v", got, want)
	}
	if !strings.HasSuffix(output.String(), "\n") {
		t.Fatalf("output does not end with newline: %q", output.String())
	}
	if strings.Contains(output.String(), `"unknown_index_queries"`) {
		t.Fatalf("legacy output unexpectedly contains unknown_index_queries: %q", output.String())
	}
	if strings.Contains(output.String(), `"off_route_recoveries"`) {
		t.Fatalf("legacy output unexpectedly contains off_route_recoveries: %q", output.String())
	}
	if strings.Contains(output.String(), `"off_index_queries"`) {
		t.Fatalf("legacy output unexpectedly contains off_index_queries: %q", output.String())
	}
	if strings.Contains(output.String(), `"distinct_index_check"`) {
		t.Fatalf("legacy output unexpectedly contains distinct_index_check: %q", output.String())
	}
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(output.Bytes(), &fields); err != nil {
		t.Fatalf("decode result fields: %v", err)
	}
	present, receipts := readSerializedControlReceipts(t, fields)
	if !present {
		t.Fatal("control_receipts is missing for a query that claims a control")
	}
	wantReceipts := []serializedControlReceipt{{
		Query: "q1", Route: "names", Index: "crossref", Status: "ok", Accepted: []string{"known"},
	}}
	if !reflect.DeepEqual(receipts, wantReceipts) {
		t.Fatalf("control_receipts = %#v, want %#v", receipts, wantReceipts)
	}
}

func TestCheckUnknownIndexIsAttemptedButNotEvidence(t *testing.T) {
	input := `{"routes":["names","counter"],"controls":["found","missed"]}
{"id":"q9","route":"names","index":"unknown","status":"ok","inspected":0}
{"id":"q2","route":"names","index":"unknown","status":"partial","inspected":1,"families":["shared"],"recovered":["found"]}
{"id":"q3","route":"counter","index":"crossref","status":"ok","inspected":1,"families":["shared"]}
{"id":"q7","route":"counter","index":"unknown","status":"failed","inspected":0}`
	var output, errorOutput bytes.Buffer
	if code := run(nil, strings.NewReader(input), &output, &errorOutput); code != 0 {
		t.Fatalf("run code = %d, stderr = %q", code, errorOutput.String())
	}
	var got result
	if err := json.Unmarshal(output.Bytes(), &got); err != nil {
		t.Fatalf("decode result: %v; output=%q", err, output.String())
	}
	want := result{
		CompletedQueries:       []string{"q3", "q9"},
		PartialQueries:         []string{"q2"},
		FailedQueries:          []string{"q7"},
		EmptySuccessfulScreens: []string{"q9"},
		MissingCompleteRoutes:  []string{},
		MissedControls:         []string{"missed"},
		IndexesAttempted:       []string{"crossref", "unknown"},
		IndexesWithEvidence:    []string{"crossref"},
		UnknownIndexQueries:    []string{"q2", "q7", "q9"},
		ArtifactFamilies:       []string{"shared"},
		RepeatedFamilies:       []string{"shared"},
		ControlReceipts: []controlReceipt{
			{Query: "q2", Route: "names", Index: "unknown", Status: "partial", Accepted: []string{"found"}},
		},
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("result = %#v, want %#v", got, want)
	}
	if !strings.Contains(output.String(), `"unknown_index_queries":["q2","q7","q9"]`) {
		t.Fatalf("unknown index query IDs are missing or unsorted: %q", output.String())
	}
}

func TestCheckExampleTwoLeavesRoutesAndControlsOpen(t *testing.T) {
	out, err := check([]byte(exampleTwo))
	if err != nil {
		t.Fatal(err)
	}
	want := result{
		CompletedQueries:       []string{},
		PartialQueries:         []string{"q10"},
		FailedQueries:          []string{"q11"},
		EmptySuccessfulScreens: []string{},
		MissingCompleteRoutes:  []string{"counter", "names"},
		MissedControls:         []string{"known", "seed"},
		IndexesAttempted:       []string{"arxiv", "crossref"},
		IndexesWithEvidence:    []string{"crossref"},
		ArtifactFamilies:       []string{"candidate"},
		RepeatedFamilies:       []string{},
	}
	if !reflect.DeepEqual(out, want) {
		t.Fatalf("result = %#v, want %#v", out, want)
	}
	_, fields := runSerializedCoverage(t, exampleTwo)
	if present, _ := readSerializedControlReceipts(t, fields); present {
		t.Fatal("control_receipts is present when no query claims a control")
	}
}

func TestRunScopesRecoveriesAndSerializesOffRouteEvidence(t *testing.T) {
	const input = `{"routes":["catalog","manuals"],"controls":["catalog-only","archive-only","manual-only","global","unrecovered"],"control_routes":{"catalog-only":"catalog","archive-only":"catalog","manual-only":"manuals"}}
{"id":"q-z","route":"manuals","index":"manuals","status":"partial","inspected":2,"families":["manual-lineage","shared"],"recovered":["catalog-only","global","archive-only"]}
{"id":"q-b","route":"catalog","index":"catalog","status":"ok","inspected":2,"families":["catalog-lineage","shared"],"recovered":["manual-only"]}
{"id":"q-a","route":"manuals","index":"manuals","status":"partial","inspected":1,"families":["manual-tail"],"recovered":["manual-only"]}`
	var output, errorOutput bytes.Buffer
	if code := run(nil, strings.NewReader(input), &output, &errorOutput); code != 0 {
		t.Fatalf("run code = %d, stderr = %q", code, errorOutput.String())
	}
	var got serializedControlCoverage
	if err := json.Unmarshal(output.Bytes(), &got); err != nil {
		t.Fatalf("decode result: %v; output=%q", err, output.String())
	}
	want := serializedControlCoverage{
		MissingCompleteRoutes: []string{"manuals"},
		MissedControls:        []string{"archive-only", "catalog-only", "unrecovered"},
		ArtifactFamilies:      []string{"catalog-lineage", "manual-lineage", "manual-tail", "shared"},
		RepeatedFamilies:      []string{"shared"},
		OffRouteRecoveries: []serializedOffRouteRecovery{
			{Query: "q-b", Control: "manual-only"},
			{Query: "q-z", Control: "archive-only"},
			{Query: "q-z", Control: "catalog-only"},
		},
		ControlReceipts: []serializedControlReceipt{
			{Query: "q-a", Route: "manuals", Index: "manuals", Status: "partial", Accepted: []string{"manual-only"}},
			{Query: "q-b", Route: "catalog", Index: "catalog", Status: "ok", Rejected: []string{"manual-only"}},
			{Query: "q-z", Route: "manuals", Index: "manuals", Status: "partial", Accepted: []string{"global"}, Rejected: []string{"archive-only", "catalog-only"}},
		},
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("serialized result = %#v, want %#v; output=%q", got, want, output.String())
	}
}

func TestCheckKeepsUnrunScreenOpenAcrossManualRetry(t *testing.T) {
	const plan = `{"routes":["catalog-current","catalog-archived","service-manuals"]}
{"id":"q-current-empty","route":"catalog-current","index":"catalog","status":"ok","inspected":0}
{"id":"q-manual-interrupted","route":"service-manuals","index":"manuals","status":"partial","inspected":1,"families":["manual-lineage"]}
{"id":"q-manual-retry","route":"service-manuals","index":"manuals","status":"ok","inspected":4,"families":["manual-lineage"]}`

	out, err := check([]byte(plan))
	if err != nil {
		t.Fatal(err)
	}
	want := result{
		CompletedQueries:       []string{"q-current-empty", "q-manual-retry"},
		PartialQueries:         []string{"q-manual-interrupted"},
		FailedQueries:          []string{},
		EmptySuccessfulScreens: []string{"q-current-empty"},
		MissingCompleteRoutes:  []string{"catalog-archived"},
		MissedControls:         []string{},
		IndexesAttempted:       []string{"catalog", "manuals"},
		IndexesWithEvidence:    []string{"manuals"},
		ArtifactFamilies:       []string{"manual-lineage"},
		RepeatedFamilies:       []string{"manual-lineage"},
	}
	if !reflect.DeepEqual(out, want) {
		t.Fatalf("result = %#v, want %#v", out, want)
	}

	completed := plan + "\n" + `{"id":"q-archive-empty","route":"catalog-archived","index":"catalog","status":"ok","inspected":0}`
	out, err = check([]byte(completed))
	if err != nil {
		t.Fatal(err)
	}
	if len(out.MissingCompleteRoutes) != 0 {
		t.Fatalf("completed archived screen should close the remaining route: %+v", out.MissingCompleteRoutes)
	}
	if !reflect.DeepEqual(out.PartialQueries, []string{"q-manual-interrupted"}) {
		t.Fatalf("completed retry should not erase the interrupted partial evidence: %+v", out.PartialQueries)
	}
	if !reflect.DeepEqual(out.ArtifactFamilies, []string{"manual-lineage"}) {
		t.Fatalf("retry should keep one unique artifact family: %+v", out.ArtifactFamilies)
	}
}

func TestCheckRejectsMalformedAndImpossibleData(t *testing.T) {
	const goodHeader = `{"routes":["names"],"controls":["known"]}`
	const goodQuery = `{"id":"q1","route":"names","index":"crossref","status":"ok","inspected":1}`
	addField := func(record, field string) string {
		return strings.TrimSuffix(record, "}") + "," + field + "}"
	}
	tests := []struct {
		name  string
		input []byte
	}{
		{name: "header case mismatch", input: []byte(`{"Routes":["names"]}`)},
		{name: "header duplicate field", input: []byte(`{"routes":["names"],"routes":["names"]}`)},
		{name: "null control routes", input: []byte(`{"routes":["names"],"controls":["known"],"control_routes":null}`)},
		{name: "control routes wrong type", input: []byte(`{"routes":["names"],"controls":["known"],"control_routes":[]}`)},
		{name: "control routes wrong scalar type", input: []byte(`{"routes":["names"],"controls":["known"],"control_routes":"known"}`)},
		{name: "duplicate control route key", input: []byte(`{"routes":["names","counter"],"controls":["known"],"control_routes":{"known":"names","known":"counter"}}`)},
		{name: "escaped duplicate control route key", input: []byte(`{"routes":["names","counter"],"controls":["known"],"control_routes":{"known":"names","\u006bnown":"counter"}}`)},
		{name: "invalid control route key", input: []byte(`{"routes":["names"],"controls":["known"],"control_routes":{"bad key":"names"}}`)},
		{name: "undeclared control route key", input: []byte(`{"routes":["names"],"controls":["known"],"control_routes":{"other":"names"}}`)},
		{name: "undeclared control route value", input: []byte(`{"routes":["names"],"controls":["known"],"control_routes":{"known":"other"}}`)},
		{name: "null control route value", input: []byte(`{"routes":["names"],"controls":["known"],"control_routes":{"known":null}}`)},
		{name: "control route value wrong type", input: []byte(`{"routes":["names"],"controls":["known"],"control_routes":{"known":["names"]}}`)},
		{name: "null controls", input: []byte(`{"routes":["names"],"controls":null}`)},
		{name: "missing route header", input: []byte(`{"controls":[]}`)},
		{name: "empty routes", input: []byte(`{"routes":[]}`)},
		{name: "duplicate declared route", input: []byte(`{"routes":["names","names"]}`)},
		{name: "duplicate query field", input: []byte(goodHeader + "\n" + strings.Replace(goodQuery, `"id":"q1"`, `"id":"q1","id":"q2"`, 1))},
		{name: "missing index", input: []byte(goodHeader + "\n" + `{"id":"q1","route":"names","status":"ok","inspected":1}`)},
		{name: "extra row field", input: []byte(goodHeader + "\n" + addField(goodQuery, `"extra":true`))},
		{name: "null count", input: []byte(goodHeader + "\n" + strings.Replace(goodQuery, `"inspected":1`, `"inspected":null`, 1))},
		{name: "fractional count", input: []byte(goodHeader + "\n" + strings.Replace(goodQuery, `"inspected":1`, `"inspected":1.5`, 1))},
		{name: "negative count", input: []byte(goodHeader + "\n" + strings.Replace(goodQuery, `"inspected":1`, `"inspected":-1`, 1))},
		{name: "excessive count", input: []byte(goodHeader + "\n" + strings.Replace(goodQuery, `"inspected":1`, `"inspected":1000001`, 1))},
		{name: "unknown route", input: []byte(goodHeader + "\n" + strings.Replace(goodQuery, `"route":"names"`, `"route":"other"`, 1))},
		{name: "unknown control", input: []byte(goodHeader + "\n" + addField(goodQuery, `"recovered":["other"]`))},
		{name: "null families", input: []byte(goodHeader + "\n" + addField(goodQuery, `"families":null`))},
		{name: "duplicate family", input: []byte(goodHeader + "\n" + addField(goodQuery, `"families":["study","study"]`))},
		{name: "family count exceeds inspected", input: []byte(goodHeader + "\n" + addField(goodQuery, `"families":["one","two"]`))},
		{name: "control without family mapping", input: []byte(goodHeader + "\n" + addField(goodQuery, `"recovered":["known"]`))},
		{name: "control without inspected record", input: []byte(goodHeader + "\n" + addField(strings.Replace(goodQuery, `"inspected":1`, `"inspected":0`, 1), `"recovered":["known"]`))},
		{name: "failed query with observations", input: []byte(goodHeader + "\n" + strings.Replace(goodQuery, `"status":"ok"`, `"status":"failed"`, 1))},
		{name: "uppercase status", input: []byte(goodHeader + "\n" + strings.Replace(goodQuery, `"status":"ok"`, `"status":"OK"`, 1))},
		{name: "trailing object", input: []byte(goodHeader + "\n" + goodQuery + " {}")},
		{name: "duplicate query ID", input: []byte(goodHeader + "\n" + goodQuery + "\n" + goodQuery)},
		{name: "blank line", input: []byte(goodHeader + "\n\n" + goodQuery)},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			if _, err := check(test.input); err == nil {
				t.Fatal("check unexpectedly accepted invalid input")
			}
		})
	}
}

func TestCheckRejectsInvalidRouteIndexes(t *testing.T) {
	tests := []struct {
		name  string
		input string
	}{
		{name: "null route indexes", input: `{"routes":["Archive"],"route_indexes":null}`},
		{name: "route indexes array", input: `{"routes":["Archive"],"route_indexes":[]}`},
		{name: "route indexes string", input: `{"routes":["Archive"],"route_indexes":"Holdings"}`},
		{name: "route indexes number", input: `{"routes":["Archive"],"route_indexes":7}`},
		{name: "duplicate route index key", input: `{"routes":["Archive"],"route_indexes":{"Archive":"holdings","Archive":"trade"}}`},
		{name: "escaped duplicate route index key", input: `{"routes":["Archive"],"route_indexes":{"Archive":"holdings","\u0041rchive":"trade"}}`},
		{name: "invalid route index key", input: `{"routes":["Archive"],"route_indexes":{"bad key":"holdings"}}`},
		{name: "undeclared route index key", input: `{"routes":["Archive"],"route_indexes":{"other":"holdings"}}`},
		{name: "case mismatched route index key", input: `{"routes":["Archive"],"route_indexes":{"archive":"holdings"}}`},
		{name: "null expected index", input: `{"routes":["Archive"],"route_indexes":{"Archive":null}}`},
		{name: "array expected index", input: `{"routes":["Archive"],"route_indexes":{"Archive":["holdings"]}}`},
		{name: "object expected index", input: `{"routes":["Archive"],"route_indexes":{"Archive":{"name":"holdings"}}}`},
		{name: "boolean expected index", input: `{"routes":["Archive"],"route_indexes":{"Archive":true}}`},
		{name: "empty expected index", input: `{"routes":["Archive"],"route_indexes":{"Archive":""}}`},
		{name: "invalid expected index ID", input: `{"routes":["Archive"],"route_indexes":{"Archive":"bad index"}}`},
		{name: "unknown cannot be expected index", input: `{"routes":["Archive"],"route_indexes":{"Archive":"unknown"}}`},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			if _, err := check([]byte(test.input)); err == nil {
				t.Fatal("check unexpectedly accepted invalid route_indexes")
			}
		})
	}
}

func TestCheckPinsRoutesAndScopedControlsToExactIndex(t *testing.T) {
	const input = `{"routes":["Archive","shops","manuals"],"controls":["manual","model","global","shop-only","archive-only"],"control_routes":{"manual":"Archive","shop-only":"shops","archive-only":"Archive"},"route_indexes":{"Archive":"Holdings"}}
{"id":"q-a1","route":"Archive","index":"holdings","status":"ok","inspected":1,"families":["guide"],"recovered":["manual","model","shop-only"]}
{"id":"q-a2","route":"Archive","index":"unknown","status":"partial","inspected":1,"families":["guide"],"recovered":["manual","global"]}
{"id":"q-a3","route":"Archive","index":"trade","status":"failed","inspected":0}
{"id":"q-a4","route":"Archive","index":"Holdings","status":"partial","inspected":1,"families":["guide"],"recovered":["manual","archive-only"]}
{"id":"q-a5","route":"Archive","index":"Holdings","status":"ok","inspected":0}
{"id":"q-s1","route":"shops","index":"Holdings","status":"ok","inspected":1,"families":["shop"],"recovered":["manual"]}`
	out, err := check([]byte(input))
	if err != nil {
		t.Fatal(err)
	}
	want := result{
		CompletedQueries:       []string{"q-a1", "q-a5", "q-s1"},
		PartialQueries:         []string{"q-a2", "q-a4"},
		FailedQueries:          []string{"q-a3"},
		EmptySuccessfulScreens: []string{"q-a5"},
		MissingCompleteRoutes:  []string{"manuals"},
		MissedControls:         []string{"shop-only"},
		IndexesAttempted:       []string{"Holdings", "holdings", "trade", "unknown"},
		IndexesWithEvidence:    []string{"Holdings", "holdings"},
		UnknownIndexQueries:    []string{"q-a2"},
		ArtifactFamilies:       []string{"guide", "shop"},
		RepeatedFamilies:       []string{"guide"},
		OffRouteRecoveries: []offRouteRecovery{
			{Query: "q-a1", Control: "shop-only"},
			{Query: "q-s1", Control: "manual"},
		},
		OffIndexQueries: []string{"q-a1", "q-a2", "q-a3"},
		ControlReceipts: []controlReceipt{
			{Query: "q-a1", Route: "Archive", Index: "holdings", Status: "ok", Accepted: []string{"model"}, Rejected: []string{"manual", "shop-only"}},
			{Query: "q-a2", Route: "Archive", Index: "unknown", Status: "partial", Accepted: []string{"global"}, Rejected: []string{"manual"}},
			{Query: "q-a4", Route: "Archive", Index: "Holdings", Status: "partial", Accepted: []string{"archive-only", "manual"}},
			{Query: "q-s1", Route: "shops", Index: "Holdings", Status: "ok", Rejected: []string{"manual"}},
		},
	}
	if !reflect.DeepEqual(out, want) {
		t.Fatalf("result = %#v, want %#v", out, want)
	}
}

func TestCheckAcceptsEmptyAndCasedRouteIndexes(t *testing.T) {
	out, err := check([]byte(`{"routes":["Archive"],"route_indexes":{}}`))
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(out.MissingCompleteRoutes, []string{"Archive"}) {
		t.Fatalf("missing complete routes = %#v, want [Archive]", out.MissingCompleteRoutes)
	}
	if len(out.OffIndexQueries) != 0 {
		t.Fatalf("empty route_indexes produced off-index queries: %#v", out.OffIndexQueries)
	}

	out, err = check([]byte(`{"routes":["Archive"],"route_indexes":{"Archive":"Unknown"}}
{"id":"q1","route":"Archive","index":"Unknown","status":"ok","inspected":1}`))
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(out.CompletedQueries, []string{"q1"}) || len(out.UnknownIndexQueries) != 0 {
		t.Fatalf("cased index ID was normalized as unknown: %#v", out)
	}
}

func TestCheckRejectsInvalidUTF8AndOversizedInput(t *testing.T) {
	badUTF8 := []byte(`{"routes":["names"]}` + "\n" + `{"id":"q1","route":"names","index":"crossref","status":"ok","inspected":1}`)
	needle := []byte(`"id":"q1"`)
	badField := []byte{'"', 'i', 'd', '"', ':', '"', 'q', 0xff, '"'}
	badUTF8 = bytes.Replace(badUTF8, needle, badField, 1)
	if _, err := check(badUTF8); err == nil || !strings.Contains(err.Error(), "UTF-8") {
		t.Fatalf("invalid UTF-8 error = %v", err)
	}
	if _, err := check(bytes.Repeat([]byte{' '}, maxInputBytes+1)); err == nil || !strings.Contains(err.Error(), "byte limit") {
		t.Fatalf("oversized input error = %v", err)
	}
}

func TestJSONLLineCountHandlesOptionalFinalNewline(t *testing.T) {
	tests := []struct {
		input string
		want  int
	}{
		{input: "header", want: 1},
		{input: "header\n", want: 1},
		{input: "header\nquery", want: 2},
		{input: "header\nquery\n", want: 2},
		{input: "\n", want: 1},
	}
	for _, test := range tests {
		if got := jsonlLineCount([]byte(test.input)); got != test.want {
			t.Errorf("jsonlLineCount(%q) = %d, want %d", test.input, got, test.want)
		}
	}
}

func TestCheckRejectsExcessiveLinesBeforeSplitAllocation(t *testing.T) {
	data := bytes.Repeat([]byte{'\n'}, maxInputBytes)
	runtime.GC()
	var before, after runtime.MemStats
	runtime.ReadMemStats(&before)
	_, err := check(data)
	runtime.ReadMemStats(&after)
	if err == nil || !strings.Contains(err.Error(), "query limit") {
		t.Fatalf("excessive line error = %v", err)
	}
	if allocated := after.TotalAlloc - before.TotalAlloc; allocated > 2<<20 {
		t.Fatalf("line limit allocated %d bytes before rejection", allocated)
	}
}

func TestRunDoesNotWritePartialOutputOnInvalidInput(t *testing.T) {
	input := `{"routes":["names"]}` + "\n" + `{"id":"q1","route":"unknown","index":"crossref","status":"ok","inspected":0}`
	var output, errorOutput bytes.Buffer
	if code := run(nil, strings.NewReader(input), &output, &errorOutput); code == 0 {
		t.Fatal("run unexpectedly succeeded")
	}
	if output.Len() != 0 {
		t.Fatalf("run wrote partial output %q", output.String())
	}
	if errorOutput.Len() == 0 {
		t.Fatal("run did not explain the input error")
	}
}

func TestRunRejectsArgumentsBeforeReadingInput(t *testing.T) {
	input := strings.NewReader(exampleOne)
	var output, errorOutput bytes.Buffer
	if code := run([]string{"--file", "search.jsonl"}, input, &output, &errorOutput); code != 2 {
		t.Fatalf("run code = %d, want 2", code)
	}
	if input.Len() != len(exampleOne) {
		t.Fatal("run read stdin before rejecting arguments")
	}
	if output.Len() != 0 || errorOutput.Len() == 0 {
		t.Fatalf("output=%q stderr=%q", output.String(), errorOutput.String())
	}
}

func TestDocumentedJSONLExamplesMatchCoverageSemantics(t *testing.T) {
	document, err := os.ReadFile("../../references/coverage.md")
	if err != nil {
		t.Fatal(err)
	}
	markdown := strings.ReplaceAll(string(document), "\r\n", "\n")

	workedSection := documentedSection(t, markdown, "## A worked example")
	worked := documentedPowerShellJSONL(t, workedSection)
	partial := documentedJSONLFence(t, documentedSection(t, markdown, "## Find a search that never ran"))
	archive := documentedJSONLFence(t, documentedSection(t, markdown, "## Check the right source"))
	refresh := documentedJSONLFence(t, documentedSection(t, markdown, "## Refresh a search"))
	jointControls := documentedJSONLFence(t, documentedSection(t, markdown, "### Require controls on the assigned databases"))

	tests := []struct {
		name  string
		input string
		want  result
	}{
		{
			name:  "worked example",
			input: worked,
			want: result{
				CompletedQueries:       []string{"q1", "q2", "q5"},
				PartialQueries:         []string{"q3"},
				FailedQueries:          []string{"q4"},
				EmptySuccessfulScreens: []string{"q5"},
				MissingCompleteRoutes:  []string{"practice"},
				MissedControls:         []string{"other"},
				IndexesAttempted:       []string{"catalog", "standards", "vendor"},
				IndexesWithEvidence:    []string{"catalog", "standards"},
				ArtifactFamilies:       []string{"paper-a", "spec-b"},
				RepeatedFamilies:       []string{"paper-a"},
				ControlReceipts: []controlReceipt{
					{Query: "q1", Route: "topic", Index: "catalog", Status: "ok", Accepted: []string{"known"}},
				},
			},
		},
		{
			name:  "partial search and complete retry",
			input: partial,
			want: result{
				CompletedQueries:       []string{"p2", "r1"},
				PartialQueries:         []string{"p1"},
				FailedQueries:          []string{},
				EmptySuccessfulScreens: []string{"r1"},
				MissingCompleteRoutes:  []string{"archived"},
				MissedControls:         []string{},
				IndexesAttempted:       []string{"office", "repo"},
				IndexesWithEvidence:    []string{"office"},
				ArtifactFamilies:       []string{"f1"},
				RepeatedFamilies:       []string{"f1"},
			},
		},
		{
			name:  "archive mirror control scope",
			input: archive,
			want: result{
				CompletedQueries:       []string{"a1", "s1"},
				PartialQueries:         []string{},
				FailedQueries:          []string{},
				EmptySuccessfulScreens: []string{},
				MissingCompleteRoutes:  []string{"archive"},
				MissedControls:         []string{"manual"},
				IndexesAttempted:       []string{"trade"},
				IndexesWithEvidence:    []string{"trade"},
				ArtifactFamilies:       []string{"guide"},
				RepeatedFamilies:       []string{"guide"},
				OffRouteRecoveries: []offRouteRecovery{
					{Query: "s1", Control: "manual"},
				},
				OffIndexQueries: []string{"a1"},
				ControlReceipts: []controlReceipt{
					{Query: "a1", Route: "archive", Index: "trade", Status: "ok", Rejected: []string{"manual"}},
					{Query: "s1", Route: "shops", Index: "trade", Status: "ok", Accepted: []string{"model"}, Rejected: []string{"manual"}},
				},
			},
		},
		{
			name:  "refresh leaves failed route and scoped control open",
			input: refresh,
			want: result{
				CompletedQueries:       []string{"old"},
				PartialQueries:         []string{},
				FailedQueries:          []string{"new"},
				EmptySuccessfulScreens: []string{},
				MissingCompleteRoutes:  []string{"r2"},
				MissedControls:         []string{"known2"},
				IndexesAttempted:       []string{"catalog"},
				IndexesWithEvidence:    []string{"catalog"},
				ArtifactFamilies:       []string{"manual"},
				RepeatedFamilies:       []string{},
				OffRouteRecoveries: []offRouteRecovery{
					{Query: "old", Control: "known2"},
				},
				ControlReceipts: []controlReceipt{
					{Query: "old", Route: "r1", Index: "catalog", Status: "ok", Accepted: []string{"known1"}, Rejected: []string{"known2"}},
				},
			},
		},
		{
			name:  "controls must be found together on an assigned database",
			input: jointControls,
			want: result{
				CompletedQueries:       []string{"a1", "b1", "b2"},
				PartialQueries:         []string{},
				FailedQueries:          []string{},
				EmptySuccessfulScreens: []string{"a1", "b2"},
				MissingCompleteRoutes:  []string{},
				MissedControls:         []string{},
				IndexesAttempted:       []string{"x", "y"},
				IndexesWithEvidence:    []string{"x"},
				ArtifactFamilies:       []string{"manual"},
				RepeatedFamilies:       []string{},
				DistinctIndexCheck: &distinctIndexCheck{
					Satisfied:        false,
					Assignments:      map[string]string{"a": "x"},
					UnmatchedRoutes:  []string{"b"},
					ExpandableRoutes: []string{"a", "b"},
					ImprovingPins:    map[string]string{},
					WitnessQueries:   stringMapPointer(map[string]string{"a": "a1"}),
				},
				ControlReceipts: []controlReceipt{
					{Query: "b1", Route: "b", Index: "x", Status: "ok", Accepted: []string{"c"}},
				},
			},
		},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			got, err := check([]byte(test.input))
			if err != nil {
				t.Fatal(err)
			}
			if !reflect.DeepEqual(got, test.want) {
				t.Fatalf("result = %#v, want %#v", got, test.want)
			}
		})
	}
}

func documentedSection(t *testing.T, markdown, heading string) string {
	t.Helper()
	start := strings.Index(markdown, heading+"\n")
	if start < 0 {
		t.Fatalf("coverage.md is missing section %q", heading)
	}
	section := markdown[start+len(heading)+1:]
	if end := strings.Index(section, "\n## "); end >= 0 {
		section = section[:end]
	}
	return section
}

func documentedPowerShellJSONL(t *testing.T, section string) string {
	t.Helper()
	const opening = "```powershell\n@'\n"
	const closing = "\n'@ | go run ./tools/coverage/main.go\n```"
	start := strings.Index(section, opening)
	if start < 0 {
		t.Fatal("worked example is missing its fenced PowerShell JSONL here-string")
	}
	start += len(opening)
	end := strings.Index(section[start:], closing)
	if end < 0 {
		t.Fatal("worked example is missing the expected go run coverage pipeline and closing fence")
	}
	return section[start : start+end]
}

func documentedJSONLFence(t *testing.T, section string) string {
	t.Helper()
	const opening = "```jsonl\n"
	start := strings.Index(section, opening)
	if start < 0 {
		t.Fatal("section is missing its JSONL example")
	}
	start += len(opening)
	end := strings.Index(section[start:], "\n```")
	if end < 0 {
		t.Fatal("section has an unterminated JSONL fence")
	}
	return section[start : start+end]
}

type serializedDistinctIndexCheck struct {
	Satisfied       bool              `json:"satisfied"`
	Assignments     map[string]string `json:"assignments"`
	UnmatchedRoutes []string          `json:"unmatched_routes"`
	WitnessQueries  map[string]string `json:"witness_queries"`
}

func runSerializedCoverage(t *testing.T, input string) (string, map[string]json.RawMessage) {
	t.Helper()
	var output, errorOutput bytes.Buffer
	if code := run(nil, strings.NewReader(input), &output, &errorOutput); code != 0 {
		t.Fatalf("run code = %d, stderr = %q", code, errorOutput.String())
	}
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(output.Bytes(), &fields); err != nil {
		t.Fatalf("decode result: %v; output=%q", err, output.String())
	}
	return output.String(), fields
}

func readSerializedDistinctIndexCheck(t *testing.T, fields map[string]json.RawMessage) serializedDistinctIndexCheck {
	t.Helper()
	raw, exists := fields["distinct_index_check"]
	if !exists {
		t.Fatal("result is missing distinct_index_check")
	}
	var got serializedDistinctIndexCheck
	if err := json.Unmarshal(raw, &got); err != nil {
		t.Fatalf("decode distinct_index_check: %v; value=%s", err, raw)
	}
	if got.Assignments == nil {
		t.Fatalf("distinct_index_check.assignments must serialize as an object, got %s", raw)
	}
	if got.UnmatchedRoutes == nil {
		t.Fatalf("distinct_index_check.unmatched_routes must serialize as an array, got %s", raw)
	}
	return got
}

func readSerializedExpandableRoutes(t *testing.T, fields map[string]json.RawMessage) (bool, []string) {
	t.Helper()
	raw, exists := fields["distinct_index_check"]
	if !exists {
		t.Fatal("result is missing distinct_index_check")
	}
	var check map[string]json.RawMessage
	if err := json.Unmarshal(raw, &check); err != nil {
		t.Fatalf("decode distinct_index_check fields: %v; value=%s", err, raw)
	}
	rawRoutes, exists := check["expandable_routes"]
	if !exists {
		return false, nil
	}
	var routes []string
	if err := json.Unmarshal(rawRoutes, &routes); err != nil {
		t.Fatalf("decode distinct_index_check.expandable_routes: %v; value=%s", err, rawRoutes)
	}
	if routes == nil {
		t.Fatalf("distinct_index_check.expandable_routes must serialize as an array, got %s", rawRoutes)
	}
	return true, routes
}

func TestCheckDistinctRoutesValidation(t *testing.T) {
	tests := []struct {
		name  string
		value string
	}{
		{name: "null", value: `null`},
		{name: "string", value: `"a,b"`},
		{name: "object", value: `{"first":"a","second":"b"}`},
		{name: "non-string member", value: `["a",1]`},
		{name: "empty", value: `[]`},
		{name: "one route", value: `["a"]`},
		{name: "unknown route", value: `["a","missing"]`},
		{name: "repeated route", value: `["a","a"]`},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			input := `{"routes":["a","b"],"distinct_routes":` + test.value + `}`
			if _, err := check([]byte(input)); err == nil {
				t.Fatalf("check unexpectedly accepted distinct_routes %s", test.value)
			}
		})
	}

	routes := make([]string, 256)
	for index := range routes {
		routes[index] = "route-" + strconv.Itoa(index)
	}
	validHeader, err := json.Marshal(struct {
		Routes         []string `json:"routes"`
		DistinctRoutes []string `json:"distinct_routes"`
	}{Routes: routes, DistinctRoutes: routes})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := check(validHeader); err != nil {
		t.Fatalf("check rejected 256 unique declared distinct routes: %v", err)
	}

	tooMany := append(append([]string(nil), routes...), routes[0])
	invalidHeader, err := json.Marshal(struct {
		Routes         []string `json:"routes"`
		DistinctRoutes []string `json:"distinct_routes"`
	}{Routes: routes, DistinctRoutes: tooMany})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := check(invalidHeader); err == nil {
		t.Fatal("check unexpectedly accepted 257 distinct_routes entries")
	}
}

func TestCheckDistinctIndexAssignmentsNeedSeparateIndexes(t *testing.T) {
	input := `{"routes":["proxy-one","proxy-two"],"distinct_routes":["proxy-two","proxy-one"]}
{"id":"q1","route":"proxy-one","index":"idx-x","status":"ok","inspected":1}
{"id":"q2","route":"proxy-two","index":"idx-x","status":"ok","inspected":1}`
	_, fields := runSerializedCoverage(t, input)
	got := readSerializedDistinctIndexCheck(t, fields)
	if got.Satisfied {
		t.Fatal("two routes seen only through the same index unexpectedly satisfied distinct coverage")
	}
	if !reflect.DeepEqual(got.Assignments, map[string]string{"proxy-one": "idx-x"}) {
		t.Fatalf("assignments = %#v, want one route assigned idx-x", got.Assignments)
	}
	if !reflect.DeepEqual(got.UnmatchedRoutes, []string{"proxy-two"}) {
		t.Fatalf("unmatched_routes = %#v, want [proxy-two]", got.UnmatchedRoutes)
	}
}

func TestCheckDistinctIndexAssignmentCanBeDeficientWithEnoughIndexes(t *testing.T) {
	input := `{"routes":["route-a","route-b","route-c"],"distinct_routes":["route-a","route-b","route-c"]}
{"id":"q-a-x","route":"route-a","index":"idx-x","status":"ok","inspected":1}
{"id":"q-b-x","route":"route-b","index":"idx-x","status":"ok","inspected":1}
{"id":"q-c-y","route":"route-c","index":"idx-y","status":"ok","inspected":1}
{"id":"q-c-z","route":"route-c","index":"idx-z","status":"ok","inspected":1}`
	_, fields := runSerializedCoverage(t, input)
	got := readSerializedDistinctIndexCheck(t, fields)
	if got.Satisfied {
		t.Fatal("three distinct indexes in the union unexpectedly covered two routes constrained to idx-x")
	}
	wantAssignments := map[string]string{"route-a": "idx-x", "route-c": "idx-y"}
	if !reflect.DeepEqual(got.Assignments, wantAssignments) {
		t.Fatalf("assignments = %#v, want %#v", got.Assignments, wantAssignments)
	}
	if !reflect.DeepEqual(got.UnmatchedRoutes, []string{"route-b"}) {
		t.Fatalf("unmatched_routes = %#v, want [route-b]", got.UnmatchedRoutes)
	}
}

func TestCheckDistinctIndexAssignmentIsNonGreedyAndStable(t *testing.T) {
	firstInput := `{"routes":["extra","route-b","route-a"],"distinct_routes":["route-b","route-a"]}
{"id":"q-extra","route":"extra","index":"idx-y","status":"ok","inspected":1}
{"id":"q-a-x","route":"route-a","index":"idx-x","status":"ok","inspected":0}
{"id":"q-b-x","route":"route-b","index":"idx-x","status":"ok","inspected":1}
{"id":"q-a-y","route":"route-a","index":"idx-y","status":"ok","inspected":1}`
	secondInput := `{"routes":["route-a","route-b","extra"],"distinct_routes":["route-a","route-b"]}
{"id":"q-a-y","route":"route-a","index":"idx-y","status":"ok","inspected":1}
{"id":"q-b-x","route":"route-b","index":"idx-x","status":"ok","inspected":1}
{"id":"q-a-x","route":"route-a","index":"idx-x","status":"ok","inspected":0}
{"id":"q-extra","route":"extra","index":"idx-y","status":"ok","inspected":1}`

	firstOutput, firstFields := runSerializedCoverage(t, firstInput)
	secondOutput, secondFields := runSerializedCoverage(t, secondInput)
	if firstOutput != secondOutput {
		t.Fatalf("reordered inputs changed summary output:\nfirst:  %s\nsecond: %s", firstOutput, secondOutput)
	}
	got := readSerializedDistinctIndexCheck(t, firstFields)
	if !got.Satisfied {
		t.Fatal("distinct coverage was not satisfied by the available indexes")
	}
	wantAssignments := map[string]string{"route-a": "idx-y", "route-b": "idx-x"}
	if !reflect.DeepEqual(got.Assignments, wantAssignments) {
		t.Fatalf("assignments = %#v, want non-greedy assignment %#v", got.Assignments, wantAssignments)
	}
	if len(got.UnmatchedRoutes) != 0 {
		t.Fatalf("unmatched_routes = %#v, want empty array", got.UnmatchedRoutes)
	}
	if _, assigned := got.Assignments["extra"]; assigned {
		t.Fatalf("route outside distinct_routes was assigned: %#v", got.Assignments)
	}
	if _, exists := secondFields["distinct_index_check"]; !exists {
		t.Fatal("reordered result is missing distinct_index_check")
	}
}

func TestCheckDistinctIndexEligibilityAndExistingCoverageStaySeparate(t *testing.T) {
	const input = `{"routes":["route-extra","route-unknown","route-failed","route-partial","route-wrong","route-pinned","route-empty","route-retry","route-b","route-a"],"distinct_routes":["route-unknown","route-wrong","route-failed","route-partial","route-pinned","route-empty","route-retry","route-b","route-a"],"controls":["known","missing"],"control_routes":{"known":"route-a"},"route_indexes":{"route-pinned":"idx-pinned","route-wrong":"idx-pinned"}}
{"id":"q-a-x","route":"route-a","index":"idx-x","status":"ok","inspected":1,"families":["paper-known"],"recovered":["known"]}
{"id":"q-a-y","route":"route-a","index":"idx-y","status":"ok","inspected":1}
{"id":"q-b-x","route":"route-b","index":"idx-x","status":"ok","inspected":1}
{"id":"q-retry-partial","route":"route-retry","index":"idx-retry-old","status":"partial","inspected":1}
{"id":"q-retry-ok","route":"route-retry","index":"idx-retry-good","status":"ok","inspected":1}
{"id":"q-empty","route":"route-empty","index":"idx-empty","status":"ok","inspected":0}
{"id":"q-pinned","route":"route-pinned","index":"idx-pinned","status":"ok","inspected":1}
{"id":"q-wrong-pin","route":"route-wrong","index":"idx-wrong","status":"ok","inspected":1}
{"id":"q-partial","route":"route-partial","index":"idx-partial","status":"partial","inspected":1}
{"id":"q-failed","route":"route-failed","index":"idx-failed","status":"failed","inspected":0}
{"id":"q-unknown","route":"route-unknown","index":"unknown","status":"ok","inspected":1}
{"id":"q-extra","route":"route-extra","index":"idx-extra","status":"ok","inspected":1}`
	output, fields := runSerializedCoverage(t, input)
	var got struct {
		MissingCompleteRoutes []string `json:"missing_complete_routes"`
		MissedControls        []string `json:"missed_controls"`
	}
	if err := json.Unmarshal([]byte(output), &got); err != nil {
		t.Fatalf("decode legacy coverage fields: %v", err)
	}
	if !reflect.DeepEqual(got.MissingCompleteRoutes, []string{"route-failed", "route-partial", "route-wrong"}) {
		t.Fatalf("missing_complete_routes = %#v", got.MissingCompleteRoutes)
	}
	if !reflect.DeepEqual(got.MissedControls, []string{"missing"}) {
		t.Fatalf("missed_controls = %#v", got.MissedControls)
	}

	distinct := readSerializedDistinctIndexCheck(t, fields)
	if distinct.Satisfied {
		t.Fatal("distinct coverage unexpectedly passed despite ineligible routes")
	}
	wantAssignments := map[string]string{
		"route-a":      "idx-y",
		"route-b":      "idx-x",
		"route-empty":  "idx-empty",
		"route-pinned": "idx-pinned",
		"route-retry":  "idx-retry-good",
	}
	if !reflect.DeepEqual(distinct.Assignments, wantAssignments) {
		t.Fatalf("assignments = %#v, want %#v", distinct.Assignments, wantAssignments)
	}
	if !reflect.DeepEqual(distinct.UnmatchedRoutes, []string{"route-failed", "route-partial", "route-unknown", "route-wrong"}) {
		t.Fatalf("unmatched_routes = %#v", distinct.UnmatchedRoutes)
	}
}

func TestCheckDistinctIndexCheckUsesEmptyCollections(t *testing.T) {
	input := `{"routes":["route-b","route-a"],"distinct_routes":["route-b","route-a"]}`
	_, fields := runSerializedCoverage(t, input)
	got := readSerializedDistinctIndexCheck(t, fields)
	if got.Satisfied {
		t.Fatal("distinct coverage unexpectedly passed without queries")
	}
	if len(got.Assignments) != 0 {
		t.Fatalf("assignments = %#v, want empty object", got.Assignments)
	}
	if !reflect.DeepEqual(got.UnmatchedRoutes, []string{"route-a", "route-b"}) {
		t.Fatalf("unmatched_routes = %#v, want sorted routes", got.UnmatchedRoutes)
	}
}

func TestCheckDistinctIndexExpandableRoutes(t *testing.T) {
	tests := []struct {
		name           string
		input          string
		unpinnedRoutes []string
		wantSatisfied  bool
		wantExpandable []string
	}{
		{
			name: "alternating path allows either route to expand",
			input: `{"routes":["d","p","b","a"],"distinct_routes":["d","p","b","a"],"route_indexes":{"p":"i"}}
{"id":"a-i","route":"a","index":"i","status":"ok","inspected":1}
{"id":"a-j","route":"a","index":"j","status":"ok","inspected":1}
{"id":"b-i","route":"b","index":"i","status":"ok","inspected":1}
{"id":"b-j","route":"b","index":"j","status":"ok","inspected":1}
{"id":"p-i","route":"p","index":"i","status":"ok","inspected":1}
{"id":"d-k","route":"d","index":"k","status":"ok","inspected":1}`,
			unpinnedRoutes: []string{"b", "a", "d"},
			wantExpandable: []string{"a", "b"},
		},
		{
			name: "several reassignments can help but moving an isolated route cannot",
			input: `{"routes":["a","b","c","d","e"],"distinct_routes":["a","b","c","d","e"],"route_indexes":{"d":"i"}}
{"id":"a-j","route":"a","index":"j","status":"ok","inspected":0}
{"id":"a-k","route":"a","index":"k","status":"ok","inspected":0}
{"id":"b-k","route":"b","index":"k","status":"ok","inspected":0}
{"id":"c-i","route":"c","index":"i","status":"ok","inspected":0}
{"id":"c-j","route":"c","index":"j","status":"ok","inspected":0}
{"id":"d-i","route":"d","index":"i","status":"ok","inspected":0}
{"id":"e-l","route":"e","index":"l","status":"ok","inspected":0}`,
			unpinnedRoutes: []string{"a", "b", "c", "e"},
			wantExpandable: []string{"a", "b", "c"},
		},
		{
			name: "all pinned routes cannot expand",
			input: `{"routes":["p","q"],"distinct_routes":["p","q"],"route_indexes":{"p":"i","q":"i"}}
{"id":"p-i","route":"p","index":"i","status":"ok","inspected":1}
{"id":"q-i","route":"q","index":"i","status":"ok","inspected":1}`,
		},
		{
			name: "unrun unpinned route can expand",
			input: `{"routes":["waiting","p"],"distinct_routes":["waiting","p"],"route_indexes":{"p":"i"}}
{"id":"p-i","route":"p","index":"i","status":"ok","inspected":1}`,
			unpinnedRoutes: []string{"waiting"},
			wantExpandable: []string{"waiting"},
		},
		{
			name: "successful coverage omits expansion routes",
			input: `{"routes":["a","b"],"distinct_routes":["a","b"]}
{"id":"a-i","route":"a","index":"i","status":"ok","inspected":1}
{"id":"b-j","route":"b","index":"j","status":"ok","inspected":1}`,
			unpinnedRoutes: []string{"a", "b"},
			wantSatisfied:  true,
		},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			_, fields := runSerializedCoverage(t, test.input)
			base := readSerializedDistinctIndexCheck(t, fields)
			if base.Satisfied != test.wantSatisfied {
				t.Fatalf("satisfied = %t, want %t", base.Satisfied, test.wantSatisfied)
			}

			var measured []string
			for index, route := range test.unpinnedRoutes {
				probeQuery, err := json.Marshal(struct {
					ID        string `json:"id"`
					Route     string `json:"route"`
					Index     string `json:"index"`
					Status    string `json:"status"`
					Inspected int    `json:"inspected"`
				}{
					ID:        "expansion-probe-" + strconv.Itoa(index),
					Route:     route,
					Index:     "expansion-index-" + strconv.Itoa(index),
					Status:    "ok",
					Inspected: 1,
				})
				if err != nil {
					t.Fatal(err)
				}
				_, probeFields := runSerializedCoverage(t, test.input+"\n"+string(probeQuery))
				probe := readSerializedDistinctIndexCheck(t, probeFields)
				increase := len(probe.Assignments) - len(base.Assignments)
				if increase == 1 {
					measured = append(measured, route)
				} else if increase != 0 {
					t.Fatalf("adding one verified index for %q changed maximum matching size by %d", route, increase)
				}
			}
			sort.Strings(measured)
			if !reflect.DeepEqual(measured, test.wantExpandable) {
				t.Fatalf("fresh-index matching probes found expandable routes %#v, want %#v", measured, test.wantExpandable)
			}

			present, got := readSerializedExpandableRoutes(t, fields)
			wantPresent := !base.Satisfied && len(measured) > 0
			if present != wantPresent {
				t.Fatalf("expandable_routes present = %t, want %t", present, wantPresent)
			}
			if wantPresent && !reflect.DeepEqual(got, measured) {
				t.Fatalf("expandable_routes = %#v, want measured routes %#v", got, measured)
			}
		})
	}
}

type serializedControlReceipt struct {
	Query    string   `json:"query"`
	Route    string   `json:"route"`
	Index    string   `json:"index"`
	Status   string   `json:"status"`
	Accepted []string `json:"accepted"`
	Rejected []string `json:"rejected"`
}

func readSerializedControlReceipts(t *testing.T, fields map[string]json.RawMessage) (bool, []serializedControlReceipt) {
	t.Helper()
	raw, exists := fields["control_receipts"]
	if !exists {
		return false, nil
	}
	var receipts []serializedControlReceipt
	if err := json.Unmarshal(raw, &receipts); err != nil {
		t.Fatalf("decode control_receipts: %v; value=%s", err, raw)
	}
	if receipts == nil {
		t.Fatalf("control_receipts must serialize as an array, got %s", raw)
	}
	return true, receipts
}

func TestCheckControlReceiptsAreScopedSortedAndDeterministic(t *testing.T) {
	const header = `{"routes":["route-b","route-a"],"controls":["a-control","b-control","unscoped"],"control_routes":{"a-control":"route-a","b-control":"route-b"},"route_indexes":{"route-a":"idx-a"}}`
	const qPartial = `{"id":"q-z-partial","route":"route-a","index":"idx-a","status":"partial","inspected":1,"families":["partial-family"],"recovered":["unscoped","a-control"]}`
	const qOtherRoute = `{"id":"q-m-valid-b","route":"route-b","index":"idx-b","status":"ok","inspected":1,"families":["b-family"],"recovered":["b-control"]}`
	const qWrongPin = `{"id":"q-a-wrong","route":"route-a","index":"idx-wrong","status":"ok","inspected":1,"families":["wrong-family"],"recovered":["unscoped","b-control","a-control"]}`
	const qNoClaim = `{"id":"q-nothing","route":"route-b","index":"idx-b","status":"ok","inspected":1,"families":["no-claim-family"]}`
	firstInput := strings.Join([]string{header, qPartial, qOtherRoute, qWrongPin, qNoClaim}, "\n")
	secondInput := strings.Join([]string{header, qNoClaim, qWrongPin, qPartial, qOtherRoute}, "\n")

	firstOutput, firstFields := runSerializedCoverage(t, firstInput)
	secondOutput, _ := runSerializedCoverage(t, secondInput)
	if firstOutput != secondOutput {
		t.Fatalf("shuffled queries changed summary output:\nfirst:  %s\nsecond: %s", firstOutput, secondOutput)
	}
	present, got := readSerializedControlReceipts(t, firstFields)
	if !present {
		t.Fatal("control_receipts is missing for queries that claim controls")
	}
	want := []serializedControlReceipt{
		{Query: "q-a-wrong", Route: "route-a", Index: "idx-wrong", Status: "ok", Accepted: []string{"unscoped"}, Rejected: []string{"a-control", "b-control"}},
		{Query: "q-m-valid-b", Route: "route-b", Index: "idx-b", Status: "ok", Accepted: []string{"b-control"}},
		{Query: "q-z-partial", Route: "route-a", Index: "idx-a", Status: "partial", Accepted: []string{"a-control", "unscoped"}},
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("control_receipts = %#v, want sorted receipts %#v", got, want)
	}
	var summary struct {
		MissedControls     []string                     `json:"missed_controls"`
		OffRouteRecoveries []serializedOffRouteRecovery `json:"off_route_recoveries"`
		OffIndexQueries    []string                     `json:"off_index_queries"`
	}
	if err := json.Unmarshal([]byte(firstOutput), &summary); err != nil {
		t.Fatalf("decode existing recovery summary: %v", err)
	}
	if len(summary.MissedControls) != 0 {
		t.Fatalf("missed_controls = %#v, want valid later recoveries to count", summary.MissedControls)
	}
	if !reflect.DeepEqual(summary.OffRouteRecoveries, []serializedOffRouteRecovery{{Query: "q-a-wrong", Control: "b-control"}}) {
		t.Fatalf("off_route_recoveries = %#v, want the existing off-route rejection", summary.OffRouteRecoveries)
	}
	if !reflect.DeepEqual(summary.OffIndexQueries, []string{"q-a-wrong"}) {
		t.Fatalf("off_index_queries = %#v, want the wrong pinned-index query", summary.OffIndexQueries)
	}
}

func TestCheckDistinctIndexImprovingPins(t *testing.T) {
	type probe struct{ route, index string }
	tests := []struct {
		name          string
		input         string
		probes        []probe
		wantSatisfied bool
		wantPins      map[string]string
	}{
		{
			name: "missing pin has a free index",
			input: `{"routes":["pinned","other"],"distinct_routes":["pinned","other"],"route_indexes":{"pinned":"idx-pin"}}
{"id":"other-j","route":"other","index":"idx-j","status":"ok","inspected":1}`,
			probes:   []probe{{"pinned", "idx-pin"}},
			wantPins: map[string]string{"pinned": "idx-pin"},
		},
		{
			name: "contested pin can reroute through multiple assignments",
			input: `{"routes":["pinned","a","b"],"distinct_routes":["pinned","a","b"],"route_indexes":{"pinned":"idx-i"}}
{"id":"a-i","route":"a","index":"idx-i","status":"ok","inspected":1}
{"id":"a-j","route":"a","index":"idx-j","status":"ok","inspected":1}
{"id":"b-j","route":"b","index":"idx-j","status":"ok","inspected":1}
{"id":"b-k","route":"b","index":"idx-k","status":"ok","inspected":1}`,
			probes:   []probe{{"pinned", "idx-i"}},
			wantPins: map[string]string{"pinned": "idx-i"},
		},
		{
			name: "contested pin cannot increase the maximum",
			input: `{"routes":["pinned","other"],"distinct_routes":["pinned","other"],"route_indexes":{"pinned":"idx-i"}}
{"id":"other-i","route":"other","index":"idx-i","status":"ok","inspected":1}`,
			probes: []probe{{"pinned", "idx-i"}},
		},
		{
			name: "satisfied plan has no missing pinned edge",
			input: `{"routes":["pinned","other"],"distinct_routes":["pinned","other"],"route_indexes":{"pinned":"idx-i"}}
{"id":"pinned-i","route":"pinned","index":"idx-i","status":"ok","inspected":1}
{"id":"other-j","route":"other","index":"idx-j","status":"ok","inspected":1}`,
			wantSatisfied: true,
		},
		{
			name: "mixed pins report only the edge that raises maximum coverage",
			input: `{"routes":["pinned-free","pinned-busy","other"],"distinct_routes":["pinned-free","pinned-busy","other"],"route_indexes":{"pinned-free":"idx-i","pinned-busy":"idx-j"}}
{"id":"other-j","route":"other","index":"idx-j","status":"ok","inspected":1}`,
			probes:   []probe{{"pinned-free", "idx-i"}, {"pinned-busy", "idx-j"}},
			wantPins: map[string]string{"pinned-free": "idx-i"},
		},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			_, fields := runSerializedCoverage(t, test.input)
			base := readSerializedDistinctIndexCheck(t, fields)
			if base.Satisfied != test.wantSatisfied {
				t.Fatalf("satisfied = %t, want %t", base.Satisfied, test.wantSatisfied)
			}
			present, gotPins := readSerializedImprovingPins(t, fields)
			if present != (len(test.wantPins) > 0) {
				t.Fatalf("improving_pins present = %t, want %t", present, len(test.wantPins) > 0)
			}
			if !reflect.DeepEqual(gotPins, test.wantPins) {
				t.Fatalf("improving_pins = %#v, want %#v", gotPins, test.wantPins)
			}

			for index, candidate := range test.probes {
				probeQuery, err := json.Marshal(struct {
					ID        string `json:"id"`
					Route     string `json:"route"`
					Index     string `json:"index"`
					Status    string `json:"status"`
					Inspected int    `json:"inspected"`
				}{
					ID:        "pin-probe-" + strconv.Itoa(index),
					Route:     candidate.route,
					Index:     candidate.index,
					Status:    "ok",
					Inspected: 1,
				})
				if err != nil {
					t.Fatal(err)
				}
				_, probeFields := runSerializedCoverage(t, test.input+"\n"+string(probeQuery))
				withPin := readSerializedDistinctIndexCheck(t, probeFields)
				increase := len(withPin.Assignments) - len(base.Assignments)
				wantIncrease := 0
				if test.wantPins[candidate.route] == candidate.index {
					wantIncrease = 1
				}
				if increase != wantIncrease {
					t.Fatalf("completing missing pinned edge %q=%q changes maximum by %d, want %d", candidate.route, candidate.index, increase, wantIncrease)
				}
			}
		})
	}
}

func readSerializedImprovingPins(t *testing.T, fields map[string]json.RawMessage) (bool, map[string]string) {
	t.Helper()
	rawCheck, exists := fields["distinct_index_check"]
	if !exists {
		t.Fatal("result is missing distinct_index_check")
	}
	var checkFields map[string]json.RawMessage
	if err := json.Unmarshal(rawCheck, &checkFields); err != nil {
		t.Fatalf("decode distinct_index_check fields: %v; value=%s", err, rawCheck)
	}
	rawPins, exists := checkFields["improving_pins"]
	if !exists {
		return false, nil
	}
	var pins map[string]string
	if err := json.Unmarshal(rawPins, &pins); err != nil {
		t.Fatalf("decode distinct_index_check.improving_pins: %v; value=%s", err, rawPins)
	}
	if len(pins) == 0 {
		t.Fatalf("improving_pins must omit empty maps, got %s", rawPins)
	}
	return true, pins
}

func TestDocumentedDistinctRoutesExampleMatchesCoverageSemantics(t *testing.T) {
	document, err := os.ReadFile("../../references/coverage.md")
	if err != nil {
		t.Fatal(err)
	}
	markdown := strings.ReplaceAll(string(document), "\r\n", "\n")
	section := documentedSection(t, markdown, "## Require different databases")
	input := documentedJSONLFence(t, section)

	firstOutput, firstFields := runSerializedCoverage(t, input)
	var firstCoverage struct {
		MissingCompleteRoutes []string `json:"missing_complete_routes"`
		ArtifactFamilies      []string `json:"artifact_families"`
		RepeatedFamilies      []string `json:"repeated_families"`
	}
	if err := json.Unmarshal([]byte(firstOutput), &firstCoverage); err != nil {
		t.Fatalf("decode documented coverage fields: %v", err)
	}
	if len(firstCoverage.MissingCompleteRoutes) != 0 {
		t.Fatalf("missing_complete_routes = %#v, want empty", firstCoverage.MissingCompleteRoutes)
	}
	if !reflect.DeepEqual(firstCoverage.ArtifactFamilies, []string{"scan-17"}) {
		t.Fatalf("artifact_families = %#v, want one family", firstCoverage.ArtifactFamilies)
	}
	if !reflect.DeepEqual(firstCoverage.RepeatedFamilies, []string{"scan-17"}) {
		t.Fatalf("repeated_families = %#v, want [scan-17]", firstCoverage.RepeatedFamilies)
	}
	firstDistinct := readSerializedDistinctIndexCheck(t, firstFields)
	if firstDistinct.Satisfied {
		t.Fatal("documented same-index searches unexpectedly satisfied distinct coverage")
	}
	if !reflect.DeepEqual(firstDistinct.Assignments, map[string]string{"method": "heritage"}) {
		t.Fatalf("documented assignments = %#v, want method assigned heritage", firstDistinct.Assignments)
	}
	if !reflect.DeepEqual(firstDistinct.UnmatchedRoutes, []string{"object"}) {
		t.Fatalf("documented unmatched_routes = %#v, want [object]", firstDistinct.UnmatchedRoutes)
	}

	withAnotherMethodIndex := input + "\n" + `{"id":"d2","route":"method","index":"archive","status":"ok","inspected":1,"families":["scan-17"]}`
	secondOutput, secondFields := runSerializedCoverage(t, withAnotherMethodIndex)
	var secondCoverage struct {
		MissingCompleteRoutes []string `json:"missing_complete_routes"`
		ArtifactFamilies      []string `json:"artifact_families"`
		RepeatedFamilies      []string `json:"repeated_families"`
	}
	if err := json.Unmarshal([]byte(secondOutput), &secondCoverage); err != nil {
		t.Fatalf("decode coverage after adding an independent query: %v", err)
	}
	if len(secondCoverage.MissingCompleteRoutes) != 0 {
		t.Fatalf("missing_complete_routes after adding an independent query = %#v", secondCoverage.MissingCompleteRoutes)
	}
	if !reflect.DeepEqual(secondCoverage.ArtifactFamilies, firstCoverage.ArtifactFamilies) {
		t.Fatalf("artifact_families changed from %#v to %#v", firstCoverage.ArtifactFamilies, secondCoverage.ArtifactFamilies)
	}
	if !reflect.DeepEqual(secondCoverage.RepeatedFamilies, firstCoverage.RepeatedFamilies) {
		t.Fatalf("repeated_families changed from %#v to %#v", firstCoverage.RepeatedFamilies, secondCoverage.RepeatedFamilies)
	}
	secondDistinct := readSerializedDistinctIndexCheck(t, secondFields)
	if !secondDistinct.Satisfied {
		t.Fatal("independent method index did not satisfy distinct coverage")
	}
	if !reflect.DeepEqual(secondDistinct.Assignments, map[string]string{"method": "archive", "object": "heritage"}) {
		t.Fatalf("assignments after adding an independent query = %#v", secondDistinct.Assignments)
	}
	if len(secondDistinct.UnmatchedRoutes) != 0 {
		t.Fatalf("unmatched_routes after adding an independent query = %#v, want empty", secondDistinct.UnmatchedRoutes)
	}
}

func TestDistinctControlsRequireAllControlsInOneReceipt(t *testing.T) {
	input := `{"routes":["a","b"],"controls":["c1","c2"],"control_routes":{"c1":"b","c2":"b"},"distinct_routes":["a","b"],"distinct_controls":["c1","c2"]}
{"id":"a-x","route":"a","index":"x","status":"ok","inspected":0}
{"id":"b-c1","route":"b","index":"x","status":"ok","inspected":1,"families":["f1"],"recovered":["c1"]}
{"id":"b-c2","route":"b","index":"x","status":"ok","inspected":1,"families":["f2"],"recovered":["c2"]}`
	out, err := check([]byte(input))
	if err != nil {
		t.Fatal(err)
	}
	if out.DistinctIndexCheck == nil || out.DistinctIndexCheck.Satisfied {
		t.Fatalf("distinct check = %#v, want an unmatched route because the controls were split across queries", out.DistinctIndexCheck)
	}
	if !reflect.DeepEqual(out.MissedControls, []string{}) {
		t.Fatalf("missed_controls = %#v, want both globally recovered controls to count", out.MissedControls)
	}
	if !reflect.DeepEqual(out.DistinctIndexCheck.Assignments, map[string]string{"a": "x"}) {
		t.Fatalf("assignments = %#v, want only route a assigned", out.DistinctIndexCheck.Assignments)
	}
	if out.DistinctIndexCheck.WitnessQueries == nil || !reflect.DeepEqual(*out.DistinctIndexCheck.WitnessQueries, map[string]string{"a": "a-x"}) {
		t.Fatalf("witness_queries = %#v, want the assigned route's qualifying query", out.DistinctIndexCheck.WitnessQueries)
	}
}

func TestPartialControlRecoverySurvivesCompletedEmptyScreen(t *testing.T) {
	input := `{"routes":["archive"],"controls":["manual"],"control_routes":{"manual":"archive"}}
{"id":"partial-manual","route":"archive","index":"library","status":"partial","inspected":1,"families":["manual-family"],"recovered":["manual"]}
{"id":"empty-retry","route":"archive","index":"library","status":"ok","inspected":0}`
	out, err := check([]byte(input))
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(out.MissingCompleteRoutes, []string{}) || !reflect.DeepEqual(out.MissedControls, []string{}) {
		t.Fatalf("completed empty retry did not close the route while preserving the partial control recovery: missing=%#v missed=%#v", out.MissingCompleteRoutes, out.MissedControls)
	}
	if !reflect.DeepEqual(out.EmptySuccessfulScreens, []string{"empty-retry"}) {
		t.Fatalf("empty_successful_screens = %#v, want the completed empty retry", out.EmptySuccessfulScreens)
	}
}

func TestDistinctControlsNeedLaterJointCompletedReceipt(t *testing.T) {
	const base = `{"routes":["a","b"],"controls":["c1","c2"],"control_routes":{"c1":"b","c2":"b"},"distinct_routes":["a","b"],"distinct_controls":["c1","c2"]}
{"id":"a-x","route":"a","index":"x","status":"ok","inspected":0}
{"id":"b-partial","route":"b","index":"y","status":"partial","inspected":2,"families":["f1","f2"],"recovered":["c1","c2"]}
{"id":"b-empty","route":"b","index":"y","status":"ok","inspected":0}`
	out, err := check([]byte(base))
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(out.MissingCompleteRoutes, []string{}) || !reflect.DeepEqual(out.MissedControls, []string{}) {
		t.Fatalf("ordinary route/control gaps should be closed: missing=%#v missed=%#v", out.MissingCompleteRoutes, out.MissedControls)
	}
	if out.DistinctIndexCheck == nil || out.DistinctIndexCheck.Satisfied {
		t.Fatalf("partial recoveries plus an empty completion incorrectly formed a joint witness: %#v", out.DistinctIndexCheck)
	}
	if !reflect.DeepEqual(out.DistinctIndexCheck.Assignments, map[string]string{"a": "x"}) {
		t.Fatalf("assignments = %#v, want route b unassigned until one completed query recovers both controls", out.DistinctIndexCheck.Assignments)
	}

	withJointReceipt := base + "\n" + `{"id":"b-joint","route":"b","index":"y","status":"ok","inspected":2,"families":["f1","f2"],"recovered":["c1","c2"]}`
	out, err = check([]byte(withJointReceipt))
	if err != nil {
		t.Fatal(err)
	}
	if out.DistinctIndexCheck == nil || !out.DistinctIndexCheck.Satisfied {
		t.Fatalf("later completed same-route/index receipt with both controls did not satisfy distinct coverage: %#v", out.DistinctIndexCheck)
	}
	wantAssignments := map[string]string{"a": "x", "b": "y"}
	if !reflect.DeepEqual(out.DistinctIndexCheck.Assignments, wantAssignments) {
		t.Fatalf("assignments = %#v, want %#v", out.DistinctIndexCheck.Assignments, wantAssignments)
	}
	wantWitnesses := map[string]string{"a": "a-x", "b": "b-joint"}
	if out.DistinctIndexCheck.WitnessQueries == nil || !reflect.DeepEqual(*out.DistinctIndexCheck.WitnessQueries, wantWitnesses) {
		t.Fatalf("witness_queries = %#v, want %#v", out.DistinctIndexCheck.WitnessQueries, wantWitnesses)
	}
}

func TestDistinctControlsSerializesEmptyWitnessMapWhenNoRouteIsAssigned(t *testing.T) {
	input := `{"routes":["a","b"],"controls":["c"],"control_routes":{"c":"b"},"distinct_routes":["a","b"],"distinct_controls":["c"]}
{"id":"b-without-control","route":"b","index":"x","status":"ok","inspected":0}`
	output, fields := runSerializedCoverage(t, input)
	checkFields := readSerializedDistinctIndexCheck(t, fields)
	if checkFields.WitnessQueries == nil || len(checkFields.WitnessQueries) != 0 {
		t.Fatalf("witness_queries = %#v, want an empty map in opt-in mode", checkFields.WitnessQueries)
	}
	if !strings.Contains(output, `"witness_queries":{}`) {
		t.Fatalf("opt-in result omitted its empty witness_queries map: %s", output)
	}
}

func TestDistinctControlsRejectPartialUnknownAndOffPinReceipts(t *testing.T) {
	input := `{"routes":["a","b"],"controls":["c"],"control_routes":{"c":"b"},"distinct_routes":["a","b"],"distinct_controls":["c"],"route_indexes":{"b":"x"}}
{"id":"a-x","route":"a","index":"x","status":"ok","inspected":0}
{"id":"b-partial","route":"b","index":"x","status":"partial","inspected":1,"families":["partial"],"recovered":["c"]}
{"id":"b-unknown","route":"b","index":"unknown","status":"ok","inspected":1,"families":["unknown"],"recovered":["c"]}
{"id":"b-off-pin","route":"b","index":"y","status":"ok","inspected":1,"families":["off-pin"],"recovered":["c"]}`
	out, err := check([]byte(input))
	if err != nil {
		t.Fatal(err)
	}
	if out.DistinctIndexCheck == nil || out.DistinctIndexCheck.Satisfied {
		t.Fatalf("distinct check = %#v, want no qualifying edge for route b", out.DistinctIndexCheck)
	}
	if !reflect.DeepEqual(out.DistinctIndexCheck.Assignments, map[string]string{"a": "x"}) {
		t.Fatalf("assignments = %#v, want only route a assigned", out.DistinctIndexCheck.Assignments)
	}
	// An unknown index is also off the required pin. Keep both diagnostics.
	if !reflect.DeepEqual(out.UnknownIndexQueries, []string{"b-unknown"}) || !reflect.DeepEqual(out.OffIndexQueries, []string{"b-off-pin", "b-unknown"}) {
		t.Fatalf("unknown/off-index diagnostics = %#v / %#v", out.UnknownIndexQueries, out.OffIndexQueries)
	}
	if !reflect.DeepEqual(out.MissedControls, []string{}) {
		t.Fatalf("missed_controls = %#v, want the accepted partial receipt to remain independently counted", out.MissedControls)
	}
}

func TestDistinctControlsFilterOnlyTheirRouteAndAllowReassignment(t *testing.T) {
	header := `{"routes":["a","b"],"controls":["c"],"control_routes":{"c":"b"},"distinct_routes":["a","b"],"distinct_controls":["c"]}`
	legacyHeader := `{"routes":["a","b"],"controls":["c"],"control_routes":{"c":"b"},"distinct_routes":["a","b"]}`
	initialQueries := []string{
		`{"id":"z-b-y","route":"b","index":"y","status":"ok","inspected":0}`,
		`{"id":"z-b-x","route":"b","index":"x","status":"ok","inspected":1,"families":["b-x"],"recovered":["c"]}`,
		`{"id":"a-x","route":"a","index":"x","status":"ok","inspected":0}`,
	}
	initialInput := header + "\n" + strings.Join(initialQueries, "\n")
	filtered, err := check([]byte(initialInput))
	if err != nil {
		t.Fatal(err)
	}
	if filtered.DistinctIndexCheck == nil || filtered.DistinctIndexCheck.Satisfied {
		t.Fatalf("filtered distinct check = %#v, want failure while both routes only qualify for x", filtered.DistinctIndexCheck)
	}
	if !reflect.DeepEqual(filtered.DistinctIndexCheck.UnmatchedRoutes, []string{"b"}) {
		t.Fatalf("unmatched_routes = %#v, want [b]", filtered.DistinctIndexCheck.UnmatchedRoutes)
	}

	legacyInput := legacyHeader + "\n" + strings.Join(initialQueries, "\n")
	legacy, err := check([]byte(legacyInput))
	if err != nil {
		t.Fatal(err)
	}
	if legacy.DistinctIndexCheck == nil || !legacy.DistinctIndexCheck.Satisfied || legacy.DistinctIndexCheck.WitnessQueries != nil {
		t.Fatalf("legacy distinct check = %#v, want normal eligibility and no witness_queries", legacy.DistinctIndexCheck)
	}
	legacyJSON, err := json.Marshal(legacy.DistinctIndexCheck)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(legacyJSON), `"witness_queries"`) {
		t.Fatalf("legacy distinct check unexpectedly includes witness_queries: %s", legacyJSON)
	}

	withAlternative := append([]string(nil), initialQueries...)
	withAlternative = append(withAlternative,
		`{"id":"z-a-y","route":"a","index":"y","status":"ok","inspected":0}`,
		`{"id":"a-b-x","route":"b","index":"x","status":"ok","inspected":1,"families":["b-x-earlier"],"recovered":["c"]}`,
		`{"id":"a-a-y","route":"a","index":"y","status":"ok","inspected":0}`,
	)
	input := header + "\n" + strings.Join(withAlternative, "\n")
	got, err := check([]byte(input))
	if err != nil {
		t.Fatal(err)
	}
	if got.DistinctIndexCheck == nil || !got.DistinctIndexCheck.Satisfied {
		t.Fatalf("alternative assignment did not satisfy distinct controls: %#v", got.DistinctIndexCheck)
	}
	wantAssignments := map[string]string{"a": "y", "b": "x"}
	if !reflect.DeepEqual(got.DistinctIndexCheck.Assignments, wantAssignments) {
		t.Fatalf("assignments = %#v, want reassignment %#v", got.DistinctIndexCheck.Assignments, wantAssignments)
	}
	wantWitnesses := map[string]string{"a": "a-a-y", "b": "a-b-x"}
	if got.DistinctIndexCheck.WitnessQueries == nil || !reflect.DeepEqual(*got.DistinctIndexCheck.WitnessQueries, wantWitnesses) {
		t.Fatalf("witness_queries = %#v, want lexicographically earliest qualifying queries %#v", got.DistinctIndexCheck.WitnessQueries, wantWitnesses)
	}

	reversed := append([]string(nil), withAlternative...)
	for left, right := 0, len(reversed)-1; left < right; left, right = left+1, right-1 {
		reversed[left], reversed[right] = reversed[right], reversed[left]
	}
	reordered, err := check([]byte(header + "\n" + strings.Join(reversed, "\n")))
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(reordered.DistinctIndexCheck, got.DistinctIndexCheck) {
		t.Fatalf("distinct check changed with query order: got %#v, reordered %#v", got.DistinctIndexCheck, reordered.DistinctIndexCheck)
	}
}

func stringMapPointer(values map[string]string) *map[string]string {
	return &values
}

func TestDistinctControlsHeaderValidation(t *testing.T) {
	validParts := `"routes":["a","b","outside"],"controls":["c"],"control_routes":{"c":"b"},"distinct_routes":["a","b"]`
	tests := []struct {
		name        string
		header      string
		wantErrText string
	}{
		{name: "null", header: `{` + validParts + `,"distinct_controls":null}`, wantErrText: "distinct_controls must be an array"},
		{name: "not a list", header: `{` + validParts + `,"distinct_controls":"c"}`, wantErrText: "distinct_controls must be an array"},
		{name: "empty", header: `{` + validParts + `,"distinct_controls":[]}`, wantErrText: "distinct_controls must contain at least one control"},
		{name: "duplicate", header: `{` + validParts + `,"distinct_controls":["c","c"]}`, wantErrText: "duplicate key"},
		{name: "missing controls declaration", header: `{"routes":["a","b"],"control_routes":{},"distinct_routes":["a","b"],"distinct_controls":["c"]}`, wantErrText: "requires controls"},
		{name: "missing control routes declaration", header: `{"routes":["a","b"],"controls":["c"],"distinct_routes":["a","b"],"distinct_controls":["c"]}`, wantErrText: "requires control_routes"},
		{name: "missing distinct routes declaration", header: `{"routes":["a","b"],"controls":["c"],"control_routes":{"c":"b"},"distinct_controls":["c"]}`, wantErrText: "requires distinct_routes"},
		{name: "undeclared control", header: `{` + validParts + `,"distinct_controls":["missing"]}`, wantErrText: "not declared in controls"},
		{name: "missing binding", header: `{"routes":["a","b"],"controls":["c"],"control_routes":{},"distinct_routes":["a","b"],"distinct_controls":["c"]}`, wantErrText: "not bound by control_routes"},
		{name: "binding outside distinct routes", header: `{"routes":["a","b","outside"],"controls":["c"],"control_routes":{"c":"outside"},"distinct_routes":["a","b"],"distinct_controls":["c"]}`, wantErrText: "outside distinct_routes"},
	}

	var tooMany strings.Builder
	tooMany.WriteString(`{"routes":["a","b"],"distinct_routes":["a","b"],"distinct_controls":[`)
	for index := 0; index <= maxControls; index++ {
		if index > 0 {
			tooMany.WriteByte(',')
		}
		tooMany.WriteString(`"c` + strconv.Itoa(index) + `"`)
	}
	tooMany.WriteString(`]}`)
	tests = append(tests, struct {
		name        string
		header      string
		wantErrText string
	}{name: "too many", header: tooMany.String(), wantErrText: "exceeds 256-item limit"})

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			_, err := check([]byte(test.header))
			if err == nil || !strings.Contains(err.Error(), test.wantErrText) {
				t.Fatalf("check error = %v, want text %q", err, test.wantErrText)
			}
		})
	}
}

func TestDistinctControlsKeepPinDiagnosticsOnFilteredGraph(t *testing.T) {
	t.Run("expandable routes", func(t *testing.T) {
		input := `{"routes":["a","b"],"controls":["c"],"control_routes":{"c":"b"},"distinct_routes":["a","b"],"distinct_controls":["c"]}
{"id":"a-x","route":"a","index":"x","status":"ok","inspected":0}
{"id":"b-x","route":"b","index":"x","status":"ok","inspected":1,"families":["f"],"recovered":["c"]}
{"id":"b-y-no-control","route":"b","index":"y","status":"ok","inspected":0}`
		out, err := check([]byte(input))
		if err != nil {
			t.Fatal(err)
		}
		if out.DistinctIndexCheck == nil || out.DistinctIndexCheck.Satisfied {
			t.Fatalf("distinct check = %#v, want one eligible database after filtering", out.DistinctIndexCheck)
		}
		if !reflect.DeepEqual(out.DistinctIndexCheck.ExpandableRoutes, []string{"a", "b"}) {
			t.Fatalf("expandable_routes = %#v, want both routes reachable in the filtered graph", out.DistinctIndexCheck.ExpandableRoutes)
		}
	})

	t.Run("improving pinned edge", func(t *testing.T) {
		input := `{"routes":["pinned","other"],"controls":["c"],"control_routes":{"c":"pinned"},"distinct_routes":["pinned","other"],"distinct_controls":["c"],"route_indexes":{"pinned":"x"}}
{"id":"pinned-x-without-control","route":"pinned","index":"x","status":"ok","inspected":0}
{"id":"other-y","route":"other","index":"y","status":"ok","inspected":0}`
		_, fields := runSerializedCoverage(t, input)
		checkFields := readSerializedDistinctIndexCheckFields(t, fields)
		if !reflect.DeepEqual(checkFields.ImprovingPins, map[string]string{"pinned": "x"}) {
			t.Fatalf("improving_pins = %#v, want the missing pinned edge on the filtered graph", checkFields.ImprovingPins)
		}
	})

	t.Run("conflicting pins still cannot share an index", func(t *testing.T) {
		input := `{"routes":["a","b"],"controls":["c"],"control_routes":{"c":"b"},"distinct_routes":["a","b"],"distinct_controls":["c"],"route_indexes":{"a":"x","b":"x"}}
{"id":"a-x","route":"a","index":"x","status":"ok","inspected":0}
{"id":"b-x","route":"b","index":"x","status":"ok","inspected":1,"families":["f"],"recovered":["c"]}`
		out, err := check([]byte(input))
		if err != nil {
			t.Fatal(err)
		}
		if out.DistinctIndexCheck == nil || out.DistinctIndexCheck.Satisfied || !reflect.DeepEqual(out.DistinctIndexCheck.UnmatchedRoutes, []string{"b"}) {
			t.Fatalf("distinct check = %#v, want one route unmatched because both pins require x", out.DistinctIndexCheck)
		}
	})
}

type serializedDistinctIndexCheckDetails struct {
	ImprovingPins map[string]string `json:"improving_pins"`
}

func readSerializedDistinctIndexCheckFields(t *testing.T, fields map[string]json.RawMessage) serializedDistinctIndexCheckDetails {
	t.Helper()
	raw, exists := fields["distinct_index_check"]
	if !exists {
		t.Fatal("result is missing distinct_index_check")
	}
	var got serializedDistinctIndexCheckDetails
	if err := json.Unmarshal(raw, &got); err != nil {
		t.Fatalf("decode distinct_index_check fields: %v; value=%s", err, raw)
	}
	return got
}

type serializedFamilyReceipt struct {
	ID           string                        `json:"id"`
	Observations []serializedFamilyObservation `json:"observations"`
}

type serializedFamilyObservation struct {
	Query    string `json:"query"`
	Route    string `json:"route"`
	Index    string `json:"index"`
	Status   string `json:"status"`
	Eligible bool   `json:"eligible"`
}

func TestRunFamilyDisambiguatesCollidingAggregateSummaries(t *testing.T) {
	tests := []struct {
		name       string
		familyID   string
		first      string
		second     string
		firstWant  serializedFamilyReceipt
		secondWant serializedFamilyReceipt
	}{
		{
			name:     "same family counts on different query IDs",
			familyID: "f",
			first: familyJSONL(`{"routes":["route"],"route_indexes":{"route":"db"}}`,
				familyQueryRecord("q1", "route", "db", "ok", "f"),
				familyQueryRecord("q2", "route", "db", "ok", "f"),
				familyQueryRecord("q3", "route", "db", "ok", "g"),
				familyQueryRecord("q4", "route", "db", "ok", "g")),
			second: familyJSONL(`{"routes":["route"],"route_indexes":{"route":"db"}}`,
				familyQueryRecord("q1", "route", "db", "ok", "f"),
				familyQueryRecord("q2", "route", "db", "ok", "g"),
				familyQueryRecord("q3", "route", "db", "ok", "f"),
				familyQueryRecord("q4", "route", "db", "ok", "g")),
			firstWant: serializedFamilyReceipt{ID: "f", Observations: []serializedFamilyObservation{
				{Query: "q1", Route: "route", Index: "db", Status: "ok", Eligible: true},
				{Query: "q2", Route: "route", Index: "db", Status: "ok", Eligible: true},
			}},
			secondWant: serializedFamilyReceipt{ID: "f", Observations: []serializedFamilyObservation{
				{Query: "q1", Route: "route", Index: "db", Status: "ok", Eligible: true},
				{Query: "q3", Route: "route", Index: "db", Status: "ok", Eligible: true},
			}},
		},
		{
			name:     "same family counts on one versus two databases",
			familyID: "f",
			first: familyJSONL(`{"routes":["route-a","route-b"],"route_indexes":{"route-a":"db-a","route-b":"db-b"}}`,
				familyQueryRecord("q1", "route-a", "db-a", "ok", "f"),
				familyQueryRecord("q2", "route-a", "db-a", "ok", "f"),
				familyQueryRecord("q3", "route-b", "db-b", "ok", "g"),
				familyQueryRecord("q4", "route-b", "db-b", "ok", "g")),
			second: familyJSONL(`{"routes":["route-a","route-b"],"route_indexes":{"route-a":"db-a","route-b":"db-b"}}`,
				familyQueryRecord("q1", "route-a", "db-a", "ok", "f"),
				familyQueryRecord("q2", "route-a", "db-a", "ok", "g"),
				familyQueryRecord("q3", "route-b", "db-b", "ok", "f"),
				familyQueryRecord("q4", "route-b", "db-b", "ok", "g")),
			firstWant: serializedFamilyReceipt{ID: "f", Observations: []serializedFamilyObservation{
				{Query: "q1", Route: "route-a", Index: "db-a", Status: "ok", Eligible: true},
				{Query: "q2", Route: "route-a", Index: "db-a", Status: "ok", Eligible: true},
			}},
			secondWant: serializedFamilyReceipt{ID: "f", Observations: []serializedFamilyObservation{
				{Query: "q1", Route: "route-a", Index: "db-a", Status: "ok", Eligible: true},
				{Query: "q3", Route: "route-b", Index: "db-b", Status: "ok", Eligible: true},
			}},
		},
		{
			name:     "family queries on different routes with identical ordinary output",
			familyID: "f",
			first: familyJSONL(`{"routes":["a","b"],"distinct_routes":["a","b"]}`,
				familyQueryRecord("qx", "a", "x", "ok", "f"),
				familyQueryRecord("qy", "a", "y", "ok", "f"),
				familyQueryRecord("qz", "b", "y", "ok", "g")),
			second: familyJSONL(`{"routes":["a","b"],"distinct_routes":["a","b"]}`,
				familyQueryRecord("qx", "a", "x", "ok", "f"),
				familyQueryRecord("qy", "b", "y", "ok", "f"),
				familyQueryRecord("qz", "a", "y", "ok", "g")),
			firstWant: serializedFamilyReceipt{ID: "f", Observations: []serializedFamilyObservation{
				{Query: "qx", Route: "a", Index: "x", Status: "ok", Eligible: true},
				{Query: "qy", Route: "a", Index: "y", Status: "ok", Eligible: true},
			}},
			secondWant: serializedFamilyReceipt{ID: "f", Observations: []serializedFamilyObservation{
				{Query: "qx", Route: "a", Index: "x", Status: "ok", Eligible: true},
				{Query: "qy", Route: "b", Index: "y", Status: "ok", Eligible: true},
			}},
		},
		{
			name:     "transferring a selected query preserves its own route",
			familyID: "F",
			first: familyJSONL(`{"routes":["A","B"]}`,
				familyQueryRecord("a1", "A", "X", "ok", "F"),
				familyQueryRecord("b0", "B", "X", "ok", "G"),
				familyQueryRecord("z1", "A", "X", "ok", "F")),
			second: familyJSONL(`{"routes":["A","B"]}`,
				familyQueryRecord("a1", "A", "X", "ok", "F"),
				familyQueryRecord("b0", "B", "X", "ok", "G"),
				familyQueryRecord("z1", "B", "X", "ok", "F")),
			firstWant: serializedFamilyReceipt{ID: "F", Observations: []serializedFamilyObservation{
				{Query: "a1", Route: "A", Index: "X", Status: "ok", Eligible: true},
				{Query: "z1", Route: "A", Index: "X", Status: "ok", Eligible: true},
			}},
			secondWant: serializedFamilyReceipt{ID: "F", Observations: []serializedFamilyObservation{
				{Query: "a1", Route: "A", Index: "X", Status: "ok", Eligible: true},
				{Query: "z1", Route: "B", Index: "X", Status: "ok", Eligible: true},
			}},
		},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			firstCode, firstOutput, firstError, firstFields := runSerializedWithArgs(t, []string{"--family", test.familyID}, test.first)
			if firstCode != 0 {
				t.Fatalf("first run code = %d, stderr = %q", firstCode, firstError)
			}
			secondCode, secondOutput, secondError, secondFields := runSerializedWithArgs(t, []string{"--family", test.familyID}, test.second)
			if secondCode != 0 {
				t.Fatalf("second run code = %d, stderr = %q", secondCode, secondError)
			}

			if !reflect.DeepEqual(ordinarySerializedFields(firstFields), ordinarySerializedFields(secondFields)) {
				t.Fatalf("ordinary summaries differ after removing family_receipt:\nfirst:  %s\nsecond: %s", firstOutput, secondOutput)
			}
			assertSerializedFamilyReceipt(t, firstFields, test.firstWant)
			assertSerializedFamilyReceipt(t, secondFields, test.secondWant)

			var firstDefaultOutput, secondDefaultOutput string
			for label, input := range map[string]string{"first": test.first, "second": test.second} {
				code, output, stderr, fields := runSerializedWithArgs(t, nil, input)
				if code != 0 {
					t.Fatalf("default %s run code = %d, stderr = %q", label, code, stderr)
				}
				if _, exists := fields["family_receipt"]; exists {
					t.Fatalf("default %s output unexpectedly contains family_receipt: %s", label, output)
				}
				familyOutput := firstFields
				if label == "second" {
					familyOutput = secondFields
				}
				if !reflect.DeepEqual(fields, ordinarySerializedFields(familyOutput)) {
					t.Fatalf("default %s output changed the ordinary summary", label)
				}
				if label == "first" {
					firstDefaultOutput = output
				} else {
					secondDefaultOutput = output
				}
			}
			if firstDefaultOutput != secondDefaultOutput {
				t.Fatalf("ordinary output differs byte-for-byte between collision inputs:\nfirst:  %s\nsecond: %s", firstDefaultOutput, secondDefaultOutput)
			}
		})
	}
}

func TestRunFamilyKeepsDisqualifiedObservationsAndIndependentScope(t *testing.T) {
	input := familyJSONL(`{"routes":["route-a","route-b","route-c"],"controls":["control-a","control-b"],"control_routes":{"control-a":"route-a","control-b":"route-b"},"distinct_routes":["route-a","route-b"],"distinct_controls":["control-a","control-b"],"route_indexes":{"route-a":"idx-a","route-b":"idx-b","route-c":"idx-c"}}`,
		familyQueryRecord("q-valid", "route-b", "idx-b", "ok", "f"),
		familyQueryRecord("q-partial", "route-b", "idx-b", "partial", "f"),
		familyQueryRecord("q-offpin", "route-a", "wrong-index", "ok", "f"),
		familyQueryRecord("q-multi", "route-a", "unknown", "partial", "f"),
		familyQueryRecord("q-free", "route-c", "idx-c", "ok", "f"),
		familyQueryRecord("q-unknown", "route-c", "unknown", "ok", "f"),
		`{"id":"q-control-only","route":"route-a","index":"idx-a","status":"ok","inspected":1,"families":["g"],"recovered":["control-a"]}`)

	code, output, stderr, fields := runSerializedWithArgs(t, []string{"--family", "f"}, input)
	if code != 0 {
		t.Fatalf("run code = %d, stderr = %q", code, stderr)
	}
	assertSerializedFamilyReceipt(t, fields, serializedFamilyReceipt{ID: "f", Observations: []serializedFamilyObservation{
		{Query: "q-free", Route: "route-c", Index: "idx-c", Status: "ok", Eligible: true},
		{Query: "q-multi", Route: "route-a", Index: "unknown", Status: "partial", Eligible: false},
		{Query: "q-offpin", Route: "route-a", Index: "wrong-index", Status: "ok", Eligible: false},
		{Query: "q-partial", Route: "route-b", Index: "idx-b", Status: "partial", Eligible: false},
		{Query: "q-unknown", Route: "route-c", Index: "unknown", Status: "ok", Eligible: false},
		{Query: "q-valid", Route: "route-b", Index: "idx-b", Status: "ok", Eligible: true},
	}})
	if !strings.Contains(output, `"off_index_queries":["q-multi","q-offpin","q-unknown"]`) {
		t.Fatalf("expected existing off-index diagnostics to remain independent: %s", output)
	}
}

func TestRunFamilyStillRejectsImpossibleQueryRecords(t *testing.T) {
	inputs := []struct {
		name  string
		input string
	}{
		{
			name: "successful control recovery requires a family",
			input: familyJSONL(`{"routes":["route"],"controls":["control"],"control_routes":{"control":"route"}}`,
				`{"id":"q-control-no-family","route":"route","index":"db","status":"ok","inspected":1,"recovered":["control"]}`),
		},
		{
			name: "failed query cannot claim a family",
			input: familyJSONL(`{"routes":["route"]}`,
				`{"id":"q-failed-with-family","route":"route","index":"db","status":"failed","inspected":0,"families":["f"]}`),
		},
	}
	for _, test := range inputs {
		t.Run(test.name, func(t *testing.T) {
			code, output, stderr, _ := runSerializedWithArgs(t, []string{"--family", "f"}, test.input)
			if code != 1 {
				t.Fatalf("run code = %d, want 1; stdout=%q stderr=%q", code, output, stderr)
			}
			if output != "" || stderr == "" {
				t.Fatalf("invalid input must produce only stderr output; stdout=%q stderr=%q", output, stderr)
			}
		})
	}
}

func TestRunFamilyEmptySuccessfulRetryDoesNotWitnessPriorPartialHit(t *testing.T) {
	input := familyJSONL(`{"routes":["route"],"route_indexes":{"route":"db"}}`,
		familyQueryRecord("q-partial", "route", "db", "partial", "f"),
		`{"id":"q-empty-retry","route":"route","index":"db","status":"ok","inspected":0}`)
	code, _, stderr, fields := runSerializedWithArgs(t, []string{"--family", "f"}, input)
	if code != 0 {
		t.Fatalf("run code = %d, stderr = %q", code, stderr)
	}
	assertSerializedFamilyReceipt(t, fields, serializedFamilyReceipt{ID: "f", Observations: []serializedFamilyObservation{
		{Query: "q-partial", Route: "route", Index: "db", Status: "partial", Eligible: false},
	}})
}

func TestRunFamilyUnavailableAndCaseSensitive(t *testing.T) {
	input := familyJSONL(`{"routes":["route"],"route_indexes":{"route":"db"}}`,
		familyQueryRecord("q1", "route", "db", "ok", "f"))
	for _, family := range []string{"missing", "F", "A9._:-" + strings.Repeat("a", 122)} {
		t.Run(family, func(t *testing.T) {
			code, _, stderr, fields := runSerializedWithArgs(t, []string{"--family", family}, input)
			if code != 0 {
				t.Fatalf("run code = %d, stderr = %q", code, stderr)
			}
			assertSerializedFamilyReceipt(t, fields, serializedFamilyReceipt{ID: family, Observations: []serializedFamilyObservation{}})
		})
	}
}

func TestRunFamilyKeepsInputAndRecordLimits(t *testing.T) {
	const header = `{"routes":["route"]}`
	queryLimitRecords := make([]string, 0, maxQueries+1)
	for index := 0; index <= maxQueries; index++ {
		queryLimitRecords = append(queryLimitRecords,
			familyQueryRecord("q"+strconv.Itoa(index), "route", "db", "ok", "f"))
	}
	queryLimitInput := familyJSONL(header, queryLimitRecords...)
	row := familyQueryRecord("q-row", "route", "db", "ok", "f")
	rowLimitInput := familyJSONL(header, row+strings.Repeat(" ", maxLineBytes+1-len(row)))

	byteLimitRecords := make([]string, 0, maxQueries)
	rowBytes := maxInputBytes/maxQueries + 2
	for index := 0; index < maxQueries; index++ {
		row := familyQueryRecord("q"+strconv.Itoa(index), "route", "db", "ok", "f")
		byteLimitRecords = append(byteLimitRecords, row+strings.Repeat(" ", rowBytes-len(row)))
	}
	byteLimitInput := familyJSONL(header, byteLimitRecords...)
	if len(byteLimitInput) <= maxInputBytes {
		t.Fatalf("byte-limit fixture has %d bytes, want more than %d", len(byteLimitInput), maxInputBytes)
	}

	inputs := []struct {
		name  string
		input string
	}{
		{name: "query count", input: queryLimitInput},
		{name: "record bytes", input: rowLimitInput},
		{name: "total bytes", input: byteLimitInput},
	}
	for _, test := range inputs {
		t.Run(test.name, func(t *testing.T) {
			defaultCode, defaultOutput, defaultError, _ := runSerializedWithArgs(t, nil, test.input)
			familyCode, familyOutput, familyError, _ := runSerializedWithArgs(t, []string{"--family", "f"}, test.input)
			if defaultCode != 1 || familyCode != defaultCode {
				t.Fatalf("codes: default=%d family=%d, want both 1", defaultCode, familyCode)
			}
			if defaultOutput != "" || familyOutput != "" || familyError != defaultError {
				t.Fatalf("limit behavior differs: default stdout=%q stderr=%q; family stdout=%q stderr=%q", defaultOutput, defaultError, familyOutput, familyError)
			}
		})
	}
}

func TestRunFamilyRejectsInvalidArgumentsBeforeReadingInput(t *testing.T) {
	argsCases := []struct {
		name string
		args []string
	}{
		{name: "missing family value", args: []string{"--family"}},
		{name: "empty family value", args: []string{"--family", ""}},
		{name: "invalid character", args: []string{"--family", "bad family"}},
		{name: "non-ASCII character", args: []string{"--family", "fämily"}},
		{name: "invalid initial character", args: []string{"--family", "-family"}},
		{name: "family too long", args: []string{"--family", strings.Repeat("a", 129)}},
		{name: "duplicate option", args: []string{"--family", "f", "--family", "g"}},
		{name: "option value and extra argument", args: []string{"--family", "f", "input.jsonl"}},
		{name: "file argument", args: []string{"input.jsonl"}},
		{name: "equals form", args: []string{"--family=f"}},
	}
	const inputText = "this input must not be read"
	for _, test := range argsCases {
		t.Run(test.name, func(t *testing.T) {
			input := strings.NewReader(inputText)
			var output, errorOutput bytes.Buffer
			if code := run(test.args, input, &output, &errorOutput); code != 2 {
				t.Fatalf("run code = %d, want 2; stdout=%q stderr=%q", code, output.String(), errorOutput.String())
			}
			if output.Len() != 0 || errorOutput.Len() == 0 {
				t.Fatalf("usage error must have only stderr output; stdout=%q stderr=%q", output.String(), errorOutput.String())
			}
			if input.Len() != len(inputText) {
				t.Fatalf("invalid arguments consumed input: remaining %d of %d bytes", input.Len(), len(inputText))
			}
		})
	}
}

func TestRunFamilyMalformedInputMatchesOrdinaryFailureAfterHitOrMiss(t *testing.T) {
	inputs := []struct {
		name  string
		input string
	}{
		{
			name: "malformed after matching observation",
			input: familyJSONL(`{"routes":["route"],"route_indexes":{"route":"db"}}`,
				familyQueryRecord("q1", "route", "db", "ok", "f")) + "\n{not-json}",
		},
		{
			name: "malformed after nonmatching observation",
			input: familyJSONL(`{"routes":["route"],"route_indexes":{"route":"db"}}`,
				familyQueryRecord("q1", "route", "db", "ok", "other")) + "\n{not-json}",
		},
	}
	for _, test := range inputs {
		t.Run(test.name, func(t *testing.T) {
			defaultCode, defaultOutput, defaultError, _ := runSerializedWithArgs(t, nil, test.input)
			familyCode, familyOutput, familyError, _ := runSerializedWithArgs(t, []string{"--family", "f"}, test.input)
			if defaultCode != 1 || familyCode != defaultCode {
				t.Fatalf("codes: default=%d family=%d, want both 1", defaultCode, familyCode)
			}
			if defaultOutput != "" || familyOutput != "" || familyError != defaultError {
				t.Fatalf("malformed input behavior differs: default stdout=%q stderr=%q; family stdout=%q stderr=%q", defaultOutput, defaultError, familyOutput, familyError)
			}
		})
	}
}

func TestRunFamilyObservationsAreDeterministicAcrossPermutations(t *testing.T) {
	header := `{"routes":["route-a","route-b"],"route_indexes":{"route-a":"idx-a","route-b":"idx-b"}}`
	first := familyJSONL(header,
		familyQueryRecord("q-A", "route-a", "idx-a", "ok", "f"),
		familyQueryRecord("q-C", "route-a", "idx-a", "ok", "f"),
		familyQueryRecord("q-B", "route-a", "idx-a", "partial", "f"),
		familyQueryRecord("q-D", "route-b", "idx-b", "ok", "f"))
	second := familyJSONL(header,
		familyQueryRecord("q-B", "route-a", "idx-a", "partial", "f"),
		familyQueryRecord("q-D", "route-b", "idx-b", "ok", "f"),
		familyQueryRecord("q-C", "route-a", "idx-a", "ok", "f"),
		familyQueryRecord("q-A", "route-a", "idx-a", "ok", "f"))

	firstCode, firstOutput, firstError, firstFields := runSerializedWithArgs(t, []string{"--family", "f"}, first)
	if firstCode != 0 {
		t.Fatalf("first run code = %d, stderr = %q", firstCode, firstError)
	}
	secondCode, secondOutput, secondError, secondFields := runSerializedWithArgs(t, []string{"--family", "f"}, second)
	if secondCode != 0 {
		t.Fatalf("second run code = %d, stderr = %q", secondCode, secondError)
	}
	if firstOutput != secondOutput {
		t.Fatalf("JSON output changed with query order:\nfirst:  %s\nsecond: %s", firstOutput, secondOutput)
	}
	want := serializedFamilyReceipt{ID: "f", Observations: []serializedFamilyObservation{
		{Query: "q-A", Route: "route-a", Index: "idx-a", Status: "ok", Eligible: true},
		{Query: "q-B", Route: "route-a", Index: "idx-a", Status: "partial", Eligible: false},
		{Query: "q-C", Route: "route-a", Index: "idx-a", Status: "ok", Eligible: true},
		{Query: "q-D", Route: "route-b", Index: "idx-b", Status: "ok", Eligible: true},
	}}
	assertSerializedFamilyReceipt(t, firstFields, want)
	assertSerializedFamilyReceipt(t, secondFields, want)
}

func runSerializedWithArgs(t *testing.T, args []string, input string) (int, string, string, map[string]json.RawMessage) {
	t.Helper()
	var output, errorOutput bytes.Buffer
	code := run(args, strings.NewReader(input), &output, &errorOutput)
	var fields map[string]json.RawMessage
	if code == 0 {
		if err := json.Unmarshal(output.Bytes(), &fields); err != nil {
			t.Fatalf("decode JSON result: %v; output=%q", err, output.String())
		}
	}
	return code, output.String(), errorOutput.String(), fields
}

func familyJSONL(header string, queries ...string) string {
	return header + "\n" + strings.Join(queries, "\n")
}

func familyQueryRecord(id, route, index, status, family string) string {
	return `{"id":"` + id + `","route":"` + route + `","index":"` + index + `","status":"` + status + `","inspected":1,"families":["` + family + `"]}`
}

func ordinarySerializedFields(fields map[string]json.RawMessage) map[string]json.RawMessage {
	ordinary := make(map[string]json.RawMessage, len(fields))
	for key, value := range fields {
		if key != "family_receipt" {
			ordinary[key] = value
		}
	}
	return ordinary
}

func assertSerializedFamilyReceipt(t *testing.T, fields map[string]json.RawMessage, want serializedFamilyReceipt) {
	t.Helper()
	raw, exists := fields["family_receipt"]
	if !exists {
		t.Fatal("result is missing family_receipt")
	}
	var receiptFields map[string]json.RawMessage
	if err := json.Unmarshal(raw, &receiptFields); err != nil {
		t.Fatalf("decode family_receipt: %v; value=%s", err, raw)
	}
	wantKeys := map[string]struct{}{
		"id": {}, "observations": {},
	}
	if len(receiptFields) != len(wantKeys) {
		t.Fatalf("family_receipt has fields %v, want exactly %v", sortedJSONKeys(receiptFields), sortedJSONKeysFromSet(wantKeys))
	}
	for key := range wantKeys {
		if _, exists := receiptFields[key]; !exists {
			t.Fatalf("family_receipt is missing %q", key)
		}
	}
	var got serializedFamilyReceipt
	if err := json.Unmarshal(raw, &got); err != nil {
		t.Fatalf("decode family_receipt values: %v; value=%s", err, raw)
	}
	if got.Observations == nil {
		t.Fatalf("observations must be an explicit array, got %#v", got)
	}
	var rawObservations []json.RawMessage
	if err := json.Unmarshal(receiptFields["observations"], &rawObservations); err != nil {
		t.Fatalf("decode observations: %v", err)
	}
	for index := range got.Observations {
		var observationFields map[string]json.RawMessage
		if err := json.Unmarshal(rawObservations[index], &observationFields); err != nil {
			t.Fatalf("decode observation %d fields: %v", index, err)
		}
		observationKeys := map[string]struct{}{
			"query": {}, "route": {}, "index": {}, "status": {}, "eligible": {},
		}
		if len(observationFields) != len(observationKeys) {
			t.Fatalf("observation %d has fields %v, want exactly %v", index, sortedJSONKeys(observationFields), sortedJSONKeysFromSet(observationKeys))
		}
		for key := range observationKeys {
			if _, exists := observationFields[key]; !exists {
				t.Fatalf("observation %d is missing %q", index, key)
			}
		}
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("family_receipt = %#v, want %#v", got, want)
	}
}

func sortedJSONKeys(values map[string]json.RawMessage) []string {
	keys := make([]string, 0, len(values))
	for key := range values {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	return keys
}

func sortedJSONKeysFromSet(values map[string]struct{}) []string {
	keys := make([]string, 0, len(values))
	for key := range values {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	return keys
}

func TestAllowedIndexConflictNamesFirstDeclaredRoute(t *testing.T) {
	const input = `{"routes":["fixed","z","a"],"route_indexes":{"fixed":"p","a":"x","z":"y"},"allowed_indexes":{"a":["x","y"],"z":["x","y"]}}`
	for i := 0; i < 32; i++ {
		if _, err := check([]byte(input)); err == nil || !strings.Contains(err.Error(), `allowed_indexes route "z" cannot also be pinned`) {
			t.Fatalf("want first conflict in declared route order, got %v", err)
		}
	}
}

func TestAllowedIndexesHeaderValidationAndBounds(t *testing.T) {
	tests := []struct {
		name  string
		input string
	}{
		{name: "null", input: `{"routes":["r"],"allowed_indexes":null}`},
		{name: "wrong type", input: `{"routes":["r"],"allowed_indexes":[]}`},
		{name: "empty map", input: `{"routes":["r"],"allowed_indexes":{}}`},
		{name: "duplicate route", input: `{"routes":["r"],"allowed_indexes":{"r":["x","y"],"r":["y","z"]}}`},
		{name: "undeclared route", input: `{"routes":["r"],"allowed_indexes":{"other":["x","y"]}}`},
		{name: "one index", input: `{"routes":["r"],"allowed_indexes":{"r":["x"]}}`},
		{name: "duplicate index", input: `{"routes":["r"],"allowed_indexes":{"r":["x","x"]}}`},
		{name: "unknown index", input: `{"routes":["r"],"allowed_indexes":{"r":["unknown","x"]}}`},
		{name: "unstable index", input: `{"routes":["r"],"allowed_indexes":{"r":["x","bad key"]}}`},
		{name: "more than 32 indexes", input: allowedIndexesHeader(t, 1, 33)},
		{name: "overlapping pin", input: `{"routes":["r"],"route_indexes":{"r":"pin"},"allowed_indexes":{"r":["x","y"]}}`},
		{name: "escaped duplicate route", input: `{"routes":["r"],"allowed_indexes":{"r":["x","y"],"\\u0072":["y","z"]}}`},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			if _, err := check([]byte(test.input)); err == nil {
				t.Fatal("check unexpectedly accepted malformed allowed_indexes")
			}
		})
	}

	if _, err := check([]byte(allowedIndexesHeader(t, 16, 32))); err != nil {
		t.Fatalf("512 total allowed indexes should be accepted: %v", err)
	}
	if _, err := check([]byte(allowedIndexesHeader(t, 17, 32))); err == nil || !strings.Contains(err.Error(), "512-index limit") {
		t.Fatalf("544 total allowed indexes error = %v, want 512-index limit", err)
	}
}

func allowedIndexesHeader(t *testing.T, routeCount, indexesPerRoute int) string {
	t.Helper()
	routes := make([]string, routeCount)
	allowed := make(map[string][]string, routeCount)
	for routeIndex := range routes {
		route := "r" + strconv.Itoa(routeIndex)
		routes[routeIndex] = route
		indexes := make([]string, indexesPerRoute)
		for index := range indexes {
			indexes[index] = "i" + strconv.Itoa(index)
		}
		allowed[route] = indexes
	}
	encoded, err := json.Marshal(struct {
		Routes         []string            `json:"routes"`
		AllowedIndexes map[string][]string `json:"allowed_indexes"`
	}{Routes: routes, AllowedIndexes: allowed})
	if err != nil {
		t.Fatal(err)
	}
	return string(encoded)
}

func TestAllowedIndexesConstrainCompletionControlsAndFamilies(t *testing.T) {
	const input = `{"routes":["archive","free"],"controls":["scoped","global"],"control_routes":{"scoped":"archive"},"route_indexes":{"free":"idx-free"},"allowed_indexes":{"archive":["idx-a","idx-b"]}}
{"id":"q-out","route":"archive","index":"vendor-mirror","status":"ok","inspected":1,"families":["f"],"recovered":["scoped","global"]}
{"id":"q-partial","route":"archive","index":"idx-a","status":"partial","inspected":1,"families":["f"],"recovered":["scoped"]}
{"id":"q-allowed","route":"archive","index":"idx-a","status":"ok","inspected":1,"families":["f"]}
{"id":"q-empty","route":"archive","index":"idx-b","status":"ok","inspected":0}
{"id":"q-unknown","route":"archive","index":"unknown","status":"failed","inspected":0}
{"id":"q-free","route":"free","index":"idx-free","status":"ok","inspected":1,"families":["free-family"],"recovered":["global"]}`
	out, err := checkWithFamily([]byte(input), "f")
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(out.MissingCompleteRoutes, []string{}) {
		t.Fatalf("missing_complete_routes = %#v, want none", out.MissingCompleteRoutes)
	}
	rejectedOnly, err := check([]byte(`{"routes":["archive"],"allowed_indexes":{"archive":["idx-a","idx-b"]}}
{"id":"q-out","route":"archive","index":"vendor-mirror","status":"ok","inspected":0}`))
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(rejectedOnly.CompletedQueries, []string{"q-out"}) || !reflect.DeepEqual(rejectedOnly.MissingCompleteRoutes, []string{"archive"}) {
		t.Fatalf("disallowed completed screen = %#v, want retained query and incomplete route", rejectedOnly)
	}
	if !reflect.DeepEqual(out.MissedControls, []string{}) {
		t.Fatalf("missed_controls = %#v, want none", out.MissedControls)
	}
	if !reflect.DeepEqual(out.IndexesAttempted, []string{"idx-a", "idx-b", "idx-free", "unknown", "vendor-mirror"}) {
		t.Fatalf("indexes_attempted = %#v, want all historical attempts", out.IndexesAttempted)
	}
	if !reflect.DeepEqual(out.OffIndexQueries, []string{"q-out", "q-unknown"}) || !reflect.DeepEqual(out.UnknownIndexQueries, []string{"q-unknown"}) {
		t.Fatalf("off-index and unknown diagnostics = %#v / %#v, want wrong and unknown allowed indexes", out.OffIndexQueries, out.UnknownIndexQueries)
	}
	if !reflect.DeepEqual(out.IndexesWithEvidence, []string{"idx-a", "idx-free", "vendor-mirror"}) {
		t.Fatalf("indexes_with_evidence = %#v, want evidence from every retained query", out.IndexesWithEvidence)
	}
	if out.FamilyReceipt == nil || !reflect.DeepEqual(out.FamilyReceipt.Observations, []familyObservation{
		{Query: "q-allowed", Route: "archive", Index: "idx-a", Status: "ok", Eligible: true},
		{Query: "q-out", Route: "archive", Index: "vendor-mirror", Status: "ok", Eligible: false},
		{Query: "q-partial", Route: "archive", Index: "idx-a", Status: "partial", Eligible: false},
	}) {
		t.Fatalf("family receipt observations = %#v, want every observation with constrained eligibility", out.FamilyReceipt)
	}
	if !reflect.DeepEqual(out.ControlReceipts, []controlReceipt{
		{Query: "q-free", Route: "free", Index: "idx-free", Status: "ok", Accepted: []string{"global"}},
		{Query: "q-out", Route: "archive", Index: "vendor-mirror", Status: "ok", Accepted: []string{"global"}, Rejected: []string{"scoped"}},
		{Query: "q-partial", Route: "archive", Index: "idx-a", Status: "partial", Accepted: []string{"scoped"}},
	}) {
		t.Fatalf("control_receipts = %#v, want scoped allowlist rejection with partial acceptance and unscoped recovery", out.ControlReceipts)
	}
}

func TestAllowedIndexesJointDistinctWitnessAndSerializedPermutation(t *testing.T) {
	first := `{"routes":["a","b"],"controls":["ca","cb","global"],"control_routes":{"ca":"a","cb":"b"},"distinct_routes":["a","b"],"distinct_controls":["ca","cb"],"allowed_indexes":{"a":["idx-y","idx-x"]}}
{"id":"q-a-out","route":"a","index":"vendor","status":"ok","inspected":1,"families":["f"],"recovered":["ca","global"]}
{"id":"q-a-partial","route":"a","index":"idx-y","status":"partial","inspected":1,"families":["f"],"recovered":["ca"]}
{"id":"q-a-no-control","route":"a","index":"idx-x","status":"ok","inspected":1,"families":["f"]}
{"id":"q-b","route":"b","index":"idx-x","status":"ok","inspected":1,"families":["f"],"recovered":["cb"]}`
	second := `{"routes":["a","b"],"controls":["ca","cb","global"],"control_routes":{"ca":"a","cb":"b"},"distinct_routes":["a","b"],"distinct_controls":["ca","cb"],"allowed_indexes":{"a":["idx-x","idx-y"]}}
{"id":"q-b","route":"b","index":"idx-x","status":"ok","inspected":1,"families":["f"],"recovered":["cb"]}
{"id":"q-a-no-control","route":"a","index":"idx-x","status":"ok","inspected":1,"families":["f"]}
{"id":"q-a-partial","route":"a","index":"idx-y","status":"partial","inspected":1,"families":["f"],"recovered":["ca"]}
{"id":"q-a-out","route":"a","index":"vendor","status":"ok","inspected":1,"families":["f"],"recovered":["ca","global"]}`
	firstOutput, firstFields := runSerializedCoverage(t, first)
	secondOutput, _ := runSerializedCoverage(t, second)
	if firstOutput != secondOutput {
		t.Fatalf("serialized allowed-index output changed with permutations:\nfirst: %s\nsecond: %s", firstOutput, secondOutput)
	}
	check := readSerializedDistinctIndexCheck(t, firstFields)
	if len(check.Assignments) != 1 || !reflect.DeepEqual(check.UnmatchedRoutes, []string{"a"}) {
		t.Fatalf("joint witness matching = %#v, want only b assigned and a unmatched", check)
	}
	present, got := readSerializedImprovingIndexes(t, firstFields)
	if !present || !reflect.DeepEqual(got, map[string][]string{"a": {"idx-y"}}) {
		t.Fatalf("improving_indexes present=%t value=%#v, want a -> [idx-y]", present, got)
	}
	expandablePresent, expandableRoutes := readSerializedExpandableRoutes(t, firstFields)
	if expandablePresent || len(expandableRoutes) != 0 {
		t.Fatalf("finite route entered expandable_routes: present=%t routes=%#v", expandablePresent, expandableRoutes)
	}
	if firstFields["family_receipt"] != nil {
		t.Fatalf("ordinary CLI unexpectedly emitted a family receipt: %s", firstFields["family_receipt"])
	}
	withFamily, err := checkWithFamily([]byte(first), "f")
	if err != nil {
		t.Fatal(err)
	}
	if withFamily.FamilyReceipt == nil || withFamily.FamilyReceipt.Observations[0].Query != "q-a-no-control" || !withFamily.FamilyReceipt.Observations[0].Eligible {
		t.Fatalf("allowed family observation did not remain independently eligible: %#v", withFamily.FamilyReceipt)
	}
}

func TestAllowedIndexesImprovingLinksMatchExhaustiveSmallGraphs(t *testing.T) {
	routes := []string{"a", "b", "c"}
	indexes := []string{"x", "y", "z"}
	options := [][]string{nil, {"x", "y"}, {"x", "z"}, {"y", "z"}, {"x", "y", "z"}}
	for optionCode := 1; optionCode < 125; optionCode++ {
		allowed := make(map[string][]string)
		code := optionCode
		for _, route := range routes {
			choice := code % len(options)
			code /= len(options)
			if options[choice] != nil {
				allowed[route] = options[choice]
			}
		}
		for mask := 0; mask < 1<<9; mask++ {
			queries := make([]query, 0, 9)
			graph := make(map[string]map[string]struct{}, len(routes))
			for _, route := range routes {
				graph[route] = make(map[string]struct{})
			}
			for routeIndex, route := range routes {
				for indexIndex, index := range indexes {
					bit := routeIndex*len(indexes) + indexIndex
					if mask&(1<<bit) == 0 {
						continue
					}
					queries = append(queries, query{id: "q" + strconv.Itoa(bit), route: route, index: index, status: "ok"})
					if allowedForTest(allowed, route, index) {
						graph[route][index] = struct{}{}
					}
				}
			}
			base := maxMatchingSizeForTest(routes, graph)
			want := make(map[string][]string)
			for _, route := range routes {
				candidates, finite := allowed[route]
				if !finite {
					continue
				}
				for _, index := range candidates {
					if _, exists := graph[route][index]; exists {
						continue
					}
					withCandidate := copyTestGraph(graph)
					withCandidate[route][index] = struct{}{}
					if maxMatchingSizeForTest(routes, withCandidate) > base {
						want[route] = append(want[route], index)
					}
				}
			}
			if len(want) == 0 {
				want = nil
			}
			got := checkDistinctIndexesWithAllowed(routes, nil, allowed, queries)
			if len(got.Assignments) != base {
				t.Fatalf("options=%d mask=%09b assignment count=%d, exhaustive=%d", optionCode, mask, len(got.Assignments), base)
			}
			if !reflect.DeepEqual(got.ImprovingIndexes, want) {
				t.Fatalf("options=%d mask=%09b improving_indexes=%#v, exhaustive=%#v", optionCode, mask, got.ImprovingIndexes, want)
			}
			for _, route := range got.ExpandableRoutes {
				if _, finite := allowed[route]; finite {
					t.Fatalf("options=%d mask=%09b finite route %q appeared in expandable_routes", optionCode, mask, route)
				}
			}
		}
	}
}

func allowedForTest(allowed map[string][]string, route, index string) bool {
	indexes, finite := allowed[route]
	return !finite || containsKey(indexes, index)
}

func copyTestGraph(graph map[string]map[string]struct{}) map[string]map[string]struct{} {
	copy := make(map[string]map[string]struct{}, len(graph))
	for route, indexes := range graph {
		copy[route] = make(map[string]struct{}, len(indexes))
		for index := range indexes {
			copy[route][index] = struct{}{}
		}
	}
	return copy
}

func maxMatchingSizeForTest(routes []string, graph map[string]map[string]struct{}) int {
	var assign func(int, map[string]struct{}) int
	assign = func(routeIndex int, used map[string]struct{}) int {
		if routeIndex == len(routes) {
			return 0
		}
		best := assign(routeIndex+1, used)
		for index := range graph[routes[routeIndex]] {
			if _, exists := used[index]; exists {
				continue
			}
			used[index] = struct{}{}
			count := 1 + assign(routeIndex+1, used)
			delete(used, index)
			if count > best {
				best = count
			}
		}
		return best
	}
	return assign(0, make(map[string]struct{}))
}

func readSerializedImprovingIndexes(t *testing.T, fields map[string]json.RawMessage) (bool, map[string][]string) {
	t.Helper()
	rawCheck, exists := fields["distinct_index_check"]
	if !exists {
		t.Fatal("result is missing distinct_index_check")
	}
	var checkFields map[string]json.RawMessage
	if err := json.Unmarshal(rawCheck, &checkFields); err != nil {
		t.Fatalf("decode distinct_index_check fields: %v; value=%s", err, rawCheck)
	}
	raw, exists := checkFields["improving_indexes"]
	if !exists {
		return false, nil
	}
	var indexes map[string][]string
	if err := json.Unmarshal(raw, &indexes); err != nil {
		t.Fatalf("decode distinct_index_check.improving_indexes: %v; value=%s", err, raw)
	}
	if len(indexes) == 0 {
		t.Fatalf("improving_indexes must omit empty maps, got %s", raw)
	}
	return true, indexes
}

func TestVerifyFamily(t *testing.T) {
	const header = `{"routes":["names"],"controls":[]}` + "\n"
	const hit = `{"id":"q1","route":"names","index":"catalog","status":"ok","inspected":1,"families":["tool"]}`
	const empty = `{"id":"q2","route":"names","index":"catalog","status":"ok","inspected":0}`
	for _, tc := range []struct{ input, target, want string }{
		{header + hit, "tool", "observed"},
		{header + hit, "Tool", "no_logged_match"},
		{header + empty, "tool", "no_logged_match"},
		{header + strings.Replace(hit, "ok", "partial", 1) + "\n" + empty, "tool", "hold"},
		{header + strings.Replace(hit, "catalog", "unknown", 1), "tool", "hold"},
		{exampleOne, "absent", "hold"},
		{exampleOne, "study-one", "observed"},
	} {
		var stdout, stderr bytes.Buffer
		if run([]string{"--verify-family", tc.target}, strings.NewReader(tc.input), &stdout, &stderr) != 0 {
			t.Fatal(stderr.String())
		}
		var got result
		if err := json.Unmarshal(stdout.Bytes(), &got); err != nil || got.FamilyFinding != tc.want || got.FamilyReceipt == nil || got.FamilyReceipt.ID != tc.target {
			t.Fatalf("%s: want %s, got %s (%v)", tc.target, tc.want, stdout.String(), err)
		}
	}
}
