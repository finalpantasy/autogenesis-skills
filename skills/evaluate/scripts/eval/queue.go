package main

import (
	"errors"
	"sort"
	"strings"
)

type queueInput struct {
	ThresholdSecs *float64    `json:"threshold_secs"`
	Jobs          *[]queueJob `json:"jobs"`
}

type queueJob struct {
	ID         *int64   `json:"id"`
	Connected  *bool    `json:"connected"`
	State      *string  `json:"state"`
	WaitedSecs *float64 `json:"waited_secs"`
	VRAMGB     *float64 `json:"vram_gb"`
	Reason     *string  `json:"reason"`
}

type queueSummary struct {
	ThresholdSecs         float64        `json:"threshold_secs"`
	ConnectedWaiting      int            `json:"connected_waiting_count"`
	GPUBlocked            int            `json:"gpu_blocked_count"`
	AtOrOverThreshold     []queueAgeFlag `json:"at_or_over_threshold"`
	AgeFlagInterpretation string         `json:"age_flag_interpretation"`
}

type queueAgeFlag struct {
	ID         int64   `json:"id"`
	WaitedSecs float64 `json:"waited_secs"`
}

// handleQueue returns a read-only age summary. Age flags are for investigation
// only; they do not represent a verdict or trigger an action.
func handleQueue(input []byte) (any, error) {
	var request queueInput
	if err := decode(input, &request); err != nil {
		return nil, err
	}
	if request.ThresholdSecs == nil || request.Jobs == nil {
		return nil, errors.New("threshold_secs and jobs are required")
	}
	if *request.ThresholdSecs < 0 {
		return nil, errors.New("threshold_secs must be nonnegative")
	}

	seen := make(map[int64]struct{}, len(*request.Jobs))
	summary := queueSummary{
		ThresholdSecs:         *request.ThresholdSecs,
		AtOrOverThreshold:     make([]queueAgeFlag, 0),
		AgeFlagInterpretation: "investigation only; no verdict or action",
	}
	for _, job := range *request.Jobs {
		if job.ID == nil || job.Connected == nil || job.State == nil || job.WaitedSecs == nil || job.VRAMGB == nil || job.Reason == nil {
			return nil, errors.New("each job requires id, connected, state, waited_secs, vram_gb, and reason")
		}
		if *job.ID < 0 || *job.WaitedSecs < 0 || *job.VRAMGB < 0 {
			return nil, errors.New("job id, waited_secs, and vram_gb must be nonnegative")
		}
		if strings.TrimSpace(*job.State) == "" {
			return nil, errors.New("job state is required")
		}
		if _, exists := seen[*job.ID]; exists {
			return nil, errors.New("job IDs must be unique")
		}
		seen[*job.ID] = struct{}{}

		if !*job.Connected || *job.State != "waiting" {
			continue
		}
		summary.ConnectedWaiting++
		if strings.HasPrefix(strings.ToLower(strings.TrimSpace(*job.Reason)), "gpu memory:") {
			summary.GPUBlocked++
		}
		if *job.WaitedSecs >= *request.ThresholdSecs {
			summary.AtOrOverThreshold = append(summary.AtOrOverThreshold, queueAgeFlag{
				ID:         *job.ID,
				WaitedSecs: *job.WaitedSecs,
			})
		}
	}

	sort.Slice(summary.AtOrOverThreshold, func(i, j int) bool {
		if summary.AtOrOverThreshold[i].WaitedSecs != summary.AtOrOverThreshold[j].WaitedSecs {
			return summary.AtOrOverThreshold[i].WaitedSecs > summary.AtOrOverThreshold[j].WaitedSecs
		}
		return summary.AtOrOverThreshold[i].ID < summary.AtOrOverThreshold[j].ID
	})
	return summary, nil
}
