package tools

import (
	"context"
	"net/url"

	"github.com/louisbiancherin/mcp-fudo/internal/fudo"
)

func cashDefs(client fudo.FudoClient) []Definition {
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
			Description: "Clôtures de caisse avec détail des encaissements par moyen de paiement. Retourne toutes les clôtures.",
			Params:      nil,
			Handler: func(ctx context.Context, _ map[string]any) (string, error) {
				data, err := client.Get(ctx, "/cash_counts", nil)
				if err != nil {
					return "", err
				}
				return string(data), nil
			},
		},
	}
}
