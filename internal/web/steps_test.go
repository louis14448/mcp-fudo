package web

import (
	"testing"
	"time"

	"github.com/louisbiancherin/mcp-fudo/internal/engine"
	"github.com/louisbiancherin/mcp-fudo/internal/tools"
)

func TestNewStep(t *testing.T) {
	for _, c := range []struct{ tool, args, title, detail string }{
		{"get_sales", "group_by=product,month product=tacos XL t1=2026-01-01 t2=2026-06-30", "Ventes, du 01/01/2026 au 30/06/2026", "group_by=product,month product=tacos XL"},
		{"get_tips_summary", "t1=2026-12-29 t2=2026-12-29", "Total des pourboires, le 29/12/2026", ""},
		{"get_products", "", "Produits", ""},
		// The text is cut at 200 characters: the end of the period may be lost.
		{"get_sales", "product=x t1=2026-01-01 t2=2026-0…", "Ventes", "product=x t1=2026-01-01 t2=2026-0…"},
		{"get_sales", "product=a t1=2020-01-01 b t1=2026-01-01 t2=2026-06-30", "Ventes", "product=a t1=2020-01-01 b t1=2026-01-01 t2=2026-06-30"},
		{"get_sales", "t1=2026-13-45 t2=2026-06-30", "Ventes", "t1=2026-13-45 t2=2026-06-30"},
		{"get_sales", "xt1=2026-01-01 t2=2026-06-30", "Ventes", "xt1=2026-01-01 t2=2026-06-30"},
		{"get_new", "a=b", "get_new", "a=b"},
	} {
		got := newStep(engine.Call{Tool: c.tool, Args: c.args}, 1500*time.Millisecond)
		if want := (step{Title: c.title, Detail: c.detail, AtMS: 1500}); got != want {
			t.Errorf("%s %q = %+v, want %+v", c.tool, c.args, got, want)
		}
	}
}

func TestToolNames_Complete(t *testing.T) {
	for _, d := range tools.All(nil) {
		if toolNames[d.Name] == "" {
			t.Errorf("%s has no French name", d.Name)
		}
	}
}
