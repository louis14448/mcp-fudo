package engine

import (
	"encoding/json"
	"log/slog"
	"strings"
	"time"

	"github.com/louisbiancherin/mcp-fudo/internal/report"
	"github.com/louisbiancherin/mcp-fudo/internal/tools"
)

const (
	serverName  = "fudo"
	toolPrefix  = "mcp__" + serverName + "__"
	answerTool  = "StructuredOutput" // added by --json-schema
	refusedMore = 2                  // turns with data calls allowed after the first refused one
)

// event holds the fields used from the stream-json output of Claude Code.
type event struct {
	Subtype string `json:"subtype"`

	// assistant and user
	Message struct {
		ID      string          `json:"id"`
		Content json.RawMessage `json:"content"`
	} `json:"message"`
	Error json.RawMessage `json:"error"`

	// result
	IsError          bool            `json:"is_error"`
	APIErrorStatus   int             `json:"api_error_status"`
	Result           string          `json:"result"`
	StructuredOutput json.RawMessage `json:"structured_output"`
	TotalCostUSD     float64         `json:"total_cost_usd"`
}

// initEvent and rateLimitEvent carry the billing and isolation checks. They
// are decoded on their own: a change elsewhere must not hide them.
type initEvent struct {
	APIKeySource string   `json:"apiKeySource"`
	Model        string   `json:"model"`
	Tools        []string `json:"tools"`
	MCPServers   []struct {
		Name   string `json:"name"`
		Status string `json:"status"`
	} `json:"mcp_servers"`
}

type rateLimitEvent struct {
	Info struct {
		Status         string `json:"status"`
		IsUsingOverage *bool  `json:"isUsingOverage"`
	} `json:"rate_limit_info"`
}

type contentBlock struct {
	Type      string          `json:"type"`
	Text      string          `json:"text"`
	ID        string          `json:"id"`
	Name      string          `json:"name"`
	Input     map[string]any  `json:"input"`
	ToolUseID string          `json:"tool_use_id"`
	IsError   bool            `json:"is_error"`
	Content   json.RawMessage `json:"content"`
}

// pendingCall is a data call without its result.
type pendingCall struct {
	index int
	turn  string
	start time.Time
}

// stream follows the events of one run.
type stream struct {
	now    func() time.Time
	onCall func(Call)

	sawInit  bool
	modelID  string
	calls    []report.ToolCall
	pending  map[string]pendingCall
	good     int    // data calls that succeeded
	lastFail string // text of the last failed data call

	limit       string          // marker of the first refused call
	refusedTurn string          // turn of the first refused call
	laterTurns  map[string]bool // turns that still asked for data after it

	sawResult    bool
	costCap      bool
	cost         *float64
	answer       json.RawMessage
	errorText    string // what Claude Code said when it failed
	loggedOut    bool
	usageLimited bool
}

func newStream(onCall func(Call)) *stream {
	return &stream{now: time.Now, onCall: onCall, pending: map[string]pendingCall{}, laterTurns: map[string]bool{}}
}

// halt is a reason to end the run before the model has finished.
type halt struct {
	partial bool // a hard limit, not a failure
	atOnce  bool // a check failed: no time to end cleanly
	reason  string
}

// unsafe is the halt of a failed billing or isolation check.
func unsafe(reason string) *halt { return &halt{atOnce: true, reason: reason} }

const serverDown = "Le serveur mcp-fudo-server n'a pas démarré. Vérifie config.yml."

const unknownFormat = "Cette version de Claude Code envoie des informations dans un format inconnu. La question est arrêtée par sécurité."

// line reads one line of output. It returns a halt when the run must end.
func (s *stream) line(data []byte) *halt {
	var kind struct{ Type, Subtype string }
	if json.Unmarshal(data, &kind) != nil {
		return nil // not an event
	}
	switch kind.Type {
	case "system":
		if kind.Subtype != "init" {
			return nil
		}
		var e initEvent
		if json.Unmarshal(data, &e) != nil {
			return unsafe(unknownFormat)
		}
		return s.init(e)
	case "rate_limit_event":
		var e rateLimitEvent
		if json.Unmarshal(data, &e) != nil || e.Info.IsUsingOverage == nil {
			return unsafe(unknownFormat)
		}
		if *e.Info.IsUsingOverage {
			return unsafe("L'abonnement Claude passe en utilisation payante supplémentaire. La question est arrêtée pour éviter une facture.")
		}
		if e.Info.Status == "rejected" {
			s.usageLimited = true
		}
		return nil
	case "assistant", "user", "result":
	default:
		return nil
	}
	if !s.sawInit { // nothing was checked yet
		return unsafe(unknownFormat)
	}
	var e event
	if err := json.Unmarshal(data, &e); err != nil {
		slog.Warn("unreadable event", "type", kind.Type, "error", err)
		return nil // its answer or its call then counts as missing
	}
	switch kind.Type {
	case "assistant":
		return s.assistant(e)
	case "user":
		return s.toolResults(e)
	case "result":
		s.result(e)
	}
	return nil
}

// init checks that the run is isolated and uses the subscription.
func (s *stream) init(e initEvent) *halt {
	s.sawInit = true
	s.modelID = e.Model
	if e.APIKeySource != "none" {
		return unsafe("Claude Code n'utilise pas la connexion de l'abonnement (clé API détectée). La question est arrêtée pour éviter une facture.")
	}
	if e.Tools == nil || e.MCPServers == nil { // nothing to check is not a pass
		return unsafe(unknownFormat)
	}
	for _, t := range e.Tools {
		if t != answerTool && !strings.HasPrefix(t, toolPrefix) {
			return unsafe("Claude Code propose un outil non prévu (" + t + "). La question est arrêtée par sécurité.")
		}
	}
	hasServer := false
	for _, m := range e.MCPServers {
		if m.Name != serverName {
			return unsafe("Claude Code a chargé un serveur MCP non prévu (" + m.Name + "). La question est arrêtée par sécurité.")
		}
		if m.Status != "connected" && m.Status != "pending" {
			return &halt{reason: serverDown}
		}
		hasServer = true
	}
	if !hasServer {
		return &halt{reason: serverDown}
	}
	return nil
}

func (s *stream) assistant(e event) *halt {
	var code string
	_ = json.Unmarshal(e.Error, &code)
	switch code {
	case "":
	case "authentication_failed", "oauth_org_not_allowed":
		s.loggedOut = true
	case "rate_limit", "billing_error":
		s.usageLimited = true
	}
	var blocks []contentBlock
	_ = json.Unmarshal(e.Message.Content, &blocks)
	for _, b := range blocks {
		if code != "" && b.Type == "text" {
			s.errorText = b.Text
		}
		if b.Type != "tool_use" || b.Name == answerTool {
			continue
		}
		if !strings.HasPrefix(b.Name, toolPrefix) {
			return unsafe("Claude Code utilise un outil non prévu (" + b.Name + "). La question est arrêtée par sécurité.")
		}
		s.pending[b.ID] = pendingCall{index: len(s.calls), turn: e.Message.ID, start: s.now()}
		call := report.ToolCall{Name: strings.TrimPrefix(b.Name, toolPrefix), Args: b.Input}
		s.calls = append(s.calls, call)
		s.onCall(Call{Tool: call.Name, Args: call.ArgsText(), Number: len(s.calls)})

		// Turns are counted, not calls: one turn can hold parallel calls.
		if s.limit != "" && e.Message.ID != s.refusedTurn {
			s.laterTurns[e.Message.ID] = true
			if len(s.laterTurns) >= refusedMore {
				return &halt{partial: true, reason: s.limitReason() + " Le modèle a continué à demander des données."}
			}
		}
	}
	return nil
}

// cutPrefixes start the text that Claude Code puts in place of a result it
// finds too large. It then also saves the whole result to disk. The size
// limit and the annotation of the server prevent it, unless an update of
// Claude Code changes the rule.
var cutPrefixes = []string{"<persisted-output>", "Error: result ("}

func (s *stream) toolResults(e event) *halt {
	var blocks []contentBlock
	_ = json.Unmarshal(e.Message.Content, &blocks)
	for _, b := range blocks {
		p, found := s.pending[b.ToolUseID]
		if b.Type != "tool_result" || !found {
			continue
		}
		delete(s.pending, b.ToolUseID)
		call := &s.calls[p.index]
		call.DurationMS = s.now().Sub(p.start).Milliseconds()
		text := resultText(b.Content)
		for _, prefix := range cutPrefixes {
			if strings.HasPrefix(text, prefix) {
				call.Fail("result cut by Claude Code")
				return unsafe("Claude Code a coupé un résultat trop grand : le rapport aurait été incomplet. Pose une question sur une période plus courte.")
			}
		}
		if !b.IsError {
			s.good++
			continue
		}
		// Only an error can hold a marker: FUDO text cannot imitate it.
		s.lastFail = text
		call.Fail(text)
		for _, marker := range []string{tools.MarkerCalls, tools.MarkerDeadline} {
			if s.limit == "" && strings.Contains(s.lastFail, marker) {
				s.limit, s.refusedTurn = marker, p.turn
			}
		}
	}
	return nil
}

// resultText reads the content of a tool result: a text or text blocks.
func resultText(raw json.RawMessage) string {
	var text string
	if json.Unmarshal(raw, &text) == nil {
		return text
	}
	var blocks []contentBlock
	_ = json.Unmarshal(raw, &blocks)
	var b strings.Builder
	for _, c := range blocks {
		b.WriteString(c.Text)
	}
	return b.String()
}

func (s *stream) result(e event) {
	s.sawResult = true
	s.cost = &e.TotalCostUSD
	s.costCap = e.Subtype == "error_max_budget_usd"
	if len(e.StructuredOutput) > 0 && string(e.StructuredOutput) != "null" {
		s.answer = e.StructuredOutput
	}
	if e.IsError && e.Result != "" {
		s.errorText = e.Result
	}
	if e.APIErrorStatus == 401 {
		s.loggedOut = true
	}
	if e.APIErrorStatus == 429 {
		s.usageLimited = true
	}
}

// interrupt marks the calls that never got a result.
func (s *stream) interrupt() {
	for id, p := range s.pending {
		call := &s.calls[p.index]
		call.DurationMS = s.now().Sub(p.start).Milliseconds()
		call.Error, call.Interrupted = true, true
		delete(s.pending, id)
	}
}

// limitReason explains the limit that made the server refuse a call.
func (s *stream) limitReason() string {
	switch s.limit {
	case tools.MarkerCalls:
		return "Le nombre maximum d'appels aux données est atteint."
	case tools.MarkerDeadline:
		return "Le temps prévu pour lire les données est écoulé."
	}
	return ""
}
