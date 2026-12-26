package main

import (
	"errors"
	"fmt"
	"sort"
	"strings"
	"time"
)

const (
	maxLessonBytes       = 1024
	maxScopeBytes        = 1024
	maxLimitationsBytes  = 2048
	maxRetireReasonBytes = 1024
	maxLibraryTags       = 32
	maxLibraryTagBytes   = 64
	maxSearchLimit       = 100
	defaultSearchLimit   = 20
)

// Learning contains only human-authored, reviewed guidance and replay
// provenance. It intentionally does not copy a Trial's evidence reference.
type Learning struct {
	ID          string   `json:"id"`
	TrialID     string   `json:"trial_id"`
	BenchmarkID string   `json:"benchmark_id"`
	PlanHash    string   `json:"plan_hash"`
	Project     string   `json:"project"`
	Lesson      string   `json:"lesson"`
	Scope       string   `json:"scope"`
	Limitations string   `json:"limitations"`
	Tags        []string `json:"tags,omitempty"`
	Verdict     string   `json:"verdict"`
	Reviewed    bool     `json:"reviewed"`
	Created     string   `json:"created"`
	Retired     bool     `json:"retired,omitempty"`
}

type learningRequest struct {
	ID          string   `json:"id,omitempty"`
	TrialID     string   `json:"trial_id"`
	Lesson      string   `json:"lesson"`
	Scope       string   `json:"scope"`
	Limitations string   `json:"limitations"`
	Tags        []string `json:"tags,omitempty"`
	Reviewed    bool     `json:"reviewed"`
}

type retirement struct {
	ID         string `json:"id"`
	LearningID string `json:"learning_id"`
	Reason     string `json:"reason"`
	Created    string `json:"created"`
}

type retireRequest struct {
	LearningID string `json:"learning_id"`
	Reason     string `json:"reason"`
}

type retireResult struct {
	LearningID string `json:"learning_id"`
	Retired    bool   `json:"retired"`
	Created    string `json:"created"`
}

type searchRequest struct {
	Query          string `json:"query,omitempty"`
	Tag            string `json:"tag,omitempty"`
	Project        string `json:"project,omitempty"`
	Limit          int    `json:"limit,omitempty"`
	IncludeRetired bool   `json:"include_retired,omitempty"`
}

type searchResult struct {
	Results []Learning `json:"results"`
	Count   int        `json:"count"`
	HasMore bool       `json:"has_more"`
}

func init() {
	register("learn", handleLearn)
	register("search", handleSearch)
	register("retire", handleRetire)
}

func handleLearn(s *Store, raw []byte) (any, error) {
	var request learningRequest
	if err := decode(raw, &request); err != nil {
		return nil, err
	}
	if s == nil {
		return nil, errors.New("store is required")
	}
	if !request.Reviewed {
		return nil, errors.New("reviewed must be true before a lesson can be stored")
	}
	if request.ID != "" && !validID(request.ID) {
		return nil, fmt.Errorf("invalid learning id %q", request.ID)
	}
	if !validID(request.TrialID) {
		return nil, fmt.Errorf("invalid trial_id %q", request.TrialID)
	}
	if err := validateLibraryText("lesson", request.Lesson, maxLessonBytes); err != nil {
		return nil, err
	}
	if err := validateLibraryText("scope", request.Scope, maxScopeBytes); err != nil {
		return nil, err
	}
	if err := validateLibraryText("limitations", request.Limitations, maxLimitationsBytes); err != nil {
		return nil, err
	}
	tags, err := normalizeLibraryTags(request.Tags)
	if err != nil {
		return nil, err
	}

	// loadRecord performs the authoritative replay check before this command
	// accepts a Trial as learning provenance.
	record, err := loadRecord(s, request.TrialID)
	if err != nil || record.Trial.ID != request.TrialID {
		return nil, fmt.Errorf("trial %q is unavailable or not replay-verified", request.TrialID)
	}
	var benchmark Benchmark
	if err := s.Get("benchmarks", record.Trial.Benchmark, &benchmark); err != nil {
		return nil, fmt.Errorf("trial %q has no readable benchmark", request.TrialID)
	}
	project := strings.TrimSpace(benchmark.Plan.Project)
	if project == "" {
		return nil, fmt.Errorf("trial %q has no benchmark project", request.TrialID)
	}
	if record.Decision.Verdict != "accept" && record.Decision.Verdict != "reject" && record.Decision.Verdict != "hold" {
		return nil, fmt.Errorf("trial %q has an invalid replay verdict", request.TrialID)
	}

	id := request.ID
	if id == "" {
		id = newID()
	}
	entry := Learning{
		ID:          id,
		TrialID:     record.Trial.ID,
		BenchmarkID: record.Trial.Benchmark,
		PlanHash:    record.Trial.PlanHash,
		Project:     project,
		Lesson:      strings.TrimSpace(request.Lesson),
		Scope:       strings.TrimSpace(request.Scope),
		Limitations: strings.TrimSpace(request.Limitations),
		Tags:        tags,
		Verdict:     record.Decision.Verdict,
		Reviewed:    true,
		Created:     nowUTC(),
	}
	if err := s.Put("learnings", entry.ID, entry); err != nil {
		return nil, fmt.Errorf("store learning %q: %w", entry.ID, err)
	}
	return entry, nil
}

func handleSearch(s *Store, raw []byte) (any, error) {
	var request searchRequest
	if err := decode(raw, &request); err != nil {
		return nil, err
	}
	if s == nil {
		return nil, errors.New("store is required")
	}
	query := strings.TrimSpace(request.Query)
	if len(query) > 512 {
		return nil, errors.New("query must be at most 512 bytes")
	}
	project := strings.TrimSpace(request.Project)
	if len(project) > 256 {
		return nil, errors.New("project must be at most 256 bytes")
	}
	tag := ""
	if strings.TrimSpace(request.Tag) != "" {
		var err error
		one, err := normalizeLibraryTags([]string{request.Tag})
		if err != nil {
			return nil, err
		}
		tag = one[0]
	}
	limit := request.Limit
	if limit == 0 {
		limit = defaultSearchLimit
	}
	if limit < 1 || limit > maxSearchLimit {
		return nil, fmt.Errorf("limit must be between 1 and %d", maxSearchLimit)
	}

	retired, err := loadRetiredLearningIDs(s)
	if err != nil {
		return nil, err
	}
	ids, err := s.IDs("learnings")
	if err != nil {
		return nil, err
	}
	matches := make([]Learning, 0, min(len(ids), limit))
	for _, id := range ids {
		var entry Learning
		if err := s.Get("learnings", id, &entry); err != nil {
			return nil, fmt.Errorf("read learning %q: %w", id, err)
		}
		if err := validateStoredLearning(id, entry); err != nil {
			return nil, fmt.Errorf("invalid learning %q: %w", id, err)
		}
		_, entry.Retired = retired[id]
		if entry.Retired && !request.IncludeRetired {
			continue
		}
		if err := verifyLearningSource(s, entry); err != nil {
			return nil, fmt.Errorf("learning %q is unavailable because its source trial no longer replay-verifies", id)
		}
		if project != "" && !strings.EqualFold(entry.Project, project) {
			continue
		}
		if tag != "" && !hasLibraryTag(entry.Tags, tag) {
			continue
		}
		if query != "" && !learningHasQuery(entry, query) {
			continue
		}
		matches = append(matches, entry)
	}
	sort.Slice(matches, func(i, j int) bool {
		left, leftErr := time.Parse(time.RFC3339Nano, matches[i].Created)
		right, rightErr := time.Parse(time.RFC3339Nano, matches[j].Created)
		if leftErr == nil && rightErr == nil && !left.Equal(right) {
			return left.After(right)
		}
		return matches[i].ID > matches[j].ID
	})
	total := len(matches)
	hasMore := total > limit
	if hasMore {
		matches = matches[:limit]
	}
	return searchResult{Results: matches, Count: len(matches), HasMore: hasMore}, nil
}

func handleRetire(s *Store, raw []byte) (any, error) {
	var request retireRequest
	if err := decode(raw, &request); err != nil {
		return nil, err
	}
	if s == nil {
		return nil, errors.New("store is required")
	}
	if !validID(request.LearningID) {
		return nil, fmt.Errorf("invalid learning_id %q", request.LearningID)
	}
	if err := validateLibraryText("reason", request.Reason, maxRetireReasonBytes); err != nil {
		return nil, err
	}
	var entry Learning
	if err := s.Get("learnings", request.LearningID, &entry); err != nil {
		return nil, fmt.Errorf("learning %q does not exist", request.LearningID)
	}
	if err := validateStoredLearning(request.LearningID, entry); err != nil {
		return nil, fmt.Errorf("invalid learning %q: %w", request.LearningID, err)
	}
	retired, err := loadRetiredLearningIDs(s)
	if err != nil {
		return nil, err
	}
	if _, exists := retired[request.LearningID]; exists {
		return nil, fmt.Errorf("learning %q is already retired", request.LearningID)
	}

	event := retirement{
		ID:         newID(),
		LearningID: request.LearningID,
		Reason:     strings.TrimSpace(request.Reason),
		Created:    nowUTC(),
	}
	if err := s.Put("retirements", event.ID, event); err != nil {
		return nil, fmt.Errorf("store retirement for %q: %w", request.LearningID, err)
	}
	return retireResult{LearningID: event.LearningID, Retired: true, Created: event.Created}, nil
}

func validateLibraryText(name, value string, maxBytes int) error {
	value = strings.TrimSpace(value)
	if value == "" {
		return fmt.Errorf("%s is required", name)
	}
	if len(value) > maxBytes {
		return fmt.Errorf("%s must be at most %d bytes", name, maxBytes)
	}
	return nil
}

func normalizeLibraryTags(values []string) ([]string, error) {
	if len(values) > maxLibraryTags {
		return nil, fmt.Errorf("at most %d tags are allowed", maxLibraryTags)
	}
	seen := make(map[string]struct{}, len(values))
	tags := make([]string, 0, len(values))
	for _, value := range values {
		tag := strings.ToLower(strings.TrimSpace(value))
		if tag == "" || len(tag) > maxLibraryTagBytes {
			return nil, fmt.Errorf("tags must be 1 to %d bytes", maxLibraryTagBytes)
		}
		for i, r := range tag {
			if (i == 0 && ((r >= 'a' && r <= 'z') || (r >= '0' && r <= '9'))) ||
				(i > 0 && ((r >= 'a' && r <= 'z') || (r >= '0' && r <= '9') || r == '-' || r == '_')) {
				continue
			}
			return nil, fmt.Errorf("invalid tag %q", value)
		}
		if _, exists := seen[tag]; exists {
			return nil, fmt.Errorf("duplicate tag %q", tag)
		}
		seen[tag] = struct{}{}
		tags = append(tags, tag)
	}
	sort.Strings(tags)
	return tags, nil
}

func validateStoredLearning(id string, entry Learning) error {
	if entry.ID != id || !validID(entry.ID) {
		return errors.New("record id does not match its storage key")
	}
	if !validID(entry.TrialID) || !validID(entry.BenchmarkID) || entry.PlanHash == "" {
		return errors.New("missing trial provenance")
	}
	if strings.TrimSpace(entry.Project) == "" {
		return errors.New("missing project")
	}
	if err := validateLibraryText("lesson", entry.Lesson, maxLessonBytes); err != nil {
		return err
	}
	if err := validateLibraryText("scope", entry.Scope, maxScopeBytes); err != nil {
		return err
	}
	if err := validateLibraryText("limitations", entry.Limitations, maxLimitationsBytes); err != nil {
		return err
	}
	if entry.Verdict != "accept" && entry.Verdict != "reject" && entry.Verdict != "hold" {
		return errors.New("invalid trial verdict")
	}
	if !entry.Reviewed {
		return errors.New("lesson was not marked reviewed")
	}
	if _, err := time.Parse(time.RFC3339Nano, entry.Created); err != nil {
		return errors.New("invalid created timestamp")
	}
	if _, err := normalizeLibraryTags(entry.Tags); err != nil {
		return err
	}
	return nil
}

func verifyLearningSource(s *Store, entry Learning) error {
	record, err := loadRecord(s, entry.TrialID)
	if err != nil || record.Trial.ID != entry.TrialID || record.Trial.Benchmark != entry.BenchmarkID ||
		record.Trial.PlanHash != entry.PlanHash || record.Decision.Verdict != entry.Verdict {
		return errors.New("source trial replay or provenance mismatch")
	}
	var benchmark Benchmark
	if err := s.Get("benchmarks", entry.BenchmarkID, &benchmark); err != nil ||
		strings.TrimSpace(benchmark.Plan.Project) != entry.Project {
		return errors.New("source benchmark provenance mismatch")
	}
	return nil
}

func loadRetiredLearningIDs(s *Store) (map[string]struct{}, error) {
	ids, err := s.IDs("retirements")
	if err != nil {
		return nil, err
	}
	retired := make(map[string]struct{}, len(ids))
	for _, id := range ids {
		var event retirement
		if err := s.Get("retirements", id, &event); err != nil {
			return nil, fmt.Errorf("read retirement %q: %w", id, err)
		}
		if event.ID != id || !validID(event.LearningID) || strings.TrimSpace(event.Reason) == "" {
			return nil, fmt.Errorf("invalid retirement %q", id)
		}
		if _, err := time.Parse(time.RFC3339Nano, event.Created); err != nil {
			return nil, fmt.Errorf("invalid retirement %q timestamp", id)
		}
		retired[event.LearningID] = struct{}{}
	}
	return retired, nil
}

func hasLibraryTag(tags []string, wanted string) bool {
	for _, tag := range tags {
		if strings.EqualFold(tag, wanted) {
			return true
		}
	}
	return false
}

func learningHasQuery(entry Learning, query string) bool {
	query = strings.ToLower(query)
	for _, text := range []string{entry.Project, entry.Lesson, entry.Scope, entry.Limitations} {
		if strings.Contains(strings.ToLower(text), query) {
			return true
		}
	}
	for _, tag := range entry.Tags {
		if strings.Contains(strings.ToLower(tag), query) {
			return true
		}
	}
	return strings.Contains(strings.ToLower(entry.Verdict), query)
}
