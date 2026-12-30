// Package report turns the structured answer of a model into local files:
// a standalone HTML page, an A4 PDF and a JSON trace. All arithmetic and all
// layout happen here; the model only supplies text and raw numbers.
package report

import (
	"bytes"
	_ "embed"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"strings"
	"unicode/utf8"
)

// Schema is the JSON schema of Content, given to the model.
//
//go:embed schema.json
var Schema string

// Content is the structured answer of the model.
type Content struct {
	Title    string
	Period   string
	Summary  string
	Complete bool
	Blocks   []Block
	Notes    []string
}

// Block is one part of the report. Type tells which fields are used. Problem
// is set when the block is invalid: only the problem is then shown.
type Block struct {
	Type    string `json:"type"`
	Heading string `json:"heading"`

	Paragraphs []string `json:"paragraphs"` // text
	Bullets    []string `json:"bullets"`

	Items []KPI `json:"items"` // kpi

	Columns []Column  `json:"columns"` // table
	Rows    [][]Cell  `json:"rows"`
	Derived []Derived `json:"derived"`

	Unit   string   `json:"unit"` // bars, line
	Labels []string `json:"labels"`
	Series []Series `json:"series"`

	Problem string `json:"-"`
}

// KPI is a key figure: the sum of Values, with an optional reference.
type KPI struct {
	Label     string     `json:"label"`
	Values    []*float64 `json:"values"` // nil is an unknown figure
	Unit      string     `json:"unit"`
	Reference *Reference `json:"reference"`
}

type Reference struct {
	Label  string     `json:"label"`
	Values []*float64 `json:"values"`
}

type Column struct {
	Name  string `json:"name"`
	Unit  string `json:"unit"`
	Total bool   `json:"total"`
}

// Derived is a table column computed from one or two others.
type Derived struct {
	Name      string `json:"name"`
	Kind      string `json:"kind"`
	Column    int    `json:"column"`
	Reference *int   `json:"reference"`
}

// Kinds of derived columns.
const (
	KindShare      = "share"
	KindDifference = "difference"
	KindChange     = "change_pct"
)

type Series struct {
	Name   string
	Values []*float64 // nil is a missing figure
}

func (s *Series) UnmarshalJSON(data []byte) error {
	var raw struct {
		Name   string            `json:"name"`
		Values []json.RawMessage `json:"values"`
	}
	if err := json.Unmarshal(data, &raw); err != nil {
		return err
	}
	*s = Series{Name: raw.Name, Values: make([]*float64, len(raw.Values))}
	for i, v := range raw.Values {
		if v[0] == '"' { // even empty: it would read as a missing figure
			return errors.New("text in a series")
		}
		var c Cell
		if err := json.Unmarshal(v, &c); err != nil {
			return err
		}
		s.Values[i] = c.Number
	}
	return nil
}

// Cell is a table cell: a number, a text or nothing. The model may send a
// list of numbers, which is added up here.
type Cell struct {
	Number *float64
	Text   string
}

func (c *Cell) UnmarshalJSON(data []byte) error {
	*c = Cell{}
	if bytes.Equal(data, []byte("null")) {
		return nil
	}
	if data[0] == '"' {
		return json.Unmarshal(data, &c.Text)
	}
	if data[0] == '[' {
		var terms []*float64
		if err := json.Unmarshal(data, &terms); err != nil {
			return err
		}
		if len(terms) == 0 || len(terms) > maxTerms {
			return errors.New("bad number of terms")
		}
		c.Number = sum(terms)
		return nil
	}
	return json.Unmarshal(data, &c.Number)
}

// Size limits. They keep a report readable and a page small.
const (
	maxTitle      = 200
	maxText       = 4000
	maxShort      = 200
	maxBlocks     = 30
	maxNotes      = 30
	maxParagraphs = 50
	maxKPIs       = 12
	maxColumns    = 12
	maxRows       = 500
	maxLabels     = 60
	maxSeries     = 6
	maxTerms      = 1000
	maxNumber     = 1e15 // sums stay exact in a float64
)

// ParseContent decodes and checks the answer of the model. An invalid block
// keeps its place with a Problem; only an answer that is not an object of
// the expected shape is an error.
func ParseContent(raw []byte) (*Content, error) {
	var top struct {
		Title    *string            `json:"title"`
		Period   *string            `json:"period"`
		Summary  *string            `json:"summary"`
		Complete *bool              `json:"complete"`
		Blocks   *[]json.RawMessage `json:"blocks"`
		Notes    *[]string          `json:"notes"`
	}
	if err := json.Unmarshal(raw, &top); err != nil {
		return nil, fmt.Errorf("report content: %w", err)
	}
	if top.Title == nil || top.Period == nil || top.Summary == nil || top.Complete == nil || top.Blocks == nil || top.Notes == nil {
		return nil, errors.New("report content: a required field is missing")
	}
	if strings.TrimSpace(*top.Summary) == "" && len(*top.Blocks) == 0 {
		return nil, errors.New("report content: neither summary nor block")
	}
	blocks, notes := *top.Blocks, *top.Notes
	c := &Content{
		Title:    cut(strings.TrimSpace(*top.Title), maxTitle),
		Period:   cut(strings.TrimSpace(*top.Period), maxShort),
		Summary:  cut(strings.TrimSpace(*top.Summary), maxText),
		Complete: *top.Complete,
	}
	if c.Title == "" {
		c.Title = "Rapport sans titre"
	}
	for i, n := range notes {
		if i == maxNotes {
			c.Notes = append(c.Notes, fmt.Sprintf("%d notes supplémentaires non affichées.", len(notes)-maxNotes))
			break
		}
		if n = strings.TrimSpace(n); n != "" {
			c.Notes = append(c.Notes, cut(n, maxText))
		}
	}
	for i, rawBlock := range blocks {
		if i == maxBlocks {
			c.Blocks = append(c.Blocks, Block{Problem: fmt.Sprintf("%d blocs supplémentaires non affichés (maximum %d).", len(blocks)-maxBlocks, maxBlocks)})
			break
		}
		var b Block
		err := json.Unmarshal(rawBlock, &b)
		if err != nil {
			err = errors.New("format inattendu")
		} else {
			err = b.check()
		}
		if err != nil {
			b = Block{Heading: cut(strings.TrimSpace(b.Heading), maxShort), Problem: "Bloc non affiché : " + err.Error() + "."}
		}
		c.Blocks = append(c.Blocks, b)
	}
	return c, nil
}

// cut shortens s to n characters.
func cut(s string, n int) string {
	if utf8.RuneCountInString(s) <= n {
		return s
	}
	return string([]rune(s)[:n-1]) + "…"
}

// check validates the block against its type; the error is shown in French.
func (b *Block) check() error {
	if err := checkShort(b.Heading, b.Unit); err != nil {
		return err
	}
	switch b.Type {
	case "text":
		return b.checkText()
	case "kpi":
		return b.checkKPI()
	case "table":
		return b.checkTable()
	case "bars", "line":
		return b.checkChart()
	}
	return errors.New("type de bloc inconnu")
}

func checkShort(texts ...string) error {
	for _, t := range texts {
		if utf8.RuneCountInString(t) > maxShort {
			return errors.New("libellé trop long")
		}
	}
	return nil
}

// checkNumbers ignores the unknown figures.
func checkNumbers(values ...*float64) error {
	for _, v := range values {
		if v != nil && (math.IsNaN(*v) || math.Abs(*v) > maxNumber) {
			return errors.New("nombre hors limites")
		}
	}
	return nil
}

func (b *Block) checkText() error {
	if len(b.Paragraphs)+len(b.Bullets) == 0 {
		return errors.New("texte vide")
	}
	if len(b.Paragraphs) > maxParagraphs || len(b.Bullets) > maxParagraphs {
		return errors.New("texte trop long")
	}
	for _, list := range [][]string{b.Paragraphs, b.Bullets} {
		for _, t := range list {
			if utf8.RuneCountInString(t) > maxText {
				return errors.New("texte trop long")
			}
		}
	}
	return nil
}

func (b *Block) checkKPI() error {
	if len(b.Items) == 0 || len(b.Items) > maxKPIs {
		return fmt.Errorf("il faut 1 à %d chiffres clés", maxKPIs)
	}
	for _, k := range b.Items {
		if strings.TrimSpace(k.Label) == "" {
			return errors.New("chiffre clé sans libellé")
		}
		lists := [][]*float64{k.Values}
		if k.Reference != nil {
			lists = append(lists, k.Reference.Values)
			if err := checkShort(k.Reference.Label); err != nil {
				return err
			}
		}
		if err := checkShort(k.Label, k.Unit); err != nil {
			return err
		}
		for _, l := range lists {
			if len(l) == 0 {
				return errors.New("chiffre clé sans valeur")
			}
			if len(l) > maxTerms {
				return errors.New("trop de valeurs à additionner")
			}
			if err := checkNumbers(l...); err != nil {
				return err
			}
		}
	}
	return nil
}

func (b *Block) checkTable() error {
	if strings.TrimSpace(b.Heading) == "" {
		return errors.New("tableau sans titre")
	}
	if len(b.Columns) == 0 || len(b.Columns)+len(b.Derived) > maxColumns {
		return fmt.Errorf("il faut 1 à %d colonnes", maxColumns)
	}
	if len(b.Rows) == 0 || len(b.Rows) > maxRows {
		return fmt.Errorf("il faut 1 à %d lignes", maxRows)
	}
	for _, c := range b.Columns {
		if strings.TrimSpace(c.Name) == "" {
			return errors.New("colonne sans nom")
		}
		if err := checkShort(c.Name, c.Unit); err != nil {
			return err
		}
	}
	numeric := make([]bool, len(b.Columns))
	for _, row := range b.Rows {
		if len(row) != len(b.Columns) {
			return errors.New("une ligne n'a pas le bon nombre de cellules")
		}
		for i, cell := range row {
			if utf8.RuneCountInString(cell.Text) > maxText {
				return errors.New("cellule trop longue")
			}
			if cell.Number != nil {
				numeric[i] = true
				if err := checkNumbers(cell.Number); err != nil {
					return err
				}
			}
		}
	}
	for i, c := range b.Columns {
		if c.Total && !numeric[i] {
			return errors.New("total demandé sur une colonne sans nombre")
		}
	}
	isNumeric := func(i int) bool { return i >= 0 && i < len(numeric) && numeric[i] }
	for _, d := range b.Derived {
		if strings.TrimSpace(d.Name) == "" {
			return errors.New("colonne calculée sans nom")
		}
		if err := checkShort(d.Name); err != nil {
			return err
		}
		if !isNumeric(d.Column) {
			return errors.New("colonne calculée à partir d'une colonne sans nombre")
		}
		switch d.Kind {
		case KindShare:
		case KindDifference, KindChange:
			if d.Reference == nil || !isNumeric(*d.Reference) {
				return errors.New("colonne calculée sans colonne de référence valable")
			}
			if isCLP(b.Columns[d.Column].Unit) != isCLP(b.Columns[*d.Reference].Unit) {
				return errors.New("comparaison de deux colonnes d'unités différentes")
			}
		default:
			return errors.New("calcul inconnu")
		}
	}
	return nil
}

func (b *Block) checkChart() error {
	if strings.TrimSpace(b.Heading) == "" {
		return errors.New("graphique sans titre")
	}
	if len(b.Labels) == 0 || len(b.Labels) > maxLabels {
		return fmt.Errorf("il faut 1 à %d étiquettes", maxLabels)
	}
	if err := checkShort(b.Labels...); err != nil {
		return err
	}
	if len(b.Series) == 0 || len(b.Series) > maxSeries {
		return fmt.Errorf("il faut 1 à %d séries", maxSeries)
	}
	known := false
	for _, s := range b.Series {
		if len(b.Series) > 1 && strings.TrimSpace(s.Name) == "" {
			return errors.New("série sans nom")
		}
		if err := checkShort(s.Name); err != nil {
			return err
		}
		if len(s.Values) != len(b.Labels) {
			return errors.New("une série n'a pas une valeur par étiquette")
		}
		for _, v := range s.Values {
			if v == nil {
				continue
			}
			known = true
			if err := checkNumbers(v); err != nil {
				return err
			}
		}
	}
	if !known {
		return errors.New("graphique sans aucune valeur")
	}
	return nil
}
