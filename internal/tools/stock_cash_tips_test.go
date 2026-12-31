package tools

import (
	"context"
	"encoding/json"
	"errors"
	"net/url"
	"strings"
	"testing"
	"time"
)

var may27 = map[string]any{"t1": "2026-05-27", "t2": "2026-05-27"}

// may27Filter is the Santiago day of may27 (UTC-4), end included.
const may27Filter = "and(gte.2026-05-27T04:00:00Z,lte.2026-05-28T03:59:59Z)"

func TestGetStockMovements_lean(t *testing.T) {
	client := newFixtureClient(t, nil)
	out := callTool(t, allDefs(client), "get_stock_movements", may27)

	want := `{"data":[` +
		`{"createdAt":"2026-05-27T22:30:30-04:00","delta":-3,"eventType":"manual","id":1007,"productId":999,"reason":"merma","resulting":0},` +
		`{"createdAt":"2026-05-27T22:30:30-04:00","delta":-0.09,"eventType":"addition-create","id":1006,"ingredient":"CAJA DEMO","ingredientId":220,"resulting":99.82,"saleId":8002},` +
		`{"createdAt":"2026-05-27T22:30:30-04:00","delta":-0.09,"eventType":"addition-create","id":1005,"ingredient":"CAJA DEMO","ingredientId":220,"resulting":99.91,"saleId":8002},` +
		`{"createdAt":"2026-05-27T22:30:30-04:00","delta":5.5,"eventType":"expense-create","expenseId":77,"id":1004,"ingredient":"CAJA DEMO","ingredientId":220,"resulting":100},` +
		`{"createdAt":"2026-05-27T22:30:30-04:00","delta":-1,"eventType":"addition-create","id":1003,"product":"REFRESCO DEMO","productId":404,"resulting":116,"saleId":8001}` +
		`],"note":"Names missing, ids shown instead: product: 1 not named by FUDO"}`
	if out != want {
		t.Errorf("output =\n%s\nwant\n%s", out, want)
	}
	if got := client.params["/v1alpha1/stock-movements"].Get("filter[createdAt]"); got != may27Filter {
		t.Errorf("filter = %q, want %q", got, may27Filter)
	}
}

func TestGetStockMovements_keepsTheItemWithoutItsSale(t *testing.T) {
	movements := `{"data":[{"type":"StockMovement","id":"1","attributes":{"delta":-1},"relationships":{"item":{"data":{"type":"Item","id":"601"}}}}]}`
	client := newFixtureClient(t, map[string][]byte{"/v1alpha1/stock-movements": []byte(movements)})
	if out := callTool(t, allDefs(client), "get_stock_movements", may27); out != `[{"delta":-1,"id":1,"itemId":601}]` {
		t.Errorf("output = %s", out)
	}
}

func TestGetStockMovements_summary(t *testing.T) {
	out := callTool(t, allDefs(newFixtureClient(t, nil)), "get_stock_movements",
		map[string]any{"t1": "2026-05-27", "t2": "2026-05-27", "summary": "true"})

	want := `{"data":[` +
		`{"byEvent":{"manual":-3},"delta":-3,"movements":1,"productId":999},` +
		`{"byEvent":{"addition-create":-1},"delta":-1,"movements":1,"product":"REFRESCO DEMO","productId":404},` +
		`{"byEvent":{"addition-create":-0.18,"expense-create":5.5},"delta":5.32,"ingredient":"CAJA DEMO","ingredientId":220,"movements":3}` +
		`],"note":"Names missing, ids shown instead: product: 1 not named by FUDO"}`
	if out != want {
		t.Errorf("output =\n%s\nwant\n%s", out, want)
	}
}

func TestGetCashMovements(t *testing.T) {
	client := newFixtureClient(t, nil)
	out := callTool(t, allDefs(client), "get_cash_movements", may27)

	want := `[{"amount":1500,"cashRegisterId":3,"comment":"cambio demo","createdAt":"2026-05-27T21:30:00-04:00","id":31,"paymentTypeId":1,"type":"outcome","userId":70}]`
	if out != want {
		t.Errorf("output =\n%s\nwant\n%s", out, want)
	}
	if got := client.params["/v1alpha1/cash-movements"].Get("filter[createdAt]"); got != may27Filter {
		t.Errorf("filter = %q, want %q", got, may27Filter)
	}
}

// TestV1Tools_requestWhatTheyShow guards the include and fields parameters:
// the fixtures hold the related data whatever the request asks.
func TestV1Tools_requestWhatTheyShow(t *testing.T) {
	client := newFixtureClient(t, nil)
	defs := allDefs(client)
	for _, tc := range []struct{ tool, path, param, want string }{
		{"get_stock_movements", "stock-movements", "include", "product,ingredient,item,item.sale"},
		{"get_stock_movements", "stock-movements", "fields[stockMovement]", "comment,createdAt,delta,eventType,expense,ingredient,item,product,reason,resulting"},
		{"get_stock_movements", "stock-movements", "sort", "-createdAt"},
		{"get_tips", "tips", "include", "paymentMethod"},
		{"get_tips", "tips", "fields[tip]", "amount,createdAt,canceled,paymentMethod,sale"},
		{"get_cash_counts", "cash-counts", "include", "cashRegister"},
		{"get_cash_counts", "cash-counts", "fields[cashCount]", "canceled,openedAt,closedAt,init,income,expenditure,realLeftover,comment,incomeDetail,leftoverDetail,cashRegister"},
		{"get_cash_movements", "cash-movements", "fields[cashMovement]", "amount,movementType,comment,createdAt,canceled,cashRegister,paymentMethod,createdBy"},
		{"get_cash_registers", "cash-registers", "fields[cashRegister]", "name,active,isDefault"},
		{"get_providers", "providers", "fields[provider]", "name,active,comment,email,phone,address,fiscalNumber,providerHouseAccountBalance"},
	} {
		callTool(t, defs, tc.tool, may27)
		if got := client.params["/v1alpha1/"+tc.path].Get(tc.param); got != tc.want {
			t.Errorf("%s %s = %q, want %q", tc.tool, tc.param, got, tc.want)
		}
	}
}

func withNow(t *testing.T, now time.Time) {
	t.Helper()
	prev := nowFunc
	nowFunc = func() time.Time { return now }
	t.Cleanup(func() { nowFunc = prev })
}

// countsClient answers the two cash count requests: closed is the answer for a
// closing date filter, open the one for the counts still open. It records the
// closing date filter and fails every other route.
func countsClient(t *testing.T, closed, open string, filter *string) *mockClient {
	t.Helper()
	return &mockClient{getFunc: func(_ context.Context, path string, params url.Values) ([]byte, error) {
		if path != "/v1alpha1/cash-counts" {
			return nil, errors.New("boom")
		}
		if f := params.Get("filter[closedAt]"); f != "is.null" {
			if filter != nil {
				*filter = f
			}
			return []byte(closed), nil
		}
		return []byte(open), nil
	}}
}

func TestGetCashCounts_dateRange(t *testing.T) {
	cases := []struct {
		name   string
		now    time.Time
		params map[string]any
		want   string
	}{
		// 2026-06-10T02:00Z is still 2026-06-09 in Santiago winter time (UTC-4):
		// 30 days ending on 2026-06-09, which is included.
		{"default last 30 days", time.Date(2026, 6, 10, 2, 0, 0, 0, time.UTC), map[string]any{},
			"and(gte.2026-05-11T04:00:00Z,lte.2026-06-10T03:59:59Z)"},
		// 2026-12-02T03:30Z is 00:30 on 2026-12-02 in Santiago summer time (UTC-3).
		{"default uses Santiago summer time", time.Date(2026, 12, 2, 3, 30, 0, 0, time.UTC), map[string]any{},
			"and(gte.2026-11-03T03:00:00Z,lte.2026-12-03T02:59:59Z)"},
		{"explicit range includes t2", time.Time{}, map[string]any{"t1": "2026-05-27", "t2": "2026-05-28"},
			"and(gte.2026-05-27T04:00:00Z,lte.2026-05-29T03:59:59Z)"},
		{"only t1 runs to today", time.Date(2026, 9, 1, 12, 0, 0, 0, time.UTC), map[string]any{"t1": "2026-05-01"},
			"and(gte.2026-05-01T04:00:00Z,lte.2026-09-02T03:59:59Z)"},
		{"only t2 keeps 30 days", time.Time{}, map[string]any{"t2": "2026-06-20"},
			"and(gte.2026-05-22T04:00:00Z,lte.2026-06-21T03:59:59Z)"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			withNow(t, tc.now)
			var got string
			client := countsClient(t, `{"data":[]}`, `{"data":[]}`, &got)
			callTool(t, cashDefs(client, NewCatalog(client, time.Hour)), "get_cash_counts", tc.params)
			if got != tc.want {
				t.Errorf("filter = %q, want %q", got, tc.want)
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
	if client.callCount("/v1alpha1/cash-counts") != 0 {
		t.Error("FUDO called despite invalid date")
	}
}

func TestGetCashCounts_lean(t *testing.T) {
	client := newFixtureClient(t, nil)
	defs := allDefs(client)
	out := callTool(t, defs, "get_cash_counts", may27)
	want := `[{"cashRegister":"Terraza demo","closedAt":"2026-05-27T22:30:00-04:00","id":500,"income":20000,"incomeDetail":{"Efectivo demo":{"payments":15000,"tip":1000},"Tarjeta demo":{"payments":4000}},"init":10000,"leftoverDetail":{"77":0,"Efectivo demo":24500,"Tarjeta demo":4000},"openedAt":"2026-05-27T12:00:00-04:00","outcome":1500,"realLeftover":28500}]`
	if out != want {
		t.Errorf("output =\n%s\nwant\n%s", out, want)
	}

	full := callTool(t, defs, "get_cash_counts", map[string]any{"t1": "2026-05-27", "t2": "2026-05-27", "full": "true"})
	if !strings.Contains(full, `"cashRegisterId":3`) || !strings.Contains(full, `"leftoverDetail":{"1":24500`) {
		t.Errorf("full = %s", full)
	}
	if fields := client.params["/v1alpha1/cash-counts"].Get("fields[cashCount]"); !strings.Contains(fields, "outcomeDetailByDate") {
		t.Errorf("full asked only for %s", fields)
	}
}

func TestGetCashCounts_addsTheOpenOnesOfThePeriod(t *testing.T) {
	count := func(id, opened, closed string) string {
		return `{"type":"CashCount","id":"` + id + `","attributes":{"openedAt":"` + opened + `","closedAt":` + closed + `}}`
	}
	client := countsClient(t,
		`{"data":[`+count("1", "2026-05-27T14:00:00Z", `"2026-05-28T02:00:00Z"`)+`]}`,
		`{"data":[`+strings.Join([]string{
			count("1", "2026-05-27T14:00:00Z", "null"), // closed between the two requests
			count("2", "2026-05-27T15:00:00Z", "null"),
			count("3", "2026-05-26T15:00:00Z", "null"),
			count("4", "2026-05-28T04:00:00Z", "null"),
		}, ",")+`]}`, nil)
	out := callTool(t, cashDefs(client, NewCatalog(client, time.Hour)), "get_cash_counts", may27)
	var got struct {
		Note string
		Data []struct {
			ID       int
			ClosedAt string
		}
	}
	if err := json.Unmarshal([]byte(out), &got); err != nil {
		t.Fatalf("%v: %s", err, out)
	}
	if len(got.Data) != 2 || got.Data[0].ID != 2 || got.Data[1].ID != 1 || got.Data[1].ClosedAt == "" {
		t.Errorf("counts = %+v, want the open 2, then the closed 1", got.Data)
	}
}

func TestGetCashCounts_saysThatNamesAreMissing(t *testing.T) {
	client := countsClient(t, string(fixture(t, "v1alpha1/cash-counts")), `{"data":[]}`, nil)
	out := callTool(t, cashDefs(client, NewCatalog(client, time.Hour)), "get_cash_counts", may27)
	if !strings.Contains(out, `"leftoverDetail":{"1":24500,"4":4000,"77":0}`) {
		t.Errorf("ids are not kept: %s", out)
	}
	if !strings.Contains(out, `"note":"Names missing, ids shown instead: payment_types: `) {
		t.Errorf("no note about the missing names: %s", out)
	}

	unnamed := strings.Replace(string(fixture(t, "v1alpha1/cash-counts")), `"type":"CashRegister","id":"3","attributes"`, `"type":"CashRegister","id":"4","attributes"`, 1)
	client = countsClient(t, unnamed, `{"data":[]}`, nil)
	out = callTool(t, cashDefs(client, NewCatalog(client, time.Hour)), "get_cash_counts", may27)
	if !strings.Contains(out, `"cashRegisterId":3`) || !strings.Contains(out, "cashRegister: 1 not named by FUDO") {
		t.Errorf("no note about the cash register: %s", out)
	}
}

func TestGetCashCounts_slowNamesDoNotHoldTheAnswer(t *testing.T) {
	defer func(d time.Duration) { nameLookupTimeout = d }(nameLookupTimeout)
	nameLookupTimeout = 10 * time.Millisecond
	counts := countsClient(t, string(fixture(t, "v1alpha1/cash-counts")), `{"data":[]}`, nil)
	client := &mockClient{getFunc: func(ctx context.Context, path string, params url.Values) ([]byte, error) {
		if path == "/v1alpha1/payment-methods" { // rate limited: waits for the caller to give up
			<-ctx.Done()
			return nil, ctx.Err()
		}
		return counts.getFunc(ctx, path, params)
	}}
	out := callTool(t, cashDefs(client, NewCatalog(client, time.Hour)), "get_cash_counts", may27)
	if !strings.Contains(out, "Names missing") || !strings.Contains(out, `"income":20000`) {
		t.Errorf("output = %s", out)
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
	out := callTool(t, allDefs(client), "get_tips", may27)

	want := `{"data":[{"amount":300.5,"canceled":true,"createdAt":"2026-05-27T21:00:00-04:00","id":90,"paymentTypeId":99},{"amount":1200,"createdAt":"2026-05-27T22:30:02-04:00","id":91,"paymentType":"Tarjeta demo","saleId":8001}],"note":"Names missing, ids shown instead: paymentMethod: 1 not named by FUDO"}`
	if out != want {
		t.Errorf("output =\n%s\nwant\n%s", out, want)
	}
	if got := client.params["/v1alpha1/tips"].Get("filter[createdAt]"); got != may27Filter {
		t.Errorf("filter = %q, want %q", got, may27Filter)
	}
}

func TestGetTipsSummary(t *testing.T) {
	answer := `{"data":{"type":"TipsSummary","id":"x","attributes":{"count":3,"total":4500.5}}}`
	var body string
	mock := &mockClient{postFunc: func(_ context.Context, path string, b any) ([]byte, error) {
		if path != "/v1alpha1/tips/summaries" {
			t.Errorf("path = %q", path)
		}
		raw, _ := json.Marshal(b)
		body = string(raw)
		return []byte(answer), nil
	}}
	defs := tipsDefs(mock)
	if out := callTool(t, defs, "get_tips_summary", may27); out != `{"tipsCount":3,"total":4500.5}` {
		t.Errorf("output = %s", out)
	}
	if want := `{"data":{"attributes":{"filter":{"createdAt":"` + may27Filter + `"}},"type":"TipsSummary"}}`; body != want {
		t.Errorf("body = %s, want %s", body, want)
	}

	answer = `{"data":{"type":"TipsSummary","id":"x","attributes":{"count":0,"total":null}}}`
	if out := callTool(t, defs, "get_tips_summary", may27); out != `{"tipsCount":0,"total":0}` {
		t.Errorf("period without tips = %s", out)
	}

	answer = `{"data":{"type":"TipsSummary","id":"x","attributes":{}}}`
	if _, err := findDef(defs, "get_tips_summary").Handler(context.Background(), may27); err == nil {
		t.Error("an answer without figures must be an error, not a zero")
	}
}
