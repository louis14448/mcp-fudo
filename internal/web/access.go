// Package web is the local page: a question, its progress and the reports.
package web

import (
	"crypto/rand"
	"crypto/subtle"
	"encoding/hex"
	"net/http"
	"net/url"
	"sync"
)

const (
	cookieName = "mcp_fudo_web"
	loginPath  = "/open"
	// The cookie outlives a closed browser; its value dies with the app.
	cookieDays = 30
)

// access lets in only the browser that opened the one-time link.
type access struct {
	host   string // 127.0.0.1:port
	cookie string // random at each start

	mu  sync.Mutex
	key string // of the pending one-time link, "" once used
}

func newAccess(host string) *access { return &access{host: host, cookie: randomKey()} }

func randomKey() string {
	b := make([]byte, 32)
	_, _ = rand.Read(b) // never fails, see crypto/rand
	return hex.EncodeToString(b)
}

func same(a, b string) bool { return subtle.ConstantTimeCompare([]byte(a), []byte(b)) == 1 }

// newLink returns a link that works once. It replaces the pending one.
func (a *access) newLink() string {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.key = randomKey()
	return "http://" + a.host + loginPath + "?" + url.Values{"key": {a.key}}.Encode()
}

// useKey tells whether key opens the app, and uses it up.
func (a *access) useKey(key string) bool {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.key == "" || !same(key, a.key) {
		return false
	}
	a.key = ""
	return true
}

// guard refuses every request that does not come from the opened browser.
func (a *access) guard(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// Another host name means DNS rebinding.
		if r.Host != a.host {
			refuse(w)
			return
		}
		origin := r.Header.Get("Origin")
		readOnly := r.Method == http.MethodGet || r.Method == http.MethodHead
		if (origin != "" || !readOnly) && origin != "http://"+a.host {
			refuse(w)
			return
		}
		if r.URL.Path == loginPath && r.Method == http.MethodGet {
			if !a.useKey(r.URL.Query().Get("key")) {
				refuse(w)
				return
			}
			http.SetCookie(w, &http.Cookie{
				Name: cookieName, Value: a.cookie, Path: "/", MaxAge: cookieDays * 24 * 3600,
				HttpOnly: true, SameSite: http.SameSiteStrictMode,
			})
			http.Redirect(w, r, "/", http.StatusSeeOther)
			return
		}
		c, err := r.Cookie(cookieName)
		if err != nil || !same(c.Value, a.cookie) {
			refuse(w)
			return
		}
		next.ServeHTTP(w, r)
	})
}

func refuse(w http.ResponseWriter) {
	http.Error(w, "Accès refusé. Appuie sur Entrée dans le terminal de mcp-fudo-web pour ouvrir un nouveau lien.", http.StatusForbidden)
}
