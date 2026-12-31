package report

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"
)

func render(t *testing.T, tr Trace, c *Content) string {
	t.Helper()
	var b bytes.Buffer
	if err := WriteHTML(&b, tr, c); err != nil {
		t.Fatal(err)
	}
	return b.String()
}

func testTrace() Trace {
	return Trace{
		Title: "Ventes", Question: "Q ?", Model: "sonnet", ModelID: "claude-sonnet-x", Status: StatusComplete,
		EndedAt:   time.Date(2026, 12, 30, 14, 32, 0, 0, time.UTC),
		ToolCalls: []ToolCall{{Name: "get_sales", Args: map[string]any{"t2": "b", "t1": "a"}}, {Name: "get_sales", Error: true}},
	}
}

// sample uses every block type and every kind of chart layout.
const sample = `{"title":"Ventes de tacos 2026","period":"du 1er janvier au 30 juin 2026","summary":"Résumé.","complete":true,
"notes":["Montants fictifs."],
"blocks":[
{"type":"text","heading":"Contexte","paragraphs":["Un paragraphe."],"bullets":["un","deux"]},
{"type":"kpi","items":[
 {"label":"Chiffre d'affaires","values":[1000000,2000000,1500000],"unit":"CLP","reference":{"label":"2025","values":[4000000]}},
 {"label":"Tickets","values":[1234],"unit":"tickets"},
 {"label":"Nouveau","values":[5],"unit":"","reference":{"label":"avant","values":[0]}}]},
{"type":"table","heading":"Par produit","columns":[{"name":"Produit","unit":""},{"name":"2026","unit":"CLP","total":true},{"name":"2025","unit":"CLP","total":true},{"name":"Prix moyen","unit":"CLP"}],
 "rows":[["Tacos XL",3000000,2000000,8500],["Tacos M",1000000,0,6500],["Boissons",0,2000000,null]],
 "derived":[{"name":"Part","kind":"share","column":1},{"name":"Écart","kind":"difference","column":1,"reference":2},{"name":"Évolution","kind":"change_pct","column":1,"reference":2}]},
{"type":"bars","heading":"Par mois","unit":"CLP","labels":["Jan","Fév","Mar","Avr","Mai","Juin"],"series":[{"name":"2026","values":[1200000,1500000,900000,0,-200000,1800000]}]},
{"type":"bars","heading":"Produits","unit":"CLP","labels":["Tacos XL poulet curry","Tacos M bœuf","Menu enfant avec une très longue description du produit"],"series":[{"name":"x","values":[3200000,1500000,250000]}]},
{"type":"bars","heading":"Deux ans","unit":"CLP","labels":["Jan","Fév","Mar"],"series":[{"name":"2025","values":[12000,15000,9000]},{"name":"2026","values":[14000,null,9900]}]},
{"type":"line","heading":"Par jour","unit":"tickets","labels":["1","2","3","4","5","6","7","8","9","10"],"series":[{"name":"midi","values":[10,12,9,14,null,20,22,18,17,25]},{"name":"soir","values":[30,32,29,34,31,40,42,38,37,45]}]}
]}`

func TestWriteHTML_Figures(t *testing.T) {
	got := plain(render(t, testTrace(), parse(t, sample)))
	for _, want := range []string{
		"4.500.000 CLP", "&#43;12,5 % par rapport à 2025 (4.000.000 CLP)", // kpi sum and change
		"n/d par rapport à avant", // zero reference
		`<td class="n">75,0 %</td><td class="n">1.000.000</td><td class="n">&#43;50,0 %</td>`,
		`<td class="n">25,0 %</td><td class="n">1.000.000</td><td class="n">n/d</td>`,
		`<td>Total</td><td class="n">4.000.000</td><td class="n">4.000.000</td><td class="n"></td><td class="n">100,0 %</td><td class="n">0</td><td class="n">0,0 %</td>`,
		"Appels aux données FUDO : 2, dont 1 en échec.",
		"30/12/2026 à 14:32", "Méthode et limites", "<svg",
	} {
		if !strings.Contains(got, want) {
			t.Errorf("page lacks %q", want)
		}
	}
	if strings.Contains(got, "Rapport partiel") || strings.Contains(got, "ZgotmplZ") || strings.Contains(got, "NaN") || strings.Contains(got, "Inf") {
		t.Error("unexpected text in the page")
	}
	if out := os.Getenv("REPORT_SAMPLE"); out != "" { // to look at the layout
		if err := os.WriteFile(out, []byte(render(t, testTrace(), parse(t, sample))), 0o600); err != nil {
			t.Fatal(err)
		}
	}
}

func TestWriteHTML_Partial(t *testing.T) {
	tr := testTrace()
	tr.Status, tr.PartialReason = StatusPartial, "Limite de temps atteinte."
	got := render(t, tr, nil)
	for _, want := range []string{"Rapport partiel", "Limite de temps atteinte.", "t1=a t2=b", "aucun chiffre"} {
		if !strings.Contains(got, want) {
			t.Errorf("page lacks %q", want)
		}
	}
}

// tag matches the start tags of a page.
var tag = regexp.MustCompile(`<([a-zA-Z!][^\s>/]*)[^>]*>`)

func TestWriteHTML_HostileText(t *testing.T) {
	for _, evil := range []string{`<script>alert(1)</script>`, `"><img src=x onerror=alert(1)>`, `</title></style><script src=//e.x>`, "{{.Title}}`${1}"} {
		quoted, _ := json.Marshal(evil)
		// Replace every string of the sample, except the names of the types.
		var v any
		if err := json.Unmarshal([]byte(sample), &v); err != nil {
			t.Fatal(err)
		}
		var poison func(any) any
		poison = func(v any) any {
			switch v := v.(type) {
			case string:
				return json.RawMessage(quoted)
			case []any:
				for i := range v {
					v[i] = poison(v[i])
				}
			case map[string]any:
				for k := range v {
					if k != "type" && k != "kind" && k != "unit" {
						v[k] = poison(v[k])
					}
				}
			}
			return v
		}
		raw, err := json.Marshal(poison(v))
		if err != nil {
			t.Fatal(err)
		}
		// A unit is hostile in a table of its own: mixed units are refused.
		content := parse(t, string(raw))
		content.Blocks = append(content.Blocks,
			block(t, `{"type":"kpi","items":[{"label":"a","values":[1],"unit":`+string(quoted)+`}]}`),
			block(t, `{"type":"table","heading":"H","columns":[{"name":"a","unit":`+string(quoted)+`}],"rows":[[1]]}`),
			block(t, `{"type":"bars","heading":"H","unit":`+string(quoted)+`,"labels":["a"],"series":[{"name":"s","values":[1]}]}`))
		for i, b := range content.Blocks {
			if b.Problem != "" {
				t.Fatalf("block %d refused, so not tested: %s", i, b.Problem)
			}
		}
		tr := testTrace()
		tr.Title, tr.Question, tr.Model, tr.PartialReason = evil, evil, evil, evil
		tr.ToolCalls = []ToolCall{{Name: evil, Args: map[string]any{evil: evil}}}

		for name, page := range map[string]string{"full": render(t, tr, content), "minimal": render(t, tr, nil)} {
			for _, m := range tag.FindAllStringSubmatch(page, -1) {
				switch strings.ToLower(m[1]) {
				case "script", "img", "iframe", "link", "object", "embed", "a", "base":
					t.Errorf("%s page: tag %s", name, m[0])
				}
				if low := strings.ToLower(m[0]); strings.Contains(low, "onerror") || strings.Contains(low, "src=") || strings.Contains(low, "href") {
					t.Errorf("%s page: attribute in %s", name, m[0])
				}
			}
			if strings.Count(page, "<style>") != 1 || strings.Count(page, "<title>") < 1 {
				t.Errorf("%s page: structure changed", name)
			}
		}
	}
}

func TestWriteHTML_NoExternalReference(t *testing.T) {
	got := strings.ToLower(render(t, testTrace(), parse(t, sample)))
	for _, bad := range []string{"<script", "http://", "https://", "src=", "href=", "url(", "@import"} {
		if strings.Contains(got, bad) {
			t.Errorf("page contains %q", bad)
		}
	}
}

func TestWriteHTML_ShareIgnoresItsReference(t *testing.T) {
	for _, ref := range []string{"-1", "0", "2", "99"} {
		b := block(t, `{"type":"table","heading":"H","columns":[{"name":"a","unit":""},{"name":"b","unit":"","total":true}],"rows":[["x",1],["y",3]],"derived":[{"name":"p","kind":"share","column":1,"reference":`+ref+`}]}`)
		if got := plain(render(t, testTrace(), &Content{Blocks: []Block{b}})); !strings.Contains(got, "25,0 %") || !strings.Contains(got, "100,0 %") {
			t.Errorf("reference %s: share missing, problem %q", ref, b.Problem)
		}
	}
}

func TestWriteHTML_UnknownKPI(t *testing.T) {
	b := block(t, `{"type":"kpi","items":[{"label":"CA","values":[null],"unit":"CLP","reference":{"label":"avant","values":[5]}}]}`)
	got := plain(render(t, testTrace(), &Content{Blocks: []Block{b}}))
	if !strings.Contains(got, `"figure">n/d<`) || !strings.Contains(got, "n/d par rapport à avant (5 CLP)") {
		t.Error("an unknown figure must read n/d")
	}
}

// chartBlock returns a chart of n labels of the given width.
func chartBlock(kind string, series, n, width int) Block {
	b := Block{Type: kind, Heading: "H"}
	for i := range n {
		b.Labels = append(b.Labels, fmt.Sprintf("%0*d", width, i))
	}
	for s := range series {
		values := make([]*float64, n)
		for i := range values {
			values[i] = num(float64(100 + i))
		}
		b.Series = append(b.Series, Series{Name: fmt.Sprint(s), Values: values})
	}
	return b
}

func TestChart_EveryLabelIsShownOrInTheTable(t *testing.T) {
	for _, kind := range []string{"bars", "line"} {
		for _, n := range []int{1, 5, 12, 14, 31, 60} {
			for _, width := range []int{2, 5, 12, 20, 40} {
				b := chartBlock(kind, 1, n, width)
				s := viewBlock(b)
				written := 0
				for _, l := range s.Chart.Texts {
					if slices.Contains(b.Labels, l.Text) {
						written++
					}
				}
				if s.Table == nil && written < n {
					t.Errorf("%s, %d labels of %d: %d written and no table", kind, n, width, written)
				}
			}
		}
	}
}

func TestDrawColumns_GroupsDoNotOverlap(t *testing.T) {
	for series := 1; series <= maxSeries; series++ {
		for _, n := range []int{1, 12, 31, 53, 60} {
			c := drawChart(chartBlock("bars", series, n, 2))
			spans := make([][2]float64, n) // of the group of each label
			for i, bar := range c.Bars {
				var x, y0, y1 float64
				if _, err := fmt.Sscanf(bar.Path, "M%f %fV%fQ", &x, &y0, &y1); err != nil {
					t.Fatal(err)
				}
				label := i % n
				if spans[label][0] == 0 {
					spans[label][0] = x
				}
				spans[label][1] = x
			}
			for i := 1; i < n; i++ {
				if spans[i][0] <= spans[i-1][1] {
					t.Fatalf("%d series, %d labels: group %d starts at %v, before the last bar of the former at %v", series, n, i, spans[i][0], spans[i-1][1])
				}
			}
		}
	}
}

func TestDrawChart_FitsOnAPage(t *testing.T) {
	for series := 1; series <= maxSeries; series++ {
		for _, n := range []int{1, 12, 20, 60} {
			for _, width := range []int{10, 40} {
				if c := drawChart(chartBlock("bars", series, n, width)); c.Height > 900 {
					t.Errorf("%d series, %d labels of %d: height %v", series, n, width, c.Height)
				}
			}
		}
	}
}

func TestDrawLines_IsolatedPointHasADot(t *testing.T) {
	b := chartBlock("line", 1, 40, 2)
	b.Series[0].Values[9], b.Series[0].Values[11] = nil, nil
	if c := drawChart(b); len(c.Dots) != 1 {
		t.Errorf("%d dots, want 1", len(c.Dots))
	}
}

func TestDrawChart_StaysInside(t *testing.T) {
	for _, b := range parse(t, sample).Blocks {
		if b.Type != "bars" && b.Type != "line" {
			continue
		}
		c := drawChart(b)
		for _, l := range c.Texts {
			start := l.X
			switch l.Anchor {
			case "middle":
				start -= textWidth(l.Text) / 2
			case "end":
				start -= textWidth(l.Text)
			}
			if start < -1 || start+textWidth(l.Text) > c.Width+1 || l.Y < 0 || l.Y > c.Height {
				t.Errorf("%s: text %q outside the drawing (%v, %v)", b.Heading, l.Text, l.X, l.Y)
			}
		}
	}
}

func TestDrawChart_ExtremeValues(t *testing.T) {
	for _, values := range []string{"[0]", "[5]", "[-5]", "[1e15]", "[1e-9]", "[0.1,null,-0.1]", "[1000001,1000002]", "[12,12.000000000000002]", "[5e-324]", "[5e-324,1e15]"} {
		for _, kind := range []string{"bars", "line"} {
			n := strings.Count(values, ",") + 1
			labels, _ := json.Marshal(strings.Fields(strings.Repeat("x ", n)))
			b := block(t, `{"type":"`+kind+`","heading":"H","labels":`+string(labels)+`,"series":[{"name":"s","values":`+values+`}]}`)
			tr := render(t, testTrace(), &Content{Blocks: []Block{b}})
			if strings.Contains(tr, "NaN") || strings.Contains(tr, "Inf") || b.Problem != "" {
				t.Errorf("%s %s: bad geometry %q", kind, values, b.Problem)
			}
		}
	}
}
