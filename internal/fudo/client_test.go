package fudo

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"testing"
	"time"
)

// testServer creates a mock FUDO server. authToken is the token it issues.
// If Authorization header doesn't match, it returns 401.
func testServer(t *testing.T, token string, paths map[string]http.HandlerFunc) *httptest.Server {
	t.Helper()
	return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/authenticate" {
			json.NewEncoder(w).Encode(map[string]string{"token": token})
			return
		}
		if r.Header.Get("Authorization") != "Bearer "+token {
			http.Error(w, "unauthorized", http.StatusUnauthorized)
			return
		}
		if h, ok := paths[r.URL.Path]; ok {
			h(w, r)
			return
		}
		http.NotFound(w, r)
	}))
}

func TestClient_Get_authenticatesOnFirstCall(t *testing.T) {
	srv := testServer(t, "tok1", map[string]http.HandlerFunc{
		"/sales": func(w http.ResponseWriter, r *http.Request) {
			json.NewEncoder(w).Encode(map[string]string{"ok": "true"})
		},
	})
	defer srv.Close()

	c := New(srv.URL, "user", "pass", 5*time.Second)
	data, err := c.Get(context.Background(), "/sales", url.Values{})
	if err != nil {
		t.Fatalf("Get() error = %v", err)
	}
	if len(data) == 0 {
		t.Error("expected non-empty response")
	}
}

func TestClient_Get_reAuthOn401(t *testing.T) {
	calls := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/authenticate":
			json.NewEncoder(w).Encode(map[string]string{"token": "new-tok"})
		case "/data":
			calls++
			if r.Header.Get("Authorization") == "Bearer expired-tok" {
				http.Error(w, "unauthorized", http.StatusUnauthorized)
				return
			}
			json.NewEncoder(w).Encode(map[string]string{"ok": "true"})
		}
	}))
	defer srv.Close()

	c := New(srv.URL, "user", "pass", 5*time.Second)
	c.token = "expired-tok"

	_, err := c.Get(context.Background(), "/data", nil)
	if err != nil {
		t.Fatalf("Get() error = %v", err)
	}
	if calls != 2 {
		t.Errorf("expected 2 calls to /data (expired + retry), got %d", calls)
	}
}

func TestClient_Post(t *testing.T) {
	var received map[string]any
	srv := testServer(t, "tok", map[string]http.HandlerFunc{
		"/v1alpha1/expenses/summaries": func(w http.ResponseWriter, r *http.Request) {
			json.NewDecoder(r.Body).Decode(&received)
			json.NewEncoder(w).Encode(map[string]string{"result": "ok"})
		},
	})
	defer srv.Close()

	c := New(srv.URL, "user", "pass", 5*time.Second)
	body := map[string]any{"data": map[string]string{"type": "ExpensesSummary"}}
	_, err := c.Post(context.Background(), "/v1alpha1/expenses/summaries", body)
	if err != nil {
		t.Fatalf("Post() error = %v", err)
	}
	if received["data"] == nil {
		t.Error("expected server to receive POST body")
	}
}
