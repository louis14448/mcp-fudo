package tools

import (
	"context"
	"errors"
	"net/url"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func TestCatalog_cacheHitAndExpiry(t *testing.T) {
	client := newFixtureClient(t, nil)
	cat := NewCatalog(client, time.Hour)
	now := time.Date(2026, 6, 1, 12, 0, 0, 0, time.UTC)
	cat.now = func() time.Time { return now }
	ctx := context.Background()

	for i := 0; i < 3; i++ {
		if _, err := cat.Items(ctx, kindKitchens); err != nil {
			t.Fatal(err)
		}
	}
	if n := client.callCount("/v1alpha1/kitchens"); n != 1 {
		t.Fatalf("fetches within TTL = %d, want 1", n)
	}

	now = now.Add(59 * time.Minute)
	if _, err := cat.Names(ctx, kindKitchens); err != nil {
		t.Fatal(err)
	}
	if n := client.callCount("/v1alpha1/kitchens"); n != 1 {
		t.Fatalf("fetches before expiry = %d, want 1", n)
	}

	now = now.Add(time.Minute)
	if _, err := cat.Raw(ctx, kindKitchens); err != nil {
		t.Fatal(err)
	}
	if n := client.callCount("/v1alpha1/kitchens"); n != 2 {
		t.Fatalf("fetches after expiry = %d, want 2", n)
	}
}

func TestCatalog_kindsAreIndependent(t *testing.T) {
	client := newFixtureClient(t, nil)
	cat := NewCatalog(client, time.Hour)
	ctx := context.Background()
	for _, kind := range []string{kindRooms, kindKitchens, kindRooms} {
		if _, err := cat.Items(ctx, kind); err != nil {
			t.Fatal(err)
		}
	}
	if client.callCount("/rooms") != 1 || client.callCount("/v1alpha1/kitchens") != 1 {
		t.Errorf("calls = %v, want one per kind", client.calls)
	}
}

func TestCatalog_productsParams(t *testing.T) {
	client := newFixtureClient(t, nil)
	if _, err := NewCatalog(client, time.Hour).Items(context.Background(), kindProducts); err != nil {
		t.Fatal(err)
	}
	if got := client.params["/products"].Get("a"); got != "-1" {
		t.Errorf("a = %q, want -1 (inactive products included)", got)
	}
}

func TestCatalog_concurrentLoadsFetchOnce(t *testing.T) {
	var fetches atomic.Int32
	mock := &mockClient{
		getFunc: func(ctx context.Context, path string, params url.Values) ([]byte, error) {
			fetches.Add(1)
			time.Sleep(10 * time.Millisecond)
			return []byte(`{"data":[{"type":"Kitchen","id":"1","attributes":{"name":"Barra"}}]}`), nil
		},
	}
	cat := NewCatalog(mock, time.Hour)
	var wg sync.WaitGroup
	for i := 0; i < 50; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			names, err := cat.Names(context.Background(), kindKitchens)
			if err != nil || names["1"] != "Barra" {
				t.Errorf("Names = %v, %v", names, err)
			}
		}()
	}
	wg.Wait()
	if n := fetches.Load(); n != 1 {
		t.Errorf("fetches = %d, want 1", n)
	}
}

func TestCatalog_errorsAreNotCached(t *testing.T) {
	fail := true
	mock := &mockClient{
		getFunc: func(ctx context.Context, path string, params url.Values) ([]byte, error) {
			if fail {
				return nil, errors.New("boom")
			}
			return []byte(`{"data":[{"type":"Kitchen","id":"1","attributes":{"name":"Barra"}}]}`), nil
		},
	}
	cat := NewCatalog(mock, time.Hour)
	if _, err := cat.Items(context.Background(), kindKitchens); err == nil {
		t.Fatal("expected error")
	}
	fail = false
	items, err := cat.Items(context.Background(), kindKitchens)
	if err != nil || len(items) != 1 {
		t.Fatalf("Items = %v, %v; want 1 item after recovery", items, err)
	}
}

func TestCatalog_unknownKind(t *testing.T) {
	if _, err := NewCatalog(&mockClient{}, 0).Items(context.Background(), "guests"); err == nil {
		t.Error("expected error for uncached kind")
	}
}

func TestCatalog_namesIncludeSubcategories(t *testing.T) {
	names, err := NewCatalog(newFixtureClient(t, nil), time.Hour).Names(context.Background(), kindProductCategories)
	if err != nil {
		t.Fatal(err)
	}
	for id, want := range map[string]string{"6": "BEBIDAS DEMO", "38": "JUGOS DEMO"} {
		if names[id] != want {
			t.Errorf("names[%s] = %q, want %q", id, names[id], want)
		}
	}
}
