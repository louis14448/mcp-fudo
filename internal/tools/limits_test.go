package tools

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/louisbiancherin/mcp-fudo/internal/fudo"
)

// fakeFudo is a FUDO server that counts its requests. A request for a path
// other than the login first runs onData.
func fakeFudo(t *testing.T, onData func(r *http.Request)) (*fudo.Client, *atomic.Int64) {
	t.Helper()
	var requests atomic.Int64
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests.Add(1)
		if r.URL.Path == "/authenticate" {
			_, _ = w.Write([]byte(`{"token":"t"}`))
			return
		}
		if onData != nil {
			onData(r)
		}
		_, _ = w.Write([]byte(`{}`))
	}))
	t.Cleanup(srv.Close)
	return fudo.New(srv.URL, "u", "p", 5*time.Second), &requests
}

func toolNamed(t *testing.T, defs []Definition, name string) Definition {
	t.Helper()
	for _, d := range defs {
		if d.Name == name {
			return d
		}
	}
	t.Fatalf("no tool %s", name)
	return Definition{}
}

var summaryArgs = map[string]any{"t1": "2026-01-01", "t2": "2026-01-02"}

func TestLimit_CallCount(t *testing.T) {
	client, requests := fakeFudo(t, nil)
	defs := Limit(All(client), Limits{MaxCalls: 25})
	summary := toolNamed(t, defs, "get_sales_summary")
	for i := 1; i <= 25; i++ {
		if _, err := summary.Handler(context.Background(), summaryArgs); err != nil && strings.Contains(err.Error(), MarkerCalls) {
			t.Fatalf("call %d refused: %v", i, err)
		}
	}
	before := requests.Load()
	if before < 25 {
		t.Fatalf("only %d FUDO requests for 25 calls", before)
	}
	// The count is shared: another tool is refused too.
	for _, name := range []string{"get_sales_summary", "get_sales"} {
		_, err := toolNamed(t, defs, name).Handler(context.Background(), summaryArgs)
		if err == nil || !strings.HasPrefix(err.Error(), MarkerCalls) {
			t.Errorf("%s after the limit: err = %v, want the marker", name, err)
		}
	}
	if got := requests.Load(); got != before {
		t.Errorf("%d FUDO requests after the limit", got-before)
	}
}

func TestLimit_CallCountIsExactWhenConcurrent(t *testing.T) {
	var ran atomic.Int64
	defs := Limit([]Definition{{Name: "x", Handler: func(context.Context, map[string]any) (string, error) {
		ran.Add(1)
		return "ok", nil
	}}}, Limits{MaxCalls: 5})
	var wg sync.WaitGroup
	for range 40 {
		wg.Go(func() { _, _ = defs[0].Handler(context.Background(), nil) })
	}
	wg.Wait()
	if ran.Load() != 5 {
		t.Errorf("%d calls ran, want 5", ran.Load())
	}
}

func TestLimit_AfterDeadline(t *testing.T) {
	client, requests := fakeFudo(t, nil)
	defs := Limit(All(client), Limits{Deadline: time.Now().Add(-time.Second)})
	_, err := toolNamed(t, defs, "get_sales_summary").Handler(context.Background(), summaryArgs)
	if err == nil || !strings.HasPrefix(err.Error(), MarkerDeadline) {
		t.Errorf("err = %v, want the deadline marker", err)
	}
	if requests.Load() != 0 {
		t.Errorf("%d FUDO requests after the deadline", requests.Load())
	}
}

func TestLimit_RunningCallIsCancelledAtDeadline(t *testing.T) {
	client, _ := fakeFudo(t, func(r *http.Request) {
		select {
		case <-r.Context().Done():
		case <-time.After(4 * time.Second):
		}
	})
	defs := Limit(All(client), Limits{Deadline: time.Now().Add(200 * time.Millisecond)})
	start := time.Now()
	_, err := toolNamed(t, defs, "get_sales_summary").Handler(context.Background(), summaryArgs)
	if err == nil || !strings.HasPrefix(err.Error(), MarkerDeadline) {
		t.Errorf("err = %v, want the deadline marker", err)
	}
	if d := time.Since(start); d > 2*time.Second {
		t.Errorf("cancelled after %s", d)
	}
}

func TestLimit_ResultSize(t *testing.T) {
	defs := []Definition{{Name: "x", Handler: func(context.Context, map[string]any) (string, error) {
		return strings.Repeat("é", 101), nil
	}}}
	_, err := Limit(defs, Limits{MaxResultChars: 100})[0].Handler(context.Background(), nil)
	if err == nil || !strings.Contains(err.Error(), "too large") {
		t.Errorf("err = %v, want too large", err)
	}
	if _, err := Limit(defs, Limits{MaxResultChars: 101})[0].Handler(context.Background(), nil); err != nil {
		t.Errorf("at the limit: %v", err)
	}
}

func TestLimit_KeepsOrdinaryErrorsAndZeroIsNoLimit(t *testing.T) {
	boom := errors.New("boom")
	defs := []Definition{{Name: "x", Handler: func(context.Context, map[string]any) (string, error) { return "", boom }}}
	if _, err := Limit(defs, Limits{MaxCalls: 3, Deadline: time.Now().Add(time.Hour)})[0].Handler(context.Background(), nil); !errors.Is(err, boom) {
		t.Errorf("err = %v, want boom", err)
	}
	if got := Limit(defs, Limits{}); &got[0] != &defs[0] {
		t.Error("zero limits must return the definitions unchanged")
	}
}

func TestLimitsFromEnv(t *testing.T) {
	env := map[string]string{}
	getenv := func(k string) string { return env[k] }
	if l, err := LimitsFromEnv(getenv); err != nil || l != (Limits{}) {
		t.Errorf("empty env = %+v, %v", l, err)
	}
	env = map[string]string{EnvMaxCalls: "25", EnvDeadline: "2026-01-02T03:04:05.5Z", EnvMaxResultChars: "1000"}
	l, err := LimitsFromEnv(getenv)
	if err != nil || l.MaxCalls != 25 || l.MaxResultChars != 1000 || !l.Deadline.Equal(time.Date(2026, 1, 2, 3, 4, 5, 5e8, time.UTC)) {
		t.Errorf("limits = %+v, %v", l, err)
	}
	for k, v := range map[string]string{EnvMaxCalls: "0", EnvMaxResultChars: "x", EnvDeadline: "soon"} {
		env = map[string]string{k: v}
		if _, err := LimitsFromEnv(getenv); err == nil {
			t.Errorf("%s=%s accepted", k, v)
		}
	}
}
