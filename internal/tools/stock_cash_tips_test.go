package tools

import (
	"context"
	"net/url"
	"strings"
	"testing"
	"time"
)

func TestGetStockMovements_lean(t *testing.T) {
	client := newFixtureClient(t, map[string][]byte{"/products": productsWith404(t)})
	out := callTool(t, allDefs(client), "get_stock_movements", map[string]any{"t1": "2026-05-27", "t2": "2026-05-28"})

	want := `[{"createdAt":"2026-05-27T22:30:30-04:00","delta":-1,"eventType":"addition-create","id":1497958,"product":"COCA COLA","productId":404,"resulting":116,"saleId":151836}]`
	if out != want {
		t.Errorf("output =\n%s\nwant\n%s", out, want)
	}
	if got := client.params["/stock_movements"].Get("t1"); got != "2026-05-27T04:00:00.000Z" {
		t.Errorf("t1 = %q, want 2026-05-27T04:00:00.000Z", got)
	}
}

func TestGetStockMovements_ingredientAndExpense(t *testing.T) {
	movements := []byte(`[{"id":1,"eventType":"expense-create","delta":5.5,"productId":null,"ingredientId":220,"expense":{"id":77,"amount":1000},"sale":null,"comment":""}]`)
	client := newFixtureClient(t, map[string][]byte{"/stock_movements": movements})
	out := callTool(t, allDefs(client), "get_stock_movements", map[string]any{"t1": "2026-05-27", "t2": "2026-05-28"})

	want := `[{"delta":5.5,"eventType":"expense-create","expenseId":77,"id":1,"ingredient":"Papel Antigrasa","ingredientId":220}]`
	if out != want {
		t.Errorf("output =\n%s\nwant\n%s", out, want)
	}
}

func TestGetStockMovements_summary(t *testing.T) {
	movements := []byte(`[
		{"id":1,"eventType":"addition-create","delta":-1.0,"productId":404,"ingredientId":null},
		{"id":2,"eventType":"addition-create","delta":-2.0,"productId":404,"ingredientId":null},
		{"id":3,"eventType":"manual","delta":10.0,"productId":404,"ingredientId":null},
		{"id":4,"eventType":"combo-addition-create","delta":-0.09,"productId":null,"ingredientId":220},
		{"id":5,"eventType":"combo-addition-create","delta":-0.09,"productId":null,"ingredientId":220},
		{"id":6,"eventType":"combo-addition-create","delta":-0.09,"productId":null,"ingredientId":220},
		{"id":7,"eventType":"manual","delta":-3.0,"productId":999,"ingredientId":null}
	]`)
	client := newFixtureClient(t, map[string][]byte{
		"/stock_movements": movements,
		"/products":        productsWith404(t),
	})
	out := callTool(t, allDefs(client), "get_stock_movements", map[string]any{"t1": "2026-05-27", "t2": "2026-05-28", "summary": "true"})

	want := `[` +
		`{"byEvent":{"manual":-3},"delta":-3,"movements":1,"productId":999},` +
		`{"byEvent":{"combo-addition-create":-0.27},"delta":-0.27,"ingredient":"Papel Antigrasa","ingredientId":220,"movements":3},` +
		`{"byEvent":{"addition-create":-3,"manual":10},"delta":7,"movements":3,"product":"COCA COLA","productId":404}` +
		`]`
	if out != want {
		t.Errorf("output =\n%s\nwant\n%s", out, want)
	}
}

func TestGetStockMovements_catalogFailureKeepsIDs(t *testing.T) {
	mock := &mockClient{
		getFunc: func(ctx context.Context, path string, params url.Values) ([]byte, error) {
			if path == "/stock_movements" {
				return []byte(`[{"id":1,"delta":-1.0,"productId":404,"sale":{"id":9}}]`), nil
			}
			return nil, context.DeadlineExceeded
		},
	}
	defs := stockDefs(mock, NewCatalog(mock, time.Hour))
	out, err := findDef(defs, "get_stock_movements").Handler(context.Background(), map[string]any{"t1": "2026-05-27", "t2": "2026-05-28"})
	if err != nil {
		t.Fatalf("Handler() error = %v", err)
	}
	if want := `[{"delta":-1,"id":1,"productId":404,"saleId":9}]`; out != want {
		t.Errorf("output = %s, want %s", out, want)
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
	defs := cashDefs(mock, NewCatalog(mock, time.Hour))
	def := findDef(defs, "get_cash_movements")
	if def == nil {
		t.Fatal("get_cash_movements not found")
	}
	_, err := def.Handler(context.Background(), map[string]any{"t1": "2026-05-01", "t2": "2026-05-31"})
	if err != nil {
		t.Fatalf("Handler() error = %v", err)
	}
}

func withNow(t *testing.T, now time.Time) {
	t.Helper()
	prev := nowFunc
	nowFunc = func() time.Time { return now }
	t.Cleanup(func() { nowFunc = prev })
}

func TestGetCashCounts_dateRange(t *testing.T) {
	cases := []struct {
		name   string
		now    time.Time
		params map[string]any
		t1, t2 string
	}{
		// 2026-06-10T02:00Z is still 2026-06-09 in Santiago winter time (UTC-4):
		// 30 days ending on 2026-06-09, which is included.
		{"default last 30 days", time.Date(2026, 6, 10, 2, 0, 0, 0, time.UTC), map[string]any{},
			"2026-05-11T04:00:00.000Z", "2026-06-10T04:00:00.000Z"},
		// 2026-12-02T03:30Z is 00:30 on 2026-12-02 in Santiago summer time (UTC-3).
		{"default uses Santiago summer time", time.Date(2026, 12, 2, 3, 30, 0, 0, time.UTC), map[string]any{},
			"2026-11-03T03:00:00.000Z", "2026-12-03T03:00:00.000Z"},
		{"explicit range includes t2", time.Time{}, map[string]any{"t1": "2026-05-27", "t2": "2026-05-28"},
			"2026-05-27T04:00:00.000Z", "2026-05-29T04:00:00.000Z"},
		{"only t1 runs to today", time.Date(2026, 9, 1, 12, 0, 0, 0, time.UTC), map[string]any{"t1": "2026-05-01"},
			"2026-05-01T04:00:00.000Z", "2026-09-02T04:00:00.000Z"},
		{"only t2 keeps 30 days", time.Time{}, map[string]any{"t2": "2026-06-20"},
			"2026-05-22T04:00:00.000Z", "2026-06-21T04:00:00.000Z"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			withNow(t, tc.now)
			client := newFixtureClient(t, nil)
			out := callTool(t, allDefs(client), "get_cash_counts", tc.params)
			p := client.params["/cash_counts"]
			if p.Get("t1") != tc.t1 || p.Get("t2") != tc.t2 || p.Get("dateType") != "d" {
				t.Errorf("params = %v, want t1=%s t2=%s dateType=d", p, tc.t1, tc.t2)
			}
			if !strings.HasPrefix(out, `[{"cashRegisterId":3,`) && !strings.HasPrefix(out, `[{"cashRegister":`) {
				t.Errorf("output = %s", out)
			}
		})
	}
}

func TestGetCashCounts_invalidDate(t *testing.T) {
	client := newFixtureClient(t, nil)
	def := findDef(allDefs(client), "get_cash_counts")
	for _, params := range []map[string]any{{"t1": "27/05/2026"}, {"t2": "2026-13-01"}} {
		if _, err := def.Handler(context.Background(), params); err == nil {
			t.Errorf("expected error for %v", params)
		}
	}
	if client.callCount("/cash_counts") != 0 {
		t.Error("FUDO called despite invalid date")
	}
}

func TestGetCashCounts_dropsNulls(t *testing.T) {
	withNow(t, time.Date(2026, 6, 1, 12, 0, 0, 0, time.UTC))
	out := callTool(t, allDefs(newFixtureClient(t, nil)), "get_cash_counts", map[string]any{})
	for _, null := range []string{"null", `"comment"`, `"canceled"`, `"cashMovement"`} {
		if strings.Contains(out, null) {
			t.Errorf("output contains %s: %s", null, out)
		}
	}
}

func TestGetCashCounts_lean(t *testing.T) {
	withNow(t, time.Date(2026, 6, 1, 12, 0, 0, 0, time.UTC))
	client := newFixtureClient(t, map[string][]byte{
		"/cash_registers": []byte(`{"3":{"id":3,"name":"Servicio","active":true}}`),
	})
	defs := allDefs(client)
	out := callTool(t, defs, "get_cash_counts", map[string]any{})
	want := `[{"cashRegister":"Servicio","closedAt":"2026-05-27T22:33:12-04:00","fiscalIncome":0,"id":4275,"income":666812,"incomeDetail":{"Efectivo":{"payments":4200,"tip":1400}},"init":42450,"leftoverDetail":{"Efectivo":48050,"FudoPagos":0,"Nota crédito / robo":32890,"Tarjeta":628322},"openedAt":"2026-05-27T12:24:31-04:00","realLeftover":709262}]`
	if out != want {
		t.Errorf("output =\n%s\nwant\n%s", out, want)
	}
	if raw := callTool(t, defs, "get_cash_counts", map[string]any{"full": "true"}); raw != string(fixture(t, "cash_counts")) {
		t.Errorf("full=true did not return the raw response: %s", raw)
	}
}

func TestByPaymentTypeName_keepsIDOnCollision(t *testing.T) {
	got := byPaymentTypeName(map[string]any{"1": 1.0, "25": 2.0}, map[string]string{"1": "Efectivo", "25": "Efectivo"})
	if len(got) != 2 || got["Efectivo"] != 1.0 || got["25"] != 2.0 {
		t.Errorf("byPaymentTypeName = %v", got)
	}
}

func TestGetTips_lean(t *testing.T) {
	client := newFixtureClient(t, nil)
	out := callTool(t, allDefs(client), "get_tips", map[string]any{"t1": "2026-05-01", "t2": "2026-05-31"})

	want := `[{"amount":"4365.0","createdAt":"2026-05-27T22:30:02-04:00","id":50791,"paymentType":"Tarjeta","saleId":151821}]`
	if out != want {
		t.Errorf("output =\n%s\nwant\n%s", out, want)
	}
}

func TestGetTips_canceledAndUnknownPaymentType(t *testing.T) {
	tips := []byte(`{"2":{"id":2,"amount":"10.0","canceled":true,"paymentTypeId":99,"createdAt":"x","sale":{"id":5}},"1":{"id":1,"amount":"20.0","canceled":null,"paymentTypeId":1,"createdAt":"y","sale":null}}`)
	client := newFixtureClient(t, map[string][]byte{"/tips": tips})
	out := callTool(t, allDefs(client), "get_tips", map[string]any{"t1": "2026-05-01", "t2": "2026-05-31"})

	want := `[{"amount":"20.0","createdAt":"y","id":1,"paymentType":"Efectivo"},{"amount":"10.0","canceled":true,"createdAt":"x","id":2,"paymentTypeId":99,"saleId":5}]`
	if out != want {
		t.Errorf("output =\n%s\nwant\n%s", out, want)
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
	defs := tipsDefs(mock, NewCatalog(mock, time.Hour))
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
