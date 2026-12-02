package tools

import (
	"fmt"
	"strings"
	"testing"
	"time"
)

// TestOutputSize measures tool output bytes before (raw FUDO JSON, compact)
// and after (lean output) on the fixtures. Run with -v to print the table.
// It guards the token savings of the detailed tools.
func TestOutputSize(t *testing.T) {
	withNow(t, time.Date(2026, 6, 1, 12, 0, 0, 0, time.UTC))
	cases := []struct {
		tool, fixture string
		params        map[string]any
		minCut        float64 // required reduction, 0 = measured only
	}{
		{"get_sales", "v1alpha1/sales", map[string]any{"t1": "2026-11-26", "t2": "2026-11-26"}, 0.80},
		{"get_stock_movements", "stock_movements", map[string]any{"t1": "2026-05-27", "t2": "2026-05-28"}, 0.70},
		{"get_tips", "tips", map[string]any{"t1": "2026-05-27", "t2": "2026-05-28"}, 0.70},
		{"get_cash_counts", "cash_counts", map[string]any{}, 0},
		{"get_products", "products", map[string]any{}, 0},
		{"get_ingredients", "ingredients", map[string]any{}, 0},
		{"get_providers", "providers", map[string]any{}, 0},
		{"get_payment_types", "payment_types", map[string]any{}, 0},
		{"get_product_categories", "product_categories", map[string]any{}, 0},
	}
	var table strings.Builder
	table.WriteString("| tool | before (bytes) | after (bytes) | cut |\n| --- | ---: | ---: | ---: |\n")
	for _, tc := range cases {
		client := newFixtureClient(t, map[string][]byte{"/products": productsWith404(t)})
		before := len(fixture(t, tc.fixture))
		if tc.fixture == "products" {
			before = len(productsWith404(t))
		}
		after := len(callTool(t, allDefs(client), tc.tool, tc.params))
		cut := 1 - float64(after)/float64(before)
		fmt.Fprintf(&table, "| %s | %d | %d | %.0f%% |\n", tc.tool, before, after, cut*100)
		if cut < tc.minCut {
			t.Errorf("%s: cut %.0f%%, want at least %.0f%%", tc.tool, cut*100, tc.minCut*100)
		}
	}
	t.Log("\n" + table.String())
}
