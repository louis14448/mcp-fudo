package tools

import (
	"context"
	"encoding/json"
	"net/url"

	"github.com/louisbiancherin/mcp-fudo/internal/fudo"
)

func expensesDefs(client fudo.FudoClient) []Definition {
	return []Definition{
		{
			Name:        "get_expenses",
			Description: "Dépenses détaillées avec fournisseur, catégorie et paiements. Toutes les pages sont récupérées automatiquement. Période = date de saisie dans FUDO, pas date de la dépense (champ date).",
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
			Description: "Résumé agrégé des dépenses sur une période : nombre, total, total impayé. Période = date de saisie dans FUDO. OK sur longues périodes.",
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
	filter, err := v1DayFilter(stringParam(params, "t1"), stringParam(params, "t2"))
	if err != nil {
		return "", err
	}

	doc, err := fetchV1List(ctx, client, v1Prefix+"/expenses/", url.Values{
		"sort":                    {"-createdAt"},
		"filter[createdAt]":       {filter},
		"fields[expense]":         {"amount,canceled,createdAt,date,expenseCategory,provider,description,dueDate,paymentDate,paymentMethod,status,payments,recurringExpense"},
		"fields[provider]":        {"name"},
		"fields[expenseCategory]": {"name"},
		"fields[paymentMethod]":   {"name,code"},
		"fields[payment]":         {"amount,paid_at,canceled,paymentMethod,cashRegister"},
		"include":                 {"provider,expenseCategory,paymentMethod,payments,recurringExpense"},
	})
	if err != nil {
		return "", err
	}

	result, err := json.Marshal(resolveJSONAPI(doc))
	if err != nil {
		return "", err
	}
	return string(result), nil
}

func getExpensesSummary(ctx context.Context, client fudo.FudoClient, params map[string]any) (string, error) {
	filter, err := v1DayFilter(stringParam(params, "t1"), stringParam(params, "t2"))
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

	data, err := client.Post(ctx, v1Prefix+"/expenses/summaries", body)
	if err != nil {
		return "", err
	}
	return string(data), nil
}
