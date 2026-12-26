// Command coverage audits a bounded JSONL search log from stdin and writes a
// deterministic summary to stdout. An "ok" query with inspected=0 records an
// explicitly completed empty screen; it does not infer that a route is absent.
package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"sort"
	"unicode/utf8"
)

const (
	maxInputBytes             = 1 << 20
	maxLineBytes              = 16 << 10
	maxQueries                = 2000
	maxRoutes                 = 256
	maxControls               = 256
	maxListItems              = 256
	maxAllowedIndexesPerRoute = 32
	maxAllowedIndexEntries    = 512
	maxKeyBytes               = 128
	maxInspected              = 1_000_000
)

type header struct {
	routes           []string
	distinctRoutes   []string
	distinctControls []string
	controls         []string
	controlRoutes    map[string]string
	routeIndexes     map[string]string
	allowedIndexes   map[string][]string
}

type query struct {
	id        string
	route     string
	index     string
	status    string
	inspected int64
	families  []string
	recovered []string
}

type result struct {
	FamilyFinding          string              `json:"family_finding,omitempty"`
	CompletedQueries       []string            `json:"completed_queries"`
	PartialQueries         []string            `json:"partial_queries"`
	FailedQueries          []string            `json:"failed_queries"`
	EmptySuccessfulScreens []string            `json:"empty_successful_screens"`
	MissingCompleteRoutes  []string            `json:"missing_complete_routes"`
	MissedControls         []string            `json:"missed_controls"`
	IndexesAttempted       []string            `json:"indexes_attempted"`
	IndexesWithEvidence    []string            `json:"indexes_with_evidence"`
	UnknownIndexQueries    []string            `json:"unknown_index_queries,omitempty"`
	OffIndexQueries        []string            `json:"off_index_queries,omitempty"`
	ArtifactFamilies       []string            `json:"artifact_families"`
	RepeatedFamilies       []string            `json:"repeated_families"`
	OffRouteRecoveries     []offRouteRecovery  `json:"off_route_recoveries,omitempty"`
	DistinctIndexCheck     *distinctIndexCheck `json:"distinct_index_check,omitempty"`
	ControlReceipts        []controlReceipt    `json:"control_receipts,omitempty"`
	FamilyReceipt          *familyReceipt      `json:"family_receipt,omitempty"`
}

type offRouteRecovery struct {
	Query   string `json:"query"`
	Control string `json:"control"`
}

type controlReceipt struct {
	Query    string   `json:"query"`
	Route    string   `json:"route"`
	Index    string   `json:"index"`
	Status   string   `json:"status"`
	Accepted []string `json:"accepted,omitempty"`
	Rejected []string `json:"rejected,omitempty"`
}

type distinctIndexCheck struct {
	Satisfied        bool                `json:"satisfied"`
	Assignments      map[string]string   `json:"assignments"`
	UnmatchedRoutes  []string            `json:"unmatched_routes"`
	ExpandableRoutes []string            `json:"expandable_routes,omitempty"`
	ImprovingPins    map[string]string   `json:"improving_pins,omitempty"`
	WitnessQueries   *map[string]string  `json:"witness_queries,omitempty"`
	ImprovingIndexes map[string][]string `json:"improving_indexes,omitempty"`
}

type familyReceipt struct {
	ID           string              `json:"id"`
	Observations []familyObservation `json:"observations"`
}

type familyObservation struct {
	Query    string `json:"query"`
	Route    string `json:"route"`
	Index    string `json:"index"`
	Status   string `json:"status"`
	Eligible bool   `json:"eligible"`
}

func main() {
	if code := run(os.Args[1:], os.Stdin, os.Stdout, os.Stderr); code != 0 {
		os.Exit(code)
	}
}

func run(args []string, input io.Reader, output, errorOutput io.Writer) int {
	familyID := ""
	if len(args) != 0 {
		if len(args) == 2 && (args[0] == "--family" || args[0] == "--verify-family") && validKey(args[1]) {
			familyID = args[1]
		} else {
			fmt.Fprintln(errorOutput, "usage: coverage [--family <id> | --verify-family <id>] (JSONL from stdin only)")
			return 2
		}
	}

	data, err := io.ReadAll(io.LimitReader(input, maxInputBytes+1))
	if err != nil {
		fmt.Fprintf(errorOutput, "coverage: cannot read input: %v\n", err)
		return 1
	}
	if len(data) > maxInputBytes {
		fmt.Fprintf(errorOutput, "coverage: input exceeds %d-byte limit\n", maxInputBytes)
		return 1
	}

	out, err := checkWithFamily(data, familyID)
	if err != nil {
		fmt.Fprintf(errorOutput, "coverage: %v\n", err)
		return 1
	}

	if len(args) == 2 && args[0] == "--verify-family" {
		out.FamilyFinding = familyFinding(out)
	}
	encoder := json.NewEncoder(output)
	encoder.SetEscapeHTML(false)
	if err := encoder.Encode(out); err != nil {
		fmt.Fprintf(errorOutput, "coverage: cannot write result: %v\n", err)
		return 1
	}
	return 0
}

func check(data []byte) (result, error) {
	return checkWithFamily(data, "")
}

func checkWithFamily(data []byte, familyID string) (result, error) {
	if len(data) == 0 {
		return result{}, errors.New("line 1: empty input; a route header is required")
	}
	if len(data) > maxInputBytes {
		return result{}, fmt.Errorf("input exceeds %d-byte limit", maxInputBytes)
	}

	if jsonlLineCount(data) > maxQueries+1 {
		return result{}, fmt.Errorf("line %d: query limit %d exceeded", maxQueries+2, maxQueries)
	}
	lines := bytes.Split(data, []byte{'\n'})
	if data[len(data)-1] == '\n' {
		lines = lines[:len(lines)-1]
	}

	firstLine, err := cleanLine(lines[0], 1)
	if err != nil {
		return result{}, err
	}
	declared, err := parseHeader(firstLine)
	if err != nil {
		return result{}, fmt.Errorf("line 1: %w", err)
	}

	knownRoutes := make(map[string]struct{}, len(declared.routes))
	for _, route := range declared.routes {
		knownRoutes[route] = struct{}{}
	}
	knownControls := make(map[string]struct{}, len(declared.controls))
	for _, control := range declared.controls {
		knownControls[control] = struct{}{}
	}

	queries := make([]query, 0, len(lines)-1)
	seenIDs := make(map[string]int, len(lines)-1)
	for index, rawLine := range lines[1:] {
		lineNumber := index + 2
		line, err := cleanLine(rawLine, lineNumber)
		if err != nil {
			return result{}, err
		}
		item, err := parseQuery(line)
		if err != nil {
			return result{}, fmt.Errorf("line %d: %w", lineNumber, err)
		}
		if _, exists := knownRoutes[item.route]; !exists {
			return result{}, fmt.Errorf("line %d: route %q is not declared", lineNumber, item.route)
		}
		for _, control := range item.recovered {
			if _, exists := knownControls[control]; !exists {
				return result{}, fmt.Errorf("line %d: control %q is not declared", lineNumber, control)
			}
		}
		if previous, exists := seenIDs[item.id]; exists {
			return result{}, fmt.Errorf("line %d: duplicate query id %q (first seen on line %d)", lineNumber, item.id, previous)
		}
		seenIDs[item.id] = lineNumber
		queries = append(queries, item)
	}

	out := summarize(declared, queries)
	if familyID != "" {
		receipt := summarizeFamilyWithAllowed(queries, familyID, declared.routeIndexes, declared.allowedIndexes)
		out.FamilyReceipt = &receipt
	}
	return out, nil
}

func summarizeFamily(queries []query, familyID string, routeIndexes map[string]string) familyReceipt {
	return summarizeFamilyWithAllowed(queries, familyID, routeIndexes, nil)
}

func summarizeFamilyWithAllowed(queries []query, familyID string, routeIndexes map[string]string, allowedIndexes map[string][]string) familyReceipt {
	receipt := familyReceipt{
		ID:           familyID,
		Observations: make([]familyObservation, 0),
	}
	for _, item := range queries {
		observed := false
		for _, family := range item.families {
			if family == familyID {
				observed = true
				break
			}
		}
		if !observed {
			continue
		}
		eligible := item.status == "ok" && item.index != "unknown"
		if expectedIndex, pinned := routeIndexes[item.route]; pinned && item.index != expectedIndex {
			eligible = false
		}
		if allowed, finite := allowedIndexes[item.route]; finite && !containsKey(allowed, item.index) {
			eligible = false
		}
		receipt.Observations = append(receipt.Observations, familyObservation{
			Query:    item.id,
			Route:    item.route,
			Index:    item.index,
			Status:   item.status,
			Eligible: eligible,
		})
	}
	sort.Slice(receipt.Observations, func(i, j int) bool {
		return receipt.Observations[i].Query < receipt.Observations[j].Query
	})
	return receipt
}

func jsonlLineCount(data []byte) int {
	lines := bytes.Count(data, []byte{'\n'}) + 1
	if len(data) > 0 && data[len(data)-1] == '\n' {
		lines--
	}
	return lines
}

func cleanLine(raw []byte, lineNumber int) ([]byte, error) {
	if len(raw) > 0 && raw[len(raw)-1] == '\r' {
		raw = raw[:len(raw)-1]
	}
	if len(raw) == 0 {
		return nil, fmt.Errorf("line %d: blank JSONL record", lineNumber)
	}
	if len(raw) > maxLineBytes {
		return nil, fmt.Errorf("line %d: record exceeds %d-byte limit", lineNumber, maxLineBytes)
	}
	if !utf8.Valid(raw) {
		return nil, fmt.Errorf("line %d: record is not valid UTF-8", lineNumber)
	}
	return raw, nil
}

func parseHeader(line []byte) (header, error) {
	fields, err := parseObject(line, "routes", "controls", "control_routes", "route_indexes", "distinct_routes", "distinct_controls", "allowed_indexes")
	if err != nil {
		return header{}, err
	}
	routesRaw, exists := fields["routes"]
	if !exists {
		return header{}, errors.New("routes is required")
	}
	routes, err := parseKeyArray("routes", routesRaw, maxRoutes, true)
	if err != nil {
		return header{}, err
	}
	distinctRoutes := []string(nil)
	if distinctRoutesRaw, exists := fields["distinct_routes"]; exists {
		distinctRoutes, err = parseKeyArray("distinct_routes", distinctRoutesRaw, maxRoutes, false)
		if err != nil {
			return header{}, err
		}
		if len(distinctRoutes) < 2 {
			return header{}, errors.New("distinct_routes must contain at least two routes")
		}
		knownRoutes := make(map[string]struct{}, len(routes))
		for _, route := range routes {
			knownRoutes[route] = struct{}{}
		}
		for _, route := range distinctRoutes {
			if _, exists := knownRoutes[route]; !exists {
				return header{}, fmt.Errorf("distinct_routes route %q is not declared", route)
			}
		}
	}
	controls := []string{}
	if controlsRaw, exists := fields["controls"]; exists {
		controls, err = parseKeyArray("controls", controlsRaw, maxControls, false)
		if err != nil {
			return header{}, err
		}
	}
	distinctControls := []string(nil)
	if distinctControlsRaw, exists := fields["distinct_controls"]; exists {
		distinctControls, err = parseKeyArray("distinct_controls", distinctControlsRaw, maxControls, false)
		if err != nil {
			return header{}, err
		}
		if len(distinctControls) == 0 {
			return header{}, errors.New("distinct_controls must contain at least one control")
		}
	}
	controlRoutes := map[string]string(nil)
	if controlRoutesRaw, exists := fields["control_routes"]; exists {
		controlRoutes, err = parseControlRoutes(controlRoutesRaw, controls, routes)
		if err != nil {
			return header{}, err
		}
	}
	if distinctControls != nil {
		if _, exists := fields["controls"]; !exists {
			return header{}, errors.New("distinct_controls requires controls")
		}
		if _, exists := fields["control_routes"]; !exists {
			return header{}, errors.New("distinct_controls requires control_routes")
		}
		if distinctRoutes == nil {
			return header{}, errors.New("distinct_controls requires distinct_routes")
		}
		knownControls := make(map[string]struct{}, len(controls))
		for _, control := range controls {
			knownControls[control] = struct{}{}
		}
		knownDistinctRoutes := make(map[string]struct{}, len(distinctRoutes))
		for _, route := range distinctRoutes {
			knownDistinctRoutes[route] = struct{}{}
		}
		for _, control := range distinctControls {
			if _, exists := knownControls[control]; !exists {
				return header{}, fmt.Errorf("distinct_controls control %q is not declared in controls", control)
			}
			route, bound := controlRoutes[control]
			if !bound {
				return header{}, fmt.Errorf("distinct_controls control %q is not bound by control_routes", control)
			}
			if _, exists := knownDistinctRoutes[route]; !exists {
				return header{}, fmt.Errorf("distinct_controls control %q is bound to route %q outside distinct_routes", control, route)
			}
		}
	}
	routeIndexes := map[string]string(nil)
	if routeIndexesRaw, exists := fields["route_indexes"]; exists {
		routeIndexes, err = parseRouteIndexes(routeIndexesRaw, routes)
		if err != nil {
			return header{}, err
		}
	}
	allowedIndexes := map[string][]string(nil)
	if allowedIndexesRaw, exists := fields["allowed_indexes"]; exists {
		allowedIndexes, err = parseAllowedIndexes(allowedIndexesRaw, routes)
		if err != nil {
			return header{}, err
		}
		for _, route := range routes {
			if _, allowed := allowedIndexes[route]; !allowed {
				continue
			}
			if _, pinned := routeIndexes[route]; pinned {
				return header{}, fmt.Errorf("allowed_indexes route %q cannot also be pinned by route_indexes", route)
			}
		}
	}
	return header{routes: routes, distinctRoutes: distinctRoutes, distinctControls: distinctControls, controls: controls, controlRoutes: controlRoutes, routeIndexes: routeIndexes, allowedIndexes: allowedIndexes}, nil
}

func parseAllowedIndexes(raw []byte, routes []string) (map[string][]string, error) {
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) < 2 || trimmed[0] != '{' {
		return nil, errors.New("allowed_indexes must be an object")
	}

	knownRoutes := make(map[string]struct{}, len(routes))
	for _, route := range routes {
		knownRoutes[route] = struct{}{}
	}

	decoder := json.NewDecoder(bytes.NewReader(trimmed))
	token, err := decoder.Token()
	if err != nil {
		return nil, fmt.Errorf("invalid allowed_indexes object: %w", err)
	}
	open, ok := token.(json.Delim)
	if !ok || open != '{' {
		return nil, errors.New("allowed_indexes must be an object")
	}

	allowed := make(map[string][]string)
	total := 0
	for decoder.More() {
		keyToken, err := decoder.Token()
		if err != nil {
			return nil, fmt.Errorf("invalid allowed_indexes entry: %w", err)
		}
		route, ok := keyToken.(string)
		if !ok {
			return nil, errors.New("allowed_indexes field name must be a string")
		}
		if _, duplicate := allowed[route]; duplicate {
			return nil, fmt.Errorf("allowed_indexes contains duplicate route %q", route)
		}
		if len(allowed) >= maxRoutes {
			return nil, fmt.Errorf("allowed_indexes exceeds %d-route limit", maxRoutes)
		}
		if !validKey(route) {
			return nil, errors.New("allowed_indexes entries must be stable route IDs")
		}
		if _, exists := knownRoutes[route]; !exists {
			return nil, fmt.Errorf("allowed_indexes route %q is not declared", route)
		}

		var indexesRaw json.RawMessage
		if err := decoder.Decode(&indexesRaw); err != nil {
			return nil, fmt.Errorf("invalid indexes for route %q: %w", route, err)
		}
		indexes, err := parseKeyArray("allowed_indexes indexes", indexesRaw, maxAllowedIndexesPerRoute, false)
		if err != nil {
			return nil, err
		}
		if len(indexes) < 2 {
			return nil, fmt.Errorf("allowed_indexes for route %q must contain at least two indexes", route)
		}
		for _, index := range indexes {
			if index == "unknown" {
				return nil, fmt.Errorf("allowed_indexes index for route %q cannot be %q", route, index)
			}
		}
		total += len(indexes)
		if total > maxAllowedIndexEntries {
			return nil, fmt.Errorf("allowed_indexes exceeds %d-index limit", maxAllowedIndexEntries)
		}
		sort.Strings(indexes)
		allowed[route] = indexes
	}

	closeToken, err := decoder.Token()
	if err != nil {
		return nil, fmt.Errorf("invalid allowed_indexes object: %w", err)
	}
	close, ok := closeToken.(json.Delim)
	if !ok || close != '}' {
		return nil, errors.New("allowed_indexes must end with an object brace")
	}
	if len(allowed) == 0 {
		return nil, errors.New("allowed_indexes must contain at least one route")
	}
	var trailing json.RawMessage
	if err := decoder.Decode(&trailing); !errors.Is(err, io.EOF) {
		return nil, errors.New("unexpected trailing JSON in allowed_indexes")
	}
	return allowed, nil
}

func parseControlRoutes(raw []byte, controls, routes []string) (map[string]string, error) {
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) < 2 || trimmed[0] != '{' {
		return nil, errors.New("control_routes must be an object")
	}

	knownControls := make(map[string]struct{}, len(controls))
	for _, control := range controls {
		knownControls[control] = struct{}{}
	}
	knownRoutes := make(map[string]struct{}, len(routes))
	for _, route := range routes {
		knownRoutes[route] = struct{}{}
	}

	decoder := json.NewDecoder(bytes.NewReader(trimmed))
	token, err := decoder.Token()
	if err != nil {
		return nil, fmt.Errorf("invalid control_routes object: %w", err)
	}
	open, ok := token.(json.Delim)
	if !ok || open != '{' {
		return nil, errors.New("control_routes must be an object")
	}

	controlRoutes := make(map[string]string)
	for decoder.More() {
		keyToken, err := decoder.Token()
		if err != nil {
			return nil, fmt.Errorf("invalid control_routes entry: %w", err)
		}
		control, ok := keyToken.(string)
		if !ok {
			return nil, errors.New("control_routes field name must be a string")
		}
		if _, duplicate := controlRoutes[control]; duplicate {
			return nil, fmt.Errorf("control_routes contains duplicate control %q", control)
		}
		if len(controlRoutes) >= maxControls {
			return nil, fmt.Errorf("control_routes exceeds %d-item limit", maxControls)
		}
		if !validKey(control) {
			return nil, errors.New("control_routes entries must be stable control IDs")
		}
		if _, exists := knownControls[control]; !exists {
			return nil, fmt.Errorf("control_routes control %q is not declared", control)
		}

		var routeRaw json.RawMessage
		if err := decoder.Decode(&routeRaw); err != nil {
			return nil, fmt.Errorf("invalid route for control %q: %w", control, err)
		}
		route, err := requiredStringRaw(routeRaw, "control_routes route")
		if err != nil {
			return nil, err
		}
		if !validKey(route) {
			return nil, fmt.Errorf("control_routes route for control %q must be a stable key", control)
		}
		if _, exists := knownRoutes[route]; !exists {
			return nil, fmt.Errorf("control_routes route %q for control %q is not declared", route, control)
		}
		controlRoutes[control] = route
	}

	closeToken, err := decoder.Token()
	if err != nil {
		return nil, fmt.Errorf("invalid control_routes object: %w", err)
	}
	close, ok := closeToken.(json.Delim)
	if !ok || close != '}' {
		return nil, errors.New("control_routes must end with an object brace")
	}
	var trailing json.RawMessage
	if err := decoder.Decode(&trailing); !errors.Is(err, io.EOF) {
		return nil, errors.New("unexpected trailing JSON in control_routes")
	}
	return controlRoutes, nil
}

func parseRouteIndexes(raw []byte, routes []string) (map[string]string, error) {
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) < 2 || trimmed[0] != '{' {
		return nil, errors.New("route_indexes must be an object")
	}

	knownRoutes := make(map[string]struct{}, len(routes))
	for _, route := range routes {
		knownRoutes[route] = struct{}{}
	}

	decoder := json.NewDecoder(bytes.NewReader(trimmed))
	token, err := decoder.Token()
	if err != nil {
		return nil, fmt.Errorf("invalid route_indexes object: %w", err)
	}
	open, ok := token.(json.Delim)
	if !ok || open != '{' {
		return nil, errors.New("route_indexes must be an object")
	}

	routeIndexes := make(map[string]string)
	for decoder.More() {
		keyToken, err := decoder.Token()
		if err != nil {
			return nil, fmt.Errorf("invalid route_indexes entry: %w", err)
		}
		route, ok := keyToken.(string)
		if !ok {
			return nil, errors.New("route_indexes field name must be a string")
		}
		if _, duplicate := routeIndexes[route]; duplicate {
			return nil, fmt.Errorf("route_indexes contains duplicate route %q", route)
		}
		if len(routeIndexes) >= maxRoutes {
			return nil, fmt.Errorf("route_indexes exceeds %d-item limit", maxRoutes)
		}
		if !validKey(route) {
			return nil, errors.New("route_indexes entries must be stable route IDs")
		}
		if _, exists := knownRoutes[route]; !exists {
			return nil, fmt.Errorf("route_indexes route %q is not declared", route)
		}

		var indexRaw json.RawMessage
		if err := decoder.Decode(&indexRaw); err != nil {
			return nil, fmt.Errorf("invalid index for route %q: %w", route, err)
		}
		index, err := requiredStringRaw(indexRaw, "route_indexes index")
		if err != nil {
			return nil, err
		}
		if !validKey(index) {
			return nil, fmt.Errorf("route_indexes index for route %q must be a stable key", route)
		}
		if index == "unknown" {
			return nil, fmt.Errorf("route_indexes index for route %q cannot be %q", route, index)
		}
		routeIndexes[route] = index
	}

	closeToken, err := decoder.Token()
	if err != nil {
		return nil, fmt.Errorf("invalid route_indexes object: %w", err)
	}
	close, ok := closeToken.(json.Delim)
	if !ok || close != '}' {
		return nil, errors.New("route_indexes must end with an object brace")
	}
	var trailing json.RawMessage
	if err := decoder.Decode(&trailing); !errors.Is(err, io.EOF) {
		return nil, errors.New("unexpected trailing JSON in route_indexes")
	}
	return routeIndexes, nil
}

func parseQuery(line []byte) (query, error) {
	fields, err := parseObject(line, "id", "route", "index", "status", "inspected", "families", "recovered")
	if err != nil {
		return query{}, err
	}
	var item query
	if item.id, err = requiredKey(fields, "id"); err != nil {
		return query{}, err
	}
	if item.route, err = requiredKey(fields, "route"); err != nil {
		return query{}, err
	}
	if item.index, err = requiredKey(fields, "index"); err != nil {
		return query{}, err
	}
	if item.status, err = requiredString(fields, "status"); err != nil {
		return query{}, err
	}
	if item.status != "ok" && item.status != "partial" && item.status != "failed" {
		return query{}, fmt.Errorf("status must be ok, partial, or failed")
	}
	inspectedRaw, exists := fields["inspected"]
	if !exists {
		return query{}, errors.New("inspected is required")
	}
	if item.inspected, err = parseInspected(inspectedRaw); err != nil {
		return query{}, err
	}
	item.families = []string{}
	if familiesRaw, exists := fields["families"]; exists {
		item.families, err = parseKeyArray("families", familiesRaw, maxListItems, false)
		if err != nil {
			return query{}, err
		}
	}
	item.recovered = []string{}
	if recoveredRaw, exists := fields["recovered"]; exists {
		item.recovered, err = parseKeyArray("recovered", recoveredRaw, maxListItems, false)
		if err != nil {
			return query{}, err
		}
	}

	if int64(len(item.families)) > item.inspected {
		return query{}, errors.New("families cannot exceed inspected records")
	}
	if item.inspected == 0 && len(item.recovered) > 0 {
		return query{}, errors.New("recovered controls require inspected records")
	}
	if len(item.recovered) > 0 && len(item.families) == 0 {
		return query{}, errors.New("recovered controls require at least one artifact family")
	}
	if item.status == "failed" && (item.inspected != 0 || len(item.families) > 0 || len(item.recovered) > 0) {
		return query{}, errors.New("failed queries cannot contain observations")
	}
	return item, nil
}

func parseObject(line []byte, allowed ...string) (map[string]json.RawMessage, error) {
	decoder := json.NewDecoder(bytes.NewReader(line))
	token, err := decoder.Token()
	if err != nil {
		return nil, fmt.Errorf("invalid JSON object: %w", err)
	}
	open, ok := token.(json.Delim)
	if !ok || open != '{' {
		return nil, errors.New("record must be a JSON object")
	}

	known := make(map[string]struct{}, len(allowed))
	for _, key := range allowed {
		known[key] = struct{}{}
	}
	fields := make(map[string]json.RawMessage, len(allowed))
	for decoder.More() {
		keyToken, err := decoder.Token()
		if err != nil {
			return nil, fmt.Errorf("invalid JSON field: %w", err)
		}
		key, ok := keyToken.(string)
		if !ok {
			return nil, errors.New("object field name must be a string")
		}
		if _, duplicate := fields[key]; duplicate {
			return nil, fmt.Errorf("duplicate JSON field %q", key)
		}
		if _, exists := known[key]; !exists {
			return nil, fmt.Errorf("unexpected field %q", key)
		}
		var value json.RawMessage
		if err := decoder.Decode(&value); err != nil {
			return nil, fmt.Errorf("invalid value for field %q: %w", key, err)
		}
		fields[key] = value
	}
	closeToken, err := decoder.Token()
	if err != nil {
		return nil, fmt.Errorf("invalid JSON object: %w", err)
	}
	close, ok := closeToken.(json.Delim)
	if !ok || close != '}' {
		return nil, errors.New("record must end with an object brace")
	}
	var trailing json.RawMessage
	if err := decoder.Decode(&trailing); !errors.Is(err, io.EOF) {
		return nil, errors.New("unexpected trailing JSON or garbage")
	}
	return fields, nil
}

func requiredKey(fields map[string]json.RawMessage, name string) (string, error) {
	value, err := requiredString(fields, name)
	if err != nil {
		return "", err
	}
	if !validKey(value) {
		return "", fmt.Errorf("%s must be a stable key", name)
	}
	return value, nil
}

func requiredString(fields map[string]json.RawMessage, name string) (string, error) {
	raw, exists := fields[name]
	if !exists {
		return "", fmt.Errorf("%s is required", name)
	}
	return requiredStringRaw(raw, name)
}

func requiredStringRaw(raw []byte, name string) (string, error) {
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) < 2 || trimmed[0] != '"' {
		return "", fmt.Errorf("%s must be a string", name)
	}
	var value string
	if err := json.Unmarshal(trimmed, &value); err != nil {
		return "", fmt.Errorf("%s must be a string: %w", name, err)
	}
	if value == "" {
		return "", fmt.Errorf("%s must not be empty", name)
	}
	return value, nil
}

func parseKeyArray(name string, raw []byte, limit int, requireOne bool) ([]string, error) {
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) < 2 || trimmed[0] != '[' {
		return nil, fmt.Errorf("%s must be an array", name)
	}
	var values []string
	if err := json.Unmarshal(trimmed, &values); err != nil {
		return nil, fmt.Errorf("%s must be an array of stable keys: %w", name, err)
	}
	if requireOne && len(values) == 0 {
		return nil, errors.New("routes must contain at least one route")
	}
	if len(values) > limit {
		return nil, fmt.Errorf("%s exceeds %d-item limit", name, limit)
	}
	seen := make(map[string]struct{}, len(values))
	for _, value := range values {
		if !validKey(value) {
			return nil, fmt.Errorf("%s entries must be stable keys", name)
		}
		if _, exists := seen[value]; exists {
			return nil, fmt.Errorf("%s contains duplicate key %q", name, value)
		}
		seen[value] = struct{}{}
	}
	return values, nil
}

func parseInspected(raw []byte) (int64, error) {
	trimmed := bytes.TrimSpace(raw)
	var value int64
	if len(trimmed) == 0 || trimmed[0] == 'n' || trimmed[0] == '"' || trimmed[0] == '[' || trimmed[0] == '{' || trimmed[0] == 't' || trimmed[0] == 'f' {
		return 0, errors.New("inspected must be a nonnegative integer")
	}
	if err := json.Unmarshal(trimmed, &value); err != nil {
		return 0, errors.New("inspected must be a nonnegative integer")
	}
	if value < 0 {
		return 0, errors.New("inspected must be a nonnegative integer")
	}
	if value > maxInspected {
		return 0, fmt.Errorf("inspected exceeds %d-record limit", maxInspected)
	}
	return value, nil
}

func validKey(value string) bool {
	if len(value) == 0 || len(value) > maxKeyBytes {
		return false
	}
	for index := 0; index < len(value); index++ {
		character := value[index]
		letterOrDigit := character >= 'a' && character <= 'z' || character >= 'A' && character <= 'Z' || character >= '0' && character <= '9'
		if index == 0 {
			if !letterOrDigit {
				return false
			}
			continue
		}
		if !letterOrDigit && character != '.' && character != '_' && character != ':' && character != '-' {
			return false
		}
	}
	return true
}

func containsKey(values []string, wanted string) bool {
	for _, value := range values {
		if value == wanted {
			return true
		}
	}
	return false
}

func summarize(declared header, queries []query) result {
	out := result{
		CompletedQueries:       []string{},
		PartialQueries:         []string{},
		FailedQueries:          []string{},
		EmptySuccessfulScreens: []string{},
		MissingCompleteRoutes:  []string{},
		MissedControls:         []string{},
		IndexesAttempted:       []string{},
		IndexesWithEvidence:    []string{},
		ArtifactFamilies:       []string{},
		RepeatedFamilies:       []string{},
	}
	completeRoutes := make(map[string]struct{}, len(declared.routes))
	indexesAttempted := make(map[string]struct{})
	indexesWithEvidence := make(map[string]struct{})
	families := make(map[string]struct{})
	familyQueryCounts := make(map[string]int)
	recoveredControls := make(map[string]struct{})
	offIndexQueries := make(map[string]struct{})

	for _, item := range queries {
		expectedIndex, pinned := declared.routeIndexes[item.route]
		allowed, finite := declared.allowedIndexes[item.route]
		allowedIndex := !finite || containsKey(allowed, item.index)
		offIndex := pinned && item.index != expectedIndex || !allowedIndex
		if offIndex {
			offIndexQueries[item.id] = struct{}{}
		}
		indexesAttempted[item.index] = struct{}{}
		if item.index == "unknown" {
			out.UnknownIndexQueries = append(out.UnknownIndexQueries, item.id)
		}
		switch item.status {
		case "ok":
			out.CompletedQueries = append(out.CompletedQueries, item.id)
			if !offIndex && allowedIndex {
				completeRoutes[item.route] = struct{}{}
			}
			if item.inspected == 0 {
				out.EmptySuccessfulScreens = append(out.EmptySuccessfulScreens, item.id)
			}
		case "partial":
			out.PartialQueries = append(out.PartialQueries, item.id)
		case "failed":
			out.FailedQueries = append(out.FailedQueries, item.id)
		}
		if len(item.families) > 0 && item.index != "unknown" {
			indexesWithEvidence[item.index] = struct{}{}
		}
		for _, family := range item.families {
			families[family] = struct{}{}
			familyQueryCounts[family]++
		}
		receipt := controlReceipt{Query: item.id, Route: item.route, Index: item.index, Status: item.status}
		for _, control := range item.recovered {
			accepted := true
			if route, scoped := declared.controlRoutes[control]; scoped {
				if route != item.route {
					out.OffRouteRecoveries = append(out.OffRouteRecoveries, offRouteRecovery{Query: item.id, Control: control})
					accepted = false
				}
				if expectedIndex, pinned := declared.routeIndexes[route]; accepted && pinned && item.index != expectedIndex {
					accepted = false
				}
				if allowed, finite := declared.allowedIndexes[route]; accepted && finite && !containsKey(allowed, item.index) {
					accepted = false
				}
				if accepted && item.status != "ok" && item.status != "partial" {
					accepted = false
				}
			}
			if accepted {
				recoveredControls[control] = struct{}{}
				receipt.Accepted = append(receipt.Accepted, control)
			} else {
				receipt.Rejected = append(receipt.Rejected, control)
			}
		}
		if len(item.recovered) > 0 {
			sort.Strings(receipt.Accepted)
			sort.Strings(receipt.Rejected)
			out.ControlReceipts = append(out.ControlReceipts, receipt)
		}
	}

	for _, route := range declared.routes {
		if _, exists := completeRoutes[route]; !exists {
			out.MissingCompleteRoutes = append(out.MissingCompleteRoutes, route)
		}
	}
	for _, control := range declared.controls {
		if _, exists := recoveredControls[control]; !exists {
			out.MissedControls = append(out.MissedControls, control)
		}
	}
	out.IndexesAttempted = sortedKeys(indexesAttempted)
	out.IndexesWithEvidence = sortedKeys(indexesWithEvidence)
	sort.Strings(out.UnknownIndexQueries)
	if len(offIndexQueries) > 0 {
		out.OffIndexQueries = sortedKeys(offIndexQueries)
	}
	out.ArtifactFamilies = sortedKeys(families)
	for family, count := range familyQueryCounts {
		if count > 1 {
			out.RepeatedFamilies = append(out.RepeatedFamilies, family)
		}
	}
	sort.Strings(out.CompletedQueries)
	sort.Strings(out.PartialQueries)
	sort.Strings(out.FailedQueries)
	sort.Strings(out.EmptySuccessfulScreens)
	sort.Strings(out.MissingCompleteRoutes)
	sort.Strings(out.MissedControls)
	sort.Strings(out.RepeatedFamilies)
	sort.Slice(out.OffRouteRecoveries, func(i, j int) bool {
		if out.OffRouteRecoveries[i].Query != out.OffRouteRecoveries[j].Query {
			return out.OffRouteRecoveries[i].Query < out.OffRouteRecoveries[j].Query
		}
		return out.OffRouteRecoveries[i].Control < out.OffRouteRecoveries[j].Control
	})
	sort.Slice(out.ControlReceipts, func(i, j int) bool {
		return out.ControlReceipts[i].Query < out.ControlReceipts[j].Query
	})
	if declared.distinctRoutes != nil {
		if declared.allowedIndexes != nil {
			if declared.distinctControls != nil {
				out.DistinctIndexCheck = checkDistinctIndexesWithControlsAndAllowed(declared.distinctRoutes, declared.routeIndexes, declared.allowedIndexes, queries, declared.distinctControls, declared.controlRoutes)
			} else {
				out.DistinctIndexCheck = checkDistinctIndexesWithAllowed(declared.distinctRoutes, declared.routeIndexes, declared.allowedIndexes, queries)
			}
		} else if declared.distinctControls != nil {
			out.DistinctIndexCheck = checkDistinctIndexesWithControls(declared.distinctRoutes, declared.routeIndexes, queries, declared.distinctControls, declared.controlRoutes)
		} else {
			out.DistinctIndexCheck = checkDistinctIndexes(declared.distinctRoutes, declared.routeIndexes, queries)
		}
	}
	return out
}

func checkDistinctIndexes(routes []string, routeIndexes map[string]string, queries []query) *distinctIndexCheck {
	return checkDistinctIndexesFiltered(routes, routeIndexes, queries, nil)
}

func checkDistinctIndexesWithAllowed(routes []string, routeIndexes map[string]string, allowedIndexes map[string][]string, queries []query) *distinctIndexCheck {
	return checkDistinctIndexesFilteredWithAllowed(routes, routeIndexes, allowedIndexes, queries, nil)
}

func checkDistinctIndexesWithControls(routes []string, routeIndexes map[string]string, queries []query, distinctControls []string, controlRoutes map[string]string) *distinctIndexCheck {
	requiredByRoute := make(map[string]map[string]struct{}, len(routes))
	for _, route := range routes {
		requiredByRoute[route] = make(map[string]struct{})
	}
	for _, control := range distinctControls {
		route := controlRoutes[control]
		requiredByRoute[route][control] = struct{}{}
	}
	return checkDistinctIndexesFiltered(routes, routeIndexes, queries, requiredByRoute)
}

func checkDistinctIndexesWithControlsAndAllowed(routes []string, routeIndexes map[string]string, allowedIndexes map[string][]string, queries []query, distinctControls []string, controlRoutes map[string]string) *distinctIndexCheck {
	requiredByRoute := make(map[string]map[string]struct{}, len(routes))
	for _, route := range routes {
		requiredByRoute[route] = make(map[string]struct{})
	}
	for _, control := range distinctControls {
		route := controlRoutes[control]
		requiredByRoute[route][control] = struct{}{}
	}
	return checkDistinctIndexesFilteredWithAllowed(routes, routeIndexes, allowedIndexes, queries, requiredByRoute)
}

func checkDistinctIndexesFiltered(routes []string, routeIndexes map[string]string, queries []query, requiredByRoute map[string]map[string]struct{}) *distinctIndexCheck {
	return checkDistinctIndexesFilteredWithAllowed(routes, routeIndexes, nil, queries, requiredByRoute)
}

func checkDistinctIndexesFilteredWithAllowed(routes []string, routeIndexes map[string]string, allowedIndexes map[string][]string, queries []query, requiredByRoute map[string]map[string]struct{}) *distinctIndexCheck {
	edges := make(map[string]map[string]struct{}, len(routes))
	witnessesByEdge := make(map[string]map[string]string, len(routes))
	for _, route := range routes {
		edges[route] = make(map[string]struct{})
		witnessesByEdge[route] = make(map[string]string)
	}
	for _, item := range queries {
		indexes, requested := edges[item.route]
		if !requested || item.status != "ok" || item.index == "unknown" {
			continue
		}
		if expectedIndex, pinned := routeIndexes[item.route]; pinned && item.index != expectedIndex {
			continue
		}
		if allowed, finite := allowedIndexes[item.route]; finite && !containsKey(allowed, item.index) {
			continue
		}
		if required, filtered := requiredByRoute[item.route]; filtered {
			accepted := make(map[string]struct{}, len(item.recovered))
			for _, control := range item.recovered {
				accepted[control] = struct{}{}
			}
			qualifies := true
			for control := range required {
				if _, exists := accepted[control]; !exists {
					qualifies = false
					break
				}
			}
			if !qualifies {
				continue
			}
		}
		indexes[item.index] = struct{}{}
		if requiredByRoute != nil {
			if witnessesByEdge[item.route][item.index] == "" || item.id < witnessesByEdge[item.route][item.index] {
				witnessesByEdge[item.route][item.index] = item.id
			}
		}
	}

	sortedRoutes := make([]string, 0, len(edges))
	indexKeys := make(map[string][]string, len(edges))
	for route, indexes := range edges {
		sortedRoutes = append(sortedRoutes, route)
		indexKeys[route] = sortedKeys(indexes)
	}
	sort.Strings(sortedRoutes)

	indexToRoute := make(map[string]string, len(sortedRoutes))
	var augment func(string, map[string]struct{}) bool
	augment = func(route string, seen map[string]struct{}) bool {
		for _, index := range indexKeys[route] {
			if _, visited := seen[index]; visited {
				continue
			}
			seen[index] = struct{}{}
			previous, occupied := indexToRoute[index]
			if !occupied || augment(previous, seen) {
				indexToRoute[index] = route
				return true
			}
		}
		return false
	}
	for _, route := range sortedRoutes {
		augment(route, make(map[string]struct{}, len(sortedRoutes)))
	}

	assignments := make(map[string]string, len(indexToRoute))
	for index, route := range indexToRoute {
		assignments[route] = index
	}
	unmatched := make([]string, 0, len(sortedRoutes)-len(assignments))
	for _, route := range sortedRoutes {
		if _, assigned := assignments[route]; !assigned {
			unmatched = append(unmatched, route)
		}
	}
	// An extra database can help a matched route too. Follow alternating
	// paths from every unmatched route to find which assignments can move.
	reachable := make(map[string]bool, len(sortedRoutes))
	queue := append([]string(nil), unmatched...)
	for _, route := range unmatched {
		reachable[route] = true
	}
	for i := 0; i < len(queue); i++ {
		for _, index := range indexKeys[queue[i]] {
			if owner, ok := indexToRoute[index]; ok && !reachable[owner] {
				reachable[owner] = true
				queue = append(queue, owner)
			}
		}
	}
	var expandable []string
	for _, route := range sortedRoutes {
		_, pinned := routeIndexes[route]
		_, finite := allowedIndexes[route]
		if reachable[route] && !pinned && !finite {
			expandable = append(expandable, route)
		}
	}
	var witnessQueries *map[string]string
	if requiredByRoute != nil {
		assignedWitnesses := make(map[string]string, len(assignments))
		for route, index := range assignments {
			assignedWitnesses[route] = witnessesByEdge[route][index]
		}
		witnessQueries = &assignedWitnesses
	}

	// A missing pinned edge increases the maximum matching exactly when it can
	// connect an unmatched route's alternating-reachable region to an index
	// that can reach a free index. Compute the latter region once by traversing
	// the alternating graph backwards from every free index.
	routesByIndex := make(map[string][]string)
	allIndexes := make(map[string]struct{})
	for _, route := range sortedRoutes {
		for _, index := range indexKeys[route] {
			routesByIndex[index] = append(routesByIndex[index], route)
			allIndexes[index] = struct{}{}
		}
	}
	canReachFreeIndex := make(map[string]bool, len(allIndexes))
	canReachFreeRoute := make(map[string]bool, len(sortedRoutes))
	freeIndexes := make([]string, 0, len(allIndexes)-len(indexToRoute))
	for index := range allIndexes {
		if _, matched := indexToRoute[index]; !matched {
			canReachFreeIndex[index] = true
			freeIndexes = append(freeIndexes, index)
		}
	}
	sort.Strings(freeIndexes)
	for i := 0; i < len(freeIndexes); i++ {
		index := freeIndexes[i]
		for _, route := range routesByIndex[index] {
			if matchedIndex, matched := assignments[route]; matched && matchedIndex == index {
				continue
			}
			if canReachFreeRoute[route] {
				continue
			}
			canReachFreeRoute[route] = true
			if matchedIndex, matched := assignments[route]; matched && !canReachFreeIndex[matchedIndex] {
				canReachFreeIndex[matchedIndex] = true
				freeIndexes = append(freeIndexes, matchedIndex)
			}
		}
	}
	improvingPins := make(map[string]string)
	for _, route := range sortedRoutes {
		pinnedIndex, pinned := routeIndexes[route]
		if !pinned {
			continue
		}
		if _, exists := edges[route][pinnedIndex]; exists || !reachable[route] {
			continue
		}
		_, occupied := indexToRoute[pinnedIndex]
		if !occupied || canReachFreeIndex[pinnedIndex] {
			improvingPins[route] = pinnedIndex
		}
	}
	var improvingIndexes map[string][]string
	if len(allowedIndexes) > 0 {
		improvingIndexes = make(map[string][]string)
		for _, route := range sortedRoutes {
			allowed, finite := allowedIndexes[route]
			if !finite || !reachable[route] {
				continue
			}
			indexes := append([]string(nil), allowed...)
			sort.Strings(indexes)
			for _, index := range indexes {
				if _, exists := edges[route][index]; exists {
					continue
				}
				_, occupied := indexToRoute[index]
				if !occupied || canReachFreeIndex[index] {
					improvingIndexes[route] = append(improvingIndexes[route], index)
				}
			}
			if len(improvingIndexes[route]) == 0 {
				delete(improvingIndexes, route)
			}
		}
		if len(improvingIndexes) == 0 {
			improvingIndexes = nil
		}
	}
	return &distinctIndexCheck{
		Satisfied:        len(unmatched) == 0,
		Assignments:      assignments,
		UnmatchedRoutes:  unmatched,
		ExpandableRoutes: expandable,
		ImprovingPins:    improvingPins,
		WitnessQueries:   witnessQueries,
		ImprovingIndexes: improvingIndexes,
	}
}

func sortedKeys(values map[string]struct{}) []string {
	keys := make([]string, 0, len(values))
	for key := range values {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	return keys
}

// A matching observation can establish a lead even when the wider search
// is incomplete. No search result establishes global absence.
func familyFinding(out result) string {
	for _, hit := range out.FamilyReceipt.Observations {
		if hit.Eligible {
			return "observed"
		}
	}
	if len(out.FamilyReceipt.Observations) > 0 || len(out.PartialQueries)+len(out.FailedQueries)+len(out.MissingCompleteRoutes)+len(out.MissedControls)+len(out.UnknownIndexQueries)+len(out.OffIndexQueries)+len(out.OffRouteRecoveries) > 0 || (out.DistinctIndexCheck != nil && !out.DistinctIndexCheck.Satisfied) {
		return "hold"
	}
	return "no_logged_match"
}
