package report

import (
	"encoding/json"
	"strings"
	"testing"
)

func parse(t *testing.T, raw string) *Content {
	t.Helper()
	c, err := ParseContent([]byte(raw))
	if err != nil {
		t.Fatal(err)
	}
	return c
}

func block(t *testing.T, raw string) Block {
	t.Helper()
	return parse(t, `{"title":"T","period":"P","summary":"S","complete":true,"notes":[],"blocks":[`+raw+`]}`).Blocks[0]
}

func TestSchemaIsValidJSON(t *testing.T) {
	if !json.Valid([]byte(Schema)) {
		t.Error("schema.json is not valid JSON")
	}
}

func TestParseContent_InvalidAnswer(t *testing.T) {
	for _, raw := range []string{``, `[]`, `"x"`, `{"title":"T","blocks":[]}`, `{"title":3,"complete":true}`,
		`{"complete":true}`, `{"title":"T","period":"P","summary":"S","complete":true,"blocks":null,"notes":[]}`,
		`{"title":"T","period":"P","summary":" ","complete":true,"blocks":[],"notes":[]}`} {
		if _, err := ParseContent([]byte(raw)); err == nil {
			t.Errorf("%q accepted", raw)
		}
	}
}

func TestParseContent_InvalidBlockKeepsTheOthers(t *testing.T) {
	c := parse(t, `{"title":" ","period":"","summary":"","complete":false,"notes":["n",""],"blocks":[
		{"type":"text","paragraphs":["ok"]},
		{"type":"table","heading":"H","columns":[{"name":"a","unit":""}],"rows":[["x","y"]]},
		{"type":"kpi","items":"wrong"},
		{"type":"text","bullets":["fine"]}]}`)
	if c.Title == "" || c.Complete || len(c.Notes) != 1 || len(c.Blocks) != 4 {
		t.Fatalf("content = %+v", c)
	}
	for i, invalid := range []bool{false, true, true, false} {
		if (c.Blocks[i].Problem != "") != invalid {
			t.Errorf("block %d: Problem = %q, invalid = %v", i, c.Blocks[i].Problem, invalid)
		}
	}
}

func TestBlockChecks(t *testing.T) {
	many := func(item string, n int) string { return strings.TrimSuffix(strings.Repeat(item+",", n), ",") }
	for name, raw := range map[string]string{
		"unknown type":            `{"type":"pie"}`,
		"empty text":              `{"type":"text","heading":"H"}`,
		"kpi without value":       `{"type":"kpi","items":[{"label":"a","values":[],"unit":""}]}`,
		"kpi without label":       `{"type":"kpi","items":[{"label":" ","values":[1],"unit":""}]}`,
		"kpi huge number":         `{"type":"kpi","items":[{"label":"a","values":[1e300],"unit":""}]}`,
		"derived stray reference": `{"type":"table","heading":"H","columns":[{"name":"a","unit":""}],"rows":[[1]],"derived":[{"name":"d","kind":"change_pct","column":0,"reference":9}]}`,
		"kpi empty reference":     `{"type":"kpi","items":[{"label":"a","values":[1],"unit":"","reference":{"label":"r","values":[]}}]}`,
		"table without title":     `{"type":"table","columns":[{"name":"a","unit":""}],"rows":[["x"]]}`,
		"table without rows":      `{"type":"table","heading":"H","columns":[{"name":"a","unit":""}],"rows":[]}`,
		"table too many rows":     `{"type":"table","heading":"H","columns":[{"name":"a","unit":""}],"rows":[` + many(`["x"]`, 501) + `]}`,
		"total of a text column":  `{"type":"table","heading":"H","columns":[{"name":"a","unit":"","total":true}],"rows":[["x"]]}`,
		"derived bad index":       `{"type":"table","heading":"H","columns":[{"name":"a","unit":""}],"rows":[[1]],"derived":[{"name":"d","kind":"share","column":4}]}`,
		"derived negative index":  `{"type":"table","heading":"H","columns":[{"name":"a","unit":""}],"rows":[[1]],"derived":[{"name":"d","kind":"share","column":-1}]}`,
		"derived no reference":    `{"type":"table","heading":"H","columns":[{"name":"a","unit":""}],"rows":[[1]],"derived":[{"name":"d","kind":"difference","column":0}]}`,
		"derived different units": `{"type":"table","heading":"H","columns":[{"name":"a","unit":"CLP"},{"name":"b","unit":"%"}],"rows":[[1,2]],"derived":[{"name":"d","kind":"difference","column":0,"reference":1}]}`,
		"chart series length":     `{"type":"bars","heading":"H","labels":["a","b"],"series":[{"name":"s","values":[1]}]}`,
		"chart without values":    `{"type":"line","heading":"H","labels":["a"],"series":[{"name":"s","values":[null]}]}`,
		"chart without title":     `{"type":"line","labels":["a"],"series":[{"name":"s","values":[1]}]}`,
		"chart too many labels":   `{"type":"bars","heading":"H","labels":[` + many(`"a"`, 61) + `],"series":[{"name":"s","values":[` + many("1", 61) + `]}]}`,
		"label too long":          `{"type":"text","heading":"` + strings.Repeat("x", 201) + `","paragraphs":["a"]}`,
	} {
		if b := block(t, raw); b.Problem == "" {
			t.Errorf("%s: accepted", name)
		}
	}
}

func TestSeries_RefusesText(t *testing.T) {
	for _, v := range []string{`""`, `"12"`, `1,""`} {
		var s Series
		if err := json.Unmarshal([]byte(`{"name":"a","values":[`+v+`]}`), &s); err == nil {
			t.Errorf("values [%s] accepted: %v", v, s.Values)
		}
	}
	var s Series
	if err := json.Unmarshal([]byte(`{"name":"a","values":[1,null,[2,3]]}`), &s); err != nil || s.Values[1] != nil || *s.Values[2] != 5 {
		t.Errorf("got %v, %v", s.Values, err)
	}
}
