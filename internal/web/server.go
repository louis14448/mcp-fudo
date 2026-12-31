package web

import (
	"embed"
	"encoding/json"
	"errors"
	"fmt"
	"html/template"
	"io/fs"
	"log/slog"
	"mime"
	"net/http"
	"os"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/louisbiancherin/mcp-fudo/internal/engine"
	"github.com/louisbiancherin/mcp-fudo/internal/report"
)

//go:embed static
var staticFiles embed.FS

var indexPage = template.Must(template.ParseFS(staticFiles, "static/index.html"))

const (
	maxQuestion = 2000 // characters
	maxBody     = 64 << 10
	keepAlive   = 20 * time.Second

	missingReport = "Ce rapport n'existe pas ou plus."

	appPolicy = "default-src 'none'; script-src 'self'; style-src 'self'; connect-src 'self'; img-src 'self'; font-src 'self'; " +
		"form-action 'none'; base-uri 'none'; frame-ancestors 'none'"
	// A report has inline styles and nothing else: no script can run.
	reportPolicy = "default-src 'none'; style-src 'unsafe-inline'; form-action 'none'; base-uri 'none'; frame-ancestors 'none'"
)

// App is the local web app.
type App struct {
	access  *access
	runner  *runner
	store   *report.Store
	models  []string
	model   string
	handler http.Handler
}

// Options configures an App.
type Options struct {
	Host string // 127.0.0.1:port, the only accepted Host header

	// PublicOrigin replaces Host behind tailscale serve, on a Unix socket only.
	// User is then the only Tailscale login let in, without a link.
	PublicOrigin string
	User         string

	Engine engine.Engine
	Store  *report.Store
	Limits Limits
	Models []string
	Model  string // selected at first
}

func New(o Options) *App {
	a := &App{access: newAccess(o.Host, o.PublicOrigin, o.User), runner: newRunner(o.Engine, o.Store, o.Limits), store: o.Store, models: o.Models, model: o.Model}
	static, err := fs.Sub(staticFiles, "static")
	if err != nil {
		panic(err) // the folder is embedded
	}
	mux := http.NewServeMux()
	mux.HandleFunc("GET /{$}", a.index)
	mux.Handle("GET /static/", http.StripPrefix("/static/", http.FileServerFS(static)))
	mux.HandleFunc("GET /api/events", a.events)
	mux.HandleFunc("GET /api/reports", a.reports)
	mux.HandleFunc("GET /api/reports/{name}", a.report)
	mux.HandleFunc("POST /api/run", a.run)
	mux.HandleFunc("POST /api/stop", a.stop)
	mux.HandleFunc("GET /reports/{name}", a.file)
	a.handler = headers(a.access.guard(mux))
	return a
}

func (a *App) ServeHTTP(w http.ResponseWriter, r *http.Request) { a.handler.ServeHTTP(w, r) }

// NewLink returns a link that opens the app once, or "" when a Tailscale
// identity opens it.
func (a *App) NewLink() string { return a.access.newLink() }

// Close stops the running question and ends the live connections.
func (a *App) Close() { a.runner.close() }

func headers(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		h := w.Header()
		h.Set("Content-Security-Policy", appPolicy)
		h.Set("X-Content-Type-Options", "nosniff")
		h.Set("Referrer-Policy", "same-origin")
		h.Set("Cross-Origin-Resource-Policy", "same-origin")
		h.Set("Cross-Origin-Opener-Policy", "same-origin")
		h.Set("Cache-Control", "no-store")
		next.ServeHTTP(w, r)
	})
}

func (a *App) index(w http.ResponseWriter, _ *http.Request) {
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	type option struct {
		Value, Label string
		Selected     bool
	}
	var options []option
	for _, m := range a.models {
		options = append(options, option{Value: m, Label: strings.ToUpper(m[:1]) + m[1:], Selected: m == a.model})
	}
	if err := indexPage.Execute(w, map[string]any{"Models": options, "MaxQuestion": maxQuestion, "Remedy": a.access.remedy()}); err != nil {
		slog.Warn("write page", "error", err)
	}
}

// events sends the state at each change, as server-sent events.
func (a *App) events(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "text/event-stream")
	rc := http.NewResponseController(w)
	states, unsubscribe := a.runner.subscribe()
	defer unsubscribe()
	ping := time.NewTicker(keepAlive)
	defer ping.Stop()
	for {
		select {
		case <-r.Context().Done():
			return
		case <-a.runner.life.Done():
			return
		case <-ping.C:
			if _, err := fmt.Fprint(w, ": ping\n\n"); err != nil {
				return
			}
		case s := <-states:
			data, err := json.Marshal(s)
			if err != nil {
				slog.Error("encode state", "error", err)
				return
			}
			if _, err := fmt.Fprintf(w, "data: %s\n\n", data); err != nil {
				return
			}
		}
		if rc.Flush() != nil {
			return
		}
	}
}

func (a *App) reports(w http.ResponseWriter, _ *http.Request) {
	list, err := a.store.List()
	if err != nil {
		slog.Error("list reports", "error", err)
		fail(w, http.StatusInternalServerError, "Le dossier des rapports est illisible.")
		return
	}
	if list == nil {
		list = []report.Entry{}
	}
	reply(w, http.StatusOK, list)
}

// report sends the content of one report of the list, ready to show.
func (a *App) report(w http.ResponseWriter, r *http.Request) {
	entry, view, err := a.store.Read(r.PathValue("name"))
	switch {
	case errors.Is(err, os.ErrNotExist):
		fail(w, http.StatusNotFound, missingReport)
	case err != nil:
		slog.Error("read report", "error", err)
		fail(w, http.StatusInternalServerError, "Le contenu de ce rapport est illisible. Ouvre son fichier HTML.")
	default:
		reply(w, http.StatusOK, struct {
			Entry  report.Entry `json:"entry"`
			Report report.View  `json:"report"`
		}{entry, view})
	}
}

func (a *App) run(w http.ResponseWriter, r *http.Request) {
	if kind, _, _ := mime.ParseMediaType(r.Header.Get("Content-Type")); kind != "application/json" {
		fail(w, http.StatusUnsupportedMediaType, "Format de demande inattendu.")
		return
	}
	var body struct{ Question, Model string }
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, maxBody)).Decode(&body); err != nil {
		fail(w, http.StatusBadRequest, "Demande illisible.")
		return
	}
	body.Question = strings.TrimSpace(body.Question)
	switch {
	case body.Question == "":
		fail(w, http.StatusBadRequest, "Écris une question.")
	case utf8.RuneCountInString(body.Question) > maxQuestion:
		fail(w, http.StatusBadRequest, fmt.Sprintf("La question dépasse %d caractères.", maxQuestion))
	case !slices.Contains(a.models, body.Model):
		fail(w, http.StatusBadRequest, "Modèle inconnu.")
	default:
		switch err := a.runner.start(body.Question, body.Model); {
		case errors.Is(err, errBusy):
			fail(w, http.StatusConflict, "Une question est déjà en cours. Attends sa fin ou arrête-la.")
		case err != nil:
			fail(w, http.StatusServiceUnavailable, sentence(err.Error()))
		default:
			w.WriteHeader(http.StatusAccepted)
		}
	}
}

func sentence(s string) string {
	first, size := utf8.DecodeRuneInString(s)
	s = strings.ToUpper(string(first)) + s[size:]
	return strings.TrimSuffix(s, ".") + "."
}

func (a *App) stop(w http.ResponseWriter, _ *http.Request) {
	a.runner.cancel()
	w.WriteHeader(http.StatusAccepted)
}

// file serves one file of the report list.
func (a *App) file(w http.ResponseWriter, r *http.Request) {
	name := r.PathValue("name")
	f, err := a.store.Open(name)
	if err != nil {
		if !errors.Is(err, os.ErrNotExist) {
			slog.Error("open report", "error", err)
		}
		http.Error(w, missingReport, http.StatusNotFound)
		return
	}
	defer func() { _ = f.Close() }()
	info, err := f.Stat()
	if err != nil {
		http.Error(w, "Rapport illisible.", http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Security-Policy", reportPolicy)
	if strings.HasSuffix(name, ".pdf") {
		w.Header().Set("Content-Type", "application/pdf")
	} else {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
	}
	http.ServeContent(w, r, "", info.ModTime(), f)
}

func reply(w http.ResponseWriter, code int, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(code)
	if err := json.NewEncoder(w).Encode(v); err != nil {
		slog.Warn("write reply", "error", err)
	}
}

func fail(w http.ResponseWriter, code int, message string) {
	reply(w, code, map[string]string{"error": message})
}
