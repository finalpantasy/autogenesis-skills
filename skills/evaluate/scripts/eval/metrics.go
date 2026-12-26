package main

import (
	"fmt"
	"math/big"
	"sort"
	"strings"
)

// Metric inputs are intentionally small enough to parse predictably while
// still allowing exact decimal values with useful precision.
const (
	maxMetricDecimalDigits = 64
	maxMetricDecimalLength = 130 // sign + 64 integer digits + dot + 64 decimals
)

// validateMetric checks the metric definition and the threshold appropriate
// for its role in a plan. Thresholds use the same unit as the computed gain.
func validateMetric(m Metric, primary bool) error {
	if !validID(m.Name) {
		return fmt.Errorf("metric name must be a valid ID")
	}
	if m.Direction != "max" && m.Direction != "min" {
		return fmt.Errorf("metric %q direction must be max or min", m.Name)
	}
	if m.Mode != "decimal" && m.Mode != "points" && m.Mode != "relative" {
		return fmt.Errorf("metric %q mode must be decimal, points, or relative", m.Name)
	}

	if primary {
		if m.MinGain == "" {
			return fmt.Errorf("primary metric %q requires min_gain", m.Name)
		}
		if m.MaxLoss != "" {
			return fmt.Errorf("primary metric %q cannot set max_loss", m.Name)
		}
		minGain, err := parseDecimal(m.MinGain)
		if err != nil || minGain.Sign() < 0 || strings.HasPrefix(m.MinGain, "-") {
			return fmt.Errorf("primary metric %q min_gain must be a nonnegative decimal", m.Name)
		}
		return nil
	}

	if m.MaxLoss == "" {
		return fmt.Errorf("guard metric %q requires max_loss", m.Name)
	}
	if m.MinGain != "" {
		return fmt.Errorf("guard metric %q cannot set min_gain", m.Name)
	}
	maxLoss, err := parseDecimal(m.MaxLoss)
	if err != nil || maxLoss.Sign() < 0 || strings.HasPrefix(m.MaxLoss, "-") {
		return fmt.Errorf("guard metric %q max_loss must be a nonnegative decimal", m.Name)
	}
	return nil
}

// scoreMetric computes a pooled gain exactly. Decimal mode takes the mean of
// matched row deltas; points mode measures the pooled event-rate difference;
// relative mode measures that difference against the pooled positive prior.
func scoreMetric(m Metric, rows []Row, primary bool) (Finding, error) {
	if err := validateMetric(m, primary); err != nil {
		return Finding{}, err
	}
	if len(rows) == 0 {
		return Finding{}, fmt.Errorf("metric %q has no rows", m.Name)
	}

	seen := make(map[string]struct{}, len(rows))
	losses := make([]string, 0)
	decimalDelta := new(big.Rat)
	pooledBeforeEvents := new(big.Int)
	pooledAfterEvents := new(big.Int)
	pooledTotal := new(big.Int)

	for _, row := range rows {
		if !validID(row.ID) {
			return Finding{}, fmt.Errorf("metric %q row has invalid ID %q", m.Name, row.ID)
		}
		if _, ok := seen[row.ID]; ok {
			return Finding{}, fmt.Errorf("metric %q has duplicate row ID %q", m.Name, row.ID)
		}
		seen[row.ID] = struct{}{}

		pair, ok := row.Values[m.Name]
		if !ok {
			return Finding{}, fmt.Errorf("metric %q is missing from row %q", m.Name, row.ID)
		}

		var before, after *big.Rat
		switch m.Mode {
		case "decimal":
			var err error
			before, err = parseDecimal(pair.Before)
			if err != nil {
				return Finding{}, fmt.Errorf("metric %q row %q before: %w", m.Name, row.ID, err)
			}
			after, err = parseDecimal(pair.After)
			if err != nil {
				return Finding{}, fmt.Errorf("metric %q row %q after: %w", m.Name, row.ID, err)
			}
			// Decimal mode reports an arithmetic mean native-unit change.
			decimalDelta.Add(decimalDelta, metricDelta(m.Direction, before, after))

		case "points", "relative":
			beforeEvents, beforeTotal, err := parseEventRatio(pair.Before)
			if err != nil {
				return Finding{}, fmt.Errorf("metric %q row %q before: %w", m.Name, row.ID, err)
			}
			afterEvents, afterTotal, err := parseEventRatio(pair.After)
			if err != nil {
				return Finding{}, fmt.Errorf("metric %q row %q after: %w", m.Name, row.ID, err)
			}
			if beforeTotal.Cmp(afterTotal) != 0 {
				return Finding{}, fmt.Errorf("metric %q row %q has unmatched denominators", m.Name, row.ID)
			}
			pooledBeforeEvents.Add(pooledBeforeEvents, beforeEvents)
			pooledAfterEvents.Add(pooledAfterEvents, afterEvents)
			pooledTotal.Add(pooledTotal, beforeTotal)
			before = new(big.Rat).SetFrac(beforeEvents, beforeTotal)
			after = new(big.Rat).SetFrac(afterEvents, afterTotal)
		}

		if metricDelta(m.Direction, before, after).Sign() < 0 {
			losses = append(losses, row.ID)
		}
	}

	var gain *big.Rat
	unit := "units"
	switch m.Mode {
	case "decimal":
		gain = new(big.Rat).Quo(decimalDelta, new(big.Rat).SetInt64(int64(len(rows))))
	case "points":
		unit = "percentage_points"
		before := new(big.Rat).SetFrac(pooledBeforeEvents, pooledTotal)
		after := new(big.Rat).SetFrac(pooledAfterEvents, pooledTotal)
		gain = metricDelta(m.Direction, before, after)
		gain.Mul(gain, big.NewRat(100, 1))
	case "relative":
		unit = "percent"
		if pooledBeforeEvents.Sign() <= 0 {
			return Finding{}, fmt.Errorf("metric %q relative prior must be positive", m.Name)
		}
		before := new(big.Rat).SetFrac(pooledBeforeEvents, pooledTotal)
		after := new(big.Rat).SetFrac(pooledAfterEvents, pooledTotal)
		gain = metricDelta(m.Direction, before, after)
		gain.Quo(gain, before)
		gain.Mul(gain, big.NewRat(100, 1))
	}

	sort.Strings(losses)
	passed := false
	if primary {
		minGain, _ := parseDecimal(m.MinGain) // validateMetric already checked it.
		passed = gain.Sign() > 0 && gain.Cmp(minGain) >= 0
	} else {
		maxLoss, _ := parseDecimal(m.MaxLoss) // validateMetric already checked it.
		passed = gain.Cmp(new(big.Rat).Neg(maxLoss)) >= 0
	}

	return Finding{
		Metric: m.Name,
		Gain:   gain.RatString(),
		Unit:   unit,
		Passed: passed,
		Losses: losses,
	}, nil
}

// metricDelta returns positive values when the after value is an improvement
// in the configured direction.
func metricDelta(mDirection string, before, after *big.Rat) *big.Rat {
	if mDirection == "min" {
		return new(big.Rat).Sub(before, after)
	}
	return new(big.Rat).Sub(after, before)
}

func parseDecimal(s string) (*big.Rat, error) {
	if s == "" || len(s) > maxMetricDecimalLength {
		return nil, fmt.Errorf("invalid decimal syntax or length")
	}
	negative := s[0] == '-'
	body := s
	if negative {
		body = s[1:]
	}
	if body == "" {
		return nil, fmt.Errorf("invalid decimal syntax")
	}
	if strings.Count(body, ".") > 1 {
		return nil, fmt.Errorf("invalid decimal syntax")
	}

	whole, fraction, hasFraction := strings.Cut(body, ".")
	if !decimalDigits(whole) || len(whole) > maxMetricDecimalDigits || (len(whole) > 1 && whole[0] == '0') {
		return nil, fmt.Errorf("invalid decimal syntax")
	}
	if hasFraction && (!decimalDigits(fraction) || len(fraction) > maxMetricDecimalDigits) {
		return nil, fmt.Errorf("invalid decimal syntax")
	}

	wholeInt, ok := new(big.Int).SetString(whole, 10)
	if !ok {
		return nil, fmt.Errorf("invalid decimal syntax")
	}
	denom := big.NewInt(1)
	if hasFraction {
		denom.Exp(big.NewInt(10), big.NewInt(int64(len(fraction))), nil)
		fractionInt, ok := new(big.Int).SetString(fraction, 10)
		if !ok {
			return nil, fmt.Errorf("invalid decimal syntax")
		}
		wholeInt.Mul(wholeInt, denom)
		wholeInt.Add(wholeInt, fractionInt)
	}
	if negative {
		wholeInt.Neg(wholeInt)
	}
	return new(big.Rat).SetFrac(wholeInt, denom), nil
}

func parseEventRatio(s string) (*big.Int, *big.Int, error) {
	if s == "" || len(s) > 2*maxMetricDecimalDigits+1 || strings.Count(s, "/") != 1 {
		return nil, nil, fmt.Errorf("expected events/total")
	}
	eventText, totalText, _ := strings.Cut(s, "/")
	events, err := parseUnsignedInteger(eventText)
	if err != nil {
		return nil, nil, fmt.Errorf("invalid events/total")
	}
	total, err := parseUnsignedInteger(totalText)
	if err != nil || total.Sign() <= 0 || events.Cmp(total) > 0 {
		return nil, nil, fmt.Errorf("events/total requires 0 <= events <= total and total > 0")
	}
	return events, total, nil
}

func parseUnsignedInteger(s string) (*big.Int, error) {
	if !decimalDigits(s) || len(s) > maxMetricDecimalDigits || (len(s) > 1 && s[0] == '0') {
		return nil, fmt.Errorf("invalid unsigned integer")
	}
	i, ok := new(big.Int).SetString(s, 10)
	if !ok {
		return nil, fmt.Errorf("invalid unsigned integer")
	}
	return i, nil
}

func decimalDigits(s string) bool {
	if s == "" {
		return false
	}
	for _, r := range s {
		if r < '0' || r > '9' {
			return false
		}
	}
	return true
}
