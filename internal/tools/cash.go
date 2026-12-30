package tools

import (
	"context"
	"net/url"
	"sort"
	"time"

	"github.com/louisbiancherin/mcp-fudo/internal/fudo"
)

func cashDefs(client fudo.FudoClient, cat *Catalog) []Definition {
	return []Definition{
		{
			Name:        "get_cash_movements",
			Description: "Entrées et sorties de caisse (income/outcome) avec commentaire et caisse concernée.",
			Params: []Param{
				{Name: "t1", Description: "Date début YYYY-MM-DD", Required: true},
				{Name: "t2", Description: "Date fin YYYY-MM-DD, incluse", Required: true},
			},
			Handler: func(ctx context.Context, params map[string]any) (string, error) {
				filter, err := v1DayFilter(stringParam(params, "t1"), stringParam(params, "t2"))
				if err != nil {
					return "", err
				}
				doc, err := fetchV1List(ctx, client, v1Prefix+"/cash-movements", url.Values{
					"filter[createdAt]":    {filter},
					"fields[cashMovement]": {"amount,movementType,comment,createdAt,canceled,cashRegister,paymentMethod,createdBy"},
					"sort":                 {"-createdAt"},
				})
				if err != nil {
					return "", err
				}
				return compactJSON(v1Objects(doc, cashMovementFields))
			},
		},
		{
			Name:        "get_cash_counts",
			Description: "Clôtures de caisse : caisse, ouverture/clôture, fond initial, encaissé, restant, détail par moyen de paiement. Période = date de clôture (ou d'ouverture si la caisse est encore ouverte). Sans dates : 30 derniers jours. FUDO ne donne plus le montant fiscal (fiscalIncome).",
			Params: []Param{
				{Name: "t1", Description: "Date début YYYY-MM-DD (défaut : il y a 29 jours)"},
				{Name: "t2", Description: "Date fin YYYY-MM-DD (incluse ; défaut : aujourd'hui)"},
				fullParam,
			},
			Handler: func(ctx context.Context, params map[string]any) (string, error) {
				t1, t2, err := cashCountsRange(stringParam(params, "t1"), stringParam(params, "t2"), nowFunc())
				if err != nil {
					return "", err
				}
				full := boolParam(params, "full")
				counts, registers, err := fetchCashCounts(ctx, client, t1, t2, full)
				if err != nil {
					return "", err
				}
				if full {
					return compactJSON(counts)
				}
				lookup := nameLookup{cat: cat}
				paymentTypes := lookup.names(ctx, kindPaymentTypes)
				out := make([]map[string]any, len(counts))
				for i, c := range counts {
					out[i] = leanCashCount(c, registers, paymentTypes)
				}
				return lookup.output(out)
			},
		},
	}
}

// cashMovementFields renames the /v1alpha1/cash-movements fields to the ones of
// the old /cash_movements route.
var cashMovementFields = map[string]string{
	"movementType":    "type",
	"paymentMethodId": "paymentTypeId",
	"createdById":     "userId",
}

// cashCountFields renames the /v1alpha1/cash-counts fields to the ones of the
// old /cash_counts route.
var cashCountFields = map[string]string{"expenditure": "outcome"}

// fetchCashCounts returns the cash counts closed from t1 to t2 (inclusive
// Santiago days) and those opened in that period and still open, latest opening
// first, with the names of their cash registers. FUDO refuses a filter on
// createdAt here (checked live 2026-12-30) and an open count has no closedAt,
// so the open ones need their own request.
func fetchCashCounts(ctx context.Context, client fudo.FudoClient, t1, t2 string, full bool) ([]map[string]any, map[string]string, error) {
	filter, err := v1DayFilter(t1, t2)
	if err != nil {
		return nil, nil, err
	}
	from, to, err := dayRange(t1, t2)
	if err != nil {
		return nil, nil, err
	}
	fields := "canceled,openedAt,closedAt,init,income,expenditure,realLeftover,comment,incomeDetail,leftoverDetail,cashRegister"
	if full {
		fields += ",createdAt,outcomeDetail,incomeDetailByDate,outcomeDetailByDate,createdBy,closedBy"
	}
	read := func(closedAt string) (jsonAPIDoc, error) {
		return fetchV1List(ctx, client, v1Prefix+"/cash-counts", url.Values{
			"filter[closedAt]":     {closedAt},
			"fields[cashCount]":    {fields},
			"fields[cashRegister]": {"name"},
			"include":              {"cashRegister"},
			"sort":                 {"-createdAt"},
		})
	}
	// The open ones first: a count that closes between the two requests is then
	// in both answers, never in none.
	open, err := read("is.null")
	if err != nil {
		return nil, nil, err
	}
	doc, err := read(filter)
	if err != nil {
		return nil, nil, err
	}
	closed := make(map[string]bool, len(doc.Data))
	for _, res := range doc.Data {
		closed[res.ID] = true
	}
	for _, res := range open.Data {
		if at := attrTime(res.Attributes, "openedAt"); !closed[res.ID] && !at.Before(from) && at.Before(to) {
			doc.Data = append(doc.Data, res)
		}
	}
	doc.Included = append(doc.Included, open.Included...)
	sort.SliceStable(doc.Data, func(i, j int) bool {
		return attrTime(doc.Data[i].Attributes, "openedAt").After(attrTime(doc.Data[j].Attributes, "openedAt"))
	})
	return v1Objects(doc, cashCountFields), v1Names(doc, "CashRegister"), nil
}

// nowFunc is the clock; tests replace it.
var nowFunc = time.Now

// defaultCashCountsDays is the window get_cash_counts uses without dates.
const defaultCashCountsDays = 30

// cashCountsRange resolves the optional inclusive t1/t2 dates. Missing t2 means today in Santiago; missing t1 means
// defaultCashCountsDays days ending on t2.
func cashCountsRange(t1, t2 string, now time.Time) (string, string, error) {
	if t2 == "" {
		t2 = now.In(santiagoLocation()).Format("2006-01-02")
	}
	if t1 == "" {
		end, err := parseDate(t2)
		if err != nil {
			return "", "", err
		}
		t1 = end.AddDate(0, 0, 1-defaultCashCountsDays).Format("2006-01-02")
	}
	return t1, t2, nil
}

// leanCashCount keeps the closure totals (the per-date and outcome detail
// maps, most of the raw size, stay available with full=true), resolves the cash
// register name and renames payment type keys of the detail maps to names.
func leanCashCount(c map[string]any, registers, paymentTypes map[string]string) map[string]any {
	out := pick(c, "id", "openedAt", "closedAt", "init", "income", "outcome", "realLeftover", "comment", "canceled")
	setName(out, "cashRegister", c["cashRegisterId"], registers, "cashRegisterId")
	for _, key := range []string{"leftoverDetail", "incomeDetail"} {
		if detail, ok := c[key].(map[string]any); ok {
			out[key] = byPaymentTypeName(usedDetails(detail), paymentTypes)
		}
	}
	return out
}

// usedDetails drops the payment types whose amounts are all null: FUDO lists
// every payment type in incomeDetail, used or not.
func usedDetails(detail map[string]any) map[string]any {
	out := make(map[string]any, len(detail))
	for id, v := range detail {
		if amounts, ok := dropNulls(v).(map[string]any); ok && len(amounts) == 0 {
			continue
		}
		out[id] = v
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
