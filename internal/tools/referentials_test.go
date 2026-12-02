package tools

import (
	"context"
	"net/url"
	"strings"
	"testing"
	"time"
)

func TestReferentialTools_callCorrectEndpoints(t *testing.T) {
	cases := []struct {
		toolName     string
		expectedPath string
	}{
		{"get_products", "/products"},
		{"get_ingredients", "/ingredients"},
		{"get_providers", "/providers"},
		{"get_guests", "/guests"},
		{"get_payment_types", "/payment_types"},
		{"get_product_categories", "/product_categories"},
		{"get_ingredient_categories", "/ingredient_categories"},
		{"get_combo_groups", "/combo_groups"},
		{"get_price_lists", "/price_lists"},
		{"get_kitchens", "/kitchens"},
		{"get_rooms", "/rooms"},
		{"get_cash_registers", "/cash_registers"},
		{"get_tables", "/tables"},
	}

	for _, tc := range cases {
		tc := tc
		t.Run(tc.toolName, func(t *testing.T) {
			var calledPaths []string
			mock := &mockClient{
				getFunc: func(ctx context.Context, path string, params url.Values) ([]byte, error) {
					calledPaths = append(calledPaths, path)
					return []byte(`{}`), nil
				},
			}
			defs := referentialDefs(mock, NewCatalog(mock, time.Hour))

			var found *Definition
			for i := range defs {
				if defs[i].Name == tc.toolName {
					found = &defs[i]
					break
				}
			}
			if found == nil {
				t.Fatalf("tool %q not found in referentialDefs", tc.toolName)
			}

			_, err := found.Handler(context.Background(), map[string]any{})
			if err != nil {
				t.Fatalf("Handler() error = %v", err)
			}
			if len(calledPaths) == 0 || calledPaths[0] != tc.expectedPath {
				t.Errorf("paths = %q, want first %q", calledPaths, tc.expectedPath)
			}
		})
	}
}

func TestReferentialTools_leanOutput(t *testing.T) {
	cases := map[string]string{
		"get_products":              `[{"active":true,"category":"BAR","id":326,"name":"PISCO ALTO","price":4200}]`,
		"get_ingredients":           `[{"category":"EMBALAJE","cost":49.98,"id":220,"name":"Papel Antigrasa","stock":4000}]`,
		"get_providers":             `[{"active":true,"comment":"PAPAS 11x11 / NUGGETS","currentAccountBalance":0,"id":5,"name":"DEL ORIGEN"}]`,
		"get_rooms":                 `[{"active":true,"id":1,"name":"Principal"},{"active":true,"id":3,"name":"Servicio"}]`,
		"get_kitchens":              `[{"id":1,"name":"Barra"},{"id":2,"name":"Cocina"},{"id":3,"name":"bar"}]`,
		"get_product_categories":    `[{"id":3,"name":"FRENCHTAKOS"},{"id":5,"name":"PROTEINAS","parentId":3},{"id":8,"name":"PICOTEO"},{"id":40,"name":"FRITOS","parentId":8}]`,
		"get_ingredient_categories": `[{"id":14,"name":"PROTEINAS"},{"id":15,"name":"EXTRA"},{"id":16,"name":"SALSA"},{"id":17,"name":"SUBINGREDIENTES"},{"id":18,"name":"ELEMENTOS TACOS"},{"id":19,"name":"POSTRE"},{"id":20,"name":"EMBALAJE"},{"id":21,"name":"BAR"},{"id":22,"name":"ASEO"},{"id":23,"name":"TABLAS"}]`,
	}
	// The products fixture's category 38 is not in the categories fixture.
	client := newFixtureClient(t, map[string][]byte{
		"/product_categories": []byte(`{"38":{"id":38,"name":"BAR"},"3":{"id":3,"name":"FRENCHTAKOS","parentId":null,"subcategories":[{"id":5,"name":"PROTEINAS","parentId":3}]},"8":{"id":8,"name":"PICOTEO","subcategories":[{"id":40,"name":"FRITOS","parentId":8}]},"40":{"id":40,"name":"FRITOS","parentId":8}}`),
	})
	defs := allDefs(client)
	for tool, want := range cases {
		if tool == "get_product_categories" {
			continue // uses the override above; checked with the plain fixture below
		}
		if got := callTool(t, defs, tool, map[string]any{}); got != want {
			t.Errorf("%s =\n%s\nwant\n%s", tool, got, want)
		}
	}
	plain := allDefs(newFixtureClient(t, nil))
	if got := callTool(t, plain, "get_product_categories", map[string]any{}); got != cases["get_product_categories"] {
		t.Errorf("get_product_categories =\n%s\nwant\n%s", got, cases["get_product_categories"])
	}
}

func TestReferentialTools_paymentTypes(t *testing.T) {
	got := callTool(t, allDefs(newFixtureClient(t, nil)), "get_payment_types", map[string]any{})
	if !strings.HasPrefix(got, `[{"active":true,"id":1,"name":"Efectivo"},{"active":true,"id":2,"name":"Cta. Cte."},{"active":false,"id":3,"name":"Tarj. Crédito"}`) {
		t.Errorf("get_payment_types = %s", got)
	}
}

func TestReferentialTools_unresolvedCategoryKeepsID(t *testing.T) {
	got := callTool(t, allDefs(newFixtureClient(t, nil)), "get_products", map[string]any{})
	if want := `[{"active":true,"id":326,"name":"PISCO ALTO","price":4200,"productCategoryId":38}]`; got != want {
		t.Errorf("get_products = %s, want %s", got, want)
	}
}

func TestReferentialTools_fullReturnsRaw(t *testing.T) {
	client := newFixtureClient(t, nil)
	defs := allDefs(client)
	for _, full := range []any{true, "true"} {
		got := callTool(t, defs, "get_products", map[string]any{"full": full})
		if got != string(fixture(t, "products")) {
			t.Errorf("full=%v did not return the raw response: %s", full, got)
		}
	}
	callTool(t, defs, "get_products", map[string]any{})
	if n := client.callCount("/products"); n != 1 {
		t.Errorf("/products fetched %d times, want 1 (cached)", n)
	}
}
