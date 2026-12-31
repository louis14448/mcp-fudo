package report

// plot is a chart as the page of the app draws it: the values to place the
// marks, and the texts to write beside them.
type plot struct {
	Kind   string       `json:"kind"`
	Labels []string     `json:"labels"`
	Series []plotSeries `json:"series"`
	Ticks  []tick       `json:"ticks"` // the first and the last are the ends of the axis
	Table  *tableView   `json:"table"`
}

type plotSeries struct {
	Name   string     `json:"name"`
	Values []*float64 `json:"values"` // nil is a missing figure
	Texts  []string   `json:"texts"`
	Short  []string   `json:"short"` // to write on the drawing
}

type tick struct {
	Value float64 `json:"value"`
	Text  string  `json:"text"`
}

// Kinds of plots.
const (
	plotLine    = "line"
	plotColumns = "columns"
	plotRows    = "rows"
)

// newPlot prepares a checked bars or line block.
func newPlot(b Block) *plot {
	p := &plot{Kind: plotColumns, Labels: b.Labels, Table: chartTable(b)}
	switch {
	case b.Type == "line":
		p.Kind = plotLine
	case inRows(b):
		p.Kind = plotRows
	}
	for _, s := range b.Series {
		out := plotSeries{Name: seriesName(b, s), Values: s.Values}
		for _, v := range s.Values {
			text, short := unknown, unknown
			if v != nil {
				text, short = formatUnit(*v, b.Unit), formatShort(*v, b.Unit)
			}
			out.Texts, out.Short = append(out.Texts, text), append(out.Short, short)
		}
		p.Series = append(p.Series, out)
	}
	values := axisValues(b)
	for i, text := range formatTicks(values) {
		p.Ticks = append(p.Ticks, tick{Value: values[i], Text: text})
	}
	return p
}
