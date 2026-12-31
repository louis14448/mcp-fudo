package report

import (
	"math"
	"strconv"
	"strings"
)

// unknown is shown for a figure that cannot be computed.
const unknown = "n/d"

// sum adds up values. It has no value when one of them is unknown: the sum of
// the others would look like a real total.
func sum(values []*float64) *float64 {
	var s float64
	for _, v := range values {
		if v == nil {
			return nil
		}
		s += *v
	}
	return &s
}

// change is the change in % from ref to v. It has no value when ref is zero.
func change(v, ref float64) *float64 {
	if ref == 0 {
		return nil
	}
	c := (v - ref) / math.Abs(ref) * 100
	return &c
}

// share is v in % of total. It has no value when total is zero.
func share(v, total float64) *float64 {
	if total == 0 {
		return nil
	}
	s := v / total * 100
	return &s
}

// columnTotal adds up column i, a cell that is not a number being unknown.
func columnTotal(rows [][]Cell, i int) *float64 {
	values := make([]*float64, len(rows))
	for r, row := range rows {
		values[r] = row[i].Number
	}
	return sum(values)
}

// derive computes one derived figure from the values of its columns.
func derive(kind string, v, ref, total *float64) *float64 {
	if v == nil {
		return nil
	}
	switch kind {
	case KindShare:
		if total != nil {
			return share(*v, *total)
		}
	case KindDifference:
		if ref != nil {
			d := *v - *ref
			return &d
		}
	case KindChange:
		if ref != nil {
			return change(*v, *ref)
		}
	}
	return nil
}

const (
	thousands = "."      // between groups of three digits, as in Chile
	noBreak   = "\u00a0" // before a unit
	minus     = "\u2212"
)

func isCLP(unit string) bool {
	u := strings.ToUpper(strings.TrimSpace(unit))
	return u == "CLP" || u == "$"
}

// formatNumber writes v with dots and a decimal comma: 1.234,5. CLP has no
// decimals.
func formatNumber(v float64, unit string) string {
	decimals := 2
	switch {
	case isCLP(unit) || v == math.Trunc(v):
		decimals = 0
	case strings.TrimSpace(unit) == "%":
		decimals = 1
	}
	return groupDigits(v, decimals)
}

func groupDigits(v float64, decimals int) string {
	s := strconv.FormatFloat(math.Abs(v), 'f', decimals, 64)
	whole, frac, _ := strings.Cut(s, ".")
	var b strings.Builder
	if v < 0 && strings.Trim(s, "0.") != "" {
		b.WriteString(minus)
	}
	for i, r := range whole {
		if i > 0 && (len(whole)-i)%3 == 0 {
			b.WriteString(thousands)
		}
		b.WriteRune(r)
	}
	if frac != "" {
		b.WriteString("," + frac)
	}
	return b.String()
}

// formatUnit is formatNumber followed by the unit.
func formatUnit(v float64, unit string) string {
	unit = strings.TrimSpace(unit)
	if isCLP(unit) {
		unit = "CLP"
	}
	if unit == "" {
		return formatNumber(v, unit)
	}
	return formatNumber(v, unit) + noBreak + unit
}

// formatShort writes a value on a drawing of the page, where the exact figure
// is in the tooltip and in the table: 22,4 M from ten thousand up.
func formatShort(v float64, unit string) string {
	size := math.Abs(v)
	if size < 1e4 {
		return formatNumber(v, unit)
	}
	scale, suffix := 1e3, "k"
	switch { // the limits are those of the rounded value: 1,0 M, not 1.000,0 k
	case size >= 999.95e6:
		scale, suffix = 1e9, "Md"
	case size >= 999.95e3:
		scale, suffix = 1e6, "M"
	}
	return groupDigits(v/scale, 1) + noBreak + suffix
}

// formatChange writes a change in % with its sign.
func formatChange(c *float64) string {
	if c == nil {
		return unknown
	}
	s := groupDigits(*c, 1)
	if *c > 0 && strings.Trim(s, "0,") != "" {
		s = "+" + s
	}
	return s + noBreak + "%"
}

// formatTicks writes the values of an axis in one style. Large values use k,
// M or Md, unless that would need more than two decimals.
func formatTicks(values []float64) []string {
	top, step := 0.0, math.Inf(1)
	for i, v := range values {
		top = max(top, math.Abs(v))
		if i > 0 {
			step = min(step, v-values[i-1])
		}
	}
	scale, suffix := 1.0, ""
	for _, s := range []struct {
		from, scale float64
		suffix      string
	}{{1e9, 1e9, "Md"}, {1e6, 1e6, "M"}, {1e4, 1e3, "k"}} {
		if top >= s.from {
			if decimalsOf(step/s.scale) <= 2 {
				scale, suffix = s.scale, noBreak+s.suffix
			}
			break
		}
	}
	decimals := decimalsOf(step / scale)
	out := make([]string, len(values))
	for i, v := range values {
		s := groupDigits(v/scale, decimals)
		if decimals > 0 {
			s = strings.TrimRight(strings.TrimRight(s, "0"), ",")
		}
		if v != 0 {
			s += suffix
		}
		out[i] = s
	}
	return out
}

// decimalsOf is the number of decimals needed to write step exactly.
func decimalsOf(step float64) int {
	for d := range 12 {
		if x := step * math.Pow(10, float64(d)); math.Abs(x-math.Round(x)) < 1e-6*x {
			return d
		}
	}
	return 12
}
