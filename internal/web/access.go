// Package web is the local page: a question, its progress and the reports.
package web

import (
	"context"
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
	host string // 127.0.0.1:port

	mu     sync.Mutex
	key    string // of the pending one-time link, "" once used
	cookie string // of the browser that used the last link, "" before

	session    context.Context // ends when another link is used
	endSession context.CancelFunc
}

func newAccess(host string) *access {
	a := &access{host: host}
	a.session, a.endSession = context.WithCancel(context.Background())
	return a
}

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

// useKey exchanges the key of the pending link for a new cookie value. The
// browser that had the former value loses its access: if someone else on this
// computer was faster to open a link, the next link locks them out.
func (a *access) useKey(key string) (cookie string, ok bool) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.key == "" || !same(key, a.key) {
		return "", false
	}
	a.key = ""
	a.cookie = randomKey()
	a.endSession()
	a.session, a.endSession = context.WithCancel(context.Background())
	return a.cookie, true
}

// opened returns the session of cookie, if it is the current one.
func (a *access) opened(cookie string) (session context.Context, ok bool) {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.session, a.cookie != "" && same(cookie, a.cookie)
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
			cookie, ok := a.useKey(r.URL.Query().Get("key"))
			if !ok {
				refuse(w)
				return
			}
			http.SetCookie(w, &http.Cookie{
				Name: cookieName, Value: cookie, Path: "/", MaxAge: cookieDays * 24 * 3600,
				HttpOnly: true, SameSite: http.SameSiteStrictMode,
			})
			http.Redirect(w, r, "/", http.StatusSeeOther)
			return
		}
		c, err := r.Cookie(cookieName)
		if err != nil {
			refuse(w)
			return
		}
		session, ok := a.opened(c.Value)
		if !ok {
			refuse(w)
			return
		}
		// The live events must end with the session too.
		ctx, cancel := context.WithCancel(r.Context())
		defer cancel()
		defer context.AfterFunc(session, cancel)()
		next.ServeHTTP(w, r.WithContext(ctx))
	})
}

func refuse(w http.ResponseWriter) {
	http.Error(w, "Accès refusé. Appuie sur Entrée dans le terminal de mcp-fudo-web pour ouvrir un nouveau lien.", http.StatusForbidden)
}
