package engine

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/louisbiancherin/mcp-fudo/internal/tools"
)

// The test binary is also the fake claude: "test -- fake-claude <mode> <dir>"
// followed by the arguments of the engine.
func TestMain(m *testing.M) {
	if i := slices.Index(os.Args, "fake-claude"); i > 0 {
		fakeClaude(os.Args[i+1], os.Args[i+2], os.Args[i+3:])
		return
	}
	os.Exit(m.Run())
}

const (
	initLine = `{"type":"system","subtype":"init","apiKeySource":"none","model":"claude-x","tools":["StructuredOutput","mcp__fudo__get_sales"],"mcp_servers":[{"name":"fudo","status":"connected"}]}`
	answerOK = `{"title":"Ventes","period":"2026","summary":"S","complete":true,"blocks":[],"notes":[]}`
)

func callEvent(turn, id string) string {
	return `{"type":"assistant","message":{"id":"` + turn + `","content":[{"type":"tool_use","id":"` + id + `","name":"mcp__fudo__get_sales","input":{"t1":"2026-01-01"}}]}}`
}

func resultEvent(id, text string, isError bool) string {
	quoted, _ := json.Marshal(text)
	return `{"type":"user","message":{"content":[{"type":"tool_result","tool_use_id":"` + id + `","is_error":` + strconv.FormatBool(isError) + `,"content":[{"type":"text","text":` + string(quoted) + `}]}]}}`
}

func success(answer string) string {
	return `{"type":"result","subtype":"success","is_error":false,"total_cost_usd":0.12,"structured_output":` + answer + `}`
}

// scripts are the runs that simply print events. The last field of an exit
// other than 0 is written as "exit N".
var scripts = map[string][]string{
	"complete": {initLine, "not json", callEvent("m1", "a"), resultEvent("a", "bad argument", true), callEvent("m2", "b"), resultEvent("b", "{}", false), `{"type":"assistant","message":{"id":"m3","content":[{"type":"tool_use","id":"z","name":"StructuredOutput","input":{}}]}}`, success(answerOK)},
	"missing":  {initLine, callEvent("m1", "a"), resultEvent("a", "{}", false), success(strings.Replace(answerOK, "true", "false", 1))},
	"soft-limit": {initLine, callEvent("m1", "a"), resultEvent("a", "{}", false), callEvent("m2", "b"), callEvent("m2", "c"),
		resultEvent("b", tools.MarkerCalls+" stop", true), resultEvent("c", tools.MarkerCalls+" stop", true),
		callEvent("m3", "d"), callEvent("m3", "e"), resultEvent("d", tools.MarkerCalls, true), resultEvent("e", tools.MarkerCalls, true), success(answerOK)},
	"marker-in-data": {initLine, callEvent("m1", "a"), resultEvent("a", tools.MarkerCalls, false), success(answerOK)},
	"cost":           {initLine, callEvent("m1", "a"), resultEvent("a", "{}", false), `{"type":"result","subtype":"error_max_budget_usd","is_error":true,"total_cost_usd":1.01}`, "exit 1"},
	"crash":          {initLine, callEvent("m1", "a"), resultEvent("a", "{}", false), "exit 2"},
	"crash-at-once":  {"exit 2"},
	"no-data":        {initLine, success(answerOK)},
	"fudo-refused":   {initLine, callEvent("m1", "a"), resultEvent("a", "fudo: authenticate returned 401", true), success(answerOK)},
	"bad-answer":     {initLine, callEvent("m1", "a"), resultEvent("a", "{}", false), success(`{"title":3}`)},
	"logged-out":     {initLine, `{"type":"assistant","error":"authentication_failed","message":{"id":"m","content":[{"type":"text","text":"Not logged in"}]}}`, `{"type":"result","subtype":"success","is_error":true,"result":"Not logged in"}`, "exit 1"},
	"tells-token":    {initLine, `{"type":"assistant","error":"authentication_failed","message":{"id":"m","content":[{"type":"text","text":"bad TOKEN"}]}}`, "exit 1"},
	"no-init":        {callEvent("m1", "a"), resultEvent("a", "{}", false), success(answerOK)},
	"usage-limit":    {initLine, `{"type":"rate_limit_event","rate_limit_info":{"status":"rejected","isUsingOverage":false}}`, `{"type":"result","subtype":"success","is_error":true,"result":"limit"}`, "exit 1"},
}

// hanging runs print events, start a child, then wait for a signal.
var hanging = map[string][]string{
	"hang":          {initLine, callEvent("m1", "a"), resultEvent("a", "{}", false)},
	"hang-stubborn": {initLine}, // ignores SIGTERM
	"api-key":       {strings.Replace(initLine, `"none"`, `"ANTHROPIC_API_KEY"`, 1)},
	"no-key-field":  {`{"type":"system","subtype":"init","tools":[]}`},
	"overage":       {initLine, `{"type":"rate_limit_event","rate_limit_info":{"status":"allowed","isUsingOverage":true}}`},
	"foreign-tool":  {strings.Replace(initLine, `"StructuredOutput"`, `"Bash"`, 1)},
	"foreign-mcp":   {strings.Replace(initLine, `"name":"fudo"`, `"name":"other"`, 1)},
	"odd-init":      {strings.Replace(initLine, `"tools":["StructuredOutput","mcp__fudo__get_sales"]`, `"tools":[{"name":"x"}]`, 1)},
	"no-overage":    {initLine, `{"type":"rate_limit_event","rate_limit_info":{"status":"allowed"}}`},
	"cut-result":    {initLine, callEvent("m1", "a"), resultEvent("a", "<persisted-output>\nOutput too large", false)},
	"cut-result-2":  {initLine, callEvent("m1", "a"), resultEvent("a", "Error: result (110,016 characters across 1 line) exceeds", false)},
	"no-tool-list":  {`{"type":"system","subtype":"init","apiKeySource":"none","mcp_servers":[]}`},
	"no-server":     {`{"type":"system","subtype":"init","apiKeySource":"none","tools":[],"mcp_servers":[]}`},
	"no-mcp-list":   {`{"type":"system","subtype":"init","apiKeySource":"none","tools":[]}`},
	"foreign-use":   {initLine, `{"type":"assistant","message":{"id":"m","content":[{"type":"tool_use","id":"a","name":"Bash","input":{}}]}}`},
	"odd-overage":   {initLine, `{"type":"rate_limit_event","rate_limit_info":{"status":3,"isUsingOverage":true}}`},
	"chatty-exit":   {initLine, callEvent("m1", "a"), resultEvent("a", "{}", false), success(answerOK)}, // then never exits
	"closes-output": {initLine},
	"server-down":   {strings.Replace(initLine, `"connected"`, `"failed"`, 1)},
	"insists": {initLine, callEvent("m1", "a"), resultEvent("a", tools.MarkerDeadline, true),
		callEvent("m2", "b"), callEvent("m2", "c"), resultEvent("b", tools.MarkerDeadline, true), resultEvent("c", tools.MarkerDeadline, true), callEvent("m3", "d")},
}

func btoi(b bool) int {
	if b {
		return 1
	}
	return 0
}

func fakeClaude(mode, dir string, args []string) {
	question, _ := io.ReadAll(os.Stdin)
	wd, _ := os.Getwd()
	files, _ := os.ReadDir(wd)
	mcp := ""
	if i := slices.Index(args, "--mcp-config"); i >= 0 {
		data, _ := os.ReadFile(args[i+1])
		mcp = string(data)
	}
	seen, _ := json.Marshal(map[string]any{"env": os.Environ(), "args": args, "question": string(question), "files": len(files), "wd": wd, "mcp": mcp})
	_ = os.WriteFile(filepath.Join(dir, "seen.json"), seen, 0o600)

	if events, found := hanging[mode]; found {
		if mode == "hang-stubborn" {
			signal.Ignore(syscall.SIGTERM)
		}
		child := exec.Command("sleep", "60")
		_ = child.Start()
		_ = os.WriteFile(filepath.Join(dir, "child"), []byte(strconv.Itoa(child.Process.Pid)), 0o600)
		for _, e := range events {
			fmt.Println(e)
		}
		for range 100 * btoi(mode == "chatty-exit") {
			time.Sleep(500 * time.Millisecond)
			fmt.Println(`{"type":"tool_progress"}`)
		}
		if mode == "closes-output" {
			_ = os.Stdout.Close()
		}
		time.Sleep(60 * time.Second)
		return
	}
	for _, e := range scripts[mode] {
		if mode == "tells-token" {
			e = strings.Replace(e, "TOKEN", os.Getenv(tokenEnv), 1)
			fmt.Fprintln(os.Stderr, "env:", os.Getenv(tokenEnv))
		}
		if code, isExit := strings.CutPrefix(e, "exit "); isExit {
			n, _ := strconv.Atoi(code)
			os.Exit(n)
		}
		fmt.Println(e)
	}
}

type run struct {
	Result
	dir   string
	calls []Call
	took  time.Duration
}

func runFake(t *testing.T, ctx context.Context, mode string, change func(*Request)) run {
	t.Helper()
	dir := t.TempDir()
	c := &ClaudeCode{Command: []string{os.Args[0], "--", "fake-claude", mode, dir}, Server: "/opt/mcp-fudo-server", Config: "/etc/fudo/config.yml"}
	req := Request{Question: "Ventes de « tacos » ?", Model: "haiku", MaxUSD: 1.5, MaxCalls: 25, MaxTime: 30 * time.Second}
	if change != nil {
		change(&req)
	}
	r := run{dir: dir}
	start := time.Now()
	r.Result = c.Run(ctx, req, func(call Call) { r.calls = append(r.calls, call) })
	r.took = time.Since(start)
	return r
}

// childGone checks that the process started by the fake claude has ended.
func (r run) childGone(t *testing.T) {
	t.Helper()
	data, err := os.ReadFile(filepath.Join(r.dir, "child"))
	if err != nil {
		t.Fatal(err)
	}
	pid, _ := strconv.Atoi(string(data))
	for range 50 {
		// A zombie waiting for its new parent has ended too.
		stat, err := os.ReadFile(fmt.Sprintf("/proc/%d/stat", pid))
		if err != nil || strings.Contains(string(stat), ") Z ") {
			return
		}
		time.Sleep(20 * time.Millisecond)
	}
	_ = syscall.Kill(pid, syscall.SIGKILL)
	t.Errorf("child process %d still runs", pid)
}

func TestRun_Outcomes(t *testing.T) {
	t.Parallel()
	for _, c := range []struct {
		mode    string
		status  Status
		content bool
		reason  string
	}{
		{"complete", Complete, true, ""},
		{"missing", Partial, true, "données manquent"},
		{"soft-limit", Partial, true, "nombre maximum d'appels"},
		{"marker-in-data", Complete, true, ""},
		{"cost", Partial, false, "plafond de coût de 1,5 USD"},
		{"crash", Failed, false, "avant la fin"},
		{"crash-at-once", Failed, false, "sans répondre"},
		{"no-data", Failed, false, "Aucune donnée FUDO"},
		{"fudo-refused", Failed, false, "FUDO refuse la connexion"},
		{"bad-answer", Failed, false, "format attendu"},
		{"logged-out", Failed, false, "pas connecté"},
		{"usage-limit", Failed, false, "limite d'utilisation"},
		{"no-init", Failed, false, "format inconnu"},
	} {
		t.Run(c.mode, func(t *testing.T) {
			t.Parallel()
			r := runFake(t, context.Background(), c.mode, nil)
			if r.Status != c.status || (r.Content != nil) != c.content || !strings.Contains(r.Reason, c.reason) || (c.reason == "") != (r.Reason == "") {
				t.Errorf("status %d, content %v, reason %q; want %d, %v, %q", r.Status, r.Content != nil, r.Reason, c.status, c.content, c.reason)
			}
		})
	}
}

func TestRun_RecordsCalls(t *testing.T) {
	r := runFake(t, context.Background(), "complete", nil)
	if len(r.Calls) != 2 || !r.Calls[0].Error || r.Calls[1].Error || r.Calls[0].Name != "get_sales" || r.Calls[0].Args["t1"] != "2026-01-01" {
		t.Errorf("calls = %+v", r.Calls)
	}
	if r.Calls[0].ErrorText != "bad argument" || r.Calls[1].ErrorText != "" {
		t.Errorf("error texts = %q, %q", r.Calls[0].ErrorText, r.Calls[1].ErrorText)
	}
	if len(r.calls) != 2 || r.calls[1].Number != 2 || r.calls[1].Args != "t1=2026-01-01" {
		t.Errorf("progress = %+v", r.calls)
	}
	if r.CostUSD == nil || *r.CostUSD != 0.12 || r.ModelID != "claude-x" || string(r.Raw) != answerOK {
		t.Errorf("result = %+v", r.Result)
	}
}

func TestRun_HaltsKillTheGroup(t *testing.T) {
	t.Parallel()
	for _, c := range []struct {
		mode   string
		status Status
		reason string
	}{
		{"api-key", Failed, "clé API"},
		{"no-key-field", Failed, "clé API"},
		{"overage", Failed, "payante"},
		{"foreign-tool", Failed, "outil non prévu"},
		{"foreign-mcp", Failed, "serveur MCP non prévu"},
		{"server-down", Failed, "mcp-fudo-server"},
		{"odd-init", Failed, "format inconnu"},
		{"odd-overage", Failed, "format inconnu"},
		{"no-overage", Failed, "format inconnu"},
		{"cut-result", Failed, "coupé un résultat"},
		{"cut-result-2", Failed, "coupé un résultat"},
		{"no-tool-list", Failed, "format inconnu"},
		{"no-server", Failed, "mcp-fudo-server"},
		{"no-mcp-list", Failed, "format inconnu"},
		{"foreign-use", Failed, "utilise un outil non prévu"},
		{"insists", Partial, "continué à demander"},
	} {
		t.Run(c.mode, func(t *testing.T) {
			t.Parallel()
			r := runFake(t, context.Background(), c.mode, nil)
			if r.Status != c.status || !strings.Contains(r.Reason, c.reason) || r.Content != nil {
				t.Errorf("status %d, reason %q", r.Status, r.Reason)
			}
			if r.took > 5*time.Second {
				t.Errorf("took %s", r.took)
			}
			r.childGone(t)
			if c.mode == "insists" {
				last := r.Calls[len(r.Calls)-1]
				if !last.Error || !last.Interrupted || r.Calls[0].Interrupted || r.CostUSD != nil {
					t.Errorf("calls = %+v, cost = %v", r.Calls, r.CostUSD)
				}
			}
		})
	}
}

func TestRun_TimeCap(t *testing.T) {
	t.Parallel()
	for _, mode := range []string{"hang", "hang-stubborn", "closes-output"} {
		t.Run(mode, func(t *testing.T) {
			t.Parallel()
			r := runFake(t, context.Background(), mode, func(req *Request) { req.MaxTime = time.Second })
			if r.Status != Partial || !strings.Contains(r.Reason, "durée maximale de 1 s") || r.Content != nil {
				t.Errorf("status %d, reason %q", r.Status, r.Reason)
			}
			r.childGone(t)
		})
	}
}

func TestRun_ChattyExitIsBounded(t *testing.T) {
	t.Parallel()
	r := runFake(t, context.Background(), "chatty-exit", nil)
	if r.Status != Complete || r.took < exitGrace || r.took > exitGrace+4*time.Second {
		t.Errorf("status %d after %s, reason %q", r.Status, r.took, r.Reason)
	}
	r.childGone(t)
}

func TestRun_Stop(t *testing.T) {
	t.Parallel()
	for _, mode := range []string{"hang", "hang-stubborn", "closes-output"} {
		t.Run(mode, func(t *testing.T) {
			t.Parallel()
			ctx, cancel := context.WithTimeout(context.Background(), time.Second)
			defer cancel()
			r := runFake(t, ctx, mode, nil)
			if r.Status != Stopped {
				t.Errorf("status %d, reason %q", r.Status, r.Reason)
			}
			if r.took > 6*time.Second { // one second of run, less than five to stop
				t.Errorf("took %s", r.took)
			}
			r.childGone(t)
		})
	}
}

func TestRun_CommandAndIsolation(t *testing.T) {
	t.Setenv("ANTHROPIC_API_KEY", "k")
	t.Setenv("ANTHROPIC_AUTH_TOKEN", "k")
	t.Setenv("CLAUDE_CODE_USE_BEDROCK", "1")
	t.Setenv("MCP_FUDO_MAX_CALLS", "3")
	t.Setenv("LANG", "fr_FR.UTF-8")
	r := runFake(t, context.Background(), "complete", nil)
	data, err := os.ReadFile(filepath.Join(r.dir, "seen.json"))
	if err != nil {
		t.Fatal(err)
	}
	var seen struct {
		Env, Args         []string
		Question, WD, MCP string
		Files             int
	}
	if err := json.Unmarshal(data, &seen); err != nil {
		t.Fatal(err)
	}
	for _, kv := range seen.Env {
		name, _, _ := strings.Cut(kv, "=")
		if !slices.Contains(childEnv, name) && name != "PWD" { // PWD is set by os/exec
			t.Errorf("variable %s reached claude", name)
		}
	}
	if !slices.Contains(seen.Env, "LANG=fr_FR.UTF-8") {
		t.Error("LANG is missing")
	}
	if !strings.Contains(seen.Question, "Ventes de « tacos » ?") || strings.Contains(strings.Join(seen.Args, " "), "Ventes de") {
		t.Errorf("question = %q, args = %q", seen.Question, seen.Args)
	}
	for _, want := range [][]string{
		{"-p"}, {"--restricted"}, {"--strict-mcp-config"}, {"--tools", ""}, {"--allowedTools", "mcp__fudo__*"},
		{"--permission-prompts", "none"}, {"--disable-slash-commands"}, {"--no-session-persistence"},
		{"--model", "haiku"}, {"--max-budget-usd", "1.5"}, {"--output-format", "stream-json"}, {"--verbose"},
	} {
		i := slices.Index(seen.Args, want[0])
		if i < 0 || (len(want) == 2 && seen.Args[i+1] != want[1]) {
			t.Errorf("args lack %q", want)
		}
	}
	if seen.Files != 0 {
		t.Errorf("work folder holds %d files", seen.Files)
	}
	if _, err := os.Stat(filepath.Dir(seen.WD)); !os.IsNotExist(err) {
		t.Errorf("temporary folder not removed: %v", err)
	}
	var mcp struct {
		MCPServers map[string]struct {
			Command string
			Args    []string
			Env     map[string]string
		}
	}
	if err := json.Unmarshal([]byte(seen.MCP), &mcp); err != nil {
		t.Fatal(err)
	}
	server := mcp.MCPServers["fudo"]
	limits, err := tools.LimitsFromEnv(func(k string) string { return server.Env[k] })
	if err != nil || limits.MaxCalls != 25 || limits.MaxResultChars != maxResultChars {
		t.Errorf("limits = %+v, %v", limits, err)
	}
	if d := time.Until(limits.Deadline); d < 15*time.Second || d > 24*time.Second {
		t.Errorf("data deadline in %s, want 80%% of 30 s", d)
	}
	if server.Command != "/opt/mcp-fudo-server" || !slices.Equal(server.Args, []string{"--config", "/etc/fudo/config.yml"}) {
		t.Errorf("server = %+v", server)
	}
}

func TestCheck(t *testing.T) {
	ok := &ClaudeCode{Command: []string{"sh"}, Server: os.Args[0]}
	if err := ok.Check(); err != nil {
		t.Error(err)
	}
	if err := (&ClaudeCode{Command: []string{"no-such-claude"}, Server: os.Args[0]}).Check(); err == nil {
		t.Error("missing claude accepted")
	}
	if err := (&ClaudeCode{Command: []string{"sh"}, Server: "/no/server"}).Check(); err == nil {
		t.Error("missing server accepted")
	}
}

func TestSystemPrompt(t *testing.T) {
	// 01:30 UTC on 31 December is still 30 December in Santiago.
	got := systemPrompt(time.Date(2026, 12, 31, 1, 30, 0, 0, time.UTC))
	if !strings.Contains(got, "Wednesday 2026-12-30") || strings.Contains(got, "%!") || !strings.Contains(got, tools.MarkerCalls) {
		t.Errorf("prompt = %s", got)
	}
}

func TestRun_TokenFile(t *testing.T) {
	const token = "sk-ant-oat01-invented"
	path := filepath.Join(t.TempDir(), "token")
	write := func(text string, mode os.FileMode) {
		t.Helper()
		if err := os.WriteFile(path, []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
		if err := os.Chmod(path, mode); err != nil {
			t.Fatal(err)
		}
	}
	try := func(mode string) (Result, string) {
		dir := t.TempDir()
		c := &ClaudeCode{Command: []string{os.Args[0], "--", "fake-claude", mode, dir}, Server: os.Args[0], Config: "/c.yml", TokenFile: path}
		r := c.Run(context.Background(), Request{Question: "?", Model: "haiku", MaxUSD: 1, MaxCalls: 5, MaxTime: 30 * time.Second}, func(Call) {})
		if (c.Check() == nil) != (r.Status != Failed || mode == "logged-out") {
			t.Errorf("Check() = %v, status %d", c.Check(), r.Status)
		}
		seen, _ := os.ReadFile(filepath.Join(dir, "seen.json"))
		return r, string(seen)
	}

	t.Setenv("ANTHROPIC_API_KEY", "invented")
	t.Setenv("CLAUDE_CODE_OAUTH_TOKEN", "from-the-environment")
	write(token+"\n", 0o600)
	r, seen := try("complete")
	if r.Status != Complete || !strings.Contains(seen, `"CLAUDE_CODE_OAUTH_TOKEN=`+token+`"`) ||
		strings.Contains(seen, "from-the-environment") || strings.Contains(seen, "ANTHROPIC_") || strings.Count(seen, token) != 1 {
		t.Errorf("status %d, claude got %s", r.Status, seen)
	}
	if r, _ := try("logged-out"); !strings.Contains(r.Reason, "claude setup-token") {
		t.Errorf("refused token: %q", r.Reason)
	}

	for name, prepare := range map[string]func(){
		"empty":              func() { write(" \n", 0o600) },
		"two lines":          func() { write(token+"\n"+token, 0o600) },
		"readable by others": func() { write(token, 0o644) },
		"missing":            func() { _ = os.Remove(path) },
	} {
		prepare()
		r, seen := try("complete")
		if r.Status != Failed || !strings.Contains(r.Reason, "claude_token_file") || strings.Contains(r.Reason, token) || seen != "" {
			t.Errorf("%s: status %d, reason %q, claude started: %v", name, r.Status, r.Reason, seen != "")
		}
	}
}

func TestRun_TokenIsNotLogged(t *testing.T) {
	const token = "sk-ant-oat01-invented"
	path := filepath.Join(t.TempDir(), "token")
	if err := os.WriteFile(path, []byte(token), 0o600); err != nil {
		t.Fatal(err)
	}
	var log bytes.Buffer
	former := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(&log, nil)))
	defer slog.SetDefault(former)
	c := &ClaudeCode{Command: []string{os.Args[0], "--", "fake-claude", "tells-token", t.TempDir()}, Server: os.Args[0], Config: "/c.yml", TokenFile: path}
	r := c.Run(context.Background(), Request{Question: "?", Model: "haiku", MaxUSD: 1, MaxCalls: 5, MaxTime: 30 * time.Second}, func(Call) {})
	if r.Status != Failed || strings.Contains(r.Reason, token) || strings.Contains(log.String(), token) ||
		!strings.Contains(log.String(), "bad [token]") || !strings.Contains(log.String(), "env: [token]") {
		t.Errorf("status %d, reason %q, log %s", r.Status, r.Reason, log.String())
	}
}
