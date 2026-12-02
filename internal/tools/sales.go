package tools

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"strconv"
	"time"

	"github.com/louisbiancherin/mcp-fudo/internal/fudo"
)

// salesPageSize is the fixed number of sales FUDO returns per /sales page.
const salesPageSize = 30

// maxSalesPages guards against an endless loop if FUDO ignores the page parameter.
const maxSalesPages = 1000

// rateLimitBackoff lists the waits before each retry after a rate-limit error.
var rateLimitBackoff = []time.Duration{5 * time.Second, 15 * time.Second, 30 * time.Second, 60 * time.Second}

// getWithRetry calls client.Get and retries with backoff on fudo.ErrRateLimit.
func getWithRetry(ctx context.Context, client fudo.FudoClient, path string, params url.Values) ([]byte, error) {
	for attempt := 0; ; attempt++ {
		data, err := client.Get(ctx, path, params)
		if !errors.Is(err, fudo.ErrRateLimit) || attempt >= len(rateLimitBackoff) {
			return data, err
		}
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-time.After(rateLimitBackoff[attempt]):
		}
	}
}

// getAllSales fetches every page of /sales for the interval and merges them
// into a single JSON object indexed by sale id.
func getAllSales(ctx context.Context, client fudo.FudoClient, t1, t2 string) (string, error) {
	all := map[string]json.RawMessage{}
	for page := 1; page <= maxSalesPages; page++ {
		data, err := getWithRetry(ctx, client, "/sales", url.Values{
			"dc": {"0"}, "t1": {t1}, "t2": {t2}, "page": {strconv.Itoa(page)},
		})
		if err != nil {
			return "", err
		}
		var sales map[string]json.RawMessage
		if err := json.Unmarshal(data, &sales); err != nil {
			return "", fmt.Errorf("parse /sales page %d: %w", page, err)
		}
		added := 0
		for id, s := range sales {
			if _, seen := all[id]; !seen {
				all[id] = s
				added++
			}
		}
		if len(sales) < salesPageSize || added == 0 {
			break
		}
	}
	out, err := json.Marshal(all)
	if err != nil {
		return "", err
	}
	return string(out), nil
}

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
				return getAllSales(ctx, client, t1, t2)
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
