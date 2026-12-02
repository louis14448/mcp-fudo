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

// ---- helpers -------------------------------------------------------------

// salesMock serves /v1alpha1/sales through v1 and the legacy /sales through
// legacy. Both must be safe for concurrent use; nil fails the test.
func salesMock(t *testing.T, v1, legacy func(params url.Values) ([]byte, error)) *mockClient {
	t.Helper()
	return &mockClient{
		getFunc: func(ctx context.Context, path string, params url.Values) ([]byte, error) {
			switch {
			case path == "/v1alpha1/sales" && v1 != nil:
				return v1(params)
			case path == "/sales" && legacy != nil:
				return legacy(params)
			}
			t.Errorf("unexpected path %q", path)
			return nil, errors.New("unexpected path")
		},
	}
}

func legacyMock(t *testing.T, fn func(params url.Values) ([]byte, error)) *mockClient {
	return salesMock(t, nil, fn)
}

func v1Mock(t *testing.T, fn func(params url.Values) ([]byte, error)) *mockClient {
	return salesMock(t, fn, nil)
}

// v1Pages serves the given sales 500 per page, like /v1alpha1/sales.
func v1Pages(sales ...tSale) func(url.Values) ([]byte, error) {
	return func(p url.Values) ([]byte, error) {
		page, _ := strconv.Atoi(p.Get("page[number]"))
		from := min((page-1)*v1PageSize, len(sales))
		to := min(from+v1PageSize, len(sales))
		return v1Doc(sales[from:to]...), nil
	}
}

func runSales(t *testing.T, client *mockClient, params map[string]any) (string, error) {
	t.Helper()
	return findDef(salesDefs(client), "get_sales").Handler(context.Background(), params)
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

// tSale, tLine and tPay describe a /v1alpha1 sale for v1Doc.
type tSale struct {
	id       int
	created  string // RFC3339
	state    string // "" = CLOSED
	saleType string // "" = EAT-IN
	lines    []tLine
	payments []tPay
}

type tLine struct {
	pid      int
	name     string // "" = product not included
	qty      float64
	price    float64
	canceled bool
	subs     []tLine
}

type tPay struct {
	method   int
	name     string // "" = payment method not included
	amount   float64
	canceled bool
}

func ln(pid int, name string, qty, price float64, subs ...tLine) tLine {
	return tLine{pid: pid, name: name, qty: qty, price: price, subs: subs}
}

// v1Doc builds a /v1alpha1/sales JSON:API page.
func v1Doc(sales ...tSale) []byte {
	type ref = map[string]any
	data := []any{}
	var included []any
	seen := map[string]bool{}
	include := func(typ, id string, attrs, rels map[string]any) {
		if seen[typ+id] {
			return
		}
		seen[typ+id] = true
		r := map[string]any{"type": typ, "id": id, "attributes": attrs}
		if rels != nil {
			r["relationships"] = rels
		}
		included = append(included, r)
	}
	next := 0
	newID := func() string { next++; return strconv.Itoa(next) }
	canceledAt := func(c bool) any {
		if c {
			return "2026-01-01T00:00:00Z"
		}
		return nil
	}
	var lineRes func(typ string, l tLine) ref
	lineRes = func(typ string, l tLine) ref {
		id := newID()
		rels := map[string]any{"product": map[string]any{"data": ref{"type": "Product", "id": strconv.Itoa(l.pid)}}}
		if typ == "Item" {
			var subRefs []any
			for _, s := range l.subs {
				subRefs = append(subRefs, lineRes("Subitem", s))
			}
			rels["subitems"] = map[string]any{"data": subRefs}
		}
		if l.name != "" {
			include("Product", strconv.Itoa(l.pid), map[string]any{"name": l.name}, nil)
		}
		attrs := map[string]any{"quantity": l.qty, "price": l.price, "status": "PENDING"}
		if typ == "Item" {
			attrs["canceled"] = canceledAt(l.canceled) // FUDO subitems have no canceled attribute
		}
		include(typ, id, attrs, rels)
		return ref{"type": typ, "id": id}
	}
	for _, s := range sales {
		state, typ := s.state, s.saleType
		if state == "" {
			state = "CLOSED"
		}
		if typ == "" {
			typ = "EAT-IN"
		}
		var items, pays []any
		var total float64
		for _, l := range s.lines {
			items = append(items, lineRes("Item", l))
			if !l.canceled {
				total += l.qty * l.price
			}
		}
		for _, p := range s.payments {
			id := newID()
			include("Payment", id, map[string]any{"amount": p.amount, "canceled": canceledAt(p.canceled)},
				map[string]any{"paymentMethod": map[string]any{"data": ref{"type": "PaymentMethod", "id": strconv.Itoa(p.method)}}})
			if p.name != "" {
				include("PaymentMethod", strconv.Itoa(p.method), map[string]any{"name": p.name}, nil)
			}
			pays = append(pays, ref{"type": "Payment", "id": id})
		}
		data = append(data, map[string]any{
			"type": "Sale", "id": strconv.Itoa(s.id),
			"attributes": map[string]any{"createdAt": s.created, "closedAt": s.created, "total": total, "saleType": typ, "saleState": state},
			"relationships": map[string]any{
				"items": map[string]any{"data": items}, "payments": map[string]any{"data": pays},
				"discounts": map[string]any{"data": []any{}},
			},
		})
	}
	b, _ := json.Marshal(map[string]any{"data": data, "included": included})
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

// ---- compact tickets and totals (/v1alpha1/sales) ------------------------

func TestGetSales_v1QueryParams(t *testing.T) {
	var got url.Values
	client := v1Mock(t, func(p url.Values) ([]byte, error) { got = p; return v1Doc(), nil })
	// 2026-04-05: Santiago leaves summer time (UTC-3 -> UTC-4) that night.
	mustSales(t, client, map[string]any{"t1": "2026-04-04", "t2": "2026-04-05"})
	want := map[string]string{
		"filter[createdAt]": "and(gte.2026-04-04T03:00:00Z,lte.2026-04-06T03:59:59Z)",
		"page[size]":        "500",
		"page[number]":      "1",
		"sort":              "id",
		"fields[product]":   "name",
	}
	for k, v := range want {
		if got.Get(k) != v {
			t.Errorf("%s = %q, want %q", k, got.Get(k), v)
		}
	}
	if !strings.Contains(got.Get("include"), "items.subitems.product") {
		t.Errorf("include = %q", got.Get("include"))
	}
}

func TestGetSales_v1Pagination(t *testing.T) {
	var sales []tSale
	for i := 0; i < v1PageSize+3; i++ {
		sales = append(sales, tSale{id: 1000 + i, created: "2026-05-01T15:00:00Z"})
	}
	var mu sync.Mutex
	var pages []string
	serve := v1Pages(sales...)
	client := v1Mock(t, func(p url.Values) ([]byte, error) {
		mu.Lock()
		pages = append(pages, p.Get("page[number]"))
		mu.Unlock()
		return serve(p)
	})
	got := mustSales(t, client, map[string]any{"t1": "2026-05-01", "t2": "2026-05-01", "limit": 1.0})
	if got["total"] != float64(v1PageSize+3) || len(got["sales"].([]any)) != 1 {
		t.Errorf("total = %v, sales = %d, want %d and 1", got["total"], len(got["sales"].([]any)), v1PageSize+3)
	}
	if strings.Join(pages, ",") != "1,2,3" {
		t.Errorf("pages = %v, want 1,2,3 (stop on the empty page)", pages)
	}
}

func TestGetSales_v1PageGuardIsAnError(t *testing.T) {
	old := maxV1Pages
	maxV1Pages = 2
	defer func() { maxV1Pages = old }()
	var sales []tSale
	for i := 0; i < 3*v1PageSize; i++ {
		sales = append(sales, tSale{id: i + 1, created: "2026-05-01T15:00:00Z"})
	}
	_, err := runSales(t, v1Mock(t, v1Pages(sales...)), map[string]any{"t1": "2026-05-01", "t2": "2026-05-01", "group_by": "day"})
	if err == nil || !strings.Contains(err.Error(), "truncated") {
		t.Errorf("err = %v, want a truncation error", err)
	}
}

func TestGetSales_leanShape(t *testing.T) {
	client := newFixtureClient(t, nil)
	out := callTool(t, salesDefs(client), "get_sales", map[string]any{"t1": "2026-11-26", "t2": "2026-11-26"})
	want := `{"sales":[{"closedAt":"2026-11-27T00:17:04-03:00","id":161630,` +
		`"lines":[{"count":1,"price":16900,"product":"LA PASSION XXL","sub":[{"count":1,"product":"MOUTARDE DE DIJON"},{"count":1,"price":500,"product":"EXTRA CHEDDAR"}]}],` +
		`"origin":"uber_eats","payments":[{"amount":17400,"type":"Online ubereats"}],"total":17400,"type":"Delivery"}],"total":1}`
	if out != want {
		t.Errorf("lean output\n got %s\nwant %s", out, want)
	}
}

func TestGetSales_leanDropsCanceledAndKeepsUnknownIDs(t *testing.T) {
	s := tSale{id: 7, created: "2026-05-01T17:00:00Z", state: "OPEN", saleType: "PICKUP",
		lines:    []tLine{ln(31, "TACOS M", 2, 5000), ln(999, "", 1, 100), {pid: 19, name: "TACOS XL", qty: 1, price: 8000, canceled: true}},
		payments: []tPay{{1, "Efectivo", 10100, false}, {4, "Tarjeta", 50, true}, {8, "", 1, false}}}
	got := mustSales(t, v1Mock(t, v1Pages(s)), map[string]any{"t1": "2026-05-01", "t2": "2026-05-01"})
	ls := got["sales"].([]any)[0].(map[string]any)
	if ls["state"] != "OPEN" || ls["type"] != "PICKUP" || ls["total"] != 10100.0 {
		t.Errorf("sale = %v", ls)
	}
	lines := ls["lines"].([]any)
	if len(lines) != 2 || lines[1].(map[string]any)["productId"] != 999.0 {
		t.Errorf("lines = %v, want 2 lines, unknown product kept as productId", lines)
	}
	pays := ls["payments"].([]any)
	if len(pays) != 2 || pays[1].(map[string]any)["paymentMethodId"] != 8.0 {
		t.Errorf("payments = %v, want canceled dropped and unknown method kept as id", pays)
	}
}

func TestGetSales_productFilterAndLimit(t *testing.T) {
	client := v1Mock(t, v1Pages(
		tSale{id: 1, created: "2026-05-01T16:00:00Z", lines: []tLine{ln(404, "COCA COLA", 1, 1500)}},
		tSale{id: 2, created: "2026-05-01T16:30:00Z", lines: []tLine{ln(31, "TACOS M", 1, 7000), ln(404, "COCA COLA", 2, 1500)}},
		tSale{id: 3, created: "2026-05-01T17:00:00Z", lines: []tLine{ln(527, "MENU", 1, 9990, ln(31, "TACOS M", 1, 0))}},
		tSale{id: 4, created: "2026-05-01T18:00:00Z", lines: []tLine{ln(19, "TACOS XL", 1, 9000)}},
	))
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

func TestGetSales_invalidParams(t *testing.T) {
	client := v1Mock(t, func(url.Values) ([]byte, error) { return v1Doc(), nil })
	for _, p := range []map[string]any{
		{"t1": "not-a-date", "t2": "2026-05-08"},
		{"t1": "2026-05-08", "t2": "2026-05-01"},
		{"t1": "2026-05-01", "t2": "2026-05-08", "group_by": "year"},
		{"t1": "2026-05-01", "t2": "2026-05-08", "limit": "-1"},
		{"t1": "2026-05-01", "t2": "2026-05-08", "limit": "ten"},
		{"t1": "2026-05-01", "t2": "2026-05-08", "limit": 2.5},
		{"t1": "2026-05-27", "t2": "2026-05-27", "full": "true", "group_by": "day"},
	} {
		if _, err := runSales(t, client, p); err == nil {
			t.Errorf("params %v: expected an error", p)
		}
	}
}

func TestGetSales_rangeCaps(t *testing.T) {
	client := salesMock(t,
		func(url.Values) ([]byte, error) { return v1Doc(), nil },
		func(url.Values) ([]byte, error) { return []byte(`{}`), nil })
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

// aggregationClient spans two months and two weeks, with a subitem, an open
// sale and a canceled line.
func aggregationClient(t *testing.T) *mockClient {
	return v1Mock(t, v1Pages(
		tSale{id: 1, created: "2026-05-29T21:00:00-04:00", lines: []tLine{ln(31, "TACOS M", 2, 7000), ln(404, "COCA COLA", 1, 1500)}},
		tSale{id: 2, created: "2026-05-29T22:00:00-04:00", lines: []tLine{ln(527, "MENU TACOS M", 1, 9990, ln(31, "TACOS M", 1, 0))}},
		// 23:30 Santiago on Monday 2026-06-01 is 03:30Z on 2026-06-02.
		tSale{id: 3, created: "2026-06-02T03:30:00Z", lines: []tLine{ln(19, "TACOS XL", 1, 9000), ln(31, "TACOS M", 1, 7000),
			{pid: 31, name: "TACOS M", qty: 5, price: 7000, canceled: true}}},
		tSale{id: 4, created: "2026-06-01T15:00:00Z", state: "OPEN", lines: []tLine{ln(31, "TACOS M", 9, 7000)}},
	))
}

func TestGetSales_groupBy(t *testing.T) {
	type row = map[string]any
	cases := []struct {
		groupBy, product string
		tickets          float64
		rows             []row
	}{
		{"product", "", 3, []row{
			{"product": "TACOS M", "quantity": 3.0, "subQuantity": 1.0, "grossAmount": 21000.0, "tickets": 3.0},
			{"product": "MENU TACOS M", "quantity": 1.0, "grossAmount": 9990.0, "tickets": 1.0},
			{"product": "TACOS XL", "quantity": 1.0, "grossAmount": 9000.0, "tickets": 1.0},
			{"product": "COCA COLA", "quantity": 1.0, "grossAmount": 1500.0, "tickets": 1.0},
		}},
		{"day", "", 3, []row{
			{"day": "2026-05-29", "quantity": 4.0, "subQuantity": 1.0, "grossAmount": 25490.0, "tickets": 2.0},
			{"day": "2026-06-01", "quantity": 2.0, "grossAmount": 16000.0, "tickets": 1.0},
		}},
		{"week", "", 3, []row{
			{"week": "2026-05-25", "quantity": 4.0, "subQuantity": 1.0, "grossAmount": 25490.0, "tickets": 2.0},
			{"week": "2026-06-01", "quantity": 2.0, "grossAmount": 16000.0, "tickets": 1.0},
		}},
		{"month", "tacos", 3, []row{
			{"month": "2026-05", "quantity": 3.0, "subQuantity": 1.0, "grossAmount": 23990.0, "tickets": 2.0},
			{"month": "2026-06", "quantity": 2.0, "grossAmount": 16000.0, "tickets": 1.0},
		}},
		{"product,month", "tacos ", 3, []row{
			{"product": "MENU TACOS M", "month": "2026-05", "quantity": 1.0, "grossAmount": 9990.0, "tickets": 1.0},
			{"product": "TACOS M", "month": "2026-05", "quantity": 2.0, "subQuantity": 1.0, "grossAmount": 14000.0, "tickets": 2.0},
			{"product": "TACOS M", "month": "2026-06", "quantity": 1.0, "grossAmount": 7000.0, "tickets": 1.0},
			{"product": "TACOS XL", "month": "2026-06", "quantity": 1.0, "grossAmount": 9000.0, "tickets": 1.0},
		}},
		{"product,day", "coca", 1, []row{
			{"product": "COCA COLA", "day": "2026-05-29", "quantity": 1.0, "grossAmount": 1500.0, "tickets": 1.0},
		}},
		{"product,week", "xl", 1, []row{
			{"product": "TACOS XL", "week": "2026-06-01", "quantity": 1.0, "grossAmount": 9000.0, "tickets": 1.0},
		}},
	}
	for _, tc := range cases {
		t.Run(tc.groupBy+"/"+tc.product, func(t *testing.T) {
			got := mustSales(t, aggregationClient(t), map[string]any{
				"t1": "2026-05-29", "t2": "2026-06-01", "group_by": tc.groupBy, "product": tc.product,
			})
			if got["tickets"] != tc.tickets || got["skipped"] != 1.0 {
				t.Errorf("tickets = %v, skipped = %v, want %v and 1 (the open sale)", got["tickets"], got["skipped"], tc.tickets)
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

// A line's price excludes its subitems (checked live), so a priced subitem
// adds to the amount in every grouping, and the totals match the ticket.
func TestGetSales_amountIncludesPricedSubitems(t *testing.T) {
	client := newFixtureClient(t, nil)
	for _, g := range []string{"day", "product"} {
		out := callTool(t, salesDefs(client), "get_sales", map[string]any{"t1": "2026-11-26", "t2": "2026-11-26", "group_by": g})
		var got struct{ Rows []map[string]any }
		json.Unmarshal([]byte(out), &got)
		var sum float64
		for _, r := range got.Rows {
			sum += r["grossAmount"].(float64)
		}
		if sum != 17400 {
			t.Errorf("group_by=%s: amounts sum to %v, want the ticket total 17400", g, sum)
		}
	}
}

func TestGetSales_reportsUnresolvedReferences(t *testing.T) {
	doc := string(v1Doc(tSale{id: 1, created: "2026-05-01T16:00:00Z", lines: []tLine{ln(31, "TACOS M", 1, 7000)}}))
	// Drop the included Item: the sale keeps a reference FUDO did not include.
	var d map[string]any
	json.Unmarshal([]byte(doc), &d)
	var kept []any
	for _, r := range d["included"].([]any) {
		if r.(map[string]any)["type"] != "Item" {
			kept = append(kept, r)
		}
	}
	d["included"] = kept
	b, _ := json.Marshal(d)
	client := v1Mock(t, func(url.Values) ([]byte, error) { return b, nil })
	got := mustSales(t, client, map[string]any{"t1": "2026-05-01", "t2": "2026-05-01", "group_by": "day"})
	if got["unresolved"] != 1.0 || got["tickets"] != 0.0 {
		t.Errorf("unresolved = %v, tickets = %v, want 1 and 0", got["unresolved"], got["tickets"])
	}
	lean := mustSales(t, client, map[string]any{"t1": "2026-05-01", "t2": "2026-05-01"})
	if s := lean["sales"].([]any)[0].(map[string]any); s["unresolved"] != 1.0 {
		t.Errorf("lean sale = %v, want unresolved 1", s)
	}
}

func TestGetSales_unresolvedProductAndSubitemName(t *testing.T) {
	doc := v1Doc(tSale{id: 1, created: "2026-05-01T16:00:00Z", lines: []tLine{ln(31, "", 1, 7000)}})
	var d map[string]any
	json.Unmarshal(doc, &d)
	// A subitem without a product but with a free-text name.
	for _, r := range d["included"].([]any) {
		res := r.(map[string]any)
		if res["type"] == "Item" {
			res["relationships"].(map[string]any)["subitems"] = map[string]any{"data": []any{map[string]any{"type": "Subitem", "id": "s1"}}}
		}
	}
	d["included"] = append(d["included"].([]any), map[string]any{"type": "Subitem", "id": "s1",
		"attributes":    map[string]any{"quantity": 1.0, "price": 0.0, "name": "SIN CEBOLLA"},
		"relationships": map[string]any{"product": map[string]any{"data": nil}}})
	b, _ := json.Marshal(d)
	client := v1Mock(t, func(url.Values) ([]byte, error) { return b, nil })
	got := mustSales(t, client, map[string]any{"t1": "2026-05-01", "t2": "2026-05-01", "group_by": "product"})
	if got["unresolved"] != 1.0 {
		t.Errorf("unresolved = %v, want 1 (product 31 not included)", got["unresolved"])
	}
	var names []string
	for _, r := range got["rows"].([]any) {
		names = append(names, fmt.Sprint(r.(map[string]any)["product"]))
	}
	if !strings.Contains(strings.Join(names, ","), "SIN CEBOLLA") {
		t.Errorf("rows = %v, want the free-text subitem name", got["rows"])
	}
}

func TestGetSales_openSaleMissingRefsDoNotFlagTotals(t *testing.T) {
	client := v1Mock(t, v1Pages(tSale{id: 1, created: "2026-05-01T16:00:00Z", state: "OPEN", lines: []tLine{ln(31, "", 1, 7000)}}))
	got := mustSales(t, client, map[string]any{"t1": "2026-05-01", "t2": "2026-05-01", "group_by": "day"})
	if got["unresolved"] != nil || got["skipped"] != 1.0 {
		t.Errorf("unresolved = %v, skipped = %v, want none and 1", got["unresolved"], got["skipped"])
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

func TestGetSales_groupByUsesCreationDay(t *testing.T) {
	// Created 2026-11-26 23:59 Santiago, closed after midnight.
	s := tSale{id: 1, created: "2026-11-27T02:59:00Z", lines: []tLine{ln(31, "TACOS M", 1, 7000)}}
	doc := strings.Replace(string(v1Doc(s)), `"closedAt":"2026-11-27T02:59:00Z"`, `"closedAt":"2026-11-27T03:20:00Z"`, 1)
	client := v1Mock(t, func(url.Values) ([]byte, error) { return []byte(doc), nil })
	got := mustSales(t, client, map[string]any{"t1": "2026-11-26", "t2": "2026-11-26", "group_by": "day"})
	rows := got["rows"].([]any)
	if len(rows) != 1 || rows[0].(map[string]any)["day"] != "2026-11-26" {
		t.Errorf("rows = %v, want one row for 2026-11-26", rows)
	}
}

func TestGetSales_canceledOnlySaleIsNoTicket(t *testing.T) {
	client := v1Mock(t, v1Pages(tSale{id: 1, created: "2026-05-01T16:00:00Z",
		lines: []tLine{{pid: 31, name: "TACOS M", qty: 1, price: 7000, canceled: true}}}))
	got := mustSales(t, client, map[string]any{"t1": "2026-05-01", "t2": "2026-05-01", "group_by": "day"})
	if got["tickets"] != 0.0 {
		t.Errorf("tickets = %v, want 0", got["tickets"])
	}
}

// TestGetSales_tacosSizes24Months is the W5 acceptance case: monthly units
// and amount per tacos size over 24 months in one call, well under the
// ~25k-token MCP output cap, in few requests.
func TestGetSales_tacosSizes24Months(t *testing.T) {
	sizes := []string{"TACOS S", "TACOS M", "TACOS L", "TACOS XL", "TACOS XXL"}
	start := time.Date(2024, 12, 1, 15, 0, 0, 0, time.UTC)
	var sales []tSale
	for d := 0; d < 730; d++ {
		at := start.AddDate(0, 0, d).Format(time.RFC3339)
		for i := 0; i < 20; i++ {
			sales = append(sales, tSale{id: len(sales) + 1, created: at,
				lines: []tLine{ln(101+i%5, sizes[i%5], 1, 5000), ln(404, "COCA COLA", 1, 1500)}})
		}
	}
	var calls atomic.Int32
	serve := v1Pages(sales...)
	client := v1Mock(t, func(p url.Values) ([]byte, error) { calls.Add(1); return serve(p) })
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
	if want := int32(730*20/v1PageSize + 2); calls.Load() != want {
		t.Errorf("requests = %d, want %d", calls.Load(), want)
	}
	// ~4 bytes per token: 25k tokens is ~100 KB.
	if len(out) > 20000 {
		t.Errorf("output = %d bytes, want well under the token cap", len(out))
	}
	t.Logf("24-month tacos aggregation: %d bytes, %d rows, %d requests", len(out), len(got.Rows), calls.Load())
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

// ---- full=true raw tickets (legacy /sales) -------------------------------

func fullParams(t1, t2 string) map[string]any {
	return map[string]any{"t1": t1, "t2": t2, "full": true}
}

func TestGetSalesFull_fetchesEachSantiagoDay(t *testing.T) {
	var mu sync.Mutex
	var ranges []string
	client := legacyMock(t, func(p url.Values) ([]byte, error) {
		mu.Lock()
		ranges = append(ranges, p.Get("t1")+" "+p.Get("t2")+" "+p.Get("page")+" "+p.Get("dc"))
		mu.Unlock()
		return []byte(`{}`), nil
	})
	mustSales(t, client, fullParams("2026-04-04", "2026-04-05"))
	sort.Strings(ranges)
	want := []string{
		"2026-04-04T03:00:00.000Z 2026-04-05T04:00:00.000Z 1 0",
		"2026-04-05T04:00:00.000Z 2026-04-06T04:00:00.000Z 1 0",
	}
	if !reflect.DeepEqual(ranges, want) {
		t.Errorf("ranges = %q, want %q", ranges, want)
	}
}

func TestGetSalesFull_followsPagination(t *testing.T) {
	var mu sync.Mutex
	var pages []string
	client := legacyMock(t, func(p url.Values) ([]byte, error) {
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
	got := mustSales(t, client, fullParams("2026-05-01", "2026-05-01"))
	if len(got) != 2*salesPageSize+5 {
		t.Errorf("got %d sales, want %d", len(got), 2*salesPageSize+5)
	}
	if strings.Join(pages, ",") != "1,2,3" {
		t.Errorf("pages requested = %v, want 1,2,3", pages)
	}
}

func TestGetSalesFull_stopsWhenPageRepeats(t *testing.T) {
	var calls atomic.Int32
	client := legacyMock(t, func(url.Values) ([]byte, error) {
		calls.Add(1)
		return salesPage(1000, salesPageSize), nil
	})
	mustSales(t, client, fullParams("2026-05-01", "2026-05-01"))
	if calls.Load() != 2 {
		t.Errorf("calls = %d, want 2 (stop when a page brings no new sale)", calls.Load())
	}
}

func TestGetSalesFull_deduplicatesDaysAndLimits(t *testing.T) {
	client := legacyMock(t, func(url.Values) ([]byte, error) { return salesPage(1000, 3), nil })
	got := mustSales(t, client, map[string]any{"t1": "2026-05-01", "t2": "2026-05-07", "full": true, "limit": 2.0})
	if len(got) != 2 || got["1000"] == nil || got["1001"] == nil {
		t.Errorf("got %v, want the 2 oldest of 3 distinct sales", got)
	}
}

func TestGetSalesFull_boundedConcurrency(t *testing.T) {
	var inFlight, peak atomic.Int32
	client := legacyMock(t, func(url.Values) ([]byte, error) {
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
	mustSales(t, client, fullParams("2026-05-01", "2026-05-14"))
	if p := peak.Load(); p < 2 || int(p) > salesConcurrency {
		t.Errorf("peak concurrent requests = %d, want 2..%d", p, salesConcurrency)
	}
}

func TestGetSalesFull_errorStopsFetch(t *testing.T) {
	var calls atomic.Int32
	client := legacyMock(t, func(p url.Values) ([]byte, error) {
		calls.Add(1)
		if strings.HasPrefix(p.Get("t1"), "2026-05-02") {
			return nil, errors.New("boom")
		}
		time.Sleep(5 * time.Millisecond)
		return []byte(`{}`), nil
	})
	_, err := runSales(t, client, fullParams("2026-05-01", "2026-05-31"))
	if err == nil || !strings.Contains(err.Error(), "boom") {
		t.Fatalf("err = %v, want boom", err)
	}
	if calls.Load() > 20 {
		t.Errorf("calls = %d, want the fetch to stop soon after the error", calls.Load())
	}
}

func TestGetSalesFull_emptyPageAsArray(t *testing.T) {
	client := legacyMock(t, func(url.Values) ([]byte, error) { return []byte(`[]`), nil })
	if got := mustSales(t, client, fullParams("2026-05-01", "2026-05-03")); len(got) != 0 {
		t.Errorf("got %v, want no sale", got)
	}
}

func TestGetSalesFull_pageGuardIsAnError(t *testing.T) {
	var page atomic.Int32
	client := legacyMock(t, func(url.Values) ([]byte, error) {
		return salesPage(int(page.Add(1))*1000, salesPageSize), nil
	})
	_, err := runSales(t, client, fullParams("2026-05-01", "2026-05-01"))
	if err == nil || !strings.Contains(err.Error(), "truncated") {
		t.Errorf("err = %v, want a truncation error", err)
	}
}

func TestGetSalesFull_rawTickets(t *testing.T) {
	client := legacyMock(t, func(url.Values) ([]byte, error) { return fixture(t, "sales"), nil })
	out, err := runSales(t, client, fullParams("2026-05-27", "2026-05-27"))
	if err != nil {
		t.Fatal(err)
	}
	var got, want any
	json.Unmarshal([]byte(out), &got)
	json.Unmarshal(fixture(t, "sales"), &want)
	if !reflect.DeepEqual(got, want) {
		t.Errorf("full output differs from the raw FUDO sales")
	}
}

// ---- get_sales_summary ---------------------------------------------------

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
	def := findDef(salesDefs(mock), "get_sales_summary")
	if def == nil {
		t.Fatal("get_sales_summary not found")
	}
	if _, err := def.Handler(context.Background(), map[string]any{"t1": "2026-05-01", "t2": "2026-05-08"}); err != nil {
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
