package config

import (
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

func loadText(t *testing.T, text string) *Config {
	t.Helper()
	path := filepath.Join(t.TempDir(), "config.yml")
	if err := os.WriteFile(path, []byte(text), 0o600); err != nil {
		t.Fatal(err)
	}
	cfg, err := Load(path)
	if err != nil {
		t.Fatalf("Load() error = %v", err)
	}
	return cfg
}

func TestLoad_WithoutWebSectionUsesDefaults(t *testing.T) {
	for name, text := range map[string]string{
		"absent": "fudo:\n  login: a@b\nlog_level: info\n",
		"empty":  "fudo:\n  login: a@b\nweb:\n",
	} {
		t.Run(name, func(t *testing.T) {
			cfg := loadText(t, text)
			if cfg.Fudo.Login != "a@b" {
				t.Errorf("Login = %q", cfg.Fudo.Login)
			}
			if !reflect.DeepEqual(cfg.Web, DefaultWeb()) {
				t.Errorf("Web = %+v, want defaults", cfg.Web)
			}
		})
	}
}

func TestLoad_WebValues(t *testing.T) {
	cfg := loadText(t, `
web:
  port: 9000
  model: opus
  reports_dir: /tmp/r
  claude_command: "'/opt/my claude' --x"
  chrome_command: chromium
  max_usd: 2.5
  max_tool_calls: 40
  max_minutes: 0.5
`)
	want := WebConfig{Port: 9000, Model: "opus", ReportsDir: "/tmp/r", ClaudeCommand: "'/opt/my claude' --x",
		ChromeCommand: "chromium", MaxUSD: 2.5, MaxToolCalls: 40, MaxMinutes: 0.5}
	if !reflect.DeepEqual(cfg.Web, want) {
		t.Errorf("Web = %+v, want %+v", cfg.Web, want)
	}
}

func TestLoad_InvalidWebValuesFallBack(t *testing.T) {
	def := DefaultWeb()
	for _, bad := range []string{"0", "-1", "abc", "", ".nan", ".inf", "[1]", "1e12"} {
		t.Run(bad, func(t *testing.T) {
			cfg := loadText(t, "fudo:\n  login: a@b\nweb:\n  max_usd: "+bad+"\n  max_tool_calls: "+bad+"\n  max_minutes: "+bad+"\n")
			if cfg.Web.MaxUSD != def.MaxUSD || cfg.Web.MaxToolCalls != def.MaxToolCalls || cfg.Web.MaxMinutes != def.MaxMinutes {
				t.Errorf("caps = %+v, want defaults", cfg.Web)
			}
			for _, key := range []string{"max_usd", "max_tool_calls", "max_minutes"} {
				if !strings.Contains(strings.Join(cfg.Web.Warnings, "\n"), key) {
					t.Errorf("no warning for %s in %q", key, cfg.Web.Warnings)
				}
			}
			if cfg.Fudo.Login != "a@b" {
				t.Errorf("Login = %q", cfg.Fudo.Login)
			}
		})
	}
}

func TestLoad_OtherInvalidWebValues(t *testing.T) {
	def := DefaultWeb()
	cfg := loadText(t, "web:\n  port: 70000\n  model: gpt\n  claude_command: \"'x\"\n  reports_dir: ' '\n")
	if cfg.Web.Port != def.Port || cfg.Web.Model != def.Model || cfg.Web.ClaudeCommand != def.ClaudeCommand || cfg.Web.ReportsDir != def.ReportsDir {
		t.Errorf("Web = %+v, want defaults", cfg.Web)
	}
	cfg = loadText(t, "web: 12\n")
	if len(cfg.Web.Warnings) != 1 || cfg.Web.Port != def.Port {
		t.Errorf("scalar section: %+v", cfg.Web)
	}
}

func TestSplitCommand(t *testing.T) {
	for in, want := range map[string][]string{
		"claude":                        {"claude"},
		"flatpak run com.google.Chrome": {"flatpak", "run", "com.google.Chrome"},
		`'/opt/a b/c' "x y" z\ w`:       {"/opt/a b/c", "x y", "z w"},
		`sh -c "a; b | $C"`:             {"sh", "-c", "a; b | $C"},
		`a ""`:                          {"a", ""},
		"  spaced \t out ":              {"spaced", "out"},
	} {
		got, err := SplitCommand(in)
		if err != nil || !reflect.DeepEqual(got, want) {
			t.Errorf("SplitCommand(%q) = %q, %v, want %q", in, got, err, want)
		}
	}
	for _, in := range []string{"", "  ", `"a`, `a\`, `""`} {
		if got, err := SplitCommand(in); err == nil {
			t.Errorf("SplitCommand(%q) = %q, want an error", in, got)
		}
	}
}

func TestCommand(t *testing.T) {
	t.Setenv("HOME", "/home/x")
	dir := t.TempDir()
	t.Chdir(dir)
	cwd, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	for in, want := range map[string]string{
		"claude --x": "claude", "~/.local/bin/claude": "/home/x/.local/bin/claude", "./claude": filepath.Join(cwd, "claude"), "/opt/claude": "/opt/claude",
	} {
		if got, err := Command(in); err != nil || got[0] != want {
			t.Errorf("Command(%q) = %q, %v, want %q", in, got, err, want)
		}
	}
}

func TestExpandHome(t *testing.T) {
	t.Setenv("HOME", "/home/x")
	for in, want := range map[string]string{"~": "/home/x", "~/a": "/home/x/a", "/b": "/b", "~other/a": "~other/a"} {
		if got, err := ExpandHome(in); err != nil || got != want {
			t.Errorf("ExpandHome(%q) = %q, %v, want %q", in, got, err, want)
		}
	}
}

func TestMakePrivate(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.yml")
	if err := os.WriteFile(path, []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := MakePrivate(path); err != nil {
		t.Fatal(err)
	}
	info, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if info.Mode().Perm() != 0o600 {
		t.Errorf("mode = %o, want 600", info.Mode().Perm())
	}
}

func TestLoad_ServerWebValues(t *testing.T) {
	cfg := loadText(t, `
web:
  listen: unix:/run/app/web.sock
  public_origin: https://host.example.ts.net:8443
  tailscale_user: someone@example.com
  claude_token_file: /run/token
`)
	want := DefaultWeb()
	want.Listen, want.PublicOrigin = "unix:/run/app/web.sock", "https://host.example.ts.net:8443"
	want.TailscaleUser, want.ClaudeTokenFile = "someone@example.com", "/run/token"
	want.Warnings = cfg.Web.Warnings // the missing caps
	if !reflect.DeepEqual(cfg.Web, want) {
		t.Errorf("Web = %+v, want %+v", cfg.Web, want)
	}
}

// A mistake in these settings must lead back to the closed default.
func TestLoad_InvalidServerWebValues(t *testing.T) {
	for key, values := range map[string][]string{
		"listen": {"0.0.0.0:80", "127.0.0.1:80", "'unix:'", "unix:relative.sock", "unix:/a/../b.sock", "/run/web.sock", "[a]"},
		"public_origin": {"http://a.example", "https://", "https://a.example/", "https://a.example/x", "https://a.example?x", "https://A.example",
			"https://a.example:443", "'https://a.example:'", "https://a.example:0", "https://a.example:99999", "https://u@a.example", "'https://a.example#'", "a.example", "'*'"},
		"tailscale_user":    {"''", "' '", "'a b@example.com'", "'a@example.com '", "[a]"},
		"claude_token_file": {"''", "' '"},
	} {
		for _, v := range values {
			w := loadText(t, "web:\n  "+key+": "+v+"\n").Web
			if w.Listen != "" || w.PublicOrigin != "" || w.TailscaleUser != "" || w.ClaudeTokenFile != "" {
				t.Errorf("%s: %s accepted: %+v", key, v, w)
			}
			if !strings.Contains(strings.Join(w.Warnings, "\n"), "web."+key+" is invalid") {
				t.Errorf("%s: %s gives no warning: %q", key, v, w.Warnings)
			}
			if len(w.InvalidServer) != 1 || !strings.Contains(w.InvalidServer[0], key) {
				t.Errorf("%s: %s is not told apart: %q", key, v, w.InvalidServer)
			}
		}
	}
}
