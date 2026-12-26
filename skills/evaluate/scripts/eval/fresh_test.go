package main

import (
	"strings"
	"testing"
)

func TestFreshConcurrentPools(t *testing.T) {
	s := &Store{Root: t.TempDir()}
	p := validBenchmarkPlan("first")
	p.Holdout = 1
	q := p
	q.ID = "second"
	type result struct {
		plan   Plan
		hidden []string
		err    error
	}
	done := make(chan result, 2)
	for _, x := range []Plan{p, q} {
		go func() { h, e := freshSample(s, x); done <- result{x, h, e} }()
	}
	a, b := <-done, <-done
	if a.err != nil {
		a, b = b, a
	}
	if a.err != nil || b.err == nil || !strings.Contains(b.err.Error(), "private pool") {
		t.Fatalf("expected one pool: %v %v", a.err, b.err)
	}
	h, err := freshSample(s, a.plan)
	if err != nil || len(h) != 1 || h[0] != a.hidden[0] {
		t.Fatal("draw not recoverable", err)
	}
	for i, c := range b.plan.Cases {
		b.plan.Cases[i].Prompt = "  " + strings.ToUpper(c.Prompt) + "  "
	}
	if _, err = freshSample(s, b.plan); err == nil {
		t.Fatal("normalized copy allowed")
	}
	for i, c := range b.plan.Cases {
		if c.ID == h[0] {
			b.plan.Cases[i].Prompt = "A previously unseen independent test"
		}
	}
	next, err := freshSample(s, b.plan)
	if err != nil || len(next) != 1 || next[0] != h[0] {
		t.Fatal("reused a public case", next, err)
	}
}
