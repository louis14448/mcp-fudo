package tools

import (
	"context"
	"net/url"

	"github.com/louisbiancherin/mcp-fudo/internal/fudo"
)

func tipsDefs(client fudo.FudoClient, cat *Catalog) []Definition {
	return []Definition{
		{
			Name:        "get_tips",
			Description: "Pourboires : id, montant, moyen de paiement, date, saleId. Fenêtre max recommandée : 1 semaine.",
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
				data, err := client.Get(ctx, "/tips", url.Values{
					"dateType": {"d"}, "t1": {t1}, "t2": {t2},
				})
				if err != nil {
					return "", err
				}
				tips, err := decodeObjects(data)
				if err != nil {
					return "", err
				}
				paymentTypes := cat.namesOrNil(ctx, kindPaymentTypes)
				out := make([]map[string]any, len(tips))
				for i, tip := range tips {
					out[i] = leanTip(tip, paymentTypes)
				}
				return compactJSON(out)
			},
		},
		{
			Name:        "get_tips_summary",
			Description: "Total et nombre de pourboires sur une période. OK sur longues périodes.",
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
				data, err := client.Get(ctx, "/tips_summary", url.Values{
					"dateType": {"d"}, "t1": {t1}, "t2": {t2},
				})
				if err != nil {
					return "", err
				}
				return string(data), nil
			},
		},
	}
}

// leanTip keeps id, amount, createdAt and canceled (only when set), resolves
// the payment type name and replaces the embedded sale with its id.
func leanTip(tip map[string]any, paymentTypes map[string]string) map[string]any {
	out := pick(tip, "id", "amount", "createdAt", "canceled")
	setName(out, "paymentType", tip["paymentTypeId"], paymentTypes, "paymentTypeId")
	if id := nestedID(tip, "sale"); id != nil {
		out["saleId"] = id
	} else if id := tip["saleId"]; id != nil {
		out["saleId"] = id
	}
	return out
}
