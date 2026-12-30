package main

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/louisbiancherin/mcp-fudo/internal/tools"
)

func rpc(t *testing.T, limits tools.Limits, method, params string) string {
	t.Helper()
	defs := []tools.Definition{{
		Name: "echo", Description: "d", Params: []tools.Param{{Name: "t1", Required: true}},
		Handler: func(_ context.Context, p map[string]any) (string, error) { return "got " + p["t1"].(string), nil },
	}}
	s := newServer(defs, limits)
	msg := `{"jsonrpc":"2.0","id":1,"method":"` + method + `","params":` + params + `}`
	out, err := json.Marshal(s.HandleMessage(context.Background(), json.RawMessage(msg)))
	if err != nil {
		t.Fatal(err)
	}
	return string(out)
}

func TestNewServer_SizeAnnotationOnlyWithLimit(t *testing.T) {
	const annotation = `"_meta":{"anthropic/maxResultSizeChars":1000}`
	if got := rpc(t, tools.Limits{}, "tools/list", "{}"); strings.Contains(got, "_meta") || !strings.Contains(got, `"echo"`) {
		t.Errorf("without limits: %s", got)
	}
	if got := rpc(t, tools.Limits{MaxResultChars: 1000}, "tools/list", "{}"); !strings.Contains(got, annotation) {
		t.Errorf("with a size limit: %s", got)
	}
}

func TestNewServer_Call(t *testing.T) {
	const params = `{"name":"echo","arguments":{"t1":"x"}}`
	if got := rpc(t, tools.Limits{}, "tools/call", params); !strings.Contains(got, "got x") {
		t.Errorf("call: %s", got)
	}
	if got := rpc(t, tools.Limits{MaxResultChars: 2}, "tools/call", params); !strings.Contains(got, `"isError":true`) {
		t.Errorf("call above the size limit: %s", got)
	}
}
