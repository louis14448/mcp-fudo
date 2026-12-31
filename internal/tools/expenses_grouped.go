package tools

// Expenses by month and by category or supplier (get_expenses_summary with
// group_by=month,category or month,provider). FUDO adds up the expenses in one
// request for the whole period; a second request reads its total, to check
// that no expense is lost or counted twice.

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"slices"
	"strings"
	"time"

	"github.com/louisbiancherin/mcp-fudo/internal/fudo"
)

// maxGroupedMonths bounds the size of the answer, not the requests: there are
// always two.
const maxGroupedMonths = 60

// groupedScope is in every answer, so that a report can say what it counts.
const groupedScope = "canceled expenses left out, unpaid expenses counted; by_month = [amount, count], a month that is not in by_month is 0"

// expenseDimension is what the expenses are grouped by, besides the month.
type expenseDimension struct {
	idField, nameField string // attributes of /expenses/stats
	none               string // name of the line of the expenses without one
	plural             string // for the error messages
}

var (
	byCategory = expenseDimension{"expenseCategoryId", "expenseCategoryName", "(sans catégorie)", "categories"}
	byProvider = expenseDimension{"providerId", "providerName", "(sans fournisseur)", "suppliers"}
)

// groupedExpenses maps the values of group_by served here.
var groupedExpenses = map[string]expenseDimension{"month,category": byCategory, "month,provider": byProvider}

// expenseRef is the category or the supplier of a line. Its key keeps two
// suppliers with the same name apart.
type expenseRef struct {
	key, name string
	id        any
}

// expenseLine is one line of /expenses/stats: the expenses of one month, one
// category and one supplier.
type expenseLine struct {
	month    string // YYYY-MM
	category expenseRef
	provider expenseRef
	expenseFigure
}

func (l *expenseLine) ref(d expenseDimension) *expenseRef {
	if d == byCategory {
		return &l.category
	}
	return &l.provider
}

type expenseFigure struct {
	Amount float64 `json:"amount"`
	Count  float64 `json:"count"`
}

func (f *expenseFigure) add(g expenseFigure) {
	f.Amount = round4(f.Amount + g.Amount)
	f.Count += g.Count
}

type groupedMonth struct {
	Month string `json:"month"`
	T1    string `json:"t1"`
	T2    string `json:"t2"`
	Note  string `json:"note,omitempty"`
	expenseFigure
}

type expenseGroup struct {
	ID   any    `json:"id"`
	Name string `json:"name"`
	expenseFigure
	ByMonth map[string][2]float64 `json:"by_month"` // [amount, count]
}

type groupedAnswer struct {
	GroupBy  string `json:"group_by"`
	Scope    string `json:"scope"`
	Category string `json:"category,omitempty"` // the filters, as FUDO writes the names
	Provider string `json:"provider,omitempty"`
	// Months and Total add up the groups below.
	Months []groupedMonth `json:"months"`
	Groups []expenseGroup `json:"groups"`
	Total  expenseFigure  `json:"total"`
	// PeriodTotal is the total of FUDO for the period, without the filters.
	PeriodTotal *expenseFigure `json:"period_total,omitempty"`
	Check       string         `json:"check"`
}

// expensesSummary answers get_expenses_summary.
func expensesSummary(ctx context.Context, client fudo.FudoClient, params map[string]any) (string, error) {
	for _, name := range []string{"group_by", "category", "provider"} {
		if v := params[name]; v != nil {
			if _, ok := v.(string); !ok {
				return "", fmt.Errorf("invalid %s: expected a text", name)
			}
		}
	}
	groupBy := strings.ReplaceAll(strings.ToLower(stringParam(params, "group_by")), " ", "")
	category, provider := strings.TrimSpace(stringParam(params, "category")), strings.TrimSpace(stringParam(params, "provider"))
	if dim, ok := groupedExpenses[groupBy]; ok {
		return groupExpenses(ctx, client, stringParam(params, "t1"), stringParam(params, "t2"), groupBy, dim, category, provider)
	}
	if category != "" || provider != "" {
		return "", errors.New("category and provider need group_by month,category or month,provider")
	}
	if groupBy != "" && groupBy != "month" {
		return "", fmt.Errorf("invalid group_by %q: use month, month,category or month,provider", stringParam(params, "group_by"))
	}
	return summary(ctx, params, func(ctx context.Context, t1, t2 string) ([]byte, error) {
		return getExpensesSummary(ctx, client, t1, t2)
	})
}

func groupExpenses(ctx context.Context, client fudo.FudoClient, t1, t2, groupBy string, dim expenseDimension, category, provider string) (string, error) {
	spans, err := periodSpans(t1, t2, maxGroupedMonths)
	if err != nil {
		return "", err
	}
	lines, err := fetchExpenseLines(ctx, client, t1, t2, spans)
	if err != nil {
		return "", err
	}
	answer := groupedAnswer{GroupBy: groupBy, Scope: groupedScope}

	// The check comes before the filters: it is about every line read.
	var read expenseFigure
	for _, l := range lines {
		read.add(l.expenseFigure)
	}
	if answer.PeriodTotal, err = fetchExpensesTotal(ctx, client, t1, t2); ctx.Err() != nil {
		return "", ctx.Err()
	}
	switch {
	case err != nil:
		answer.Check = "not checked: " + err.Error()
	case math.Abs(read.Amount-answer.PeriodTotal.Amount) < 0.005 && read.Count == answer.PeriodTotal.Count:
		answer.Check = "equal: every expense of the period was read, their sum is the total of FUDO"
	default:
		answer.Check = fmt.Sprintf("different: the expenses read are %v (%v expenses), not period_total: these figures may be incomplete, say it in the report", read.Amount, read.Count)
	}

	// Both names are looked for in the whole period: a supplier without expenses
	// in the category is zero, not an unknown name.
	if answer.Category, err = findExpenseName(lines, byCategory, category, t1, t2); err != nil {
		return "", err
	}
	if answer.Provider, err = findExpenseName(lines, byProvider, provider, t1, t2); err != nil {
		return "", err
	}
	lines = slices.DeleteFunc(lines, func(l expenseLine) bool {
		return !l.category.isNamed(category) || !l.provider.isNamed(provider)
	})
	answer.Months, answer.Groups, answer.Total = addUpExpenses(lines, dim, spans)
	out, err := json.Marshal(answer)
	if err != nil {
		return "", err
	}
	return string(out), nil
}

// isNamed tells whether r has this name, upper or lower case. Every r has the
// empty name, which is no filter.
func (r expenseRef) isNamed(name string) bool {
	return name == "" || strings.EqualFold(strings.TrimSpace(r.name), name)
}

// findExpenseName gives the name of a category or supplier as FUDO writes it.
// A name without a line is an error with the names of the period, so that a
// misspelled name is not taken for zero.
func findExpenseName(lines []expenseLine, dim expenseDimension, name, t1, t2 string) (string, error) {
	if name == "" {
		return "", nil
	}
	if len(lines) == 0 {
		return "", fmt.Errorf("no expense from %s to %s", t1, t2)
	}
	var names []string
	for _, l := range lines {
		ref := l.ref(dim)
		if ref.isNamed(name) {
			return ref.name, nil
		}
		names = append(names, ref.name)
	}
	slices.Sort(names)
	return "", fmt.Errorf("no expense for %q from %s to %s. Exact names of the %s with expenses in this period: %s",
		name, t1, t2, dim.plural, strings.Join(slices.Compact(names), ", "))
}

// addUpExpenses adds up the lines by month, by group and in all. The largest
// group comes first.
func addUpExpenses(lines []expenseLine, dim expenseDimension, spans []monthSpan) (months []groupedMonth, groups []expenseGroup, total expenseFigure) {
	monthIndex := make(map[string]int, len(spans))
	for i, s := range spans {
		monthIndex[s.Month] = i
		months = append(months, groupedMonth{Month: s.Month, T1: s.T1, T2: s.T2, Note: s.Note})
	}
	groups = []expenseGroup{} // no expense is an empty list
	groupIndex := map[string]int{}
	for _, l := range lines {
		ref := l.ref(dim)
		i, ok := groupIndex[ref.key]
		if !ok {
			i = len(groups)
			groupIndex[ref.key] = i
			groups = append(groups, expenseGroup{ID: ref.id, Name: ref.name, ByMonth: map[string][2]float64{}})
		}
		g := &groups[i]
		cell := expenseFigure{g.ByMonth[l.month][0], g.ByMonth[l.month][1]}
		cell.add(l.expenseFigure)
		g.ByMonth[l.month] = [2]float64{cell.Amount, cell.Count}
		g.add(l.expenseFigure)
		months[monthIndex[l.month]].add(l.expenseFigure)
		total.add(l.expenseFigure)
	}
	slices.SortStableFunc(groups, func(a, b expenseGroup) int {
		return cmp.Or(cmp.Compare(b.Amount, a.Amount), cmp.Compare(a.Name, b.Name))
	})
	return months, groups, total
}

// expensesFilter is the filter of both requests: they must count the same
// expenses.
func expensesFilter(t1, t2 string) (map[string]string, error) {
	date, err := expenseDateFilter(t1, t2)
	if err != nil {
		return nil, err
	}
	return map[string]string{"date": date, "canceled": "neq.true"}, nil
}

// fetchExpenseLines reads the sums of FUDO for the period. A line that cannot
// be read, or that is outside of spans, is an error: it is never dropped.
func fetchExpenseLines(ctx context.Context, client fudo.FudoClient, t1, t2 string, spans []monthSpan) ([]expenseLine, error) {
	filter, err := expensesFilter(t1, t2)
	if err != nil {
		return nil, err
	}
	raw, err := client.Post(ctx, v1Prefix+"/expenses/stats", map[string]any{
		"data": map[string]any{
			"type": "ExpensesStats",
			"attributes": map[string]any{
				"filter": filter,
				"fields": map[string]any{"expensesStats": []string{
					"amount.sum()", "count()", "date.dateTruncMonth()",
					byCategory.idField, byCategory.nameField, byProvider.idField, byProvider.nameField,
				}},
			},
		},
	})
	if err != nil {
		return nil, err
	}
	var doc struct {
		Data json.RawMessage `json:"data"`
	}
	if err := json.Unmarshal(raw, &doc); err != nil {
		return nil, fmt.Errorf("parse expenses/stats: %w", err)
	}
	type stat struct {
		Attributes map[string]any `json:"attributes"`
	}
	var stats []stat
	if err := json.Unmarshal(doc.Data, &stats); err != nil || stats == nil {
		// The FUDO web app also expects one object in place of a list.
		var one stat
		if json.Unmarshal(doc.Data, &one) != nil || one.Attributes == nil {
			return nil, errors.New("expenses/stats: FUDO gave no list of sums")
		}
		stats = []stat{one}
	}

	inPeriod := map[string]bool{}
	for _, s := range spans {
		inPeriod[s.Month] = true
	}
	lines := make([]expenseLine, len(stats))
	for i, s := range stats {
		amount, okAmount := s.Attributes["amountSum"].(float64)
		count, okCount := s.Attributes["count"].(float64)
		month, err := time.Parse(time.RFC3339, attrStr(s.Attributes, "dateDateTruncMonth"))
		category, okCategory := newExpenseRef(s.Attributes, byCategory)
		provider, okProvider := newExpenseRef(s.Attributes, byProvider)
		if !okAmount || !okCount || err != nil || !okCategory || !okProvider {
			return nil, fmt.Errorf("expenses/stats: line %d has a missing or unreadable field", i+1)
		}
		l := expenseLine{month: month.Format("2006-01"), category: category, provider: provider, expenseFigure: expenseFigure{amount, count}}
		if !inPeriod[l.month] {
			return nil, fmt.Errorf("expenses/stats: line %d is for %s, outside of %s to %s", i+1, l.month, t1, t2)
		}
		lines[i] = l
	}
	nameByLastMonth(lines, byCategory)
	nameByLastMonth(lines, byProvider)
	return lines, nil
}

// newExpenseRef reads the category or the supplier of a line. ok is false when
// a field is missing or has another type than expected; null is an expense
// without one.
func newExpenseRef(attrs map[string]any, d expenseDimension) (ref expenseRef, ok bool) {
	id, okID := attrs[d.idField]
	switch id.(type) {
	case nil, float64, string:
	default:
		return ref, false
	}
	value, okName := attrs[d.nameField]
	name, isText := value.(string)
	if value != nil && !isText {
		return ref, false
	}
	switch {
	case id != nil:
		ref = expenseRef{key: fmt.Sprintf("id %v", id), name: name, id: id}
	case name != "":
		ref = expenseRef{key: "name " + name, name: name}
	default:
		ref = expenseRef{name: d.none}
	}
	return ref, okID && okName
}

// nameByLastMonth gives all the lines of one id the same name, the one of its
// last month, in case FUDO keeps the former name of a renamed one.
func nameByLastMonth(lines []expenseLine, d expenseDimension) {
	last := map[string]expenseLine{}
	for _, l := range lines {
		if ref := l.ref(d); ref.name != "" && l.month >= last[ref.key].month {
			last[ref.key] = l
		}
	}
	for i := range lines {
		ref := lines[i].ref(d)
		if l, ok := last[ref.key]; ok {
			ref.name = l.ref(d).name
		} else {
			ref.name = "(nom inconnu)" // deleted in FUDO
		}
	}
}

// fetchExpensesTotal reads the total of FUDO for the period.
func fetchExpensesTotal(ctx context.Context, client fudo.FudoClient, t1, t2 string) (*expenseFigure, error) {
	raw, err := getExpensesSummary(ctx, client, t1, t2)
	if err != nil {
		return nil, err
	}
	var doc struct {
		Data struct {
			Attributes struct {
				Count *float64 `json:"count"`
				Total *float64 `json:"total"`
			} `json:"attributes"`
		} `json:"data"`
	}
	if err := json.Unmarshal(raw, &doc); err != nil {
		return nil, fmt.Errorf("parse expenses/summaries: %w", err)
	}
	count, total := doc.Data.Attributes.Count, doc.Data.Attributes.Total
	if !hasSummary(raw) || count == nil {
		return nil, errors.New("FUDO gave an answer without a summary")
	}
	if total == nil {
		// A sum of nothing can be null. With expenses, it is no total.
		if *count != 0 {
			return nil, errors.New("FUDO gave a number of expenses without a total")
		}
		total = new(float64)
	}
	return &expenseFigure{*total, *count}, nil
}
