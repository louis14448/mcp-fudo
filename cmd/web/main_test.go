package main

import (
	"os"
	"path/filepath"
	"strings"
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
