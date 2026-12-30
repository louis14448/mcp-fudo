package report

import (
	"strings"
	"testing"
)

func num(v float64) *float64 { return &v }

// plain replaces the special spaces and the minus sign, for readable tests.
func plain(s string) string {
	return strings.NewReplacer(thinSpace, " ", noBreak, " ", minus, "-").Replace(s)
}

func TestSumAndChange(t *testing.T) {
	if got := sum([]float64{1000, 2000.5, -0.5}); got != 3000 {
		t.Errorf("sum = %v", got)
	}
	for _, c := range []struct {
		v, ref float64
		want   string
	}{
		{120, 100, "+20,0 %"},
		{80, 100, "-20,0 %"},
		{100, 100, "0,0 %"},
		{100.001, 100, "0,0 %"},
		{0, 100, "-100,0 %"},
		{5, 0, "n/d"},
		{0, 0, "n/d"},
		{-50, -100, "+50,0 %"}, // a smaller loss is an improvement
	} {
		if got := plain(formatChange(change(c.v, c.ref))); got != c.want {
			t.Errorf("change(%v, %v) = %q, want %q", c.v, c.ref, got, c.want)
		}
	}
}

func TestColumnTotal(t *testing.T) {
	rows := [][]Cell{{{Number: num(10)}, {Number: num(1)}}, {{Number: num(30)}, {}}}
	if got := columnTotal(rows, 0); got == nil || *got != 40 {
		t.Errorf("total = %v, want 40", got)
	}
	if got := columnTotal(rows, 1); got != nil {
		t.Errorf("total with an unknown cell = %v, want none", *got)
	}
}

func TestDerive(t *testing.T) {
	for name, c := range map[string]struct {
		kind          string
		v, ref, total *float64
		want          *float64
	}{
		"share":                {KindShare, num(10), nil, num(40), num(25)},
		"share of zero":        {KindShare, num(0), nil, num(0), nil},
		"share, unknown total": {KindShare, num(1), nil, nil, nil},
		"difference":           {KindDifference, num(10), num(15), nil, num(-5)},
		"difference, unknown":  {KindDifference, num(10), nil, nil, nil},
		"change":               {KindChange, num(150), num(100), nil, num(50)},
		"change from zero":     {KindChange, num(150), num(0), nil, nil},
		"unknown value":        {KindChange, nil, num(1), nil, nil},
	} {
		got := derive(c.kind, c.v, c.ref, c.total)
		if (got == nil) != (c.want == nil) || (got != nil && *got != *c.want) {
			t.Errorf("%s: got %v, want %v", name, got, c.want)
		}
	}
}

func TestFormat(t *testing.T) {
	for _, c := range []struct {
		v    float64
		unit string
		want string
	}{
		{1234567, "CLP", "1 234 567 CLP"},
		{1234.6, "$", "1 235 CLP"},
		{-1234567, "CLP", "-1 234 567 CLP"},
		{-0.2, "CLP", "0 CLP"},
		{0, "", "0"},
		{999, "tickets", "999 tickets"},
		{12.345, "kg", "12,35 kg"},
		{12.34, "%", "12,3 %"},
	} {
		if got := plain(formatUnit(c.v, c.unit)); got != c.want {
			t.Errorf("formatUnit(%v, %q) = %q, want %q", c.v, c.unit, got, c.want)
		}
	}
	for v, want := range map[float64]string{0: "0", 20000: "20 k", 1500000: "1,5 M", -2e9: "-2 Md", 100: "100"} {
		if got := plain(formatTick(v, true)); got != want {
			t.Errorf("formatTick(%v) = %q, want %q", v, got, want)
		}
	}
	if got := plain(formatTick(2500, false)); got != "2 500" {
		t.Errorf("formatTick = %q", got)
	}
}
