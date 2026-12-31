// Package web is the local page: a question, its progress and the reports.
package web

import (
	"context"
	"crypto/rand"
	"crypto/subtle"
	"encoding/hex"
	"log/slog"
	"net/http"
	"net/url"
	"strings"
	"sync"
)

const (
	cookieName = "mcp_fudo_web"
	loginPath  = "/open"
	// The cookie outlives a closed browser; its value dies with the app.
	cookieDays = 30
)

// access lets in only the browser that opened the one-time link or, behind
// tailscale serve, every browser that it identifies as the user.
type access struct {
	host      string // the only accepted Host header
	forwarded string // the only accepted X-Forwarded-Host header, "" without tailscale serve
	origin    string // of the page in the browser
	user      string // Tailscale login, the only one let in behind tailscale serve
	mistake   sync.Once

	mu     sync.Mutex
	key    string // of the pending one-time link, "" once used
	cookie string // of the browser that used the last link, "" before

	session    context.Context // ends when another link is used
	endSession context.CancelFunc
}

// servedHost is the Host header tailscale serve writes for a Unix socket. The
// name the browser asked for is then in X-Forwarded-Host.
const servedHost = "localhost"

// newAccess guards the app on host or, with a public origin, behind tailscale
// serve. The caller must then listen on a Unix socket only: whoever can
// connect directly can write any identity header.
func newAccess(host, publicOrigin, user string) *access {
	a := &access{host: host, origin: "http://" + host}
	if publicOrigin != "" {
		a = &access{host: servedHost, forwarded: strings.TrimPrefix(publicOrigin, "https://"), origin: publicOrigin, user: user}
	}
	a.session, a.endSession = context.WithCancel(context.Background())
	return a
}

func randomKey() string {
	b := make([]byte, 32)
	_, _ = rand.Read(b) // never fails, see crypto/rand
	return hex.EncodeToString(b)
}

func same(a, b string) bool { return subtle.ConstantTimeCompare([]byte(a), []byte(b)) == 1 }

// newLink returns a link that works once. It replaces the pending one. Behind
// tailscale serve there is no link.
func (a *access) newLink() string {
	if a.forwarded != "" {
		return ""
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	a.key = randomKey()
	return a.origin + loginPath + "?" + url.Values{"key": {a.key}}.Encode()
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

// only tells whether the header is there once, with this value.
func only(h http.Header, name, value string) bool {
	v := h.Values(name)
	return len(v) == 1 && v[0] == value
}

// sent tells whether r has the header that tailscale serve writes, once and as
// expected. The first other value is logged: it is most often a mistake in
// config.yml, which the page must not reveal.
func (a *access) sent(r *http.Request, name, want string) bool {
	if want != "" && only(r.Header, name, want) {
		return true
	}
	if got := r.Header.Values(name); len(got) > 0 {
		a.mistake.Do(func() {
			slog.Warn("request refused, check web.public_origin and web.tailscale_user", "header", name, "received", got, "expected", want)
		})
	}
	return false
}

// embedded tells whether another site asked for r without the user going
// there. SameSite does the same for the cookie. The other ports of the same
// host are other sites here.
func embedded(r *http.Request) bool {
	site := r.Header.Get("Sec-Fetch-Site")
	return site != "" && site != "same-origin" && site != "none" && r.Header.Get("Sec-Fetch-Mode") != "navigate"
}

// guard refuses every request that does not come from the opened browser, or
// from the user.
func (a *access) guard(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// Another host name means DNS rebinding.
		if r.Host != a.host || a.forwarded != "" && !a.sent(r, "X-Forwarded-Host", a.forwarded) {
			a.refuse(w)
			return
		}
		origin := r.Header.Get("Origin")
		readOnly := r.Method == http.MethodGet || r.Method == http.MethodHead
		if (origin != "" || !readOnly) && origin != a.origin {
			a.refuse(w)
			return
		}
		if a.forwarded != "" {
			// tailscale serve removes this header from what the browser sent.
			if !a.sent(r, "Tailscale-User-Login", a.user) || embedded(r) {
				a.refuse(w)
				return
			}
			next.ServeHTTP(w, r)
			return
		}
		if r.URL.Path == loginPath && r.Method == http.MethodGet {
			cookie, ok := a.useKey(r.URL.Query().Get("key"))
			if !ok {
				a.refuse(w)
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
			a.refuse(w)
			return
		}
		session, ok := a.opened(c.Value)
		if !ok {
			a.refuse(w)
			return
		}
		// The live events must end with the session too.
		ctx, cancel := context.WithCancel(r.Context())
		defer cancel()
		defer context.AfterFunc(session, cancel)()
		next.ServeHTTP(w, r.WithContext(ctx))
	})
}

// remedy tells the user how to get in.
func (a *access) remedy() string {
	if a.forwarded != "" {
		return "Ouvre cette page depuis un appareil connecté à ton compte Tailscale."
	}
	return "Appuie sur Entrée dans le terminal de mcp-fudo-web pour ouvrir un nouveau lien."
}

func (a *access) refuse(w http.ResponseWriter) {
	http.Error(w, "Accès refusé. "+a.remedy(), http.StatusForbidden)
}
