package main

import (
	"errors"
	"fmt"
	"sort"
	"strings"
)

const hookPolicyVersion = 1

// PolicyRef pins a trial to an immutable, stored pre-acceptance policy.
type PolicyRef struct {
	ID   string `json:"id"`
	Hash string `json:"hash"`
}

// hookPolicy is a declarative policy. Its contents are data only: hooks never
// interpret or execute command strings, scripts, or external programs.
type hookPolicy struct {
	ID               string   `json:"id"`
	Version          int      `json:"version"`
	NoLocalLoss      []string `json:"no_local_loss"`
	MinHiddenSamples int      `json:"min_hidden_samples"`
	RequiredChecks   []string `json:"required_checks"`
}

func init() {
	register("policy", handlePolicy)
}

// handlePolicy stores a versioned policy by immutable ID and returns the pin
// that a Trial can carry in its top-level policy field.
func handlePolicy(s *Store, raw []byte) (any, error) {
	var p hookPolicy
	if err := decode(raw, &p); err != nil {
		return nil, err
	}
	if err := normalizeAndValidatePolicy(&p); err != nil {
		return nil, err
	}
	if s == nil {
		return nil, errors.New("store is required")
	}
	if err := s.Put("policies", p.ID, p); err != nil {
		return nil, fmt.Errorf("store policy %q: %w", p.ID, err)
	}
	return PolicyRef{ID: p.ID, Hash: digest(p)}, nil
}

func normalizeAndValidatePolicy(p *hookPolicy) error {
	if p == nil {
		return errors.New("policy is required")
	}
	if !validID(p.ID) {
		return fmt.Errorf("invalid policy id %q", p.ID)
	}
	if p.Version != hookPolicyVersion {
		return fmt.Errorf("unsupported policy version %d", p.Version)
	}
	if p.MinHiddenSamples < 0 {
		return errors.New("min_hidden_samples must be nonnegative")
	}
	if len(p.NoLocalLoss) == 0 && p.MinHiddenSamples == 0 && len(p.RequiredChecks) == 0 {
		return errors.New("policy must declare at least one pre-acceptance requirement")
	}
	if err := normalizeNames("no_local_loss", &p.NoLocalLoss); err != nil {
		return err
	}
	for _, metric := range p.NoLocalLoss {
		if !validID(metric) {
			return fmt.Errorf("no_local_loss metric %q must be a valid ID", metric)
		}
	}
	if err := normalizeNames("required_checks", &p.RequiredChecks); err != nil {
		return err
	}
	return nil
}

func normalizeNames(field string, names *[]string) error {
	if *names == nil {
		*names = []string{}
	}
	seen := make(map[string]struct{}, len(*names))
	for _, name := range *names {
		if name == "" || strings.TrimSpace(name) != name {
			return fmt.Errorf("%s entries must be nonempty exact names without surrounding whitespace", field)
		}
		if _, ok := seen[name]; ok {
			return fmt.Errorf("%s contains duplicate name %q", field, name)
		}
		seen[name] = struct{}{}
	}
	sort.Strings(*names)
	return nil
}

func loadPinnedPolicy(s *Store, ref *PolicyRef) (hookPolicy, error) {
	if s == nil {
		return hookPolicy{}, errors.New("store is required")
	}
	if ref == nil || !validID(ref.ID) {
		return hookPolicy{}, errors.New("valid policy reference is required")
	}
	if !isDigest(ref.Hash) {
		return hookPolicy{}, errors.New("policy reference has an invalid hash")
	}
	var p hookPolicy
	if err := s.Get("policies", ref.ID, &p); err != nil {
		return hookPolicy{}, fmt.Errorf("load policy %q: %w", ref.ID, err)
	}
	if p.ID != ref.ID {
		return hookPolicy{}, fmt.Errorf("stored policy id does not match reference %q", ref.ID)
	}
	if err := normalizeAndValidatePolicy(&p); err != nil {
		return hookPolicy{}, fmt.Errorf("stored policy %q is invalid: %w", ref.ID, err)
	}
	if digest(p) != ref.Hash {
		return hookPolicy{}, fmt.Errorf("policy %q hash pin does not match stored policy", ref.ID)
	}
	return p, nil
}

func isDigest(s string) bool {
	if len(s) != 64 {
		return false
	}
	for _, c := range s {
		if !((c >= '0' && c <= '9') || (c >= 'a' && c <= 'f')) {
			return false
		}
	}
	return true
}

// applyPolicy applies all requirements pinned by t.Policy. A policy may only
// preserve or escalate the existing verdict; it never turns a hold or reject
// into an accept. Missing evidence holds acceptance, while observed failures
// reject it.
func applyPolicy(s *Store, b Benchmark, t Trial, d Decision) (Decision, error) {
	if t.Policy == nil {
		return d, nil
	}
	if _, ok := decisionSeverity(d.Verdict); !ok {
		return d, fmt.Errorf("cannot apply policy to unknown decision verdict %q", d.Verdict)
	}
	p, err := loadPinnedPolicy(s, t.Policy)
	if err != nil {
		return d, err
	}

	out := cloneDecision(d)
	addReason := func(reason string) {
		for _, existing := range out.Reasons {
			if existing == reason {
				return
			}
		}
		out.Reasons = append(out.Reasons, reason)
	}
	escalate := func(verdict, reason string) {
		setVerdictAtLeast(&out, verdict)
		addReason(reason)
	}

	findingPresent := make(map[string]bool, len(d.Findings))
	localLoss := make(map[string]bool, len(d.Findings))
	for _, finding := range d.Findings {
		findingPresent[finding.Metric] = true
		if len(finding.Losses) != 0 {
			localLoss[finding.Metric] = true
		}
	}
	planMetrics := make(map[string]struct{}, len(b.Plan.Metrics))
	for _, metric := range b.Plan.Metrics {
		planMetrics[metric.Name] = struct{}{}
	}
	for _, metric := range p.NoLocalLoss {
		if _, ok := planMetrics[metric]; !ok {
			escalate("hold", fmt.Sprintf("policy %q requires metric %q that is not declared by the benchmark", p.ID, metric))
			continue
		}
		if !findingPresent[metric] {
			escalate("hold", fmt.Sprintf("policy %q requires a finding for metric %q", p.ID, metric))
			continue
		}
		if localLoss[metric] {
			escalate("reject", fmt.Sprintf("policy %q forbids local losses for metric %q", p.ID, metric))
		}
	}

	if len(b.Hidden) < p.MinHiddenSamples {
		escalate("hold", fmt.Sprintf("policy %q requires at least %d hidden samples; benchmark has %d", p.ID, p.MinHiddenSamples, len(b.Hidden)))
	}

	planChecks := make(map[string]struct{}, len(b.Plan.Checks))
	for _, check := range b.Plan.Checks {
		planChecks[check] = struct{}{}
	}
	for _, check := range p.RequiredChecks {
		if _, ok := planChecks[check]; !ok {
			escalate("hold", fmt.Sprintf("policy %q requires check %q that is not declared by the benchmark", p.ID, check))
			continue
		}
		passed, ok := t.Checks[check]
		if !ok {
			escalate("hold", fmt.Sprintf("policy %q requires exact check %q to be present", p.ID, check))
			continue
		}
		if !passed {
			escalate("reject", fmt.Sprintf("policy %q requires exact check %q to pass", p.ID, check))
		}
	}
	return out, nil
}

func cloneDecision(d Decision) Decision {
	out := d
	out.Reasons = append([]string(nil), d.Reasons...)
	out.Findings = append([]Finding(nil), d.Findings...)
	for i := range out.Findings {
		out.Findings[i].Losses = append([]string(nil), d.Findings[i].Losses...)
	}
	return out
}

func decisionSeverity(verdict string) (int, bool) {
	switch verdict {
	case "accept":
		return 0, true
	case "hold":
		return 1, true
	case "reject":
		return 2, true
	default:
		return 0, false
	}
}

func setVerdictAtLeast(d *Decision, verdict string) {
	want, wantOK := decisionSeverity(verdict)
	current, currentOK := decisionSeverity(d.Verdict)
	if wantOK && currentOK && want > current {
		d.Verdict = verdict
	}
}
