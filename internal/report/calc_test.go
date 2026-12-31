package report

import (
	"strings"
	"testing"
)

func num(v float64) *float64 { return &v }

// plain replaces the special spaces and the minus sign, for readable tests.
func plain(s string) string {
	return strings.NewReplacer(noBreak, " ", minus, "-").Replace(s)
}

func TestSumAndChange(t *testing.T) {
	if got := sum([]*float64{num(1000), num(2000.5), num(-0.5)}); got == nil || *got != 3000 {
		t.Errorf("sum = %v", got)
	}
	if got := sum([]*float64{num(1000), nil}); got != nil {
		t.Errorf("sum with an unknown figure = %v, want none", *got)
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

func TestTermsAreAddedUp(t *testing.T) {
	table := block(t, `{"type":"table","heading":"H","columns":[{"name":"m","unit":""},{"name":"CA","unit":"CLP","total":true}],"rows":[["jan",[1000,200,30]],["fév",770]]}`)
	if got := columnTotal(table.Rows, 1); table.Problem != "" || got == nil || *got != 2000 || *table.Rows[0][1].Number != 1230 {
		t.Errorf("table = %+v", table)
	}
	chart := block(t, `{"type":"bars","heading":"H","labels":["a","b","c","d"],"series":[{"name":"s","values":[[1,2,3],4,null,[1,null]]}]}`)
	if v := chart.Series; chart.Problem != "" || *v[0].Values[0] != 6 || *v[0].Values[1] != 4 || v[0].Values[2] != nil || v[0].Values[3] != nil {
		t.Errorf("chart = %+v", chart)
	}
	for _, bad := range []string{`[]`, `[1,"2"]`, `[[1]]`, `"5"`, `[1e300]`, `{}`} {
		if b := block(t, `{"type":"bars","heading":"H","labels":["a"],"series":[{"name":"s","values":[`+bad+`]}]}`); b.Problem == "" {
			t.Errorf("value %s accepted", bad)
		}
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
		{1234567, "CLP", "1.234.567 CLP"},
		{1234.6, "$", "1.235 CLP"},
		{-1234567, "CLP", "-1.234.567 CLP"},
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
	for want, values := range map[string][]float64{
		"0|2.500|5.000":         {0, 2500, 5000},
		"0|10 k|20 k":           {0, 10000, 20000},
		"0|0,5 M|1 M|1,5 M":     {0, 5e5, 1e6, 1.5e6},
		"-2 Md|0|2 Md":          {-2e9, 0, 2e9},
		"45.000.000|45.000.250": {45e6, 45000250},
		"1,0002|1,0004|1,0006":  {1.0002, 1.0004, 1.0006},
		"0|0,1|0,2|0,3":         {0, 0.1, 0.2, 0.30000000000000004},
	} {
		if got := plain(strings.Join(formatTicks(values), "|")); got != want {
			t.Errorf("formatTicks(%v) = %q, want %q", values, got, want)
		}
	}
}

func TestTicks(t *testing.T) {
	for _, c := range [][2]float64{
		{12, 12.000000000000002}, {0.3, 0.30000000000000004}, {8541.666666666666, 8541.666666666668}, {-12.000000000000002, -12},
		{5e-324, 5e-324}, {0, 5e-324}, {0, 0}, {5, 5}, {-1e15, 1e15}, {1e15 - 1, 1e15}, {0, 1e-9}, {999999, 1000001},
	} {
		got := ticks(c[0], c[1])
		if len(got) < 2 || len(got) > 8 || got[0] > c[0] || got[len(got)-1] < c[1] {
			t.Errorf("ticks(%v, %v) = %v", c[0], c[1], got)
		}
		for i := 1; i < len(got); i++ {
			if got[i] <= got[i-1] {
				t.Errorf("ticks(%v, %v) do not grow: %v", c[0], c[1], got)
			}
		}
	}
}

func TestFormatShort(t *testing.T) {
	for _, tc := range []struct {
		v    float64
		unit string
		want string
	}{
		{0, "CLP", "0"},
		{9999, "CLP", "9.999"},
		{12.5, "%", "12,5"},
		{10000, "CLP", "10,0 k"},
		{97800, "CLP", "97,8 k"},
		{-184000, "CLP", "-184,0 k"},
		{999949, "CLP", "999,9 k"},
		{999960, "CLP", "1,0 M"}, // not 1.000,0 k
		{22436000, "CLP", "22,4 M"},
		{5040000, "", "5,0 M"},
		{999960000, "CLP", "1,0 Md"},
		{1.5e13, "CLP", "15.000,0 Md"},
	} {
		if got := plain(formatShort(tc.v, tc.unit)); got != tc.want {
			t.Errorf("formatShort(%v, %q) = %q, want %q", tc.v, tc.unit, got, tc.want)
		}
	}
}
