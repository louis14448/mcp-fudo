package tools

import (
	"context"
	"net/url"
	"testing"
)

func TestGetSales_callsCorrectEndpointWithTimestamps(t *testing.T) {
	const fixture = `{"151842":{"id":151842,"saleTypeId":3}}`
	mock := &mockClient{
		getFunc: func(ctx context.Context, path string, params url.Values) ([]byte, error) {
			if path != "/sales" {
				t.Errorf("path = %q, want /sales", path)
			}
			if params.Get("t1") != "2026-05-01T04:00:00.000Z" {
				t.Errorf("t1 = %q, want 2026-05-01T04:00:00.000Z", params.Get("t1"))
			}
			if params.Get("t2") != "2026-05-08T04:00:00.000Z" {
				t.Errorf("t2 = %q, want 2026-05-08T04:00:00.000Z", params.Get("t2"))
			}
			return []byte(fixture), nil
		},
	}

	defs := salesDefs(mock)
	def := findDef(defs, "get_sales")
	if def == nil {
		t.Fatal("get_sales not found")
	}
	result, err := def.Handler(context.Background(), map[string]any{"t1": "2026-05-01", "t2": "2026-05-08"})
	if err != nil {
		t.Fatalf("Handler() error = %v", err)
	}
	if result != fixture {
		t.Errorf("result = %q, want %q", result, fixture)
	}
}

func TestGetSales_invalidDate(t *testing.T) {
	mock := &mockClient{}
	defs := salesDefs(mock)
	def := findDef(defs, "get_sales")
	_, err := def.Handler(context.Background(), map[string]any{"t1": "not-a-date", "t2": "2026-05-08"})
	if err == nil {
		t.Error("expected error for invalid date, got nil")
	}
}

func TestGetSalesSummary_defaultsDateTypeToDay(t *testing.T) {
	mock := &mockClient{
		getFunc: func(ctx context.Context, path string, params url.Values) ([]byte, error) {
			if path != "/sales_summary" {
				t.Errorf("path = %q, want /sales_summary", path)
			}
			if params.Get("dateType") != "d" {
				t.Errorf("dateType = %q, want d", params.Get("dateType"))
			}
			return []byte(`{}`), nil
		},
	}

	defs := salesDefs(mock)
	def := findDef(defs, "get_sales_summary")
	if def == nil {
		t.Fatal("get_sales_summary not found")
	}
	_, err := def.Handler(context.Background(), map[string]any{"t1": "2026-05-01", "t2": "2026-05-08"})
	if err != nil {
		t.Fatalf("Handler() error = %v", err)
	}
}

// findDef is a test helper.
func findDef(defs []Definition, name string) *Definition {
	for i := range defs {
		if defs[i].Name == name {
			return &defs[i]
		}
	}
	return nil
}
