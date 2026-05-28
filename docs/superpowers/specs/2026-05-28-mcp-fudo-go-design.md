# MCP-FUDO Go — Design Spec

**Date :** 2026-05-28  
**Projet :** Serveur MCP + Agent OpenAI-format pour l'API FUDO (caisse Autentiko French Tacos)

---

## Contexte

Remplacement du pipeline Python prévu dans CLAUDE.md par une implémentation Go.  
L'API FUDO (`api.fu.do`) expose l'historique complet depuis 2018 — pas de base de données locale.

---

## Architecture

Deux binaires indépendants, logique métier partagée dans `internal/`.

```
mcp-fudo/
├── cmd/
│   ├── server/main.go        # Binaire MCP stdio (Claude Desktop / Claude Code)
│   └── agent/main.go         # Binaire OpenAI-format (OpenRouter)
├── internal/
│   ├── config/
│   │   └── config.go         # Lecture config.yml → struct typée
│   ├── fudo/
│   │   ├── client.go         # FudoClient : auth JWT + appels HTTP
│   │   └── models.go         # Types Go pour les réponses FUDO
│   └── tools/
│       ├── sales.go          # get_sales, get_sales_summary
│       ├── stock.go          # get_stock_movements
│       ├── expenses.go       # get_expenses (pagination auto), get_expenses_summary
│       ├── cash.go           # get_cash_movements, get_cash_counts
│       ├── tips.go           # get_tips, get_tips_summary
│       ├── referentials.go   # produits, ingrédients, fournisseurs, tables, etc.
│       └── helpers.go        # santiagoDateRange, resolveJSONAPI
├── config.yml                # Ignoré par git (credentials + params)
├── config.example.yml        # Template versionné (valeurs vides)
├── .gitignore
└── go.mod
```

### Flux de données

```
Claude / OpenRouter
      ↓ tool call
cmd/server ou cmd/agent
      ↓ appel direct
internal/tools/<domaine>.go
      ↓ méthodes FudoClient
internal/fudo/client.go
      ↓ HTTPS
api.fu.do
```

---

## Config (`config.yml`)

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

`config.example.yml` est versionné avec des valeurs vides. `config.yml` est dans `.gitignore`.

---

## FudoClient

### Interface

```go
type FudoClient interface {
    Get(ctx context.Context, path string, params url.Values) ([]byte, error)
    Post(ctx context.Context, path string, body any) ([]byte, error)
}
```

L'interface permet de mocker le client dans les tests sans appel réseau.

### Comportement

- Token JWT stocké **en mémoire uniquement** (jamais sur disque)
- Re-authentification automatique sur 401 via `POST /authenticate`
- Validation token via `GET /account` au démarrage
- Une seule instance partagée entre tous les tool handlers
- Transport : `net/http` stdlib + `context` pour les timeouts

### Erreurs typées

```go
var (
    ErrUnauthorized = errors.New("fudo: unauthorized")
    ErrNotFound     = errors.New("fudo: not found")
    ErrRateLimit    = errors.New("fudo: rate limit")
)
```

---

## Tool handlers

### Signature uniforme

```go
type ToolHandler func(ctx context.Context, client fudo.FudoClient, params map[string]any) (any, error)
```

### Inventaire

| Fichier | Tools |
|---------|-------|
| `sales.go` | `get_sales`, `get_sales_summary` |
| `stock.go` | `get_stock_movements` |
| `expenses.go` | `get_expenses`, `get_expenses_summary` |
| `cash.go` | `get_cash_movements`, `get_cash_counts` |
| `tips.go` | `get_tips`, `get_tips_summary` |
| `referentials.go` | `get_products`, `get_ingredients`, `get_providers`, `get_guests`, `get_payment_types`, `get_product_categories`, `get_ingredient_categories`, `get_combo_groups`, `get_price_lists`, `get_kitchens`, `get_rooms`, `get_cash_registers`, `get_tables` |

### Helpers partagés (`helpers.go`)

- `santiagoDateRange(date string) (t1, t2 string)` — génère les bornes ISO8601 en UTC-4 (Santiago heure d'hiver)
- `resolveJSONAPI(data []JSONAPIResource, included []JSONAPIResource) []map[string]any` — résout les relations JSON:API pour `/v1alpha1/expenses/`

---

## Binaire MCP (`cmd/server`)

SDK : `github.com/mark3labs/mcp-go`

Chaque tool handler est enregistré avec son schéma JSON (description, paramètres requis, types).  
Transport : stdio uniquement.

```go
s := server.NewMCPServer("mcp-fudo", "1.0.0")
s.AddTool(mcp.NewTool("get_sales", ...), tools.GetSalesHandler(client))
// ...
server.ServeStdio(s)
```

---

## Binaire Agent OpenAI-format (`cmd/agent`)

Loop conversationnel :

1. Lecture question utilisateur (stdin ou flag `--query`)
2. Envoi à OpenRouter avec tools en format OpenAI function-calling
3. Si `tool_calls` dans la réponse → exécution locale des handlers → renvoi des résultats
4. Répétition jusqu'à réponse finale en texte

Pas de SDK OpenAI — structs Go + `encoding/json` + `net/http`.  
Les schémas JSON des tools sont définis une seule fois dans `internal/tools/` et convertis au format attendu par chaque transport.

---

## Gestion d'erreurs & logs

- `log/slog` (stdlib Go 1.21+) — logs structurés JSON, niveau configurable
- Context avec timeout propagé à chaque appel HTTP
- Pas de panic — toutes les erreurs remontées via `error`

---

## Tests

- `internal/fudo/` : mock `FudoClient` interface → tests unitaires sans appel réseau
- `internal/tools/` : fixtures JSON (réponses réelles copiées depuis `FUDO_API_ENDPOINTS.md`) → tests déterministes
- Pas de tests d'intégration automatisés (API FUDO sans sandbox)

---

## `.gitignore`

```
config.yml
*.token
```

---

## Dépendances Go

| Package | Usage |
|---------|-------|
| `github.com/mark3labs/mcp-go` | SDK MCP stdio |
| `gopkg.in/yaml.v3` | Parsing config.yml |
| Go stdlib uniquement pour le reste | `net/http`, `encoding/json`, `log/slog`, `context` |

Pas de framework HTTP externe, pas de SDK OpenAI.
