package report

import (
	_ "embed"
	"fmt"
	"html/template"
	"io"
	"math"
	"strings"
)

//go:embed report.html.tmpl
var pageSource string

var pageTemplate = template.Must(template.New("report").Parse(pageSource))

// View is a report ready to show: every figure is calculated and written as
// text. It feeds the report file and, as JSON, the page of the app.
type View struct {
	Title         string    `json:"title"`
	Period        string    `json:"period"`
	Question      string    `json:"question"`
	Summary       string    `json:"summary"`
	PartialReason string    `json:"partial_reason"`
	Sections      []section `json:"sections"`
	Generated     string    `json:"generated"`
	Model         string    `json:"model"`
	CallsLine     string    `json:"calls_line"`
}

// section is one block, ready to show.
type section struct {
	Heading    string     `json:"heading"`
	Unit       string     `json:"unit"`
	Long       bool       `json:"-"` // may be split across pages
	Problem    string     `json:"problem"`
	Paragraphs []string   `json:"paragraphs"`
	Bullets    []string   `json:"bullets"`
	KPIs       []kpiView  `json:"kpis"`
	Chart      *chart     `json:"-"` // the drawing of the file
	Plot       *plot      `json:"plot"`
	Table      *tableView `json:"table"`
}

type kpiView struct {
	Label     string `json:"label"`
	Value     string `json:"value"`
	Reference string `json:"reference"`
}

type tableView struct {
	Small bool         `json:"-"`
	Head  []cellView   `json:"head"`
	Rows  [][]cellView `json:"rows"`
	Total []cellView   `json:"total"`
}

type cellView struct {
	Text   string   `json:"text"`
	Number bool     `json:"number"`
	Value  *float64 `json:"value"` // to sort the rows, nil when unknown
}

// longTable is the number of rows above which a table may be split.
const longTable = 20

// longKPIs is the same for key figures: two rows on paper.
const longKPIs = 6

// maxCallRows is far above a real run: it stops a damaged trace.
const maxCallRows = 500

// WriteHTML writes the standalone page of a run. content is nil when the run
// ended without an answer: the page then lists the calls and no figure.
func WriteHTML(w io.Writer, t Trace, content *Content) error {
	return pageTemplate.Execute(w, NewView(t, content))
}

// NewView prepares a run to be shown. content is nil as in WriteHTML.
func NewView(t Trace, content *Content) View {
	p := View{
		Title:         t.Title,
		Question:      t.Question,
		PartialReason: t.PartialReason,
		Generated:     t.EndedAt.Format("02/01/2006 à 15:04"),
		Model:         modelText(t),
		CallsLine:     callsLine(t.ToolCalls),
	}
	if content == nil {
		p.Sections = append(p.Sections, callsSection(t.ToolCalls))
	} else {
		p.Period, p.Summary = content.Period, content.Summary
		for _, b := range content.Blocks {
			p.Sections = append(p.Sections, viewBlock(b))
		}
		if len(content.Notes) > 0 {
			p.Sections = append(p.Sections, section{Heading: "Méthode et limites", Bullets: content.Notes})
		}
	}
	return p
}

func modelText(t Trace) string {
	if t.ModelID == "" || t.ModelID == t.Model {
		return t.Model
	}
	return t.Model + " (" + t.ModelID + ")"
}

func callsLine(calls []ToolCall) string {
	failed := 0
	for _, c := range calls {
		if c.Error {
			failed++
		}
	}
	s := fmt.Sprintf("Appels aux données FUDO : %d", len(calls))
	if failed > 0 {
		s += fmt.Sprintf(", dont %d en échec", failed)
	}
	return s + "."
}

func callsSection(calls []ToolCall) section {
	s := section{Heading: "Appels effectués", Long: len(calls) > longTable}
	if len(calls) == 0 {
		s.Paragraphs = []string{"Aucun appel aux données FUDO n'a été fait."}
		return s
	}
	s.Paragraphs = []string{"Le rapport n'a pas pu être rédigé. Il ne contient aucun chiffre."}
	if left := len(calls) - maxCallRows; left > 0 {
		calls = calls[:maxCallRows]
		s.Paragraphs = append(s.Paragraphs, fmt.Sprintf("Les %d derniers appels ne sont pas affichés.", left))
	}
	table := &tableView{Head: []cellView{{Text: "Outil"}, {Text: "Paramètres"}, {Text: "Résultat"}}}
	for _, c := range calls {
		outcome := "reçu"
		switch {
		case c.Interrupted:
			outcome = "interrompu"
		case c.Error:
			outcome = "échec"
		}
		table.Rows = append(table.Rows, []cellView{{Text: c.Name}, {Text: c.ArgsText()}, {Text: outcome}})
	}
	s.Table = table
	return s
}

func viewBlock(b Block) section {
	s := section{Heading: b.Heading}
	if b.Problem != "" {
		s.Problem = b.Problem
		return s
	}
	switch b.Type {
	case "text":
		s.Paragraphs, s.Bullets, s.Long = b.Paragraphs, b.Bullets, true
	case "kpi":
		s.Long = len(b.Items) > longKPIs
		for _, k := range b.Items {
			s.KPIs = append(s.KPIs, viewKPI(k))
		}
	case "table":
		s.Table = viewTable(b)
		s.Long = len(b.Rows) > longTable
	case "bars", "line":
		s.Unit = b.Unit
		c := drawChart(b)
		s.Chart = &c
		s.Plot = newPlot(b)
		if !c.Labelled || c.NamesCut { // values or names are missing
			s.Table = s.Plot.Table
			s.Long = len(b.Labels) > longTable
		}
	}
	return s
}

func viewKPI(k KPI) kpiView {
	show := func(v *float64) string {
		if v == nil {
			return unknown
		}
		return formatUnit(*v, k.Unit)
	}
	v := sum(k.Values)
	out := kpiView{Label: k.Label, Value: show(v)}
	if k.Reference != nil {
		ref := sum(k.Reference.Values)
		out.Reference = fmt.Sprintf("%s par rapport à %s (%s)", formatChange(derive(KindChange, v, ref, nil)), k.Reference.Label, show(ref))
	}
	return out
}

// chartTable lists the values that a chart does not write.
func chartTable(b Block) *tableView {
	t := &tableView{Small: true, Head: []cellView{{}}}
	for _, s := range b.Series {
		t.Head = append(t.Head, cellView{Text: seriesName(b, s), Number: true})
	}
	for i, l := range b.Labels {
		row := []cellView{{Text: l}}
		for _, s := range b.Series {
			row = append(row, numberCell(s.Values[i], b.Unit))
		}
		t.Rows = append(t.Rows, row)
	}
	return t
}

func seriesName(b Block, s Series) string {
	if s.Name == "" {
		return b.Heading
	}
	return s.Name
}

func numberCell(v *float64, unit string) cellView {
	if v == nil {
		return cellView{Text: unknown, Number: true}
	}
	return cellView{Text: formatNumber(*v, unit), Number: true, Value: finite(v)}
}

// finite drops a value too large for a JSON number.
func finite(v *float64) *float64 {
	if v == nil || math.IsInf(*v, 0) || math.IsNaN(*v) {
		return nil
	}
	return v
}

func viewTable(b Block) *tableView {
	t := &tableView{}
	numeric := make([]bool, len(b.Columns))
	totals := make([]*float64, len(b.Columns)) // of every column, for shares
	hasTotal := false
	for i, c := range b.Columns {
		for _, row := range b.Rows {
			numeric[i] = numeric[i] || row[i].Number != nil
		}
		totals[i] = columnTotal(b.Rows, i)
		hasTotal = hasTotal || c.Total
		t.Head = append(t.Head, cellView{Text: withUnit(c.Name, c.Unit), Number: numeric[i]})
	}
	for _, d := range b.Derived {
		unit := "%"
		if d.Kind == KindDifference {
			unit = b.Columns[d.Column].Unit
		}
		t.Head = append(t.Head, cellView{Text: withUnit(d.Name, unit), Number: true})
	}

	derived := func(d Derived, value func(int) *float64) cellView {
		var ref *float64
		if d.Kind != KindShare { // a share has no reference, whatever the model sent
			ref = value(*d.Reference)
		}
		v := derive(d.Kind, value(d.Column), ref, totals[d.Column])
		switch {
		case d.Kind == KindDifference:
			return numberCell(v, b.Columns[d.Column].Unit)
		case d.Kind == KindChange:
			return cellView{Text: formatChange(v), Number: true, Value: finite(v)}
		case v == nil:
			return cellView{Text: unknown, Number: true}
		}
		return cellView{Text: groupDigits(*v, 1) + noBreak + "%", Number: true, Value: finite(v)}
	}

	for _, row := range b.Rows {
		var cells []cellView
		for i, cell := range row {
			switch {
			case cell.Number != nil:
				cells = append(cells, numberCell(cell.Number, b.Columns[i].Unit))
			case cell.Text == "" && numeric[i]:
				cells = append(cells, cellView{Text: unknown, Number: true})
			default:
				cells = append(cells, cellView{Text: cell.Text, Number: numeric[i]})
			}
		}
		for _, d := range b.Derived {
			cells = append(cells, derived(d, func(i int) *float64 { return row[i].Number }))
		}
		t.Rows = append(t.Rows, cells)
	}

	if hasTotal {
		// Only the columns that the model allows to add up count here.
		total := func(i int) *float64 {
			if !b.Columns[i].Total {
				return nil
			}
			return totals[i]
		}
		for i, c := range b.Columns {
			switch {
			case c.Total:
				t.Total = append(t.Total, numberCell(totals[i], c.Unit))
			case i == 0:
				t.Total = append(t.Total, cellView{Text: "Total"})
			default:
				t.Total = append(t.Total, cellView{Number: numeric[i]})
			}
		}
		for _, d := range b.Derived {
			if !b.Columns[d.Column].Total || (d.Kind != KindShare && !b.Columns[*d.Reference].Total) {
				t.Total = append(t.Total, cellView{Number: true})
				continue
			}
			t.Total = append(t.Total, derived(d, total))
		}
	}
	return t
}

func withUnit(name, unit string) string {
	if unit = strings.TrimSpace(unit); unit == "" {
		return name
	}
	return name + " (" + unit + ")"
}
