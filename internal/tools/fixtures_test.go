package tools

import (
	"context"
	"encoding/json"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

// fixture reads testdata/<name>.json (compact copies of the examples in
// FUDO_API_ENDPOINTS.md).
func fixture(t testing.TB, name string) []byte {
	t.Helper()
	data, err := os.ReadFile(filepath.Join("testdata", name+".json"))
	if err != nil {
		t.Fatalf("read fixture %s: %v", name, err)
	}
	return []byte(strings.TrimSpace(string(data)))
}

// fixtureClient serves each FUDO path from a fixture file (path "/foo_bar"
// -> testdata/foo_bar.json) unless overrides has the path. It records calls.
type fixtureClient struct {
	t         testing.TB
	overrides map[string][]byte

	mu     sync.Mutex
	calls  map[string]int
	params map[string]url.Values
}

func newFixtureClient(t testing.TB, overrides map[string][]byte) *fixtureClient {
	return &fixtureClient{t: t, overrides: overrides, calls: map[string]int{}, params: map[string]url.Values{}}
}

func (f *fixtureClient) Get(_ context.Context, path string, params url.Values) ([]byte, error) {
	f.mu.Lock()
	f.calls[path]++
	f.params[path] = params
	f.mu.Unlock()
	if data, ok := f.overrides[path]; ok {
		return data, nil
	}
	return fixture(f.t, strings.TrimPrefix(path, "/")), nil
}

func (f *fixtureClient) Post(context.Context, string, any) ([]byte, error) {
	return nil, fmt.Errorf("unexpected POST")
}

func (f *fixtureClient) callCount(path string) int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.calls[path]
}

// productsWith404 is the products fixture plus product 404, which the stock
// movements fixture references, so name resolution can be exercised.
func productsWith404(t testing.TB) []byte {
	t.Helper()
	var products map[string]any
	if err := json.Unmarshal(fixture(t, "products"), &products); err != nil {
		t.Fatal(err)
	}
	products["404"] = map[string]any{"id": 404, "name": "COCA COLA", "price": 1500.0, "productCategoryId": 27, "active": true}
	data, err := json.Marshal(products)
	if err != nil {
		t.Fatal(err)
	}
	return data
}

func callTool(t *testing.T, defs []Definition, name string, params map[string]any) string {
	t.Helper()
	def := findDef(defs, name)
	if def == nil {
		t.Fatalf("tool %q not found", name)
	}
	out, err := def.Handler(context.Background(), params)
	if err != nil {
		t.Fatalf("%s: %v", name, err)
	}
	return out
}

func allDefs(client *fixtureClient) []Definition {
	cat := NewCatalog(client, time.Hour)
	var defs []Definition
	defs = append(defs, salesDefs(client, cat)...)
	defs = append(defs, stockDefs(client, cat)...)
	defs = append(defs, cashDefs(client, cat)...)
	defs = append(defs, tipsDefs(client, cat)...)
	defs = append(defs, referentialDefs(client, cat)...)
	return defs
}
