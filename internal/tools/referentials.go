package tools

import (
	"context"
	"net/url"

	"github.com/louisbiancherin/mcp-fudo/internal/fudo"
)

func referentialDefs(client fudo.FudoClient) []Definition {
	type entry struct {
		name        string
		description string
		path        string
		params      url.Values
	}

	entries := []entry{
		{"get_products", "Catalogue complet des produits avec recettes et combos (actifs et inactifs).", "/products", url.Values{"a": {"-1"}}},
		{"get_ingredients", "Liste des ingrédients avec coûts, stocks et proportions dans les produits.", "/ingredients", nil},
		{"get_providers", "Liste des fournisseurs avec coordonnées et solde compte courant.", "/providers", nil},
		{"get_guests", "Liste des clients enregistrés avec adresse et remise.", "/guests", nil},
		{"get_payment_types", "Types de paiement disponibles (espèces, carte, Rappi, UberEats…).", "/payment_types", nil},
		{"get_product_categories", "Catégories de produits avec sous-catégories, cuisine et paramètres menu en ligne.", "/product_categories", nil},
		{"get_ingredient_categories", "Catégories d'ingrédients (PROTEINAS, SALSA, EMBALAJE…).", "/ingredient_categories", nil},
		{"get_combo_groups", "Groupes de combos/modificateurs attachés aux produits (sauces, extras…).", "/combo_groups", nil},
		{"get_price_lists", "Listes de prix spéciales (happy hour, promos, tarifs livraison).", "/price_lists", url.Values{"a": {"-1"}}},
		{"get_kitchens", "Stations de préparation (Cocina, Barra, bar).", "/kitchens", nil},
		{"get_rooms", "Salles du restaurant (Principal, Servicio).", "/rooms", nil},
		{"get_cash_registers", "Caisses enregistreuses.", "/cash_registers", nil},
		{"get_tables", "Tables physiques avec numéro, salle, position et vente en cours.", "/tables", nil},
	}

	defs := make([]Definition, len(entries))
	for i, e := range entries {
		e := e
		defs[i] = Definition{
			Name:        e.name,
			Description: e.description,
			Params:      nil,
			Handler: func(ctx context.Context, _ map[string]any) (string, error) {
				data, err := client.Get(ctx, e.path, e.params)
				if err != nil {
					return "", err
				}
				return string(data), nil
			},
		}
	}
	return defs
}
