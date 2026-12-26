package main

import (
	"errors"
	"fmt"
)

// Opt-in measurements are integers. No host, account, prompt, path or network identifier.
type measurement struct {
	ID       string `json:"id"`
	Duration *int64 `json:"duration_ms"`
	Cost     *int64 `json:"cost_microusd"`
}

func measure(s *Store, raw []byte) (any, error) {
	var m measurement
	if err := decode(raw, &m); err != nil {
		return nil, err
	}
	if m.Duration == nil || m.Cost == nil || *m.Duration < 0 || *m.Cost < 0 {
		return nil, errors.New("supply nonnegative integer duration_ms and cost_microusd")
	}
	if _, err := loadRecord(s, m.ID); err != nil {
		return nil, err
	}
	if err := s.Put("measurements", m.ID, m); err != nil {
		return nil, err
	}
	return m, nil
}
func stats(s *Store, raw []byte) (any, error) {
	var q struct {
		Project string `json:"project"`
	}
	if err := decode(raw, &q); err != nil {
		return nil, err
	}
	ids, err := s.IDs("measurements")
	if err != nil {
		return nil, err
	}
	counts := map[string]int{"accept": 0, "reject": 0, "hold": 0}
	var cost, elapsed int64
	n, regressions := 0, 0
	for _, id := range ids {
		r, err := loadRecord(s, id)
		if err != nil {
			return nil, err
		}
		var b Benchmark
		{
			if err = s.Get("benchmarks", r.Trial.Benchmark, &b); err != nil {
				return nil, err
			}
			if q.Project != "" && b.Plan.Project != q.Project {
				continue
			}
		}
		var m measurement
		if err = s.Get("measurements", id, &m); err != nil {
			return nil, err
		}
		if m.ID != id || m.Cost == nil || m.Duration == nil || *m.Cost < 0 || *m.Duration < 0 {
			return nil, fmt.Errorf("invalid measurement %s", id)
		}
		cost += *m.Cost
		elapsed += *m.Duration
		if cost < 0 || elapsed < 0 {
			return nil, errors.New("aggregate exceeds int64")
		}
		counts[r.Decision.Verdict]++
		n++
		for _, f := range r.Decision.Findings {
			if f.Metric != b.Plan.Metrics[0].Name && !f.Passed {
				regressions++
				break
			}
		}
	}
	return map[string]any{"measured_trials": n, "verdicts": counts, "trials_with_guard_failure": regressions, "duration_ms": elapsed, "cost_microusd": cost}, nil
}
