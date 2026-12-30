package tools

import (
	"context"
	"fmt"
	"net/url"
	"strings"
	"sync"
	"time"

	"github.com/louisbiancherin/mcp-fudo/internal/fudo"
)

// DefaultCatalogTTL is how long a cached referential stays fresh.
const DefaultCatalogTTL = time.Hour

// Catalog kinds: the referential endpoints the Catalog caches.
const (
	kindProducts             = "products"
	kindIngredients          = "ingredients"
	kindPaymentTypes         = "payment_types"
	kindProductCategories    = "product_categories"
	kindIngredientCategories = "ingredient_categories"
	kindRooms                = "rooms"
	kindKitchens             = "kitchens"
	kindCashRegisters        = "cash_registers"
	kindProviders            = "providers"
)

type catalogSource struct {
	path   string
	params url.Values
	// rename maps a /v1alpha1 field to the name the tools use for it.
	rename map[string]string
}

// catalogSources lists where each referential comes from. FUDO moved most of
// them to /v1alpha1 in 2026; the products, ingredients and rooms still answer
// on their old route.
var catalogSources = map[string]catalogSource{
	kindProducts:             {path: "/products", params: url.Values{"a": {"-1"}}},
	kindIngredients:          {path: "/ingredients"},
	kindRooms:                {path: "/rooms"},
	kindPaymentTypes:         {path: v1Prefix + "/payment-methods"},
	kindProductCategories:    {path: v1Prefix + "/product-categories", rename: map[string]string{"parentCategoryId": "parentId"}},
	kindIngredientCategories: {path: v1Prefix + "/ingredient-categories"},
	kindKitchens:             {path: v1Prefix + "/kitchens"},
	// Without fields[...] these two routes answer with ids or names only.
	kindCashRegisters: {path: v1Prefix + "/cash-registers", params: url.Values{"fields[cashRegister]": {"name,active,isDefault"}}},
	kindProviders: {
		path:   v1Prefix + "/providers",
		params: url.Values{"fields[provider]": {"name,active,comment,email,phone,address,fiscalNumber,providerHouseAccountBalance"}},
		rename: map[string]string{"providerHouseAccountBalance": "currentAccountBalance"},
	},
}

// Catalog is an in-memory, TTL-based cache of FUDO referential endpoints.
// It sits on top of fudo.FudoClient and keeps no state in the client.
// It is safe for concurrent use; concurrent loads of one kind fetch once.
type Catalog struct {
	client fudo.FudoClient
	ttl    time.Duration
	now    func() time.Time

	mu      sync.Mutex
	entries map[string]*catalogEntry
}

type catalogEntry struct {
	lock    chan struct{} // holds one value while a caller loads or reads the entry
	fetched time.Time
	raw     []byte
	items   []map[string]any
	names   map[string]string
}

// NewCatalog returns a Catalog that refetches a kind once ttl has elapsed.
// A ttl <= 0 uses DefaultCatalogTTL.
func NewCatalog(client fudo.FudoClient, ttl time.Duration) *Catalog {
	if ttl <= 0 {
		ttl = DefaultCatalogTTL
	}
	return &Catalog{client: client, ttl: ttl, now: time.Now, entries: map[string]*catalogEntry{}}
}

// Raw returns the cached FUDO objects for kind with all their fields: the raw
// response of an old route, or the flattened list of a /v1alpha1 route.
func (c *Catalog) Raw(ctx context.Context, kind string) ([]byte, error) {
	e, err := c.load(ctx, kind)
	if err != nil {
		return nil, err
	}
	return e.raw, nil
}

// Items returns the decoded objects for kind, sorted by id. The maps are
// shared by every caller: read them, never modify them.
func (c *Catalog) Items(ctx context.Context, kind string) ([]map[string]any, error) {
	e, err := c.load(ctx, kind)
	if err != nil {
		return nil, err
	}
	return e.items, nil
}

// Names returns an id -> name lookup for kind. The map is shared: never modify
// it.
func (c *Catalog) Names(ctx context.Context, kind string) (map[string]string, error) {
	e, err := c.load(ctx, kind)
	if err != nil {
		return nil, err
	}
	return e.names, nil
}

// nameLookupTimeout bounds the wait for names: without it a rate-limited
// referential would block for minutes an answer whose data is already read. A
// variable so tests can lower it.
var nameLookupTimeout = 30 * time.Second

// nameLookup resolves names for one tool answer. A referential that fails does
// not fail the tool: the ids stay, and the answer says which names are missing.
type nameLookup struct {
	cat     *Catalog
	missing []string
}

// names returns the names of kind, or nil when they cannot be read.
func (l *nameLookup) names(ctx context.Context, kind string) map[string]string {
	ctx, cancel := context.WithTimeout(ctx, nameLookupTimeout)
	defer cancel()
	names, err := l.cat.Names(ctx, kind)
	if err != nil {
		l.missing = append(l.missing, err.Error()) // names the kind
		return nil
	}
	return names
}

// included returns the names of the resources of type typ that doc includes
// for relationship rel. A reference without a name counts as missing too.
func (l *nameLookup) included(doc jsonAPIDoc, rel, typ string) map[string]string {
	names := v1Names(doc, typ)
	unnamed := map[string]bool{}
	for _, res := range doc.Data {
		if ref := relRef(res, rel); ref != "" {
			if id := strings.TrimPrefix(ref, typ+":"); names[id] == "" {
				unnamed[id] = true
			}
		}
	}
	if len(unnamed) > 0 {
		l.missing = append(l.missing, fmt.Sprintf("%s: %d not named by FUDO", rel, len(unnamed)))
	}
	return names
}

// output encodes data, wrapped with a note when some names are missing.
func (l *nameLookup) output(data any) (string, error) {
	if len(l.missing) == 0 {
		return compactJSON(data)
	}
	return compactJSON(map[string]any{
		"note": "Names missing, ids shown instead: " + strings.Join(l.missing, "; "),
		"data": data,
	})
}

type catalogSnapshot struct {
	raw   []byte
	items []map[string]any
	names map[string]string
}

func (c *Catalog) load(ctx context.Context, kind string) (catalogSnapshot, error) {
	src, ok := catalogSources[kind]
	if !ok {
		return catalogSnapshot{}, fmt.Errorf("unknown catalog kind %q", kind)
	}

	c.mu.Lock()
	e := c.entries[kind]
	if e == nil {
		e = &catalogEntry{lock: make(chan struct{}, 1)}
		c.entries[kind] = e
	}
	c.mu.Unlock()

	select {
	case e.lock <- struct{}{}:
		defer func() { <-e.lock }()
	case <-ctx.Done():
		return catalogSnapshot{}, fmt.Errorf("%s: %w", kind, ctx.Err())
	}
	if e.raw != nil && c.now().Sub(e.fetched) < c.ttl {
		return catalogSnapshot{e.raw, e.items, e.names}, nil
	}

	data, items, err := src.fetch(ctx, c.client)
	if err != nil {
		return catalogSnapshot{}, fmt.Errorf("%s: %w", kind, err)
	}
	e.raw, e.items, e.names, e.fetched = data, items, buildNames(items), c.now()
	return catalogSnapshot{e.raw, e.items, e.names}, nil
}

// fetch reads the referential and returns it encoded and decoded, by id.
func (src catalogSource) fetch(ctx context.Context, client fudo.FudoClient) ([]byte, []map[string]any, error) {
	if !strings.HasPrefix(src.path, v1Prefix+"/") {
		data, err := client.Get(ctx, src.path, src.params)
		if err != nil {
			return nil, nil, err
		}
		items, err := decodeObjects(data)
		return data, items, err
	}
	doc, err := fetchV1List(ctx, client, src.path, src.params)
	if err != nil {
		return nil, nil, err
	}
	items := v1Objects(doc, src.rename)
	sortByID(items)
	data, err := compactJSON(items)
	return []byte(data), items, err
}

// buildNames maps id -> name.
func buildNames(items []map[string]any) map[string]string {
	names := make(map[string]string, len(items))
	for _, it := range items {
		name, _ := it["name"].(string)
		if id := idKey(it["id"]); id != "" && name != "" {
			names[id] = name
		}
	}
	return names
}
