package report

import (
	"encoding/json"
	"html"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"
)

// The files of testdata were written before the page of the app shared this
// code. Set REPORT_UPDATE to write them again after a wanted change.
func TestWriteHTML_Unchanged(t *testing.T) {
	partial := testTrace()
	partial.Status, partial.PartialReason = StatusPartial, "Limite de temps atteinte."
	for name, got := range map[string]string{
		"sample.html":  render(t, testTrace(), parse(t, sample)),
		"partial.html": render(t, partial, nil),
	} {
		path := filepath.Join("testdata", name)
		if os.Getenv("REPORT_UPDATE") != "" {
			if err := os.WriteFile(path, []byte(got), 0o600); err != nil {
				t.Fatal(err)
			}
		}
		want, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		if got != string(want) {
			t.Errorf("%s: the report file changed", name)
		}
	}
}

// decoded returns the view as the page receives it.
func decoded(t *testing.T, v View) map[string]any {
	t.Helper()
	data, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	var out map[string]any
	if err := json.Unmarshal(data, &out); err != nil {
		t.Fatal(err)
	}
	return out
}

func TestView_SameFiguresAsTheFile(t *testing.T) {
	c := parse(t, sample)
	file := html.UnescapeString(render(t, testTrace(), c))
	seen := 0
	var check func(key string, v any)
	check = func(key string, v any) {
		switch v := v.(type) {
		case string:
			if key == "kind" || key == "short" || v == "" { // short: a drawing of the page only
				return
			}
			seen++
			if !strings.Contains(file, v) {
				t.Errorf("%s %q is not in the file", key, v)
			}
		case []any:
			for _, x := range v {
				check(key, x)
			}
		case map[string]any:
			for k, x := range v {
				check(k, x)
			}
		}
	}
	check("", decoded(t, NewView(testTrace(), c)))
	if seen < 150 {
		t.Errorf("only %d texts compared", seen)
	}
}

var fileCell = regexp.MustCompile(`<td[^>]*>([^<]*)</td>`)

// The cells of the page are those of the file, in the same order.
func TestView_SameCellsAsTheFile(t *testing.T) {
	c := parse(t, sample)
	var file, page []string
	for _, m := range fileCell.FindAllStringSubmatch(render(t, testTrace(), c), -1) {
		file = append(file, html.UnescapeString(m[1]))
	}
	for _, s := range NewView(testTrace(), c).Sections {
		if s.Table == nil {
			continue
		}
		for _, row := range append(slices.Clone(s.Table.Rows), s.Table.Total) {
			for _, c := range row {
				page = append(page, c.Text)
			}
		}
	}
	if len(page) < 50 || !slices.Equal(file, page) {
		t.Errorf("cells of the file:\n%q\ncells of the page:\n%q", file, page)
	}
}

func TestView_Plot(t *testing.T) {
	v := NewView(testTrace(), parse(t, sample))
	var kinds []string
	for _, s := range v.Sections {
		if s.Plot == nil {
			continue
		}
		p := s.Plot
		kinds = append(kinds, p.Kind)
		lo, hi := p.Ticks[0].Value, p.Ticks[len(p.Ticks)-1].Value
		for si, series := range p.Series {
			if len(series.Values) != len(p.Labels) || len(series.Texts) != len(p.Labels) || len(series.Short) != len(p.Labels) || len(p.Table.Rows) != len(p.Labels) {
				t.Fatalf("%s: lengths differ", s.Heading)
			}
			for i, value := range series.Values {
				if value == nil {
					if series.Texts[i] != unknown || series.Short[i] != unknown || p.Table.Rows[i][si+1].Text != unknown {
						t.Errorf("%s: missing value written %q", s.Heading, series.Texts[i])
					}
					continue
				}
				if series.Short[i] != formatShort(*value, s.Unit) {
					t.Errorf("%s: %v written %q", s.Heading, *value, series.Short[i])
				}
				if *value < lo || *value > hi {
					t.Errorf("%s: %v is outside the axis %v to %v", s.Heading, *value, lo, hi)
				}
			}
		}
	}
	if got := strings.Join(kinds, " "); got != "columns rows columns line" {
		t.Errorf("kinds = %s", got)
	}
}

func TestView_RawValues(t *testing.T) {
	v := NewView(testTrace(), parse(t, sample))
	table := v.Sections[2].Table
	for r, row := range table.Rows {
		for i, c := range row {
			if known := c.Number && c.Text != unknown; (c.Value != nil) != known {
				t.Errorf("row %d, column %d: text %q, value %v", r, i, c.Text, c.Value)
			}
		}
	}
	if got := table.Rows[0][4].Value; got == nil || *got != 75 {
		t.Errorf("share = %v, want 75", got)
	}
	// A change from a tiny reference is too large for a JSON number.
	huge := `{"title":"T","period":"","summary":"","complete":true,"notes":[],"blocks":[{"type":"table","heading":"H","columns":[{"name":"a"},{"name":"b"}],"rows":[[1e15,1e-300]],
		"derived":[{"name":"c","kind":"change_pct","column":0,"reference":1}]}]}`
	v = NewView(testTrace(), parse(t, huge))
	if table := v.Sections[0].Table; table == nil || table.Rows[0][2].Value != nil {
		t.Errorf("section = %+v", v.Sections[0])
	}
	if _, err := json.Marshal(v); err != nil {
		t.Error(err)
	}
}

func TestView_WithoutAnswer(t *testing.T) {
	v := decoded(t, NewView(testTrace(), nil))
	if data, _ := json.Marshal(v); !strings.Contains(string(data), "t1=a t2=b") || !strings.Contains(string(data), "aucun chiffre") {
		t.Errorf("view = %s", data)
	}
}
