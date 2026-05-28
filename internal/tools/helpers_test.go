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
				Type:       "Expense",
				ID:         "1",
				Attributes: map[string]any{"amount": 100.0},
				Relationships: map[string]jsonAPIRelation{
					"provider": {Data: map[string]any{"type": "Provider", "id": "5"}},
				},
			},
		},
		Included: []jsonAPIResource{
			{Type: "Provider", ID: "5", Attributes: map[string]any{"name": "PROVEEDOR DEMO"}},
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
	if provider["name"] != "PROVEEDOR DEMO" {
		t.Errorf("provider.name = %v, want PROVEEDOR DEMO", provider["name"])
	}
}
