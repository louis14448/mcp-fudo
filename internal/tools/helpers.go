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
