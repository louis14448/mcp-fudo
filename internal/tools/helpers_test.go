package tools

import (
	"encoding/json"
	"testing"
	"time"
)

func TestSantiagoDayStart(t *testing.T) {
	tests := []struct {
		input   string
		want    string
		wantErr bool
	}{
		{"2026-05-01", "2026-05-01T04:00:00.000Z", false}, // winter, UTC-4
		{"2026-12-31", "2026-12-31T03:00:00.000Z", false}, // summer, UTC-3
		// Summer ends at 24:00 on 2026-04-04: clocks go back to 23:00.
		{"2026-04-04", "2026-04-04T03:00:00.000Z", false},
		{"2026-04-05", "2026-04-05T04:00:00.000Z", false},
		// Summer starts at 24:00 on 2026-09-05: clocks jump to 01:00, so
		// 2026-09-06 has no local midnight and starts at 01:00 UTC-3.
		{"2026-09-05", "2026-09-05T04:00:00.000Z", false},
		{"2026-09-06", "2026-09-06T04:00:00.000Z", false},
		{"2026-09-07", "2026-09-07T03:00:00.000Z", false},
		{"invalid", "", true},
		{"2026-13-01", "", true},
	}
	for _, tc := range tests {
		d, err := parseDate(tc.input)
		if (err != nil) != tc.wantErr {
			t.Errorf("parseDate(%q) error = %v, wantErr %v", tc.input, err, tc.wantErr)
			continue
		}
		if err != nil {
			continue
		}
		if got := santiagoDayStart(d).UTC().Format(fudoTimeLayout); got != tc.want {
			t.Errorf("santiagoDayStart(%q) = %q, want %q", tc.input, got, tc.want)
		}
	}
}

func TestSantiagoDayStart_isFirstInstantOfDay(t *testing.T) {
	loc := santiagoLocation()
	for d := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC); d.Year() == 2026; d = d.AddDate(0, 0, 1) {
		start := santiagoDayStart(d)
		if got := start.In(loc).Format("2006-01-02"); got != d.Format("2006-01-02") {
			t.Fatalf("santiagoDayStart(%s) = %s, local day %s", d.Format("2006-01-02"), start, got)
		}
		if prev := start.Add(-time.Second).In(loc).Format("2006-01-02"); prev == d.Format("2006-01-02") {
			t.Fatalf("santiagoDayStart(%s) = %s is not the first instant of the day", d.Format("2006-01-02"), start)
		}
	}
}

func TestFudoDayRange(t *testing.T) {
	tests := []struct {
		name, t1, t2, from, to string
		wantErr                bool
	}{
		{"single day is included", "2026-05-08", "2026-05-08", "2026-05-08T04:00:00.000Z", "2026-05-09T04:00:00.000Z", false},
		{"end day is included", "2026-05-01", "2026-05-07", "2026-05-01T04:00:00.000Z", "2026-05-08T04:00:00.000Z", false},
		{"summer", "2026-12-01", "2026-12-31", "2026-12-01T03:00:00.000Z", "2027-01-01T03:00:00.000Z", false},
		{"across summer start", "2026-09-05", "2026-09-06", "2026-09-05T04:00:00.000Z", "2026-09-07T03:00:00.000Z", false},
		{"across summer end", "2026-04-04", "2026-04-05", "2026-04-04T03:00:00.000Z", "2026-04-06T04:00:00.000Z", false},
		{"t2 before t1", "2026-05-08", "2026-05-01", "", "", true},
		{"invalid t1", "01/05/2026", "2026-05-08", "", "", true},
		{"missing t2", "2026-05-01", "", "", "", true},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			from, to, err := fudoDayRange(tc.t1, tc.t2)
			if (err != nil) != tc.wantErr {
				t.Fatalf("error = %v, wantErr %v", err, tc.wantErr)
			}
			if from != tc.from || to != tc.to {
				t.Errorf("fudoDayRange(%s, %s) = %s, %s; want %s, %s", tc.t1, tc.t2, from, to, tc.from, tc.to)
			}
		})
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

// expensesFixture is shaped like the /v1alpha1/expenses/ example in
// FUDO_API_ENDPOINTS.md, with a second payment to exercise to-many resolution.
const expensesFixture = `{
  "data": [
    {
      "type": "Expense",
      "id": "13423",
      "attributes": {"amount": 66250.0, "canceled": null, "createdAt": "2026-05-24T19:44:58Z", "status": "PAID"},
      "relationships": {
        "expenseCategory": {"data": {"type": "ExpenseCategory", "id": "3"}},
        "provider":        {"data": {"type": "Provider", "id": "127"}},
        "paymentMethod":   {"data": {"type": "PaymentMethod", "id": "7"}},
        "payments":        {"data": [{"type": "Payment", "id": "160497"}, {"type": "Payment", "id": "160498"}]},
        "recurringExpense":{"data": null}
      }
    }
  ],
  "included": [
    {"type": "Provider", "id": "127", "attributes": {"name": "NOM FOURNISSEUR"}},
    {"type": "ExpenseCategory", "id": "3", "attributes": {"name": "NOM CATEGORIE"}},
    {"type": "PaymentMethod", "id": "7", "attributes": {"name": "Transferencia", "code": "transferencia"}},
    {"type": "Payment", "id": "160497", "attributes": {"amount": 60000.0, "paid_at": "2026-04-23T12:00:00Z", "canceled": null}},
    {"type": "Payment", "id": "160498", "attributes": {"amount": 6250.0, "paid_at": "2026-04-24T12:00:00Z", "canceled": null}}
  ],
  "meta": {"total": 1, "page": 1, "size": 50}
}`

func TestResolveJSONAPI_toManyRelationship(t *testing.T) {
	var doc jsonAPIDoc
	if err := json.Unmarshal([]byte(expensesFixture), &doc); err != nil {
		t.Fatal(err)
	}
	result := resolveJSONAPI(doc)
	if len(result) != 1 {
		t.Fatalf("expected 1 item, got %d", len(result))
	}
	item := result[0]

	payments, ok := item["payments"].([]map[string]any)
	if !ok {
		t.Fatalf("payments not resolved, got %T", item["payments"])
	}
	if len(payments) != 2 || payments[0]["amount"] != 60000.0 || payments[1]["amount"] != 6250.0 {
		t.Errorf("payments = %v, want amounts 60000 and 6250 in order", payments)
	}
	if p, _ := item["provider"].(map[string]any); p["name"] != "NOM FOURNISSEUR" {
		t.Errorf("provider = %v, want NOM FOURNISSEUR", item["provider"])
	}
	if pm, _ := item["paymentMethod"].(map[string]any); pm["code"] != "transferencia" {
		t.Errorf("paymentMethod = %v, want code transferencia", item["paymentMethod"])
	}
	if _, present := item["recurringExpense"]; present {
		t.Errorf("null to-one relationship should stay absent, got %v", item["recurringExpense"])
	}
}

func TestResolveJSONAPI_emptyToManyIsEmptyList(t *testing.T) {
	doc := jsonAPIDoc{Data: []jsonAPIResource{{
		Type: "Expense", ID: "1",
		Relationships: map[string]jsonAPIRelation{"payments": {Data: []any{}}},
	}}}
	payments, ok := resolveJSONAPI(doc)[0]["payments"].([]map[string]any)
	if !ok || len(payments) != 0 {
		t.Errorf("payments = %#v, want empty list", resolveJSONAPI(doc)[0]["payments"])
	}
}
