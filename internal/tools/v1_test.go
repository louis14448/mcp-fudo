package tools

import (
	"context"
	"fmt"
	"net/url"
	"reflect"
	"strings"
	"testing"
)

// pagedClient serves one /v1alpha1 list from pages keyed by page[after].
func pagedClient(t *testing.T, path string, pages map[string]string, queries *[]url.Values) *mockClient {
	t.Helper()
	return &mockClient{getFunc: func(_ context.Context, got string, params url.Values) ([]byte, error) {
		if got != path {
			t.Errorf("path = %q, want %q", got, path)
		}
		if queries != nil {
			*queries = append(*queries, params)
		}
		page, ok := pages[params.Get("page[after]")]
		if !ok {
			return nil, fmt.Errorf("unexpected cursor %q", params.Get("page[after]"))
		}
		return []byte(page), nil
	}}
}

func TestFetchV1List_followsTheCursor(t *testing.T) {
	var queries []url.Values
	client := pagedClient(t, "/v1alpha1/things", map[string]string{
		"":     `{"data":[{"type":"Thing","id":"1"},{"type":"Thing","id":"2"}],"included":[{"type":"Kind","id":"7","attributes":{"name":"A"}}],"links":{"next":"https://example.test/things?page%5Bafter%5D=c%2B2&page%5Bsize%5D=500"}}`,
		"c+2":  `{"data":[{"type":"Thing","id":"2"},{"type":"Thing","id":"3"}],"links":{"next":"/things?page[after]=last"}}`,
		"last": `{"data":[{"type":"Thing","id":"4"}],"links":{"next":null}}`,
	}, &queries)
	params := url.Values{"sort": {"id"}}
	doc, err := fetchV1List(context.Background(), client, "/v1alpha1/things", params)
	if err != nil {
		t.Fatal(err)
	}
	var ids []string
	for _, res := range doc.Data {
		ids = append(ids, res.ID)
	}
	if want := []string{"1", "2", "3", "4"}; !reflect.DeepEqual(ids, want) {
		t.Errorf("ids = %v, want %v", ids, want)
	}
	if len(doc.Included) != 1 {
		t.Errorf("included = %v, want 1", doc.Included)
	}
	if len(queries) != 3 || !queries[0].Has("page[after]") || queries[0].Get("page[size]") != "500" || queries[2].Get("sort") != "id" {
		t.Errorf("queries = %v", queries)
	}
	if len(params) != 1 {
		t.Errorf("caller's params were modified: %v", params)
	}
}

func TestFetchV1List_neverTruncatesSilently(t *testing.T) {
	full := `{"data":[` + strings.TrimSuffix(func() string {
		var b strings.Builder
		for i := range v1PageSize {
			fmt.Fprintf(&b, `{"type":"Thing","id":"%d"},`, i)
		}
		return b.String()
	}(), ",") + `]`
	defer func(n int) { maxV1ListPages = n }(maxV1ListPages)
	maxV1ListPages = 2
	cases := map[string]struct {
		pages map[string]string
		want  string
	}{
		"full page without links": {map[string]string{"": full + `}`}, "no link to a next page"},
		"loop":                    {map[string]string{"": `{"data":[],"links":{"next":"?page[after]=a"}}`, "a": `{"data":[],"links":{"next":"?page[after]=a"}}`}, "links to itself"},
		"too many pages":          {map[string]string{"": `{"data":[],"links":{"next":"?page[after]=a"}}`, "a": `{"data":[],"links":{"next":"?page[after]=b"}}`}, "shorter period"},
		"next is an object":       {map[string]string{"": `{"data":[],"links":{"next":{"href":"?page[after]=b"}}}`}, "no readable cursor"},
		"next without cursor":     {map[string]string{"": `{"data":[],"links":{"next":"?page[number]=2"}}`}, "no readable cursor"},
		"broken next":             {map[string]string{"": `{"data":[],"links":{"next":"?page[after]=b;c"}}`}, "no readable cursor"},
		"no data list":            {map[string]string{"": `{"errors":[{"detail":"x"}]}`}, "no data list"},
		"not JSON":                {map[string]string{"": `<html>`}, "parse /v1alpha1/things page 1"},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			_, err := fetchV1List(context.Background(), pagedClient(t, "/v1alpha1/things", tc.pages, nil), "/v1alpha1/things", nil)
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Errorf("error = %v, want %q", err, tc.want)
			}
		})
	}
	// A full page that says it is the last one is complete.
	if doc, err := fetchV1List(context.Background(), pagedClient(t, "/v1alpha1/things", map[string]string{"": full + `,"links":{"self":"x"}}`}, nil), "/v1alpha1/things", nil); err != nil || len(doc.Data) != v1PageSize {
		t.Errorf("full last page: %d items, %v", len(doc.Data), err)
	}
}

func TestV1Objects(t *testing.T) {
	doc := jsonAPIDoc{Data: []jsonAPIResource{{
		ID:         "12",
		Attributes: map[string]any{"createdAt": "2026-06-10T02:00:00Z", "closedAt": nil, "expenditure": 5.0},
		Relationships: map[string]jsonAPIRelation{
			"paymentMethod": {Data: map[string]any{"type": "PaymentMethod", "id": "4"}},
			"parent":        {Data: nil},
			"tags":          {Data: []any{}},
		},
	}}}
	got := v1Objects(doc, map[string]string{"expenditure": "outcome", "paymentMethodId": "paymentTypeId"})
	want := []map[string]any{{
		"id": int64(12), "createdAt": "2026-06-09T22:00:00-04:00", "closedAt": nil, "outcome": 5.0, "paymentTypeId": int64(4),
	}}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("v1Objects = %v, want %v", got, want)
	}
}
