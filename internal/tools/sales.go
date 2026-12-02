package tools

import (
	"context"
	"encoding/json"
	"fmt"
	"net/url"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/louisbiancherin/mcp-fudo/internal/fudo"
)

// salesPageSize is the fixed number of sales FUDO returns per /sales page.
const salesPageSize = 30

// maxSalesPages guards against an endless loop if FUDO ignores the page
// parameter. It applies to one day, the unit fetched in parallel.
const maxSalesPages = 1000

// salesConcurrency is how many days of /sales are fetched at the same time.
// Kept low so a long range does not trip FUDO's rate limit; 429 responses
// are retried by the client.
var salesConcurrency = 3

// saleTypeNames maps saleTypeId to a name. FUDO has no endpoint for them.
var saleTypeNames = map[string]string{"1": "Local", "3": "Delivery", "4": "Take away"}

// closedSaleState is the saleStateId of a closed sale, the normal case.
const closedSaleState = "3"

// num decodes a JSON number that FUDO may also send as a string or null.
type num float64

func (n *num) UnmarshalJSON(b []byte) error {
	s := strings.Trim(string(b), `"`)
	if s == "" || s == "null" {
		*n = 0
		return nil
	}
	f, err := strconv.ParseFloat(s, 64)
	if err != nil {
		return fmt.Errorf("parse number %s: %w", b, err)
	}
	*n = num(f)
	return nil
}

// rawSale holds the /sales fields the lean and aggregated outputs use.
type rawSale struct {
	ID          any         `json:"id"`
	CreatedAt   string      `json:"createdAt"`
	ClosedAt    string      `json:"closedAt"`
	SaleTypeID  any         `json:"saleTypeId"`
	SaleStateID any         `json:"saleStateId"`
	Additions   []rawLine   `json:"additions"`
	Discounts   []rawAmount `json:"discounts"`
	Payments    []rawAmount `json:"payments"`
	Order       *struct {
		Origin string `json:"origin"`
	} `json:"order"`
}

// rawLine is a sale line (addition) or an item inside a combo line.
type rawLine struct {
	ProductID      any       `json:"productId"`
	Count          num       `json:"count"`
	Price          num       `json:"price"`
	Canceled       any       `json:"canceled"`
	ComboAdditions []rawLine `json:"comboAdditions"`
}

// rawAmount is a payment or a discount.
type rawAmount struct {
	PaymentTypeID any   `json:"paymentTypeId"`
	Amount        num   `json:"amount"`
	Canceled      any   `json:"canceled"`
	Applied       *bool `json:"applied"`
}

func (a rawAmount) counts() bool {
	return a.Canceled == nil && (a.Applied == nil || *a.Applied)
}

// saleTime is when the sale was created (the time /sales filters t1/t2 on),
// else when it closed, in Santiago time. ok is false when FUDO sent neither.
func (s *rawSale) saleTime() (time.Time, bool) {
	for _, v := range []string{s.CreatedAt, s.ClosedAt} {
		if t, err := time.Parse(time.RFC3339, v); err == nil {
			return t.In(santiagoLocation()), true
		}
	}
	return time.Time{}, false
}

// fetchedSale is one decoded sale with its raw JSON.
type fetchedSale struct {
	id   string
	raw  json.RawMessage
	sale rawSale
}

// Range caps for one get_sales call: each day costs at least one request.
const (
	maxListDays      = 31   // tickets (lean or full)
	maxAggregateDays = 1100 // group_by, about 3 years
)

// fetchSales fetches every /sales page of each Santiago day from t1 to t2
// (inclusive YYYY-MM-DD), salesConcurrency days at a time, and calls visit
// once per distinct sale. visit calls are serialized. The first error stops
// the remaining fetches. keepRaw keeps each sale's raw JSON (full mode only).
func fetchSales(ctx context.Context, client fudo.FudoClient, t1, t2 string, keepRaw bool, visit func(fetchedSale)) error {
	if _, _, err := dayRange(t1, t2); err != nil {
		return err
	}
	start, _ := parseDate(t1)
	end, _ := parseDate(t2)
	var days []time.Time
	for d := start; !d.After(end); d = d.AddDate(0, 0, 1) {
		days = append(days, d)
	}

	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	jobs := make(chan time.Time)
	var (
		mu       sync.Mutex
		seen     = map[string]bool{}
		firstErr error
		wg       sync.WaitGroup
	)
	fail := func(err error) {
		mu.Lock()
		if firstErr == nil {
			firstErr = err
		}
		mu.Unlock()
		cancel()
	}
	for w := 0; w < min(salesConcurrency, len(days)); w++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for d := range jobs {
				err := fetchSalesDay(ctx, client, d, keepRaw, func(sales []fetchedSale) {
					mu.Lock()
					defer mu.Unlock()
					for _, s := range sales {
						if !seen[s.id] {
							seen[s.id] = true
							visit(s)
						}
					}
				})
				if err != nil {
					fail(err)
				}
			}
		}()
	}
	for _, d := range days {
		select {
		case jobs <- d:
			continue
		case <-ctx.Done():
		}
		break
	}
	close(jobs)
	wg.Wait()
	if firstErr != nil {
		return firstErr
	}
	return ctx.Err()
}

// fetchSalesDay fetches the /sales pages of one Santiago day and hands each
// decoded page to emit.
func fetchSalesDay(ctx context.Context, client fudo.FudoClient, day time.Time, keepRaw bool, emit func([]fetchedSale)) error {
	from := santiagoDayStart(day).UTC().Format(fudoTimeLayout)
	to := santiagoDayStart(day.AddDate(0, 0, 1)).UTC().Format(fudoTimeLayout)
	inDay := map[string]bool{}
	for page := 1; page <= maxSalesPages; page++ {
		if err := ctx.Err(); err != nil {
			return err
		}
		data, err := client.Get(ctx, "/sales", url.Values{
			"dc": {"0"}, "t1": {from}, "t2": {to}, "page": {strconv.Itoa(page)},
		})
		if err != nil {
			return err
		}
		var raws map[string]json.RawMessage
		if empty := strings.TrimSpace(string(data)); empty == "[]" || empty == "null" || empty == "" {
			return nil // PHP-style empty result
		}
		if err := json.Unmarshal(data, &raws); err != nil {
			return fmt.Errorf("parse /sales %s page %d: %w", day.Format("2006-01-02"), page, err)
		}
		sales := make([]fetchedSale, 0, len(raws))
		for id, raw := range raws {
			if inDay[id] {
				continue
			}
			inDay[id] = true
			s := fetchedSale{id: id}
			if err := json.Unmarshal(raw, &s.sale); err != nil {
				return fmt.Errorf("parse sale %s: %w", id, err)
			}
			if keepRaw {
				s.raw = raw
			}
			sales = append(sales, s)
		}
		emit(sales)
		if len(raws) < salesPageSize || len(sales) == 0 {
			return nil
		}
	}
	return fmt.Errorf("/sales %s: still full after %d pages, stopped so the result is not silently truncated", day.Format("2006-01-02"), maxSalesPages)
}

// salesQuery holds the parsed get_sales arguments.
type salesQuery struct {
	t1, t2   string
	full     bool
	limit    int
	groupBy  []string // "product" and/or one period: "day", "week", "month"
	product  string   // lower-case substring filter on product names
	byPeriod string
	byProd   bool
}

var groupByChoices = map[string][]string{
	"product":       {"product"},
	"day":           {"day"},
	"week":          {"week"},
	"month":         {"month"},
	"product,day":   {"product", "day"},
	"product,week":  {"product", "week"},
	"product,month": {"product", "month"},
}

func parseSalesQuery(params map[string]any) (salesQuery, error) {
	q := salesQuery{t1: stringParam(params, "t1"), t2: stringParam(params, "t2"), full: boolParam(params, "full")}
	if _, _, err := dayRange(q.t1, q.t2); err != nil {
		return q, err
	}
	limit, err := intParam(params, "limit")
	if err != nil {
		return q, err
	}
	q.limit = limit
	q.product = strings.ToLower(strings.TrimSpace(stringParam(params, "product")))
	if g := strings.ReplaceAll(strings.ToLower(stringParam(params, "group_by")), " ", ""); g != "" {
		parts, ok := groupByChoices[g]
		if !ok {
			return q, fmt.Errorf("invalid group_by %q: use product, day, week, month, product,day, product,week or product,month", g)
		}
		q.groupBy = parts
		for _, p := range parts {
			if p == "product" {
				q.byProd = true
			} else {
				q.byPeriod = p
			}
		}
	}
	if q.full && (q.groupBy != nil || q.product != "") {
		return q, fmt.Errorf("full=true returns raw tickets: it cannot be combined with group_by or product")
	}
	from, _ := parseDate(q.t1)
	to, _ := parseDate(q.t2)
	days := int(to.Sub(from).Hours()/24) + 1
	if q.groupBy == nil && days > maxListDays {
		return q, fmt.Errorf("%d days of tickets is too many (max %d): use group_by for long periods", days, maxListDays)
	}
	if days > maxAggregateDays {
		return q, fmt.Errorf("%d days is too many (max %d): split the period", days, maxAggregateDays)
	}
	return q, nil
}

// intParam reads an optional non-negative integer argument sent as a
// number or a string. Absent or empty gives 0.
func intParam(params map[string]any, key string) (int, error) {
	var n int
	switch v := params[key].(type) {
	case nil:
		return 0, nil
	case float64:
		n = int(v)
		if float64(n) != v {
			return 0, fmt.Errorf("%s must be a whole number, got %v", key, v)
		}
	case string:
		if strings.TrimSpace(v) == "" {
			return 0, nil
		}
		var err error
		if n, err = strconv.Atoi(strings.TrimSpace(v)); err != nil {
			return 0, fmt.Errorf("%s must be a whole number, got %q", key, v)
		}
	default:
		return 0, fmt.Errorf("%s must be a whole number, got %v", key, v)
	}
	if n < 0 {
		return 0, fmt.Errorf("%s must not be negative, got %d", key, n)
	}
	return n, nil
}

func getSales(ctx context.Context, client fudo.FudoClient, cat *Catalog, params map[string]any) (string, error) {
	q, err := parseSalesQuery(params)
	if err != nil {
		return "", err
	}
	switch {
	case q.full:
		return fullSales(ctx, client, q)
	case q.groupBy != nil:
		return aggregateSales(ctx, client, cat, q)
	default:
		return leanSales(ctx, client, cat, q)
	}
}

// fullSales returns the raw FUDO sales indexed by id, as the API sends them.
func fullSales(ctx context.Context, client fudo.FudoClient, q salesQuery) (string, error) {
	var all []fetchedSale
	if err := fetchSales(ctx, client, q.t1, q.t2, true, func(s fetchedSale) { all = append(all, s) }); err != nil {
		return "", err
	}
	sortSales(all)
	if q.limit > 0 && len(all) > q.limit {
		all = all[:q.limit]
	}
	out := make(map[string]json.RawMessage, len(all))
	for _, s := range all {
		out[s.id] = s.raw
	}
	b, err := json.Marshal(out)
	if err != nil {
		return "", err
	}
	return string(b), nil
}

// sortSales orders sales by numeric id, which follows creation time.
func sortSales(sales []fetchedSale) {
	sort.Slice(sales, func(i, j int) bool {
		a, errA := strconv.ParseInt(sales[i].id, 10, 64)
		b, errB := strconv.ParseInt(sales[j].id, 10, 64)
		if errA == nil && errB == nil {
			return a < b
		}
		return sales[i].id < sales[j].id
	})
}

// leanSales returns {"total": N, "sales": [...]}, each sale in the compact
// shape of leanSale. With a product filter only matching lines are kept and
// sales without one are dropped. total counts sales before the limit.
func leanSales(ctx context.Context, client fudo.FudoClient, cat *Catalog, q salesQuery) (string, error) {
	var all []fetchedSale
	if err := fetchSales(ctx, client, q.t1, q.t2, false, func(s fetchedSale) { all = append(all, s) }); err != nil {
		return "", err
	}
	sortSales(all)
	// Names are best effort, except when the filter needs them: an empty
	// result caused by a catalog error would look like "no sales".
	products := cat.namesOrNil(ctx, kindProducts)
	if q.product != "" {
		var err error
		if products, err = cat.Names(ctx, kindProducts); err != nil {
			return "", fmt.Errorf("load product names: %w", err)
		}
	}
	payments := cat.namesOrNil(ctx, kindPaymentTypes)
	out := make([]map[string]any, 0, len(all))
	for _, s := range all {
		lean := leanSale(&s.sale, products, payments, q.product)
		if lean == nil {
			continue
		}
		out = append(out, lean)
	}
	total := len(out)
	if q.limit > 0 && len(out) > q.limit {
		out = out[:q.limit]
	}
	return compactJSON(map[string]any{"total": total, "sales": out})
}

// leanSale maps a sale to {id, closedAt, type, total, discount, origin,
// payments [{type, amount}], lines [{product, count, price, combo}]}.
// Canceled lines, payments and discounts are dropped; total is the sum of
// the payments. It returns nil when filter is set and no line matches.
func leanSale(s *rawSale, products, payments map[string]string, filter string) map[string]any {
	out := map[string]any{"id": s.ID}
	if s.ClosedAt != "" {
		out["closedAt"] = s.ClosedAt
	} else if s.CreatedAt != "" {
		out["createdAt"] = s.CreatedAt
	}
	if n := saleTypeNames[idKey(s.SaleTypeID)]; n != "" {
		out["type"] = n
	} else if s.SaleTypeID != nil {
		out["saleTypeId"] = s.SaleTypeID
	}
	if st := idKey(s.SaleStateID); st != "" && st != closedSaleState {
		out["saleStateId"] = s.SaleStateID
	}
	if s.Order != nil && s.Order.Origin != "" {
		out["origin"] = s.Order.Origin
	}

	var total float64
	pays := make([]map[string]any, 0, len(s.Payments))
	for _, p := range s.Payments {
		if !p.counts() {
			continue
		}
		total += float64(p.Amount)
		lp := map[string]any{"amount": round4(float64(p.Amount))}
		setName(lp, "type", p.PaymentTypeID, payments, "paymentTypeId")
		pays = append(pays, lp)
	}
	out["total"] = round4(total)
	var discount float64
	for _, d := range s.Discounts {
		if d.counts() {
			discount += float64(d.Amount)
		}
	}
	if discount != 0 {
		out["discount"] = round4(discount)
	}
	if len(pays) > 0 {
		out["payments"] = pays
	}

	lines := make([]map[string]any, 0, len(s.Additions))
	for _, a := range s.Additions {
		if a.Canceled != nil {
			continue
		}
		line := map[string]any{"count": round4(float64(a.Count)), "price": round4(float64(a.Price))}
		setName(line, "product", a.ProductID, products, "productId")
		match := productMatches(a.ProductID, products, filter)
		var combo []map[string]any
		for _, c := range a.ComboAdditions {
			if c.Canceled != nil {
				continue
			}
			item := map[string]any{"count": round4(float64(c.Count))}
			setName(item, "product", c.ProductID, products, "productId")
			if c.Price != 0 {
				item["price"] = round4(float64(c.Price))
			}
			combo = append(combo, item)
			match = match || productMatches(c.ProductID, products, filter)
		}
		if len(combo) > 0 {
			line["combo"] = combo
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

// productMatches reports whether the product's name contains filter
// (lower case). An empty filter matches everything.
func productMatches(id any, products map[string]string, filter string) bool {
	if filter == "" {
		return true
	}
	return strings.Contains(strings.ToLower(products[idKey(id)]), filter)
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
	productID any
	period    string
	quantity  float64
	combo     float64
	amount    float64
	tickets   int
	lastSale  string
}

// aggregateSales totals sale lines by product and/or period instead of
// listing tickets. quantity and amount (count x price, before ticket
// discounts) come from top-level lines; comboQuantity counts units sold
// inside combos. tickets counts distinct sales per row.
func aggregateSales(ctx context.Context, client fudo.FudoClient, cat *Catalog, q salesQuery) (string, error) {
	var products map[string]string
	if q.byProd || q.product != "" {
		var err error
		if products, err = cat.Names(ctx, kindProducts); err != nil {
			return "", fmt.Errorf("load product names: %w", err)
		}
	}
	rows := map[string]*aggRow{}
	tickets := 0
	add := func(saleID string, period string, productID any, qty, price float64, inCombo bool) bool {
		if !productMatches(productID, products, q.product) {
			return false
		}
		key := period
		if q.byProd {
			key = idKey(productID) + "|" + period
		}
		r, ok := rows[key]
		if !ok {
			r = &aggRow{period: period}
			if q.byProd {
				r.productID = productID
				r.product = products[idKey(productID)]
			}
			rows[key] = r
		}
		if inCombo {
			r.combo += qty
		} else {
			r.quantity += qty
			r.amount += qty * price
		}
		if r.lastSale != saleID {
			r.lastSale = saleID
			r.tickets++
		}
		return true
	}

	err := fetchSales(ctx, client, q.t1, q.t2, false, func(s fetchedSale) {
		period := ""
		if q.byPeriod != "" {
			t, ok := s.sale.saleTime()
			if !ok {
				return
			}
			period = periodKey(t, q.byPeriod)
		}
		counted := false
		for _, a := range s.sale.Additions {
			if a.Canceled != nil {
				continue
			}
			if add(s.id, period, a.ProductID, float64(a.Count), float64(a.Price), false) {
				counted = true
			}
			if !q.byProd && q.product == "" {
				continue // period totals: combo items are already in their line
			}
			for _, c := range a.ComboAdditions {
				if c.Canceled == nil && add(s.id, period, c.ProductID, float64(c.Count), 0, true) {
					counted = true
				}
			}
		}
		if len(s.sale.Additions) == 0 && q.product == "" && !q.byProd {
			add(s.id, period, nil, 0, 0, false) // a ticket without lines still counts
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
		if pa, pb := rowName(a), rowName(b); pa != pb {
			return pa < pb
		}
		return a.period < b.period
	})
	total := len(list)
	if q.limit > 0 && len(list) > q.limit {
		list = list[:q.limit]
	}
	out := make([]map[string]any, len(list))
	for i, r := range list {
		row := map[string]any{"quantity": round4(r.quantity), "amount": round4(r.amount), "tickets": r.tickets}
		if q.byProd {
			if r.product != "" {
				row["product"] = r.product
			} else {
				row["productId"] = r.productID
			}
		}
		if r.period != "" {
			row[q.byPeriod] = r.period
		}
		if r.combo != 0 {
			row["comboQuantity"] = round4(r.combo)
		}
		out[i] = row
	}
	result := map[string]any{
		"t1": q.t1, "t2": q.t2, "groupBy": strings.Join(q.groupBy, ","),
		"tickets": tickets, "rowsTotal": total, "rows": out,
	}
	if q.product != "" {
		result["product"] = q.product
	}
	return compactJSON(result)
}

// rowName sorts rows by product name, unresolved ids last.
func rowName(r *aggRow) string {
	if r.product != "" {
		return r.product
	}
	if r.productID == nil {
		return ""
	}
	return "~" + idKey(r.productID)
}

func salesDefs(client fudo.FudoClient, cat *Catalog) []Definition {
	return []Definition{
		{
			Name: "get_sales",
			Description: "Ventes détaillées : par défaut tickets compacts (type, total, paiements, lignes produit/quantité/prix). " +
				"group_by = totaux (quantité, montant, tickets) au lieu des tickets : OK sur longues périodes (ex. 24 mois par mois et produit). " +
				"Sans group_by : 1 semaine recommandée, 31 jours max. Avec group_by : 1100 jours max. Périodes datées par création du ticket.",
			Params: []Param{
				{Name: "t1", Description: "Date début YYYY-MM-DD (ex: 2026-05-01)", Required: true},
				{Name: "t2", Description: "Date fin YYYY-MM-DD, incluse (ex: 2026-05-08)", Required: true},
				{Name: "group_by", Description: "Agrégation : product, day, week, month, product,day, product,week ou product,month"},
				{Name: "product", Description: "Filtre produit : sous-chaîne du nom, sans casse (ex: tacos)"},
				{Name: "limit", Description: "Nombre max de tickets (les plus anciens d'abord) ou de lignes agrégées retournés"},
				{Name: "full", Description: "true = tickets FUDO bruts complets (lourd), sans group_by ni product"},
			},
			Handler: func(ctx context.Context, params map[string]any) (string, error) {
				return getSales(ctx, client, cat, params)
			},
		},
		{
			Name:        "get_sales_summary",
			Description: "Résumé du CA par période : totaux par type de vente, moyen de paiement, nombre de tickets. OK sur longues périodes.",
			Params: []Param{
				{Name: "t1", Description: "Date début YYYY-MM-DD", Required: true},
				{Name: "t2", Description: "Date fin YYYY-MM-DD, incluse", Required: true},
				{Name: "date_type", Description: "Granularité : d (jour), w (semaine), m (mois). Défaut : d", Required: false},
			},
			Handler: func(ctx context.Context, params map[string]any) (string, error) {
				t1, t2, err := dateParamsRange(params)
				if err != nil {
					return "", err
				}
				dt := stringParam(params, "date_type")
				if dt == "" {
					dt = "d"
				}
				data, err := client.Get(ctx, "/sales_summary", url.Values{
					"dc": {"0"}, "t1": {t1}, "t2": {t2}, "dateType": {dt},
				})
				if err != nil {
					return "", err
				}
				return string(data), nil
			},
		},
	}
}
