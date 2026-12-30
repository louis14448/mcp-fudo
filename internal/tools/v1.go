package tools

// Reading the JSON:API lists of FUDO's /v1alpha1 routes: every page, then one
// flat object per resource. /v1alpha1/sales has its own reader (sales_v1.go).

import (
	"context"
	"encoding/json"
	"fmt"
	"maps"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/louisbiancherin/mcp-fudo/internal/fudo"
)

// v1Prefix is the base path of the current FUDO API.
const v1Prefix = "/v1alpha1"

// maxV1ListPages bounds the pages of one list read (20,000 items). FUDO allows
// about 100 requests per 5 minutes, shared with its web app, so a longer read
// must fail with a clear message instead of using up the quota. A variable so
// tests can lower it.
var maxV1ListPages = 40

// fetchV1List reads every page of a /v1alpha1 list and returns them as one
// document. Like the FUDO web app it pages with a cursor: page[after] is empty
// on the first page, then comes from links.next. params is not modified.
func fetchV1List(ctx context.Context, client fudo.FudoClient, path string, params url.Values) (jsonAPIDoc, error) {
	p := maps.Clone(params)
	if p == nil {
		p = url.Values{}
	}
	p.Set("page[size]", strconv.Itoa(v1PageSize))
	var all jsonAPIDoc
	seen := map[string]bool{}
	cursor := ""
	for page := 1; page <= maxV1ListPages; page++ {
		p.Set("page[after]", cursor)
		data, err := client.Get(ctx, path, maps.Clone(p))
		if err != nil {
			return jsonAPIDoc{}, err
		}
		var doc jsonAPIDoc
		if err := json.Unmarshal(data, &doc); err != nil {
			return jsonAPIDoc{}, fmt.Errorf("parse %s page %d: %w", path, page, err)
		}
		for _, res := range doc.Data {
			if !seen[res.ID] {
				seen[res.ID] = true
				all.Data = append(all.Data, res)
			}
		}
		all.Included = append(all.Included, doc.Included...)
		next := doc.nextCursor()
		if next == "" {
			// A full page without any links may hide more items.
			if doc.Links == nil && len(doc.Data) >= v1PageSize {
				return jsonAPIDoc{}, fmt.Errorf("%s: page %d is full and FUDO gave no link to a next page, stopped so the result is not silently truncated", path, page)
			}
			return all, nil
		}
		if next == cursor {
			return jsonAPIDoc{}, fmt.Errorf("%s: page %d links to itself, stopped so the result is not silently truncated", path, page)
		}
		cursor = next
	}
	return jsonAPIDoc{}, fmt.Errorf("%s: more than %d items, stopped to protect the FUDO request quota; use a shorter period", path, maxV1ListPages*v1PageSize)
}

// nextCursor returns the page[after] value of links.next, or "" on the last page.
func (d jsonAPIDoc) nextCursor() string {
	next, _ := d.Links["next"].(string)
	_, query, ok := strings.Cut(next, "?")
	if !ok {
		return ""
	}
	values, err := url.ParseQuery(query)
	if err != nil {
		return ""
	}
	return values.Get("page[after]")
}

// v1Objects flattens the resources of doc: numeric id, attributes, and each
// to-one relationship as "<name>Id". Attributes ending in "At" are times: FUDO
// sends UTC, the result has Santiago time. rename maps a field to the name the
// tools use for it.
func v1Objects(doc jsonAPIDoc, rename map[string]string) []map[string]any {
	name := func(field string) string {
		if n, ok := rename[field]; ok {
			return n
		}
		return field
	}
	out := make([]map[string]any, len(doc.Data))
	for i, res := range doc.Data {
		obj := make(map[string]any, len(res.Attributes)+len(res.Relationships)+1)
		for k, v := range res.Attributes {
			if strings.HasSuffix(k, "At") {
				if t := attrTime(res.Attributes, k); !t.IsZero() {
					v = t.Format(time.RFC3339)
				}
			}
			obj[name(k)] = v
		}
		for rel, r := range res.Relationships {
			if ref, ok := r.Data.(map[string]any); ok {
				if id, _ := ref["id"].(string); id != "" {
					obj[name(rel+"Id")] = jsonID(id)
				}
			}
		}
		obj["id"] = jsonID(res.ID)
		out[i] = obj
	}
	return out
}

// v1Names maps id to name for the included resources of one JSON:API type.
func v1Names(doc jsonAPIDoc, resourceType string) map[string]string {
	names := map[string]string{}
	for _, inc := range doc.Included {
		if n := attrStr(inc.Attributes, "name"); inc.Type == resourceType && n != "" {
			names[inc.ID] = n
		}
	}
	return names
}

// v1DayFilter is the inclusive date filter of the /v1alpha1 routes for the
// Santiago days t1 to t2. These routes take lte and refuse milliseconds (HTTP
// 400, checked live 2026-12-30), so the bound is the last second of t2.
func v1DayFilter(t1, t2 string) (string, error) {
	from, to, err := dayRange(t1, t2)
	if err != nil {
		return "", err
	}
	return fmt.Sprintf("and(gte.%s,lte.%s)", from.Format(v1SaleFilterLayout), to.Add(-time.Second).Format(v1SaleFilterLayout)), nil
}
