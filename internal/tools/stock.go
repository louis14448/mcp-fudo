package tools

import (
	"context"
	"net/url"
	"sort"

	"github.com/louisbiancherin/mcp-fudo/internal/fudo"
)

func stockDefs(client fudo.FudoClient, cat *Catalog) []Definition {
	return []Definition{
		{
			Name:        "get_stock_movements",
			Description: "Mouvements de stock (ventes, ajustements, dépenses) avec noms produit/ingrédient et saleId. Fenêtre max recommandée : 1 semaine.",
			Params: []Param{
				{Name: "t1", Description: "Date début YYYY-MM-DD", Required: true},
				{Name: "t2", Description: "Date fin YYYY-MM-DD", Required: true},
				{Name: "summary", Description: "true = totaux par produit/ingrédient au lieu des mouvements"},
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
				data, err := client.Get(ctx, "/stock_movements", url.Values{"t1": {t1}, "t2": {t2}})
				if err != nil {
					return "", err
				}
				movements, err := decodeObjects(data)
				if err != nil {
					return "", err
				}
				products := cat.namesOrNil(ctx, kindProducts)
				ingredients := cat.namesOrNil(ctx, kindIngredients)
				if boolParam(params, "summary") {
					return compactJSON(summarizeStock(movements, products, ingredients))
				}
				out := make([]map[string]any, len(movements))
				for i, m := range movements {
					out[i] = leanStockMovement(m, products, ingredients)
				}
				return compactJSON(out)
			},
		},
	}
}

// leanStockMovement keeps the movement itself, replaces the embedded sale
// (and expense) with its id, and adds product/ingredient names.
func leanStockMovement(m map[string]any, products, ingredients map[string]string) map[string]any {
	out := pick(m, "id", "createdAt", "eventType", "delta", "resulting", "productId", "ingredientId", "reason", "comment")
	if n := products[idKey(m["productId"])]; n != "" {
		out["product"] = n
	}
	if n := ingredients[idKey(m["ingredientId"])]; n != "" {
		out["ingredient"] = n
	}
	if id := nestedID(m, "sale"); id != nil {
		out["saleId"] = id
	} else if id := m["saleId"]; id != nil {
		out["saleId"] = id
	}
	if id := nestedID(m, "expense"); id != nil {
		out["expenseId"] = id
	}
	return out
}

type stockTotal struct {
	idField   string
	id        any
	nameField string
	name      string
	count     int
	delta     float64
	byEvent   map[string]float64
}

// summarizeStock totals movements per ingredient (when set) or per product,
// most consumed first. Movements with neither id are grouped as "other".
func summarizeStock(movements []map[string]any, products, ingredients map[string]string) []map[string]any {
	totals := map[string]*stockTotal{}
	var order []string
	for _, m := range movements {
		var key string
		t := stockTotal{}
		switch {
		case m["ingredientId"] != nil:
			key = "i" + idKey(m["ingredientId"])
			t = stockTotal{idField: "ingredientId", id: m["ingredientId"], nameField: "ingredient", name: ingredients[idKey(m["ingredientId"])]}
		case m["productId"] != nil:
			key = "p" + idKey(m["productId"])
			t = stockTotal{idField: "productId", id: m["productId"], nameField: "product", name: products[idKey(m["productId"])]}
		default:
			key = "other"
			t = stockTotal{nameField: "other"}
		}
		tot, ok := totals[key]
		if !ok {
			t.byEvent = map[string]float64{}
			tot = &t
			totals[key] = tot
			order = append(order, key)
		}
		delta, _ := m["delta"].(float64)
		event, _ := m["eventType"].(string)
		if event == "" {
			event = "unknown"
		}
		tot.count++
		tot.delta += delta
		tot.byEvent[event] += delta
	}

	sort.SliceStable(order, func(i, j int) bool {
		return totals[order[i]].delta < totals[order[j]].delta
	})
	out := make([]map[string]any, 0, len(order))
	for _, k := range order {
		t := totals[k]
		row := map[string]any{"movements": t.count, "delta": round4(t.delta)}
		if t.id != nil {
			row[t.idField] = t.id
		}
		if t.name != "" {
			row[t.nameField] = t.name
		} else if t.id == nil {
			row["other"] = true
		}
		byEvent := make(map[string]any, len(t.byEvent))
		for ev, d := range t.byEvent {
			byEvent[ev] = round4(d)
		}
		row["byEvent"] = byEvent
		out = append(out, row)
	}
	return out
}
