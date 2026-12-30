package report

import (
	"math"
	"strconv"
	"strings"
)

// unknown is shown for a figure that cannot be computed.
const unknown = "n/d"

func sum(values []float64) float64 {
	var s float64
	for _, v := range values {
		s += v
	}
	return s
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

// columnTotal adds up column i. It has no value when a cell is not a number:
// the sum of the other cells would look like a real total.
func columnTotal(rows [][]Cell, i int) *float64 {
	var total float64
	for _, row := range rows {
		if row[i].Number == nil {
			return nil
		}
		total += *row[i].Number
	}
	return &total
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
	thinSpace = "\u202f" // between groups of three digits
	noBreak   = "\u00a0" // before a unit
	minus     = "\u2212"
)

func isCLP(unit string) bool {
	u := strings.ToUpper(strings.TrimSpace(unit))
	return u == "CLP" || u == "$"
}

// formatNumber writes v the French way: 1 234,5. CLP has no decimals.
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
			b.WriteString(thinSpace)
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

// formatTick writes an axis value; compact uses k and M.
func formatTick(v float64, compact bool) string {
	suffix := ""
	if compact && v != 0 {
		switch a := math.Abs(v); {
		case a >= 1e9:
			v, suffix = v/1e9, noBreak+"Md"
		case a >= 1e6:
			v, suffix = v/1e6, noBreak+"M"
		case a >= 1e3:
			v, suffix = v/1e3, noBreak+"k"
		}
	}
	s := groupDigits(v, 3)
	s = strings.TrimRight(strings.TrimRight(s, "0"), ",")
	return s + suffix
}
