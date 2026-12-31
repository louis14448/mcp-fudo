package tools

import (
	"context"
	"net/url"

	"github.com/louisbiancherin/mcp-fudo/internal/fudo"
)

// fullParam is the shared optional parameter that returns raw FUDO objects.
var fullParam = Param{Name: "full", Description: "true = tous les champs lus dans FUDO (défaut : champs essentiels)"}

// leanSpec describes the lean output of one cached referential.
type leanSpec struct {
	fields []string // fields copied as-is
	// Optional category resolution: categoryIDField is resolved through
	// categoryKind and written as "category" (raw id kept if unresolved).
	categoryIDField string
	categoryKind    string
}

var leanSpecs = map[string]leanSpec{
	kindProducts:             {fields: []string{"id", "name", "price", "active"}, categoryIDField: "productCategoryId", categoryKind: kindProductCategories},
	kindIngredients:          {fields: []string{"id", "name", "cost", "stock"}, categoryIDField: "ingredientCategoryId", categoryKind: kindIngredientCategories},
	kindProviders:            {fields: []string{"id", "name", "active", "comment", "currentAccountBalance"}},
	kindPaymentTypes:         {fields: []string{"id", "name", "active"}},
	kindProductCategories:    {fields: []string{"id", "name", "parentId"}},
	kindIngredientCategories: {fields: []string{"id", "name"}},
	kindKitchens:             {fields: []string{"id", "name"}},
	kindRooms:                {fields: []string{"id", "name", "active"}},
	kindCashRegisters:        {fields: []string{"id", "name", "active"}},
}

func referentialDefs(client fudo.FudoClient, cat *Catalog) []Definition {
	type entry struct {
		name        string
		description string
		kind        string // catalog kind: cached and lean; "" = raw passthrough
		path        string
		params      url.Values
	}

	entries := []entry{
		{"get_products", "Produits (actifs et inactifs) : id, nom, catégorie, prix, actif.", kindProducts, "", nil},
		{"get_ingredients", "Ingrédients : id, nom, catégorie, coût, stock.", kindIngredients, "", nil},
		{"get_providers", "Fournisseurs : id, nom, actif, commentaire, solde compte courant.", kindProviders, "", nil},
		{"get_payment_types", "Types de paiement (espèces, carte, Rappi, UberEats…) : id, nom, actif.", kindPaymentTypes, "", nil},
		{"get_product_categories", "Catégories et sous-catégories de produits : id, nom, parentId.", kindProductCategories, "", nil},
		{"get_ingredient_categories", "Catégories d'ingrédients (PROTEINAS, SALSA, EMBALAJE…).", kindIngredientCategories, "", nil},
		{"get_combo_groups", "Groupes de combos/modificateurs attachés aux produits (sauces, extras…).", "", "/combo_groups", nil},
		{"get_price_lists", "Listes de prix spéciales (happy hour, promos, tarifs livraison).", "", "/price_lists", url.Values{"a": {"-1"}}},
		{"get_kitchens", "Stations de préparation (Cocina, Barra, bar).", kindKitchens, "", nil},
		{"get_rooms", "Salles du restaurant (Principal, Servicio).", kindRooms, "", nil},
		{"get_cash_registers", "Caisses enregistreuses.", kindCashRegisters, "", nil},
		{"get_tables", "Tables physiques avec numéro, salle, position et vente en cours.", "", "/tables", nil},
	}

	defs := make([]Definition, len(entries))
	for i, e := range entries {
		e := e
		if e.kind == "" {
			defs[i] = Definition{
				Name:        e.name,
				Description: e.description,
				Handler: func(ctx context.Context, _ map[string]any) (string, error) {
					data, err := client.Get(ctx, e.path, e.params)
					if err != nil {
						return "", err
					}
					return string(data), nil
				},
			}
			continue
		}
		defs[i] = Definition{
			Name:        e.name,
			Description: e.description,
			Params:      []Param{fullParam},
			Handler: func(ctx context.Context, params map[string]any) (string, error) {
				if boolParam(params, "full") {
					data, err := cat.Raw(ctx, e.kind)
					if err != nil {
						return "", err
					}
					return string(data), nil
				}
				return leanReferential(ctx, cat, e.kind)
			},
		}
	}
	return append(defs, guestsDef(client))
}

// guestFields renames the /v1alpha1/customers fields to the ones of the old
// /guests route.
var guestFields = map[string]string{
	"vatNumber":           "fiscalNumber",
	"houseAccountEnabled": "hasCurrentAccount",
	"houseAccountBalance": "currentAccountBalance",
	"paymentMethodId":     "paymentTypeId",
}

func guestsDef(client fudo.FudoClient) Definition {
	return Definition{
		Name:        "get_guests",
		Description: "Liste des clients enregistrés avec adresse et remise.",
		Handler: func(ctx context.Context, _ map[string]any) (string, error) {
			doc, err := fetchV1List(ctx, client, v1Prefix+"/customers", url.Values{
				"fields[customer]": {"active,address,comment,createdAt,discountPercentage,email,fiscalAddress,houseAccountBalance,houseAccountEnabled,name,paymentMethod,phone,vatNumber"},
				"sort":             {"id"},
			})
			if err != nil {
				return "", err
			}
			return compactJSON(v1Objects(doc, guestFields))
		},
	}
}

// leanReferential encodes the cached referential of kind reduced to its lean
// fields, sorted by id.
func leanReferential(ctx context.Context, cat *Catalog, kind string) (string, error) {
	spec := leanSpecs[kind]
	items, err := cat.Items(ctx, kind)
	if err != nil {
		return "", err
	}
	lookup := nameLookup{cat: cat}
	var categories map[string]string
	if spec.categoryKind != "" {
		categories = lookup.names(ctx, spec.categoryKind)
	}
	out := make([]map[string]any, len(items))
	for i, it := range items {
		lean := pick(it, spec.fields...)
		if spec.categoryIDField != "" {
			setName(lean, "category", it[spec.categoryIDField], categories, spec.categoryIDField)
		}
		out[i] = lean
	}
	return lookup.output(out)
}
