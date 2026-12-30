// Command mcp-fudo-web is the local web app: a question about the restaurant
// typed in the browser becomes an HTML, PDF and JSON report on this computer.
package main

import (
	"bufio"
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"strconv"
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
	flag.Parse()
	slog.SetDefault(slog.New(slog.NewTextHandler(os.Stderr, nil)))
	if err := run(*configFlag, !*noBrowser); err != nil {
		fmt.Fprintln(os.Stderr, "mcp-fudo-web :", err)
		os.Exit(1)
	}
}

func run(configFlag string, openBrowser bool) error {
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
	for _, w := range cfg.Web.Warnings {
		slog.Warn(w)
	}
	app, address, err := newApp(cfg.Web, configPath, binDir)
	if err != nil {
		return err
	}

	listener, err := net.Listen("tcp4", address)
	if errors.Is(err, syscall.EADDRINUSE) {
		return fmt.Errorf("le port %d est déjà utilisé. L'application tourne peut-être déjà ; sinon, change web.port dans config.yml", cfg.Web.Port)
	}
	if err != nil {
		return err
	}
	ctx, cancel := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM, syscall.SIGHUP)
	defer cancel()
	server := &http.Server{Handler: app, ReadHeaderTimeout: 10 * time.Second}
	served := make(chan error, 1)
	go func() { served <- server.Serve(listener) }()

	show := func() {
		link := app.NewLink()
		fmt.Println("Ouvre ce lien (il ne marche qu'une fois) :", link)
		if openBrowser {
			browse(link)
		}
	}
	show()
	fmt.Println("Entrée : nouveau lien. Ctrl+C : arrêter l'application.")
	go onEnter(os.Stdin, show)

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

// newApp builds the app and the address it listens on, this computer only.
func newApp(w config.WebConfig, configPath, binDir string) (*web.App, string, error) {
	claude, err := config.SplitCommand(w.ClaudeCommand)
	if err != nil {
		return nil, "", err
	}
	chrome, err := config.SplitCommand(w.ChromeCommand)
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
	address := net.JoinHostPort("127.0.0.1", strconv.Itoa(w.Port))
	return web.New(web.Options{
		Host:   address,
		Engine: &engine.ClaudeCode{Command: claude, Server: filepath.Join(binDir, serverBinary), Config: configPath},
		Store:  report.NewStore(dir, chrome),
		Limits: web.Limits{MaxUSD: w.MaxUSD, MaxCalls: w.MaxToolCalls, MaxTime: time.Duration(w.MaxMinutes * float64(time.Minute))},
		Models: config.Models,
		Model:  w.Model,
	}), address, nil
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
