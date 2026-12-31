package main

import (
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/louisbiancherin/mcp-fudo/internal/config"
)

func TestFindConfig(t *testing.T) {
	root := t.TempDir()
	if resolved, err := filepath.EvalSymlinks(root); err == nil {
		root = resolved
	}
	write := func(path string) string {
		t.Helper()
		path = filepath.Join(root, path)
		if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, nil, 0o600); err != nil {
			t.Fatal(err)
		}
		return path
	}
	current := write("cwd/config.yml")
	t.Chdir(filepath.Join(root, "cwd"))
	bin := filepath.Join(root, "app", "bin")

	if got, err := findConfig("", bin); err != nil || got != current {
		t.Errorf("current folder: %q, %v", got, err)
	}
	beside := write("app/config.yml")
	if got, err := findConfig("", bin); err != nil || got != beside {
		t.Errorf("beside bin: %q, %v", got, err)
	}
	if got, err := findConfig("config.yml", bin); err != nil || got != current {
		t.Errorf("flag: %q, %v", got, err)
	}
	// A wrong flag must not fall back to another file.
	if got, err := findConfig("missing.yml", bin); err == nil {
		t.Errorf("wrong flag accepted: %q", got)
	}
}

func TestNewApp_ListensOnThisComputerOnly(t *testing.T) {
	w := config.DefaultWeb()
	w.ReportsDir = t.TempDir()
	app, address, err := newApp(w, "/c/config.yml", "/c/bin")
	if err != nil {
		t.Fatal(err)
	}
	defer app.Close()
	if address != "127.0.0.1:8765" || !strings.HasPrefix(app.NewLink(), "http://127.0.0.1:8765/open?key=") {
		t.Errorf("address = %s", address)
	}
}

func TestOnEnter(t *testing.T) {
	n := 0
	onEnter(strings.NewReader("\n\n"), func() { n++ })
	if n != 2 {
		t.Errorf("%d links, want 2", n)
	}
}

func served() config.WebConfig {
	w := config.DefaultWeb()
	w.Listen, w.PublicOrigin, w.TailscaleUser = "unix:/run/web.sock", "https://host.example.ts.net:8443", "owner@example.com"
	return w
}

func TestNewApp_BehindTailscale(t *testing.T) {
	w := served()
	w.ReportsDir = t.TempDir()
	app, address, err := newApp(w, "/c/config.yml", "/c/bin")
	if err != nil {
		t.Fatal(err)
	}
	defer app.Close()
	if address != "unix:/run/web.sock" || app.NewLink() != "" {
		t.Errorf("address = %s", address)
	}
}

// The identity header is only worth something on the socket.
func TestNewApp_RefusesAnOpenIdentity(t *testing.T) {
	for name, change := range map[string]func(*config.WebConfig){
		"user only":              func(w *config.WebConfig) { w.Listen, w.PublicOrigin = "", "" },
		"user, origin on a port": func(w *config.WebConfig) { w.Listen = "" },
		"user without origin":    func(w *config.WebConfig) { w.PublicOrigin = "" },
		"origin on a port":       func(w *config.WebConfig) { w.Listen, w.TailscaleUser = "", "" },
		"no user":                func(w *config.WebConfig) { w.TailscaleUser = "" },
		"socket only":            func(w *config.WebConfig) { w.PublicOrigin, w.TailscaleUser = "", "" },
	} {
		w := served()
		w.ReportsDir = t.TempDir()
		change(&w)
		if app, address, err := newApp(w, "/c/config.yml", "/c/bin"); err == nil {
			app.Close()
			t.Errorf("%s: accepted on %s", name, address)
		}
	}
}

func privateDir(t *testing.T) string {
	t.Helper()
	dir := filepath.Join(t.TempDir(), "run")
	if err := os.Mkdir(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	return dir
}

func TestListen_FolderOpenToOthers(t *testing.T) {
	dir := privateDir(t)
	if err := os.Chmod(dir, 0o710); err != nil {
		t.Fatal(err)
	}
	if l, err := listen("unix:" + filepath.Join(dir, "web.sock")); err == nil {
		_ = l.Close()
		t.Error("accepted")
	}
}

func TestListen_Socket(t *testing.T) {
	path := filepath.Join(privateDir(t), "web.sock")
	first, err := listen("unix:" + path)
	if err != nil {
		t.Fatal(err)
	}
	if info, err := os.Stat(path); err != nil || info.Mode().Perm() != 0o600 {
		t.Errorf("socket: %v, %v, want mode 600", info.Mode(), err)
	}
	if second, err := listen("unix:" + path); err == nil {
		_ = second.Close()
		t.Error("a socket in use was taken over")
	}
	// What a killed container leaves behind.
	first.(*net.UnixListener).SetUnlinkOnClose(false)
	_ = first.Close()
	again, err := listen("unix:" + path)
	if err != nil {
		t.Fatalf("left socket: %v", err)
	}
	_ = again.Close()

	if err := os.WriteFile(path, []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	if l, err := listen("unix:" + path); err == nil {
		_ = l.Close()
		t.Error("a normal file was replaced")
	}
}

// The real app, then the same without its identity check.
func TestHealth(t *testing.T) {
	const origin = "https://host.example.ts.net:8443"
	address := "unix:" + filepath.Join(privateDir(t), "web.sock")
	if health(address, origin, "owner@example.com") == nil {
		t.Error("healthy without a server")
	}
	w := served()
	w.ReportsDir = t.TempDir()
	app, _, err := newApp(w, "/c/config.yml", "/c/bin")
	if err != nil {
		t.Fatal(err)
	}
	defer app.Close()
	l, err := listen(address)
	if err != nil {
		t.Fatal(err)
	}
	var open atomic.Bool
	server := &http.Server{Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if open.Load() {
			r.Header.Set("Tailscale-User-Login", "owner@example.com")
		}
		app.ServeHTTP(w, r)
	})}
	go func() { _ = server.Serve(l) }()
	defer func() { _ = server.Close() }()
	if err := health(address, origin, "owner@example.com"); err != nil {
		t.Errorf("health = %v", err)
	}
	if health(address, origin, "renamed@example.com") == nil {
		t.Error("healthy although the user of config.yml is refused")
	}
	open.Store(true)
	if health(address, origin, "owner@example.com") == nil {
		t.Error("healthy although the door is open")
	}
}
