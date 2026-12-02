package tools

import (
	"context"
	"encoding/json"
	"fmt"
	"net/url"
	"testing"
)

func TestGetExpenses_fetchesAllPages(t *testing.T) {
	page1 := jsonAPIDoc{
		Data: []jsonAPIResource{
			{Type: "Expense", ID: "1", Attributes: map[string]any{"amount": 100.0}},
			{Type: "Expense", ID: "2", Attributes: map[string]any{"amount": 200.0}},
		},
		Included: []jsonAPIResource{},
	}
	page1.Meta.Total = 3
	page1.Meta.Page = 1
	page1.Meta.Size = 2

	page2 := jsonAPIDoc{
		Data: []jsonAPIResource{
			{Type: "Expense", ID: "3", Attributes: map[string]any{"amount": 300.0}},
		},
		Included: []jsonAPIResource{},
	}
	page2.Meta.Total = 3
	page2.Meta.Page = 2
	page2.Meta.Size = 2

	callCount := 0
	mock := &mockClient{
		getFunc: func(ctx context.Context, path string, params url.Values) ([]byte, error) {
			if path != "/v1alpha1/expenses/" {
				t.Errorf("path = %q, want /v1alpha1/expenses/", path)
			}
			callCount++
			if params.Get("page[number]") == "1" {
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
				ID:         "13423",
				Attributes: map[string]any{"amount": 66250.0},
				Relationships: map[string]jsonAPIRelation{
					"provider": {Data: map[string]any{"type": "Provider", "id": "127"}},
				},
			},
		},
		Included: []jsonAPIResource{
			{Type: "Provider", ID: "127", Attributes: map[string]any{"name": "SYT IMPRESORES"}},
		},
	}
	doc.Meta.Total = 1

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
	if fmt.Sprint(provider["name"]) != "SYT IMPRESORES" {
		t.Errorf("provider.name = %v, want SYT IMPRESORES", provider["name"])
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
	var filter string
	mock := &mockClient{
		getFunc: func(ctx context.Context, path string, params url.Values) ([]byte, error) {
			filter = params.Get("filter[createdAt]")
			return []byte(expensesFixture), nil
		},
	}
	def := findDef(expensesDefs(mock), "get_expenses")
	result, err := def.Handler(context.Background(), map[string]any{"t1": "2026-05-01", "t2": "2026-05-31"})
	if err != nil {
		t.Fatalf("Handler() error = %v", err)
	}
	// createdAt has second precision: the last second of 2026-05-31 in Santiago.
	if want := "and(gte.2026-05-01T04:00:00.000Z,lte.2026-06-01T03:59:59.000Z)"; filter != want {
		t.Errorf("filter[createdAt] = %q, want %q", filter, want)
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
	if want := "and(gte.2026-12-01T03:00:00.000Z,lte.2027-01-01T02:59:59.000Z)"; filter["createdAt"] != want {
		t.Errorf("createdAt = %v, want %q", filter["createdAt"], want)
	}
}
