# MCP-FUDO Go — Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** Build a Go MCP server + OpenRouter agent that expose the FUDO restaurant POS API as callable tools for Claude and OpenRouter LLMs.

**Architecture:** Two binaries (`cmd/server` for MCP stdio, `cmd/agent` for OpenAI-format loop) share a `FudoClient` HTTP client and tool handlers defined in `internal/tools/`. A `Definition` registry centralises tool schemas so both binaries consume the same descriptions with zero duplication.

**Tech Stack:** Go 1.22+, `github.com/mark3labs/mcp-go`, `gopkg.in/yaml.v3`, stdlib `net/http`, `log/slog`, `encoding/json`.

---

## File Map

| File | Responsibility |
|------|---------------|
| `go.mod` | Module declaration + dependencies |
| `.gitignore` | Exclude `config.yml`, binaries |
| `config.example.yml` | Versioned template with empty values |
| `internal/config/config.go` | Parse `config.yml` → typed `Config` struct |
| `internal/fudo/client.go` | `FudoClient` interface + HTTP implementation with JWT auth |
| `internal/tools/registry.go` | `Definition`, `Param` types + `All(client)` aggregator |
| `internal/tools/helpers.go` | `toFudoTimestamp`, `stringParam`, `resolveJSONAPI`, JSON:API types |
| `internal/tools/referentials.go` | 13 reference-data tools (products, ingredients, tables…) |
| `internal/tools/sales.go` | `get_sales`, `get_sales_summary` |
| `internal/tools/stock.go` | `get_stock_movements` |
| `internal/tools/cash.go` | `get_cash_movements`, `get_cash_counts` |
| `internal/tools/tips.go` | `get_tips`, `get_tips_summary` |
| `internal/tools/expenses.go` | `get_expenses` (auto-pagination), `get_expenses_summary` |
| `internal/tools/mock_client_test.go` | Shared `mockClient` for all tool tests |
| `cmd/server/main.go` | MCP stdio binary |
| `cmd/agent/main.go` | OpenRouter conversational agent |

---

## Task 1: Bootstrap — module, config files, directory structure

**Files:**
- Create: `go.mod`
- Create: `.gitignore`
- Create: `config.example.yml`
- Create: `config.yml` (local only, gitignored)

- [ ] **Step 1: Initialise the Go module**

```bash
cd /home/louis/Documents/mcp-fudo
go mod init github.com/louisbiancherin/mcp-fudo
```

Expected: `go.mod` created with `module github.com/louisbiancherin/mcp-fudo` and `go 1.22`

- [ ] **Step 2: Add dependencies**

```bash
go get github.com/mark3labs/mcp-go@latest
go get gopkg.in/yaml.v3
```

Expected: `go.sum` created, dependencies appear in `go.mod`

- [ ] **Step 3: Create `.gitignore`**

```
config.yml
*.token
/server
/agent
```

- [ ] **Step 4: Create `config.example.yml`**

```yaml
fudo:
  login: admin@autenticofrenchtacos
  password: ""
  base_url: https://api.fu.do

http:
  timeout_seconds: 30
  max_retries: 3

agent:
  openrouter_api_key: ""
  model: "qwen/qwen3-235b-a22b:free"

log_level: info
```

- [ ] **Step 5: Create `config.yml`** with your real credentials (gitignored)

Copy `config.example.yml` → `config.yml` and fill in `password` and `openrouter_api_key`.

- [ ] **Step 6: Create directory structure**

```bash
mkdir -p internal/config internal/fudo internal/tools cmd/server cmd/agent
```

- [ ] **Step 7: Commit**

```bash
git add go.mod go.sum .gitignore config.example.yml
git commit -m "chore: bootstrap Go module with dependencies"
```

---

## Task 2: Config package

**Files:**
- Create: `internal/config/config.go`
- Create: `internal/config/config_test.go`

- [ ] **Step 1: Write the failing test**

```go
// internal/config/config_test.go
package config

import (
	"os"
	"path/filepath"
	"testing"
)

func TestLoad(t *testing.T) {
	dir := t.TempDir()
	content := `
fudo:
  login: test@example.com
  password: "secret"
  base_url: https://api.fu.do
http:
  timeout_seconds: 30
  max_retries: 3
agent:
  openrouter_api_key: "key123"
  model: "qwen/qwen3-235b-a22b:free"
log_level: info
`
	path := filepath.Join(dir, "config.yml")
	if err := os.WriteFile(path, []byte(content), 0600); err != nil {
		t.Fatal(err)
	}

	cfg, err := Load(path)
	if err != nil {
		t.Fatalf("Load() error = %v", err)
	}
	if cfg.Fudo.Login != "test@example.com" {
		t.Errorf("Login = %q, want test@example.com", cfg.Fudo.Login)
	}
	if cfg.HTTP.TimeoutSeconds != 30 {
		t.Errorf("TimeoutSeconds = %d, want 30", cfg.HTTP.TimeoutSeconds)
	}
	if cfg.Agent.Model != "qwen/qwen3-235b-a22b:free" {
		t.Errorf("Model = %q, want qwen/qwen3-235b-a22b:free", cfg.Agent.Model)
	}
	if cfg.LogLevel != "info" {
		t.Errorf("LogLevel = %q, want info", cfg.LogLevel)
	}
}

func TestLoad_MissingFile(t *testing.T) {
	_, err := Load("/nonexistent/config.yml")
	if err == nil {
		t.Error("expected error for missing file, got nil")
	}
}
```

- [ ] **Step 2: Run test to verify it fails**

```bash
go test ./internal/config/... -v
```

Expected: FAIL — `Load` undefined

- [ ] **Step 3: Implement `internal/config/config.go`**

```go
package config

import (
	"os"

	"gopkg.in/yaml.v3"
)

type Config struct {
	Fudo     FudoConfig  `yaml:"fudo"`
	HTTP     HTTPConfig  `yaml:"http"`
	Agent    AgentConfig `yaml:"agent"`
	LogLevel string      `yaml:"log_level"`
}

type FudoConfig struct {
	Login    string `yaml:"login"`
	Password string `yaml:"password"`
	BaseURL  string `yaml:"base_url"`
}

type HTTPConfig struct {
	TimeoutSeconds int `yaml:"timeout_seconds"`
	MaxRetries     int `yaml:"max_retries"`
}

type AgentConfig struct {
	OpenRouterAPIKey string `yaml:"openrouter_api_key"`
	Model            string `yaml:"model"`
}

func Load(path string) (*Config, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	var cfg Config
	if err := yaml.Unmarshal(data, &cfg); err != nil {
		return nil, err
	}
	return &cfg, nil
}
```

- [ ] **Step 4: Run test to verify it passes**

```bash
go test ./internal/config/... -v
```

Expected: PASS

- [ ] **Step 5: Commit**

```bash
git add internal/config/
git commit -m "feat: add config package"
```

---

## Task 3: FudoClient

**Files:**
- Create: `internal/fudo/client.go`
- Create: `internal/fudo/client_test.go`

- [ ] **Step 1: Write the failing tests**

```go
// internal/fudo/client_test.go
package fudo

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"testing"
	"time"
)

// testServer creates a mock FUDO server. authToken is the token it issues.
// handlers maps path → handler func. If the Authorization header doesn't match,
// it returns 401.
func testServer(t *testing.T, token string, paths map[string]http.HandlerFunc) *httptest.Server {
	t.Helper()
	return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/authenticate" {
			json.NewEncoder(w).Encode(map[string]string{"token": token})
			return
		}
		if r.Header.Get("Authorization") != "Bearer "+token {
			http.Error(w, "unauthorized", http.StatusUnauthorized)
			return
		}
		if h, ok := paths[r.URL.Path]; ok {
			h(w, r)
			return
		}
		http.NotFound(w, r)
	}))
}

func TestClient_Get_authenticatesOnFirstCall(t *testing.T) {
	srv := testServer(t, "tok1", map[string]http.HandlerFunc{
		"/sales": func(w http.ResponseWriter, r *http.Request) {
			json.NewEncoder(w).Encode(map[string]string{"ok": "true"})
		},
	})
	defer srv.Close()

	c := New(srv.URL, "user", "pass", 5*time.Second)
	data, err := c.Get(context.Background(), "/sales", url.Values{})
	if err != nil {
		t.Fatalf("Get() error = %v", err)
	}
	if len(data) == 0 {
		t.Error("expected non-empty response")
	}
}

func TestClient_Get_reAuthOn401(t *testing.T) {
	calls := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/authenticate":
			json.NewEncoder(w).Encode(map[string]string{"token": "new-tok"})
		case "/data":
			calls++
			if r.Header.Get("Authorization") == "Bearer expired-tok" {
				http.Error(w, "unauthorized", http.StatusUnauthorized)
				return
			}
			json.NewEncoder(w).Encode(map[string]string{"ok": "true"})
		}
	}))
	defer srv.Close()

	c := New(srv.URL, "user", "pass", 5*time.Second)
	c.token = "expired-tok"

	_, err := c.Get(context.Background(), "/data", nil)
	if err != nil {
		t.Fatalf("Get() error = %v", err)
	}
	if calls != 2 {
		t.Errorf("expected 2 calls to /data (expired + retry), got %d", calls)
	}
}

func TestClient_Post(t *testing.T) {
	var received map[string]any
	srv := testServer(t, "tok", map[string]http.HandlerFunc{
		"/v1alpha1/expenses/summaries": func(w http.ResponseWriter, r *http.Request) {
			json.NewDecoder(r.Body).Decode(&received)
			json.NewEncoder(w).Encode(map[string]string{"result": "ok"})
		},
	})
	defer srv.Close()

	c := New(srv.URL, "user", "pass", 5*time.Second)
	body := map[string]any{"data": map[string]string{"type": "ExpensesSummary"}}
	_, err := c.Post(context.Background(), "/v1alpha1/expenses/summaries", body)
	if err != nil {
		t.Fatalf("Post() error = %v", err)
	}
	if received["data"] == nil {
		t.Error("expected server to receive POST body")
	}
}
```

- [ ] **Step 2: Run test to verify it fails**

```bash
go test ./internal/fudo/... -v
```

Expected: FAIL — `New` undefined

- [ ] **Step 3: Implement `internal/fudo/client.go`**

```go
package fudo

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"sync"
	"time"
)

var (
	ErrUnauthorized = errors.New("fudo: unauthorized")
	ErrNotFound     = errors.New("fudo: not found")
	ErrRateLimit    = errors.New("fudo: rate limit")
)

type FudoClient interface {
	Get(ctx context.Context, path string, params url.Values) ([]byte, error)
	Post(ctx context.Context, path string, body any) ([]byte, error)
}

type Client struct {
	baseURL    string
	login      string
	password   string
	httpClient *http.Client
	token      string
	mu         sync.Mutex
}

func New(baseURL, login, password string, timeout time.Duration) *Client {
	return &Client{
		baseURL:    baseURL,
		login:      login,
		password:   password,
		httpClient: &http.Client{Timeout: timeout},
	}
}

func (c *Client) authenticate(ctx context.Context) error {
	body, _ := json.Marshal(map[string]string{"login": c.login, "password": c.password})
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.baseURL+"/authenticate", bytes.NewReader(body))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := c.httpClient.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("fudo: authenticate returned %d", resp.StatusCode)
	}
	var result struct {
		Token string `json:"token"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&result); err != nil {
		return err
	}
	c.mu.Lock()
	c.token = result.Token
	c.mu.Unlock()
	return nil
}

func (c *Client) Get(ctx context.Context, path string, params url.Values) ([]byte, error) {
	return c.do(ctx, http.MethodGet, path, params, nil, true)
}

func (c *Client) Post(ctx context.Context, path string, body any) ([]byte, error) {
	return c.do(ctx, http.MethodPost, path, nil, body, true)
}

func (c *Client) do(ctx context.Context, method, path string, params url.Values, body any, retry bool) ([]byte, error) {
	c.mu.Lock()
	token := c.token
	c.mu.Unlock()

	if token == "" {
		if err := c.authenticate(ctx); err != nil {
			return nil, err
		}
		c.mu.Lock()
		token = c.token
		c.mu.Unlock()
	}

	u := c.baseURL + path
	if len(params) > 0 {
		u += "?" + params.Encode()
	}

	var bodyReader io.Reader
	if body != nil {
		b, err := json.Marshal(body)
		if err != nil {
			return nil, err
		}
		bodyReader = bytes.NewReader(b)
	}

	req, err := http.NewRequestWithContext(ctx, method, u, bodyReader)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Authorization", "Bearer "+token)
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}

	resp, err := c.httpClient.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()

	switch resp.StatusCode {
	case http.StatusUnauthorized:
		if retry {
			c.mu.Lock()
			c.token = ""
			c.mu.Unlock()
			return c.do(ctx, method, path, params, body, false)
		}
		return nil, ErrUnauthorized
	case http.StatusNotFound:
		return nil, ErrNotFound
	case http.StatusTooManyRequests:
		return nil, ErrRateLimit
	}
	if resp.StatusCode >= 400 {
		return nil, fmt.Errorf("fudo: HTTP %d", resp.StatusCode)
	}

	return io.ReadAll(resp.Body)
}
```

- [ ] **Step 4: Run test to verify it passes**

```bash
go test ./internal/fudo/... -v
```

Expected: PASS (3 tests)

- [ ] **Step 5: Commit**

```bash
git add internal/fudo/
git commit -m "feat: add FudoClient with JWT auth and auto-retry on 401"
```

---

## Task 4: Tool registry & helpers

**Files:**
- Create: `internal/tools/registry.go`
- Create: `internal/tools/helpers.go`
- Create: `internal/tools/helpers_test.go`
- Create: `internal/tools/mock_client_test.go`

- [ ] **Step 1: Write failing tests for helpers**

```go
// internal/tools/helpers_test.go
package tools

import (
	"testing"
)

func TestToFudoTimestamp(t *testing.T) {
	tests := []struct {
		input   string
		want    string
		wantErr bool
	}{
		{"2026-05-01", "2026-05-01T04:00:00.000Z", false},
		{"2026-12-31", "2026-12-31T04:00:00.000Z", false},
		{"invalid", "", true},
		{"2026-13-01", "", true},
	}
	for _, tc := range tests {
		got, err := toFudoTimestamp(tc.input)
		if (err != nil) != tc.wantErr {
			t.Errorf("toFudoTimestamp(%q) error = %v, wantErr %v", tc.input, err, tc.wantErr)
			continue
		}
		if got != tc.want {
			t.Errorf("toFudoTimestamp(%q) = %q, want %q", tc.input, got, tc.want)
		}
	}
}

func TestStringParam(t *testing.T) {
	params := map[string]any{"key": "value", "num": 42}
	if got := stringParam(params, "key"); got != "value" {
		t.Errorf("stringParam key = %q, want value", got)
	}
	if got := stringParam(params, "missing"); got != "" {
		t.Errorf("stringParam missing = %q, want empty", got)
	}
	if got := stringParam(params, "num"); got != "" {
		t.Errorf("stringParam num = %q, want empty (not a string)", got)
	}
}

func TestResolveJSONAPI(t *testing.T) {
	doc := jsonAPIDoc{
		Data: []jsonAPIResource{
			{
				Type: "Expense",
				ID:   "1",
				Attributes: map[string]any{"amount": 100.0},
				Relationships: map[string]jsonAPIRelation{
					"provider": {Data: map[string]any{"type": "Provider", "id": "5"}},
				},
			},
		},
		Included: []jsonAPIResource{
			{Type: "Provider", ID: "5", Attributes: map[string]any{"name": "DEL ORIGEN"}},
		},
	}

	result := resolveJSONAPI(doc)
	if len(result) != 1 {
		t.Fatalf("expected 1 item, got %d", len(result))
	}
	item := result[0]
	if item["amount"] != 100.0 {
		t.Errorf("amount = %v, want 100.0", item["amount"])
	}
	provider, ok := item["provider"].(map[string]any)
	if !ok {
		t.Fatalf("provider not resolved, got %T", item["provider"])
	}
	if provider["name"] != "DEL ORIGEN" {
		t.Errorf("provider.name = %v, want DEL ORIGEN", provider["name"])
	}
}
```

- [ ] **Step 2: Run test to verify it fails**

```bash
go test ./internal/tools/... -v -run "TestToFudoTimestamp|TestStringParam|TestResolveJSONAPI"
```

Expected: FAIL — functions undefined

- [ ] **Step 3: Create `internal/tools/registry.go`**

```go
package tools

import "github.com/louisbiancherin/mcp-fudo/internal/fudo"

// Definition describes a single MCP/OpenAI tool: its schema and handler.
type Definition struct {
	Name        string
	Description string
	Params      []Param
	Handler     func(ctx interface{ Done() <-chan struct{} }, params map[string]any) (string, error)
}
```

Wait — use proper context import:

```go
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
```

- [ ] **Step 4: Create `internal/tools/helpers.go`**

```go
package tools

import (
	"fmt"
	"time"
)

func toFudoTimestamp(date string) (string, error) {
	if _, err := time.Parse("2006-01-02", date); err != nil {
		return "", fmt.Errorf("invalid date %q: expected YYYY-MM-DD", date)
	}
	return date + "T04:00:00.000Z", nil
}

func stringParam(params map[string]any, key string) string {
	v, _ := params[key].(string)
	return v
}

// resolveJSONAPI flattens JSON:API relationships into each data item.
func resolveJSONAPI(doc jsonAPIDoc) []map[string]any {
	lookup := make(map[string]map[string]any, len(doc.Included))
	for _, inc := range doc.Included {
		lookup[inc.Type+":"+inc.ID] = inc.Attributes
	}

	result := make([]map[string]any, len(doc.Data))
	for i, item := range doc.Data {
		flat := make(map[string]any, len(item.Attributes)+len(item.Relationships)+1)
		flat["id"] = item.ID
		for k, v := range item.Attributes {
			flat[k] = v
		}
		for relName, rel := range item.Relationships {
			if relData, ok := rel.Data.(map[string]any); ok {
				t, _ := relData["type"].(string)
				id, _ := relData["id"].(string)
				if attrs, found := lookup[t+":"+id]; found {
					flat[relName] = attrs
				}
			}
		}
		result[i] = flat
	}
	return result
}

// JSON:API wire types — used only within this package.
type jsonAPIDoc struct {
	Data     []jsonAPIResource `json:"data"`
	Included []jsonAPIResource `json:"included"`
	Meta     struct {
		Total int `json:"total"`
		Page  int `json:"page"`
		Size  int `json:"size"`
	} `json:"meta"`
}

type jsonAPIResource struct {
	Type          string                     `json:"type"`
	ID            string                     `json:"id"`
	Attributes    map[string]any             `json:"attributes"`
	Relationships map[string]jsonAPIRelation `json:"relationships"`
}

type jsonAPIRelation struct {
	Data any `json:"data"`
}
```

- [ ] **Step 5: Create `internal/tools/mock_client_test.go`** (shared by all tool tests)

```go
package tools

import (
	"context"
	"net/url"
)

type mockClient struct {
	getFunc  func(ctx context.Context, path string, params url.Values) ([]byte, error)
	postFunc func(ctx context.Context, path string, body any) ([]byte, error)
}

func (m *mockClient) Get(ctx context.Context, path string, params url.Values) ([]byte, error) {
	if m.getFunc != nil {
		return m.getFunc(ctx, path, params)
	}
	return nil, nil
}

func (m *mockClient) Post(ctx context.Context, path string, body any) ([]byte, error) {
	if m.postFunc != nil {
		return m.postFunc(ctx, path, body)
	}
	return nil, nil
}
```

- [ ] **Step 6: Run tests to verify they pass**

```bash
go test ./internal/tools/... -v -run "TestToFudoTimestamp|TestStringParam|TestResolveJSONAPI"
```

Expected: PASS (6 tests)

- [ ] **Step 7: Commit**

```bash
git add internal/tools/
git commit -m "feat: add tool registry, helpers, and shared mock client"
```

---

## Task 5: Referential tools (no date params)

**Files:**
- Create: `internal/tools/referentials.go`
- Create: `internal/tools/referentials_test.go`

- [ ] **Step 1: Write the failing test**

```go
// internal/tools/referentials_test.go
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
		expectParam  string
	}{
		{"get_products", "/products", "a"},
		{"get_ingredients", "/ingredients", ""},
		{"get_providers", "/providers", ""},
		{"get_guests", "/guests", ""},
		{"get_payment_types", "/payment_types", ""},
		{"get_product_categories", "/product_categories", ""},
		{"get_ingredient_categories", "/ingredient_categories", ""},
		{"get_combo_groups", "/combo_groups", ""},
		{"get_price_lists", "/price_lists", "a"},
		{"get_kitchens", "/kitchens", ""},
		{"get_rooms", "/rooms", ""},
		{"get_cash_registers", "/cash_registers", ""},
		{"get_tables", "/tables", ""},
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
```

- [ ] **Step 2: Run test to verify it fails**

```bash
go test ./internal/tools/... -v -run TestReferentialTools
```

Expected: FAIL — `referentialDefs` undefined

- [ ] **Step 3: Create `internal/tools/referentials.go`**

```go
package tools

import (
	"context"
	"net/url"

	"github.com/louisbiancherin/mcp-fudo/internal/fudo"
)

func referentialDefs(client fudo.FudoClient) []Definition {
	type entry struct {
		name        string
		description string
		path        string
		params      url.Values
	}

	entries := []entry{
		{"get_products", "Catalogue complet des produits avec recettes et combos (actifs et inactifs).", "/products", url.Values{"a": {"-1"}}},
		{"get_ingredients", "Liste des ingrédients avec coûts, stocks et proportions dans les produits.", "/ingredients", nil},
		{"get_providers", "Liste des fournisseurs avec coordonnées et solde compte courant.", "/providers", nil},
		{"get_guests", "Liste des clients enregistrés avec adresse et remise.", "/guests", nil},
		{"get_payment_types", "Types de paiement disponibles (espèces, carte, Rappi, UberEats…).", "/payment_types", nil},
		{"get_product_categories", "Catégories de produits avec sous-catégories, cuisine et paramètres menu en ligne.", "/product_categories", nil},
		{"get_ingredient_categories", "Catégories d'ingrédients (PROTEINAS, SALSA, EMBALAJE…).", "/ingredient_categories", nil},
		{"get_combo_groups", "Groupes de combos/modificateurs attachés aux produits (sauces, extras…).", "/combo_groups", nil},
		{"get_price_lists", "Listes de prix spéciales (happy hour, promos, tarifs livraison).", "/price_lists", url.Values{"a": {"-1"}}},
		{"get_kitchens", "Stations de préparation (Cocina, Barra, bar).", "/kitchens", nil},
		{"get_rooms", "Salles du restaurant (Principal, Servicio).", "/rooms", nil},
		{"get_cash_registers", "Caisses enregistreuses.", "/cash_registers", nil},
		{"get_tables", "Tables physiques avec numéro, salle, position et vente en cours.", "/tables", nil},
	}

	defs := make([]Definition, len(entries))
	for i, e := range entries {
		e := e
		defs[i] = Definition{
			Name:        e.name,
			Description: e.description,
			Params:      nil,
			Handler: func(ctx context.Context, _ map[string]any) (string, error) {
				data, err := client.Get(ctx, e.path, e.params)
				if err != nil {
					return "", err
				}
				return string(data), nil
			},
		}
	}
	return defs
}
```

- [ ] **Step 4: Run test to verify it passes**

```bash
go test ./internal/tools/... -v -run TestReferentialTools
```

Expected: PASS (13 sub-tests)

- [ ] **Step 5: Commit**

```bash
git add internal/tools/referentials.go internal/tools/referentials_test.go
git commit -m "feat: add 13 referential tools (products, ingredients, tables…)"
```

---

## Task 6: Sales tools

**Files:**
- Create: `internal/tools/sales.go`
- Create: `internal/tools/sales_test.go`

- [ ] **Step 1: Write the failing tests**

```go
// internal/tools/sales_test.go
package tools

import (
	"context"
	"net/url"
	"testing"
)

func TestGetSales_callsCorrectEndpointWithTimestamps(t *testing.T) {
	const fixture = `{"151842":{"id":151842,"saleTypeId":3}}`
	mock := &mockClient{
		getFunc: func(ctx context.Context, path string, params url.Values) ([]byte, error) {
			if path != "/sales" {
				t.Errorf("path = %q, want /sales", path)
			}
			if params.Get("t1") != "2026-05-01T04:00:00.000Z" {
				t.Errorf("t1 = %q, want 2026-05-01T04:00:00.000Z", params.Get("t1"))
			}
			if params.Get("t2") != "2026-05-08T04:00:00.000Z" {
				t.Errorf("t2 = %q, want 2026-05-08T04:00:00.000Z", params.Get("t2"))
			}
			return []byte(fixture), nil
		},
	}

	defs := salesDefs(mock)
	def := findDef(defs, "get_sales")
	if def == nil {
		t.Fatal("get_sales not found")
	}
	result, err := def.Handler(context.Background(), map[string]any{"t1": "2026-05-01", "t2": "2026-05-08"})
	if err != nil {
		t.Fatalf("Handler() error = %v", err)
	}
	if result != fixture {
		t.Errorf("result = %q, want %q", result, fixture)
	}
}

func TestGetSales_invalidDate(t *testing.T) {
	mock := &mockClient{}
	defs := salesDefs(mock)
	def := findDef(defs, "get_sales")
	_, err := def.Handler(context.Background(), map[string]any{"t1": "not-a-date", "t2": "2026-05-08"})
	if err == nil {
		t.Error("expected error for invalid date, got nil")
	}
}

func TestGetSalesSummary_defaultsDateTypeToDay(t *testing.T) {
	mock := &mockClient{
		getFunc: func(ctx context.Context, path string, params url.Values) ([]byte, error) {
			if path != "/sales_summary" {
				t.Errorf("path = %q, want /sales_summary", path)
			}
			if params.Get("dateType") != "d" {
				t.Errorf("dateType = %q, want d", params.Get("dateType"))
			}
			return []byte(`{}`), nil
		},
	}

	defs := salesDefs(mock)
	def := findDef(defs, "get_sales_summary")
	if def == nil {
		t.Fatal("get_sales_summary not found")
	}
	// No date_type param — should default to "d"
	_, err := def.Handler(context.Background(), map[string]any{"t1": "2026-05-01", "t2": "2026-05-08"})
	if err != nil {
		t.Fatalf("Handler() error = %v", err)
	}
}

// findDef is a test helper — not exported.
func findDef(defs []Definition, name string) *Definition {
	for i := range defs {
		if defs[i].Name == name {
			return &defs[i]
		}
	}
	return nil
}
```

- [ ] **Step 2: Run test to verify it fails**

```bash
go test ./internal/tools/... -v -run "TestGetSales|TestGetSalesSummary"
```

Expected: FAIL — `salesDefs` undefined, `findDef` undefined

- [ ] **Step 3: Create `internal/tools/sales.go`**

```go
package tools

import (
	"context"
	"net/url"

	"github.com/louisbiancherin/mcp-fudo/internal/fudo"
)

func salesDefs(client fudo.FudoClient) []Definition {
	return []Definition{
		{
			Name:        "get_sales",
			Description: "Ventes détaillées avec lignes de commande, paiements et données livraison. Fenêtre max recommandée : 1 semaine.",
			Params: []Param{
				{Name: "t1", Description: "Date début YYYY-MM-DD (ex: 2026-05-01)", Required: true},
				{Name: "t2", Description: "Date fin YYYY-MM-DD (ex: 2026-05-08)", Required: true},
			},
			Handler: func(ctx context.Context, params map[string]any) (string, error) {
				t1, err := toFudoTimestamp(stringParam(params, "t1"))
				if err != nil {
					return "", err
				}
				t2, err := toFudoTimestamp(stringParam(params, "t2"))
				if err != nil {
					return "", err
				}
				data, err := client.Get(ctx, "/sales", url.Values{"dc": {"0"}, "t1": {t1}, "t2": {t2}})
				if err != nil {
					return "", err
				}
				return string(data), nil
			},
		},
		{
			Name:        "get_sales_summary",
			Description: "Résumé du CA par période : totaux par type de vente, moyen de paiement, nombre de tickets. OK sur longues périodes.",
			Params: []Param{
				{Name: "t1", Description: "Date début YYYY-MM-DD", Required: true},
				{Name: "t2", Description: "Date fin YYYY-MM-DD", Required: true},
				{Name: "date_type", Description: "Granularité : d (jour), w (semaine), m (mois). Défaut : d", Required: false},
			},
			Handler: func(ctx context.Context, params map[string]any) (string, error) {
				t1, err := toFudoTimestamp(stringParam(params, "t1"))
				if err != nil {
					return "", err
				}
				t2, err := toFudoTimestamp(stringParam(params, "t2"))
				if err != nil {
					return "", err
				}
				dt := stringParam(params, "date_type")
				if dt == "" {
					dt = "d"
				}
				data, err := client.Get(ctx, "/sales_summary", url.Values{
					"dc": {"0"}, "t1": {t1}, "t2": {t2}, "dateType": {dt},
				})
				if err != nil {
					return "", err
				}
				return string(data), nil
			},
		},
	}
}
```

- [ ] **Step 4: Run test to verify it passes**

```bash
go test ./internal/tools/... -v -run "TestGetSales|TestGetSalesSummary"
```

Expected: PASS (3 tests)

- [ ] **Step 5: Commit**

```bash
git add internal/tools/sales.go internal/tools/sales_test.go
git commit -m "feat: add get_sales and get_sales_summary tools"
```

---

## Task 7: Stock, Cash, and Tips tools

**Files:**
- Create: `internal/tools/stock.go`
- Create: `internal/tools/cash.go`
- Create: `internal/tools/tips.go`
- Create: `internal/tools/stock_cash_tips_test.go`

- [ ] **Step 1: Write the failing tests**

```go
// internal/tools/stock_cash_tips_test.go
package tools

import (
	"context"
	"net/url"
	"testing"
)

func TestGetStockMovements(t *testing.T) {
	mock := &mockClient{
		getFunc: func(ctx context.Context, path string, params url.Values) ([]byte, error) {
			if path != "/stock_movements" {
				t.Errorf("path = %q, want /stock_movements", path)
			}
			if params.Get("t1") != "2026-05-27T04:00:00.000Z" {
				t.Errorf("t1 = %q, want 2026-05-27T04:00:00.000Z", params.Get("t1"))
			}
			return []byte(`[]`), nil
		},
	}
	defs := stockDefs(mock)
	def := findDef(defs, "get_stock_movements")
	if def == nil {
		t.Fatal("get_stock_movements not found")
	}
	_, err := def.Handler(context.Background(), map[string]any{"t1": "2026-05-27", "t2": "2026-05-28"})
	if err != nil {
		t.Fatalf("Handler() error = %v", err)
	}
}

func TestGetCashMovements(t *testing.T) {
	mock := &mockClient{
		getFunc: func(ctx context.Context, path string, params url.Values) ([]byte, error) {
			if path != "/cash_movements" {
				t.Errorf("path = %q, want /cash_movements", path)
			}
			return []byte(`{}`), nil
		},
	}
	defs := cashDefs(mock)
	def := findDef(defs, "get_cash_movements")
	if def == nil {
		t.Fatal("get_cash_movements not found")
	}
	_, err := def.Handler(context.Background(), map[string]any{"t1": "2026-05-01", "t2": "2026-05-31"})
	if err != nil {
		t.Fatalf("Handler() error = %v", err)
	}
}

func TestGetCashCounts_noDateParams(t *testing.T) {
	mock := &mockClient{
		getFunc: func(ctx context.Context, path string, params url.Values) ([]byte, error) {
			if path != "/cash_counts" {
				t.Errorf("path = %q, want /cash_counts", path)
			}
			return []byte(`{}`), nil
		},
	}
	defs := cashDefs(mock)
	def := findDef(defs, "get_cash_counts")
	if def == nil {
		t.Fatal("get_cash_counts not found")
	}
	_, err := def.Handler(context.Background(), map[string]any{})
	if err != nil {
		t.Fatalf("Handler() error = %v", err)
	}
}

func TestGetTips(t *testing.T) {
	mock := &mockClient{
		getFunc: func(ctx context.Context, path string, params url.Values) ([]byte, error) {
			if path != "/tips" {
				t.Errorf("path = %q, want /tips", path)
			}
			return []byte(`{}`), nil
		},
	}
	defs := tipsDefs(mock)
	def := findDef(defs, "get_tips")
	if def == nil {
		t.Fatal("get_tips not found")
	}
	_, err := def.Handler(context.Background(), map[string]any{"t1": "2026-05-01", "t2": "2026-05-31"})
	if err != nil {
		t.Fatalf("Handler() error = %v", err)
	}
}

func TestGetTipsSummary(t *testing.T) {
	mock := &mockClient{
		getFunc: func(ctx context.Context, path string, params url.Values) ([]byte, error) {
			if path != "/tips_summary" {
				t.Errorf("path = %q, want /tips_summary", path)
			}
			return []byte(`{"tipsCount":10,"total":"50000"}`), nil
		},
	}
	defs := tipsDefs(mock)
	def := findDef(defs, "get_tips_summary")
	if def == nil {
		t.Fatal("get_tips_summary not found")
	}
	result, err := def.Handler(context.Background(), map[string]any{"t1": "2026-05-01", "t2": "2026-05-31"})
	if err != nil {
		t.Fatalf("Handler() error = %v", err)
	}
	if result == "" {
		t.Error("expected non-empty result")
	}
}
```

- [ ] **Step 2: Run test to verify it fails**

```bash
go test ./internal/tools/... -v -run "TestGetStock|TestGetCash|TestGetTips"
```

Expected: FAIL — `stockDefs`, `cashDefs`, `tipsDefs` undefined

- [ ] **Step 3: Create `internal/tools/stock.go`**

```go
package tools

import (
	"context"
	"net/url"

	"github.com/louisbiancherin/mcp-fudo/internal/fudo"
)

func stockDefs(client fudo.FudoClient) []Definition {
	return []Definition{
		{
			Name:        "get_stock_movements",
			Description: "Mouvements de stock : ventes, ajustements manuels, dépenses liées au stock. Fenêtre max recommandée : 1 semaine.",
			Params: []Param{
				{Name: "t1", Description: "Date début YYYY-MM-DD", Required: true},
				{Name: "t2", Description: "Date fin YYYY-MM-DD", Required: true},
			},
			Handler: func(ctx context.Context, params map[string]any) (string, error) {
				t1, err := toFudoTimestamp(stringParam(params, "t1"))
				if err != nil {
					return "", err
				}
				t2, err := toFudoTimestamp(stringParam(params, "t2"))
				if err != nil {
					return "", err
				}
				data, err := client.Get(ctx, "/stock_movements", url.Values{"t1": {t1}, "t2": {t2}})
				if err != nil {
					return "", err
				}
				return string(data), nil
			},
		},
	}
}
```

- [ ] **Step 4: Create `internal/tools/cash.go`**

```go
package tools

import (
	"context"
	"net/url"

	"github.com/louisbiancherin/mcp-fudo/internal/fudo"
)

func cashDefs(client fudo.FudoClient) []Definition {
	return []Definition{
		{
			Name:        "get_cash_movements",
			Description: "Entrées et sorties de caisse (income/outcome) avec commentaire et caisse concernée.",
			Params: []Param{
				{Name: "t1", Description: "Date début YYYY-MM-DD", Required: true},
				{Name: "t2", Description: "Date fin YYYY-MM-DD", Required: true},
			},
			Handler: func(ctx context.Context, params map[string]any) (string, error) {
				t1, err := toFudoTimestamp(stringParam(params, "t1"))
				if err != nil {
					return "", err
				}
				t2, err := toFudoTimestamp(stringParam(params, "t2"))
				if err != nil {
					return "", err
				}
				data, err := client.Get(ctx, "/cash_movements", url.Values{
					"dateType": {"d"}, "t1": {t1}, "t2": {t2},
				})
				if err != nil {
					return "", err
				}
				return string(data), nil
			},
		},
		{
			Name:        "get_cash_counts",
			Description: "Clôtures de caisse avec détail des encaissements par moyen de paiement. Retourne toutes les clôtures.",
			Params:      nil,
			Handler: func(ctx context.Context, _ map[string]any) (string, error) {
				data, err := client.Get(ctx, "/cash_counts", nil)
				if err != nil {
					return "", err
				}
				return string(data), nil
			},
		},
	}
}
```

- [ ] **Step 5: Create `internal/tools/tips.go`**

```go
package tools

import (
	"context"
	"net/url"

	"github.com/louisbiancherin/mcp-fudo/internal/fudo"
)

func tipsDefs(client fudo.FudoClient) []Definition {
	return []Definition{
		{
			Name:        "get_tips",
			Description: "Pourboires détaillés avec vente embarquée. Fenêtre max recommandée : 1 semaine.",
			Params: []Param{
				{Name: "t1", Description: "Date début YYYY-MM-DD", Required: true},
				{Name: "t2", Description: "Date fin YYYY-MM-DD", Required: true},
			},
			Handler: func(ctx context.Context, params map[string]any) (string, error) {
				t1, err := toFudoTimestamp(stringParam(params, "t1"))
				if err != nil {
					return "", err
				}
				t2, err := toFudoTimestamp(stringParam(params, "t2"))
				if err != nil {
					return "", err
				}
				data, err := client.Get(ctx, "/tips", url.Values{
					"dateType": {"d"}, "t1": {t1}, "t2": {t2},
				})
				if err != nil {
					return "", err
				}
				return string(data), nil
			},
		},
		{
			Name:        "get_tips_summary",
			Description: "Total et nombre de pourboires sur une période. OK sur longues périodes.",
			Params: []Param{
				{Name: "t1", Description: "Date début YYYY-MM-DD", Required: true},
				{Name: "t2", Description: "Date fin YYYY-MM-DD", Required: true},
			},
			Handler: func(ctx context.Context, params map[string]any) (string, error) {
				t1, err := toFudoTimestamp(stringParam(params, "t1"))
				if err != nil {
					return "", err
				}
				t2, err := toFudoTimestamp(stringParam(params, "t2"))
				if err != nil {
					return "", err
				}
				data, err := client.Get(ctx, "/tips_summary", url.Values{
					"dateType": {"d"}, "t1": {t1}, "t2": {t2},
				})
				if err != nil {
					return "", err
				}
				return string(data), nil
			},
		},
	}
}
```

- [ ] **Step 6: Run tests to verify they pass**

```bash
go test ./internal/tools/... -v -run "TestGetStock|TestGetCash|TestGetTips"
```

Expected: PASS (5 tests)

- [ ] **Step 7: Commit**

```bash
git add internal/tools/stock.go internal/tools/cash.go internal/tools/tips.go internal/tools/stock_cash_tips_test.go
git commit -m "feat: add stock, cash, and tips tools"
```

---

## Task 8: Expenses tools (pagination + JSON:API)

**Files:**
- Create: `internal/tools/expenses.go`
- Create: `internal/tools/expenses_test.go`

- [ ] **Step 1: Write the failing tests**

```go
// internal/tools/expenses_test.go
package tools

import (
	"context"
	"encoding/json"
	"fmt"
	"net/url"
	"testing"
)

func TestGetExpenses_fetchesAllPages(t *testing.T) {
	// Page 1: 2 items, total=3. Page 2: 1 item.
	page1 := jsonAPIDoc{
		Data: []jsonAPIResource{
			{Type: "Expense", ID: "1", Attributes: map[string]any{"amount": 100.0}},
			{Type: "Expense", ID: "2", Attributes: map[string]any{"amount": 200.0}},
		},
		Included: []jsonAPIResource{},
	}
	page1.Meta.Total = 3
	page1.Meta.Page = 1
	page1.Meta.Size = 2

	page2 := jsonAPIDoc{
		Data: []jsonAPIResource{
			{Type: "Expense", ID: "3", Attributes: map[string]any{"amount": 300.0}},
		},
		Included: []jsonAPIResource{},
	}
	page2.Meta.Total = 3
	page2.Meta.Page = 2
	page2.Meta.Size = 2

	callCount := 0
	mock := &mockClient{
		getFunc: func(ctx context.Context, path string, params url.Values) ([]byte, error) {
			if path != "/v1alpha1/expenses/" {
				t.Errorf("path = %q, want /v1alpha1/expenses/", path)
			}
			callCount++
			if params.Get("page[number]") == "1" {
				return json.Marshal(page1)
			}
			return json.Marshal(page2)
		},
	}

	defs := expensesDefs(mock)
	def := findDef(defs, "get_expenses")
	if def == nil {
		t.Fatal("get_expenses not found")
	}

	result, err := def.Handler(context.Background(), map[string]any{"t1": "2026-05-01", "t2": "2026-05-31"})
	if err != nil {
		t.Fatalf("Handler() error = %v", err)
	}
	if callCount != 2 {
		t.Errorf("expected 2 API calls for 2 pages, got %d", callCount)
	}

	var items []map[string]any
	if err := json.Unmarshal([]byte(result), &items); err != nil {
		t.Fatalf("result is not valid JSON array: %v", err)
	}
	if len(items) != 3 {
		t.Errorf("expected 3 items, got %d", len(items))
	}
}

func TestGetExpenses_resolvesProviderRelationship(t *testing.T) {
	doc := jsonAPIDoc{
		Data: []jsonAPIResource{
			{
				Type:       "Expense",
				ID:         "13423",
				Attributes: map[string]any{"amount": 66250.0},
				Relationships: map[string]jsonAPIRelation{
					"provider": {Data: map[string]any{"type": "Provider", "id": "127"}},
				},
			},
		},
		Included: []jsonAPIResource{
			{Type: "Provider", ID: "127", Attributes: map[string]any{"name": "SYT IMPRESORES"}},
		},
	}
	doc.Meta.Total = 1

	mock := &mockClient{
		getFunc: func(ctx context.Context, path string, params url.Values) ([]byte, error) {
			return json.Marshal(doc)
		},
	}

	defs := expensesDefs(mock)
	def := findDef(defs, "get_expenses")
	result, err := def.Handler(context.Background(), map[string]any{"t1": "2026-05-01", "t2": "2026-05-31"})
	if err != nil {
		t.Fatalf("Handler() error = %v", err)
	}

	var items []map[string]any
	json.Unmarshal([]byte(result), &items)
	if len(items) == 0 {
		t.Fatal("expected 1 item")
	}
	provider, ok := items[0]["provider"].(map[string]any)
	if !ok {
		t.Fatalf("provider not resolved, got %T", items[0]["provider"])
	}
	if fmt.Sprint(provider["name"]) != "SYT IMPRESORES" {
		t.Errorf("provider.name = %v, want SYT IMPRESORES", provider["name"])
	}
}

func TestGetExpensesSummary_postsCorrectBody(t *testing.T) {
	var receivedBody map[string]any
	mock := &mockClient{
		postFunc: func(ctx context.Context, path string, body any) ([]byte, error) {
			if path != "/v1alpha1/expenses/summaries" {
				t.Errorf("path = %q, want /v1alpha1/expenses/summaries", path)
			}
			b, _ := json.Marshal(body)
			json.Unmarshal(b, &receivedBody)
			return []byte(`{}`), nil
		},
	}

	defs := expensesDefs(mock)
	def := findDef(defs, "get_expenses_summary")
	if def == nil {
		t.Fatal("get_expenses_summary not found")
	}
	_, err := def.Handler(context.Background(), map[string]any{"t1": "2026-05-01", "t2": "2026-05-31"})
	if err != nil {
		t.Fatalf("Handler() error = %v", err)
	}

	data, _ := receivedBody["data"].(map[string]any)
	if data == nil {
		t.Fatal("expected 'data' key in POST body")
	}
	if data["type"] != "ExpensesSummary" {
		t.Errorf("data.type = %v, want ExpensesSummary", data["type"])
	}
}
```

- [ ] **Step 2: Run test to verify it fails**

```bash
go test ./internal/tools/... -v -run "TestGetExpenses"
```

Expected: FAIL — `expensesDefs` undefined

- [ ] **Step 3: Create `internal/tools/expenses.go`**

```go
package tools

import (
	"context"
	"encoding/json"
	"fmt"
	"net/url"
	"strconv"

	"github.com/louisbiancherin/mcp-fudo/internal/fudo"
)

func expensesDefs(client fudo.FudoClient) []Definition {
	return []Definition{
		{
			Name:        "get_expenses",
			Description: "Dépenses détaillées avec fournisseur, catégorie et paiements. Toutes les pages sont récupérées automatiquement.",
			Params: []Param{
				{Name: "t1", Description: "Date début YYYY-MM-DD", Required: true},
				{Name: "t2", Description: "Date fin YYYY-MM-DD", Required: true},
			},
			Handler: func(ctx context.Context, params map[string]any) (string, error) {
				return getExpenses(ctx, client, params)
			},
		},
		{
			Name:        "get_expenses_summary",
			Description: "Résumé agrégé des dépenses par catégorie et fournisseur. OK sur longues périodes.",
			Params: []Param{
				{Name: "t1", Description: "Date début YYYY-MM-DD", Required: true},
				{Name: "t2", Description: "Date fin YYYY-MM-DD", Required: true},
			},
			Handler: func(ctx context.Context, params map[string]any) (string, error) {
				return getExpensesSummary(ctx, client, params)
			},
		},
	}
}

func getExpenses(ctx context.Context, client fudo.FudoClient, params map[string]any) (string, error) {
	t1, err := toFudoTimestamp(stringParam(params, "t1"))
	if err != nil {
		return "", err
	}
	t2, err := toFudoTimestamp(stringParam(params, "t2"))
	if err != nil {
		return "", err
	}

	filter := fmt.Sprintf("and(gte.%s,lte.%s)", t1, t2)
	const pageSize = 50

	var allItems []map[string]any
	for page := 1; ; page++ {
		p := url.Values{
			"sort":                    {"-createdAt"},
			"filter[createdAt]":       {filter},
			"page[number]":            {strconv.Itoa(page)},
			"page[size]":              {strconv.Itoa(pageSize)},
			"fields[expense]":         {"amount,canceled,createdAt,date,expenseCategory,provider,description,dueDate,paymentDate,paymentMethod,status,payments,recurringExpense"},
			"fields[provider]":        {"name"},
			"fields[expenseCategory]": {"name"},
			"fields[paymentMethod]":   {"name,code"},
			"fields[payment]":         {"amount,paid_at,canceled,paymentMethod,cashRegister"},
			"include":                 {"provider,expenseCategory,paymentMethod,payments,recurringExpense"},
		}

		data, err := client.Get(ctx, "/v1alpha1/expenses/", p)
		if err != nil {
			return "", err
		}

		var doc jsonAPIDoc
		if err := json.Unmarshal(data, &doc); err != nil {
			return "", fmt.Errorf("parse expenses page %d: %w", page, err)
		}

		allItems = append(allItems, resolveJSONAPI(doc)...)

		if len(allItems) >= doc.Meta.Total || len(doc.Data) == 0 {
			break
		}
	}

	result, err := json.Marshal(allItems)
	if err != nil {
		return "", err
	}
	return string(result), nil
}

func getExpensesSummary(ctx context.Context, client fudo.FudoClient, params map[string]any) (string, error) {
	t1, err := toFudoTimestamp(stringParam(params, "t1"))
	if err != nil {
		return "", err
	}
	t2, err := toFudoTimestamp(stringParam(params, "t2"))
	if err != nil {
		return "", err
	}

	body := map[string]any{
		"data": map[string]any{
			"type": "ExpensesSummary",
			"attributes": map[string]any{
				"filter": map[string]string{
					"createdAt": fmt.Sprintf("and(gte.%s,lte.%s)", t1, t2),
					"canceled":  "neq.true",
				},
			},
		},
	}

	data, err := client.Post(ctx, "/v1alpha1/expenses/summaries", body)
	if err != nil {
		return "", err
	}
	return string(data), nil
}
```

- [ ] **Step 4: Run tests to verify they pass**

```bash
go test ./internal/tools/... -v -run "TestGetExpenses"
```

Expected: PASS (3 tests)

- [ ] **Step 5: Run the full test suite**

```bash
go test ./...
```

Expected: PASS — all packages

- [ ] **Step 6: Commit**

```bash
git add internal/tools/expenses.go internal/tools/expenses_test.go
git commit -m "feat: add get_expenses (auto-pagination + JSON:API) and get_expenses_summary"
```

---

## Task 9: MCP server binary

**Files:**
- Create: `cmd/server/main.go`

- [ ] **Step 1: Create `cmd/server/main.go`**

```go
package main

import (
	"context"
	"log/slog"
	"os"
	"time"

	"github.com/mark3labs/mcp-go/mcp"
	"github.com/mark3labs/mcp-go/server"

	"github.com/louisbiancherin/mcp-fudo/internal/config"
	"github.com/louisbiancherin/mcp-fudo/internal/fudo"
	"github.com/louisbiancherin/mcp-fudo/internal/tools"
)

func main() {
	cfg, err := config.Load("config.yml")
	if err != nil {
		slog.Error("load config", "error", err)
		os.Exit(1)
	}
	setupLogger(cfg.LogLevel)

	client := fudo.New(
		cfg.Fudo.BaseURL,
		cfg.Fudo.Login,
		cfg.Fudo.Password,
		time.Duration(cfg.HTTP.TimeoutSeconds)*time.Second,
	)

	s := server.NewMCPServer("mcp-fudo", "1.0.0", server.WithToolCapabilities(false))

	defs := tools.All(client)
	for _, def := range defs {
		def := def
		opts := []mcp.ToolOption{mcp.WithDescription(def.Description)}
		for _, p := range def.Params {
			if p.Required {
				opts = append(opts, mcp.WithString(p.Name, mcp.Required(), mcp.Description(p.Description)))
			} else {
				opts = append(opts, mcp.WithString(p.Name, mcp.Description(p.Description)))
			}
		}
		tool := mcp.NewTool(def.Name, opts...)
		s.AddTool(tool, func(ctx context.Context, req mcp.CallToolRequest) (*mcp.CallToolResult, error) {
			result, err := def.Handler(ctx, req.Params.Arguments)
			if err != nil {
				return mcp.NewToolResultError(err.Error()), nil
			}
			return mcp.NewToolResultText(result), nil
		})
	}

	slog.Info("starting MCP server", "transport", "stdio", "tools", len(defs))
	if err := server.ServeStdio(s); err != nil {
		slog.Error("server error", "error", err)
		os.Exit(1)
	}
}

func setupLogger(level string) {
	var l slog.Level
	switch level {
	case "debug":
		l = slog.LevelDebug
	case "warn":
		l = slog.LevelWarn
	case "error":
		l = slog.LevelError
	default:
		l = slog.LevelInfo
	}
	slog.SetDefault(slog.New(slog.NewJSONHandler(os.Stderr, &slog.HandlerOptions{Level: l})))
}
```

- [ ] **Step 2: Verify the binary compiles**

```bash
go build ./cmd/server/
```

Expected: binary `server` (or `server.exe`) created with no errors

- [ ] **Step 3: Verify the binary starts without panicking**

```bash
echo '{"jsonrpc":"2.0","id":1,"method":"tools/list","params":{}}' | ./server 2>/dev/null | head -c 200
```

Expected: JSON response containing `"tools"` array with tool names like `get_sales`, `get_products`, etc.

- [ ] **Step 4: Commit**

```bash
git add cmd/server/main.go
git commit -m "feat: add MCP stdio server binary"
```

---

## Task 10: OpenRouter agent binary

**Files:**
- Create: `cmd/agent/main.go`

- [ ] **Step 1: Create `cmd/agent/main.go`**

```go
package main

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"os"
	"time"

	"github.com/louisbiancherin/mcp-fudo/internal/config"
	"github.com/louisbiancherin/mcp-fudo/internal/fudo"
	"github.com/louisbiancherin/mcp-fudo/internal/tools"
)

const openRouterURL = "https://openrouter.ai/api/v1/chat/completions"

type message struct {
	Role       string     `json:"role"`
	Content    string     `json:"content,omitempty"`
	ToolCallID string     `json:"tool_call_id,omitempty"`
	ToolCalls  []toolCall `json:"tool_calls,omitempty"`
}

type toolCall struct {
	ID       string `json:"id"`
	Type     string `json:"type"`
	Function struct {
		Name      string `json:"name"`
		Arguments string `json:"arguments"`
	} `json:"function"`
}

type openAITool struct {
	Type     string `json:"type"`
	Function struct {
		Name        string          `json:"name"`
		Description string          `json:"description"`
		Parameters  json.RawMessage `json:"parameters"`
	} `json:"function"`
}

func main() {
	cfg, err := config.Load("config.yml")
	if err != nil {
		slog.Error("load config", "error", err)
		os.Exit(1)
	}

	client := fudo.New(
		cfg.Fudo.BaseURL,
		cfg.Fudo.Login,
		cfg.Fudo.Password,
		time.Duration(cfg.HTTP.TimeoutSeconds)*time.Second,
	)

	defs := tools.All(client)
	oaTools := toOpenAITools(defs)
	defsByName := make(map[string]tools.Definition, len(defs))
	for _, d := range defs {
		defsByName[d.Name] = d
	}

	fmt.Println("Agent FUDO — Autentiko French Tacos")
	fmt.Printf("Modèle : %s\n", cfg.Agent.Model)
	fmt.Println("Entrez votre question (Ctrl+D pour quitter) :")

	scanner := bufio.NewScanner(os.Stdin)
	for {
		fmt.Print("\n> ")
		if !scanner.Scan() {
			break
		}
		query := scanner.Text()
		if query == "" {
			continue
		}

		answer, err := runConversation(
			context.Background(),
			cfg.Agent.OpenRouterAPIKey,
			cfg.Agent.Model,
			[]message{{Role: "user", Content: query}},
			oaTools,
			defsByName,
		)
		if err != nil {
			fmt.Fprintf(os.Stderr, "erreur : %v\n", err)
			continue
		}
		fmt.Println("\n" + answer)
	}
}

func runConversation(ctx context.Context, apiKey, model string, messages []message, oaTools []openAITool, defs map[string]tools.Definition) (string, error) {
	httpClient := &http.Client{Timeout: 120 * time.Second}

	for {
		reqBody, _ := json.Marshal(map[string]any{
			"model":    model,
			"messages": messages,
			"tools":    oaTools,
		})

		req, err := http.NewRequestWithContext(ctx, http.MethodPost, openRouterURL, bytes.NewReader(reqBody))
		if err != nil {
			return "", err
		}
		req.Header.Set("Authorization", "Bearer "+apiKey)
		req.Header.Set("Content-Type", "application/json")

		resp, err := httpClient.Do(req)
		if err != nil {
			return "", fmt.Errorf("openrouter request: %w", err)
		}
		body, _ := io.ReadAll(resp.Body)
		resp.Body.Close()

		if resp.StatusCode != http.StatusOK {
			return "", fmt.Errorf("openrouter %d: %s", resp.StatusCode, body)
		}

		var result struct {
			Choices []struct {
				Message      message `json:"message"`
				FinishReason string  `json:"finish_reason"`
			} `json:"choices"`
		}
		if err := json.Unmarshal(body, &result); err != nil {
			return "", fmt.Errorf("parse response: %w", err)
		}
		if len(result.Choices) == 0 {
			return "", fmt.Errorf("empty choices from OpenRouter")
		}

		choice := result.Choices[0]
		messages = append(messages, choice.Message)

		if choice.FinishReason == "stop" || len(choice.Message.ToolCalls) == 0 {
			return choice.Message.Content, nil
		}

		for _, tc := range choice.Message.ToolCalls {
			def, ok := defs[tc.Function.Name]
			if !ok {
				messages = append(messages, message{
					Role:       "tool",
					ToolCallID: tc.ID,
					Content:    fmt.Sprintf("error: unknown tool %q", tc.Function.Name),
				})
				continue
			}

			var params map[string]any
			if err := json.Unmarshal([]byte(tc.Function.Arguments), &params); err != nil {
				messages = append(messages, message{
					Role:       "tool",
					ToolCallID: tc.ID,
					Content:    fmt.Sprintf("error: invalid arguments: %v", err),
				})
				continue
			}

			toolResult, err := def.Handler(ctx, params)
			content := toolResult
			if err != nil {
				content = "error: " + err.Error()
			}
			messages = append(messages, message{
				Role:       "tool",
				ToolCallID: tc.ID,
				Content:    content,
			})
		}
	}
}

func toOpenAITools(defs []tools.Definition) []openAITool {
	result := make([]openAITool, len(defs))
	for i, d := range defs {
		props := make(map[string]any, len(d.Params))
		required := []string{}
		for _, p := range d.Params {
			props[p.Name] = map[string]string{"type": "string", "description": p.Description}
			if p.Required {
				required = append(required, p.Name)
			}
		}
		schema, _ := json.Marshal(map[string]any{
			"type":       "object",
			"properties": props,
			"required":   required,
		})
		t := openAITool{Type: "function"}
		t.Function.Name = d.Name
		t.Function.Description = d.Description
		t.Function.Parameters = schema
		result[i] = t
	}
	return result
}
```

- [ ] **Step 2: Verify the binary compiles**

```bash
go build ./cmd/agent/
```

Expected: binary `agent` created with no errors

- [ ] **Step 3: Run the full test suite one last time**

```bash
go test ./...
```

Expected: PASS — all packages

- [ ] **Step 4: Commit**

```bash
git add cmd/agent/main.go
git commit -m "feat: add OpenRouter conversational agent binary"
```

---

## Done — Smoke test checklist

After all tasks are complete:

**MCP server:**
```bash
go build -o bin/mcp-fudo-server ./cmd/server/
echo '{"jsonrpc":"2.0","id":1,"method":"tools/list","params":{}}' | ./bin/mcp-fudo-server 2>/dev/null
```
Expect: JSON with 22 tools listed.

**OpenRouter agent:**
```bash
go build -o bin/mcp-fudo-agent ./cmd/agent/
./bin/mcp-fudo-agent
# Type: Quel est le CA du mois de mai 2026 ?
```
Expect: the agent calls `get_sales_summary` and returns a formatted answer in French.

**Claude Desktop config** (add to `claude_desktop_config.json`):
```json
{
  "mcpServers": {
    "fudo": {
      "command": "/home/louis/Documents/mcp-fudo/bin/mcp-fudo-server"
    }
  }
}
```
