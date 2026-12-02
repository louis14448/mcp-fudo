package tools

import (
	"reflect"
	"testing"
)

func TestDecodeObjects(t *testing.T) {
	arr, err := decodeObjects([]byte(`[{"id":3},{"id":1},5]`))
	if err != nil {
		t.Fatal(err)
	}
	if len(arr) != 2 || arr[0]["id"] != 3.0 || arr[1]["id"] != 1.0 {
		t.Errorf("array order not kept: %v", arr)
	}

	dict, err := decodeObjects([]byte(`{"10":{"id":10},"9":{"id":9},"100":{"id":100}}`))
	if err != nil {
		t.Fatal(err)
	}
	var ids []any
	for _, o := range dict {
		ids = append(ids, o["id"])
	}
	if !reflect.DeepEqual(ids, []any{9.0, 10.0, 100.0}) {
		t.Errorf("indexed objects not sorted numerically: %v", ids)
	}

	if _, err := decodeObjects([]byte(`"x"`)); err == nil {
		t.Error("expected error for a JSON string")
	}
	if objs, err := decodeObjects([]byte(`null`)); err != nil || len(objs) != 0 {
		t.Errorf("null = %v, %v; want empty", objs, err)
	}
}

func TestPick(t *testing.T) {
	in := map[string]any{"id": 1.0, "name": "", "price": nil, "active": false, "other": "x"}
	got := pick(in, "id", "name", "price", "active", "missing")
	want := map[string]any{"id": 1.0, "active": false}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("pick = %v, want %v", got, want)
	}
}

func TestDropNullsDoesNotMutate(t *testing.T) {
	in := map[string]any{"a": nil, "b": map[string]any{"c": nil, "d": 1.0}, "e": []any{map[string]any{"f": nil}}}
	got := dropNulls(in)
	want := map[string]any{"b": map[string]any{"d": 1.0}, "e": []any{map[string]any{}}}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("dropNulls = %v, want %v", got, want)
	}
	if _, ok := in["a"]; !ok {
		t.Error("input modified")
	}
}

func TestCompactJSON(t *testing.T) {
	got, err := compactJSON([]map[string]any{{"name": "Fish & Chips <xl>", "x": nil}})
	if err != nil {
		t.Fatal(err)
	}
	if want := `[{"name":"Fish & Chips <xl>"}]`; got != want {
		t.Errorf("compactJSON = %s, want %s", got, want)
	}
}

func TestBoolParam(t *testing.T) {
	cases := map[any]bool{true: true, false: false, "true": true, "TRUE": true, "1": true, "oui": true, "false": false, "": false, 1.0: false}
	for in, want := range cases {
		if got := boolParam(map[string]any{"k": in}, "k"); got != want {
			t.Errorf("boolParam(%v) = %v, want %v", in, got, want)
		}
	}
	if boolParam(map[string]any{}, "k") {
		t.Error("missing key should be false")
	}
}

func TestSetName(t *testing.T) {
	out := map[string]any{}
	setName(out, "category", 3.0, map[string]string{"3": "FRENCHTAKOS"}, "categoryId")
	setName(out, "kitchen", 9.0, nil, "kitchenId")
	setName(out, "room", nil, nil, "roomId")
	want := map[string]any{"category": "FRENCHTAKOS", "kitchenId": 9.0}
	if !reflect.DeepEqual(out, want) {
		t.Errorf("setName = %v, want %v", out, want)
	}
}
