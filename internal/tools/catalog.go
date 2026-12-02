package tools

import (
	"context"
	"fmt"
	"net/url"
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
}

var catalogSources = map[string]catalogSource{
	kindProducts:             {"/products", url.Values{"a": {"-1"}}},
	kindIngredients:          {"/ingredients", nil},
	kindPaymentTypes:         {"/payment_types", nil},
	kindProductCategories:    {"/product_categories", nil},
	kindIngredientCategories: {"/ingredient_categories", nil},
	kindRooms:                {"/rooms", nil},
	kindKitchens:             {"/kitchens", nil},
	kindCashRegisters:        {"/cash_registers", nil},
	kindProviders:            {"/providers", nil},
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
	mu      sync.Mutex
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

// Raw returns the cached raw FUDO response for kind.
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

// Names returns an id -> name lookup for kind (product categories include
// their nested subcategories). The map is shared: never modify it.
func (c *Catalog) Names(ctx context.Context, kind string) (map[string]string, error) {
	e, err := c.load(ctx, kind)
	if err != nil {
		return nil, err
	}
	return e.names, nil
}

// namesOrNil is Names for best-effort name resolution: on error it returns
// nil, and callers then fall back to raw ids.
func (c *Catalog) namesOrNil(ctx context.Context, kind string) map[string]string {
	names, err := c.Names(ctx, kind)
	if err != nil {
		return nil
	}
	return names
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
		e = &catalogEntry{}
		c.entries[kind] = e
	}
	c.mu.Unlock()

	e.mu.Lock()
	defer e.mu.Unlock()
	if e.raw != nil && c.now().Sub(e.fetched) < c.ttl {
		return catalogSnapshot{e.raw, e.items, e.names}, nil
	}

	data, err := c.client.Get(ctx, src.path, src.params)
	if err != nil {
		return catalogSnapshot{}, err
	}
	items, err := decodeObjects(data)
	if err != nil {
		return catalogSnapshot{}, fmt.Errorf("%s: %w", kind, err)
	}
	e.raw, e.items, e.names, e.fetched = data, items, buildNames(items), c.now()
	return catalogSnapshot{e.raw, e.items, e.names}, nil
}

// buildNames maps id -> name, including nested "subcategories".
func buildNames(items []map[string]any) map[string]string {
	names := make(map[string]string, len(items))
	var add func(obj map[string]any)
	add = func(obj map[string]any) {
		if name, ok := obj["name"].(string); ok {
			if id := idKey(obj["id"]); id != "" {
				names[id] = name
			}
		}
		if subs, ok := obj["subcategories"].([]any); ok {
			for _, s := range subs {
				if sub, ok := s.(map[string]any); ok {
					add(sub)
				}
			}
		}
	}
	for _, it := range items {
		add(it)
	}
	return names
}
