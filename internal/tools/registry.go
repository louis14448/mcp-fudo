package tools

import (
	"context"

	"github.com/louisbiancherin/mcp-fudo/internal/fudo"
)

type Definition struct {
	Name        string
	Description string
	Params      []Param
	Handler     func(ctx context.Context, params map[string]any) (string, error)
}

type Param struct {
	Name        string
	Description string
	Required    bool
}

// All returns every tool definition, with handlers closed over client.
// Referential tools and name resolution share one Catalog cache.
func All(client fudo.FudoClient) []Definition {
	cat := NewCatalog(client, DefaultCatalogTTL)
	var defs []Definition
	defs = append(defs, salesDefs(client, cat)...)
	defs = append(defs, stockDefs(client, cat)...)
	defs = append(defs, cashDefs(client, cat)...)
	defs = append(defs, tipsDefs(client, cat)...)
	defs = append(defs, expensesDefs(client)...)
	defs = append(defs, referentialDefs(client, cat)...)
	return defs
}
