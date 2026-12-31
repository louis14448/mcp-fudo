package config

import (
	"errors"
	"fmt"
	"math"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"unicode"

	"gopkg.in/yaml.v3"
)

// Models are the model names the web app offers, default first.
var Models = []string{"sonnet", "opus", "haiku"}

// WebConfig is the optional web: section, read by the local web app only.
type WebConfig struct {
	Port          int
	Model         string
	ReportsDir    string
	ClaudeCommand string
	ChromeCommand string
	MaxUSD        float64
	MaxToolCalls  int
	MaxMinutes    float64

	// Settings of a server, all empty by default: the app then listens on
	// this computer only and lets in by a one-time link.
	Listen          string // unix:/path of the socket tailscale serve connects to
	PublicOrigin    string // https://name[:port] in the address bar
	TailscaleUser   string // login let in without a link
	ClaudeTokenFile string // token of claude setup-token, "" for the login in the home folder

	// Warnings lists the values that were replaced by their default.
	Warnings []string
	// InvalidServer lists those of the four settings of a server.
	InvalidServer []string
}

// DefaultWeb returns the settings used when config.yml has no web: section.
func DefaultWeb() WebConfig {
	return WebConfig{
		Port:          8765,
		Model:         Models[0],
		ReportsDir:    "~/Documents/fudo-rapports",
		ClaudeCommand: "claude",
		ChromeCommand: "flatpak run com.google.Chrome",
		MaxUSD:        1,
		MaxToolCalls:  25,
		MaxMinutes:    10,
	}
}

// Upper bounds of the caps. A larger value is a typing mistake.
const (
	maxUSD       = 1000
	maxToolCalls = 10000
	maxMinutes   = 24 * 60
)

// UnmarshalYAML reads each field on its own and never fails: a mistake in
// web: must not stop the MCP server, which reads the same file.
func (w *WebConfig) UnmarshalYAML(node *yaml.Node) error {
	*w = DefaultWeb()
	fields := map[string]yaml.Node{}
	if err := node.Decode(&fields); err != nil {
		w.warn("web: section is not a list of settings, defaults used")
		return nil
	}

	readField(w, fields, "port", &w.Port, false, func(v int) bool { return v >= 1 && v <= 65535 })
	readField(w, fields, "model", &w.Model, false, func(v string) bool { return slices.Contains(Models, v) })
	notBlank := func(v string) bool { return strings.TrimSpace(v) != "" }
	readField(w, fields, "reports_dir", &w.ReportsDir, false, notBlank)
	isCommand := func(v string) bool { _, err := SplitCommand(v); return err == nil }
	readField(w, fields, "claude_command", &w.ClaudeCommand, false, isCommand)
	readField(w, fields, "chrome_command", &w.ChromeCommand, false, isCommand)
	readField(w, fields, "max_usd", &w.MaxUSD, true, func(v float64) bool { return positive(v, maxUSD) })
	readField(w, fields, "max_tool_calls", &w.MaxToolCalls, true, func(v int) bool { return v > 0 && v <= maxToolCalls })
	readField(w, fields, "max_minutes", &w.MaxMinutes, true, func(v float64) bool { return positive(v, maxMinutes) })
	// A mistake below leaves the setting empty and is told apart: the web app
	// must not start with another access rule than the one asked for.
	before := len(w.Warnings)
	readField(w, fields, "listen", &w.Listen, false, isSocket)
	readField(w, fields, "public_origin", &w.PublicOrigin, false, isHTTPSOrigin)
	readField(w, fields, "tailscale_user", &w.TailscaleUser, false, func(v string) bool {
		return v != "" && !strings.ContainsFunc(v, func(r rune) bool { return unicode.IsSpace(r) || !unicode.IsPrint(r) })
	})
	readField(w, fields, "claude_token_file", &w.ClaudeTokenFile, false, notBlank)
	w.InvalidServer = append(w.InvalidServer, w.Warnings[before:]...)
	return nil
}

// isSocket accepts unix: and a clean absolute path. No network address is
// accepted: the app must never listen beyond this computer.
func isSocket(v string) bool {
	path, found := strings.CutPrefix(v, "unix:")
	return found && filepath.IsAbs(path) && filepath.Clean(path) == path && path != "/"
}

// isHTTPSOrigin accepts an origin exactly as a browser writes it, because it
// is compared with the Origin header.
func isHTTPSOrigin(v string) bool {
	u, err := url.Parse(v)
	if err != nil || u.Hostname() == "" || v != "https://"+u.Host || v != strings.ToLower(v) || strings.ContainsAny(v, "*") {
		return false
	}
	if u.Host == u.Hostname() {
		return true
	}
	port, err := strconv.Atoi(u.Port())
	return err == nil && port > 0 && port <= 65535 && port != 443 && u.Host == u.Hostname()+":"+strconv.Itoa(port)
}

func positive(v, limit float64) bool { return !math.IsNaN(v) && v > 0 && v <= limit }

func (w *WebConfig) warn(format string, args ...any) {
	w.Warnings = append(w.Warnings, fmt.Sprintf(format, args...))
}

// readField stores the value of key in dst when it is valid. Otherwise dst
// keeps its default, with a warning unless the key is simply absent and
// warnMissing is false.
func readField[T any](w *WebConfig, fields map[string]yaml.Node, key string, dst *T, warnMissing bool, valid func(T) bool) {
	node, found := fields[key]
	if !found {
		if warnMissing {
			w.warn("web.%s is missing, default %v used", key, *dst)
		}
		return
	}
	var v T
	if node.Tag == "!!null" || node.Decode(&v) != nil || !valid(v) {
		w.warn("web.%s is invalid, default %v used", key, *dst)
		return
	}
	*dst = v
}

// SplitCommand splits a command line into arguments. Single and double
// quotes group words; a backslash escapes the next character outside single
// quotes. Nothing else is interpreted: no variable, no pipe, no shell.
func SplitCommand(s string) ([]string, error) {
	var (
		args   []string
		cur    strings.Builder
		inWord bool
		quote  rune
		escape bool
	)
	for _, r := range s {
		switch {
		case escape:
			cur.WriteRune(r)
			escape = false
		case r == '\\' && quote != '\'':
			escape, inWord = true, true
		case quote != 0:
			if r == quote {
				quote = 0
			} else {
				cur.WriteRune(r)
			}
		case r == '\'' || r == '"':
			quote, inWord = r, true
		case r == ' ' || r == '\t' || r == '\n':
			if inWord {
				args = append(args, cur.String())
				cur.Reset()
				inWord = false
			}
		default:
			cur.WriteRune(r)
			inWord = true
		}
	}
	if quote != 0 || escape {
		return nil, errors.New("unfinished quote or escape in command")
	}
	if inWord {
		args = append(args, cur.String())
	}
	if len(args) == 0 || args[0] == "" {
		return nil, errors.New("empty command")
	}
	return args, nil
}

// Command splits a command line and makes its program usable from any folder:
// ~ is expanded and a relative path becomes absolute. A bare name is looked
// up in PATH as usual.
func Command(s string) ([]string, error) {
	args, err := SplitCommand(s)
	if err != nil {
		return nil, err
	}
	if args[0], err = ExpandHome(args[0]); err != nil {
		return nil, err
	}
	if strings.ContainsRune(args[0], filepath.Separator) {
		if args[0], err = filepath.Abs(args[0]); err != nil {
			return nil, err
		}
	}
	return args, nil
}

// ExpandHome replaces a leading ~ by the home folder.
func ExpandHome(path string) (string, error) {
	if path != "~" && !strings.HasPrefix(path, "~/") {
		return path, nil
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(home, strings.TrimPrefix(path, "~")), nil
}

// MakePrivate restricts the file to its owner (mode 600).
func MakePrivate(path string) error {
	info, err := os.Stat(path)
	if err != nil {
		return err
	}
	if info.Mode().Perm() == 0o600 {
		return nil
	}
	return os.Chmod(path, 0o600)
}
