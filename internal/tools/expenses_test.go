package tools

import (
	"context"
	"encoding/json"
	"fmt"
	"net/url"
	"strings"
	"testing"
)

func TestGetExpenses_fetchesAllPages(t *testing.T) {
	page1 := jsonAPIDoc{
		Data: []jsonAPIResource{
			{Type: "Expense", ID: "1", Attributes: map[string]any{"amount": 100.0}},
			{Type: "Expense", ID: "2", Attributes: map[string]any{"amount": 200.0}},
		},
		Links: map[string]any{"next": "https://example.test/expenses/?page%5Bafter%5D=2"},
	}

	page2 := jsonAPIDoc{
		Data: []jsonAPIResource{
			{Type: "Expense", ID: "3", Attributes: map[string]any{"amount": 300.0}},
		},
		Links: map[string]any{"next": nil},
	}

	callCount := 0
	mock := &mockClient{
		getFunc: func(ctx context.Context, path string, params url.Values) ([]byte, error) {
			if path != "/v1alpha1/expenses/" {
				t.Errorf("path = %q, want /v1alpha1/expenses/", path)
			}
			callCount++
			if params.Get("page[after]") == "" {
				return json.Marshal(page1)
			}
			return json.Marshal(page2)
		},
	}

	defs := expensesDefs(mock)
	def := findDef(defs, "get_expenses")
	if def == nil {
		t.Fatal("get_expenses not found")
	}

	result, err := def.Handler(context.Background(), map[string]any{"t1": "2026-05-01", "t2": "2026-05-31"})
	if err != nil {
		t.Fatalf("Handler() error = %v", err)
	}
	if callCount != 2 {
		t.Errorf("expected 2 API calls for 2 pages, got %d", callCount)
	}

	var items []map[string]any
	if err := json.Unmarshal([]byte(result), &items); err != nil {
		t.Fatalf("result is not valid JSON array: %v", err)
	}
	if len(items) != 3 {
		t.Errorf("expected 3 items, got %d", len(items))
	}
}

func TestGetExpenses_resolvesProviderRelationship(t *testing.T) {
	doc := jsonAPIDoc{
		Data: []jsonAPIResource{
			{
				Type:       "Expense",
				ID:         "301",
				Attributes: map[string]any{"amount": 50000.0},
				Relationships: map[string]jsonAPIRelation{
					"provider": {Data: map[string]any{"type": "Provider", "id": "127"}},
				},
			},
		},
		Included: []jsonAPIResource{
			{Type: "Provider", ID: "127", Attributes: map[string]any{"name": "PROVEEDOR DEMO"}},
		},
	}

	mock := &mockClient{
		getFunc: func(ctx context.Context, path string, params url.Values) ([]byte, error) {
			return json.Marshal(doc)
		},
	}

	defs := expensesDefs(mock)
	def := findDef(defs, "get_expenses")
	result, err := def.Handler(context.Background(), map[string]any{"t1": "2026-05-01", "t2": "2026-05-31"})
	if err != nil {
		t.Fatalf("Handler() error = %v", err)
	}

	var items []map[string]any
	json.Unmarshal([]byte(result), &items)
	if len(items) == 0 {
		t.Fatal("expected 1 item")
	}
	provider, ok := items[0]["provider"].(map[string]any)
	if !ok {
		t.Fatalf("provider not resolved, got %T", items[0]["provider"])
	}
	if fmt.Sprint(provider["name"]) != "PROVEEDOR DEMO" {
		t.Errorf("provider.name = %v, want PROVEEDOR DEMO", provider["name"])
	}
}

func TestGetExpensesSummary_postsCorrectBody(t *testing.T) {
	var receivedBody map[string]any
	mock := &mockClient{
		postFunc: func(ctx context.Context, path string, body any) ([]byte, error) {
			if path != "/v1alpha1/expenses/summaries" {
				t.Errorf("path = %q, want /v1alpha1/expenses/summaries", path)
			}
			b, _ := json.Marshal(body)
			json.Unmarshal(b, &receivedBody)
			return []byte(`{}`), nil
		},
	}

	defs := expensesDefs(mock)
	def := findDef(defs, "get_expenses_summary")
	if def == nil {
		t.Fatal("get_expenses_summary not found")
	}
	_, err := def.Handler(context.Background(), map[string]any{"t1": "2026-05-01", "t2": "2026-05-31"})
	if err != nil {
		t.Fatalf("Handler() error = %v", err)
	}

	data, _ := receivedBody["data"].(map[string]any)
	if data == nil {
		t.Fatal("expected 'data' key in POST body")
	}
	if data["type"] != "ExpensesSummary" {
		t.Errorf("data.type = %v, want ExpensesSummary", data["type"])
	}
}

func TestGetExpenses_inclusiveFilterAndPayments(t *testing.T) {
	var got url.Values
	mock := &mockClient{
		getFunc: func(ctx context.Context, path string, params url.Values) ([]byte, error) {
			got = params
			return []byte(expensesFixture), nil
		},
	}
	def := findDef(expensesDefs(mock), "get_expenses")
	result, err := def.Handler(context.Background(), map[string]any{"t1": "2026-05-01", "t2": "2026-05-31"})
	if err != nil {
		t.Fatalf("Handler() error = %v", err)
	}
	// The date of the expense is a plain day, without a time zone.
	if want := "and(gte.2026-05-01,lte.2026-05-31)"; got.Get("filter[date]") != want {
		t.Errorf("filter[date] = %q, want %q", got.Get("filter[date]"), want)
	}
	if got.Has("filter[createdAt]") {
		t.Error("the entry date must not filter the expenses")
	}
	var items []map[string]any
	if err := json.Unmarshal([]byte(result), &items); err != nil {
		t.Fatal(err)
	}
	payments, _ := items[0]["payments"].([]any)
	if len(payments) != 2 {
		t.Errorf("payments = %v, want 2 resolved payments", items[0]["payments"])
	}
}

func TestGetExpensesSummary_inclusiveFilter(t *testing.T) {
	var body map[string]any
	mock := &mockClient{
		postFunc: func(ctx context.Context, path string, b any) ([]byte, error) {
			raw, _ := json.Marshal(b)
			json.Unmarshal(raw, &body)
			return []byte(`{}`), nil
		},
	}
	def := findDef(expensesDefs(mock), "get_expenses_summary")
	if _, err := def.Handler(context.Background(), map[string]any{"t1": "2026-12-01", "t2": "2026-12-31"}); err != nil {
		t.Fatalf("Handler() error = %v", err)
	}
	filter := body["data"].(map[string]any)["attributes"].(map[string]any)["filter"].(map[string]any)
	if want := "and(gte.2026-12-01,lte.2026-12-31)"; filter["date"] != want {
		t.Errorf("date = %v, want %q", filter["date"], want)
	}
	if filter["createdAt"] != nil {
		t.Error("the entry date must not filter the summary")
	}
	if filter["canceled"] != "neq.true" {
		t.Errorf("canceled = %v, want neq.true", filter["canceled"])
	}
}

func TestGetExpenses_refusesBadDates(t *testing.T) {
	mock := &mockClient{
		getFunc: func(ctx context.Context, path string, params url.Values) ([]byte, error) {
			t.Errorf("GET %s: no request expected", path)
			return []byte(expensesFixture), nil
		},
		postFunc: func(ctx context.Context, path string, b any) ([]byte, error) {
			t.Errorf("POST %s: no request expected", path)
			return []byte(`{}`), nil
		},
	}
	for _, name := range []string{"get_expenses", "get_expenses_summary"} {
		def := findDef(expensesDefs(mock), name)
		for _, dates := range [][2]string{{"2026-05-31", "2026-05-01"}, {"31/05/2026", "2026-06-01"}, {"2026-05-01", "2026-05-31),x"}} {
			if _, err := def.Handler(context.Background(), map[string]any{"t1": dates[0], "t2": dates[1]}); err == nil {
				t.Errorf("%s(%s, %s): expected an error", name, dates[0], dates[1])
			}
		}
	}
}

// An expense typed in late has a recent createdAt and an old date: the list
// follows the date, latest first, and keeps the order of FUDO for one day.
func TestGetExpenses_sortedByExpenseDate(t *testing.T) {
	mock := &mockClient{
		getFunc: func(ctx context.Context, path string, params url.Values) ([]byte, error) {
			return []byte(`{"data":[
				{"type":"Expense","id":"4","attributes":{"date":"2026-05-02","createdAt":"2026-06-20T15:00:00Z"}},
				{"type":"Expense","id":"3","attributes":{"date":"2026-05-30","createdAt":"2026-06-01T15:00:00Z"}},
				{"type":"Expense","id":"2","attributes":{"date":"2026-05-02","createdAt":"2026-05-02T15:00:00Z"}}
			],"links":{"next":null}}`), nil
		},
	}
	def := findDef(expensesDefs(mock), "get_expenses")
	result, err := def.Handler(context.Background(), map[string]any{"t1": "2026-05-01", "t2": "2026-05-31"})
	if err != nil {
		t.Fatalf("Handler() error = %v", err)
	}
	var items []map[string]any
	if err := json.Unmarshal([]byte(result), &items); err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, item := range items {
		got = append(got, fmt.Sprint(item["id"]))
	}
	if want := "3 4 2"; strings.Join(got, " ") != want {
		t.Errorf("ids = %v, want %s", got, want)
	}
}
