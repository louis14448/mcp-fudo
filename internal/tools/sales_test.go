package tools

import (
	"context"
	"encoding/json"
	"net/url"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/louisbiancherin/mcp-fudo/internal/fudo"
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
			// t2 is inclusive: the range ends at the start of the next day.
			if params.Get("t2") != "2026-05-09T04:00:00.000Z" {
				t.Errorf("t2 = %q, want 2026-05-09T04:00:00.000Z", params.Get("t2"))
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

func salesPage(startID, n int) []byte {
	m := map[string]any{}
	for i := 0; i < n; i++ {
		id := startID + i
		m[strconv.Itoa(id)] = map[string]any{"id": id}
	}
	b, _ := json.Marshal(m)
	return b
}

func TestGetSales_followsPagination(t *testing.T) {
	var pages []string
	mock := &mockClient{
		getFunc: func(ctx context.Context, path string, params url.Values) ([]byte, error) {
			p := params.Get("page")
			pages = append(pages, p)
			switch p {
			case "1":
				return salesPage(1000, salesPageSize), nil
			case "2":
				return salesPage(2000, salesPageSize), nil
			case "3":
				return salesPage(3000, 5), nil
			}
			t.Fatalf("unexpected page %q", p)
			return nil, nil
		},
	}
	def := findDef(salesDefs(mock), "get_sales")
	result, err := def.Handler(context.Background(), map[string]any{"t1": "2026-05-01", "t2": "2026-05-08"})
	if err != nil {
		t.Fatalf("Handler() error = %v", err)
	}
	var got map[string]json.RawMessage
	if err := json.Unmarshal([]byte(result), &got); err != nil {
		t.Fatalf("result is not a JSON object: %v", err)
	}
	if len(got) != 2*salesPageSize+5 {
		t.Errorf("got %d sales, want %d", len(got), 2*salesPageSize+5)
	}
	if strings.Join(pages, ",") != "1,2,3" {
		t.Errorf("pages requested = %v, want 1,2,3", pages)
	}
}

func TestGetSales_stopsWhenPageRepeats(t *testing.T) {
	calls := 0
	mock := &mockClient{
		getFunc: func(ctx context.Context, path string, params url.Values) ([]byte, error) {
			calls++
			return salesPage(1000, salesPageSize), nil
		},
	}
	def := findDef(salesDefs(mock), "get_sales")
	if _, err := def.Handler(context.Background(), map[string]any{"t1": "2026-05-01", "t2": "2026-05-08"}); err != nil {
		t.Fatalf("Handler() error = %v", err)
	}
	if calls != 2 {
		t.Errorf("calls = %d, want 2 (stop when a page brings no new sale)", calls)
	}
}

func TestGetSales_retriesOnRateLimit(t *testing.T) {
	old := rateLimitBackoff
	rateLimitBackoff = []time.Duration{0, 0}
	defer func() { rateLimitBackoff = old }()

	calls := 0
	mock := &mockClient{
		getFunc: func(ctx context.Context, path string, params url.Values) ([]byte, error) {
			calls++
			if calls == 1 {
				return nil, fudo.ErrRateLimit
			}
			return salesPage(1000, 3), nil
		},
	}
	def := findDef(salesDefs(mock), "get_sales")
	if _, err := def.Handler(context.Background(), map[string]any{"t1": "2026-05-01", "t2": "2026-05-08"}); err != nil {
		t.Fatalf("Handler() error = %v", err)
	}
	if calls != 2 {
		t.Errorf("calls = %d, want 2", calls)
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
