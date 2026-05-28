package tools

import (
	"context"
	"net/url"
	"testing"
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
			var calledPath string
			mock := &mockClient{
				getFunc: func(ctx context.Context, path string, params url.Values) ([]byte, error) {
					calledPath = path
					return []byte(`{}`), nil
				},
			}
			defs := referentialDefs(mock)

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
			if calledPath != tc.expectedPath {
				t.Errorf("path = %q, want %q", calledPath, tc.expectedPath)
			}
		})
	}
}
