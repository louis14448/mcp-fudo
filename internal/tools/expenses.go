package tools

import (
	"context"
	"encoding/json"
	"fmt"
	"net/url"
	"sort"

	"github.com/louisbiancherin/mcp-fudo/internal/fudo"
)

func expensesDefs(client fudo.FudoClient) []Definition {
	return []Definition{
		{
			Name:        "get_expenses",
			Description: "Dépenses détaillées avec fournisseur, catégorie et paiements. Toutes les pages sont récupérées automatiquement. Période = date de la dépense (champ date), pas date de saisie dans FUDO (createdAt). Contient aussi les dépenses annulées (champ canceled), à exclure d'un total.",
			Params: []Param{
				{Name: "t1", Description: "Date début YYYY-MM-DD", Required: true},
				{Name: "t2", Description: "Date fin YYYY-MM-DD, incluse", Required: true},
			},
			Handler: func(ctx context.Context, params map[string]any) (string, error) {
				return getExpenses(ctx, client, params)
			},
		},
		{
			Name: "get_expenses_summary",
			Description: "Résumé agrégé des dépenses sur une période : nombre, total, total impayé, sans les dépenses annulées. Période = date de la dépense, pas date de saisie dans FUDO. OK sur longues périodes. group_by=month = un résumé par mois en un seul appel. " +
				"group_by=month,category ou month,provider = montant et nombre par mois et par catégorie ou fournisseur, sur plusieurs années en un seul appel (filtres category et provider).",
			Params: []Param{
				{Name: "t1", Description: "Date début YYYY-MM-DD", Required: true},
				{Name: "t2", Description: "Date fin YYYY-MM-DD, incluse", Required: true},
				{Name: "group_by", Description: groupByMonthParam.Description + ". " +
					"month,category ou month,provider = une ligne par catégorie ou fournisseur (groups), avec by_month = {mois: [montant, nombre]}, 60 mois max ; " +
					"months et total = sommes des lignes données, period_total = total FUDO de la période sans filtre, check = contrôle des sommes. Dépenses impayées comptées"},
				{Name: "category", Description: "Avec month,category ou month,provider : seulement cette catégorie de dépenses (nom exact, majuscules ignorées ; un nom inconnu renvoie la liste des noms)"},
				{Name: "provider", Description: "Avec month,category ou month,provider : seulement ce fournisseur (nom exact, majuscules ignorées ; un nom inconnu renvoie la liste des noms)"},
			},
			Handler: func(ctx context.Context, params map[string]any) (string, error) {
				return expensesSummary(ctx, client, params)
			},
		},
	}
}

// expenseDateFilter is the inclusive filter on the date of an expense, for the
// days t1 to t2. That date is a plain day, not a time, so the filter has no
// time and no time zone, as in the FUDO web app.
func expenseDateFilter(t1, t2 string) (string, error) {
	if _, _, err := dayRange(t1, t2); err != nil {
		return "", err
	}
	return fmt.Sprintf("and(gte.%s,lte.%s)", t1, t2), nil
}

func getExpenses(ctx context.Context, client fudo.FudoClient, params map[string]any) (string, error) {
	filter, err := expenseDateFilter(stringParam(params, "t1"), stringParam(params, "t2"))
	if err != nil {
		return "", err
	}

	doc, err := fetchV1List(ctx, client, v1Prefix+"/expenses/", url.Values{
		"sort":                    {"-createdAt"},
		"filter[date]":            {filter},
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

	// FUDO sorts by entry date, the order its pages were checked with. An
	// expense can be typed in weeks late, so the answer follows its own date.
	sort.SliceStable(doc.Data, func(i, j int) bool {
		return attrStr(doc.Data[i].Attributes, "date") > attrStr(doc.Data[j].Attributes, "date")
	})

	result, err := json.Marshal(resolveJSONAPI(doc))
	if err != nil {
		return "", err
	}
	return string(result), nil
}

func getExpensesSummary(ctx context.Context, client fudo.FudoClient, t1, t2 string) ([]byte, error) {
	filter, err := expensesFilter(t1, t2)
	if err != nil {
		return nil, err
	}

	body := map[string]any{
		"data": map[string]any{
			"type": "ExpensesSummary",
			"attributes": map[string]any{
				"filter": filter,
			},
		},
	}

	return client.Post(ctx, v1Prefix+"/expenses/summaries", body)
}
