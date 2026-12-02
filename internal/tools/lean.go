package tools

// Shared helpers that turn raw FUDO JSON into lean, token-cheap tool output.
// They are generic on purpose so other tools (get_sales included) can reuse
// them: decode, pick a few fields, resolve names through the Catalog, encode.

import (
	"bytes"
	"encoding/json"
	"fmt"
	"math"
	"sort"
	"strconv"
	"strings"
)

// decodeObjects decodes a FUDO response that is either an array of objects or
// an object indexed by id ({"12": {...}}). Array order is kept; indexed
// objects are sorted by numeric id so the output is deterministic.
// Non-object entries are skipped.
func decodeObjects(data []byte) ([]map[string]any, error) {
	var raw any
	if err := json.Unmarshal(data, &raw); err != nil {
		return nil, fmt.Errorf("decode FUDO response: %w", err)
	}
	var out []map[string]any
	switch v := raw.(type) {
	case []any:
		out = make([]map[string]any, 0, len(v))
		for _, e := range v {
			if obj, ok := e.(map[string]any); ok {
				out = append(out, obj)
			}
		}
	case map[string]any:
		out = make([]map[string]any, 0, len(v))
		for _, e := range v {
			if obj, ok := e.(map[string]any); ok {
				out = append(out, obj)
			}
		}
		sortByID(out)
	case nil:
	default:
		return nil, fmt.Errorf("decode FUDO response: unexpected JSON %T", raw)
	}
	return out, nil
}

// sortByID sorts objects by their "id" field, numerically when possible.
func sortByID(objs []map[string]any) {
	sort.SliceStable(objs, func(i, j int) bool {
		a, b := idKey(objs[i]["id"]), idKey(objs[j]["id"])
		na, errA := strconv.ParseFloat(a, 64)
		nb, errB := strconv.ParseFloat(b, 64)
		if errA == nil && errB == nil {
			return na < nb
		}
		return a < b
	})
}

// idKey normalizes a JSON id (number or string) to a map key. Nil gives "".
func idKey(v any) string {
	switch id := v.(type) {
	case nil:
		return ""
	case string:
		return id
	case float64:
		return strconv.FormatFloat(id, 'f', -1, 64)
	case json.Number:
		return id.String()
	default:
		return fmt.Sprint(id)
	}
}

// pick copies the given keys from obj into a new map, skipping null and
// empty-string values. obj is never modified.
func pick(obj map[string]any, keys ...string) map[string]any {
	out := make(map[string]any, len(keys))
	for _, k := range keys {
		v, ok := obj[k]
		if !ok || v == nil {
			continue
		}
		if s, isStr := v.(string); isStr && s == "" {
			continue
		}
		out[k] = v
	}
	return out
}

// setName writes names[id] under nameKey when the id resolves; otherwise it
// keeps the raw id under idKeyName so the information is never lost.
func setName(out map[string]any, nameKey string, id any, names map[string]string, idKeyName string) {
	if id == nil {
		return
	}
	if n := names[idKey(id)]; n != "" {
		out[nameKey] = n
		return
	}
	out[idKeyName] = id
}

// nestedID returns obj[key]["id"] when obj[key] is an object (an embedded
// FUDO resource), else obj[key] itself when it is a scalar id, else nil.
func nestedID(obj map[string]any, key string) any {
	switch v := obj[key].(type) {
	case map[string]any:
		return v["id"]
	case nil:
		return nil
	default:
		return v
	}
}

// dropNulls returns a copy of v with every null object member removed, at
// any depth. Input values are never modified.
func dropNulls(v any) any {
	switch t := v.(type) {
	case map[string]any:
		out := make(map[string]any, len(t))
		for k, e := range t {
			if e == nil {
				continue
			}
			out[k] = dropNulls(e)
		}
		return out
	case []map[string]any:
		out := make([]any, len(t))
		for i, e := range t {
			out[i] = dropNulls(e)
		}
		return out
	case []any:
		out := make([]any, len(t))
		for i, e := range t {
			out[i] = dropNulls(e)
		}
		return out
	default:
		return v
	}
}

// compactJSON encodes v as compact JSON with nulls dropped and without HTML
// escaping (FUDO names contain "&").
func compactJSON(v any) (string, error) {
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(dropNulls(v)); err != nil {
		return "", fmt.Errorf("encode output: %w", err)
	}
	return strings.TrimSuffix(buf.String(), "\n"), nil
}

// boolParam reads an optional boolean tool argument. MCP clients may send a
// JSON boolean or a string ("true", "1", "yes"); anything else is false.
func boolParam(params map[string]any, key string) bool {
	switch v := params[key].(type) {
	case bool:
		return v
	case string:
		switch strings.ToLower(strings.TrimSpace(v)) {
		case "true", "1", "yes", "oui":
			return true
		}
	}
	return false
}

// round4 rounds to 4 decimals to hide float noise in summed quantities.
func round4(x float64) float64 {
	return math.Round(x*1e4) / 1e4
}
