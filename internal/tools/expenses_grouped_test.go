package tools

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/louisbiancherin/mcp-fudo/internal/fudo"
)

// statsRow is one invented line of /expenses/stats.
type statsRow struct {
	month            string
	catID            any
	cat              any
	provID           any
	prov             any
	amount, quantity float64
}

func (r statsRow) attributes() map[string]any {
	return map[string]any{
		"dateDateTruncMonth": r.month + "-01T00:00:00Z", "amountSum": r.amount, "count": r.quantity,
		"expenseCategoryId": r.catID, "expenseCategoryName": r.cat, "providerId": r.provID, "providerName": r.prov,
	}
}

// groupedFake answers the stats and the control total, and keeps the bodies.
type groupedFake struct {
	rows         []statsRow
	stats        string // replaces the answer made from rows
	statsErr     error
	summary      string // replaces the total made from rows
	summaryErr   error
	paths        []string
	bodies       []map[string]any
	afterSummary func()
}

func (f *groupedFake) client() *mockClient {
	return &mockClient{postFunc: func(_ context.Context, path string, body any) ([]byte, error) {
		raw, err := json.Marshal(body)
		if err != nil {
			return nil, err
		}
		var sent map[string]any
		if err := json.Unmarshal(raw, &sent); err != nil {
			return nil, err
		}
		f.paths, f.bodies = append(f.paths, path), append(f.bodies, sent)
		switch path {
		case "/v1alpha1/expenses/stats":
			if f.stats != "" || f.statsErr != nil {
				return []byte(f.stats), f.statsErr
			}
			data := []any{}
			for i, r := range f.rows {
				data = append(data, map[string]any{"type": "ExpensesStats", "id": fmt.Sprint(i), "attributes": r.attributes()})
			}
			return json.Marshal(map[string]any{"data": data})
		case "/v1alpha1/expenses/summaries":
			if f.afterSummary != nil {
				f.afterSummary()
			}
			if f.summary != "" || f.summaryErr != nil {
				return []byte(f.summary), f.summaryErr
			}
			var amount, count float64
			for _, r := range f.rows {
				amount, count = amount+r.amount, count+r.quantity
			}
			return fmt.Appendf(nil, `{"data":{"attributes":{"count":%v,"total":%v,"unpaidTotal":0}}}`, count, amount), nil
		}
		return nil, fmt.Errorf("unexpected POST %s", path)
	}}
}

// demoRows: two suppliers in one category, one supplier in two categories, one
// expense without category and supplier, and nothing in February.
var demoRows = []statsRow{
	{"2026-01", 7.0, "CAT UNO", 1.0, "Demo Uno", 100, 1},
	{"2026-01", 7.0, "CAT UNO", 2.0, "Demo Dos", 40, 2},
	{"2026-01", 8.0, "CAT DOS", 2.0, "Demo Dos", 5, 1},
	{"2026-03", 7.0, "CAT UNO", 1.0, "Demo Uno", 200, 3},
	{"2026-03", nil, nil, nil, nil, 9, 1},
}

func groupedCall(f *groupedFake, args map[string]any) (string, error) {
	params := map[string]any{"t1": "2026-01-01", "t2": "2026-03-31", "group_by": "month,category"}
	for k, v := range args {
		params[k] = v
	}
	return findDef(expensesDefs(f.client()), "get_expenses_summary").Handler(context.Background(), params)
}

func grouped(t *testing.T, f *groupedFake, args map[string]any) groupedAnswer {
	t.Helper()
	withNow(t, time.Date(2026, 6, 15, 12, 0, 0, 0, time.UTC))
	out, err := groupedCall(f, args)
	if err != nil {
		t.Fatalf("error = %v", err)
	}
	var a groupedAnswer
	if err := json.Unmarshal([]byte(out), &a); err != nil {
		t.Fatalf("%v in %s", err, out)
	}
	return a
}

// lines writes the groups as text: name, id, amount, count, then each month.
func lines(a groupedAnswer) []string {
	var out []string
	for _, g := range a.Groups {
		s := fmt.Sprintf("%s#%v %v/%v", g.Name, g.ID, g.Amount, g.Count)
		for _, m := range a.Months {
			if v, ok := g.ByMonth[m.Month]; ok {
				s += fmt.Sprintf(" %s=%v/%v", m.Month, v[0], v[1])
			}
		}
		out = append(out, s)
	}
	return out
}

func wantLines(t *testing.T, a groupedAnswer, want ...string) {
	t.Helper()
	if got := lines(a); !reflect.DeepEqual(got, want) {
		t.Errorf("groups:\n got %s\nwant %s", strings.Join(got, "\n     "), strings.Join(want, "\n     "))
	}
}

func TestGrouped_byCategory(t *testing.T) {
	f := &groupedFake{rows: demoRows}
	a := grouped(t, f, nil)
	wantLines(t, a,
		"CAT UNO#7 340/6 2026-01=140/3 2026-03=200/3",
		"(sans catégorie)#<nil> 9/1 2026-03=9/1",
		"CAT DOS#8 5/1 2026-01=5/1")
	if a.Total != (expenseFigure{354, 8}) || a.PeriodTotal == nil || *a.PeriodTotal != a.Total {
		t.Errorf("total = %+v, period total = %+v", a.Total, a.PeriodTotal)
	}
	if !strings.HasPrefix(a.Check, "equal") {
		t.Errorf("check = %q", a.Check)
	}
	// The month without expenses is there, with zero.
	var months []string
	for _, m := range a.Months {
		months = append(months, fmt.Sprintf("%s %s %s %v/%v%s", m.Month, m.T1, m.T2, m.Amount, m.Count, m.Note))
	}
	if want := []string{"2026-01 2026-01-01 2026-01-31 145/4", "2026-02 2026-02-01 2026-02-28 0/0", "2026-03 2026-03-01 2026-03-31 209/4"}; !reflect.DeepEqual(months, want) {
		t.Errorf("months = %v, want %v", months, want)
	}
	if !strings.Contains(a.Scope, "unpaid") || !strings.Contains(a.Scope, "canceled") {
		t.Errorf("scope = %q", a.Scope)
	}
}

func TestGrouped_byProvider(t *testing.T) {
	a := grouped(t, &groupedFake{rows: demoRows}, map[string]any{"group_by": "month,provider"})
	wantLines(t, a,
		"Demo Uno#1 300/4 2026-01=100/1 2026-03=200/3",
		"Demo Dos#2 45/3 2026-01=45/3",
		"(sans fournisseur)#<nil> 9/1 2026-03=9/1")
}

func TestGrouped_requests(t *testing.T) {
	f := &groupedFake{rows: demoRows}
	grouped(t, f, map[string]any{"category": "cat uno"})
	if want := []string{"/v1alpha1/expenses/stats", "/v1alpha1/expenses/summaries"}; !reflect.DeepEqual(f.paths, want) {
		t.Fatalf("requests = %v, want %v", f.paths, want)
	}
	// Both requests have the same filter, whatever the category asked: the
	// total of FUDO checks every line read.
	want := map[string]any{"date": "and(gte.2026-01-01,lte.2026-03-31)", "canceled": "neq.true"}
	for i, b := range f.bodies {
		if got := b["data"].(map[string]any)["attributes"].(map[string]any)["filter"]; !reflect.DeepEqual(got, want) {
			t.Errorf("filter %d = %v, want %v", i, got, want)
		}
	}
	data := f.bodies[0]["data"].(map[string]any)
	fields := data["attributes"].(map[string]any)["fields"].(map[string]any)["expensesStats"]
	if want := []any{"amount.sum()", "count()", "date.dateTruncMonth()", "expenseCategoryId", "expenseCategoryName", "providerId", "providerName"}; data["type"] != "ExpensesStats" || !reflect.DeepEqual(fields, want) {
		t.Errorf("type = %v, fields = %v", data["type"], fields)
	}
}

func TestGrouped_filters(t *testing.T) {
	// The parts of one category, by supplier.
	a := grouped(t, &groupedFake{rows: demoRows}, map[string]any{"group_by": "month,provider", "category": " cat UNO "})
	wantLines(t, a, "Demo Uno#1 300/4 2026-01=100/1 2026-03=200/3", "Demo Dos#2 40/2 2026-01=40/2")
	if a.Total != (expenseFigure{340, 6}) || *a.PeriodTotal != (expenseFigure{354, 8}) || !strings.HasPrefix(a.Check, "equal") {
		t.Errorf("total = %+v, period total = %+v, check = %q", a.Total, a.PeriodTotal, a.Check)
	}
	if a.Category != "CAT UNO" || a.Provider != "" || a.Months[0].Amount != 140 {
		t.Errorf("category = %q, provider = %q, January = %v", a.Category, a.Provider, a.Months[0].Amount)
	}

	a = grouped(t, &groupedFake{rows: demoRows}, map[string]any{"category": "CAT DOS", "provider": "demo dos"})
	wantLines(t, a, "CAT DOS#8 5/1 2026-01=5/1")

	// The line of the expenses without a category can be asked by its name.
	a = grouped(t, &groupedFake{rows: demoRows}, map[string]any{"group_by": "month,provider", "category": "(sans catégorie)"})
	wantLines(t, a, "(sans fournisseur)#<nil> 9/1 2026-03=9/1")
}

// A known supplier without expenses in a known category is zero, not an unknown
// name.
func TestGrouped_filtersWithNothingInCommon(t *testing.T) {
	for _, by := range []string{"month,category", "month,provider"} {
		a := grouped(t, &groupedFake{rows: demoRows}, map[string]any{"group_by": by, "category": "cat dos", "provider": "demo uno"})
		if len(a.Groups) != 0 || a.Total != (expenseFigure{}) || a.Category != "CAT DOS" || a.Provider != "Demo Uno" || len(a.Months) != 3 {
			t.Errorf("%s: %+v", by, a)
		}
	}
}

// A name that is not found is never taken for zero, nor for a longer name: the
// error gives the names to choose from.
func TestGrouped_unknownName(t *testing.T) {
	_, err := groupedCall(&groupedFake{rows: demoRows}, map[string]any{"category": "CAT"})
	if err == nil || !strings.Contains(err.Error(), "(sans catégorie), CAT DOS, CAT UNO") {
		t.Errorf("error = %v", err)
	}
	// With both filters, each name is looked for in the whole period.
	_, err = groupedCall(&groupedFake{rows: demoRows}, map[string]any{"category": "CAT DOS", "provider": "Demo"})
	if err == nil || !strings.HasSuffix(err.Error(), ": (sans fournisseur), Demo Dos, Demo Uno") {
		t.Errorf("error = %v", err)
	}
	_, err = groupedCall(&groupedFake{}, map[string]any{"category": "CAT"})
	if err == nil || !strings.Contains(err.Error(), "no expense") {
		t.Errorf("error = %v", err)
	}
}

func TestGrouped_sameNameRenamedAndDeleted(t *testing.T) {
	f := &groupedFake{rows: []statsRow{
		{"2026-01", 7.0, "CAT UNO", 1.0, "Demo", 100, 1},
		{"2026-01", 7.0, "CAT UNO", 2.0, "Demo", 40, 1},  // another supplier with the same name
		{"2026-02", 7.0, "CAT UNO", 3.0, nil, 30, 1},     // deleted: the id is left
		{"2026-01", 7.0, "CAT UNO", 4.0, "Before", 2, 1}, // renamed: one id, two names
		{"2026-02", 7.0, "CAT UNO", 4.0, "After", 20, 1},
	}}
	args := map[string]any{"group_by": "month,provider"}
	wantLines(t, grouped(t, f, args),
		"Demo#1 100/1 2026-01=100/1",
		"Demo#2 40/1 2026-01=40/1",
		"(nom inconnu)#3 30/1 2026-02=30/1",
		"After#4 22/2 2026-01=2/1 2026-02=20/1")
	// A filter on the shared name keeps both.
	args["provider"] = "demo"
	wantLines(t, grouped(t, f, args), "Demo#1 100/1 2026-01=100/1", "Demo#2 40/1 2026-01=40/1")
	// A filter on the last name keeps the lines of the former one.
	args["provider"] = "after"
	wantLines(t, grouped(t, f, args), "After#4 22/2 2026-01=2/1 2026-02=20/1")
}

func TestGrouped_monthNotes(t *testing.T) {
	a := grouped(t, &groupedFake{}, map[string]any{"t1": "2026-05-10", "t2": "2026-07-31"})
	var notes []string
	for _, m := range a.Months {
		notes = append(notes, m.Note)
	}
	if want := []string{noteCut, noteInProgress, noteFuture}; !reflect.DeepEqual(notes, want) || a.Months[0].T1 != "2026-05-10" {
		t.Errorf("notes = %q, want %q", notes, want)
	}
	if a.Groups == nil || len(a.Groups) != 0 || a.Total != (expenseFigure{}) {
		t.Errorf("groups = %v, total = %v", a.Groups, a.Total)
	}
}

func TestGrouped_totalOfFudoDiffersOrFails(t *testing.T) {
	for name, tc := range map[string]struct {
		fake groupedFake
		want string
	}{
		"amount":              {groupedFake{summary: `{"data":{"attributes":{"count":8,"total":355}}}`}, "different"},
		"count":               {groupedFake{summary: `{"data":{"attributes":{"count":9,"total":354}}}`}, "different"},
		"failed":              {groupedFake{summaryErr: errors.New("fudo: HTTP 500")}, "not checked: fudo: HTTP 500"},
		"no data":             {groupedFake{summary: `{}`}, "not checked"},
		"no total":            {groupedFake{summary: `{"data":{"attributes":{"count":0}}}`}, "not checked"},
		"null with a count":   {groupedFake{summary: `{"data":{"attributes":{"count":8,"total":null}}}`}, "not checked"},
		"count without total": {groupedFake{summary: `{"data":{"attributes":{"count":8}}}`}, "not checked"},
		// Without expenses FUDO may give null for the sum; here it is not zero.
		"null": {groupedFake{summary: `{"data":{"attributes":{"count":0,"total":null}}}`}, "different"},
	} {
		tc.fake.rows = demoRows
		if a := grouped(t, &tc.fake, nil); !strings.HasPrefix(a.Check, tc.want) || len(a.Groups) != 3 {
			t.Errorf("%s: check = %q, want %q", name, a.Check, tc.want)
		}
	}
	empty := &groupedFake{summary: `{"data":{"attributes":{"count":0,"total":null}}}`}
	if a := grouped(t, empty, nil); !strings.HasPrefix(a.Check, "equal") {
		t.Errorf("no expense: check = %q", a.Check)
	}
}

// A line that cannot be read fails the call: it is never dropped.
func TestGrouped_unreadableAnswer(t *testing.T) {
	line := func(attrs string) string { return `{"data":[{"attributes":{` + attrs + `}}]}` }
	for name, stats := range map[string]string{
		"not JSON":        `<html>`,
		"no data":         `{}`,
		"null data":       `{"data":null}`,
		"no month":        line(`"amountSum":1,"count":1`),
		"other period":    line(`"amountSum":1,"count":1,"dateDateTruncMonth":"2025-12-01T00:00:00Z"`),
		"no amount":       line(`"count":1,"dateDateTruncMonth":"2026-01-01T00:00:00Z"`),
		"no count":        line(`"amountSum":1,"dateDateTruncMonth":"2026-01-01T00:00:00Z"`),
		"no category":     line(`"amountSum":1,"count":1,"dateDateTruncMonth":"2026-01-01T00:00:00Z","providerId":1,"providerName":"Demo"`),
		"name not a text": line(`"amountSum":1,"count":1,"dateDateTruncMonth":"2026-01-01T00:00:00Z","providerId":1,"providerName":"Demo","expenseCategoryId":null,"expenseCategoryName":7`),
		"id not readable": line(`"amountSum":1,"count":1,"dateDateTruncMonth":"2026-01-01T00:00:00Z","providerId":1,"providerName":"Demo","expenseCategoryId":{"id":7},"expenseCategoryName":"CAT UNO"`),
	} {
		if out, err := groupedCall(&groupedFake{stats: stats}, nil); err == nil {
			t.Errorf("%s: no error, got %s", name, out)
		}
	}
}

// The FUDO web app also accepts one object in place of a list.
func TestGrouped_oneLineAsAnObject(t *testing.T) {
	attrs, _ := json.Marshal(demoRows[0].attributes())
	f := &groupedFake{stats: `{"data":{"attributes":` + string(attrs) + `}}`, summary: `{"data":{"attributes":{"count":1,"total":100}}}`}
	a := grouped(t, f, nil)
	wantLines(t, a, "CAT UNO#7 100/1 2026-01=100/1")
}

func TestGrouped_failedRequest(t *testing.T) {
	f := &groupedFake{statsErr: fudo.ErrRateLimit}
	if _, err := groupedCall(f, nil); !errors.Is(err, fudo.ErrRateLimit) || len(f.paths) != 1 {
		t.Errorf("error = %v, %d requests", err, len(f.paths))
	}
}

func TestGrouped_cancelled(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	f := &groupedFake{rows: demoRows, summaryErr: context.Canceled, afterSummary: cancel}
	_, err := findDef(expensesDefs(f.client()), "get_expenses_summary").Handler(ctx,
		map[string]any{"t1": "2026-01-01", "t2": "2026-03-31", "group_by": "month,category"})
	if !errors.Is(err, context.Canceled) {
		t.Errorf("error = %v", err)
	}
}

func TestGrouped_refusesWithoutRequest(t *testing.T) {
	for name, args := range map[string]map[string]any{
		"61 months":               {"t1": "2021-12-31", "t2": "2026-12-01"},
		"unknown value":           {"group_by": "category"},
		"not a text":              {"group_by": []any{"month", "category"}},
		"category is not a text":  {"category": 7.0},
		"filter without group_by": {"group_by": nil, "category": "CAT UNO"},
		"filter with month only":  {"group_by": "month", "provider": "Demo Uno"},
		"bad date":                {"t1": "01/01/2026"},
		"wrong order":             {"t2": "2025-01-01"},
	} {
		f := &groupedFake{rows: demoRows}
		if out, err := groupedCall(f, args); err == nil || len(f.paths) != 0 {
			t.Errorf("%s: error = %v, %d requests, got %s", name, err, len(f.paths), out)
		}
	}
	// 60 months pass, and an empty filter is no filter.
	if a := grouped(t, &groupedFake{}, map[string]any{"t1": "2022-01-01", "t2": "2026-12-31", "category": "", "provider": nil}); len(a.Months) != 60 {
		t.Errorf("%d months, want 60", len(a.Months))
	}
}

// Three years with every category stay far under the limit of one answer.
func TestGrouped_sizeOfThreeYears(t *testing.T) {
	f := &groupedFake{}
	for m := range 36 {
		month := time.Date(2024, time.Month(1+m), 1, 0, 0, 0, 0, time.UTC).Format("2006-01")
		for c := range 35 {
			f.rows = append(f.rows, statsRow{month, float64(c), fmt.Sprintf("CATEGORIA DEMO %d", c), float64(c), "Demo", 1234567, 12})
		}
	}
	out, err := groupedCall(f, map[string]any{"t1": "2024-01-01", "t2": "2026-12-31"})
	if err != nil || len(out) > 45_000 {
		t.Errorf("%d characters, error %v", len(out), err)
	}
	t.Logf("%d characters", len(out))
}
