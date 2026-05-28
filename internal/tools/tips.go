package tools

import (
	"context"
	"net/url"

	"github.com/louisbiancherin/mcp-fudo/internal/fudo"
)

func tipsDefs(client fudo.FudoClient) []Definition {
	return []Definition{
		{
			Name:        "get_tips",
			Description: "Pourboires détaillés avec vente embarquée. Fenêtre max recommandée : 1 semaine.",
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
				return string(data), nil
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
