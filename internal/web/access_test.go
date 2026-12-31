package web

import (
	"io"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/louisbiancherin/mcp-fudo/internal/engine"
	"github.com/louisbiancherin/mcp-fudo/internal/report"
)

const (
	publicOrigin = "https://host.example.ts.net:8443"
	publicHost   = "host.example.ts.net:8443"
	owner        = "owner@example.com"
)

// newServedApp is the app behind tailscale serve, let in by link or, with a
// user, by identity.
func newServedApp(t *testing.T, user string) (*App, *fakeEngine) {
	t.Helper()
	fake := &fakeEngine{results: make(chan engine.Result, 1)}
	app := New(Options{PublicOrigin: publicOrigin, User: user, Engine: fake,
		Store:  report.NewStore(filepath.Join(t.TempDir(), "r"), []string{"false"}),
		Limits: Limits{MaxUSD: 1, MaxCalls: 25, MaxTime: time.Minute}, Models: []string{"sonnet"}, Model: "sonnet"})
	t.Cleanup(app.Close)
	return app, fake
}

// served sends a request as tailscale serve does for owner, then applies change.
func served(app http.Handler, method, path, body string, change func(*http.Request)) *http.Response {
	r := httptest.NewRequest(method, path, strings.NewReader(body))
	r.Host = "localhost" // serve writes it for a Unix socket
	r.Header.Set("X-Forwarded-Host", publicHost)
	r.Header.Set("X-Forwarded-Proto", "https")
	r.Header.Set("Tailscale-User-Login", owner)
	if method == http.MethodPost {
		r.Header.Set("Origin", publicOrigin)
		r.Header.Set("Content-Type", "application/json")
	}
	if change != nil {
		change(r)
	}
	w := httptest.NewRecorder()
	app.ServeHTTP(w, r)
	return w.Result()
}

func set(name, value string) func(*http.Request) {
	return func(r *http.Request) { r.Header.Set(name, value) }
}

func TestIdentity_LetsInEveryDeviceOfTheUser(t *testing.T) {
	app, fake := newServedApp(t, owner)
	for range 2 { // no session: a second device does not end the first
		res := served(app, "GET", "/", "", nil)
		if res.StatusCode != http.StatusOK || len(res.Cookies()) != 0 {
			t.Fatalf("GET / = %d, cookies %v", res.StatusCode, res.Cookies())
		}
	}
	if res := served(app, "POST", "/api/run", question, nil); res.StatusCode >= 300 {
		t.Errorf("POST /api/run = %d", res.StatusCode)
	}
	fake.results <- engine.Result{Status: engine.Stopped}
}

func TestIdentity_Refused(t *testing.T) {
	app, fake := newServedApp(t, owner)
	for name, change := range map[string]func(*http.Request){
		"no identity":          func(r *http.Request) { r.Header.Del("Tailscale-User-Login") },
		"empty identity":       set("Tailscale-User-Login", ""),
		"another user":         set("Tailscale-User-Login", "other@example.com"),
		"longer name":          set("Tailscale-User-Login", owner+".evil.example"),
		"list of users":        set("Tailscale-User-Login", "other@example.com, "+owner),
		"two identities":       func(r *http.Request) { r.Header.Add("Tailscale-User-Login", "other@example.com") },
		"foreign host":         func(r *http.Request) { r.Host = "evil.example" },
		"public name as host":  func(r *http.Request) { r.Host = publicHost },
		"no forwarded host":    func(r *http.Request) { r.Header.Del("X-Forwarded-Host") },
		"other forwarded host": set("X-Forwarded-Host", "evil.example"),
		"other public port":    set("X-Forwarded-Host", "host.example.ts.net"),
		"two forwarded hosts":  func(r *http.Request) { r.Header.Add("X-Forwarded-Host", "evil.example") },
		"foreign origin":       set("Origin", "https://evil.example"),
		"null origin":          set("Origin", "null"),
		"origin, other port":   set("Origin", "https://host.example.ts.net"),
		"origin, http":         set("Origin", "http://"+publicHost),
		"part of another site": func(r *http.Request) {
			r.Header.Set("Sec-Fetch-Site", "cross-site")
			r.Header.Set("Sec-Fetch-Mode", "no-cors")
		},
		"part of another port": func(r *http.Request) {
			r.Header.Set("Sec-Fetch-Site", "same-site")
			r.Header.Set("Sec-Fetch-Mode", "no-cors")
		},
	} {
		for path, method := range map[string]string{"/": "GET", "/api/reports": "GET", "/open": "GET", "/api/run": "POST"} {
			if res := served(app, method, path, question, change); res.StatusCode != http.StatusForbidden {
				t.Errorf("%s, %s %s = %d, want 403", name, method, path, res.StatusCode)
			}
		}
	}
	if res := served(app, "POST", "/api/run", question, func(r *http.Request) { r.Header.Del("Origin") }); res.StatusCode != http.StatusForbidden {
		t.Errorf("POST without origin = %d, want 403", res.StatusCode)
	}
	if fake.got.Question != "" {
		t.Error("a refused request started a run")
	}
}

func TestIdentity_BrowserNavigation(t *testing.T) {
	app, _ := newServedApp(t, owner)
	for _, site := range []string{"none", "same-origin", "cross-site"} { // typed, own link, link in a mail
		res := served(app, "GET", "/", "", func(r *http.Request) {
			r.Header.Set("Sec-Fetch-Site", site)
			r.Header.Set("Sec-Fetch-Mode", "navigate")
		})
		if res.StatusCode != http.StatusOK {
			t.Errorf("navigation, %s = %d", site, res.StatusCode)
		}
	}
}

func TestIdentity_NoLink(t *testing.T) {
	app, _ := newServedApp(t, owner)
	if app.NewLink() != "" {
		t.Error("a link was made")
	}
	res := served(app, "GET", "/", "", func(r *http.Request) { r.Header.Del("Tailscale-User-Login") })
	if text, _ := io.ReadAll(res.Body); !strings.Contains(string(text), "Tailscale") || strings.Contains(string(text), "terminal") {
		t.Errorf("refusal = %q", text)
	}
}

func TestServed_LinkWithoutUser(t *testing.T) {
	app, _ := newServedApp(t, "")
	if res := served(app, "GET", "/", "", nil); res.StatusCode != http.StatusForbidden {
		t.Errorf("an identity nobody asked for lets in: %d", res.StatusCode)
	}
	path, found := strings.CutPrefix(app.NewLink(), publicOrigin)
	if !found {
		t.Fatal("the link does not use the public origin")
	}
	res := served(app, "GET", path, "", nil)
	c := res.Cookies()
	if res.StatusCode != http.StatusSeeOther || len(c) != 1 || !c[0].Secure || !c[0].HttpOnly {
		t.Fatalf("status %d, cookies %+v", res.StatusCode, c)
	}
	if res := served(app, "GET", "/", "", func(r *http.Request) { r.AddCookie(c[0]) }); res.StatusCode != http.StatusOK {
		t.Errorf("with the cookie = %d", res.StatusCode)
	}
}

func TestAccess_IdentityHeaderIsIgnoredByDefault(t *testing.T) {
	a := newTestApp(t)
	if code, _ := a.do(t, "GET", "/", "", set("Tailscale-User-Login", owner)); code != http.StatusForbidden {
		t.Errorf("GET / = %d, want 403", code)
	}
}
