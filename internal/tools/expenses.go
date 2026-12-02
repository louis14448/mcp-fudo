package tools

import (
	"context"
	"encoding/json"
	"fmt"
	"net/url"
	"strconv"
	"time"

	"github.com/louisbiancherin/mcp-fudo/internal/fudo"
)

func expensesDefs(client fudo.FudoClient) []Definition {
	return []Definition{
		{
			Name:        "get_expenses",
			Description: "Dépenses détaillées avec fournisseur, catégorie et paiements. Toutes les pages sont récupérées automatiquement.",
			Params: []Param{
				{Name: "t1", Description: "Date début YYYY-MM-DD", Required: true},
				{Name: "t2", Description: "Date fin YYYY-MM-DD, incluse", Required: true},
			},
			Handler: func(ctx context.Context, params map[string]any) (string, error) {
				return getExpenses(ctx, client, params)
			},
		},
		{
			Name:        "get_expenses_summary",
			Description: "Résumé agrégé des dépenses par catégorie et fournisseur. OK sur longues périodes.",
			Params: []Param{
				{Name: "t1", Description: "Date début YYYY-MM-DD", Required: true},
				{Name: "t2", Description: "Date fin YYYY-MM-DD, incluse", Required: true},
			},
			Handler: func(ctx context.Context, params map[string]any) (string, error) {
				return getExpensesSummary(ctx, client, params)
			},
		},
	}
}

func getExpenses(ctx context.Context, client fudo.FudoClient, params map[string]any) (string, error) {
	filter, err := expensesCreatedAtFilter(params)
	if err != nil {
		return "", err
	}

	const pageSize = 50

	var allItems []map[string]any
	for page := 1; ; page++ {
		p := url.Values{
			"sort":                    {"-createdAt"},
			"filter[createdAt]":       {filter},
			"page[number]":            {strconv.Itoa(page)},
			"page[size]":              {strconv.Itoa(pageSize)},
			"fields[expense]":         {"amount,canceled,createdAt,date,expenseCategory,provider,description,dueDate,paymentDate,paymentMethod,status,payments,recurringExpense"},
			"fields[provider]":        {"name"},
			"fields[expenseCategory]": {"name"},
			"fields[paymentMethod]":   {"name,code"},
			"fields[payment]":         {"amount,paid_at,canceled,paymentMethod,cashRegister"},
			"include":                 {"provider,expenseCategory,paymentMethod,payments,recurringExpense"},
		}

		data, err := client.Get(ctx, "/v1alpha1/expenses/", p)
		if err != nil {
			return "", err
		}

		var doc jsonAPIDoc
		if err := json.Unmarshal(data, &doc); err != nil {
			return "", fmt.Errorf("parse expenses page %d: %w", page, err)
		}

		allItems = append(allItems, resolveJSONAPI(doc)...)

		if len(allItems) >= doc.Meta.Total || len(doc.Data) == 0 {
			break
		}
	}

	result, err := json.Marshal(allItems)
	if err != nil {
		return "", err
	}
	return string(result), nil
}

func getExpensesSummary(ctx context.Context, client fudo.FudoClient, params map[string]any) (string, error) {
	filter, err := expensesCreatedAtFilter(params)
	if err != nil {
		return "", err
	}

	body := map[string]any{
		"data": map[string]any{
			"type": "ExpensesSummary",
			"attributes": map[string]any{
				"filter": map[string]string{
					"createdAt": filter,
					"canceled":  "neq.true",
				},
			},
		},
	}

	data, err := client.Post(ctx, "/v1alpha1/expenses/summaries", body)
	if err != nil {
		return "", err
	}
	return string(data), nil
}

// expensesCreatedAtFilter builds the inclusive createdAt filter of the expenses
// endpoints. Their filter takes lte, so the bound is the last second of the end
// day (createdAt has second precision), not the start of the next day.
func expensesCreatedAtFilter(params map[string]any) (string, error) {
	from, to, err := dayRange(stringParam(params, "t1"), stringParam(params, "t2"))
	if err != nil {
		return "", err
	}
	last := to.Add(-time.Second)
	return fmt.Sprintf("and(gte.%s,lte.%s)", from.Format(fudoTimeLayout), last.Format(fudoTimeLayout)), nil
}
