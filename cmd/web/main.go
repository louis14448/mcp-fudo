// Command mcp-fudo-web is the local web app: a question about the restaurant
// typed in the browser becomes an HTML, PDF and JSON report on this computer.
package main

import (
	"bufio"
	"cmp"
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"io/fs"
	"log/slog"
	"net"
	"net/http"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/louisbiancherin/mcp-fudo/internal/config"
	"github.com/louisbiancherin/mcp-fudo/internal/engine"
	"github.com/louisbiancherin/mcp-fudo/internal/report"
	"github.com/louisbiancherin/mcp-fudo/internal/web"
)

const serverBinary = "mcp-fudo-server"

func main() {
	configFlag := flag.String("config", "", "path of config.yml (default: beside the bin folder, then the current folder)")
	noBrowser := flag.Bool("no-browser", false, "print the link without opening the browser")
	check := flag.Bool("health", false, "check that the running app answers, then exit")
	flag.Parse()
	slog.SetDefault(slog.New(slog.NewTextHandler(os.Stderr, nil)))
	if err := run(*configFlag, !*noBrowser, *check); err != nil {
		fmt.Fprintln(os.Stderr, "mcp-fudo-web :", err)
		os.Exit(1)
	}
}

func run(configFlag string, openBrowser, check bool) error {
	self, err := os.Executable()
	if err != nil {
		return err
	}
	if self, err = filepath.EvalSymlinks(self); err != nil {
		return err
	}
	binDir := filepath.Dir(self)
	configPath, err := findConfig(configFlag, binDir)
	if err != nil {
		return err
	}
	if err := config.MakePrivate(configPath); err != nil {
		return fmt.Errorf("impossible de protéger %s (mode 600) : %w", configPath, err)
	}
	cfg, err := config.Load(configPath)
	if err != nil {
		return fmt.Errorf("lecture de %s : %w", configPath, err)
	}
	if len(cfg.Web.InvalidServer) > 0 {
		return fmt.Errorf("réglage à corriger dans %s : %s", configPath, strings.Join(cfg.Web.InvalidServer, " ; "))
	}
	for _, w := range cfg.Web.Warnings {
		slog.Warn(w)
	}
	app, address, err := newApp(cfg.Web, configPath, binDir)
	if err != nil {
		return err
	}

	if check {
		app.Close()
		return health(address, cfg.Web.PublicOrigin, cfg.Web.TailscaleUser)
	}

	listener, err := listen(address)
	if errors.Is(err, syscall.EADDRINUSE) {
		return fmt.Errorf("l'adresse %s est déjà utilisée. L'application tourne peut-être déjà ; sinon, change web.port ou web.listen dans config.yml", address)
	}
	if err != nil {
		return err
	}
	ctx, cancel := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM, syscall.SIGHUP)
	defer cancel()
	server := &http.Server{Handler: app, ReadHeaderTimeout: 10 * time.Second,
		DisableGeneralOptionsHandler: true} // the guard sees every request
	served := make(chan error, 1)
	go func() { served <- server.Serve(listener) }()

	show := func() {
		link := app.NewLink()
		fmt.Println("Ouvre ce lien (il ne marche qu'une fois) :", link)
		if openBrowser {
			browse(link)
		}
	}
	if cfg.Web.PublicOrigin != "" {
		fmt.Println("Ouvre", cfg.Web.PublicOrigin, "depuis un appareil de ton compte Tailscale. Ctrl+C : arrêter l'application.")
	} else {
		show()
		fmt.Println("Entrée : nouveau lien. Ctrl+C : arrêter l'application.")
		go onEnter(os.Stdin, show)
	}

	select {
	case err = <-served:
	case <-ctx.Done():
		fmt.Println("Arrêt en cours…")
	}
	cancel()    // a second Ctrl+C ends the app at once
	app.Close() // ends the running question first
	closing, done := context.WithTimeout(context.Background(), 2*time.Second)
	defer done()
	if server.Shutdown(closing) != nil {
		_ = server.Close()
	}
	return err
}

// newApp builds the app and the address it listens on, this computer only:
// 127.0.0.1:port or unix:/path.
func newApp(w config.WebConfig, configPath, binDir string) (*web.App, string, error) {
	// On a port, any program of this computer could write the identity header.
	if (w.Listen == "") != (w.PublicOrigin == "") || (w.Listen == "") != (w.TailscaleUser == "") {
		return nil, "", errors.New("web.listen, web.public_origin et web.tailscale_user vont ensemble dans config.yml : donne les trois ou aucun")
	}
	claude, err := config.Command(w.ClaudeCommand)
	if err != nil {
		return nil, "", err
	}
	chrome, err := config.Command(w.ChromeCommand)
	if err != nil {
		return nil, "", err
	}
	dir, err := config.ExpandHome(w.ReportsDir)
	if err != nil {
		return nil, "", err
	}
	if dir, err = filepath.Abs(dir); err != nil {
		return nil, "", err
	}
	token, err := config.ExpandHome(w.ClaudeTokenFile)
	if err != nil {
		return nil, "", err
	}
	if token != "" {
		if token, err = filepath.Abs(token); err != nil {
			return nil, "", err
		}
	}
	host := net.JoinHostPort("127.0.0.1", strconv.Itoa(w.Port))
	address := cmp.Or(w.Listen, host)
	return web.New(web.Options{
		Host: host, PublicOrigin: w.PublicOrigin, User: w.TailscaleUser,
		Engine: &engine.ClaudeCode{Command: claude, Server: filepath.Join(binDir, serverBinary), Config: configPath, TokenFile: token},
		Store:  report.NewStore(dir, chrome),
		Limits: web.Limits{MaxUSD: w.MaxUSD, MaxCalls: w.MaxToolCalls, MaxTime: time.Duration(w.MaxMinutes * float64(time.Minute))},
		Models: config.Models,
		Model:  w.Model,
	}), address, nil
}

// split returns the network and the address for package net.
func split(address string) (network, name string) {
	if path, isSocket := strings.CutPrefix(address, "unix:"); isSocket {
		return "unix", path
	}
	return "tcp4", address
}

// listen opens the address. A socket is readable by its owner only (and by
// root, as tailscaled runs); one left by a killed app is replaced.
func listen(address string) (net.Listener, error) {
	network, name := split(address)
	if network != "unix" {
		return net.Listen(network, name)
	}
	// Whoever can write in the folder can put another socket in its place. No
	// access at all also covers ACLs: their mask is the group part of the mode,
	// and a default ACL would make the socket itself more open than the umask.
	if dir, err := os.Stat(filepath.Dir(name)); err != nil {
		return nil, err
	} else if dir.Mode().Perm()&0o077 != 0 {
		return nil, fmt.Errorf("le dossier %s est ouvert à d'autres comptes. Protège-le : chmod 700", filepath.Dir(name))
	}
	if info, err := os.Lstat(name); err == nil && info.Mode().Type() == fs.ModeSocket {
		conn, err := net.Dial(network, name)
		if err == nil {
			_ = conn.Close()
			return nil, syscall.EADDRINUSE
		}
		if errors.Is(err, syscall.ECONNREFUSED) { // nobody listens
			if err := os.Remove(name); err != nil {
				return nil, err
			}
		}
	}
	defer syscall.Umask(syscall.Umask(0o177)) // from its creation, not after it
	return net.Listen(network, name)
}

// health checks that the app answers, and that it refuses a request that is
// right in all but the identity, or the cookie. Behind tailscale serve, it also
// checks that the user of config.yml gets in.
func health(address, publicOrigin, user string) error {
	network, name := split(address)
	client := &http.Client{Timeout: 5 * time.Second, Transport: &http.Transport{
		DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
			return (&net.Dialer{}).DialContext(ctx, network, name)
		},
		DisableKeepAlives: true,
	}}
	target := "http://" + address + "/"
	if network == "unix" {
		target = "http://localhost/"
	}
	ask := func(login string, want int) error {
		req, err := http.NewRequest(http.MethodGet, target, nil)
		if err != nil {
			return err
		}
		if publicOrigin != "" {
			req.Header.Set("X-Forwarded-Host", strings.TrimPrefix(publicOrigin, "https://"))
		}
		if login != "" {
			req.Header.Set("Tailscale-User-Login", login)
		}
		res, err := client.Do(req)
		if err != nil {
			return err
		}
		_ = res.Body.Close()
		if res.StatusCode != want {
			return fmt.Errorf("status %d with login %q, want %d", res.StatusCode, login, want)
		}
		return nil
	}
	if err := ask("", http.StatusForbidden); err != nil || user == "" {
		return err
	}
	return ask(user, http.StatusOK)
}

// findConfig returns the absolute path of config.yml: the flag, then the
// folder above the one of the binary, then the current folder.
func findConfig(flagPath, binDir string) (string, error) {
	candidates := []string{filepath.Join(filepath.Dir(binDir), "config.yml"), "config.yml"}
	if flagPath != "" {
		candidates = []string{flagPath}
	}
	for _, c := range candidates {
		if info, err := os.Stat(c); err == nil && info.Mode().IsRegular() {
			return filepath.Abs(c)
		}
	}
	return "", fmt.Errorf("config.yml est introuvable (cherché ici : %q). Copie config.example.yml ou utilise --config", candidates)
}

// onEnter calls show at each line typed in the terminal.
func onEnter(in io.Reader, show func()) {
	for lines := bufio.NewScanner(in); lines.Scan(); {
		show()
	}
}

// browse opens the default browser, in a session of its own so that Ctrl+C
// in this terminal does not close it.
func browse(link string) {
	cmd := exec.Command("xdg-open", link)
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	if err := cmd.Start(); err != nil {
		slog.Warn("the browser could not be opened", "error", err)
		return
	}
	go func() { _ = cmd.Wait() }()
}
