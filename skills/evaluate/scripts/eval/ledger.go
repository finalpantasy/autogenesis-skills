package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"slices"
	"strings"
	"time"
)

type binding struct {
	ID        string `json:"id"`
	Benchmark string `json:"benchmark"`
	PlanHash  string `json:"plan_hash"`
	Baseline  string `json:"baseline"`
	Candidate string `json:"candidate"`
}
type lookup struct {
	ID string `json:"id"`
}

func init() {
	register("seal", sealTrial)
	register("check", func(s *Store, b []byte) (any, error) { return process(s, b, false) })
	register("run", func(s *Store, b []byte) (any, error) { return process(s, b, true) })
	register("replay", replayTrial)
	register("history", history)
	register("measure", measure)
	register("stats", stats)
}
func benchmarkFor(s *Store, k binding) (Benchmark, error) {
	var b Benchmark
	if !validID(k.ID) || !validID(k.Benchmark) || !isDigest(k.PlanHash) {
		return b, errors.New("need a trial id, benchmark and exact plan_hash")
	}
	for _, v := range []string{k.Baseline, k.Candidate} {
		if strings.TrimSpace(v) == "" || v != strings.TrimSpace(v) || len(v) > 512 {
			return b, errors.New("invalid version identity")
		}
	}
	if k.Baseline == k.Candidate {
		return b, errors.New("use distinct baseline and candidate identities")
	}
	if err := s.Get("benchmarks", k.Benchmark, &b); err != nil {
		return b, err
	}
	if b.Plan.ID != k.Benchmark || digest(b) != k.PlanHash {
		return b, errors.New("benchmark pin mismatch")
	}
	if err := validateBenchmark(b); err != nil {
		return b, err
	}
	return b, verifyPolicy(s, b.Plan)
}
func verifyPolicy(s *Store, plan Plan) error {
	if plan.Policy != nil {
		p, err := loadPinnedPolicy(s, plan.Policy)
		if err != nil {
			return err
		}
		if p.MinHiddenSamples > plan.Holdout {
			return errors.New("benchmark cannot meet policy sample floor")
		}
		for _, c := range p.RequiredChecks {
			if !slices.Contains(plan.Checks, c) {
				return errors.New("benchmark omits a policy check")
			}
		}
		for _, name := range p.NoLocalLoss {
			if !slices.ContainsFunc(plan.Metrics, func(m Metric) bool { return m.Name == name }) {
				return errors.New("benchmark omits a policy metric")
			}
		}
	}
	return nil
}

// A complete binding is one append, never two independently visible reservations.
// Writers racing on the same slot read the winner before trying the next slot.
func bindTrial(s *Store, k binding, write bool) error {
	slots, err := s.IDs("seals")
	if err != nil {
		return err
	}
	for n := 0; ; n++ {
		id := fmt.Sprintf("s%012d", n)
		if n < len(slots) && slots[n] != id {
			return errors.New("seal sequence gap")
		}
		if n >= len(slots) {
			if !write {
				return errors.New("seal the exact trial and candidate before scoring")
			}
			err = s.Put("seals", id, k)
			if err == nil {
				return nil
			}
			if !errors.Is(err, os.ErrExist) {
				return err
			}
		}
		var other binding
		if err = s.Get("seals", id, &other); err != nil {
			return err
		}
		if k == other {
			return nil
		}
		if other.ID == k.ID || other.Benchmark == k.Benchmark {
			return errors.New("trial or benchmark already bound")
		}
	}
}

// Reserve the trial and lock the candidate before revealing any prompts to the evaluator.
func sealTrial(s *Store, raw []byte) (any, error) {
	var k binding
	if err := decode(raw, &k); err != nil {
		return nil, err
	}
	b, err := benchmarkFor(s, k)
	if err != nil {
		return nil, err
	}
	if err = bindTrial(s, k, true); err != nil {
		return nil, err
	}
	hidden := []Case{}
	for _, c := range b.Plan.Cases {
		if slices.Contains(b.Hidden, c.ID) {
			hidden = append(hidden, c)
		}
	}
	if len(hidden) != b.Plan.Holdout {
		return nil, errors.New("invalid private case set")
	}
	return map[string]any{"binding": k, "private_cases": hidden, "plan": b.Plan.ID, "checks": b.Plan.Checks, "metrics": b.Plan.Metrics, "policy": b.Plan.Policy}, nil
}
func judge(s *Store, t Trial) (Decision, error) {
	k := binding{t.ID, t.Benchmark, t.PlanHash, t.Baseline, t.Candidate}
	b, err := benchmarkFor(s, k)
	if err != nil {
		return Decision{}, err
	}
	if err := bindTrial(s, k, false); err != nil {
		return Decision{}, err
	}
	if digest(b.Plan.Policy) != digest(t.Policy) {
		return Decision{}, errors.New("trial policy must match the frozen plan")
	}
	d, err := decide(b, t)
	if err != nil {
		return d, err
	}
	if t.Exposed || !t.Independent {
		return d, nil
	}
	out, err := applyPolicy(s, b, t, d)
	if d.Verdict == "accept" && out.Verdict != "accept" {
		out.Reasons = slices.DeleteFunc(out.Reasons, func(x string) bool { return slices.Contains(d.Reasons, x) })
	}
	return out, err
}
func loadRecord(s *Store, id string) (Record, error) {
	var r Record
	if err := s.Get("trials", id, &r); err != nil {
		return r, err
	}
	if r.Trial.ID != id {
		return r, errors.New("trial ID mismatch")
	}
	if _, err := time.Parse(time.RFC3339Nano, r.Created); err != nil {
		return r, err
	}
	d, err := judge(s, r.Trial)
	if err != nil {
		return r, err
	}
	if digest(d) != digest(r.Decision) {
		return r, errors.New("decision drift: review original evidence and evaluator version")
	}
	return r, nil
}
func summary(r Record) any {
	d := r.Decision
	d.Findings = slices.Clone(d.Findings)
	losses := map[string]int{}
	for i, f := range d.Findings {
		losses[f.Metric] = len(f.Losses)
		d.Findings[i].Losses = nil
	}
	return map[string]any{"id": r.Trial.ID, "benchmark": r.Trial.Benchmark, "record_hash": digest(r), "created": r.Created, "decision": d, "local_loss_counts": losses}
}
func process(s *Store, raw []byte, save bool) (any, error) {
	var t Trial
	if err := decode(raw, &t); err != nil {
		return nil, err
	}
	var supplied map[string]json.RawMessage
	if err := json.Unmarshal(raw, &supplied); err != nil || supplied["exposed"] == nil || supplied["independent"] == nil {
		return nil, errors.New("declare both independent and exposed")
	}
	slices.SortFunc(t.Rows, func(a, b Row) int { return strings.Compare(a.ID, b.ID) })
	d, err := judge(s, t)
	if err != nil {
		return nil, err
	}
	if !save {
		return map[string]any{"valid_input": true, "recorded": false}, nil
	}
	r := Record{Trial: t, Decision: d, Created: nowUTC()}
	if err = s.Put("trials", t.ID, r); err != nil {
		prior, e := loadRecord(s, t.ID)
		if e != nil {
			return nil, err
		}
		if digest(prior.Trial) != digest(t) {
			return nil, errors.New("trial closed: use replay or a new independent benchmark")
		}
		return summary(prior), nil
	}
	saved, err := loadRecord(s, t.ID)
	if err != nil {
		return nil, err
	}
	return summary(saved), nil
}
func replayTrial(s *Store, raw []byte) (any, error) {
	var q lookup
	if err := decode(raw, &q); err != nil {
		return nil, err
	}
	r, err := loadRecord(s, q.ID)
	if err != nil {
		return nil, err
	}
	return summary(r), nil
}
func history(s *Store, raw []byte) (any, error) {
	var q struct {
		Project string `json:"project"`
		Verdict string `json:"verdict"`
		Limit   int    `json:"limit"`
	}
	if err := decode(raw, &q); err != nil {
		return nil, err
	}
	if q.Limit == 0 {
		q.Limit = 20
	}
	if q.Limit < 1 || q.Limit > 500 {
		return nil, errors.New("limit must be 1..500")
	}
	if q.Verdict != "" && !slices.Contains([]string{"accept", "hold", "reject"}, q.Verdict) {
		return nil, errors.New("unknown verdict")
	}
	ids, err := s.IDs("trials")
	if err != nil {
		return nil, err
	}
	rows := []Record{}
	for _, id := range ids {
		r, e := loadRecord(s, id)
		if e != nil {
			return nil, e
		}
		if q.Verdict != "" && q.Verdict != r.Decision.Verdict {
			continue
		}
		if q.Project != "" {
			var b Benchmark
			if e = s.Get("benchmarks", r.Trial.Benchmark, &b); e != nil {
				return nil, e
			}
			if b.Plan.Project != q.Project {
				continue
			}
		}
		rows = append(rows, r)
	}
	slices.SortFunc(rows, func(a, b Record) int {
		ta, _ := time.Parse(time.RFC3339Nano, a.Created)
		tb, _ := time.Parse(time.RFC3339Nano, b.Created)
		return tb.Compare(ta)
	})
	out := []any{}
	for _, r := range rows[:min(q.Limit, len(rows))] {
		out = append(out, summary(r))
	}
	return map[string]any{"matched": len(rows), "results": out}, nil
}
