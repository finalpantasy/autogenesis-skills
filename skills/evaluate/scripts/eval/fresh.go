package main

import (
	"errors"
	"fmt"
	"os"
	"strings"
)

// Reserve before publishing. Retrying an interrupted draw recovers the same
// sample. Earlier public examples stay public. Private cases may still be in use.
type poolEntry struct {
	ID       string          `json:"id"`
	PlanHash string          `json:"plan_hash"`
	Prompts  map[string]bool `json:"prompts"`
	Hidden   []string        `json:"hidden"`
}

func promptKey(prompt string) string {
	return digest(strings.ToLower(strings.Join(strings.Fields(prompt), " ")))
}
func freshSample(s *Store, plan Plan) ([]string, error) {
	seen := map[string]bool{}
	for _, c := range plan.Cases {
		key := promptKey(c.Prompt)
		if _, dup := seen[key]; dup {
			return nil, errors.New("repeated normalized case prompt")
		}
		seen[key] = false
	}
	slots, err := s.IDs("pools")
	if err != nil {
		return nil, err
	}
	for n := 0; ; n++ {
		id := fmt.Sprintf("p%012d", n)
		if n < len(slots) && slots[n] != id {
			return nil, errors.New("benchmark pool sequence gap")
		}
		if n >= len(slots) {
			eligible := []Case{}
			byID := map[string]string{}
			for _, c := range plan.Cases {
				key := promptKey(c.Prompt)
				byID[c.ID] = key
				if !seen[key] {
					eligible = append(eligible, c)
				}
			}
			if len(eligible) < plan.Holdout {
				return nil, errors.New("insufficient fresh cases for holdout")
			}
			hidden, err := sampleHidden(eligible, plan.Holdout)
			if err != nil {
				return nil, err
			}
			entry := poolEntry{plan.ID, digest(plan), map[string]bool{}, hidden}
			for _, key := range byID {
				entry.Prompts[key] = false
			}
			for _, name := range hidden {
				entry.Prompts[byID[name]] = true
			}
			err = s.Put("pools", id, entry)
			if err == nil {
				return hidden, nil
			}
			if !errors.Is(err, os.ErrExist) {
				return nil, err
			}
		}
		var prior poolEntry
		if err := s.Get("pools", id, &prior); err != nil {
			return nil, err
		}
		if prior.ID == plan.ID {
			if prior.PlanHash == digest(plan) {
				return prior.Hidden, nil
			}
			return nil, errors.New("benchmark id already in use")
		}
		for key, private := range prior.Prompts {
			if _, overlap := seen[key]; !overlap {
				continue
			}
			if private {
				return nil, errors.New("case overlaps an earlier private pool; use fresh material")
			}
			seen[key] = true
		}
	}
}
