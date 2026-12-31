# mcp-fudo

MCP server that exposes [FUDO](https://fu.do) POS data as tools for Claude and any tool-use compatible LLM.

Built for **Autentiko French Tacos** (Santiago, Chile) — full sales history available since 2018 via the FUDO API.

## Architecture

```
FudoClient (HTTP + JWT)
    ├── MCP server (stdio)  →  Claude Code / Claude Desktop
    └── CLI agent           →  OpenRouter (Llama, Qwen, …)
```

`FudoClient` is a standalone package with no dependency on MCP — both binaries share the same tool definitions and HTTP client.

## Tools

### Aggregated data — safe for long date ranges

| Tool | Description |
|------|-------------|
| `get_sales_summary` | Revenue by period: totals per sale type, payment method, ticket count. `group_by=month` returns one summary per calendar month and the total of the period in one call. `date_type` (`d/w/m`) is passed to FUDO but does not split the totals. |
| `get_tips_summary` | Total and count of tips over a period, without the canceled tips. |
| `get_expenses_summary` | Number, total and unpaid total of the expenses, by date of the expense, without the canceled ones. `group_by=month` works as in `get_sales_summary`. `group_by=month,category` or `month,provider` gives the amount and the number by month and by category or supplier, up to 60 months in one call, with the optional filters `category` and `provider` (exact names). |

### Detailed data — recommended window: max 1 week

| Tool | Description |
|------|-------------|
| `get_sales` | Compact tickets: type, total, payments with names, lines as product/count/price with their subitems (modifiers, combo parts). `product` filters by name (case-insensitive substring) and keeps only matching lines (`total` stays the ticket total), `limit` keeps the first N tickets (oldest first), `full=true` returns raw web-app tickets. With `group_by` (`product`, `day`, `week`, `month`, `product,day`, `product,week`, `product,month`) it returns totals of closed sales (quantity, subQuantity, grossAmount, tickets) instead: 24 months take about a minute. `quantity` counts a product sold as a line, `subQuantity` as a subitem of another line; `grossAmount` is quantity × price of both (a line's price excludes its subitems) before ticket discounts, so not net revenue (use `get_sales_summary` for revenue). An `unresolved` count flags references FUDO did not include. One call stops after 15 minutes. Periods use the ticket creation time. Max range: 31 days of tickets, 1,100 days with `group_by`. |
| `get_stock_movements` | Stock movements with product/ingredient names and `saleId`. `summary=true` returns totals per product or ingredient. |
| `get_tips` | Tips: id, amount, payment type name, date, `saleId`. The canceled tips are listed too, with `canceled`. |
| `get_expenses` | Expenses with supplier, category and payments, by date of the expense; every page is read. The canceled expenses are listed too, with `canceled`. |
| `get_cash_movements` | Cash in/out entries. |
| `get_cash_counts` | End-of-day cash register closures: key totals and per-payment-type detail (`full=true` for every field). The period applies to the closing date, or to the opening date while a register is open. Optional `t1`/`t2`; last 30 days by default. |

### Referentials — no date filter, load once

Products, ingredients, providers, payment types, product and ingredient categories, kitchens, rooms and cash registers are cached in memory for 1 hour and return only their key fields; pass `full=true` for every field. The cache also resolves the categories of products and ingredients and the payment types of `get_cash_counts`. When such a lookup fails, the answer keeps the ids and holds a `note` that names the missing list, with the rows under `data`.

| Tool | Description |
|------|-------------|
| `get_products` | Product catalog (active and inactive): id, name, category, price, active. |
| `get_ingredients` | Ingredients: id, name, category, cost, stock. |
| `get_providers` | Suppliers: id, name, active, comment, account balance. |
| `get_guests` | Registered customers with address and discount. |
| `get_payment_types` | Available payment methods (cash, card, Rappi, UberEats, …). |
| `get_product_categories` | Product categories and subcategories: id, name, parentId. |
| `get_ingredient_categories` | Ingredient categories (PROTEINAS, SALSA, EMBALAJE, …). |
| `get_combo_groups` | Combo/modifier groups attached to products (sauces, extras, …). |
| `get_price_lists` | Special price lists (happy hour, promos, delivery rates). |
| `get_kitchens` | Preparation stations. |
| `get_rooms` | Dining rooms. |
| `get_cash_registers` | Cash registers. |
| `get_tables` | Physical tables with number, room, position, and active sale. |

## Configuration

Copy `config.example.yml` to `config.yml` and fill in your credentials:

```yaml
fudo:
  login: admin@yourrestaurant
  password: ""
  base_url: https://api.fu.do

http:
  timeout_seconds: 30

agent:
  openrouter_api_key: ""
  model: "qwen/qwen3-235b-a22b:free"

log_level: info
```

## Build

```bash
go build -o bin/mcp-fudo-server ./cmd/server
go build -o bin/mcp-fudo-agent  ./cmd/agent
```

## Usage

### MCP server (Claude Code / Claude Desktop)

Register the server in your Claude Code project config:

```bash
claude mcp add fudo /path/to/bin/mcp-fudo-server --scope project
```

Claude Code launches the binary automatically at conversation start. The server communicates over stdio using the MCP protocol.

### Container image

The MCP server is also published as an image, `ghcr.io/louis14448/mcp-fudo` (linux/amd64): `latest` and the full commit hash on each merge to `main`, and the version (`1.2.3`) on a `v1.2.3` tag. The image holds no credentials: your `config.yml` stays on your machine and is mounted when the container starts.

```bash
docker pull ghcr.io/louis14448/mcp-fudo:latest

claude mcp add fudo -- docker run --rm -i --read-only --cap-drop ALL \
  --user "$(id -u):$(id -g)" \
  --mount "type=bind,src=/path/to/config.yml,dst=/config.yml,readonly" \
  ghcr.io/louis14448/mcp-fudo:latest
```

- `-i` is required: the server speaks MCP over stdin/stdout.
- Keep the file private with `chmod 600 config.yml`; `--user` then lets the container read it. The image runs by default as an unprivileged user (uid 65532), which cannot read your file: the server then stops with `permission denied`. With rootless Podman, add `--userns=keep-id`; with rootless Docker, use `--user 0:0` instead (root in the container is then your own user).
- If SELinux blocks the mounted file, add `--security-opt label=disable`.

### Web app on your own server (Docker Compose and Tailscale)

The web app turns a question into an HTML and PDF report. The image `ghcr.io/louis14448/mcp-fudo-web` (linux/amd64, same tags as above) holds the web app, the MCP server and a headless browser. It opens no network port: it listens on a Unix socket, and `tailscale serve` brings your devices to it over HTTPS.

The server needs Docker with Compose, Tailscale 1.94 or later with HTTPS certificates enabled, and [Claude Code](https://code.claude.com/docs) installed for your user with its native installer. The image does not contain Claude Code: the container uses the one of the server, read-only.

**Install**, as your normal user, in a folder inside your home folder that no other account can write to:

```bash
umask 077
mkdir -p run reports
# compose.yml: copy compose.example.yml
# config.yml:  copy config.example.yml, fill in fudo:, then replace web: as below
printf 'HOST_HOME=%s\nHOST_USER=%s:%s\n' "$HOME" "$(id -u)" "$(id -g)" > .env

claude setup-token      # signs in with your Claude subscription and prints a token
nano claude-token       # paste the token, alone on one line

chmod 600 config.yml claude-token
sudo docker compose up -d --wait
sudo tailscale serve --bg --https=8443 "unix:$PWD/run/web.sock"
```

```yaml
web:
  listen: unix:/run/mcp-fudo/web.sock
  public_origin: https://your-server.your-tailnet.ts.net:8443 # as in the address bar
  tailscale_user: you@example.com                             # your Tailscale login
  claude_command: /home/you/.local/bin/claude
  claude_token_file: /claude-token
  chrome_command: chromium-headless-shell --no-sandbox
  reports_dir: /reports
  model: sonnet
  max_usd: 1
  max_tool_calls: 25
  max_minutes: 10
```

**Open** `https://your-server.your-tailnet.ts.net:8443` from any device signed in to your Tailscale account. The reports are also in `reports/`.

**Update**: `sudo docker compose pull && sudo docker compose up -d --wait`. Claude Code follows the updates of the server. The token lasts one year: when it is refused, run `claude setup-token` again and replace the content of `claude-token`. After a change in `claude-token` or `config.yml`, run `sudo docker compose restart`.

**Stop**: `sudo docker compose down`, and `sudo tailscale serve --https=8443 off` to remove the address. Do not use `tailscale serve reset` if other services use Tailscale Serve: it removes them all.

What to know about the access:

- Only `tailscale_user` gets in, by the identity header that Tailscale Serve writes. Tailscale identifies a device, not a person: whoever uses one of your devices, and any program on it, the server included, gets in as you.
- The socket and its folder must stay private to your user (`run/` in mode 700, below folders that only you can change): a program that can open the socket can claim to be you.
- Never use `tailscale funnel` or a `ports:` entry for this app. The app also refuses to use the identity header on a network port, and to start when others have any access to `run/`.
- `listen`, `public_origin` and `tailscale_user` go together. If your page is refused, `sudo docker compose logs` shows the name or login that does not match.
- The Chromium sandbox cannot start in a container without extra rights, hence `--no-sandbox`. This browser only opens the reports made by the app, which can neither run a script nor load anything from outside.

### CLI agent (OpenRouter)

Interactive conversational agent that calls FUDO tools to answer questions:

```bash
./bin/mcp-fudo-agent
```

```
Agent FUDO — Autentiko French Tacos
Model: qwen/qwen3-235b-a22b:free
Enter your question (Ctrl+D to quit):

> What were the total sales last week?
```

## Implementation notes

**JWT auth** — obtained via `POST https://auth.fu.do/api`, stored in memory only, automatically refreshed on 401.
Concurrent first calls share one login.

**Rate limit** — every FUDO call is retried after HTTP 429 with backoff (5 s, 15 s, 30 s, 60 s, or `Retry-After` when longer), at most `http.max_retries` times and within `http.retry_budget_seconds` of total waiting per call (default 600 s). FUDO allows about 100 requests per 5 minutes per account, then asks to wait about 270 s.

**Sales fetch** — compact tickets and `group_by` totals read the public API `/v1alpha1/sales` (JSON:API, 500 sales per page, filtered on `createdAt`, product and payment names included), with the same login token. `full=true` reads the web-app `/sales` (30 sales per page), one Santiago day at a time, 3 days in parallel.

**Santiago timezone and date ranges** — dated tools take `t1` and `t2` as `YYYY-MM-DD`, both inclusive. They are converted to the UTC start of the day in `America/Santiago` (daylight saving aware: `T04:00:00.000Z` in winter, `T03:00:00.000Z` in summer); `t2` becomes the start of the day after it. The `/v1alpha1` filters refuse milliseconds and take an inclusive end, so they get whole seconds and the last second of `t2`. The date of an expense is a plain day: the expense tools send `t1` and `t2` as they are. The tz database is embedded with `time/tzdata`, so the binary needs no system zone files.

**Summaries by month** — with `group_by=month`, `get_sales_summary` and `get_expenses_summary` send one FUDO request per calendar month, 3 at a time, and one more for the total of the period (24 months at most, so 25 requests). The answer is `{"months": [{"month", "t1", "t2", "note", "data"}], "total"}`, where `data` and `total` are the answers of FUDO, unchanged. `note` marks a month that is cut by `t1` or `t2`, in progress or in the future. A month that fails, or that FUDO answers without a summary, has an `error` in place of `data` and its name is in `missing_months`; a total that fails gives `total_error`. The call fails when no month could be read. After a rate limit, a refused token or 3 failed requests, no new request starts and the months left are listed as missing. Without `group_by`, the answer of FUDO comes back as it is.

**Expenses by month and category or supplier** — with `group_by=month,category` or `month,provider`, `get_expenses_summary` sends two FUDO requests, whatever the period: `expenses/stats` for the sums, `expenses/summaries` for the total. The answer is `{"group_by", "scope", "category", "provider", "months": [{"month", "t1", "t2", "note", "amount", "count"}], "groups": [{"id", "name", "amount", "count", "by_month": {"2026-01": [amount, count]}}], "total", "period_total", "check"}`.

- Canceled expenses are left out, unpaid ones are counted. `months` has every month of the period, with the notes of the summaries by month; a month that is not in `by_month` is 0.
- `months` and `total` add up the groups of the answer. `period_total` is the total of FUDO without the filters, and `check` starts with `equal`, `different` or `not checked`: it compares that total with all the lines read, before the filters.
- Expenses without a category or a supplier are in a line of their own, `(sans catégorie)` or `(sans fournisseur)`. Groups follow the FUDO id: two suppliers with the same name stay two lines, and a filter on that name keeps both. An id without a name is `(nom inconnu)`.
- `category` and `provider` take a whole name, upper or lower case. An unknown name is an error with the names of the period. A line of FUDO that cannot be read makes the call fail.

**Two API formats** — the older routes (`/sales_summary`, `/sales`, `/products`, `/ingredients`, `/rooms`, `/tables`, `/combo_groups`, `/price_lists`) return plain JSON objects or arrays. All others are under `/v1alpha1` and use JSON:API with `data[]` + `included[]`; the tools flatten them and keep the field names of the older routes.

**Pagination** — `/v1alpha1` lists other than sales are read 500 items at a time with the `page[after]` cursor of `links.next`, until the last page. A read stops with an error after 10,000 items, to protect the FUDO request quota.

## Stack

- Go 1.22+
- [mcp-go](https://github.com/mark3labs/mcp-go) — MCP server implementation
- `net/http` — FUDO API client
- `gopkg.in/yaml.v3` — configuration
