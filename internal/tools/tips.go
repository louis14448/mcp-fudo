package tools

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"

	"github.com/louisbiancherin/mcp-fudo/internal/fudo"
)

func tipsDefs(client fudo.FudoClient) []Definition {
	return []Definition{
		{
			Name:        "get_tips",
			Description: "Pourboires : id, montant, moyen de paiement, date, saleId. Contient aussi les pourboires annulés (champ canceled), à exclure d'un total. Fenêtre max recommandée : 1 semaine.",
			Params: []Param{
				{Name: "t1", Description: "Date début YYYY-MM-DD", Required: true},
				{Name: "t2", Description: "Date fin YYYY-MM-DD, incluse", Required: true},
			},
			Handler: func(ctx context.Context, params map[string]any) (string, error) {
				filter, err := v1DayFilter(stringParam(params, "t1"), stringParam(params, "t2"))
				if err != nil {
					return "", err
				}
				doc, err := fetchV1List(ctx, client, v1Prefix+"/tips", url.Values{
					"filter[createdAt]":     {filter},
					"fields[tip]":           {"amount,createdAt,canceled,paymentMethod,sale"},
					"fields[paymentMethod]": {"name"},
					"include":               {"paymentMethod"},
				})
				if err != nil {
					return "", err
				}
				tips := v1Objects(doc, map[string]string{"paymentMethodId": "paymentTypeId"})
				sortByID(tips)
				var lookup nameLookup
				paymentTypes := lookup.included(doc, "paymentMethod", "PaymentMethod")
				out := make([]map[string]any, len(tips))
				for i, tip := range tips {
					out[i] = leanTip(tip, paymentTypes)
				}
				return lookup.output(out)
			},
		},
		{
			Name:        "get_tips_summary",
			Description: "Total et nombre de pourboires sur une période, sans les pourboires annulés. OK sur longues périodes.",
			Params: []Param{
				{Name: "t1", Description: "Date début YYYY-MM-DD", Required: true},
				{Name: "t2", Description: "Date fin YYYY-MM-DD, incluse", Required: true},
			},
			Handler: func(ctx context.Context, params map[string]any) (string, error) {
				filter, err := v1DayFilter(stringParam(params, "t1"), stringParam(params, "t2"))
				if err != nil {
					return "", err
				}
				return tipsSummary(ctx, client, filter)
			},
		},
	}
}

// tipsSummary asks FUDO for the number and the total of the tips. The route is
// a POST, but it only computes: it creates nothing. FUDO leaves the canceled
// tips out (checked live 2026-12-31), while the list of tips has them.
func tipsSummary(ctx context.Context, client fudo.FudoClient, filter string) (string, error) {
	data, err := client.Post(ctx, v1Prefix+"/tips/summaries", map[string]any{
		"data": map[string]any{
			"type":       "TipsSummary",
			"attributes": map[string]any{"filter": map[string]any{"createdAt": filter}},
		},
	})
	if err != nil {
		return "", err
	}
	var doc struct {
		Data jsonAPIResource `json:"data"`
	}
	if err := json.Unmarshal(data, &doc); err != nil {
		return "", fmt.Errorf("parse the tips summary: %w", err)
	}
	count, total := doc.Data.Attributes["count"], doc.Data.Attributes["total"]
	if total == nil && count == 0.0 { // a period without tips
		total = 0
	}
	if count == nil || total == nil {
		return "", errors.New("tips summary: FUDO answered without count or total")
	}
	return compactJSON(map[string]any{"tipsCount": count, "total": total})
}

// leanTip keeps id, amount, createdAt and canceled (only when set), and
// resolves the payment type name.
func leanTip(tip map[string]any, paymentTypes map[string]string) map[string]any {
	out := pick(tip, "id", "amount", "createdAt", "canceled", "saleId")
	setName(out, "paymentType", tip["paymentTypeId"], paymentTypes, "paymentTypeId")
	return out
}
