package tools

import (
	"context"
	"net/url"
	"testing"
)

func TestGetStockMovements(t *testing.T) {
	mock := &mockClient{
		getFunc: func(ctx context.Context, path string, params url.Values) ([]byte, error) {
			if path != "/stock_movements" {
				t.Errorf("path = %q, want /stock_movements", path)
			}
			if params.Get("t1") != "2026-05-27T04:00:00.000Z" {
				t.Errorf("t1 = %q, want 2026-05-27T04:00:00.000Z", params.Get("t1"))
			}
			return []byte(`[]`), nil
		},
	}
	defs := stockDefs(mock)
	def := findDef(defs, "get_stock_movements")
	if def == nil {
		t.Fatal("get_stock_movements not found")
	}
	_, err := def.Handler(context.Background(), map[string]any{"t1": "2026-05-27", "t2": "2026-05-28"})
	if err != nil {
		t.Fatalf("Handler() error = %v", err)
	}
}

func TestGetCashMovements(t *testing.T) {
	mock := &mockClient{
		getFunc: func(ctx context.Context, path string, params url.Values) ([]byte, error) {
			if path != "/cash_movements" {
				t.Errorf("path = %q, want /cash_movements", path)
			}
			return []byte(`{}`), nil
		},
	}
	defs := cashDefs(mock)
	def := findDef(defs, "get_cash_movements")
	if def == nil {
		t.Fatal("get_cash_movements not found")
	}
	_, err := def.Handler(context.Background(), map[string]any{"t1": "2026-05-01", "t2": "2026-05-31"})
	if err != nil {
		t.Fatalf("Handler() error = %v", err)
	}
}

func TestGetCashCounts_noDateParams(t *testing.T) {
	mock := &mockClient{
		getFunc: func(ctx context.Context, path string, params url.Values) ([]byte, error) {
			if path != "/cash_counts" {
				t.Errorf("path = %q, want /cash_counts", path)
			}
			return []byte(`{}`), nil
		},
	}
	defs := cashDefs(mock)
	def := findDef(defs, "get_cash_counts")
	if def == nil {
		t.Fatal("get_cash_counts not found")
	}
	_, err := def.Handler(context.Background(), map[string]any{})
	if err != nil {
		t.Fatalf("Handler() error = %v", err)
	}
}

func TestGetTips(t *testing.T) {
	mock := &mockClient{
		getFunc: func(ctx context.Context, path string, params url.Values) ([]byte, error) {
			if path != "/tips" {
				t.Errorf("path = %q, want /tips", path)
			}
			return []byte(`{}`), nil
		},
	}
	defs := tipsDefs(mock)
	def := findDef(defs, "get_tips")
	if def == nil {
		t.Fatal("get_tips not found")
	}
	_, err := def.Handler(context.Background(), map[string]any{"t1": "2026-05-01", "t2": "2026-05-31"})
	if err != nil {
		t.Fatalf("Handler() error = %v", err)
	}
}

func TestGetTipsSummary(t *testing.T) {
	mock := &mockClient{
		getFunc: func(ctx context.Context, path string, params url.Values) ([]byte, error) {
			if path != "/tips_summary" {
				t.Errorf("path = %q, want /tips_summary", path)
			}
			return []byte(`{"tipsCount":10,"total":"50000"}`), nil
		},
	}
	defs := tipsDefs(mock)
	def := findDef(defs, "get_tips_summary")
	if def == nil {
		t.Fatal("get_tips_summary not found")
	}
	result, err := def.Handler(context.Background(), map[string]any{"t1": "2026-05-01", "t2": "2026-05-31"})
	if err != nil {
		t.Fatalf("Handler() error = %v", err)
	}
	if result == "" {
		t.Error("expected non-empty result")
	}
}
