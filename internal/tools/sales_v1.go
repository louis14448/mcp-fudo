package tools

import (
	"context"
	"encoding/json"
	"fmt"
	"net/url"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/louisbiancherin/mcp-fudo/internal/fudo"
)

// v1PageSize is the largest page the public API /v1alpha1/sales serves.
const v1PageSize = 500

// maxV1Pages guards against an endless loop (200,000 sales). A variable so
// tests can lower it.
var maxV1Pages = 400

// v1SaleFilterLayout is the timestamp format of /v1alpha1 filters.
const v1SaleFilterLayout = "2006-01-02T15:04:05Z"

// closedState is the saleState of a closed sale. Totals count only these.
const closedState = "CLOSED"

// saleTypeLabels names the /v1alpha1 saleType values like the legacy ids.
var saleTypeLabels = map[string]string{"EAT-IN": "Local", "DELIVERY": "Delivery", "TAKEAWAY": "Take away"}

// v1Sale is one /v1alpha1 sale with its relationships resolved.
type v1Sale struct {
	id        string
	createdAt time.Time // zero when absent
	closedAt  time.Time
	total     float64
	saleType  string
	state     string
	origin    string // delivery platform (uber_eats, rappi...), "" when none
	discount  float64
	payments  []v1Payment
	items     []v1Line // canceled items dropped
	rawItems  int      // item references before dropping canceled ones
	missing   int      // references FUDO did not include
}

type v1Payment struct {
	method string // name, or "" when unresolved
	id     string // paymentMethod id
	amount float64
}

// v1Line is a sale item, or a subitem (modifier or combo part) of one.
type v1Line struct {
	product   string // name, or "" when unresolved
	productID string
	quantity  float64
	price     float64
	subitems  []v1Line
}

// fetchV1Sales reads /v1alpha1/sales created from t1 to t2 (inclusive
// Santiago days), 500 per page, and calls visit once per distinct sale.
func fetchV1Sales(ctx context.Context, client fudo.FudoClient, t1, t2 string, visit func(*v1Sale)) error {
	from, to, err := dayRange(t1, t2)
	if err != nil {
		return err
	}
	filter := fmt.Sprintf("and(gte.%s,lte.%s)", from.UTC().Format(v1SaleFilterLayout), to.Add(-time.Second).UTC().Format(v1SaleFilterLayout))
	seen := map[string]bool{}
	for page := 1; page <= maxV1Pages; page++ {
		data, err := client.Get(ctx, "/v1alpha1/sales", url.Values{
			"filter[createdAt]": {filter},
			"include":           {"items.product,items.subitems.product,payments.paymentMethod,discounts,orders"},
			"fields[sale]":      {"createdAt,closedAt,total,saleType,saleState,items,payments,discounts,orders"},
			"fields[product]":   {"name"},
			"fields[order]":     {"origin"},
			"sort":              {"id"},
			"page[size]":        {strconv.Itoa(v1PageSize)},
			"page[number]":      {strconv.Itoa(page)},
		})
		if err != nil {
			return err
		}
		var doc jsonAPIDoc
		if err := json.Unmarshal(data, &doc); err != nil {
			return fmt.Errorf("parse /v1alpha1/sales page %d: %w", page, err)
		}
		included := make(map[string]jsonAPIResource, len(doc.Included))
		for _, inc := range doc.Included {
			included[inc.Type+":"+inc.ID] = inc
		}
		fresh := 0
		for _, res := range doc.Data {
			if seen[res.ID] {
				continue
			}
			seen[res.ID] = true
			fresh++
			visit(decodeV1Sale(res, included))
		}
		// Stop on an empty page, not on a short one: if FUDO ever served
		// fewer than page[size] items per page, a short page would end the
		// read early and silently understate the totals.
		if len(doc.Data) == 0 || fresh == 0 {
			return nil
		}
	}
	return fmt.Errorf("/v1alpha1/sales: still full after %d pages, stopped so the result is not silently truncated", maxV1Pages)
}

func decodeV1Sale(res jsonAPIResource, inc map[string]jsonAPIResource) *v1Sale {
	a := res.Attributes
	s := &v1Sale{
		id:        res.ID,
		createdAt: attrTime(a, "createdAt"),
		closedAt:  attrTime(a, "closedAt"),
		total:     attrNum(a, "total"),
		saleType:  attrStr(a, "saleType"),
		state:     attrStr(a, "saleState"),
	}
	rel := func(r jsonAPIResource, name string) []jsonAPIResource {
		found, refs := related(r, name, inc)
		s.missing += refs - len(found)
		return found
	}
	for _, o := range rel(res, "orders") {
		if origin := attrStr(o.Attributes, "origin"); origin != "" {
			s.origin = origin
		}
	}
	for _, d := range rel(res, "discounts") {
		if d.Attributes["canceled"] == nil {
			s.discount += attrNum(d.Attributes, "amount")
		}
	}
	for _, p := range rel(res, "payments") {
		if p.Attributes["canceled"] != nil {
			continue
		}
		pay := v1Payment{amount: attrNum(p.Attributes, "amount")}
		if ref := relRef(p, "paymentMethod"); ref != "" {
			pay.id = strings.TrimPrefix(ref, "PaymentMethod:")
			pay.method = attrStr(inc[ref].Attributes, "name")
		}
		s.payments = append(s.payments, pay)
	}
	_, s.rawItems = related(res, "items", inc)
	for _, it := range rel(res, "items") {
		if it.Attributes["canceled"] != nil {
			continue
		}
		line := decodeV1Line(it, inc, &s.missing)
		for _, sub := range rel(it, "subitems") {
			if sub.Attributes["canceled"] == nil {
				line.subitems = append(line.subitems, decodeV1Line(sub, inc, &s.missing))
			}
		}
		s.items = append(s.items, line)
	}
	return s
}

// decodeV1Line reads an item or subitem. missing counts a product reference
// FUDO did not include. A subitem without a product keeps its free-text name.
func decodeV1Line(res jsonAPIResource, inc map[string]jsonAPIResource, missing *int) v1Line {
	l := v1Line{quantity: attrNum(res.Attributes, "quantity"), price: attrNum(res.Attributes, "price")}
	if ref := relRef(res, "product"); ref != "" {
		l.productID = strings.TrimPrefix(ref, "Product:")
		if p, ok := inc[ref]; ok {
			l.product = attrStr(p.Attributes, "name")
		} else {
			*missing++
		}
	} else {
		l.product = attrStr(res.Attributes, "name")
	}
	return l
}

// relRef returns the "Type:id" key of a to-one relationship, or "".
func relRef(res jsonAPIResource, name string) string {
	if m, ok := res.Relationships[name].Data.(map[string]any); ok {
		return jsonAPIKey(m)
	}
	return ""
}

// related returns the included resources of a to-many relationship, in
// order, and how many references it holds; references FUDO did not include
// are skipped, so len(found) < refs reveals them.
func related(res jsonAPIResource, name string, inc map[string]jsonAPIResource) (found []jsonAPIResource, refs int) {
	list, _ := res.Relationships[name].Data.([]any)
	out := make([]jsonAPIResource, 0, len(list))
	for _, r := range list {
		if m, ok := r.(map[string]any); ok {
			if got, ok := inc[jsonAPIKey(m)]; ok {
				out = append(out, got)
			}
		}
	}
	return out, len(list)
}

func attrStr(a map[string]any, key string) string {
	s, _ := a[key].(string)
	return s
}

// attrNum reads a number FUDO may send as a JSON number or a string.
func attrNum(a map[string]any, key string) float64 {
	switch v := a[key].(type) {
	case float64:
		return v
	case string:
		f, _ := strconv.ParseFloat(v, 64)
		return f
	}
	return 0
}

func attrTime(a map[string]any, key string) time.Time {
	t, err := time.Parse(time.RFC3339, attrStr(a, key))
	if err != nil {
		return time.Time{}
	}
	return t.In(santiagoLocation())
}

// matches reports whether the line's product name contains filter (lower
// case). An empty filter matches every line.
func (l v1Line) matches(filter string) bool {
	return filter == "" || strings.Contains(strings.ToLower(l.product), filter)
}

// leanSales returns {"total": N, "sales": [...]}, each sale in the compact
// shape of leanV1Sale, oldest first. With a product filter only matching
// lines are kept and sales without one are dropped. total counts sales
// before the limit.
func leanSales(ctx context.Context, client fudo.FudoClient, q salesQuery) (string, error) {
	var all []*v1Sale
	if err := fetchV1Sales(ctx, client, q.t1, q.t2, func(s *v1Sale) { all = append(all, s) }); err != nil {
		return "", err
	}
	sort.SliceStable(all, func(i, j int) bool {
		if !all[i].createdAt.Equal(all[j].createdAt) {
			return all[i].createdAt.Before(all[j].createdAt)
		}
		return lessID(all[i].id, all[j].id)
	})
	out := make([]map[string]any, 0, len(all))
	for _, s := range all {
		if lean := leanV1Sale(s, q.product); lean != nil {
			out = append(out, lean)
		}
	}
	total := len(out)
	if q.limit > 0 && len(out) > q.limit {
		out = out[:q.limit]
	}
	return compactJSON(map[string]any{"total": total, "sales": out})
}

// leanV1Sale maps a sale to {id, closedAt, type, state, total, discount,
// payments [{type, amount}], lines [{product, count, price, sub}]} in
// Santiago time. Canceled lines and payments are dropped. state appears only
// when the sale is not closed. It returns nil when filter is set and no line
// or subitem matches.
func leanV1Sale(s *v1Sale, filter string) map[string]any {
	out := map[string]any{"id": jsonID(s.id), "total": round4(s.total)}
	if !s.closedAt.IsZero() {
		out["closedAt"] = s.closedAt.Format(time.RFC3339)
	} else if !s.createdAt.IsZero() {
		out["createdAt"] = s.createdAt.Format(time.RFC3339)
	}
	if n := saleTypeLabels[s.saleType]; n != "" {
		out["type"] = n
	} else if s.saleType != "" {
		out["type"] = s.saleType
	}
	if s.state != "" && s.state != closedState {
		out["state"] = s.state
	}
	if s.origin != "" {
		out["origin"] = s.origin
	}
	if s.missing > 0 {
		out["unresolved"] = s.missing // references FUDO did not include
	}
	if s.discount != 0 {
		out["discount"] = round4(s.discount)
	}
	if len(s.payments) > 0 {
		pays := make([]map[string]any, len(s.payments))
		for i, p := range s.payments {
			lp := map[string]any{"amount": round4(p.amount)}
			if p.method != "" {
				lp["type"] = p.method
			} else if p.id != "" {
				lp["paymentMethodId"] = jsonID(p.id)
			}
			pays[i] = lp
		}
		out["payments"] = pays
	}
	var lines []map[string]any
	for _, it := range s.items {
		match := it.matches(filter)
		line := leanLine(it)
		var subs []map[string]any
		for _, sub := range it.subitems {
			ls := leanLine(sub)
			if sub.price == 0 {
				delete(ls, "price")
			}
			subs = append(subs, ls)
			match = match || sub.matches(filter)
		}
		if len(subs) > 0 {
			line["sub"] = subs
		}
		if match {
			lines = append(lines, line)
		}
	}
	if filter != "" && len(lines) == 0 {
		return nil
	}
	if len(lines) > 0 {
		out["lines"] = lines
	}
	return out
}

func leanLine(l v1Line) map[string]any {
	out := map[string]any{"count": round4(l.quantity), "price": round4(l.price)}
	if l.product != "" {
		out["product"] = l.product
	} else if l.productID != "" {
		out["productId"] = jsonID(l.productID)
	}
	return out
}

// jsonID turns a JSON:API string id into a number when it is one, so ids
// look like the other tools' output.
func jsonID(id string) any {
	if n, err := strconv.ParseInt(id, 10, 64); err == nil {
		return n
	}
	return id
}

// periodKey labels t (Santiago time) by day (2026-05-27), ISO week (date of
// its Monday, 2026-05-25) or month (2026-05).
func periodKey(t time.Time, unit string) string {
	switch unit {
	case "day":
		return t.Format("2006-01-02")
	case "week":
		offset := (int(t.Weekday()) + 6) % 7 // days since Monday
		return t.AddDate(0, 0, -offset).Format("2006-01-02")
	case "month":
		return t.Format("2006-01")
	}
	return ""
}

type aggRow struct {
	product   string
	productID string
	period    string
	quantity  float64
	sub       float64
	amount    float64
	tickets   int
	lastSale  string
}

// aggregateSales totals the lines of closed sales by product and/or period
// instead of listing tickets. quantity counts a product sold as a line,
// subQuantity as a subitem of another line (modifier or combo part);
// grossAmount is quantity x price of both (a line's price excludes its
// subitems, checked live), before ticket discounts: not net revenue. tickets counts
// distinct sales per row. Periods use the creation time, the field the API
// filters on.
func aggregateSales(ctx context.Context, client fudo.FudoClient, q salesQuery) (string, error) {
	rows := map[string]*aggRow{}
	tickets, skipped, missing := 0, 0, 0
	add := func(saleID, period string, l v1Line, isSub bool) bool {
		if !l.matches(q.product) {
			return false
		}
		key := period
		if q.byProd {
			key = l.productID + "|" + l.product + "|" + period
		}
		r, ok := rows[key]
		if !ok {
			r = &aggRow{period: period}
			if q.byProd {
				r.productID, r.product = l.productID, l.product
			}
			rows[key] = r
		}
		if isSub {
			r.sub += l.quantity
		} else {
			r.quantity += l.quantity
		}
		r.amount += l.quantity * l.price
		if r.lastSale != saleID {
			r.lastSale = saleID
			r.tickets++
		}
		return true
	}

	err := fetchV1Sales(ctx, client, q.t1, q.t2, func(s *v1Sale) {
		if s.state != closedState {
			skipped++
			return
		}
		missing += s.missing
		period := ""
		if q.byPeriod != "" {
			if s.createdAt.IsZero() {
				skipped++
				return
			}
			period = periodKey(s.createdAt, q.byPeriod)
		}
		counted := false
		for _, it := range s.items {
			if add(s.id, period, it, false) {
				counted = true
			}
			for _, sub := range it.subitems {
				if add(s.id, period, sub, true) {
					counted = true
				}
			}
		}
		if s.rawItems == 0 && q.product == "" && !q.byProd {
			add(s.id, period, v1Line{}, false) // a closed ticket without lines still counts
			counted = true
		}
		if counted {
			tickets++
		}
	})
	if err != nil {
		return "", err
	}

	list := make([]*aggRow, 0, len(rows))
	for _, r := range rows {
		list = append(list, r)
	}
	sort.Slice(list, func(i, j int) bool {
		a, b := list[i], list[j]
		if q.byProd && q.byPeriod == "" && a.amount != b.amount {
			return a.amount > b.amount
		}
		if na, nb := rowName(a), rowName(b); na != nb {
			return na < nb
		}
		return a.period < b.period
	})
	total := len(list)
	if q.limit > 0 && len(list) > q.limit {
		list = list[:q.limit]
	}
	out := make([]map[string]any, len(list))
	for i, r := range list {
		row := map[string]any{"quantity": round4(r.quantity), "grossAmount": round4(r.amount), "tickets": r.tickets}
		if q.byProd {
			if r.product != "" {
				row["product"] = r.product
			} else {
				row["productId"] = jsonID(r.productID)
			}
		}
		if r.period != "" {
			row[q.byPeriod] = r.period
		}
		if r.sub != 0 {
			row["subQuantity"] = round4(r.sub)
		}
		out[i] = row
	}
	result := map[string]any{
		"t1": q.t1, "t2": q.t2, "groupBy": strings.Join(q.groupBy, ","), "dated": "createdAt",
		"tickets": tickets, "rowsTotal": total, "rows": out,
	}
	if q.product != "" {
		result["product"] = q.product
	}
	if missing > 0 {
		result["unresolved"] = missing // references FUDO did not include: totals are short
	}
	if skipped > 0 {
		result["skipped"] = skipped // sales not closed, or without a creation time
	}
	return compactJSON(result)
}

// rowName sorts rows by product name, unresolved ids last.
func rowName(r *aggRow) string {
	if r.product != "" {
		return r.product
	}
	if r.productID == "" {
		return ""
	}
	return "~" + r.productID
}
