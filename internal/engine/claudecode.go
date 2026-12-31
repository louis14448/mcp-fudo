package engine

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"time"

	"github.com/louisbiancherin/mcp-fudo/internal/proc"
	"github.com/louisbiancherin/mcp-fudo/internal/report"
	"github.com/louisbiancherin/mcp-fudo/internal/tools"
)

// ClaudeCode runs the installed Claude Code on its subscription login, with
// the MCP server of this repository as its only source of data.
type ClaudeCode struct {
	Command []string // claude and its own arguments
	Server  string   // absolute path of mcp-fudo-server
	Config  string   // absolute path of config.yml, read by the server only

	// TokenFile holds the token of claude setup-token: the subscription, on a
	// login of its own. "" for the login in the home folder.
	TokenFile string
}

const (
	// dataShare is the part of the time cap left to data calls; the rest is
	// for writing the report.
	dataShare = 0.8
	// maxResultChars bounds one tool result, about 50,000 tokens. Above it,
	// the server tells the model to ask for less.
	maxResultChars = 120_000

	stopGrace = 3 * time.Second  // between SIGTERM and SIGKILL
	exitGrace = 10 * time.Second // for claude to exit after its result
)

// childEnv lists the only variables passed to claude. In particular no
// ANTHROPIC_* variable, which could switch the run to paid API billing.
var childEnv = []string{"HOME", "PATH", "USER", "LANG"}

func (c *ClaudeCode) Name() string { return "claude-code" }

func (c *ClaudeCode) Check() error {
	if _, err := exec.LookPath(c.Command[0]); err != nil {
		return fmt.Errorf("Claude Code est introuvable (commande « %s »). Installe-le ou corrige web.claude_command dans config.yml.", c.Command[0])
	}
	if info, err := os.Stat(c.Server); err != nil || info.IsDir() || info.Mode().Perm()&0o111 == 0 {
		return fmt.Errorf("Le serveur de données mcp-fudo-server est introuvable (%s). Compile-le à côté de mcp-fudo-web.", c.Server)
	}
	_, err := c.token()
	return err
}

// tokenEnv carries the token to claude. The app never takes it from its own
// environment.
const tokenEnv = "CLAUDE_CODE_OAUTH_TOKEN"

// token reads TokenFile again at each run, so that a new content needs
// no restart. The errors never hold the content.
func (c *ClaudeCode) token() (string, error) {
	if c.TokenFile == "" {
		return "", nil
	}
	info, err := os.Stat(c.TokenFile)
	if err != nil {
		return "", fmt.Errorf("Le jeton de Claude est introuvable (web.claude_token_file : %s).", c.TokenFile)
	}
	if info.Mode().Perm()&0o077 != 0 {
		return "", fmt.Errorf("Le jeton de Claude est lisible par d'autres comptes. Protège le fichier de web.claude_token_file : chmod 600 %s", c.TokenFile)
	}
	data, err := os.ReadFile(c.TokenFile)
	if err != nil {
		return "", fmt.Errorf("Le jeton de Claude est illisible (web.claude_token_file : %s).", c.TokenFile)
	}
	if fields := strings.Fields(string(data)); len(fields) == 1 {
		return fields[0], nil
	}
	return "", fmt.Errorf("Le fichier de web.claude_token_file doit contenir le jeton de « claude setup-token » et rien d'autre (%s).", c.TokenFile)
}

// mcpConfig is the MCP configuration of one run: paths and limits, never a
// credential.
func (c *ClaudeCode) mcpConfig(req Request, start time.Time) ([]byte, error) {
	deadline := start.Add(time.Duration(float64(req.MaxTime) * dataShare))
	return json.Marshal(map[string]any{"mcpServers": map[string]any{serverName: map[string]any{
		"command": c.Server,
		"args":    []string{"--config", c.Config},
		"env": map[string]string{
			tools.EnvMaxCalls:       strconv.Itoa(req.MaxCalls),
			tools.EnvDeadline:       deadline.Format(time.RFC3339Nano),
			tools.EnvMaxResultChars: strconv.Itoa(maxResultChars),
		},
	}}})
}

func (c *ClaudeCode) args(req Request, mcpFile string, start time.Time) []string {
	return append(c.Command[1:len(c.Command):len(c.Command)],
		"-p", "--restricted", "--strict-mcp-config", "--mcp-config", mcpFile,
		"--tools", "", "--allowedTools", toolPrefix+"*", "--permission-prompts", "none",
		"--disable-slash-commands", "--no-session-persistence",
		"--model", req.Model, "--max-budget-usd", strconv.FormatFloat(req.MaxUSD, 'f', -1, 64),
		"--json-schema", report.Schema, "--system-prompt", systemPrompt(start),
		"--output-format", "stream-json", "--verbose")
}

func environ() []string {
	var env []string
	for _, name := range childEnv {
		if v, found := os.LookupEnv(name); found {
			env = append(env, name+"="+v)
		}
	}
	return env
}

// Run implements Engine.
func (c *ClaudeCode) Run(ctx context.Context, req Request, onCall func(Call)) Result {
	start := time.Now()
	s := newStream(onCall)
	status, reason := c.run(ctx, req, s, start)
	s.interrupt()
	r := Result{
		Status: status, Reason: reason, ModelID: s.modelID, CostUSD: s.cost,
		Calls: s.calls, StartedAt: start, EndedAt: time.Now(),
	}
	if status == Complete || status == Partial {
		if s.answer != nil {
			content, err := report.ParseContent(s.answer)
			if err != nil {
				slog.Warn("invalid answer", "error", err)
				r.Status, r.Reason = Failed, "La réponse de Claude n'a pas le format attendu. Relance la question."
				return r
			}
			r.Content, r.Raw = content, s.answer
			if !content.Complete && status == Complete {
				r.Status, r.Reason = Partial, "Des données manquent pour répondre entièrement à la question."
			}
		}
	}
	return r
}

// withoutToken returns the end of a text of claude that is safe to log.
func withoutToken(text, token string) string {
	if token != "" {
		text = strings.ReplaceAll(text, token, "[token]")
	}
	return text[max(0, len(text)-2000):] // shorter than tail, which can cut a token
}

// run starts claude, follows it to its end and tells how it ended.
func (c *ClaudeCode) run(ctx context.Context, req Request, s *stream, start time.Time) (Status, string) {
	token, err := c.token()
	if err != nil {
		return Failed, err.Error()
	}
	dir, err := os.MkdirTemp("", "fudo-web-")
	if err != nil {
		slog.Error("temporary folder", "error", err)
		return Failed, "Le dossier temporaire n'a pas pu être créé."
	}
	defer func() { _ = os.RemoveAll(dir) }()
	work := filepath.Join(dir, "work") // stays empty
	mcpFile := filepath.Join(dir, "mcp.json")
	config, err := c.mcpConfig(req, start)
	if err := errors.Join(err, os.Mkdir(work, 0o700), os.WriteFile(mcpFile, config, 0o600)); err != nil {
		slog.Error("temporary files", "error", err)
		return Failed, "Les fichiers temporaires n'ont pas pu être créés."
	}

	cmd := exec.Command(c.Command[0], c.args(req, mcpFile, start)...)
	cmd.Dir, cmd.Env = work, environ()
	if token != "" {
		cmd.Env = append(cmd.Env, tokenEnv+"="+token)
	}
	cmd.Stdin = strings.NewReader("Question :\n" + req.Question + "\n")
	stderr := &tail{limit: 4000}
	cmd.Stderr = stderr
	cmd.WaitDelay = time.Second
	proc.Isolate(cmd)
	proc.DieWithParent(cmd)
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	stdout, err := cmd.StdoutPipe()
	if err == nil {
		err = cmd.Start()
	}
	if err != nil {
		slog.Error("start claude", "error", err)
		return Failed, "Claude Code n'a pas pu démarrer (commande « " + c.Command[0] + " »)."
	}

	defer proc.End(cmd, time.Second) // whatever claude left behind
	stopped, stop, waitErr := follow(ctx, req, s, start, cmd, stdout)

	switch {
	case stopped:
		return Stopped, ""
	case stop != nil && stop.partial:
		return Partial, stop.reason
	case stop != nil:
		return Failed, stop.reason
	}
	status, reason := s.outcome(req)
	if status == Failed {
		slog.Warn("run failed", "reason", reason, "exit", waitErr, "claude", withoutToken(s.errorText, token), "stderr", withoutToken(stderr.String(), token))
		if s.loggedOut && token != "" {
			reason = "Claude refuse le jeton de l'abonnement, peut-être expiré. Crée-en un autre avec « claude setup-token » et remplace le contenu de " + c.TokenFile + "."
		}
	}
	return status, reason
}

// follow reads the events and waits for the exit of claude. Until then, it
// ends the process group when ctx is cancelled, at the time cap or on a halt.
func follow(ctx context.Context, req Request, s *stream, start time.Time, cmd *exec.Cmd, stdout io.ReadCloser) (stopped bool, stop *halt, waitErr error) {
	lines := make(chan []byte)
	go func() {
		defer close(lines)
		r := bufio.NewReader(stdout)
		for {
			line, err := r.ReadBytes('\n')
			if len(line) > 0 {
				lines <- line
			}
			if err != nil {
				return
			}
		}
	}()

	timeCap := time.NewTimer(time.Until(start.Add(req.MaxTime)))
	defer timeCap.Stop()
	done := ctx.Done()
	ending := false
	var kills []*time.Timer
	defer func() {
		for _, t := range kills {
			t.Stop()
		}
	}()
	answered := false
	exited := make(chan error, 1)
	end := func() {
		ending = true
		done = nil
		if stop != nil && stop.atOnce {
			proc.Kill(cmd)
		} else {
			proc.Terminate(cmd)
		}
		kills = append(kills,
			time.AfterFunc(stopGrace, func() { proc.Kill(cmd) }),
			// A process that left the group could hold the output open.
			time.AfterFunc(stopGrace+500*time.Millisecond, func() { _ = stdout.Close() }))
	}
	for {
		select {
		case line, open := <-lines:
			if !open {
				lines = nil
				go func() { exited <- cmd.Wait() }() // only once all is read
				continue
			}
			if ending {
				continue // drain
			}
			if stop = s.line(line); stop != nil {
				end()
			} else if s.sawResult && !answered {
				// The answer is here: only the exit is still awaited.
				answered = true
				timeCap.Reset(exitGrace)
			}
		case waitErr = <-exited:
			return stopped, stop, waitErr
		case <-done:
			stopped = true
			end()
		case <-timeCap.C:
			if ending {
				continue
			}
			if !s.sawResult {
				stop = &halt{partial: true, reason: "La durée maximale de " + minutes(req.MaxTime) + " est atteinte."}
			}
			end()
		}
	}
}

// outcome tells how a run that ended by itself went.
func (s *stream) outcome(req Request) (Status, string) {
	switch {
	case s.answer != nil && s.good > 0 && s.limit != "":
		return Partial, s.limitReason()
	case s.answer != nil && s.good > 0:
		return Complete, ""
	case s.costCap:
		return Partial, fmt.Sprintf("Le plafond de coût de %s USD est atteint.", strings.Replace(strconv.FormatFloat(req.MaxUSD, 'f', -1, 64), ".", ",", 1))
	case s.loggedOut:
		return Failed, "Claude Code n'est pas connecté. Lance « claude » dans un terminal et connecte-toi, puis relance la question."
	case s.answer == nil && s.usageLimited:
		return Failed, "La limite d'utilisation de l'abonnement Claude est atteinte. Réessaie plus tard."
	case s.answer != nil:
		return Failed, s.noDataReason()
	case !s.sawInit:
		return Failed, "Claude Code s'est arrêté sans répondre. Vérifie que « claude » fonctionne dans un terminal."
	}
	return Failed, "Claude Code s'est arrêté avant la fin du rapport. Relance la question."
}

// noDataReason explains an answer without any successful data call: its
// figures, if any, could not come from FUDO.
func (s *stream) noDataReason() string {
	switch {
	case len(s.calls) == 0:
		return "Aucune donnée FUDO n'a été consultée pour cette question. Reformule-la en parlant des ventes, produits, dépenses, caisse, stock ou pourboires."
	case strings.Contains(s.lastFail, "authenticate returned 4") || strings.Contains(s.lastFail, "fudo: unauthorized"):
		return "FUDO refuse la connexion. Vérifie l'identifiant et le mot de passe FUDO dans config.yml."
	case strings.Contains(s.lastFail, "fudo: rate limit"):
		return "FUDO limite le nombre de requêtes. Attends cinq minutes, puis relance la question."
	case s.limit != "":
		return s.limitReason() + " Aucune donnée FUDO n'a pu être lue."
	}
	return "Aucune donnée FUDO n'a pu être lue : tous les appels ont échoué."
}

func minutes(d time.Duration) string {
	if d < time.Minute {
		return fmt.Sprintf("%d s", int(d.Seconds()))
	}
	return strings.Replace(strconv.FormatFloat(float64(int(d.Minutes()*10))/10, 'f', -1, 64), ".", ",", 1) + " min"
}

// tail keeps the last bytes written to it.
type tail struct {
	limit int
	data  []byte
}

func (t *tail) Write(p []byte) (int, error) {
	t.data = append(t.data, p...)
	t.data = t.data[max(0, len(t.data)-t.limit):]
	return len(p), nil
}

func (t *tail) String() string { return string(t.data) }
