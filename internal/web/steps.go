package web

import (
	"regexp"
	"strings"
	"time"

	"github.com/louisbiancherin/mcp-fudo/internal/engine"
)

// step is one data call of the run, as the page shows it.
type step struct {
	Title  string `json:"title"`
	Detail string `json:"detail"`
	AtMS   int64  `json:"at_ms"` // since the start of the run
}

var toolNames = map[string]string{
	"get_cash_counts":           "Comptages de caisse",
	"get_cash_movements":        "Mouvements de caisse",
	"get_cash_registers":        "Caisses",
	"get_combo_groups":          "Groupes de menus",
	"get_expenses":              "Dépenses",
	"get_expenses_summary":      "Résumé des dépenses",
	"get_guests":                "Clients",
	"get_ingredient_categories": "Catégories d'ingrédients",
	"get_ingredients":           "Ingrédients",
	"get_kitchens":              "Cuisines",
	"get_payment_types":         "Moyens de paiement",
	"get_price_lists":           "Listes de prix",
	"get_product_categories":    "Catégories de produits",
	"get_products":              "Produits",
	"get_providers":             "Fournisseurs",
	"get_rooms":                 "Salles",
	"get_sales":                 "Ventes",
	"get_sales_summary":         "Résumé des ventes",
	"get_stock_movements":       "Mouvements de stock",
	"get_tables":                "Tables",
	"get_tips":                  "Pourboires",
	"get_tips_summary":          "Total des pourboires",
}

func newStep(c engine.Call, at time.Duration) step {
	s := step{Title: toolNames[c.Tool], Detail: c.Args, AtMS: at.Milliseconds()}
	if s.Title == "" {
		s.Title = c.Tool
	}
	if period, rest, ok := cutPeriod(c.Args); ok {
		s.Title, s.Detail = s.Title+", "+period, rest
	}
	return s
}

// The engine gives the arguments as one text, sorted by name and cut when it
// is long. The dates are its last words, unless they were cut.
var periodArgs = regexp.MustCompile(`(?:^| )t1=(\d{4}-\d{2}-\d{2}) t2=(\d{4}-\d{2}-\d{2})$`)

// cutPeriod takes the period out of args. ok is false when there is a doubt.
func cutPeriod(args string) (period, rest string, ok bool) {
	m := periodArgs.FindStringSubmatchIndex(args)
	if m == nil {
		return "", "", false
	}
	rest = args[:m[0]]
	from, err1 := time.Parse(time.DateOnly, args[m[2]:m[3]])
	to, err2 := time.Parse(time.DateOnly, args[m[4]:m[5]])
	if err1 != nil || err2 != nil || strings.Contains(" "+rest, " t1=") {
		return "", "", false
	}
	const day = "02/01/2006"
	if from.Equal(to) {
		return "le " + from.Format(day), rest, true
	}
	return "du " + from.Format(day) + " au " + to.Format(day), rest, true
}
