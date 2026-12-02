package tools

import (
	"context"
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
				{Name: "t2", Description: "Date fin YYYY-MM-DD, exclue (défaut : demain)"},
			},
			Handler: func(ctx context.Context, params map[string]any) (string, error) {
				from, to, err := cashCountsRange(stringParam(params, "t1"), stringParam(params, "t2"), nowFunc())
				if err != nil {
					return "", err
				}
				data, err := client.Get(ctx, "/cash_counts", nil)
				if err != nil {
					return "", err
				}
				counts, err := decodeObjects(data)
				if err != nil {
					return "", err
				}
				return compactJSON(filterByCreatedAt(counts, from, to))
			},
		},
	}
}

// nowFunc is the clock; tests replace it.
var nowFunc = time.Now

// defaultCashCountsDays is the window get_cash_counts uses without dates.
const defaultCashCountsDays = 30

// cashCountsRange resolves optional t1/t2 dates into [from, to) instants,
// using the toFudoTimestamp day convention. Missing t2 means tomorrow (so
// today is included); missing t1 means defaultCashCountsDays before t2.
func cashCountsRange(t1, t2 string, now time.Time) (time.Time, time.Time, error) {
	if t2 == "" {
		today := now.In(time.FixedZone("UTC-4", -4*60*60))
		t2 = today.AddDate(0, 0, 1).Format("2006-01-02")
	}
	to, err := parseFudoDay(t2)
	if err != nil {
		return time.Time{}, time.Time{}, err
	}
	if t1 == "" {
		t1 = to.AddDate(0, 0, -defaultCashCountsDays).Format("2006-01-02")
	}
	from, err := parseFudoDay(t1)
	if err != nil {
		return time.Time{}, time.Time{}, err
	}
	return from, to, nil
}

func parseFudoDay(date string) (time.Time, error) {
	ts, err := toFudoTimestamp(date)
	if err != nil {
		return time.Time{}, err
	}
	return time.Parse(time.RFC3339, ts)
}

// filterByCreatedAt keeps objects whose createdAt is in [from, to). Objects
// with a missing or unparsable createdAt are kept, never silently dropped.
func filterByCreatedAt(objs []map[string]any, from, to time.Time) []map[string]any {
	out := make([]map[string]any, 0, len(objs))
	for _, o := range objs {
		s, _ := o["createdAt"].(string)
		at, err := time.Parse(time.RFC3339, s)
		if err == nil && (at.Before(from) || !at.Before(to)) {
			continue
		}
		out = append(out, o)
	}
	return out
}
