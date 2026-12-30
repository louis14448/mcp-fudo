package fudo

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"sync/atomic"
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

// recordSleep replaces the client's sleep with one that records the waits
// and returns at once.
func recordSleep(c *Client) *[]time.Duration {
	var waits []time.Duration
	c.jitter = func(d time.Duration) time.Duration { return d }
	c.sleep = func(_ context.Context, d time.Duration) error {
		waits = append(waits, d)
		return nil
	}
	return &waits
}

func TestClient_retriesOnRateLimit(t *testing.T) {
	var calls atomic.Int32
	srv := testServer(t, "tok", map[string]http.HandlerFunc{
		"/sales": func(w http.ResponseWriter, r *http.Request) {
			if calls.Add(1) <= 2 {
				w.WriteHeader(http.StatusTooManyRequests)
				return
			}
			w.Write([]byte(`{}`))
		},
	})
	defer srv.Close()

	c := New(srv.URL, "user", "pass", 5*time.Second)
	waits := recordSleep(c)
	if _, err := c.Get(context.Background(), "/sales", nil); err != nil {
		t.Fatalf("Get() error = %v", err)
	}
	if calls.Load() != 3 {
		t.Errorf("calls = %d, want 3", calls.Load())
	}
	want := []time.Duration{5 * time.Second, 15 * time.Second}
	if fmt.Sprint(*waits) != fmt.Sprint(want) {
		t.Errorf("waits = %v, want %v", *waits, want)
	}
}

func TestClient_rateLimitStopsAfterMaxRetries(t *testing.T) {
	var calls atomic.Int32
	srv := testServer(t, "tok", map[string]http.HandlerFunc{
		"/sales": func(w http.ResponseWriter, r *http.Request) {
			calls.Add(1)
			w.WriteHeader(http.StatusTooManyRequests)
		},
	})
	defer srv.Close()

	c := New(srv.URL, "user", "pass", 5*time.Second, WithRetry(2, time.Hour))
	recordSleep(c)
	_, err := c.Get(context.Background(), "/sales", nil)
	if !errors.Is(err, ErrRateLimit) {
		t.Fatalf("err = %v, want ErrRateLimit", err)
	}
	if calls.Load() != 3 {
		t.Errorf("calls = %d, want 3 (1 + 2 retries)", calls.Load())
	}
}

func TestClient_rateLimitRespectsBudgetAndRetryAfter(t *testing.T) {
	var calls atomic.Int32
	srv := testServer(t, "tok", map[string]http.HandlerFunc{
		"/sales": func(w http.ResponseWriter, r *http.Request) {
			calls.Add(1)
			w.Header().Set("Retry-After", "20")
			w.WriteHeader(http.StatusTooManyRequests)
		},
	})
	defer srv.Close()

	// Retry-After 20 s beats the 5 s first step; a second 20 s wait would
	// pass the 30 s budget, so the call gives up after two attempts.
	c := New(srv.URL, "user", "pass", 5*time.Second, WithRetry(10, 30*time.Second))
	waits := recordSleep(c)
	_, err := c.Get(context.Background(), "/sales", nil)
	if !errors.Is(err, ErrRateLimit) || !strings.Contains(err.Error(), "budget") {
		t.Fatalf("err = %v, want ErrRateLimit with budget message", err)
	}
	if calls.Load() != 2 {
		t.Errorf("calls = %d, want 2", calls.Load())
	}
	if fmt.Sprint(*waits) != fmt.Sprint([]time.Duration{20 * time.Second}) {
		t.Errorf("waits = %v, want [20s]", *waits)
	}
}

func TestClient_rateLimitStopsOnContextCancel(t *testing.T) {
	srv := testServer(t, "tok", map[string]http.HandlerFunc{
		"/sales": func(w http.ResponseWriter, r *http.Request) {
			w.WriteHeader(http.StatusTooManyRequests)
		},
	})
	defer srv.Close()

	c := New(srv.URL, "user", "pass", 5*time.Second)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	start := time.Now()
	_, err := c.Get(ctx, "/sales", nil)
	if err == nil {
		t.Fatal("expected an error")
	}
	if time.Since(start) > 2*time.Second {
		t.Errorf("call took %s, want an immediate return", time.Since(start))
	}
}

func TestClient_firstLoginIsSingleFlight(t *testing.T) {
	var auths atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/authenticate" {
			auths.Add(1)
			time.Sleep(20 * time.Millisecond)
			json.NewEncoder(w).Encode(map[string]string{"token": "tok"})
			return
		}
		if r.Header.Get("Authorization") != "Bearer tok" {
			http.Error(w, "unauthorized", http.StatusUnauthorized)
			return
		}
		w.Write([]byte(`{}`))
	}))
	defer srv.Close()

	c := New(srv.URL, "user", "pass", 5*time.Second)
	var wg sync.WaitGroup
	for i := 0; i < 8; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if _, err := c.Get(context.Background(), "/data", nil); err != nil {
				t.Errorf("Get() error = %v", err)
			}
		}()
	}
	wg.Wait()
	if auths.Load() != 1 {
		t.Errorf("authentications = %d, want 1", auths.Load())
	}
}

func TestClient_loginWaiterHonorsContext(t *testing.T) {
	release := make(chan struct{})
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/authenticate" {
			<-release
			json.NewEncoder(w).Encode(map[string]string{"token": "tok"})
			return
		}
		w.Write([]byte(`{}`))
	}))
	defer srv.Close()
	defer close(release)

	c := New(srv.URL, "user", "pass", 5*time.Second)
	ctx, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
	defer cancel()
	start := time.Now()
	_, err := c.Get(ctx, "/data", nil)
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("err = %v, want DeadlineExceeded", err)
	}
	if time.Since(start) > time.Second {
		t.Errorf("waited %s for a stuck login", time.Since(start))
	}
}

func TestClient_emptyTokenIsAnError(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Write([]byte(`{}`))
	}))
	defer srv.Close()

	c := New(srv.URL, "user", "pass", 5*time.Second)
	if _, err := c.Get(context.Background(), "/data", nil); err == nil || !strings.Contains(err.Error(), "no token") {
		t.Errorf("err = %v, want a no-token error", err)
	}
}

func TestClient_loginRateLimitIsRetried(t *testing.T) {
	var auths atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/authenticate" {
			if auths.Add(1) == 1 {
				w.Header().Set("Retry-After", "40")
				w.WriteHeader(http.StatusTooManyRequests)
				return
			}
			json.NewEncoder(w).Encode(map[string]string{"token": "tok"})
			return
		}
		w.Write([]byte(`{}`))
	}))
	defer srv.Close()

	c := New(srv.URL, "user", "pass", 5*time.Second)
	waits := recordSleep(c)
	if _, err := c.Get(context.Background(), "/data", nil); err != nil {
		t.Fatalf("Get() error = %v", err)
	}
	if auths.Load() != 2 {
		t.Errorf("authentications = %d, want 2", auths.Load())
	}
	if fmt.Sprint(*waits) != "[40s]" {
		t.Errorf("waits = %v, want the login Retry-After [40s]", *waits)
	}
}

func TestAddJitter(t *testing.T) {
	for i := 0; i < 100; i++ {
		if d := addJitter(10 * time.Second); d < 10*time.Second || d > 11*time.Second {
			t.Fatalf("addJitter(10s) = %s, want 10s..11s", d)
		}
	}
}

func TestLoginURLFor(t *testing.T) {
	for base, want := range map[string]string{
		"https://api.fu.do":          "https://auth.fu.do/api",
		"https://api.fu.do/":         "https://auth.fu.do/api",
		"http://127.0.0.1:8080":      "http://127.0.0.1:8080/authenticate",
		"https://api.fu.do.evil.com": "https://api.fu.do.evil.com/authenticate",
	} {
		if got := New(base, "u", "p", time.Second).loginURL; got != want {
			t.Errorf("login of %s = %s, want %s", base, got, want)
		}
	}
}

func TestAuthenticate_NeverFollowsARedirect(t *testing.T) {
	reached := false
	other := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { reached = true }))
	defer other.Close()
	srv := httptest.NewServer(http.RedirectHandler(other.URL, http.StatusTemporaryRedirect))
	defer srv.Close()
	if _, err := New(srv.URL, "u", "p", time.Second).Get(context.Background(), "/x", nil); err == nil || reached {
		t.Errorf("err = %v, other host reached = %v", err, reached)
	}
}
