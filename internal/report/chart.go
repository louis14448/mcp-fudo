package report

import (
	"fmt"
	"math"
	"strings"
	"unicode/utf8"
)

// chart is the geometry of an SVG drawing. The template writes it; every
// text goes through its escaping.
type chart struct {
	Width, Height float64
	Grid          []segment
	Baseline      segment
	Bars          []shape
	Lines         []shape
	Dots          []dot
	Texts         []label
	Legend        []legendEntry
	Labelled      bool // every value is written on the drawing
	NamesCut      bool // some labels are shortened or left out
}

type segment struct{ X1, Y1, X2, Y2 float64 }

type shape struct {
	Path  string
	Color int // 1 to maxSeries
	Tip   string
}

type dot struct {
	X, Y  float64
	Color int
	Tip   string
}

type label struct {
	X, Y   float64
	Anchor string // start, middle or end
	Text   string
	Strong bool // a value, not an axis text
}

type legendEntry struct {
	Color int
	Name  string
}

const (
	chartWidth   = 720.0
	charWidth    = 6.3 // average at the 11 px of the axis texts
	barMax       = 24.0
	barGap       = 2.0
	labelledMax  = 14 // above it, values go to the table under the chart
	verticalMax  = 12 // longest label of a vertical bar chart, in characters
	rowLabelMax  = 34 // longest label of a horizontal bar chart
	rowsMax      = 20 // most labels that turn crowded columns into rows
	axisRoom     = 60.0
	rowsHeight   = 860.0 // a drawing cannot be split: it must fit on an A4 page
	plotHeight   = 220.0
	marginTop    = 18.0
	marginBottom = 26.0
)

func textWidth(s string) float64 { return float64(utf8.RuneCountInString(s)) * charWidth }

// drawChart lays out a checked bars or line block.
func drawChart(b Block) chart {
	c := chart{Width: chartWidth}
	if len(b.Series) > 1 {
		for i, s := range b.Series {
			c.Legend = append(c.Legend, legendEntry{Color: i + 1, Name: s.Name})
		}
	}
	c.Labelled = len(b.Series) == 1 && len(b.Labels) <= labelledMax
	switch {
	case b.Type == "line":
		c.drawLines(b)
	case inRows(b):
		c.drawRows(b)
	default:
		c.drawColumns(b)
	}
	return c
}

// inRows tells whether bars are horizontal: their labels are long.
func inRows(b Block) bool { return longestLabel(b.Labels) > verticalMax || crowded(b.Labels) }

// crowded tells whether a few labels are too wide to fit under columns. With
// many labels, usually dates, columns keep only some of them.
func crowded(labels []string) bool {
	return len(labels) <= rowsMax && labelRoom(labels)*float64(len(labels)) > chartWidth-axisRoom
}

// labelRoom is the width of the widest label and its margin.
func labelRoom(labels []string) float64 { return float64(longestLabel(labels))*charWidth + 8 }

func longestLabel(labels []string) int {
	n := 0
	for _, l := range labels {
		n = max(n, utf8.RuneCountInString(l))
	}
	return n
}

// bounds returns the lowest and highest value; withZero includes zero.
func bounds(series []Series, withZero bool) (lo, hi float64) {
	lo, hi = math.Inf(1), math.Inf(-1)
	for _, s := range series {
		for _, v := range s.Values {
			if v != nil {
				lo, hi = min(lo, *v), max(hi, *v)
			}
		}
	}
	if withZero {
		lo, hi = min(lo, 0), max(hi, 0)
	}
	return lo, hi
}

// ticks returns round axis values that cover lo to hi.
func ticks(lo, hi float64) []float64 {
	// Values that differ only by rounding noise count as equal: a step that
	// small would be lost in the precision of the values.
	if hi-lo <= 1e-9*max(math.Abs(lo), math.Abs(hi)) {
		lo, hi = min(lo, 0), max(hi, 0)
	}
	if hi-lo < 1e-9 {
		lo, hi = 0, 1
	}
	raw := (hi - lo) / 4
	power := math.Pow(10, math.Floor(math.Log10(raw)))
	step := 10 * power
	for _, m := range []float64{1, 2, 2.5, 5} {
		if m*power >= raw {
			step = m * power
			break
		}
	}
	first := math.Floor(lo / step)
	out := make([]float64, int(math.Ceil(hi/step)-first)+1)
	for i := range out {
		out[i] = (first + float64(i)) * step
	}
	return out
}

// verticalAxis draws the grid of a chart whose values go upwards and
// returns the left edge of the plot and the position of a value.
func (c *chart) verticalAxis(values []float64) (left float64, y func(float64) float64) {
	c.Height = marginTop + plotHeight + marginBottom
	texts := formatTicks(values)
	for _, t := range texts {
		left = max(left, textWidth(t))
	}
	left += 8
	lo, hi := values[0], values[len(values)-1]
	y = func(v float64) float64 { return marginTop + (hi-v)/(hi-lo)*plotHeight }
	for i, v := range values {
		line := segment{left, y(v), c.Width, y(v)}
		if v == 0 {
			c.Baseline = line
		} else {
			c.Grid = append(c.Grid, line)
		}
		c.Texts = append(c.Texts, label{X: left - 6, Y: y(v) + 4, Anchor: "end", Text: texts[i]})
	}
	return left, y
}

// timeLabels writes the labels under the plot, skipping some when tight.
func (c *chart) timeLabels(labels []string, x func(int) float64, band float64) {
	every := max(1, int(math.Ceil(labelRoom(labels)/band)))
	c.NamesCut = every > 1
	for i := 0; i < len(labels); i += every {
		half := textWidth(labels[i]) / 2
		c.Texts = append(c.Texts, label{
			X: min(max(x(i), half), c.Width-half), Y: c.Height - 8, Anchor: "middle", Text: labels[i],
		})
	}
}

func tip(b Block, s Series, i int) string {
	t := b.Labels[i] + " : " + formatUnit(*s.Values[i], b.Unit)
	if len(b.Series) > 1 {
		t = s.Name + ", " + t
	}
	return t
}

func (c *chart) drawColumns(b Block) {
	left, y := c.verticalAxis(axisValues(b))
	band := (c.Width - left) / float64(len(b.Labels))
	n := float64(len(b.Series))
	gap := barGap
	width := min(barMax, (band*0.75-gap*(n-1))/n)
	if width < barGap { // no room for a gap
		gap, width = 0, band*0.8/n
	}
	group := width*n + gap*(n-1)
	center := func(i int) float64 { return left + band*(float64(i)+0.5) }

	// Values are written above the columns only when they fit side by side.
	if c.Labelled {
		for _, v := range b.Series[0].Values {
			if v != nil && textWidth(formatNumber(*v, b.Unit)) > band {
				c.Labelled = false
			}
		}
	}
	for si, s := range b.Series {
		for i, v := range s.Values {
			if v == nil {
				continue
			}
			x := center(i) - group/2 + float64(si)*(width+gap)
			c.Bars = append(c.Bars, shape{Path: columnPath(x, width, y(0), y(*v)), Color: si + 1, Tip: tip(b, s, i)})
			if c.Labelled {
				ty := y(*v) - 5
				if *v < 0 {
					ty = y(*v) + 13
				}
				c.Texts = append(c.Texts, label{X: center(i), Y: ty, Anchor: "middle", Text: formatNumber(*v, b.Unit), Strong: true})
			}
		}
	}
	c.timeLabels(b.Labels, center, band)
}

// drawRows draws horizontal bars, for long labels such as product names.
func (c *chart) drawRows(b Block) {
	n := float64(len(b.Series))
	width, gap := 16.0, barGap
	if n > 1 {
		width = 10
	}
	band := width*n + gap*(n-1) + 10
	if limit := rowsHeight / float64(len(b.Labels)); band > limit {
		band = limit
		if width = (band*0.75 - gap*(n-1)) / n; width < barGap {
			gap, width = 0, band*0.75/n
		}
	}
	group := width*n + gap*(n-1)
	bottom := marginBottom
	c.Height = 4 + band*float64(len(b.Labels)) + bottom

	texts := make([]string, len(b.Labels))
	left := 0.0
	for i, l := range b.Labels {
		texts[i] = cut(l, rowLabelMax)
		c.NamesCut = c.NamesCut || texts[i] != l
		left = max(left, textWidth(texts[i]))
	}
	left += 8
	values := axisValues(b)
	lo, hi := values[0], values[len(values)-1]
	right := c.Width - 16
	if c.Labelled {
		room := 0.0
		for _, v := range b.Series[0].Values {
			if v != nil {
				room = max(room, textWidth(formatNumber(*v, b.Unit)))
			}
		}
		right -= room
		if lo < 0 {
			left += room
		}
	}
	x := func(v float64) float64 { return left + (v-lo)/(hi-lo)*(right-left) }
	for i, t := range formatTicks(values) {
		line := segment{x(values[i]), 0, x(values[i]), c.Height - bottom}
		if values[i] == 0 {
			c.Baseline = line
		} else {
			c.Grid = append(c.Grid, line)
		}
		c.Texts = append(c.Texts, label{X: x(values[i]), Y: c.Height - 8, Anchor: "middle", Text: t})
	}
	for i, t := range texts {
		top := 4 + band*float64(i) + (band-group)/2
		c.Texts = append(c.Texts, label{X: 0, Y: top + group/2 + 4, Anchor: "start", Text: t})
		for si, s := range b.Series {
			v := s.Values[i]
			if v == nil {
				continue
			}
			c.Bars = append(c.Bars, shape{Path: rowPath(top+float64(si)*(width+gap), width, x(0), x(*v)), Color: si + 1, Tip: tip(b, s, i)})
			if c.Labelled {
				l := label{X: x(*v) + 5, Y: top + group/2 + 4, Anchor: "start", Text: formatNumber(*v, b.Unit), Strong: true}
				if *v < 0 {
					l.X, l.Anchor = x(*v)-5, "end"
				}
				c.Texts = append(c.Texts, l)
			}
		}
	}
}

// axisValues returns the values written on the axis of a chart.
func axisValues(b Block) []float64 {
	if b.Type != "line" {
		return ticks(bounds(b.Series, true))
	}
	lo, hi := bounds(b.Series, false)
	// Start at zero unless the values are close together and far from it.
	if lo > 0 && lo < hi*0.7 {
		lo = 0
	}
	if hi < 0 && hi > lo*0.7 {
		hi = 0
	}
	return ticks(lo, hi)
}

func (c *chart) drawLines(b Block) {
	left, y := c.verticalAxis(axisValues(b))
	band := (c.Width - left) / float64(len(b.Labels))
	x := func(i int) float64 { return left + band*(float64(i)+0.5) }
	if c.Labelled {
		for _, v := range b.Series[0].Values {
			if v != nil && textWidth(formatNumber(*v, b.Unit)) > band {
				c.Labelled = false
			}
		}
	}
	for si, s := range b.Series {
		var path strings.Builder
		pen := "M"
		for i, v := range s.Values {
			if v == nil {
				pen = "M" // a missing figure leaves a gap
				continue
			}
			fmt.Fprintf(&path, "%s%.1f %.1f", pen, x(i), y(*v))
			pen = "L"
			alone := (i == 0 || s.Values[i-1] == nil) && (i == len(s.Values)-1 || s.Values[i+1] == nil)
			if len(b.Labels) <= 31 || alone { // a line through one point is invisible
				c.Dots = append(c.Dots, dot{X: x(i), Y: y(*v), Color: si + 1, Tip: tip(b, s, i)})
			}
			if c.Labelled {
				c.Texts = append(c.Texts, label{X: x(i), Y: y(*v) - 9, Anchor: "middle", Text: formatNumber(*v, b.Unit), Strong: true})
			}
		}
		c.Lines = append(c.Lines, shape{Path: path.String(), Color: si + 1, Tip: s.Name})
	}
	c.timeLabels(b.Labels, x, band)
}

// columnPath is a column from the baseline y0 to y1 with a rounded end.
func columnPath(x, w, y0, y1 float64) string {
	r := min(4, w/2, math.Abs(y1-y0))
	d := r
	if y1 > y0 {
		d = -r // below the baseline
	}
	return fmt.Sprintf("M%.1f %.1fV%.1fQ%.1f %.1f %.1f %.1fH%.1fQ%.1f %.1f %.1f %.1fV%.1fZ",
		x, y0, y1+d, x, y1, x+r, y1, x+w-r, x+w, y1, x+w, y1+d, y0)
}

// rowPath is a horizontal bar from the baseline x0 to x1 with a rounded end.
func rowPath(y, w, x0, x1 float64) string {
	r := min(4, w/2, math.Abs(x1-x0))
	d := -r
	if x1 < x0 {
		d = r
	}
	return fmt.Sprintf("M%.1f %.1fH%.1fQ%.1f %.1f %.1f %.1fV%.1fQ%.1f %.1f %.1f %.1fH%.1fZ",
		x0, y, x1+d, x1, y, x1, y+r, y+w-r, x1, y+w, x1+d, y+w, x0)
}
