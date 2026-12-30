package tools

import (
	"context"
	"errors"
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
		{"get_providers", "/v1alpha1/providers"},
		{"get_guests", "/v1alpha1/customers"},
		{"get_payment_types", "/v1alpha1/payment-methods"},
		{"get_product_categories", "/v1alpha1/product-categories"},
		{"get_ingredient_categories", "/v1alpha1/ingredient-categories"},
		{"get_combo_groups", "/combo_groups"},
		{"get_price_lists", "/price_lists"},
		{"get_kitchens", "/v1alpha1/kitchens"},
		{"get_rooms", "/rooms"},
		{"get_cash_registers", "/v1alpha1/cash-registers"},
		{"get_tables", "/tables"},
	}

	for _, tc := range cases {
		tc := tc
		t.Run(tc.toolName, func(t *testing.T) {
			var calledPaths []string
			mock := &mockClient{
				getFunc: func(ctx context.Context, path string, params url.Values) ([]byte, error) {
					calledPaths = append(calledPaths, path)
					if strings.HasPrefix(path, "/v1alpha1/") {
						return []byte(`{"data":[]}`), nil
					}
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
		"get_products":              `[{"active":true,"category":"JUGOS DEMO","id":326,"name":"PISCO ALTO","price":4200}]`,
		"get_ingredients":           `[{"category":"ENVASES DEMO","cost":12.5,"id":220,"name":"Caja demo","stock":4000}]`,
		"get_providers":             `[{"active":false,"currentAccountBalance":0,"id":2,"name":"OTRO PROVEEDOR DEMO"},{"active":true,"comment":"entrega los lunes","currentAccountBalance":250,"id":5,"name":"PROVEEDOR DEMO"}]`,
		"get_payment_types":         `[{"active":true,"id":1,"name":"Efectivo demo"},{"active":true,"id":4,"name":"Tarjeta demo"},{"active":false,"id":9,"name":"Vale demo"}]`,
		"get_rooms":                 `[{"active":true,"id":1,"name":"Principal"},{"active":true,"id":3,"name":"Servicio"}]`,
		"get_cash_registers":        `[{"active":true,"id":1,"name":"Caja demo"},{"active":true,"id":3,"name":"Terraza demo"}]`,
		"get_kitchens":              `[{"id":1,"name":"Cocina demo"},{"id":2,"name":"Barra demo"}]`,
		"get_product_categories":    `[{"id":5,"name":"PLATOS DEMO"},{"id":6,"name":"BEBIDAS DEMO"},{"id":38,"name":"JUGOS DEMO","parentId":6}]`,
		"get_ingredient_categories": `[{"id":7,"name":"SECOS DEMO"},{"id":20,"name":"ENVASES DEMO"}]`,
		"get_guests":                `[{"active":true,"address":"Calle Inventada 1","createdAt":"2026-05-01T11:00:00-04:00","currentAccountBalance":0,"discountPercentage":10,"email":"","fiscalNumber":"0-0","hasCurrentAccount":true,"id":12,"name":"Cliente Demo","paymentTypeId":4,"phone":"000"}]`,
	}
	defs := allDefs(newFixtureClient(t, nil))
	for tool, want := range cases {
		if got := callTool(t, defs, tool, map[string]any{}); got != want {
			t.Errorf("%s =\n%s\nwant\n%s", tool, got, want)
		}
	}
}

func TestReferentialTools_unknownCategoryKeepsID(t *testing.T) {
	client := newFixtureClient(t, map[string][]byte{"/v1alpha1/product-categories": []byte(`{"data":[]}`)})
	got := callTool(t, allDefs(client), "get_products", map[string]any{})
	if want := `[{"active":true,"id":326,"name":"PISCO ALTO","price":4200,"productCategoryId":38}]`; got != want {
		t.Errorf("get_products = %s, want %s", got, want)
	}
}

func TestReferentialTools_failedCategoriesDoNotBreakTheProducts(t *testing.T) {
	mock := &mockClient{getFunc: func(_ context.Context, path string, _ url.Values) ([]byte, error) {
		if path == "/products" {
			return fixture(t, "products"), nil
		}
		return nil, errors.New("boom")
	}}
	got := callTool(t, referentialDefs(mock, NewCatalog(mock, time.Hour)), "get_products", map[string]any{})
	if want := `{"data":[{"active":true,"id":326,"name":"PISCO ALTO","price":4200,"productCategoryId":38}],"note":"Names missing, ids shown instead: product_categories: boom"}`; got != want {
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

func TestReferentialTools_fullKeepsEveryField(t *testing.T) {
	got := callTool(t, allDefs(newFixtureClient(t, nil)), "get_payment_types", map[string]any{"full": true})
	if want := `{"active":true,"code":"cash","id":1,"name":"Efectivo demo","position":1}`; !strings.Contains(got, want) {
		t.Errorf("full = %s, want it to hold %s", got, want)
	}
}
