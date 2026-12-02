package tools

import (
	"context"
	"fmt"
	"net/url"
	"time"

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
			Description: "Clôtures de caisse avec détail des encaissements par moyen de paiement. Sans dates : 30 derniers jours.",
			Params: []Param{
				{Name: "t1", Description: "Date début YYYY-MM-DD (défaut : il y a 29 jours)"},
				{Name: "t2", Description: "Date fin YYYY-MM-DD (défaut : demain, donc aujourd'hui inclus)"},
			},
			Handler: func(ctx context.Context, params map[string]any) (string, error) {
				t1, t2, err := cashCountsRange(stringParam(params, "t1"), stringParam(params, "t2"), nowFunc())
				if err != nil {
					return "", err
				}
				// FUDO filters /cash_counts on t1/t2 itself (checked live 2026-12-02).
				data, err := client.Get(ctx, "/cash_counts", url.Values{
					"dateType": {"d"}, "t1": {t1}, "t2": {t2},
				})
				if err != nil {
					return "", err
				}
				counts, err := decodeObjects(data)
				if err != nil {
					return "", err
				}
				return compactJSON(counts)
			},
		},
	}
}

// nowFunc is the clock; tests replace it.
var nowFunc = time.Now

// defaultCashCountsDays is the window get_cash_counts uses without dates.
const defaultCashCountsDays = 30

// cashCountsRange resolves optional t1/t2 dates into FUDO timestamps, using
// the toFudoTimestamp day convention. Missing t2 means tomorrow (so today is
// included); missing t1 means defaultCashCountsDays before t2.
func cashCountsRange(t1, t2 string, now time.Time) (string, string, error) {
	if t2 == "" {
		today := now.In(time.FixedZone("UTC-4", -4*60*60))
		t2 = today.AddDate(0, 0, 1).Format("2006-01-02")
	}
	if t1 == "" {
		end, err := time.Parse("2006-01-02", t2)
		if err != nil {
			return "", "", fmt.Errorf("invalid date %q: expected YYYY-MM-DD", t2)
		}
		t1 = end.AddDate(0, 0, -defaultCashCountsDays).Format("2006-01-02")
	}
	from, err := toFudoTimestamp(t1)
	if err != nil {
		return "", "", err
	}
	to, err := toFudoTimestamp(t2)
	if err != nil {
		return "", "", err
	}
	return from, to, nil
}
