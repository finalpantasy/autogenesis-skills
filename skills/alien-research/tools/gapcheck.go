package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/netip"
	"net/url"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"unicode/utf8"
)

const (
	maxInputBytes  = 1 << 20
	maxLineBytes   = 16 << 10
	maxRecords     = 2000
	maxPairChecks  = 100000
	maxOutputPairs = 20000
	maxOutputBytes = 8 << 20
	maxKeyBytes    = 128
	maxURLBytes    = 4096
	maxNoteBytes   = 4096
	usage          = "usage: gapcheck - | <jsonl-file>"
)

var errOutputLimit = errors.New("encoded output exceeds limit")

type record struct {
	kind   string
	id     string
	job    string
	method string
	bridge string
	url    string
	note   string
}

type pairKey struct {
	job    string
	method string
}

type pairEvidence struct {
	Job       string           `json:"job"`
	Method    string           `json:"method"`
	NeedIDs   []string         `json:"need_ids"`
	MethodIDs []string         `json:"method_ids"`
	Bridges   []bridgeEvidence `json:"bridges"`
}

type directMatch struct {
	Job            string           `json:"job"`
	Method         string           `json:"method"`
	NeedIDs        []string         `json:"need_ids"`
	MethodIDs      []string         `json:"method_ids"`
	Bridges        []bridgeEvidence `json:"bridges"`
	Suppressions   []suppression    `json:"suppressions,omitempty"`
	ReviewRequired bool             `json:"review_required,omitempty"`
}

type bridgeEvidence struct {
	Bridge    string   `json:"bridge"`
	NeedIDs   []string `json:"need_ids"`
	MethodIDs []string `json:"method_ids"`
}

type suppression struct {
	Kind string `json:"kind"`
	ID   string `json:"id"`
}

type suppressedPair struct {
	Job            string           `json:"job"`
	Method         string           `json:"method"`
	NeedIDs        []string         `json:"need_ids"`
	MethodIDs      []string         `json:"method_ids"`
	Bridges        []bridgeEvidence `json:"bridges"`
	Suppressions   []suppression    `json:"suppressions"`
	ReviewRequired bool             `json:"review_required,omitempty"`
}

type orphanSuppressionGroup struct {
	Job            string        `json:"job"`
	Method         string        `json:"method"`
	Reason         string        `json:"reason"`
	Suppressions   []suppression `json:"suppressions"`
	ReviewRequired bool          `json:"review_required,omitempty"`
}

type result struct {
	Questions          []pairEvidence           `json:"questions"`
	Suppressed         []suppressedPair         `json:"suppressed"`
	OrphanSuppressions []orphanSuppressionGroup `json:"orphan_suppressions"`
	DirectMatches      []directMatch            `json:"direct_matches,omitempty"`
}

type bridgeGroup struct {
	needs   []record
	methods []record
}

type pairSets struct {
	needs   map[string]struct{}
	methods map[string]struct{}
	bridges map[string]*bridgePairSets
}

type bridgePairSets struct {
	needs   map[string]struct{}
	methods map[string]struct{}
}

func main() {
	os.Exit(run(os.Args[1:], os.Stdin, os.Stdout, os.Stderr))
}

func run(args []string, stdin io.Reader, stdout, stderr io.Writer) int {
	checkRetiredIDs := false
	if len(args) == 2 {
		if args[0] != "--check-retired" || args[1] != "-" {
			fmt.Fprintln(stderr, usage)
			return 2
		}
		checkRetiredIDs = true
	} else if len(args) != 1 || args[0] == "--check-retired" {
		fmt.Fprintln(stderr, usage)
		return 2
	}

	input := stdin
	if !checkRetiredIDs && args[0] != "-" {
		if isObviousNetworkPath(args[0]) {
			fmt.Fprintln(stderr, "gapcheck: network paths are not accepted")
			return 1
		}
		info, err := os.Lstat(args[0])
		if err != nil {
			fmt.Fprintf(stderr, "gapcheck: cannot inspect input: %v\n", err)
			return 1
		}
		if !info.Mode().IsRegular() {
			fmt.Fprintln(stderr, "gapcheck: input must be a regular file")
			return 1
		}
		file, err := os.Open(args[0])
		if err != nil {
			fmt.Fprintf(stderr, "gapcheck: cannot open input: %v\n", err)
			return 1
		}
		defer file.Close()
		openedInfo, err := file.Stat()
		if err != nil || !openedInfo.Mode().IsRegular() {
			fmt.Fprintln(stderr, "gapcheck: input must be a regular file")
			return 1
		}
		input = file
	}

	data, err := io.ReadAll(io.LimitReader(input, maxInputBytes+1))
	if err != nil {
		fmt.Fprintf(stderr, "gapcheck: cannot read input: %v\n", err)
		return 1
	}
	if len(data) > maxInputBytes {
		fmt.Fprintf(stderr, "gapcheck: input exceeds %d-byte limit\n", maxInputBytes)
		return 1
	}

	var out result
	if checkRetiredIDs {
		out, err = checkRetired(data)
	} else {
		out, err = check(data)
	}
	if err != nil {
		fmt.Fprintf(stderr, "gapcheck: %v\n", err)
		return 1
	}

	encoded, err := encodeResult(out)
	if errors.Is(err, errOutputLimit) {
		fmt.Fprintf(stderr, "gapcheck: output exceeds %d-byte limit (8 MiB)\n", maxOutputBytes)
		return 1
	}
	if err != nil {
		fmt.Fprintf(stderr, "gapcheck: cannot encode result: %v\n", err)
		return 1
	}
	if _, err := stdout.Write(encoded); err != nil {
		fmt.Fprintf(stderr, "gapcheck: cannot write result: %v\n", err)
		return 1
	}
	return 0
}

func check(data []byte) (result, error) {
	records, err := parseRecords(data)
	if err != nil {
		return result{}, err
	}
	return buildResult(records)
}

func checkRetired(data []byte) (result, error) {
	retiredIDs, recordsData, err := parseRetiredHeader(data)
	if err != nil {
		return result{}, fmt.Errorf("retired ID header: %w", err)
	}
	records, err := parseRecords(recordsData)
	if err != nil {
		return result{}, fmt.Errorf("evidence map: %w", err)
	}

	activeRetiredIDs := make(map[string]struct{})
	for _, item := range records {
		if _, retired := retiredIDs[item.id]; retired {
			activeRetiredIDs[item.id] = struct{}{}
		}
	}
	if len(activeRetiredIDs) > 0 {
		ids := make([]string, 0, len(activeRetiredIDs))
		for id := range activeRetiredIDs {
			ids = append(ids, id)
		}
		sort.Strings(ids)
		return result{}, fmt.Errorf("retired evidence IDs still active: %s", strings.Join(ids, ", "))
	}
	return buildResult(records)
}

func parseRetiredHeader(data []byte) (map[string]struct{}, []byte, error) {
	headerEnd := bytes.IndexByte(data, '\n')
	if headerEnd < 0 {
		return nil, nil, errors.New("line 1: retired evidence ID header must be followed by LF")
	}
	header := data[:headerEnd]
	if len(header) > 0 && header[len(header)-1] == '\r' {
		header = header[:len(header)-1]
	}
	if len(header) > maxLineBytes {
		return nil, nil, fmt.Errorf("line 1: retired evidence ID header exceeds %d-byte limit", maxLineBytes)
	}
	if !utf8.Valid(header) {
		return nil, nil, errors.New("line 1: retired evidence ID header is not valid UTF-8")
	}
	if err := rejectUnpairedSurrogateEscapes(header); err != nil {
		return nil, nil, fmt.Errorf("line 1: %w", err)
	}

	var ids []string
	if err := json.Unmarshal(header, &ids); err != nil {
		return nil, nil, fmt.Errorf("line 1: invalid retired evidence ID array: %w", err)
	}
	if ids == nil {
		return nil, nil, errors.New("line 1: retired evidence IDs must be a non-null JSON array")
	}
	if len(ids) > maxRecords {
		return nil, nil, fmt.Errorf("line 1: retired evidence ID limit %d exceeded", maxRecords)
	}
	retiredIDs := make(map[string]struct{}, len(ids))
	for _, id := range ids {
		if !validKey(id) {
			return nil, nil, fmt.Errorf("line 1: retired evidence ID %q must be a stable key", id)
		}
		if _, duplicate := retiredIDs[id]; duplicate {
			return nil, nil, fmt.Errorf("line 1: duplicate retired evidence ID %q", id)
		}
		retiredIDs[id] = struct{}{}
	}
	return retiredIDs, data[headerEnd+1:], nil
}

func encodeResult(out result) ([]byte, error) {
	var encoded bytes.Buffer
	if err := appendOutputString(&encoded, `{"questions":[`); err != nil {
		return nil, err
	}
	for index, pair := range out.Questions {
		if index > 0 {
			if err := appendOutputString(&encoded, ","); err != nil {
				return nil, err
			}
		}
		if err := appendOutputJSON(&encoded, pair); err != nil {
			return nil, err
		}
	}
	if err := appendOutputString(&encoded, `],"suppressed":[`); err != nil {
		return nil, err
	}
	for index, pair := range out.Suppressed {
		if index > 0 {
			if err := appendOutputString(&encoded, ","); err != nil {
				return nil, err
			}
		}
		if err := appendOutputJSON(&encoded, pair); err != nil {
			return nil, err
		}
	}
	if err := appendOutputString(&encoded, `],"orphan_suppressions":[`); err != nil {
		return nil, err
	}
	for index, pair := range out.OrphanSuppressions {
		if index > 0 {
			if err := appendOutputString(&encoded, ","); err != nil {
				return nil, err
			}
		}
		if err := appendOutputJSON(&encoded, pair); err != nil {
			return nil, err
		}
	}
	if len(out.DirectMatches) > 0 {
		if err := appendOutputString(&encoded, `],"direct_matches":[`); err != nil {
			return nil, err
		}
		for index, pair := range out.DirectMatches {
			if index > 0 {
				if err := appendOutputString(&encoded, ","); err != nil {
					return nil, err
				}
			}
			if err := appendOutputJSON(&encoded, pair); err != nil {
				return nil, err
			}
		}
	}
	if err := appendOutputString(&encoded, "]}\n"); err != nil {
		return nil, err
	}
	return encoded.Bytes(), nil
}

func appendOutputString(encoded *bytes.Buffer, value string) error {
	if len(value) > maxOutputBytes-encoded.Len() {
		return errOutputLimit
	}
	encoded.WriteString(value)
	return nil
}

func appendOutputJSON(encoded *bytes.Buffer, value any) error {
	data, err := json.Marshal(value)
	if err != nil {
		return err
	}
	if len(data) > maxOutputBytes-encoded.Len() {
		return errOutputLimit
	}
	encoded.Write(data)
	return nil
}

func parseRecords(data []byte) ([]record, error) {
	if len(data) == 0 {
		return nil, errors.New("line 1: empty input; at least one evidence record is required")
	}

	lineCount := bytes.Count(data, []byte{'\n'})
	if data[len(data)-1] != '\n' {
		lineCount++
	}
	if lineCount > maxRecords {
		return nil, fmt.Errorf("line %d: record limit %d exceeded", maxRecords+1, maxRecords)
	}

	lines := bytes.Split(data, []byte{'\n'})
	if data[len(data)-1] == '\n' {
		lines = lines[:len(lines)-1]
	}

	records := make([]record, 0, len(lines))
	firstLineByID := make(map[string]int, len(lines))
	for index, rawLine := range lines {
		lineNumber := index + 1
		if len(rawLine) > 0 && rawLine[len(rawLine)-1] == '\r' {
			rawLine = rawLine[:len(rawLine)-1]
		}
		if len(rawLine) == 0 {
			return nil, fmt.Errorf("line %d: blank JSONL record", lineNumber)
		}
		if len(rawLine) > maxLineBytes {
			return nil, fmt.Errorf("line %d: record exceeds %d-byte limit", lineNumber, maxLineBytes)
		}
		if !utf8.Valid(rawLine) {
			return nil, fmt.Errorf("line %d: record is not valid UTF-8", lineNumber)
		}

		item, err := decodeRecord(rawLine)
		if err != nil {
			return nil, fmt.Errorf("line %d: %w", lineNumber, err)
		}
		if err := validateRecord(item); err != nil {
			return nil, fmt.Errorf("line %d: %w", lineNumber, err)
		}
		if previous, exists := firstLineByID[item.id]; exists {
			return nil, fmt.Errorf("line %d: duplicate id %q (first seen on line %d)", lineNumber, item.id, previous)
		}
		firstLineByID[item.id] = lineNumber
		records = append(records, item)
	}
	return records, nil
}

// encoding/json replaces unpaired UTF-16 surrogate escapes with U+FFFD while
// decoding strings. Reject those escapes first so distinct input stays distinct.
func rejectUnpairedSurrogateEscapes(data []byte) error {
	for i := 0; i < len(data); {
		if data[i] != '"' {
			i++
			continue
		}
		i++
		for i < len(data) {
			if data[i] == '"' {
				i++
				break
			}
			if data[i] != '\\' {
				i++
				continue
			}
			if i+1 >= len(data) {
				return nil
			}
			if data[i+1] != 'u' || i+6 > len(data) {
				i += 2
				continue
			}
			codeUnit, valid := parseJSONCodeUnit(data[i+2 : i+6])
			if !valid {
				i += 2
				continue
			}
			if codeUnit >= 0xDC00 && codeUnit <= 0xDFFF {
				return fmt.Errorf("invalid JSON: unpaired UTF-16 surrogate escape")
			}
			if codeUnit >= 0xD800 && codeUnit <= 0xDBFF {
				lowStart := i + 6
				if lowStart+6 > len(data) || data[lowStart] != '\\' || data[lowStart+1] != 'u' {
					return fmt.Errorf("invalid JSON: unpaired UTF-16 surrogate escape")
				}
				low, valid := parseJSONCodeUnit(data[lowStart+2 : lowStart+6])
				if !valid || low < 0xDC00 || low > 0xDFFF {
					return fmt.Errorf("invalid JSON: unpaired UTF-16 surrogate escape")
				}
				i = lowStart + 6
				continue
			}
			i += 6
		}
	}
	return nil
}

func parseJSONCodeUnit(hex []byte) (uint16, bool) {
	var value uint16
	for _, digit := range hex {
		value <<= 4
		switch {
		case digit >= '0' && digit <= '9':
			value |= uint16(digit - '0')
		case digit >= 'a' && digit <= 'f':
			value |= uint16(digit-'a') + 10
		case digit >= 'A' && digit <= 'F':
			value |= uint16(digit-'A') + 10
		default:
			return 0, false
		}
	}
	return value, true
}

func decodeRecord(line []byte) (record, error) {
	if err := rejectUnpairedSurrogateEscapes(line); err != nil {
		return record{}, err
	}
	decoder := json.NewDecoder(bytes.NewReader(line))
	token, err := decoder.Token()
	if err != nil {
		return record{}, fmt.Errorf("invalid JSON object: %w", err)
	}
	open, ok := token.(json.Delim)
	if !ok || open != '{' {
		return record{}, errors.New("record must be a JSON object")
	}

	var item record
	seen := make(map[string]struct{}, 7)
	for decoder.More() {
		keyToken, err := decoder.Token()
		if err != nil {
			return record{}, fmt.Errorf("invalid JSON field: %w", err)
		}
		key, ok := keyToken.(string)
		if !ok {
			return record{}, errors.New("object field name must be a string")
		}
		if _, duplicate := seen[key]; duplicate {
			return record{}, fmt.Errorf("duplicate JSON field %q", key)
		}
		seen[key] = struct{}{}
		if !isKnownField(key) {
			return record{}, fmt.Errorf("unexpected field %q", key)
		}

		value, err := decoder.Token()
		if err != nil {
			return record{}, fmt.Errorf("invalid value for field %q: %w", key, err)
		}
		text, ok := value.(string)
		if !ok {
			return record{}, fmt.Errorf("field %q must be a string", key)
		}
		if strings.TrimSpace(text) == "" {
			return record{}, fmt.Errorf("field %q must not be empty", key)
		}
		switch key {
		case "kind":
			item.kind = text
		case "id":
			item.id = text
		case "job":
			item.job = text
		case "method":
			item.method = text
		case "bridge":
			item.bridge = text
		case "url":
			item.url = text
		case "note":
			item.note = text
		}
	}

	closeToken, err := decoder.Token()
	if err != nil {
		return record{}, fmt.Errorf("invalid JSON object: %w", err)
	}
	close, ok := closeToken.(json.Delim)
	if !ok || close != '}' {
		return record{}, errors.New("record must end with an object brace")
	}
	var trailing any
	if err := decoder.Decode(&trailing); !errors.Is(err, io.EOF) {
		return record{}, errors.New("unexpected trailing JSON or garbage")
	}
	return item, nil
}

func isKnownField(name string) bool {
	switch name {
	case "kind", "id", "job", "method", "bridge", "url", "note":
		return true
	default:
		return false
	}
}

func validateRecord(item record) error {
	if item.kind == "" {
		return errors.New("kind is required")
	}
	if item.kind != "need" && item.kind != "method" && item.kind != "covered" && item.kind != "blocker" {
		return fmt.Errorf("invalid kind %q", item.kind)
	}
	if !validKey(item.id) {
		return errors.New("id is required and must be a stable key")
	}
	if len(item.url) > maxURLBytes || !plausibleSourceURL(item.url) {
		return errors.New("url must be an absolute HTTPS URL with a plausible external host without credentials")
	}
	if len(item.note) > maxNoteBytes || strings.TrimSpace(item.note) == "" {
		return fmt.Errorf("note is required and must be at most %d bytes", maxNoteBytes)
	}

	switch item.kind {
	case "need":
		if !validKey(item.job) {
			return errors.New("need requires a stable job key")
		}
		if item.method != "" {
			return errors.New("need does not accept a method field")
		}
		if !validKey(item.bridge) {
			return errors.New("need requires a stable bridge key")
		}
	case "method":
		if !validKey(item.method) {
			return errors.New("method requires a stable method key")
		}
		if item.job != "" && !validKey(item.job) {
			return errors.New("method job, when present, must be a stable key")
		}
		if !validKey(item.bridge) {
			return errors.New("method requires a stable bridge key")
		}
	case "covered", "blocker":
		if !validKey(item.job) {
			return fmt.Errorf("%s requires a stable job key", item.kind)
		}
		if !validKey(item.method) {
			return fmt.Errorf("%s requires a stable method key", item.kind)
		}
		if item.bridge != "" {
			return fmt.Errorf("%s does not accept a bridge field", item.kind)
		}
	}
	return nil
}

func isObviousNetworkPath(value string) bool {
	cleaned := filepath.Clean(value)
	return strings.HasPrefix(value, `\\`) || strings.HasPrefix(value, "//") || strings.HasPrefix(cleaned, `\\`)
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

func plausibleSourceURL(value string) bool {
	parsed, err := url.Parse(value)
	if err != nil || parsed.Scheme != "https" || parsed.Opaque != "" || parsed.Host == "" || parsed.User != nil {
		return false
	}
	if strings.HasSuffix(parsed.Host, ":") {
		return false
	}
	if port := parsed.Port(); port != "" {
		if _, err := strconv.ParseUint(port, 10, 16); err != nil {
			return false
		}
	}
	host := strings.TrimSuffix(strings.ToLower(parsed.Hostname()), ".")
	if host == "" {
		return false
	}
	if address, err := netip.ParseAddr(host); err == nil {
		return address.IsGlobalUnicast() && !address.IsPrivate() && !address.IsLoopback() && !address.IsLinkLocalUnicast() && !address.IsUnspecified()
	}
	if isDecimalNumericHost(host) {
		return false
	}
	if len(host) > 253 || !strings.Contains(host, ".") {
		return false
	}
	for _, label := range strings.Split(host, ".") {
		if !validDNSLabel(label) {
			return false
		}
	}
	for _, suffix := range []string{".localhost", ".local", ".internal", ".test", ".invalid", ".example"} {
		if strings.HasSuffix(host, suffix) {
			return false
		}
	}
	return true
}

func isDecimalNumericHost(host string) bool {
	if host == "" {
		return false
	}
	for index := 0; index < len(host); index++ {
		character := host[index]
		if !(character >= '0' && character <= '9' || character == '.') {
			return false
		}
	}
	return true
}

func validDNSLabel(label string) bool {
	if len(label) == 0 || len(label) > 63 || label[0] == '-' || label[len(label)-1] == '-' {
		return false
	}
	for index := 0; index < len(label); index++ {
		character := label[index]
		if !(character >= 'a' && character <= 'z' || character >= '0' && character <= '9' || character == '-') {
			return false
		}
	}
	return true
}

func buildResult(records []record) (result, error) {
	groups := make(map[string]*bridgeGroup)
	blocks := make(map[pairKey][]record)
	for _, item := range records {
		switch item.kind {
		case "need":
			group := groups[item.bridge]
			if group == nil {
				group = &bridgeGroup{}
				groups[item.bridge] = group
			}
			group.needs = append(group.needs, item)
		case "method":
			group := groups[item.bridge]
			if group == nil {
				group = &bridgeGroup{}
				groups[item.bridge] = group
			}
			group.methods = append(group.methods, item)
		case "covered", "blocker":
			key := pairKey{job: item.job, method: item.method}
			blocks[key] = append(blocks[key], item)
		}
	}

	pairs := make(map[pairKey]*pairSets)
	directPairs := make(map[pairKey]*pairSets)
	checks := 0
	bridgeKeys := make([]string, 0, len(groups))
	for bridge := range groups {
		bridgeKeys = append(bridgeKeys, bridge)
	}
	sort.Strings(bridgeKeys)
	for _, bridge := range bridgeKeys {
		group := groups[bridge]
		for _, need := range group.needs {
			for _, method := range group.methods {
				checks++
				if checks > maxPairChecks {
					return result{}, fmt.Errorf("candidate pairing limit %d exceeded", maxPairChecks)
				}
				key := pairKey{job: need.job, method: method.method}
				pairGroup := pairs
				if method.job == need.job {
					pairGroup = directPairs
				}
				set := pairGroup[key]
				if set == nil {
					if len(pairs)+len(directPairs) >= maxOutputPairs {
						return result{}, fmt.Errorf("output pair limit %d exceeded", maxOutputPairs)
					}
					set = &pairSets{
						needs: make(map[string]struct{}), methods: make(map[string]struct{}),
						bridges: make(map[string]*bridgePairSets),
					}
					pairGroup[key] = set
				}
				set.needs[need.id] = struct{}{}
				set.methods[method.id] = struct{}{}
				bridgeSet := set.bridges[bridge]
				if bridgeSet == nil {
					bridgeSet = &bridgePairSets{needs: make(map[string]struct{}), methods: make(map[string]struct{})}
					set.bridges[bridge] = bridgeSet
				}
				bridgeSet.needs[need.id] = struct{}{}
				bridgeSet.methods[method.id] = struct{}{}
			}
		}
	}

	keys := make([]pairKey, 0, len(pairs))
	for key := range pairs {
		keys = append(keys, key)
	}
	sort.Slice(keys, func(i, j int) bool {
		if keys[i].job != keys[j].job {
			return keys[i].job < keys[j].job
		}
		return keys[i].method < keys[j].method
	})

	out := result{
		Questions: make([]pairEvidence, 0), Suppressed: make([]suppressedPair, 0),
		OrphanSuppressions: make([]orphanSuppressionGroup, 0), DirectMatches: make([]directMatch, 0),
	}
	for _, key := range keys {
		set := pairs[key]
		needIDs := sortedSet(set.needs)
		methodIDs := sortedSet(set.methods)
		bridgeMatches := sortedBridgeEvidence(set.bridges)
		suppressors := blocks[key]
		if len(suppressors) == 0 {
			out.Questions = append(out.Questions, pairEvidence{
				Job: key.job, Method: key.method, NeedIDs: needIDs, MethodIDs: methodIDs, Bridges: bridgeMatches,
			})
			continue
		}
		reasons := sortedSuppressions(suppressors)
		out.Suppressed = append(out.Suppressed, suppressedPair{
			Job: key.job, Method: key.method, NeedIDs: needIDs, MethodIDs: methodIDs,
			Bridges: bridgeMatches, Suppressions: reasons, ReviewRequired: hasMixedSuppressors(suppressors),
		})
	}

	directKeys := make([]pairKey, 0, len(directPairs))
	for key := range directPairs {
		directKeys = append(directKeys, key)
	}
	sort.Slice(directKeys, func(i, j int) bool {
		if directKeys[i].job != directKeys[j].job {
			return directKeys[i].job < directKeys[j].job
		}
		return directKeys[i].method < directKeys[j].method
	})
	for _, key := range directKeys {
		set := directPairs[key]
		match := directMatch{
			Job: key.job, Method: key.method, NeedIDs: sortedSet(set.needs),
			MethodIDs: sortedSet(set.methods), Bridges: sortedBridgeEvidence(set.bridges),
		}
		if suppressors := blocks[key]; len(suppressors) > 0 {
			match.Suppressions = sortedSuppressions(suppressors)
			match.ReviewRequired = hasMixedSuppressors(suppressors)
		}
		out.DirectMatches = append(out.DirectMatches, match)
	}

	orphanKeys := make([]pairKey, 0)
	for key := range blocks {
		_, transferExists := pairs[key]
		_, directExists := directPairs[key]
		if !transferExists && !directExists {
			orphanKeys = append(orphanKeys, key)
		}
	}
	sort.Slice(orphanKeys, func(i, j int) bool {
		if orphanKeys[i].job != orphanKeys[j].job {
			return orphanKeys[i].job < orphanKeys[j].job
		}
		return orphanKeys[i].method < orphanKeys[j].method
	})
	for _, key := range orphanKeys {
		suppressors := blocks[key]
		out.OrphanSuppressions = append(out.OrphanSuppressions, orphanSuppressionGroup{
			Job: key.job, Method: key.method, Reason: "no_candidate_pair",
			Suppressions: sortedSuppressions(suppressors), ReviewRequired: hasMixedSuppressors(suppressors),
		})
	}
	return out, nil
}

func sortedBridgeEvidence(bridges map[string]*bridgePairSets) []bridgeEvidence {
	keys := make([]string, 0, len(bridges))
	for bridge := range bridges {
		keys = append(keys, bridge)
	}
	sort.Strings(keys)

	result := make([]bridgeEvidence, 0, len(keys))
	for _, bridge := range keys {
		set := bridges[bridge]
		result = append(result, bridgeEvidence{
			Bridge: bridge, NeedIDs: sortedSet(set.needs), MethodIDs: sortedSet(set.methods),
		})
	}
	return result
}

func sortedSuppressions(records []record) []suppression {
	sorted := append([]record(nil), records...)
	sort.Slice(sorted, func(i, j int) bool {
		if sorted[i].kind != sorted[j].kind {
			return sorted[i].kind < sorted[j].kind
		}
		return sorted[i].id < sorted[j].id
	})

	result := make([]suppression, 0, len(sorted))
	for _, item := range sorted {
		result = append(result, suppression{Kind: item.kind, ID: item.id})
	}
	return result
}

func hasMixedSuppressors(records []record) bool {
	covered, blocker := false, false
	for _, item := range records {
		covered = covered || item.kind == "covered"
		blocker = blocker || item.kind == "blocker"
	}
	return covered && blocker
}

func sortedSet(values map[string]struct{}) []string {
	result := make([]string, 0, len(values))
	for value := range values {
		result = append(result, value)
	}
	sort.Strings(result)
	return result
}
