package report

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/url"
	"os"
	"os/exec"
	"time"

	"github.com/louisbiancherin/mcp-fudo/internal/proc"
)

const pdfTimeout = 60 * time.Second

// printPDF prints htmlPath to pdfPath with a headless Chrome. The error text
// is in French, for the user; details go to the log.
func printPDF(ctx context.Context, command []string, htmlPath, pdfPath string, timeout time.Duration) error {
	profile, err := os.MkdirTemp("", "fudo-chrome-")
	if err != nil {
		return errors.New("dossier temporaire impossible à créer")
	}
	defer func() { _ = os.RemoveAll(profile) }()

	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	args := append(command[1:len(command):len(command)],
		"--headless", "--no-pdf-header-footer", "--user-data-dir="+profile,
		"--print-to-pdf="+pdfPath, (&url.URL{Scheme: "file", Path: htmlPath}).String())
	cmd := exec.CommandContext(ctx, command[0], args...)
	proc.Isolate(cmd)
	cmd.Cancel = func() error { proc.Kill(cmd); return nil }
	cmd.WaitDelay = 2 * time.Second
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	runErr := cmd.Run()
	proc.End(cmd, time.Second)

	switch {
	case errors.Is(ctx.Err(), context.DeadlineExceeded):
		return fmt.Errorf("Chrome n'a pas répondu en %d secondes", int(timeout.Seconds()))
	case ctx.Err() != nil:
		return errors.New("impression interrompue")
	case errors.Is(runErr, exec.ErrNotFound) || errors.Is(runErr, os.ErrNotExist):
		return fmt.Errorf("commande Chrome introuvable (%s)", command[0])
	}
	if errors.Is(runErr, exec.ErrWaitDelay) {
		runErr = nil // Chrome succeeded, only a helper of its own was still there
	}
	if runErr != nil || !isPDF(pdfPath) {
		tail := stderr.Bytes()
		slog.Warn("chrome printed no PDF", "error", runErr, "stderr", string(tail[max(0, len(tail)-500):]))
		return errors.New("Chrome n'a pas produit de fichier valable")
	}
	return nil
}

// isPDF checks both ends of the file, so that a cut file is refused.
func isPDF(path string) bool {
	data, err := os.ReadFile(path)
	return err == nil && bytes.HasPrefix(data, []byte("%PDF-")) &&
		bytes.Contains(data[max(0, len(data)-1024):], []byte("%%EOF"))
}
