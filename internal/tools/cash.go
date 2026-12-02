package tools

import (
	"context"
	"fmt"
	"net/url"
	"sort"
	"time"
	_ "time/tzdata" // America/Santiago without a system tz database

	"github.com/louisbiancherin/mcp-fudo/internal/fudo"
)

func cashDefs(client fudo.FudoClient, cat *Catalog) []Definition {
	return []Definition{
		{
			Name:        "get_cash_movements",
			Description: "Entrées et sorties de caisse (income/outcome) avec commentaire et caisse concernée.",
			Params: []Param{
				{Name: "t1", Description: "Date début YYYY-MM-DD", Required: true},
				{Name: "t2", Description: "Date fin YYYY-MM-DD", Required: true},
			},
			Handler: func(ctx context.Context, params map[string]any) (string, error) {
				t1, err := toFudoTimestamp(stringParam(params, "t1"))
				if err != nil {
					return "", err
				}
				t2, err := toFudoTimestamp(stringParam(params, "t2"))
				if err != nil {
					return "", err
				}
				data, err := client.Get(ctx, "/cash_movements", url.Values{
					"dateType": {"d"}, "t1": {t1}, "t2": {t2},
				})
				if err != nil {
					return "", err
				}
				return string(data), nil
			},
		},
		{
			Name:        "get_cash_counts",
			Description: "Clôtures de caisse : caisse, ouverture/clôture, fond initial, encaissé, restant, détail par moyen de paiement. Sans dates : 30 derniers jours.",
			Params: []Param{
				{Name: "t1", Description: "Date début YYYY-MM-DD (défaut : il y a 29 jours)"},
				{Name: "t2", Description: "Date fin YYYY-MM-DD (défaut : demain, donc aujourd'hui inclus)"},
				fullParam,
			},
			Handler: func(ctx context.Context, params map[string]any) (string, error) {
				t1, t2, err := cashCountsRange(stringParam(params, "t1"), stringParam(params, "t2"), nowFunc())
				if err != nil {
					return "", err
				}
				// FUDO filters /cash_counts on t1/t2 itself (checked live 2026-12-02).
				data, err := client.Get(ctx, "/cash_counts", url.Values{
					"dateType": {"d"}, "t1": {t1}, "t2": {t2},
				})
				if err != nil {
					return "", err
				}
				if boolParam(params, "full") {
					return string(data), nil
				}
				counts, err := decodeObjects(data)
				if err != nil {
					return "", err
				}
				registers := cat.namesOrNil(ctx, kindCashRegisters)
				paymentTypes := cat.namesOrNil(ctx, kindPaymentTypes)
				out := make([]map[string]any, len(counts))
				for i, c := range counts {
					out[i] = leanCashCount(c, registers, paymentTypes)
				}
				return compactJSON(out)
			},
		},
	}
}

// nowFunc is the clock; tests replace it.
var nowFunc = time.Now

// defaultCashCountsDays is the window get_cash_counts uses without dates.
const defaultCashCountsDays = 30

// santiagoLocation is the restaurant's zone, used only to pick "today" for
// default ranges. The time/tzdata import makes it load on any system.
func santiagoLocation() *time.Location {
	loc, err := time.LoadLocation("America/Santiago")
	if err != nil {
		panic("embedded tz database lacks America/Santiago: " + err.Error())
	}
	return loc
}

// cashCountsRange resolves optional t1/t2 dates into FUDO timestamps, using
// the toFudoTimestamp day convention. Missing t2 means tomorrow (so today is
// included); missing t1 means defaultCashCountsDays before t2.
func cashCountsRange(t1, t2 string, now time.Time) (string, string, error) {
	if t2 == "" {
		today := now.In(santiagoLocation())
		t2 = today.AddDate(0, 0, 1).Format("2006-01-02")
	}
	if t1 == "" {
		end, err := time.Parse("2006-01-02", t2)
		if err != nil {
			return "", "", fmt.Errorf("invalid date %q: expected YYYY-MM-DD", t2)
		}
		t1 = end.AddDate(0, 0, -defaultCashCountsDays).Format("2006-01-02")
	}
	from, err := toFudoTimestamp(t1)
	if err != nil {
		return "", "", err
	}
	to, err := toFudoTimestamp(t2)
	if err != nil {
		return "", "", err
	}
	return from, to, nil
}

// leanCashCount keeps the closure totals (the per-date and outcome detail
// maps, most of the raw size, stay available with full=true), resolves the cash
// register name and renames payment type keys of the detail maps to names.
func leanCashCount(c map[string]any, registers, paymentTypes map[string]string) map[string]any {
	out := pick(c, "id", "openedAt", "closedAt", "init", "income", "outcome", "realLeftover", "fiscalIncome", "comment", "canceled")
	setName(out, "cashRegister", c["cashRegisterId"], registers, "cashRegisterId")
	for _, key := range []string{"leftoverDetail", "incomeDetail"} {
		if detail, ok := c[key].(map[string]any); ok {
			out[key] = byPaymentTypeName(detail, paymentTypes)
		}
	}
	return out
}

// byPaymentTypeName copies a map keyed by payment type id, using the payment
// type name as key when known and not already taken.
func byPaymentTypeName(detail map[string]any, paymentTypes map[string]string) map[string]any {
	out := make(map[string]any, len(detail))
	ids := make([]string, 0, len(detail))
	for id := range detail {
		ids = append(ids, id)
	}
	sort.Strings(ids) // deterministic choice when two keys share a name
	for _, id := range ids {
		key := id
		if name := paymentTypes[id]; name != "" {
			if _, taken := detail[name]; !taken {
				if _, taken := out[name]; !taken {
					key = name
				}
			}
		}
		out[key] = detail[id]
	}
	return out
}
