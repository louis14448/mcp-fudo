package tools

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"reflect"
	"sort"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

// salesTestProducts resolves the product ids used by the sales tests.
const salesTestProducts = `{"527":{"id":527,"name":"MENU TACOS M"},"31":{"id":31,"name":"TACOS M"},` +
	`"19":{"id":19,"name":"TACOS XL"},"404":{"id":404,"name":"COCA COLA"}}`

// salesMock serves /sales through fn and the catalog endpoints from fixtures.
// fn must be safe for concurrent use.
func salesMock(t *testing.T, fn func(params url.Values) ([]byte, error)) *mockClient {
	t.Helper()
	return &mockClient{
		getFunc: func(ctx context.Context, path string, params url.Values) ([]byte, error) {
			switch path {
			case "/sales":
				return fn(params)
			case "/products":
				return []byte(salesTestProducts), nil
			case "/payment_types":
				return fixture(t, "payment_types"), nil
			}
			t.Errorf("unexpected path %q", path)
			return nil, errors.New("unexpected path")
		},
	}
}

func runSales(t *testing.T, client *mockClient, params map[string]any) (string, error) {
	t.Helper()
	def := findDef(salesDefs(client, NewCatalog(client, time.Hour)), "get_sales")
	return def.Handler(context.Background(), params)
}

func mustSales(t *testing.T, client *mockClient, params map[string]any) map[string]any {
	t.Helper()
	out, err := runSales(t, client, params)
	if err != nil {
		t.Fatalf("get_sales: %v", err)
	}
	var got map[string]any
	if err := json.Unmarshal([]byte(out), &got); err != nil {
		t.Fatalf("output is not a JSON object: %v\n%s", err, out)
	}
	return got
}

// line builds a sale line; combo items are {productId, count}.
func line(productID int, count, price float64, combo ...[2]float64) map[string]any {
	l := map[string]any{"productId": productID, "count": count, "price": price, "canceled": nil}
	var items []any
	for _, c := range combo {
		items = append(items, map[string]any{"productId": int(c[0]), "count": c[1], "price": 0.0})
	}
	l["comboAdditions"] = items
	return l
}

func sale(id int, closedAt string, lines ...map[string]any) map[string]any {
	var adds []any
	var total float64
	for _, l := range lines {
		adds = append(adds, l)
		total += l["count"].(float64) * l["price"].(float64)
	}
	return map[string]any{
		"id": id, "closedAt": closedAt, "saleTypeId": 1, "saleStateId": 3, "additions": adds,
		"payments": []any{map[string]any{"paymentTypeId": 1, "amount": total, "canceled": nil}},
	}
}

func salesJSON(sales ...map[string]any) []byte {
	m := map[string]any{}
	for _, s := range sales {
		m[strconv.Itoa(s["id"].(int))] = s
	}
	b, _ := json.Marshal(m)
	return b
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

func TestGetSales_fetchesEachSantiagoDay(t *testing.T) {
	var mu sync.Mutex
	var ranges []string
	client := salesMock(t, func(p url.Values) ([]byte, error) {
		mu.Lock()
		ranges = append(ranges, p.Get("t1")+" "+p.Get("t2")+" "+p.Get("page")+" "+p.Get("dc"))
		mu.Unlock()
		return []byte(`{}`), nil
	})
	// 2026-04-05: Santiago leaves summer time (UTC-3 -> UTC-4) that night.
	mustSales(t, client, map[string]any{"t1": "2026-04-04", "t2": "2026-04-05"})
	sort.Strings(ranges)
	want := []string{
		"2026-04-04T03:00:00.000Z 2026-04-05T04:00:00.000Z 1 0",
		"2026-04-05T04:00:00.000Z 2026-04-06T04:00:00.000Z 1 0",
	}
	if !reflect.DeepEqual(ranges, want) {
		t.Errorf("ranges = %q, want %q", ranges, want)
	}
}

func TestGetSales_followsPagination(t *testing.T) {
	var mu sync.Mutex
	var pages []string
	client := salesMock(t, func(p url.Values) ([]byte, error) {
		mu.Lock()
		pages = append(pages, p.Get("page"))
		mu.Unlock()
		switch p.Get("page") {
		case "1":
			return salesPage(1000, salesPageSize), nil
		case "2":
			return salesPage(2000, salesPageSize), nil
		case "3":
			return salesPage(3000, 5), nil
		}
		return nil, fmt.Errorf("unexpected page %q", p.Get("page"))
	})
	got := mustSales(t, client, map[string]any{"t1": "2026-05-01", "t2": "2026-05-01"})
	if got["total"] != float64(2*salesPageSize+5) {
		t.Errorf("total = %v, want %d", got["total"], 2*salesPageSize+5)
	}
	if strings.Join(pages, ",") != "1,2,3" {
		t.Errorf("pages requested = %v, want 1,2,3", pages)
	}
}

func TestGetSales_stopsWhenPageRepeats(t *testing.T) {
	var calls atomic.Int32
	client := salesMock(t, func(url.Values) ([]byte, error) {
		calls.Add(1)
		return salesPage(1000, salesPageSize), nil
	})
	mustSales(t, client, map[string]any{"t1": "2026-05-01", "t2": "2026-05-01"})
	if calls.Load() != 2 {
		t.Errorf("calls = %d, want 2 (stop when a page brings no new sale)", calls.Load())
	}
}

func TestGetSales_deduplicatesAcrossDays(t *testing.T) {
	client := salesMock(t, func(url.Values) ([]byte, error) { return salesPage(1000, 2), nil })
	got := mustSales(t, client, map[string]any{"t1": "2026-05-01", "t2": "2026-05-07"})
	if got["total"] != 2.0 {
		t.Errorf("total = %v, want 2", got["total"])
	}
}

func TestGetSales_boundedConcurrency(t *testing.T) {
	var inFlight, peak atomic.Int32
	client := salesMock(t, func(url.Values) ([]byte, error) {
		n := inFlight.Add(1)
		for {
			p := peak.Load()
			if n <= p || peak.CompareAndSwap(p, n) {
				break
			}
		}
		time.Sleep(10 * time.Millisecond)
		inFlight.Add(-1)
		return []byte(`{}`), nil
	})
	mustSales(t, client, map[string]any{"t1": "2026-05-01", "t2": "2026-05-14"})
	if p := peak.Load(); p < 2 || int(p) > salesConcurrency {
		t.Errorf("peak concurrent requests = %d, want 2..%d", p, salesConcurrency)
	}
}

func TestGetSales_errorStopsFetch(t *testing.T) {
	var calls atomic.Int32
	client := salesMock(t, func(p url.Values) ([]byte, error) {
		calls.Add(1)
		if strings.HasPrefix(p.Get("t1"), "2026-05-02") {
			return nil, errors.New("boom")
		}
		time.Sleep(5 * time.Millisecond)
		return []byte(`{}`), nil
	})
	_, err := runSales(t, client, map[string]any{"t1": "2026-05-01", "t2": "2026-12-31", "group_by": "month"})
	if err == nil || !strings.Contains(err.Error(), "boom") {
		t.Fatalf("err = %v, want boom", err)
	}
	if calls.Load() > 20 {
		t.Errorf("calls = %d, want the fetch to stop soon after the error", calls.Load())
	}
}

func TestGetSales_leanShape(t *testing.T) {
	client := salesMock(t, func(url.Values) ([]byte, error) { return fixture(t, "sales"), nil })
	out, err := runSales(t, client, map[string]any{"t1": "2026-05-27", "t2": "2026-05-27"})
	if err != nil {
		t.Fatal(err)
	}
	want := `{"sales":[{"closedAt":"2026-05-28T00:12:43-04:00","discount":9990,"id":151842,` +
		`"lines":[{"combo":[{"count":1,"product":"TACOS M"}],"count":1,"price":9990,"product":"MENU TACOS M"}],` +
		`"origin":"uber_eats","payments":[{"amount":9990,"type":"Online ubereats"}],"total":9990,"type":"Delivery"}],"total":1}`
	if out != want {
		t.Errorf("lean output\n got %s\nwant %s", out, want)
	}
}

func TestGetSales_leanDropsCanceledAndKeepsUnknownIDs(t *testing.T) {
	s := sale(7, "2026-05-01T13:00:00-04:00", line(31, 2, 5000), line(999, 1, 100))
	s["additions"] = append(s["additions"].([]any), map[string]any{"productId": 19, "count": 1.0, "price": 8000.0, "canceled": "2026-05-01T13:01:00-04:00"})
	s["payments"] = append(s["payments"].([]any), map[string]any{"paymentTypeId": 4, "amount": 50.0, "canceled": true})
	s["saleTypeId"] = 9
	s["saleStateId"] = 2
	client := salesMock(t, func(url.Values) ([]byte, error) { return salesJSON(s), nil })
	got := mustSales(t, client, map[string]any{"t1": "2026-05-01", "t2": "2026-05-01"})
	ls := got["sales"].([]any)[0].(map[string]any)
	if ls["total"] != 10100.0 || ls["saleTypeId"] != 9.0 || ls["saleStateId"] != 2.0 {
		t.Errorf("sale = %v", ls)
	}
	lines := ls["lines"].([]any)
	if len(lines) != 2 || lines[1].(map[string]any)["productId"] != 999.0 {
		t.Errorf("lines = %v, want 2 lines, unknown product kept as productId", lines)
	}
	if len(ls["payments"].([]any)) != 1 {
		t.Errorf("payments = %v, want the canceled one dropped", ls["payments"])
	}
}

func TestGetSales_productFilterAndLimit(t *testing.T) {
	client := salesMock(t, func(url.Values) ([]byte, error) {
		return salesJSON(
			sale(1, "2026-05-01T12:00:00-04:00", line(404, 1, 1500)),
			sale(2, "2026-05-01T12:30:00-04:00", line(31, 1, 7000), line(404, 2, 1500)),
			sale(3, "2026-05-01T13:00:00-04:00", line(527, 1, 9990, [2]float64{31, 1})),
			sale(4, "2026-05-01T14:00:00-04:00", line(19, 1, 9000)),
		), nil
	})
	got := mustSales(t, client, map[string]any{"t1": "2026-05-01", "t2": "2026-05-01", "product": "TACOS m", "limit": "1"})
	if got["total"] != 2.0 {
		t.Errorf("total = %v, want 2 (sales 2 and 3)", got["total"])
	}
	sales := got["sales"].([]any)
	if len(sales) != 1 {
		t.Fatalf("sales = %v, want 1 after limit", sales)
	}
	first := sales[0].(map[string]any)
	if first["id"] != 2.0 || len(first["lines"].([]any)) != 1 {
		t.Errorf("first = %v, want sale 2 with only its TACOS M line", first)
	}
}

func TestGetSales_full(t *testing.T) {
	client := salesMock(t, func(url.Values) ([]byte, error) { return fixture(t, "sales"), nil })
	out, err := runSales(t, client, map[string]any{"t1": "2026-05-27", "t2": "2026-05-27", "full": true})
	if err != nil {
		t.Fatal(err)
	}
	var got, want any
	json.Unmarshal([]byte(out), &got)
	json.Unmarshal(fixture(t, "sales"), &want)
	if !reflect.DeepEqual(got, want) {
		t.Errorf("full output differs from the raw FUDO sales")
	}
	if _, err := runSales(t, client, map[string]any{"t1": "2026-05-27", "t2": "2026-05-27", "full": "true", "group_by": "day"}); err == nil {
		t.Error("full with group_by: expected an error")
	}
}

func TestGetSales_invalidParams(t *testing.T) {
	client := salesMock(t, func(url.Values) ([]byte, error) { return []byte(`{}`), nil })
	for _, p := range []map[string]any{
		{"t1": "not-a-date", "t2": "2026-05-08"},
		{"t1": "2026-05-08", "t2": "2026-05-01"},
		{"t1": "2026-05-01", "t2": "2026-05-08", "group_by": "year"},
		{"t1": "2026-05-01", "t2": "2026-05-08", "limit": "-1"},
		{"t1": "2026-05-01", "t2": "2026-05-08", "limit": "ten"},
		{"t1": "2026-05-01", "t2": "2026-05-08", "limit": 2.5},
	} {
		if _, err := runSales(t, client, p); err == nil {
			t.Errorf("params %v: expected an error", p)
		}
	}
}

// aggregationSales spans two months and two weeks, with a combo.
func aggregationClient(t *testing.T) *mockClient {
	return salesMock(t, func(p url.Values) ([]byte, error) {
		day := p.Get("t1")[:10]
		switch day {
		case "2026-05-29": // Friday; UTC date of 2026-05-29 in Santiago
			return salesJSON(
				sale(1, "2026-05-29T21:00:00-04:00", line(31, 2, 7000), line(404, 1, 1500)),
				sale(2, "2026-05-29T22:00:00-04:00", line(527, 1, 9990, [2]float64{31, 1})),
			), nil
		case "2026-06-01": // Monday, next week and month
			// 23:30 Santiago on 2026-06-01 is 03:30Z on 2026-06-02.
			return salesJSON(sale(3, "2026-06-02T03:30:00Z", line(19, 1, 9000), line(31, 1, 7000))), nil
		}
		return []byte(`{}`), nil
	})
}

func TestGetSales_groupBy(t *testing.T) {
	type row = map[string]any
	cases := []struct {
		groupBy, product string
		tickets          float64
		rows             []row
	}{
		{"product", "", 3, []row{
			{"product": "TACOS M", "quantity": 3.0, "comboQuantity": 1.0, "amount": 21000.0, "tickets": 3.0},
			{"product": "MENU TACOS M", "quantity": 1.0, "amount": 9990.0, "tickets": 1.0},
			{"product": "TACOS XL", "quantity": 1.0, "amount": 9000.0, "tickets": 1.0},
			{"product": "COCA COLA", "quantity": 1.0, "amount": 1500.0, "tickets": 1.0},
		}},
		{"day", "", 3, []row{
			{"day": "2026-05-29", "quantity": 4.0, "amount": 25490.0, "tickets": 2.0},
			{"day": "2026-06-01", "quantity": 2.0, "amount": 16000.0, "tickets": 1.0},
		}},
		{"week", "", 3, []row{
			{"week": "2026-05-25", "quantity": 4.0, "amount": 25490.0, "tickets": 2.0},
			{"week": "2026-06-01", "quantity": 2.0, "amount": 16000.0, "tickets": 1.0},
		}},
		{"month", "tacos", 3, []row{
			{"month": "2026-05", "quantity": 3.0, "comboQuantity": 1.0, "amount": 23990.0, "tickets": 2.0},
			{"month": "2026-06", "quantity": 2.0, "amount": 16000.0, "tickets": 1.0},
		}},
		{"product,month", "tacos ", 3, []row{
			{"product": "MENU TACOS M", "month": "2026-05", "quantity": 1.0, "amount": 9990.0, "tickets": 1.0},
			{"product": "TACOS M", "month": "2026-05", "quantity": 2.0, "comboQuantity": 1.0, "amount": 14000.0, "tickets": 2.0},
			{"product": "TACOS M", "month": "2026-06", "quantity": 1.0, "amount": 7000.0, "tickets": 1.0},
			{"product": "TACOS XL", "month": "2026-06", "quantity": 1.0, "amount": 9000.0, "tickets": 1.0},
		}},
		{"product,day", "coca", 1, []row{
			{"product": "COCA COLA", "day": "2026-05-29", "quantity": 1.0, "amount": 1500.0, "tickets": 1.0},
		}},
		{"product,week", "xl", 1, []row{
			{"product": "TACOS XL", "week": "2026-06-01", "quantity": 1.0, "amount": 9000.0, "tickets": 1.0},
		}},
	}
	for _, tc := range cases {
		t.Run(tc.groupBy+"/"+tc.product, func(t *testing.T) {
			got := mustSales(t, aggregationClient(t), map[string]any{
				"t1": "2026-05-29", "t2": "2026-06-01", "group_by": tc.groupBy, "product": tc.product,
			})
			if got["tickets"] != tc.tickets {
				t.Errorf("tickets = %v, want %v", got["tickets"], tc.tickets)
			}
			var rows []row
			for _, r := range got["rows"].([]any) {
				rows = append(rows, r.(row))
			}
			if !reflect.DeepEqual(rows, tc.rows) {
				t.Errorf("rows\n got %v\nwant %v", rows, tc.rows)
			}
		})
	}
}

func TestGetSales_emptyPageAsArray(t *testing.T) {
	client := salesMock(t, func(url.Values) ([]byte, error) { return []byte(`[]`), nil })
	got := mustSales(t, client, map[string]any{"t1": "2026-05-01", "t2": "2026-05-03", "group_by": "day"})
	if got["tickets"] != 0.0 {
		t.Errorf("tickets = %v, want 0", got["tickets"])
	}
}

// A sale opened before midnight and closed after it belongs to the day /sales
// returned it for, its creation day.
func TestGetSales_groupByUsesCreationDay(t *testing.T) {
	client := salesMock(t, func(url.Values) ([]byte, error) { return fixture(t, "sales"), nil })
	got := mustSales(t, client, map[string]any{"t1": "2026-05-27", "t2": "2026-05-27", "group_by": "day"})
	rows := got["rows"].([]any)
	if len(rows) != 1 || rows[0].(map[string]any)["day"] != "2026-05-27" {
		t.Errorf("rows = %v, want one row for 2026-05-27", rows)
	}
}

func TestGetSales_canceledOnlySaleIsNoTicket(t *testing.T) {
	s := sale(1, "2026-05-01T12:00:00-04:00")
	s["additions"] = []any{map[string]any{"productId": 31, "count": 1.0, "price": 7000.0, "canceled": true}}
	client := salesMock(t, func(url.Values) ([]byte, error) { return salesJSON(s), nil })
	got := mustSales(t, client, map[string]any{"t1": "2026-05-01", "t2": "2026-05-01", "group_by": "day"})
	if got["tickets"] != 0.0 {
		t.Errorf("tickets = %v, want 0", got["tickets"])
	}
}

func TestGetSales_rangeCaps(t *testing.T) {
	client := salesMock(t, func(url.Values) ([]byte, error) { return []byte(`{}`), nil })
	for _, p := range []map[string]any{
		{"t1": "2026-01-01", "t2": "2026-02-01"},
		{"t1": "2026-01-01", "t2": "2026-02-01", "full": true},
		{"t1": "2023-01-01", "t2": "2026-12-31", "group_by": "month"},
	} {
		if _, err := runSales(t, client, p); err == nil || !strings.Contains(err.Error(), "too many") {
			t.Errorf("params %v: err = %v, want a range error", p, err)
		}
	}
	if _, err := runSales(t, client, map[string]any{"t1": "2026-01-01", "t2": "2026-01-31"}); err != nil {
		t.Errorf("31 days of tickets: %v", err)
	}
}

func TestGetSales_productFilterFailsWithoutCatalog(t *testing.T) {
	client := &mockClient{getFunc: func(_ context.Context, path string, _ url.Values) ([]byte, error) {
		if path == "/products" {
			return nil, errors.New("catalog down")
		}
		return salesJSON(sale(1, "2026-05-01T12:00:00-04:00", line(31, 1, 7000))), nil
	}}
	_, err := runSales(t, client, map[string]any{"t1": "2026-05-01", "t2": "2026-05-01", "product": "tacos"})
	if err == nil || !strings.Contains(err.Error(), "catalog down") {
		t.Errorf("err = %v, want the catalog error", err)
	}
}

func TestGetSales_groupByLimitKeepsTotal(t *testing.T) {
	got := mustSales(t, aggregationClient(t), map[string]any{
		"t1": "2026-05-29", "t2": "2026-06-01", "group_by": "product", "limit": 2.0,
	})
	if len(got["rows"].([]any)) != 2 || got["rowsTotal"] != 4.0 {
		t.Errorf("rows = %d, rowsTotal = %v, want 2 and 4", len(got["rows"].([]any)), got["rowsTotal"])
	}
}

// TestGetSales_tacosSizes24Months is the W5 acceptance case: monthly units
// and amount per tacos size over 24 months in one call, well under the
// ~25k-token MCP output cap.
func TestGetSales_tacosSizes24Months(t *testing.T) {
	sizes := map[int]string{101: "TACOS S", 102: "TACOS M", 103: "TACOS L", 104: "TACOS XL", 105: "TACOS XXL"}
	products := map[string]any{"404": map[string]any{"id": 404, "name": "COCA COLA"}}
	for id, n := range sizes {
		products[strconv.Itoa(id)] = map[string]any{"id": id, "name": n}
	}
	productsJSON, _ := json.Marshal(products)
	var nextID atomic.Int64
	nextID.Store(100000)
	client := &mockClient{getFunc: func(_ context.Context, path string, p url.Values) ([]byte, error) {
		if path == "/products" {
			return productsJSON, nil
		}
		from, _ := time.Parse(fudoTimeLayout, p.Get("t1"))
		at := from.Add(15 * time.Hour).Format(time.RFC3339)
		var sales []map[string]any
		for i := 0; i < 20; i++ {
			sales = append(sales, sale(int(nextID.Add(1)), at, line(101+i%5, 1, 5000), line(404, 1, 1500)))
		}
		return salesJSON(sales...), nil
	}}
	out, err := runSales(t, client, map[string]any{
		"t1": "2024-12-01", "t2": "2026-11-30", "group_by": "product,month", "product": "tacos",
	})
	if err != nil {
		t.Fatal(err)
	}
	var got struct {
		Tickets int              `json:"tickets"`
		Rows    []map[string]any `json:"rows"`
	}
	if err := json.Unmarshal([]byte(out), &got); err != nil {
		t.Fatal(err)
	}
	if len(got.Rows) != 5*24 {
		t.Errorf("rows = %d, want 120 (5 sizes x 24 months)", len(got.Rows))
	}
	if got.Tickets != 730*20 {
		t.Errorf("tickets = %d, want %d", got.Tickets, 730*20)
	}
	// ~4 bytes per token: 25k tokens is ~100 KB.
	if len(out) > 20000 {
		t.Errorf("output = %d bytes, want well under the token cap", len(out))
	}
	t.Logf("24-month tacos aggregation: %d bytes, %d rows", len(out), len(got.Rows))
}

func TestPeriodKey(t *testing.T) {
	loc := santiagoLocation()
	sunday := time.Date(2026, 5, 31, 23, 0, 0, 0, loc)
	if k := periodKey(sunday, "week"); k != "2026-05-25" {
		t.Errorf("week of Sunday 2026-05-31 = %s, want 2026-05-25", k)
	}
	if k := periodKey(sunday, "month"); k != "2026-05" {
		t.Errorf("month = %s", k)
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

	def := findDef(salesDefs(mock, NewCatalog(mock, time.Hour)), "get_sales_summary")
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

func TestGetSales_pageGuardIsAnError(t *testing.T) {
	var page atomic.Int32
	client := salesMock(t, func(url.Values) ([]byte, error) {
		return salesPage(int(page.Add(1))*1000, salesPageSize), nil
	})
	_, err := runSales(t, client, map[string]any{"t1": "2026-05-01", "t2": "2026-05-01"})
	if err == nil || !strings.Contains(err.Error(), "truncated") {
		t.Errorf("err = %v, want a truncation error", err)
	}
}
