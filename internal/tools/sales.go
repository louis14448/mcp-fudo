package tools

import (
	"context"
	"net/url"

	"github.com/louisbiancherin/mcp-fudo/internal/fudo"
)

func salesDefs(client fudo.FudoClient) []Definition {
	return []Definition{
		{
			Name:        "get_sales",
			Description: "Ventes détaillées avec lignes de commande, paiements et données livraison. Fenêtre max recommandée : 1 semaine.",
			Params: []Param{
				{Name: "t1", Description: "Date début YYYY-MM-DD (ex: 2026-05-01)", Required: true},
				{Name: "t2", Description: "Date fin YYYY-MM-DD (ex: 2026-05-08)", Required: true},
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
				data, err := client.Get(ctx, "/sales", url.Values{"dc": {"0"}, "t1": {t1}, "t2": {t2}})
				if err != nil {
					return "", err
				}
				return string(data), nil
			},
		},
		{
			Name:        "get_sales_summary",
			Description: "Résumé du CA par période : totaux par type de vente, moyen de paiement, nombre de tickets. OK sur longues périodes.",
			Params: []Param{
				{Name: "t1", Description: "Date début YYYY-MM-DD", Required: true},
				{Name: "t2", Description: "Date fin YYYY-MM-DD", Required: true},
				{Name: "date_type", Description: "Granularité : d (jour), w (semaine), m (mois). Défaut : d", Required: false},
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
				dt := stringParam(params, "date_type")
				if dt == "" {
					dt = "d"
				}
				data, err := client.Get(ctx, "/sales_summary", url.Values{
					"dc": {"0"}, "t1": {t1}, "t2": {t2}, "dateType": {dt},
				})
				if err != nil {
					return "", err
				}
				return string(data), nil
			},
		},
	}
}
