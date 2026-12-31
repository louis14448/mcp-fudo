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

// get_sales reads two FUDO APIs:
//   - compact tickets and group_by totals come from the public API
//     /v1alpha1/sales (sales_v1.go): 500 sales per page, so 24 months take
//     about a hundred requests;
//   - full=true returns the raw tickets of the web app API /sales (this file),
//     30 sales per page, for short windows.

// salesPageSize is the fixed number of sales FUDO returns per /sales page.
const salesPageSize = 30

// maxSalesPages guards against an endless loop if FUDO ignores the page
// parameter. It applies to one day, the unit fetched in parallel.
const maxSalesPages = 1000

// salesConcurrency is how many days of /sales are fetched at the same time.
// FUDO allows about 100 requests per 5 minutes per account; 429 responses
// are retried by the client.
var salesConcurrency = 3

// Range caps for one get_sales call.
const (
	maxListDays      = 31   // tickets (compact or full)
	maxAggregateDays = 1100 // group_by, about 3 years
)

// fetchLegacySales fetches every /sales page of each Santiago day from t1
// to t2 (inclusive YYYY-MM-DD), salesConcurrency days at a time, and calls
// visit once per distinct sale with its raw JSON. visit calls are
// serialized. The first error stops the remaining fetches.
func fetchLegacySales(ctx context.Context, client fudo.FudoClient, t1, t2 string, visit func(id string, raw json.RawMessage)) error {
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
				err := fetchLegacySalesDay(ctx, client, d, func(page map[string]json.RawMessage) {
					mu.Lock()
					defer mu.Unlock()
					for id, raw := range page {
						if !seen[id] {
							seen[id] = true
							visit(id, raw)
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

// fetchLegacySalesDay fetches the /sales pages of one Santiago day and hands
// each page's new sales to emit.
func fetchLegacySalesDay(ctx context.Context, client fudo.FudoClient, day time.Time, emit func(map[string]json.RawMessage)) error {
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
		if empty := strings.TrimSpace(string(data)); empty == "[]" || empty == "null" || empty == "" {
			return nil // PHP-style empty result
		}
		var raws map[string]json.RawMessage
		if err := json.Unmarshal(data, &raws); err != nil {
			return fmt.Errorf("parse /sales %s page %d: %w", day.Format("2006-01-02"), page, err)
		}
		fresh := make(map[string]json.RawMessage, len(raws))
		for id, raw := range raws {
			if !inDay[id] {
				inDay[id] = true
				fresh[id] = raw
			}
		}
		emit(fresh)
		if len(raws) < salesPageSize || len(fresh) == 0 {
			return nil
		}
	}
	return fmt.Errorf("/sales %s: still full after %d pages, stopped so the result is not silently truncated", day.Format("2006-01-02"), maxSalesPages)
}

// fullSales returns the raw FUDO sales indexed by id, as the web app API
// sends them, the oldest first when limit applies.
func fullSales(ctx context.Context, client fudo.FudoClient, q salesQuery) (string, error) {
	type rawSale struct {
		id  string
		raw json.RawMessage
	}
	var all []rawSale
	err := fetchLegacySales(ctx, client, q.t1, q.t2, func(id string, raw json.RawMessage) {
		all = append(all, rawSale{id, raw})
	})
	if err != nil {
		return "", err
	}
	sort.Slice(all, func(i, j int) bool { return lessID(all[i].id, all[j].id) })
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

// lessID orders ids numerically when both are numbers.
func lessID(a, b string) bool {
	na, errA := strconv.ParseInt(a, 10, 64)
	nb, errB := strconv.ParseInt(b, 10, 64)
	if errA == nil && errB == nil {
		return na < nb
	}
	return a < b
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

// salesCallTimeout bounds one get_sales call, rate-limit waits included.
// 24 months normally take about a minute.
const salesCallTimeout = 15 * time.Minute

func getSales(ctx context.Context, client fudo.FudoClient, params map[string]any) (string, error) {
	q, err := parseSalesQuery(params)
	if err != nil {
		return "", err
	}
	ctx, cancel := context.WithTimeout(ctx, salesCallTimeout)
	defer cancel()
	switch {
	case q.full:
		return fullSales(ctx, client, q)
	case q.groupBy != nil:
		return aggregateSales(ctx, client, q)
	default:
		return leanSales(ctx, client, q)
	}
}

func salesDefs(client fudo.FudoClient) []Definition {
	return []Definition{
		{
			Name: "get_sales",
			Description: "Ventes détaillées : par défaut tickets compacts (type, total, paiements, lignes produit/quantité/prix). " +
				"group_by = totaux des ventes fermées (quantité, montant, tickets) au lieu des tickets : OK sur longues périodes (ex. 24 mois par mois et produit). " +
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
				return getSales(ctx, client, params)
			},
		},
		{
			Name:        "get_sales_summary",
			Description: "Résumé du CA par période : totaux par type de vente, moyen de paiement, nombre de tickets. OK sur longues périodes. group_by=month = un résumé par mois en un seul appel.",
			Params: []Param{
				{Name: "t1", Description: "Date début YYYY-MM-DD", Required: true},
				{Name: "t2", Description: "Date fin YYYY-MM-DD, incluse", Required: true},
				{Name: "date_type", Description: "Granularité : d (jour), w (semaine), m (mois). Défaut : d. Ne découpe pas les totaux : pour un résumé par mois, utiliser group_by", Required: false},
				groupByMonthParam,
			},
			Handler: func(ctx context.Context, params map[string]any) (string, error) {
				return summary(ctx, params, func(ctx context.Context, day1, day2 string) ([]byte, error) {
					t1, t2, err := fudoDayRange(day1, day2)
					if err != nil {
						return nil, err
					}
					dt := stringParam(params, "date_type")
					if dt == "" {
						dt = "d"
					}
					return client.Get(ctx, "/sales_summary", url.Values{
						"dc": {"0"}, "t1": {t1}, "t2": {t2}, "dateType": {dt},
					})
				})
			},
		},
	}
}
