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
func All(client fudo.FudoClient) []Definition {
	var defs []Definition
	defs = append(defs, salesDefs(client)...)
	defs = append(defs, stockDefs(client)...)
	defs = append(defs, cashDefs(client)...)
	defs = append(defs, tipsDefs(client)...)
	defs = append(defs, expensesDefs(client)...)
	defs = append(defs, referentialDefs(client)...)
	return defs
}
